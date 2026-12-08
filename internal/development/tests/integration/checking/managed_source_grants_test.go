package checking_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/checkinputs"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/results"
)

var sourcedScript = regexp.MustCompile(`^source (\S+); echo "\$\w+" (\S+)$`)

type sourceReadingAnalyzer struct {
	mu       sync.Mutex
	analyzed []string
}

func (*sourceReadingAnalyzer) Descriptor() checkinputs.Descriptor {
	return checkinputs.Descriptor{Name: "shellcheck", Category: "correctness", Provider: "arbitrary-fork", RequiredInputs: []rule.InputKind{rule.Scripts}}
}

func (*sourceReadingAnalyzer) ToolIntegration() *checkinputs.ToolIntegration {
	return &checkinputs.ToolIntegration{Tool: "shellcheck", Contract: "kjanat:actionlint/shellcheck-config@0.1.0", ConfigurationSchema: `{}`}
}

func (*sourceReadingAnalyzer) NegotiateTool(context.Context, json.RawMessage, json.RawMessage) (*checkinputs.ToolNegotiation, error) {
	return &checkinputs.ToolNegotiation{Options: json.RawMessage(`{}`), Resources: []checkinputs.ToolResourceRequest{{Kind: checkinputs.ToolWorkspace}, {Kind: checkinputs.ToolDirectory, Path: "scripts"}}}, nil
}

func (a *sourceReadingAnalyzer) AnalyzeDocument(_ context.Context, input checkinputs.AnalyzerInput) ([]results.Diagnostic, error) {
	script := slices.Concat(input.Scripts, input.Invoked)[0]
	match := sourcedScript.FindStringSubmatch(strings.TrimSpace(script.Text))
	if match == nil {
		return nil, fmt.Errorf("unexpected script %q", script.Text)
	}
	sourced, step := match[1], match[2]
	a.mu.Lock()
	a.analyzed = append(a.analyzed, step)
	a.mu.Unlock()
	var candidate string
	switch {
	case path.IsAbs(sourced):
		candidate = sourced
		for _, root := range input.SourceRoots {
			if relative, ok := strings.CutPrefix(sourced, root.Host+"/"); ok {
				candidate = path.Join(root.Guest, relative)
				break
			}
		}
	case script.Runtime != nil && script.Runtime.DirectoryKnown:
		candidate = path.Join(script.Runtime.Directory, sourced)
	default:
		return nil, nil
	}
	for _, mount := range input.Files {
		relative, ok := strings.CutPrefix(candidate, mount.Path+"/")
		if !ok {
			continue
		}
		if _, err := fs.ReadFile(mount.FS, relative); err == nil {
			return []results.Diagnostic{{Message: step + " read " + sourced, Path: input.Path, Start: script.Start}}, nil
		}
	}
	return nil, nil
}

