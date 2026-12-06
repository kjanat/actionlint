package lsp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixtureregistry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/repositoryfixture"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/plugins/installation"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginregistry"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginselection"

	"actionlint.kjanat.dev/v2/internal/model/pluginreference"
)

func TestDirectoryPluginSelectionUsesDirectoryRepository(t *testing.T) {
	t.Parallel()
	root := repositoryfixture.Directory(t)
	if err := os.Mkdir(filepath.Join(root, ".github"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".github", "actionlint.yaml"), []byte("plugins: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".", root, filepath.Join(root, ".github")} {
		if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Select(t.Context(), root, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{path}}); err == nil {
			t.Fatalf("directory %q skipped its repository plugin configuration", path)
		}
	}
}

func TestStdinPluginSelectionMatchesProjectDiscovery(t *testing.T) {
	t.Parallel()
	root := repositoryfixture.Directory(t)
	if err := os.Mkdir(filepath.Join(root, ".github"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, ".github", "actionlint.yaml")
	if err := os.WriteFile(config, []byte("plugins: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "<stdin>", "missing.yml", filepath.Join(root, "missing.yml")} {
		selected, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), root, checkrequest.Request{Kind: checkrequest.Stdin, Name: name})
		if err != nil || len(selected.Paths) != 0 {
			t.Fatalf("stdin %q without a project selected plugins: %+v, %v", name, selected, err)
		}
	}
	path := filepath.Join(root, "workflow.yml")
	if err := os.WriteFile(path, []byte("on: push\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"workflow.yml", path} {
		if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), root, checkrequest.Request{Kind: checkrequest.Stdin, Name: name}); err == nil {
			t.Fatalf("existing stdin %q did not load its project configuration", name)
		}
	}
	if _, err := (pluginselection.PluginSelection{ConfigFile: config, RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), root, checkrequest.Request{Kind: checkrequest.Stdin}); err == nil {
		t.Fatal("explicit configuration ignored for unnamed stdin")
	}
}

