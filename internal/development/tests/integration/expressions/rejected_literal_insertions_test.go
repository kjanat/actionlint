package expressions_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
	"actionlint.kjanat.dev/v2/internal/results"
)

var literalCollectionUnderInsert = regexp.MustCompile(`\$\{\{ ?insert ?\}\}['"]?: ([{\[])`)

func rejectedLiteralInsertions(source, section string) []string {
	if section == "matrix" {
		return nil
	}
	var rejected []string
	for _, match := range literalCollectionUnderInsert.FindAllStringSubmatchIndex(source, -1) {
		offset := match[2]
		kind := "mapping"
		if source[offset] == '[' {
			kind = "sequence"
		}
		line := 1 + strings.Count(source[:offset], "\n")
		column := offset - strings.LastIndex(source[:offset], "\n")
		rejected = append(rejected, fmt.Sprintf(`%d:%d: "${{ insert }}" in %q section takes an expression, and GitHub rejects a %s here`, line, column, section, kind))
	}
	return rejected
}

func isRejectedLiteralInsertion(message string) bool {
	return strings.HasPrefix(message, `"${{ insert }}" in `) && strings.Contains(message, " section takes an expression, and GitHub rejects a ")
}

func diagnosticsBesideRejectedLiteralInsertions(t *testing.T, source, section string, diagnostics []results.Diagnostic) []results.Diagnostic {
	t.Helper()
	var rejected []string
	var others []results.Diagnostic
	for _, diagnostic := range diagnostics {
		if diagnostic.Rule == "syntax-check" && isRejectedLiteralInsertion(diagnostic.Message) {
			rejected = append(rejected, fmt.Sprintf("%d:%d: %s", diagnostic.Start.Line, diagnostic.Start.Column, diagnostic.Message))
			continue
		}
		others = append(others, diagnostic)
	}
	if want := rejectedLiteralInsertions(source, section); !slices.Equal(rejected, want) {
		t.Fatalf("rejected literal insertions differ\n got: %q\nwant: %q\nin:\n%s", rejected, want, source)
	}
	return others
}

func syntaxErrorsBesideRejectedLiteralInsertions(t *testing.T, source, section string, syntaxErrors []*parser.SyntaxError) []*parser.SyntaxError {
	t.Helper()
	var rejected []string
	var others []*parser.SyntaxError
	for _, syntaxError := range syntaxErrors {
		if isRejectedLiteralInsertion(syntaxError.Message) {
			rejected = append(rejected, fmt.Sprintf("%d:%d: %s", syntaxError.Position.Line, syntaxError.Position.Column, syntaxError.Message))
			continue
		}
		others = append(others, syntaxError)
	}
	if want := rejectedLiteralInsertions(source, section); !slices.Equal(rejected, want) {
		t.Fatalf("rejected literal insertions differ\n got: %q\nwant: %q\nin:\n%s", rejected, want, source)
	}
	return others
}
