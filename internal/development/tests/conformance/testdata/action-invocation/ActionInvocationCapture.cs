using System.Reflection;
using System.Runtime.Loader;
using System.Text.Json;
using GitHub.DistributedTask.Expressions2;
using GitHub.DistributedTask.Pipelines;
using GitHub.DistributedTask.Pipelines.ContextData;
using GitHub.DistributedTask.WebApi;
using GitHub.Runner.Common;
using GitHub.Runner.Worker;
using GitHub.Runner.Worker.Container;
using GitHub.Runner.Worker.Container.ContainerHooks;
using GitHub.Runner.Worker.Handlers;

AssemblyLoadContext.Default.Resolving += (context, name) => {
    var path = Path.Combine(args[0], name.Name + ".dll");
    return File.Exists(path) ? context.LoadFromAssemblyPath(path) : null;
};
await Capture.Run();

static class Capture
{
    public static async Task Run()
    {
        var work = Directory.GetCurrentDirectory();
        foreach (var directory in new[] { "_runner_file_commands", "_github_workflow" })
            Directory.CreateDirectory(Path.Combine(work, directory));

        using var runner = new HostContext("Worker", Path.Combine(work, "runner.log"));
        ContainerInfo observed = null;
        var hook = ServiceProxy.For<IContainerHookManager>((method, values) => {
            if (method.Name != nameof(IContainerHookManager.RunContainerStepAsync))
                throw new NotSupportedException(method.Name);
            observed = (ContainerInfo)values[1];
            return Task.CompletedTask;
        });
        var legacyManifests = new ActionManifestManagerLegacy();
        var manifests = new ActionManifestManagerWrapper();
        var host = ServiceProxy.For<IHostContext>((method, values) => {
            if (method.Name == "GetService" && method.ReturnType == typeof(IContainerHookManager))
                return hook;
            if (method.Name == "GetService" && method.ReturnType == typeof(IActionManifestManagerLegacy))
                return legacyManifests;
            if (method.Name == "GetService" && method.ReturnType == typeof(IActionManifestManagerWrapper))
                return manifests;
            if (method.Name == "GetDirectory" && (WellKnownDirectory)values[0] is WellKnownDirectory.Temp or WellKnownDirectory.Actions)
                return work;
            return method.Invoke(runner, values);
        });

        Environment.SetEnvironmentVariable(Constants.Hooks.ContainerHooksPath, Path.Combine(work, "hooks.js"));
        var global = new GlobalContext {
            FileTable = new List<string>(),
            Variables = new Variables(host, new Dictionary<string, VariableValue> {
                [Constants.Runner.Features.AllowRunnerContainerHooks] = "true"
            }),
            Endpoints = new List<ServiceEndpoint> { new ServiceEndpoint {
                Name = WellKnownServiceEndpointNames.SystemVssConnection,
                Url = new Uri("https://fixture.invalid"),
                Authorization = new EndpointAuthorization { Parameters = { ["AccessToken"] = "fixture" } }
            } }
        };
        var telemetry = new ActionsStepTelemetry();
        var context = ServiceProxy.For<IExecutionContext>((method, values) => method.Name switch {
            "get_Global" => global,
            "get_ExpressionValues" => new DictionaryContextData(),
            "get_ExpressionFunctions" => new List<IFunctionInfo>(),
            "get_JobContext" => new JobContext(),
            "get_StepTelemetry" => telemetry,
            "get_Id" => Guid.Empty,
            "GetGitHubContext" when Equals(values[0], "workspace") => work,
            "Write" => null,
            _ => throw new NotSupportedException(method.Name)
        });

        legacyManifests.Initialize(host);
        manifests.Initialize(host);
        var caller = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase) {
            ["entrypoint"] = "caller-executable", ["args"] = "caller arguments"
        };
        var observations = new List<object>();
        foreach (var (name, runs) in new[] {
            ("caller command", "{using: docker, image: 'docker://alpine'}"),
            ("manifest executable", "{using: docker, image: 'docker://alpine', entrypoint: /bin/sh}"),
            ("empty manifest args", "{using: docker, image: 'docker://alpine', args: []}"),
            ("manifest args and pre", "{using: docker, image: 'docker://alpine', args: ['${{ inputs.args }}'], pre-entrypoint: init.sh}"),
            ("node pre with condition", "{using: node24, main: main.js, pre: init.js, pre-if: 'false'}"),
            ("node post only", "{using: node24, main: main.js, post: cleanup.js}"),
        })
        {
            var manifest = $"name: fixture\ndescription: fixture\nruns: {runs}\n";
            var path = Path.Combine(work, "action.yml");
            File.WriteAllText(path, manifest);
            var execution = manifests.Load(context, path).Execution;
            observed = null;
            if (execution is ContainerActionExecutionData docker)
            {
                var handler = new ContainerActionHandler {
                    ExecutionContext = context,
                    Environment = new Dictionary<string, string>(),
                    Inputs = caller,
                    Action = new RepositoryPathReference { Name = "fixture/action" },
                    Data = docker
                };
                handler.Initialize(host);
                await handler.RunAsync(ActionRunStage.Main);
                if (observed == null) throw new InvalidOperationException("Runner did not call the container hook");
            }
            else if (execution is not NodeJSActionExecutionData)
                throw new InvalidOperationException(execution.GetType().FullName);

            observations.Add(new { name, manifest, hasPre = execution.HasPre,
                entrypoint = observed?.ContainerEntryPoint, args = observed?.ContainerEntryPointArgs });
        }
        Console.WriteLine(JsonSerializer.Serialize(new { revision = "a5af204a857807848fd3e6c2a52da83ede3095d9", caller, observations },
            new JsonSerializerOptions { WriteIndented = true, Encoder = System.Text.Encodings.Web.JavaScriptEncoder.UnsafeRelaxedJsonEscaping }));
    }
}

public class ServiceProxy : DispatchProxy
{
    private Func<MethodInfo, object[], object> invoke;
    public static T For<T>(Func<MethodInfo, object[], object> invoke) where T : class
    {
        var proxy = Create<T, ServiceProxy>();
        ((ServiceProxy)(object)proxy).invoke = invoke;
        return proxy;
    }
    protected override object Invoke(MethodInfo method, object[] values) => invoke(method, values);
}
