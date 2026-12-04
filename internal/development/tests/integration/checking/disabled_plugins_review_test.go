package checking_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/assembly"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixtureregistry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/repositoryfixture"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginexecution"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginregistry"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginselection"
)

func TestDisabledPluginsDoNotPreventBuiltinFindings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                 string
		direct, offline, all bool
	}{
		{"cold registry no tools", false, false, true},
		{"cold direct offline no tools", true, true, true},
		{"canonical disabled declaration", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := repositoryfixture.Directory(t)
			registry := fixtureregistry.NewPluginRegistry(t)
			acquisition := dependencycache.Acquisition{UserCacheDir: registry.UserCacheDir(), Connections: registry.Connections()}
			configPath := filepath.Join(root, ".github", "actionlint.yaml")
			if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
				t.Fatal(err)
			}
			declaration := fmt.Sprintf("plugins: [{name: %s, version: v1.0.0, registry: %s}]\n", fixtureregistry.FixturePluginName, fixtureregistry.FixtureRegistryURL)
			if tc.direct {
				declaration = fmt.Sprintf("plugins: [https://plugins.example/ruff.wasm#sha256=%s]\n", strings.Repeat("a", 64))
			}
			fixturefiles.WriteText(t, configPath, declaration+"repository: {runners: []}\n")
			workflow := filepath.Join(root, ".github", "workflows", "ci.yml")
			if err := os.MkdirAll(filepath.Dir(workflow), 0o700); err != nil {
				t.Fatal(err)
			}
			fixturefiles.WriteText(t, workflow, "on: push\njobs:\n  test:\n    runs-on: unknown-runner\n    steps:\n      - run: echo hi\npermissions: {}\n")
			selection := pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules(), Acquisition: acquisition, DisableTools: tc.all}
			if !tc.direct {
				var disabled []string
				if !tc.all {
					disabled = []string{fixtureregistry.FixturePluginName}
				}
				selection = pluginselection.WithTools(selection, disabled, []string{fixtureregistry.FixturePluginName})
			}
			ctx := t.Context()
			if tc.offline {
				ctx, _ = network.WithSession(ctx, network.Options{Offline: true})
			}
			result, err := assembly.CheckProjects(ctx, checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{workflow}}, selection)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, diagnostic := range result.Diagnostics {
				if strings.Contains(diagnostic.Message, "unknown-runner") {
					found = true
				}
			}
			if !found {
				t.Fatalf("built-in finding missing: %+v", result.Diagnostics)
			}
			if requests := registry.Requests(); len(requests) != 0 {
				t.Fatalf("unexpected requests: %v", requests)
			}
		})
	}
}

func TestNoToolsRetainsAvailableRunnerComponents(t *testing.T) {
	t.Parallel()
	component, err := os.ReadFile("../../../../plugins/pluginexecution/component/testdata/plugins/buildkite-runners.wasm")
	if err != nil {
		t.Fatal(err)
	}
	registry := fixtureregistry.NewPluginRegistry(t)
	registry.Add(t, "v1.0.0", component)
	acquisition := dependencycache.Acquisition{UserCacheDir: registry.UserCacheDir(), Connections: registry.Connections()}
	client, err := pluginregistry.New(fixtureregistry.FixtureRegistryURL, acquisition)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := client.Resolve(t.Context(), fixtureregistry.FixturePluginName, "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := pluginregistry.Sync(t.Context(), pluginregistry.ResolvedPlugins{Plugins: []pluginregistry.Pin{pin}}, acquisition); err != nil {
		t.Fatal(err)
	}
	root := repositoryfixture.Directory(t)
	configPath := filepath.Join(root, "config.yaml")
	fixturefiles.WriteText(t, configPath, fmt.Sprintf("plugins: [{name: %s, version: v1.0.0, registry: %s}]\n", fixtureregistry.FixturePluginName, fixtureregistry.FixtureRegistryURL))
	registry.ResetRequests()
	for _, selection := range []pluginselection.PluginSelection{
		{RuleSet: checking.ConfigurationRules(), ConfigFile: configPath, Acquisition: acquisition, DisableTools: true},
		{RuleSet: checking.ConfigurationRules(), Paths: []string{filepath.Join(root, "runner.wasm")}, Acquisition: acquisition, DisableTools: true},
	} {
		fixturefiles.WriteText(t, filepath.Join(root, "runner.wasm"), string(component))
		sources, err := selection.Resolve(t.Context(), root, checkrequest.Request{Kind: checkrequest.Repository})
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := pluginexecution.LoadPlugins(t.Context(), sources, checking.BuiltinRuleNames(), os.Stderr, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(loaded.RunnerProviders()) != 1 {
			t.Errorf("available runner provider missing: %+v", loaded.RunnerProviders())
		}
		if err := loaded.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	cachePath := filepath.Join(registry.UserCacheDir(), "actionlint", "artifacts", pin.SHA256)
	if err := os.WriteFile(cachePath, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules(), ConfigFile: configPath, Acquisition: acquisition, DisableTools: true}).Resolve(t.Context(), root, checkrequest.Request{Kind: checkrequest.Repository})
	if err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("corrupt cached artifact was ignored: %v", err)
	}
	if requests := registry.Requests(); len(requests) != 0 {
		t.Fatalf("unexpected requests: %v", requests)
	}
}

