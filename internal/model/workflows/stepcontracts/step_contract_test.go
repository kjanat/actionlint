package stepcontracts

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func leadingComment(line int, text string) definition.ScalarComment {
	return definition.ScalarComment{Text: text, Pos: sourcetext.Position{Line: line, Column: 9}}
}

func describeEntries(declared *DeclaredContractEntries) []string {
	if declared == nil {
		return nil
	}
	descriptions := []string{}
	for _, entry := range declared.Entries {
		descriptions = append(descriptions, fmt.Sprintf("%d:%d %s %#v", entry.Position.Line, entry.Position.Column, entry.Name, entry.ValueType))
	}
	return descriptions
}

func TestParseStepContractFromRunCommentsReadsTheIssueExample(t *testing.T) {
	t.Parallel()
	contract := ParseStepContractFromRunComments([]definition.ScalarComment{
		leadingComment(3, "# actionlint: requires env.API_TOKEN: string"),
		leadingComment(4, `# actionlint: provides env.DEPLOY_ENV: "staging" | "production"`),
		leadingComment(5, "# actionlint: outputs url: string, name: string, age: json<number>"),
	})
	if len(contract.MalformedDirectives) != 0 {
		t.Fatalf("malformed=%+v", contract.MalformedDirectives)
	}
	wantExports := []string{`4:32 DEPLOY_ENV stepcontracts.StringLiteralUnionValueType{Literals:[]string{"staging", "production"}}`}
	if got := describeEntries(contract.EnvironmentExports); !reflect.DeepEqual(got, wantExports) {
		t.Fatalf("exports=%q, want %q", got, wantExports)
	}
	wantOutputs := []string{
		"5:31 url stepcontracts.StringValueType{}",
		"5:44 name stepcontracts.StringValueType{}",
		`5:58 age stepcontracts.SerializedJSONValueType{JSONKind:"number"}`,
	}
	if got := describeEntries(contract.Outputs); !reflect.DeepEqual(got, wantOutputs) {
		t.Fatalf("outputs=%q, want %q", got, wantOutputs)
	}
}

func TestParseStepContractFromRunCommentsMergesDirectivesAndAcceptsUntypedNames(t *testing.T) {
	t.Parallel()
	contract := ParseStepContractFromRunComments([]definition.ScalarComment{
		leadingComment(1, "# shellcheck disable=SC2086"),
		leadingComment(2, "#actionlint:outputs first"),
		{Text: `# actionlint:  outputs   second: "a,b" | "c"`, Pos: sourcetext.Position{Line: 3, Column: 20}, Trailing: true},
		leadingComment(4, "# actionlint: provides env.ONE, env.two"),
	})
	if len(contract.MalformedDirectives) != 0 {
		t.Fatalf("malformed=%+v", contract.MalformedDirectives)
	}
	wantOutputs := []string{
		"2:29 first stepcontracts.StringValueType{}",
		`3:45 second stepcontracts.StringLiteralUnionValueType{Literals:[]string{"a,b", "c"}}`,
	}
	if got := describeEntries(contract.Outputs); !reflect.DeepEqual(got, wantOutputs) {
		t.Fatalf("outputs=%q, want %q", got, wantOutputs)
	}
	wantExports := []string{"4:32 ONE stepcontracts.StringValueType{}", "4:41 two stepcontracts.StringValueType{}"}
	if got := describeEntries(contract.EnvironmentExports); !reflect.DeepEqual(got, wantExports) {
		t.Fatalf("exports=%q, want %q", got, wantExports)
	}
	if _, found := contract.EnvironmentExports.Lookup("TWO"); !found {
		t.Fatal("env lookup must ignore case")
	}
	if _, found := contract.Outputs.Lookup("FIRST"); !found {
		t.Fatal("output lookup must ignore case")
	}
	if _, found := contract.Outputs.Lookup("third"); found {
		t.Fatal("output lookup found an undeclared name")
	}
}

