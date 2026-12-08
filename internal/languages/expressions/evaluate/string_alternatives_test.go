package evaluate

import (
	"slices"
	"strings"
	"testing"
)

func TestTemplateStringAlternatives(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"fmt command", "--allow-no-files --diff ${{ case(inputs.autofix == 'true', '--excludes .github', '') }}", []string{"--allow-no-files --diff --excludes .github", "--allow-no-files --diff "}},
		{"known true predicate", "${{ case(true, '--safe', inputs.unknown) }}", []string{"--safe"}},
		{"known false predicate", "${{ case(false, inputs.unknown, '--safe') }}", []string{"--safe"}},
		{"unknown output", "${{ case(inputs.autofix == 'true', inputs.version, '') }}", nil},
		{"invalid predicate", "${{ case('true', '--safe', '') }}", nil},
		{"duplicate outputs", "${{ case(inputs.enabled, 'a', 'a') }}", []string{"a"}},
		{"nested branch", "${{ case(inputs.a, case(inputs.b, 'a', 'b'), 'c') }}", []string{"a", "b", "c"}},
		{"multiple expressions", "${{ case(inputs.a, 'a', 'b') }}-${{ case(inputs.b, 'c', 'd') }}", []string{"a-c", "a-d", "b-c", "b-d"}},
		{"evaluated delimiters remain data", "${{ '${{ inputs.unknown }}' }}", []string{"${{ inputs.unknown }}"}},
		{"constant format", "${{ format('--option {0}', 'value') }}", []string{"--option value"}},
		{"trailing literal", "${{ case(inputs.a, 'a', 'b') }} suffix", []string{"a suffix", "b suffix"}},
		{"logical choice", "${{ inputs.a != 'true' && '--exclude=.[^/]*' || '' }}", []string{"--exclude=.[^/]*", ""}},
		{"chained logical choice", "${{ inputs.a == '1' && 'one' || inputs.a == '2' && 'two' || 'other' }}", []string{"one", "two", "other"}},
		{"falsy chosen branch", "${{ inputs.a == 'b' && '' || 'x' }}", []string{"x"}},
		{"predicate function", "${{ contains(inputs.a, 'b') && 'x' || 'y' }}", []string{"x", "y"}},
		{"negated predicate", "${{ !inputs.a && 'x' || 'y' }}", []string{"x", "y"}},
		{"status function", "${{ failure() && 'x' || 'y' }}", []string{"x", "y"}},
		{"boolean result", "${{ inputs.a == 'b' && 'x' }}", nil},
		{"boolean default", "${{ inputs.a == 'b' || 'x' }}", nil},
		{"unknown left operand", "${{ inputs.a && 'x' || 'y' }}", []string{"x", "y"}},
		{"unknown left operand with falsy branch", "${{ inputs.a && '' || 'y' }}", []string{"y"}},
		{"unknown left operand result", "${{ inputs.a || 'x' }}", nil},
		{"unknown left operand in branch", "${{ case(inputs.b == 'c', inputs.a && 'x', 'y') }}", nil},
		{"unknown branch", "${{ inputs.a == 'b' && inputs.c || 'y' }}", nil},
		{"unknown fallback", "${{ inputs.a == 'b' && 'x' || inputs.c }}", nil},
		{"object alternatives", "${{ case(inputs.a == 'x', fromJSON('{}'), fromJSON('{}')) && 'ok' || 'fallback' }}", []string{"ok"}},
		{"array alternatives", "${{ case(inputs.a == 'x', fromJSON('[]'), fromJSON('[]')) && 'ok' || 'fallback' }}", []string{"ok"}},
		{"object result", "${{ case(inputs.a == 'x', fromJSON('{}'), 'fallback') }}", nil},
		{"unterminated", "${{ case(inputs.a, 'a', 'b')", nil},
		{"budget", strings.Repeat("${{ case(inputs.a, 'a', 'b') }}", 6), nil},
		{"size budget", strings.Repeat("a", maxAlternativeBytes+1), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, complete := TemplateStringAlternatives(tc.source)
			if complete != (tc.want != nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("alternatives=%v, complete=%t; want %v", got, complete, tc.want)
			}
		})
	}
}

func TestTemplateExpressions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		want         int
		parsed       bool
	}{
		{"literal", "ci", 0, true},
		{"one expression", "${{ github.run_id }}", 1, true},
		{"expressions between literals", "a-${{ github.workflow }}-${{ github.run_id }}-b", 2, true},
		{"unparsable expression", "ci-${{ ( }}", 0, false},
		{"unterminated expression", "ci-${{ github.run_id", 0, false},
	} {
		expressions, parsed := TemplateExpressions(tc.source)
		if parsed != tc.parsed || len(expressions) != tc.want {
			t.Errorf("%s: TemplateExpressions(%q) = %d expressions, parsed %t; want %d, %t", tc.name, tc.source, len(expressions), parsed, tc.want, tc.parsed)
		}
	}
}
