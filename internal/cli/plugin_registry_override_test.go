package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/cli/plugincommand"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixtureregistry"
	"actionlint.kjanat.dev/v2/internal/model/pluginreference"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginregistry"
)

func TestRegistryInstallExplicitRegistryOverride(t *testing.T) {
	r := fixtureregistry.NewPluginRegistry(t)
	acquisition := dependencycache.Acquisition{UserCacheDir: r.UserCacheDir(), Connections: r.Connections()}
	r.Add(t, "v1.0.0", fixtureregistry.AnalyzerComponent())
	r.Add(t, "v2.0.0", fixtureregistry.AnalyzerComponent())
	const mirror = "https://mirror.example/"
	for url, data := range r.Files() {
		if relative, ok := strings.CutPrefix(url, fixtureregistry.FixtureRegistryURL); ok {
			r.SetFile(mirror+relative, data)
		}
	}
	t.Setenv("ACTIONLINT_CONFIG", "")
	t.Setenv("ACTIONLINT_NO_CONFIG", "")
	t.Chdir(t.TempDir())
	if err := os.Mkdir(".git", 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(".github", "actionlint.yaml")
	pluginCommandTest(t, acquisition, 0, "plugin", "install", "publisher/plugin@v1.0.0", "--registry", fixtureregistry.FixtureRegistryURL)
	installed := pluginCommandTest(t, acquisition, 0, "plugin", "install", "publisher/plugin", "--registry", mirror, "--json")
	var selected pluginregistry.ResolvedPlugins
	if err := json.Unmarshal([]byte(installed), &selected); err != nil || len(selected.Plugins) != 1 {
		t.Fatalf("invalid installed lock selection: %s: %v", installed, err)
	}
	cfg, err := checking.ConfigurationRules().LoadConfig(configPath)
	if err != nil || len(cfg.Plugins) != 1 || cfg.Plugins[0].Registry() != mirror || cfg.Plugins[0].Version() != "v1.0.0" {
		t.Fatalf("registry declaration: %#v, %v", cfg, err)
	}
	if selected.Plugins[0].Registry != mirror || selected.Plugins[0].Selector != "v1.0.0" || selected.Plugins[0].Version != "v1.0.0" {
		t.Fatalf("registry selection: %#v", selected.Plugins[0])
	}
	moved := pluginCommandTest(t, acquisition, 0, "plugin", "install", "publisher/plugin", "--registry", fixtureregistry.FixtureRegistryURL, "-v")
	for _, want := range []string{
		"verbose: added github.com/publisher/plugin@v1.0.0 (registry " + fixtureregistry.FixtureRegistryURL + ")\n",
		"verbose: removed github.com/publisher/plugin@v1.0.0 (registry " + mirror + ")\n",
	} {
		if !strings.Contains(moved, want) {
			t.Errorf("registry change report lacks %q:\n%s", want, moved)
		}
	}
	r.SetOffline(true)
	requests := len(r.Requests())
	pluginCommandTest(t, acquisition, 0, "plugin", "install")
	if len(r.Requests()) != requests {
		t.Fatal("repeated installation contacted network")
	}
}

func TestRegistryInstallDeclarationSelection(t *testing.T) {
	t.Parallel()
	const first = "https://first.example/"
	const second = "https://second.example/"
	const third = "https://third.example/"
	for _, test := range []struct {
		name, registry string
		count, index   int
		version        string
		invalid        bool
		declared       string
	}{
		{"publisher/plugin", third, 1, 0, "v1", false, third},
		{"publisher/plugin", "", 2, -1, "", true, ""},
		{"publisher/plugin", third, 2, -1, "", true, ""},
		{"publisher/plugin", second, 2, 1, "v2", false, second},
		{"publisher/plugin", "https://second.example:443/", 2, 1, "v2", false, second},
		{"check", third, 1, -1, "latest", false, third},
		{"check", third, 2, -1, "latest", false, third},
		{"check", second, 2, 1, "v2", false, second},
		{"check", "https://second.example:443/", 2, 1, "v2", false, second},
		{"check", "", 2, -1, "", true, ""},
	} {
		t.Run(test.name+test.registry, func(t *testing.T) {
			t.Parallel()
			one, err := pluginreference.New(test.name, "v1", first)
			if err != nil {
				t.Fatal(err)
			}
			two := testReference(t, test.name, "v2", second)
			refs := []pluginreference.Reference{one, two}[:test.count]
			ref, err := plugincommand.RequestedPlugin(test.name, plugincommand.RegistryOptions{Registry: test.registry}, refs)
			if test.invalid {
				if err == nil {
					t.Fatal("ambiguous declaration selected")
				}
				return
			}
			if err != nil || ref.Version() != test.version || ref.Registry() != test.declared {
				t.Fatalf("selection: %+v, %v", ref, err)
			}
			index, err := plugincommand.RequestedPluginIndex(ref, test.registry, refs)
			if err != nil || index != test.index {
				t.Fatalf("declaration index=%d, error=%v; want %d", index, err, test.index)
			}
		})
	}
}

func TestRegistryDiscoveryRejectsMissingHostname(t *testing.T) {
	r := fixtureregistry.NewPluginRegistry(t)
	acquisition := dependencycache.Acquisition{UserCacheDir: r.UserCacheDir(), Connections: r.Connections()}
	t.Chdir(t.TempDir())
	for _, registry := range []string{"https://:443/", "https://[]/", "https:///catalogue/"} {
		for _, args := range [][]string{{"plugin", "search"}, {"plugin", "versions", "publisher/plugin"}} {
			pluginCommandTest(t, acquisition, 2, append(args, "--registry", registry)...)
		}
	}
	if len(r.Requests()) != 0 {
		t.Fatalf("invalid endpoint reached transport: %v", r.Requests())
	}
}

func TestRegistryInstallDirectURLDeclarationSelection(t *testing.T) {
	t.Parallel()
	const source = "https://plugins.example/check.wasm#sha256="
	old, err := pluginreference.ParsePluginReference(source + strings.Repeat("1", 64))
	if err != nil {
		t.Fatal(err)
	}
	updated := source + strings.Repeat("2", 64)
	ref, err := plugincommand.RequestedPlugin(updated, plugincommand.RegistryOptions{}, []pluginreference.Reference{old})
	if err != nil || ref.DirectSource() != updated {
		t.Fatalf("direct selection: %+v, %v", ref, err)
	}
	index, err := plugincommand.RequestedPluginIndex(ref, "", []pluginreference.Reference{old})
	if err != nil || index != 0 {
		t.Fatalf("direct replacement index=%d, error=%v", index, err)
	}
}