func TestManagedSourceGrantsStayInsideTheWorkspace(t *testing.T) {
	t.Parallel()
	for _, settings := range []string{"{external-sources: true}", "{external-sources: true, source-path: [scripts]}"} {
		t.Run(settings, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			root, outside := filepath.Join(parent, "repo"), filepath.Join(parent, "outside")
			fixturefiles.Write(t, root, "scripts/inside.sh", "inside_var=1\n")
			fixturefiles.Write(t, outside, "secret.sh", "outside_var=1\n")
			fixturefiles.Write(t, outside, "outside/secret.sh", "outside_var=1\n")
			if err := os.Symlink(filepath.Join("..", "outside"), filepath.Join(root, "link-out")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join("..", "..", "outside", "secret.sh"), filepath.Join(root, "scripts", "file-link.sh")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("scripts", filepath.Join(root, "alias-scripts")); err != nil {
				t.Fatal(err)
			}
			secret := filepath.ToSlash(filepath.Join(outside, "secret.sh"))
			steps := func(prefix string) string {
				return fmt.Sprintf(`      - uses: actions/checkout@v6
        with: {persist-credentials: false}
      - run: source scripts/inside.sh; echo "$inside_var" %[1]s-control-inside
      - run: source ../outside/secret.sh; echo "$outside_var" %[1]s-dotdot
      - run: source %[2]s; echo "$outside_var" %[1]s-absolute
      - run: source link-out/secret.sh; echo "$outside_var" %[1]s-dir-symlink
      - run: source scripts/file-link.sh; echo "$outside_var" %[1]s-file-symlink
      - working-directory: ..
        run: source outside/secret.sh; echo "$outside_var" %[1]s-wd-dotdot
      - working-directory: app/../..
        run: source outside/secret.sh; echo "$outside_var" %[1]s-wd-app-dotdot
      - working-directory: %[3]s
        run: source outside/secret.sh; echo "$outside_var" %[1]s-wd-absolute
      - working-directory: link-out
        run: source secret.sh; echo "$outside_var" %[1]s-wd-symlink
      - working-directory: alias-scripts
        run: source inside.sh; echo "$inside_var" %[1]s-wd-inside-symlink
      - working-directory: scripts
        run: source ../scripts/inside.sh; echo "$inside_var" %[1]s-wd-inside
      - working-directory: scripts/..
        run: source scripts/inside.sh; echo "$inside_var" %[1]s-wd-inside-dotdot
`, prefix, secret, filepath.ToSlash(parent))
			}
			workflow := `on: push
permissions: {}
jobs:
  plan:
    runs-on: ubuntu-latest
    outputs:
      m: ${{ steps.p.outputs.m }}
    steps:
      - id: p
        run: source scripts/inside.sh; echo "$inside_var" plan
  unknown:
    needs: plan
    strategy:
      matrix: ${{ fromJSON(needs.plan.outputs.m) }}
    runs-on: ${{ matrix.runner }}
    defaults: {run: {shell: bash}}
    steps:
` + steps("u") + `  known:
    runs-on: ubuntu-latest
    steps:
` + steps("k")
			if err := os.Mkdir(filepath.Join(root, "app"), 0o700); err != nil {
				t.Fatal(err)
			}
			workflowPath := fixturefiles.Write(t, root, ".github/workflows/probe.yml", workflow)
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: {enabled: true, config: "+settings+"}}"), "shellcheck")
			if err != nil {
				t.Fatal(err)
			}
			guest := &sourceReadingAnalyzer{}
			options := checking.Options{WorkingDir: root, Analyzers: []results.AnalyzerRegistration{{Analyzer: guest}}, Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: "shellcheck", ManagedOnly: true}})}
			result, err := checking.Analyze(t.Context(), options, []workspace.InputFile{{Path: workflowPath, Content: []byte(workflow), Project: workspace.Identity(root), Config: cfg}})
			if err != nil {
				t.Fatalf("source access stopped analysis: %v", err)
			}
			var reads []string
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Rule == "shellcheck" {
					reads = append(reads, diagnostic.Message)
				}
			}
			slices.Sort(reads)
			want := []string{
				"k-control-inside read scripts/inside.sh",
				"k-wd-inside read ../scripts/inside.sh",
				"k-wd-inside-dotdot read scripts/inside.sh",
				"k-wd-inside-symlink read inside.sh",
				"plan read scripts/inside.sh",
				"u-control-inside read scripts/inside.sh",
				"u-wd-inside-dotdot read scripts/inside.sh",
			}
			if !slices.Equal(reads, want) {
				t.Fatalf("reads=%q, want %q", reads, want)
			}
			var wantAnalyzed []string
			for _, prefix := range []string{"k", "u"} {
				for _, step := range []string{"absolute", "control-inside", "dir-symlink", "dotdot", "file-symlink", "wd-absolute", "wd-app-dotdot", "wd-dotdot", "wd-inside", "wd-inside-dotdot", "wd-inside-symlink", "wd-symlink"} {
					wantAnalyzed = append(wantAnalyzed, prefix+"-"+step)
				}
			}
			wantAnalyzed = append(wantAnalyzed, "plan")
			slices.Sort(wantAnalyzed)
			slices.Sort(guest.analyzed)
			if !slices.Equal(guest.analyzed, wantAnalyzed) {
				t.Fatalf("analyzed=%q, want %q", guest.analyzed, wantAnalyzed)
			}
		})
	}
}
