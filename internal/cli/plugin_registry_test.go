package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/cli/plugincommand"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixtureregistry"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/pluginreference"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginregistry"
)

func pluginCommandTest(t *testing.T, acquisition dependencycache.Acquisition, want int, args ...string) string {
	t.Helper()
	var output bytes.Buffer
	command := Command{Stdin: strings.NewReader(""), Stdout: &output, Stderr: &output, Acquisition: acquisition}
	status := command.MainContext(t.Context(), append([]string{"actionlint"}, args...))
	if status != want {
		t.Fatalf("%v: status %d, want %d: %s", args, status, want, &output)
	}
	return output.String()
}

func TestRegistryCLI(t *testing.T) {
	help := pluginCommandTest(t, dependencycache.Acquisition{}, 0, "plugin", "install", "--help")
	for _, flag := range []string{"--version", "--registry", "--config"} {
		if !strings.Contains(help, flag) {
			t.Fatalf("help lacks %s: %s", flag, help)
		}
	}
	wasm, err := os.ReadFile("internal/plugins/pluginexecution/component/testdata/plugins/no-sudo.wasm")
	if err != nil {
		t.Fatal(err)
	}
	r := fixtureregistry.NewPluginRegistry(t)
	acquisition := dependencycache.Acquisition{UserCacheDir: r.UserCacheDir(), Connections: r.Connections()}
	r.Add(t, "v1.9.0", wasm)
	r.Add(t, "v1.10.0", wasm)
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("ACTIONLINT_NO_CONFIG", "")
	t.Setenv("ACTIONLINT_CONFIG", "")
	if err := os.Mkdir(".git", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("workflow.yml", []byte("on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps: [{run: sudo make install}]\npermissions: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	search := pluginCommandTest(t, acquisition, 0, "plugin", "search", "sudo", "--registry", fixtureregistry.FixtureRegistryURL, "--json")
	if !strings.Contains(search, fixtureregistry.FixturePluginName) {
		t.Fatal(search)
	}
	pluginCommandTest(t, acquisition, 0, "plugin", "versions", "publisher/plugin", "--registry", fixtureregistry.FixtureRegistryURL)
	pluginCommandTest(t, acquisition, 0, "plugin", "install", "publisher/plugin@v1.9.0", "--registry", fixtureregistry.FixtureRegistryURL)
	lockPath := filepath.Join(root, ".github", "actionlint.plugins.lock.json")
	configPath := filepath.Join(root, ".github", "actionlint.yaml")
	readDeclarations := func() configuration.PluginDeclarations {
		t.Helper()
		cfg, err := checking.ConfigurationRules().LoadConfig(configPath, "no-sudo")
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Plugins
	}
	if refs := readDeclarations(); len(refs) != 1 || refs[0] != testReference(t, fixtureregistry.FixturePluginName, "v1.9.0", fixtureregistry.FixtureRegistryURL) {
		t.Fatalf("install did not declare exact dependency: %#v", refs)
	}
	readPin := func() pluginregistry.Pin {
		t.Helper()
		refs := readDeclarations()
		if len(refs) != 1 {
			t.Fatalf("declarations: %+v", refs)
		}
		client, err := pluginregistry.New(refs[0].Registry(), acquisition)
		if err != nil {
			t.Fatal(err)
		}
		pin, err := client.Lookup(t.Context(), refs[0].Name(), refs[0].Version())
		if err != nil {
			t.Fatal(err)
		}
		return pin
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("installation created a lockfile: %v", err)
	}
	if readPin().Version != "v1.9.0" {
		t.Fatal("exact version ignored")
	}
	r.SetOffline(true)
	requests := len(r.Requests())
	pluginCommandTest(t, acquisition, 0, "plugin", "install")
	if len(r.Requests()) != requests {
		t.Fatal("matching installation contacted registry")
	}
	syncOutput := pluginCommandTest(t, acquisition, 0, "plugin", "sync")
	if len(r.Requests()) != requests+1 || r.Requests()[requests] != fixtureregistry.FixtureRegistryURL+"statuses.json" || !strings.Contains(syncOutput, "using cached status") {
		t.Fatalf("offline sync should attempt status refresh only: %v %s", r.Requests()[requests:], syncOutput)
	}
	requests = len(r.Requests())
	pluginCommandTest(t, acquisition, 0, "plugin", "list", "--json")
	if output := pluginCommandTest(t, acquisition, 0, "check", "--no-tool=ruff", "--no-tool=shellcheck", "workflow.yml"); !strings.Contains(output, "[no-sudo]") {
		t.Fatal(output)
	}
	if output := pluginCommandTest(t, acquisition, 0, "rules", "no-sudo"); !strings.Contains(output, "no-sudo") {
		t.Fatal(output)
	}
	pluginCommandTest(t, acquisition, 0, "check", "--no-config", "--no-tool=ruff", "--no-tool=shellcheck", "workflow.yml")
	if len(r.Requests()) != requests {
		t.Fatal("pinned offline commands contacted network")
	}
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	pluginCommandTest(t, acquisition, 3, "check", "--no-tool=ruff", "--no-tool=shellcheck", "--yes", "--output-file", configPath, "workflow.yml")
	after, err := os.ReadFile(configPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("output overwrote plugin configuration")
	}
	t.Setenv("ACTIONLINT_NO_CONFIG", "true")
	output := pluginCommandTest(t, acquisition, 0, "rules", "--json")
	if strings.Contains(output, `"name": "no-sudo"`) {
		t.Fatal("rules ignored no-config environment")
	}
	t.Setenv("ACTIONLINT_NO_CONFIG", "")
	r.SetOffline(false)
	pluginCommandTest(t, acquisition, 0, "plugin", "update")
	if readPin().Version != "v1.9.0" {
		t.Fatal("update changed exact selector")
	}
	pluginCommandTest(t, acquisition, 0, "plugin", "update", fixtureregistry.FixturePluginName, "--version", "latest")
	if readPin().Version != "v1.10.0" {
		t.Fatal("latest sorted lexically")
	}
	if refs := readDeclarations(); len(refs) != 1 || refs[0].Version() != "v1.10.0" {
		t.Fatalf("update did not persist exact release: %#v", refs)
	}
	configBefore, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	r.Add(t, "v1.11.0", wasm)
	r.DeleteFile("https://" + fixtureregistry.FixturePluginName + "/releases/download/v1.11.0/plugin.wasm")
	pluginCommandTest(t, acquisition, 3, "plugin", "update", fixtureregistry.FixturePluginName, "--version", "latest")
	configAfter, err := os.ReadFile(configPath)
	if err != nil || !bytes.Equal(configBefore, configAfter) {
		t.Fatal("failed download changed configuration")
	}
	r.Publish(t, "v1.9.0")
	pluginCommandTest(t, acquisition, 3, "plugin", "update", fixtureregistry.FixturePluginName, "--version", "latest")
	if readPin().Version != "v1.10.0" {
		t.Fatal("stale catalogue downgraded pin")
	}
	pluginCommandTest(t, acquisition, 0, "plugin", "update", fixtureregistry.FixturePluginName, "--version", "v1.9.0")
	catalogue := r.File(fixtureregistry.FixtureRegistryURL + "index.json")
	acquisition.UserCacheDir = t.TempDir()
	r.DeleteFile(fixtureregistry.FixtureRegistryURL + "index.json")
	pluginCommandTest(t, acquisition, 3, "plugin", "sync")
	r.SetFile(fixtureregistry.FixtureRegistryURL+"index.json", catalogue)
	pluginCommandTest(t, acquisition, 0, "plugin", "sync")
	r.SetOffline(true)
	pluginCommandTest(t, acquisition, 0, "check", "--no-tool=ruff", "--no-tool=shellcheck", "workflow.yml")
	pluginCommandTest(t, acquisition, 0, "plugin", "remove", "publisher/plugin")
	if refs := readDeclarations(); refs == nil || len(refs) != 0 {
		t.Fatalf("removal must persist explicit empty plugins: %#v", refs)
	}
	pluginCommandTest(t, acquisition, 0, "check", "--no-tool=ruff", "--no-tool=shellcheck", "workflow.yml")
}

func TestRegistryVerboseReportsDeclarationChanges(t *testing.T) {
	r := fixtureregistry.NewPluginRegistry(t)
	acquisition := dependencycache.Acquisition{UserCacheDir: r.UserCacheDir(), Connections: r.Connections()}
	wasm, err := os.ReadFile("internal/plugins/pluginexecution/component/testdata/plugins/no-sudo.wasm")
	if err != nil {
		t.Fatal(err)
	}
	r.Add(t, "v1.9.0", wasm)
	r.Add(t, "v1.10.0", wasm)
	t.Setenv("ACTIONLINT_CONFIG", "")
	t.Setenv("ACTIONLINT_NO_CONFIG", "")
	dir, link := t.TempDir(), filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err == nil {
		dir = link
	}
	t.Chdir(dir)
	config := "actionlint.yaml"
	plugin := fixtureregistry.FixturePluginName
	comment := func() {
		content, err := os.ReadFile(config)
		if err != nil {
			t.Fatal(err)
		}
		commented := strings.Replace(string(content), "plugins:\n", "plugins:\n  # pinned for the release branch\n", 1)
		if commented == string(content) {
			t.Fatalf("config has no plugins block: %q", content)
		}
		if err := os.WriteFile(config, []byte(commented), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		prepare func()
		args    []string
		want    string
	}{
		{nil, []string{"install", plugin + "@v1.9.0", "--registry", fixtureregistry.FixtureRegistryURL, "--verbose"}, "verbose: configuration: actionlint.yaml\nverbose: added " + plugin + "@v1.9.0 (registry " + fixtureregistry.FixtureRegistryURL + ")\nverbose: actionlint.yaml changed\n"},
		{nil, []string{"update", "-v"}, "verbose: configuration: actionlint.yaml\nverbose: kept " + plugin + "@v1.9.0 (registry " + fixtureregistry.FixtureRegistryURL + ")\nverbose: actionlint.yaml unchanged\n"},
		{comment, []string{"update", "-v"}, "verbose: configuration: actionlint.yaml\nverbose: kept " + plugin + "@v1.9.0 (registry " + fixtureregistry.FixtureRegistryURL + ")\nverbose: actionlint.yaml unchanged\n"},
		{nil, []string{"update", plugin, "--version", "latest", "--verbose"}, "verbose: configuration: actionlint.yaml\nverbose: updated " + plugin + "@v1.9.0 (registry " + fixtureregistry.FixtureRegistryURL + ") to " + plugin + "@v1.10.0 (registry " + fixtureregistry.FixtureRegistryURL + ")\nverbose: actionlint.yaml changed\n"},
		{nil, []string{"remove", plugin, "-v"}, "verbose: configuration: actionlint.yaml\nverbose: removed " + plugin + "@v1.10.0 (registry " + fixtureregistry.FixtureRegistryURL + ")\nverbose: actionlint.yaml changed\n"},
		{nil, []string{"install", plugin + "@v1.9.0", "--registry", fixtureregistry.FixtureRegistryURL, "--verbose", "--quiet"}, ""},
	} {
		if step.prepare != nil {
			step.prepare()
		}
		var stdout, stderr bytes.Buffer
		command := Command{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Acquisition: acquisition}
		args := append([]string{"actionlint", "plugin"}, step.args...)
		if status := command.MainContext(t.Context(), append(args, "--config", config)); status != 0 {
			t.Fatalf("%v: status %d: %s%s", step.args, status, &stdout, &stderr)
		}
		if stderr.String() != step.want {
			t.Errorf("%v stderr:\ngot  %q\nwant %q", step.args, &stderr, step.want)
		}
	}
}

func TestRegistryManifestInstallAndMissingConfiguration(t *testing.T) {
	r := fixtureregistry.NewPluginRegistry(t)
	acquisition := dependencycache.Acquisition{UserCacheDir: r.UserCacheDir(), Connections: r.Connections()}
	r.Add(t, "v1.0.0", fixtureregistry.AnalyzerComponent())
	t.Setenv("ACTIONLINT_CONFIG", "")
	t.Setenv("ACTIONLINT_NO_CONFIG", "")
	t.Chdir(t.TempDir())
	if err := os.WriteFile("custom.yaml", []byte("# keep this comment\nplugins:\n  - name: publisher/plugin\n    version: v1.0.0\n    registry: "+fixtureregistry.FixtureRegistryURL+"\nlint:\n  rules:\n    plugins:\n      no-sudo: warn\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pluginCommandTest(t, acquisition, 0, "plugin", "install", "--config", "custom.yaml")
	content, err := os.ReadFile("custom.yaml")
	if err != nil || !strings.Contains(string(content), "# keep this comment") || !strings.Contains(string(content), "no-sudo: warn") {
		t.Fatalf("install changed unrelated configuration: %s, %v", content, err)
	}
	r.SetOffline(true)
	requests := len(r.Requests())
	pluginCommandTest(t, acquisition, 0, "plugin", "install", "--config", "custom.yaml")
	if err := os.Remove("custom.yaml"); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"list", "sync", "update", "install"} {
		output := pluginCommandTest(t, acquisition, 0, "plugin", operation, "--config", "custom.yaml")
		if !strings.Contains(output, "No plugins installed.") {
			t.Fatalf("cached undeclared plugin activated: %s", output)
		}
	}
	if _, err := os.Stat("custom.yaml"); !os.IsNotExist(err) {
		t.Fatalf("missing config was recreated from the host cache: %v", err)
	}
	if len(r.Requests()) != requests {
		t.Fatal("undeclared cache entries triggered registry requests")
	}
	t.Setenv("ACTIONLINT_CONFIG", "custom.yaml")
	pluginCommandTest(t, acquisition, 0, "plugin", "list")
	t.Setenv("ACTIONLINT_NO_CONFIG", "true")
	pluginCommandTest(t, acquisition, 2, "plugin", "list")
	pluginCommandTest(t, acquisition, 0, "plugin", "list", "--config", "custom.yaml", "--no-config=false")
}

func TestRegistryManagementArgumentErrors(t *testing.T) {
	t.Setenv("ACTIONLINT_CONFIG", "")
	t.Setenv("ACTIONLINT_NO_CONFIG", "")
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"install", "--no-config"},
		{"update", "--no-config"},
		{"remove", "publisher/plugin", "--no-config"},
		{"sync", "--no-config"},
		{"list", "--no-config"},
		{"install", "--version", "v1"},
		{"install", "--registry", fixtureregistry.FixtureRegistryURL},
		{"update", "--version", "v1"},
		{"search", "--registry", "http://example.com"},
		{"versions", "publisher/plugin", "--registry", "http://example.com"},
	} {
		pluginCommandTest(t, dependencycache.Acquisition{}, 2, append([]string{"plugin"}, args...)...)
	}
}

func TestRequestedPlugin(t *testing.T) {
	t.Parallel()
	existing := []pluginreference.Reference{testReference(t, fixtureregistry.FixturePluginName, "v1", fixtureregistry.FixtureRegistryURL)}
	for _, tc := range []struct {
		name    string
		options plugincommand.RegistryOptions
		version string
	}{
		{"Publisher/Plugin", plugincommand.RegistryOptions{}, "v1"},
		{"publisher/plugin@v2", plugincommand.RegistryOptions{}, "v2"},
		{"publisher/plugin", plugincommand.RegistryOptions{Version: "latest"}, "latest"},
	} {
		ref, err := plugincommand.RequestedPlugin(tc.name, tc.options, existing)
		if err != nil || ref.Name() != fixtureregistry.FixturePluginName || ref.Registry() != fixtureregistry.FixtureRegistryURL || ref.Version() != tc.version {
			t.Fatalf("request %q: %#v, %v", tc.name, ref, err)
		}
	}
	if _, err := plugincommand.RequestedPlugin("publisher/plugin@v1", plugincommand.RegistryOptions{Version: "v2"}, existing); err == nil {
		t.Fatal("conflicting tag and --version accepted")
	}
}

func TestRegistryInstallDoesNotExecutePlugin(t *testing.T) {
	r := fixtureregistry.NewPluginRegistry(t)
	acquisition := dependencycache.Acquisition{UserCacheDir: r.UserCacheDir(), Connections: r.Connections()}
	r.Add(t, "v1.0.0", fixtureregistry.RuntimeFailureComponent())
	t.Chdir(t.TempDir())
	config := filepath.Join(t.TempDir(), "actionlint.yaml")
	output := pluginCommandTest(t, acquisition, 0, "plugin", "install", fixtureregistry.FixturePluginName, "--registry", fixtureregistry.FixtureRegistryURL, "--config", config, "--json")
	var saved pluginregistry.ResolvedPlugins
	if err := json.Unmarshal([]byte(output), &saved); err != nil || len(saved.Plugins) != 1 {
		t.Fatalf("%s: %v", output, err)
	}
	pluginCommandTest(t, acquisition, 3, "rules", "--config", config)
}
