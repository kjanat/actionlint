package expressions

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
)

func expressionLengthFindings(t *testing.T, source string) []string {
	t.Helper()
	checker, workflow := newTestCheckerForSource(t, source)
	if err := workflowvisit.Visit(workflow, workflowvisit.Options{Passes: []workflowvisit.Pass{checker}}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, finding := range checker.Findings() {
		if finding.Code == "expression-exceeds-maximum-length" {
			got = append(got, fmt.Sprintf("%d:%d %s/%s %s", finding.Start.Line, finding.Start.Column, finding.Rule, finding.Code, finding.Message))
		}
	}
	return got
}

// The probes of 2026-12-10-expression-syntax-calls-and-length in actionlint-rs measured these files:
// GitHub rejected the first two at load and ran the control.
func TestExpressionLengthProbes(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][]string{
		"probe-expression-of-21001-characters.yml":                {"2:10 expression-syntax/expression-exceeds-maximum-length the expression is 21001 characters long, and GitHub rejects an expression longer than 21000 characters when it loads the workflow"},
		"probe-text-of-21000-characters-around-an-expression.yml": {"2:10 expression-syntax/expression-exceeds-maximum-length GitHub turns this text into a format() expression of 21029 characters, and it rejects an expression longer than 21000 characters when it loads the workflow"},
		"probe-expression-of-21000-characters-control.yml":        nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			source, err := os.ReadFile(filepath.Join("testdata", "expression-length", name))
			if err != nil {
				t.Fatal(err)
			}
			if got := expressionLengthFindings(t, string(source)); !slices.Equal(got, want) {
				t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

func TestExpressionLengthAroundSeveralExpressions(t *testing.T) {
	t.Parallel()
	long := "'" + strings.Repeat("x", 20999) + "'"
	for _, tc := range []struct {
		name, value string
		want        []string
	}{
		{
			name:  "first expression too long on its own",
			value: "${{ " + long + " }} and ${{ github.ref }}",
			want:  []string{"6:14 the expression is 21001 characters long"},
		},
		{
			name:  "later expression too long on its own",
			value: "${{ github.ref }} and ${{ " + long + " }}",
			want: []string{
				"6:14 GitHub turns this text into a format() expression of 21036 characters",
				"6:36 the expression is 21001 characters long",
			},
		},
		{
			name:  "two expressions without text",
			value: "${{ '" + strings.Repeat("x", 10490) + "' }}${{ '" + strings.Repeat("x", 10490) + "' }}",
			want:  []string{"6:14 GitHub turns this text into a format() expression of 21004 characters"},
		},
		{
			name:  "quotes and braces doubled in the format string",
			value: strings.Repeat("x", 20980) + "'{}${{ github.ref }}",
			want:  []string{"6:14 GitHub turns this text into a format() expression of 21011 characters"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: " + tc.value + "\n"
			got := expressionLengthFindings(t, source)
			slices.Sort(got)
			if len(got) != len(tc.want) {
				t.Fatalf("findings differ\n got: %q\nwant: %q", got, tc.want)
			}
			for i := range got {
				position, message, _ := strings.Cut(tc.want[i], " ")
				if !strings.HasPrefix(got[i], position+" expression-syntax/expression-exceeds-maximum-length "+message) {
					t.Fatalf("finding %d = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestExpressionLengthInConditions(t *testing.T) {
	t.Parallel()
	comparison := func(length int) string {
		return "github.ref == '" + strings.Repeat("x", length-len("github.ref == ''")) + "'"
	}
	for _, tc := range []struct {
		name, condition string
		want            []string
	}{
		{"job condition of 21001 characters", "    if: " + comparison(21001) + "\n", []string{"4:9 the expression is 21001 characters long"}},
		{"step condition of 21001 characters", "    steps:\n      - if: " + comparison(21001) + "\n        run: echo\n", []string{"5:13 the expression is 21001 characters long"}},
		{"step condition of 21001 characters in an expression", "    steps:\n      - if: ${{ " + comparison(21001) + " }}\n        run: echo\n", []string{"5:13 the expression is 21001 characters long"}},
		{"job condition of 21000 characters", "    if: " + comparison(21000) + "\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\njobs:\n  test:\n" + tc.condition + "    runs-on: ubuntu-latest\n"
			if !strings.Contains(tc.condition, "steps:") {
				source += "    steps:\n      - run: echo\n"
			}
			got := expressionLengthFindings(t, source)
			if len(got) != len(tc.want) {
				t.Fatalf("findings differ\n got: %q\nwant: %q", got, tc.want)
			}
			for i := range got {
				position, message, _ := strings.Cut(tc.want[i], " ")
				if !strings.HasPrefix(got[i], position+" expression-syntax/expression-exceeds-maximum-length "+message) {
					t.Fatalf("finding %d = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}
