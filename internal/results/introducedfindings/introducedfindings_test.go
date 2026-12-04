package introducedfindings_test

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/introducedfindings"
)

func finding(rule, path string, line, column int, text string) results.PublishedDiagnostic {
	return results.PublishedDiagnostic{
		Rule: rule, Path: path, Start: sourcetext.Position{Line: line, Column: column},
		Excerpt: results.Excerpt{Kind: results.ExcerptText, Line: text},
	}
}

func unchangedPath(path string) string { return path }

func describe(findings []results.PublishedDiagnostic) string {
	described := make([]string, 0, len(findings))
	for _, f := range findings {
		described = append(described, f.Rule+"@"+f.Path+":"+strings.TrimSpace(f.Excerpt.Line))
	}
	return strings.Join(described, ", ")
}

func TestRemoveFindingsPresentAtBaseIgnoresLineShifts(t *testing.T) {
	t.Parallel()
	base := []results.PublishedDiagnostic{
		finding("missing-permissions", "ci.yml", 3, 3, "  test:"),
		finding("script-injection", "ci.yml", 6, 23, "      - run: echo ${{ github.event.head_commit.message }}"),
	}
	current := []results.PublishedDiagnostic{
		finding("missing-permissions", "ci.yml", 4, 3, "  test:"),
		finding("script-injection", "ci.yml", 8, 23, "      - run: echo ${{ github.event.head_commit.message }}"),
		finding("script-injection", "ci.yml", 9, 23, "      - run: echo ${{ github.event.pull_request.title }}"),
	}
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, unchangedPath, base, unchangedPath)
	if removed != 2 || describe(introduced) != "script-injection@ci.yml:- run: echo ${{ github.event.pull_request.title }}" {
		t.Fatalf("introduced = [%s], removed = %d", describe(introduced), removed)
	}
}

func TestRemoveFindingsPresentAtBaseCountsRepeatedLocations(t *testing.T) {
	t.Parallel()
	base := []results.PublishedDiagnostic{finding("runner-label", "ci.yml", 4, 14, "    runs-on: linux-latest")}
	current := []results.PublishedDiagnostic{
		finding("runner-label", "ci.yml", 4, 14, "    runs-on: linux-latest"),
		finding("runner-label", "ci.yml", 9, 14, "    runs-on: linux-latest"),
	}
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, unchangedPath, base, unchangedPath)
	if removed != 1 || len(introduced) != 1 || introduced[0].Start.Line != 9 {
		t.Fatalf("introduced = %+v, removed = %d; want the second occurrence reported", introduced, removed)
	}
}

func TestRemoveFindingsPresentAtBaseKeepsOtherRulesColumnsAndFiles(t *testing.T) {
	t.Parallel()
	base := []results.PublishedDiagnostic{finding("expression", "ci.yml", 5, 20, "      - run: echo ${{ a }} ${{ b }}")}
	current := []results.PublishedDiagnostic{
		finding("script-injection", "ci.yml", 5, 20, "      - run: echo ${{ a }} ${{ b }}"),
		finding("expression", "ci.yml", 5, 30, "      - run: echo ${{ a }} ${{ b }}"),
		finding("expression", "release.yml", 5, 20, "      - run: echo ${{ a }} ${{ b }}"),
		finding("expression", "ci.yml", 5, 20, "      - run: echo ${{ a }}  ${{ b }}"),
	}
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, unchangedPath, base, unchangedPath)
	if removed != 0 || len(introduced) != len(current) {
		t.Fatalf("introduced = [%s], removed = %d; want every finding reported", describe(introduced), removed)
	}
}

func TestRemoveFindingsPresentAtBaseComparesMappedPaths(t *testing.T) {
	t.Parallel()
	base := []results.PublishedDiagnostic{finding("missing-permissions", "/tmp/base/.github/workflows/ci.yml", 3, 3, "  test:")}
	current := []results.PublishedDiagnostic{finding("missing-permissions", ".github/workflows/build.yml", 4, 3, "  test:")}
	basePath := func(path string) string {
		if path == "/tmp/base/.github/workflows/ci.yml" {
			return ".github/workflows/build.yml"
		}
		return path
	}
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, unchangedPath, base, basePath)
	if removed != 1 || len(introduced) != 0 {
		t.Fatalf("introduced = [%s], removed = %d; want the renamed file's finding removed", describe(introduced), removed)
	}
}