func TestConfiguredIgnoreFailedRepositoryScopes(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		failure         string
		symlinkedParent bool
	}{
		{"plugin load", false},
		{"registry selection", false},
		{"registry hydration", false},
		{"source read", false},
		{"before config", false},
		{"plugin load", true},
		{"registry selection", true},
		{"registry hydration", true},
	} {
		failure := scenario.failure
		name := failure
		if scenario.symlinkedParent {
			name += " through symlinked parent"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			if scenario.symlinkedParent {
				parent = filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(t.TempDir(), parent); err != nil {
					t.Skipf("cannot create directory symlink: %v", err)
				}
			}
			shared := filepath.Join(parent, "shared.yaml")
			const config = `lint:
  rules:
    preset: none
    correctness:
      script-interpolation: error
      unused-suppression: info
ignores: [{rule: script-interpolation, file: .github/workflows/ci.yml}]
`
			fixturefiles.WriteText(t, shared, config)
			var paths []string
			var independent, failedPath string
			for _, name := range []string{"first", "failed", "independent"} {
				root := filepath.Join(parent, name)
				path := fixturefiles.Write(t, root, ".github/workflows/ci.yml", "on: push\njobs: {test: {runs-on: ubuntu-latest, steps: [{run: echo ok}]}}\n")
				if output, err := gitcommand.Command(t.Context(), "git", root, "init", "--quiet").CombinedOutput(); err != nil {
					t.Fatalf("git init: %v: %s", err, output)
				}
				content := "extends: [../../shared.yaml]\n"
				switch name {
				case "failed":
					failedPath = path
					switch failure {
					case "before config":
						content = "extends: [\n"
					case "registry selection", "registry hydration":
						content += fmt.Sprintf("plugins: [{name: %s, version: v1.0.0, registry: %s}]\n", fixtureregistry.FixturePluginName, fixtureregistry.FixtureRegistryURL)
					case "plugin load":
						content += fmt.Sprintf("plugins: [https://plugins.example/unloaded.wasm#sha256=%s]\n", strings.Repeat("a", 64))
					}
				case "independent":
					content = config
				}
				configPath := fixturefiles.Write(t, root, ".github/actionlint.yaml", content)
				if name == "independent" {
					independent = filepath.ToSlash(filepath.Join(name, ".github", filepath.Base(configPath)))
				}
				paths = append(paths, path)
			}
			ctx, _ := network.WithSession(t.Context(), network.Options{Offline: failure != "registry hydration"})
			selection := pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}
			options := checking.Options{WorkingDir: parent}
			const artifact = "https://github.com/publisher/plugin/releases/download/v1.0.0/plugin.wasm"
			if failure == "registry hydration" {
				component, err := os.ReadFile("../../../../plugins/pluginexecution/component/testdata/plugins/buildkite-runners.wasm")
				if err != nil {
					t.Fatal(err)
				}
				registry := fixtureregistry.NewPluginRegistry(t)
				registry.Add(t, "v1.0.0", component)
				registry.DeleteFile(artifact)
				selection.Acquisition = dependencycache.Acquisition{UserCacheDir: registry.UserCacheDir(), Connections: registry.Connections()}
				request := checkrequest.Request{Kind: checkrequest.Files, Paths: []string{failedPath}}
				if _, err := selection.Select(ctx, parent, request); err != nil {
					t.Fatalf("expected registry selection to succeed before hydration: %v", err)
				}
			}
			if failure == "source read" {
				options.ReadFile = func(path string) ([]byte, error) {
					if path == failedPath {
						return nil, os.ErrPermission
					}
					return os.ReadFile(path)
				}
			}
			result, err := assembly.CheckProjects(ctx, options,
				checkrequest.Request{Kind: checkrequest.Files, Paths: paths}, selection)
			if err == nil || result == nil || result.FileCount != 2 {
				t.Fatalf("expected two completed repositories and one failure: %+v, %v", result, err)
			}
			var want []string
			switch failure {
			case "plugin load":
				if _, ok := errors.AsType[*pluginexecution.LoadError](err); !ok {
					t.Fatalf("expected plugin load error, got %v", err)
				}
				want = []string{independent}
			case "registry selection":
				if !network.OnlyOffline(err) {
					t.Fatalf("expected offline registry error, got %v", err)
				}
				want = []string{independent}
			case "registry hydration":
				if !strings.Contains(err.Error(), artifact) {
					t.Fatalf("expected artifact download error, got %v", err)
				}
				want = []string{independent}
			case "source read":
				if !errors.Is(err, os.ErrPermission) {
					t.Fatalf("expected source read error, got %v", err)
				}
				want = []string{independent}
			case "before config":
				if !strings.Contains(err.Error(), "actionlint.yaml") {
					t.Fatalf("expected config parse error, got %v", err)
				}
			}
			var got []string
			for _, d := range result.Diagnostics {
				if d.ConfiguredIgnoreNotice {
					got = append(got, filepath.ToSlash(d.Path))
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("configured notices = %v, want %v (error: %v)", got, want, err)
			}
		})
	}
}
