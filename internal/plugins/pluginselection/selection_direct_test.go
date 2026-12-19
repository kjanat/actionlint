package pluginselection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/repositoryfixture"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"

	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/plugins"
)

func TestPluginSelectionDirectSourcesKeepRepositoryScope(t *testing.T) {
	t.Parallel()
	root, other := repositoryfixture.Directory(t), repositoryfixture.Directory(t)
	path := filepath.Join(root, ".github", "actionlint.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	source := "https://example.com/plugin.wasm#sha256=" + strings.Repeat("ab", 32)
	fixturefiles.WriteText(t, path, "plugins: ['"+source+"']\n")
	input := checkrequest.Request{Kind: checkrequest.Repository}
	selected, err := (PluginSelection{RuleSet: (configuration.RuleSet{})}).Select(t.Context(), root, input)
	if err != nil || len(selected.Paths) != 1 || selected.Paths[0] != source {
		t.Fatalf("direct selection: %+v, %v", selected, err)
	}
	foreign := []string{filepath.Join(other, "workflow.yml")}
	if err := selected.ValidateScope(t.Context(), configuration.RuleSet{}, foreign); err == nil {
		t.Fatal("automatic direct plugin escaped repository scope")
	}
	empty, err := (PluginSelection{RuleSet: (configuration.RuleSet{})}).Select(t.Context(), other, input)
	if err != nil {
		t.Fatal(err)
	}
	if err := empty.ValidateScope(t.Context(), configuration.RuleSet{}, []string{filepath.Join(root, "workflow.yml")}); err == nil {
		t.Fatal("plugin-free session accepted foreign direct plugin")
	}
	input = checkrequest.Request{Kind: checkrequest.Files, Paths: []string{filepath.Join(root, "a.yml"), foreign[0]}}
	if _, err := (PluginSelection{RuleSet: (configuration.RuleSet{})}).Select(t.Context(), root, input); err == nil {
		t.Fatal("mixed repositories accepted automatic direct plugin")
	}
	explicit, err := (PluginSelection{ConfigFile: path, RuleSet: (configuration.RuleSet{})}).Select(t.Context(), root, input)
	if err != nil || len(explicit.Paths) != 1 {
		t.Fatalf("explicit direct selection: %+v, %v", explicit, err)
	}
	if err := explicit.ValidateScope(t.Context(), configuration.RuleSet{}, foreign); err != nil {
		t.Fatal(err)
	}
}

func TestPluginSelectionOverlaysDetermineLinkedActivation(t *testing.T) {
	t.Parallel()
	for _, inherited := range []bool{false, true} {
		t.Run(map[bool]string{false: "leaf", true: "inherited"}[inherited], func(t *testing.T) {
			t.Parallel()
			root, other := repositoryfixture.Directory(t), repositoryfixture.Directory(t)
			path := filepath.Join(root, ".github", "actionlint.yaml")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			source := "https://example.com/plugin.wasm#sha256=" + strings.Repeat("ab", 32)
			target := filepath.Join(t.TempDir(), "shared.yaml")
			fixturefiles.WriteText(t, target, "plugins: ['"+source+"']\n")
			link := path
			if inherited {
				link = filepath.Join(filepath.Dir(path), "base.yaml")
				fixturefiles.WriteText(t, path, "extends: [base.yaml]\n")
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			for _, value := range []string{"plugins: []", "plugins: null"} {
				overlay, err := (configuration.RuleSet{}).ParseOverlay("config", []byte(value))
				if err != nil {
					t.Fatal(err)
				}
				selection := PluginSelection{Overlays: []configuration.Overlay{overlay}, RuleSet: (configuration.RuleSet{})}
				input := checkrequest.Request{Kind: checkrequest.Repository}
				for _, explicit := range []string{"", path} {
					selection.ConfigFile = explicit
					selected, err := selection.Select(t.Context(), root, input)
					if err != nil || len(selected.Paths) != 0 {
						t.Fatalf("overlay failed to disable linked plugin: %+v, %v", selected, err)
					}
				}
				selection.ConfigFile = ""
				selected, err := selection.Select(t.Context(), other, input)
				if err != nil {
					t.Fatal(err)
				}
				if err := selected.ValidateScope(t.Context(), configuration.RuleSet{}, []string{filepath.Join(root, "workflow.yml")}); err != nil {
					t.Fatalf("foreign scope ignored disabling overlay: %v", err)
				}
			}
			for _, mode := range []plugins.ReadMode{plugins.CompleteConfiguration, plugins.PluginDeclarationsOnly} {
				if _, err := (PluginSelection{RuleSet: (configuration.RuleSet{})}).selectSources(t.Context(), root, checkrequest.Request{Kind: checkrequest.Repository}, mode); err == nil || !strings.Contains(err.Error(), "symlink refused") {
					t.Fatalf("active direct plugin accepted linked config: %v", err)
				}
			}
			fixturefiles.WriteText(t, target, "plugins: []\n")
			overlay, err := (configuration.RuleSet{}).ParseOverlay("config", []byte("plugins: ['"+source+"']"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := (PluginSelection{Overlays: []configuration.Overlay{overlay}, RuleSet: (configuration.RuleSet{})}).Select(t.Context(), root, checkrequest.Request{Kind: checkrequest.Repository}); err == nil || !strings.Contains(err.Error(), "symlink refused") {
				t.Fatalf("overlay activated plugin through linked config: %v", err)
			}
		})
	}
}

func TestPluginSelectionCheckoutAlias(t *testing.T) {
	t.Parallel()
	root := repositoryfixture.Directory(t)
	dir := filepath.Join(root, ".github")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	source := "https://example.com/plugin.wasm#sha256=" + strings.Repeat("ab", 32)
	fixturefiles.WriteText(t, filepath.Join(dir, "actionlint.yaml"), "plugins: ['"+source+"']\n")
	s := PluginSelection{ConfigFile: filepath.Join(alias, ".github", "actionlint.yaml")}
	input := checkrequest.Request{Kind: checkrequest.Repository}
	selected, err := s.Select(t.Context(), root, input)
	if err != nil || len(selected.Paths) != 1 || selected.Paths[0] != source {
		t.Fatalf("checkout alias: %+v, %v", selected, err)
	}
	fixturefiles.WriteText(t, filepath.Join(root, "base.yaml"), "plugins: ['"+source+"']\n")
	fixturefiles.WriteText(t, filepath.Join(dir, "actionlint.yaml"), "extends: ['"+filepath.ToSlash(filepath.Join(alias, "base.yaml"))+"']\n")
	selected, err = s.Select(t.Context(), root, input)
	if err != nil || len(selected.Paths) != 1 || selected.Paths[0] != source {
		t.Fatalf("inherited plugin through checkout alias: %+v, %v", selected, err)
	}
	if err := os.Rename(dir, filepath.Join(root, "shared")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("shared", dir); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", s.ConfigFile} {
		s.ConfigFile = path
		selected, err := s.Select(t.Context(), root, input)
		if err == nil || !strings.Contains(err.Error(), "symlink refused") || len(selected.Configurations) != 1 {
			t.Fatalf("linked .github with config %q: %+v, %v", path, selected, err)
		}
	}
}