func TestParseStepContractFromRunCommentsWithoutDirectives(t *testing.T) {
	t.Parallel()
	contract := ParseStepContractFromRunComments([]definition.ScalarComment{
		leadingComment(1, "# actionlint:ignore expression"),
		leadingComment(2, "# actionlint: outputsx url"),
		leadingComment(3, "# outputs url"),
	})
	if contract.EnvironmentExports != nil || contract.Outputs != nil || len(contract.MalformedDirectives) != 0 {
		t.Fatalf("contract=%+v, want none", contract)
	}
	var undeclared *DeclaredContractEntries
	if _, found := undeclared.Lookup("url"); found {
		t.Fatal("nil entries found a name")
	}
}

func TestParseStepContractFromRunCommentsReportsMalformedEntries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		comment, want   string
		column          int
		outputsDeclared bool
		exportsDeclared bool
	}{
		{"# actionlint: outputs", `declares no names. Use "actionlint: outputs NAME: TYPE, OTHER: TYPE"`, 11, true, false},
		{"# actionlint: provides   ", `declares no names. Use "actionlint: provides env.NAME: TYPE, env.OTHER: TYPE"`, 11, false, true},
		{"# actionlint: outputs url,", `output name "" is invalid`, 35, true, false},
		{"# actionlint: outputs 1url", `output name "1url" is invalid`, 31, true, false},
		{"# actionlint: outputs a.b", `output name "a.b" is invalid`, 31, true, false},
		{"# actionlint: provides DEPLOY_ENV", `entry "DEPLOY_ENV" must name an env variable as env.NAME`, 32, false, true},
		{"# actionlint: provides env.A-B", `env variable name "A-B" is invalid`, 32, false, true},
		{"# actionlint: outputs url: number", `entry "url" has an invalid type. "number" is not a supported type`, 31, true, false},
		{"# actionlint: outputs url: json<int>", `"json<int>" is not a supported type`, 31, true, false},
		{"# actionlint: outputs url: json<number", `"json<number" is not a supported type`, 31, true, false},
		{`# actionlint: outputs url: "a" | b`, `"\"a\" | b" is not a union of double-quoted strings`, 31, true, false},
		{`# actionlint: outputs url: "a"b"`, `is not a union of double-quoted strings`, 31, true, false},
		{`# actionlint: outputs url: "`, `is not a union of double-quoted strings`, 31, true, false},
		{"# actionlint: outputs url, URL", `declares "URL" twice. Line 7 declares it first`, 36, true, false},
		{"# actionlint: provides env.A, env.a", `declares "a" twice. Line 7 declares it first`, 39, false, true},
	} {
		t.Run(tc.comment, func(t *testing.T) {
			t.Parallel()
			contract := ParseStepContractFromRunComments([]definition.ScalarComment{leadingComment(7, tc.comment)})
			if len(contract.MalformedDirectives) != 1 {
				t.Fatalf("malformed=%+v, want one", contract.MalformedDirectives)
			}
			malformed := contract.MalformedDirectives[0]
			if !strings.Contains(malformed.Message, tc.want) || malformed.Position != (sourcetext.Position{Line: 7, Column: tc.column}) {
				t.Fatalf("malformed=%+v, want %q at 7:%d", malformed, tc.want, tc.column)
			}
			if (contract.Outputs != nil) != tc.outputsDeclared || (contract.EnvironmentExports != nil) != tc.exportsDeclared {
				t.Fatalf("contract=%+v, want outputs=%v exports=%v", contract, tc.outputsDeclared, tc.exportsDeclared)
			}
		})
	}
}

func TestIsStepContractDirective(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"actionlint: provides env.A": true,
		"actionlint:outputs url":     true,
		"actionlint: outputs":        true,
		"actionlint:\toutputs\turl":  true,
		"actionlint: outputsurl":     false,
		"actionlint: requires env.A": false,
		"actionlint:ignore outputs":  false,
		"actionlint-ignore outputs":  false,
		"outputs url":                false,
	} {
		if got := IsStepContractDirective(text); got != want {
			t.Errorf("IsStepContractDirective(%q)=%v, want %v", text, got, want)
		}
	}
}
