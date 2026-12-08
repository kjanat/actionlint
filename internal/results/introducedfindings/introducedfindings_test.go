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

func locatedBy(path func(string) string) func(results.PublishedDiagnostic) introducedfindings.FindingLocation {
	return func(f results.PublishedDiagnostic) introducedfindings.FindingLocation {
		return introducedfindings.LocationOfFinding(f, path(f.Path), introducedfindings.EnclosingNodeOfFinding(f, introducedfindings.DecodedYAMLDocument{}))
	}
}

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
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, locatedBy(unchangedPath), base, locatedBy(unchangedPath))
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
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, locatedBy(unchangedPath), base, locatedBy(unchangedPath))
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
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, locatedBy(unchangedPath), base, locatedBy(unchangedPath))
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
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, locatedBy(unchangedPath), base, locatedBy(basePath))
	if removed != 1 || len(introduced) != 0 {
		t.Fatalf("introduced = [%s], removed = %d; want the renamed file's finding removed", describe(introduced), removed)
	}
}

func findingWithMessage(address, message string) results.PublishedDiagnostic {
	f := finding("required-input", "ci.yml", 10, 15, "      - uses: ./.github/actions/x")
	f.Message = message
	f.Reference = &sourcetext.Reference{Address: address}
	return f
}

func TestRemoveFindingsPresentAtBaseComparesMessageSubjects(t *testing.T) {
	t.Parallel()
	base := []results.PublishedDiagnostic{
		findingWithMessage(`jobs["a"].steps[1]`, `missing input "token" which is required by action "x". all required inputs are "token"`),
		findingWithMessage(`jobs["a"].steps[1]`, `the checkout at line 12 and the checkout at 14:7 share a workspace`),
	}
	current := []results.PublishedDiagnostic{
		findingWithMessage(`jobs["a"].steps[2]`, `missing input "environment" which is required by action "x". all required inputs are "environment", "token"`),
		findingWithMessage(`jobs["a"].steps[2]`, `missing input "token" which is required by action "x". all required inputs are "environment", "token"`),
		findingWithMessage(`jobs["a"].steps[2]`, `the checkout at line 13 and the checkout at 15:7 share a workspace`),
	}
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, locatedBy(unchangedPath), base, locatedBy(unchangedPath))
	if removed != 2 || len(introduced) != 1 || introduced[0].Message != current[0].Message {
		t.Fatalf("introduced = %+v, removed = %d; want only the environment finding reported", introduced, removed)
	}
}

func TestRemoveFindingsPresentAtBaseKeepsFindingsWithOtherDiagnosticCodes(t *testing.T) {
	t.Parallel()
	findingWithCode := func(code string) results.PublishedDiagnostic {
		f := finding("shellcheck", "ci.yml", 6, 14, "      - run: echo $A $B")
		f.Code = code
		return f
	}
	base := []results.PublishedDiagnostic{findingWithCode("SC2086")}
	current := []results.PublishedDiagnostic{findingWithCode("SC2154")}
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, locatedBy(unchangedPath), base, locatedBy(unchangedPath))
	if removed != 0 || len(introduced) != 1 || introduced[0].Code != "SC2154" {
		t.Fatalf("introduced = %+v, removed = %d; want the SC2154 finding reported", introduced, removed)
	}
}

func TestRemoveFindingsPresentAtBaseKeepsFindingsOfOtherJobs(t *testing.T) {
	t.Parallel()
	const message = `"github.event.issue.title" is potentially untrusted`
	base := []results.PublishedDiagnostic{findingWithMessage(`jobs["a"].steps[0]`, message)}
	current := []results.PublishedDiagnostic{findingWithMessage(`jobs["b"].steps[0]`, message)}
	introduced, removed := introducedfindings.RemoveFindingsPresentAtBase(current, locatedBy(unchangedPath), base, locatedBy(unchangedPath))
	if removed != 0 || len(introduced) != 1 {
		t.Fatalf("introduced = %+v, removed = %d; want the finding in the new job reported", introduced, removed)
	}
}

func TestStableAddressNamesStepsByIDOrName(t *testing.T) {
	t.Parallel()
	const workflow = `jobs:
  a:
    steps:
      - id: greet
        name: Greet
        run: echo hi
      - name: Announce
        run: echo hi
      - run: echo hi
`
	for address, want := range map[string]string{
		`jobs["a"].steps[0]`: `jobs["a"].steps[id="greet"]`,
		`jobs["a"].steps[1]`: `jobs["a"].steps[name="Announce"]`,
		`jobs["a"].steps[2]`: `jobs["a"].steps[]`,
		`jobs["a"].steps[9]`: `jobs["a"].steps[]`,
		`jobs["a"]`:          `jobs["a"]`,
		`$`:                  ``,
	} {
		if got := introducedfindings.DecodeYAMLDocument([]byte(workflow)).StableAddress(address); got != want {
			t.Errorf("StableAddress(%q) = %q, want %q", address, got, want)
		}
	}
	for _, unreadable := range []struct{ document, address, want string }{
		{"", `jobs["a"].steps[1]`, `jobs["a"].steps[]`},
		{"jobs: [", `jobs["a"].steps[1]`, `jobs["a"].steps[]`},
		{workflow, `jobs["a"]..steps[1]`, `jobs["a"]..steps[]`},
	} {
		if got := introducedfindings.DecodeYAMLDocument([]byte(unreadable.document)).StableAddress(unreadable.address); got != unreadable.want {
			t.Errorf("StableAddress(%q, %q) = %q, want the address without indices", unreadable.document, unreadable.address, got)
		}
	}
}
