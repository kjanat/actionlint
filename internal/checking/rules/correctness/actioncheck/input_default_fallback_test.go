package actioncheck_test

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/languages/byteoffset"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

const endpointAction = `name: Endpoint probe
description: Use a caller-provided endpoint
inputs:
  endpoint:
    description: Endpoint override
    default: ${{ env.DEFAULT_ENDPOINT }}
runs:
  using: composite
  steps:
    - shell: bash
      env:
        ENDPOINT: ${{ inputs.endpoint }}
      run: printf '%s\n' "$ENDPOINT"
`

const endpointHint = `. remove the default and resolve the fallback in the composite step that reads the input, for example with "${{ inputs.endpoint || env.DEFAULT_ENDPOINT }}" in its env or with value. this step-level fallback also applies when the caller passes an empty input`

func standaloneFindings(t *testing.T, source string) []*finding.Finding {
	t.Helper()
	meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return actioncheck.Standalone(meta, actionmeta.ReferencedFiles{})
}

func soleContextFinding(t *testing.T, source string) *finding.Finding {
	t.Helper()
	var found *finding.Finding
	for _, item := range standaloneFindings(t, source) {
		if item.Code != string(actionmeta.CodeExpressionContext) {
			t.Fatalf("unexpected finding: %+v", item)
		}
		if found != nil {
			t.Fatalf("want one context finding, got another: %+v", item)
		}
		found = item
	}
	if found == nil {
		t.Fatal("want one context finding, got none")
	}
	return found
}

func applyEdits(t *testing.T, source string, fix results.Fix) string {
	t.Helper()
	type span struct {
		start, end int
		text       string
	}
	var spans []span
	for _, edit := range fix.Edits {
		start, end, err := byteoffset.Range([]byte(source), sourcetext.YAML, edit.Start, edit.End)
		if err != nil {
			t.Fatalf("edit %+v: %v", edit, err)
		}
		spans = append(spans, span{start, end, edit.Replacement})
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(b.start, a.start) })
	for _, s := range spans {
		source = source[:s.start] + s.text + source[s.end:]
	}
	return source
}

func TestCompositeInputDefaultSuggestsStepFallback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source, want string }{
		{
			name:   "plain env value",
			source: endpointAction,
			want:   strings.Replace(strings.Replace(endpointAction, "    default: ${{ env.DEFAULT_ENDPOINT }}\n", "", 1), "${{ inputs.endpoint }}", "${{ inputs.endpoint || env.DEFAULT_ENDPOINT }}", 1),
		},
		{
			name:   "optional input",
			source: strings.Replace(endpointAction, "    description: Endpoint override\n", "    description: Endpoint override\n    required: false\n", 1),
			want:   strings.Replace(strings.Replace(endpointAction, "    default: ${{ env.DEFAULT_ENDPOINT }}\n", "    required: false\n", 1), "${{ inputs.endpoint }}", "${{ inputs.endpoint || env.DEFAULT_ENDPOINT }}", 1),
		},
		{
			name:   "quoted with value and CRLF line endings",
			source: strings.ReplaceAll("name: probe\ndescription: probe\ninputs:\n  Endpoint:\n    default: \"${{ env.DEFAULT_ENDPOINT }}\"  \n    description: endpoint\nruns:\n  using: composite\n  steps:\n    - uses: example/probe@v1\n      with:\n        url: '${{ inputs.endpoint }}'\n", "\n", "\r\n"),
			want:   strings.ReplaceAll("name: probe\ndescription: probe\ninputs:\n  Endpoint:\n    description: endpoint\nruns:\n  using: composite\n  steps:\n    - uses: example/probe@v1\n      with:\n        url: '${{ inputs.endpoint || env.DEFAULT_ENDPOINT }}'\n", "\n", "\r\n"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := soleContextFinding(t, tc.source)
			if len(got.Fixes) != 1 {
				t.Fatalf("want one fix, got %+v", got.Fixes)
			}
			fix := got.Fixes[0]
			if fix.Applicability != applicability.Unsafe || !strings.Contains(fix.Description, "an empty input also falls back") {
				t.Fatalf("fix must require review and name the empty-input behavior: %+v", fix)
			}
			edited := applyEdits(t, tc.source, fix)
			if edited != tc.want {
				t.Fatalf("edited source:\n%s\nwant:\n%s", edited, tc.want)
			}
			if findings := standaloneFindings(t, edited); len(findings) != 0 {
				t.Fatalf("edited source still has findings: %+v", findings)
			}
		})
	}
}