func TestPluginSelectionScopes(t *testing.T) {
	t.Parallel()
	root, other := repositoryfixture.Directory(t), repositoryfixture.Directory(t)
	input := checkrequest.Request{Kind: checkrequest.Repository}
	empty, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), root, input)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(other, ".github")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(other, "workflow.yml")
	if err := empty.ValidateScope(t.Context(), checking.ConfigurationRules(), []string{foreign}); err != nil {
		t.Fatalf("plugin-free repository restricted scope: %v", err)
	}
	selected, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), other, input)
	if err != nil {
		t.Fatalf("selection: %+v %v", selected, err)
	}
	if err := selected.ValidateScope(t.Context(), checking.ConfigurationRules(), []string{filepath.Join(root, "workflow.yml")}); err != nil {
		t.Fatalf("empty selection restricted scope: %v", err)
	}
	mixed := checkrequest.Request{Kind: checkrequest.Files, Paths: []string{foreign, filepath.Join(root, "workflow.yml")}}
	if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), root, mixed); err != nil {
		t.Fatalf("plugin-free repositories rejected: %v", err)
	}
	configPath := filepath.Join(root, "config.yaml")
	if err := os.WriteFile(configPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, s := range []pluginselection.PluginSelection{{Disabled: true}, {Paths: []string{"explicit.wasm"}}, {ConfigFile: configPath}} {
		got, err := s.Resolve(t.Context(), other, mixed)
		if err != nil {
			t.Fatalf("override: %+v %v", got, err)
		}
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), alias, input); err != nil {
		t.Fatalf("checkout alias: %v", err)
	}
	if err := os.Symlink(path, filepath.Join(root, ".github")); err != nil {
		t.Fatal(err)
	}
	if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), root, input); err == nil {
		t.Fatal("symlinked .github accepted")
	}
	// A target containing .git must not become the trusted boundary.
	third := repositoryfixture.Directory(t)
	if err := os.Symlink(other, filepath.Join(third, ".github")); err != nil {
		t.Fatal(err)
	}
	if _, err := installation.OpenProject(t.Context(), checking.ConfigurationRules(), dependencycache.Acquisition{}, third, ""); err == nil {
		t.Fatal("installation followed .github into another repository")
	}
	if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), third, input); err == nil {
		t.Fatal("automatic selection followed .github into another repository")
	}
	fourth := repositoryfixture.Directory(t)
	otherConfig := filepath.Join(other, "shared.yaml")
	if err := os.WriteFile(otherConfig, []byte("plugins: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fourth, ".github"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(otherConfig, filepath.Join(fourth, ".github", "actionlint.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), fourth, input); err == nil {
		t.Fatal("automatic selection followed config symlink into another repository")
	}
	outsideConfig := filepath.Join(t.TempDir(), "outside.yaml")
	if err := os.WriteFile(outsideConfig, []byte("plugins: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fifth := repositoryfixture.Directory(t)
	if err := os.MkdirAll(filepath.Join(fifth, ".github"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideConfig, filepath.Join(fifth, ".github", "actionlint.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules()}).Resolve(t.Context(), fifth, input); err != nil {
		t.Fatalf("plugin-free external config symlink rejected: %v", err)
	}
}

func TestManagedPluginEditorSnapshot(t *testing.T) {
	t.Parallel()
	wasm, err := os.ReadFile("../plugins/pluginexecution/component/testdata/plugins/no-sudo.wasm")
	if err != nil {
		t.Fatal(err)
	}
	r := fixtureregistry.NewPluginRegistry(t)
	acquisition := dependencycache.Acquisition{UserCacheDir: r.UserCacheDir(), Connections: r.Connections()}
	r.Add(t, "v1.0.0", wasm)
	client, err := pluginregistry.New(fixtureregistry.FixtureRegistryURL, acquisition)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := client.Resolve(t.Context(), fixtureregistry.FixturePluginName, "latest")
	if err != nil {
		t.Fatal(err)
	}
	root := repositoryfixture.Directory(t)
	project, err := installation.OpenProject(t.Context(), checking.ConfigurationRules(), acquisition, root, "")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := pluginreference.New(pin.Name, pin.Version, pin.Registry)
	if err != nil {
		t.Fatal(err)
	}
	if err := project.Save(t.Context(), []pluginreference.Reference{ref}); err != nil {
		t.Fatal(err)
	}
	selected, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules(), Acquisition: acquisition}).Resolve(t.Context(), root, checkrequest.Request{Kind: checkrequest.Repository})
	if err != nil {
		t.Fatal(err)
	}
	other := repositoryfixture.Directory(t)
	foreign := filepath.Join(other, "workflow.yml")
	if err := selected.ValidateScope(t.Context(), checking.ConfigurationRules(), []string{foreign}); err == nil {
		t.Fatal("active plugins escaped their repository")
	}
	empty, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules(), Acquisition: acquisition}).Resolve(t.Context(), other, checkrequest.Request{Kind: checkrequest.Repository})
	if err != nil {
		t.Fatal(err)
	}
	if err := empty.ValidateScope(t.Context(), checking.ConfigurationRules(), []string{filepath.Join(root, "workflow.yml")}); err == nil {
		t.Fatal("foreign active plugins were ignored")
	}
	mixed := checkrequest.Request{Kind: checkrequest.Files, Paths: []string{foreign, filepath.Join(root, "workflow.yml")}}
	if _, err := (pluginselection.PluginSelection{RuleSet: checking.ConfigurationRules(), Acquisition: acquisition}).Resolve(t.Context(), root, mixed); err == nil {
		t.Fatal("mixed active plugin scope accepted")
	}
	session, err := newEditorPluginHost(t.Context(), checking.Options{WorkingDir: root}, selected.Paths, acquisition)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.close(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	if err := project.Save(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	r.SetOffline(true)
	for range 2 {
		result, err := analyzeDocuments(t.Context(), session.options, map[string]Document{filepath.Join(root, "workflow.yml"): {Text: "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps: [{run: sudo make install}]\npermissions: {}\n"}})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, d := range result.Diagnostics {
			if d.Rule == "no-sudo" && strings.Contains(d.Message, "sudo") {
				found = true
			}
		}
		if !found {
			t.Fatalf("snapshot lost: %+v", result.Diagnostics)
		}
	}
}
