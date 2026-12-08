package actioncheck_test

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

func TestMissingFileReportsIgnoredEntryPointsAsBuildOutputInformation(t *testing.T) {
	t.Parallel()
	referencedFiles := actionmeta.NewReferencedFiles(map[string]actionmeta.FileAvailability{
		"dist/main.mjs":    actionmeta.FileMissingMatchedByGitIgnoreRules,
		"dist/pre.mjs":     actionmeta.FileMissingMatchedByGitIgnoreRules,
		"dist/post.mjs":    actionmeta.FileMissingMatchedByGitIgnoreRules,
		"lib/typo.mjs":     actionmeta.FileMissing,
		"build/Dockerfile": actionmeta.FileMissingMatchedByGitIgnoreRules,
		"typo/Dockerfile":  actionmeta.FileMissing,
	})
	type expectation struct {
		buildOutput bool
		line        int
	}
	for _, tc := range []struct {
		name, source string
		want         map[string]expectation
	}{
		{
			"javascript entry points",
			"name: example\ndescription: example\nruns:\n  using: node24\n  main: dist/main.mjs\n  pre: dist/pre.mjs\n  post: dist/post.mjs\n",
			map[string]expectation{"dist/main.mjs": {true, 5}, "dist/pre.mjs": {true, 6}, "dist/post.mjs": {true, 7}},
		},
		{
			"unignored entry point",
			"name: example\ndescription: example\nruns:\n  using: node24\n  main: lib/typo.mjs\n  post: dist/post.mjs\n",
			map[string]expectation{"lib/typo.mjs": {false, 5}, "dist/post.mjs": {true, 6}},
		},
		{
			"docker image file",
			"name: example\ndescription: example\nruns:\n  using: docker\n  image: build/Dockerfile\n",
			map[string]expectation{"build/Dockerfile": {true, 5}},
		},
		{
			"unignored docker image file",
			"name: example\ndescription: example\nruns:\n  using: docker\n  image: typo/Dockerfile\n",
			map[string]expectation{"typo/Dockerfile": {false, 5}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			meta.Directory = t.TempDir()
			findings := missingFileFindings(actioncheck.Standalone(meta, referencedFiles))
			if got := slices.Sorted(maps.Keys(findings)); !slices.Equal(got, slices.Sorted(maps.Keys(tc.want))) {
				t.Fatalf("missing-file findings name %q, want %q", got, slices.Sorted(maps.Keys(tc.want)))
			}
			for file, want := range tc.want {
				got := findings[file]
				checkBuildOutputFinding(t, got, file, want.buildOutput)
				if got.Start.Line != want.line {
					t.Errorf("%s finding starts at line %d, want %d", file, got.Start.Line, want.line)
				}
			}
		})
	}
}

func TestMissingFileReportsIgnoredEntryPointsAtTheCallSiteWithoutMetadataSource(t *testing.T) {
	t.Parallel()
	meta := &actionmeta.Metadata{Name: "example", Description: "example", Directory: t.TempDir(), Runs: actionmeta.Runs{Using: "node24", Main: "dist/main.mjs", Post: "lib/typo.mjs"}}
	referencedFiles := actionmeta.NewReferencedFiles(map[string]actionmeta.FileAvailability{
		"dist/main.mjs": actionmeta.FileMissingMatchedByGitIgnoreRules,
		"lib/typo.mjs":  actionmeta.FileMissing,
	})
	caller := &sourcetext.Position{Line: 9, Column: 15}
	findings := missingFileFindings(actioncheck.Check(meta, caller, referencedFiles))
	if len(findings) != 2 {
		t.Fatalf("missing-file findings = %v, want dist/main.mjs and lib/typo.mjs", findings)
	}
	for file, buildOutput := range map[string]bool{"dist/main.mjs": true, "lib/typo.mjs": false} {
		got := findings[file]
		checkBuildOutputFinding(t, got, file, buildOutput)
		if got.Start != *caller {
			t.Errorf("%s finding starts at %v, want the call site %v", file, got.Start, *caller)
		}
	}
}

func missingFileFindings(all []*finding.Finding) map[string]*finding.Finding {
	byFile := make(map[string]*finding.Finding)
	for _, item := range all {
		if item.Rule != "missing-file" {
			continue
		}
		for _, file := range []string{"dist/main.mjs", "dist/pre.mjs", "dist/post.mjs", "lib/typo.mjs", "build/Dockerfile", "typo/Dockerfile"} {
			if strings.HasPrefix(item.Message, fmt.Sprintf("file %q ", filepath.FromSlash(file))) {
				byFile[file] = item
			}
		}
	}
	return byFile
}

func checkBuildOutputFinding(t *testing.T, got *finding.Finding, file string, buildOutput bool) {
	t.Helper()
	if got == nil {
		t.Fatalf("no missing-file finding for %s", file)
	}
	if got.Code != "missing-file" {
		t.Errorf("%s finding code = %q, want missing-file", file, got.Code)
	}
	if buildOutput {
		if got.Severity != severity.Info || !strings.Contains(got.Message, "is build output: it is absent from") || !strings.Contains(got.Message, "the repository's Git ignore rules match it") || !strings.Contains(got.Message, "build it before a workflow uses the action from this checkout") {
			t.Errorf("%s finding = %s %q, want build output information", file, got.Severity, got.Message)
		}
		return
	}
	if got.Severity.Effective() != severity.Error || !strings.Contains(got.Message, "does not exist in") {
		t.Errorf("%s finding = %s %q, want a missing file error", file, got.Severity, got.Message)
	}
}