func TestCompositeInputDefaultHintNamesTheInputAndFallback(t *testing.T) {
	t.Parallel()
	got := soleContextFinding(t, endpointAction)
	const prefix = `default value of input "endpoint" in metadata of "Endpoint probe" action uses context "env" which is not available in input defaults. available contexts are "github", "job", "matrix", "runner", "strategy"`
	if got.Message != prefix+endpointHint {
		t.Fatalf("message = %q", got.Message)
	}
}

func TestCompositeInputDefaultExplainsWithoutFix(t *testing.T) {
	t.Parallel()
	replace := func(old, replacement string) string { return strings.Replace(endpointAction, old, replacement, 1) }
	for _, tc := range []struct{ name, source, fallback string }{
		{"required input", replace("    description: Endpoint override\n", "    description: Endpoint override\n    required: true\n"), "env.DEFAULT_ENDPOINT"},
		{"second consumer", replace("      run: printf", "      if: inputs.endpoint != ''\n      run: printf"), "env.DEFAULT_ENDPOINT"},
		{"consumer in an output", replace("runs:\n", "outputs:\n  endpoint:\n    description: endpoint\n    value: ${{ inputs.endpoint }}\nruns:\n"), "env.DEFAULT_ENDPOINT"},
		{"whole inputs object", replace("      run: printf", "      working-directory: ${{ toJSON(inputs) }}\n      run: printf"), "env.DEFAULT_ENDPOINT"},
		{"consumer inside a larger value", replace("ENDPOINT: ${{ inputs.endpoint }}", "ENDPOINT: https://${{ inputs.endpoint }}"), "env.DEFAULT_ENDPOINT"},
		{"step defines the fallback variable", replace("      env:\n", "      env:\n        default_endpoint: local\n"), "env.DEFAULT_ENDPOINT"},
		{"compound default", replace("${{ env.DEFAULT_ENDPOINT }}", "${{ env.DEFAULT_ENDPOINT || 'localhost' }}"), "env.DEFAULT_ENDPOINT || 'localhost'"},
		{"default with literal text", replace("${{ env.DEFAULT_ENDPOINT }}", "https://${{ env.DEFAULT_ENDPOINT }}"), "<fallback>"},
		{"steps context", replace("${{ env.DEFAULT_ENDPOINT }}", "${{ steps.probe.outputs.url }}"), "steps.probe.outputs.url"},
		{"flow mapping input", replace("  endpoint:\n    description: Endpoint override\n    default: ${{ env.DEFAULT_ENDPOINT }}\n", "  endpoint: {description: Endpoint override, default: '${{ env.DEFAULT_ENDPOINT }}'}\n"), "env.DEFAULT_ENDPOINT"},
		{"multi-line default", replace("    default: ${{ env.DEFAULT_ENDPOINT }}\n", "    default: \"${{ env.DEFAULT_ENDPOINT\n      }}\"\n"), "env.DEFAULT_ENDPOINT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := soleContextFinding(t, tc.source)
			if len(got.Fixes) != 0 {
				t.Fatalf("unsafe rewrite offered: %+v", got.Fixes)
			}
			want := `for example with "${{ inputs.endpoint || ` + tc.fallback + ` }}" in its env or with value`
			if !strings.Contains(got.Message, want) {
				t.Fatalf("message %q lacks %q", got.Message, want)
			}
		})
	}
}

func TestInputDefaultOmitsStepFallbackOutsideCompositeSteps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source string }{
		{"docker action", "name: probe\ndescription: probe\ninputs:\n  endpoint:\n    description: endpoint\n    default: ${{ env.DEFAULT_ENDPOINT }}\nruns:\n  using: docker\n  image: docker://alpine:3\n"},
		{"secrets context", strings.Replace(endpointAction, "${{ env.DEFAULT_ENDPOINT }}", "${{ secrets.DEFAULT_ENDPOINT }}", 1)},
		{"vars context", strings.Replace(endpointAction, "${{ env.DEFAULT_ENDPOINT }}", "${{ vars.DEFAULT_ENDPOINT }}", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := soleContextFinding(t, tc.source)
			if len(got.Fixes) != 0 || strings.Contains(got.Message, "remove the default") {
				t.Fatalf("step fallback offered where steps cannot read the context: %+v", got)
			}
		})
	}
}
