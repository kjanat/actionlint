package actioncheck_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/severity"
)

func TestActionManifestFindingsPointAtTheDefectiveValue(t *testing.T) {
	t.Parallel()
	const compositeSteps = "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n"
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"unknown runtime", "name: example\ndescription: example\nruns:\n  using: python3\n", []string{"4:10 action-runtime/runtime-unsupported"}},
		{"unknown runtime beside keys of other runtimes", "name: example\ndescription: example\nruns:\n  using: node14\n  main: missing.js\n  pre-if: true\n  steps: []\n  env:\n    NAME: value\n", []string{"4:10 action-runtime/runtime-unsupported"}},
		{"unknown runtime given as an expression", "name: example\ndescription: example\nruns:\n  using: ${{ inputs.runtime }}\n  main: index.js\n", []string{"4:10 action-runtime/runtime-unsupported", "4:10 syntax-check/expression-forbidden"}},
		{"unknown branding icon", "name: example\ndescription: example\nbranding:\n  icon: bad-icon\nruns: {using: composite, steps: []}\n", []string{"4:9 action-branding/invalid-branding-icon"}},
		{"unknown branding color", "name: example\ndescription: example\nbranding:\n  color: pink\nruns: {using: composite, steps: []}\n", []string{"4:10 action-branding/invalid-branding-color warning"}},
		{"deprecated runtime", "name: example\ndescription: example\nruns:\n  using: node16\n", []string{"4:10 action-runtime/runtime-deprecated", "4:3 syntax-check/missing-field"}},
		{"empty deprecation message", "name: example\ndescription: example\ninputs:\n  old:\n    deprecationMessage: ''\nruns: {using: composite, steps: []}\n", []string{"5:25 action-input-deprecation/empty-deprecation-message"}},
		{"empty uses", compositeSteps + "    - uses: ''\n", []string{"6:13 invalid-action-reference/invalid-reference"}},
		{"uses with a workflow file", compositeSteps + "    - uses: octo/repo/.github/workflows/reuse.yml@v1\n", []string{"6:13 workflow-call/reusable-workflow"}},
		{"uses with a sequence", compositeSteps + "    - uses: [octo/repo@v1]\n", []string{"6:13 syntax-check/invalid-field-type"}},
		{"run with a sequence", compositeSteps + "    - run: [echo]\n      shell: bash\n", []string{"6:12 syntax-check/invalid-field-type"}},
		{"shell with a sequence", compositeSteps + "    - run: echo\n      shell: [bash]\n", []string{"7:14 syntax-check/invalid-field-type"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			if got := standaloneFindingLines(meta, actionmeta.ReferencedFiles{}); !slices.Equal(got, tc.want) {
				t.Fatalf("findings = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestActionManifestLoadsLikeTheRunnerLoadsIt(t *testing.T) {
	t.Parallel()
	missingFiles := actionmeta.NewReferencedFiles(map[string]actionmeta.FileAvailability{
		"build.Dockerfile": actionmeta.FileMissing,
		"Dockerfile.dev":   actionmeta.FileMissing,
	})
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"without name and description", "runs: {using: composite, steps: []}\n", nil},
		{"pre-if without pre", "name: example\ndescription: example\nruns:\n  using: node24\n  main: index.js\n  pre-if: always()\n", []string{"6:11 action-lifecycle-condition/pre-if-without-pre"}},
		{"post-if without post", "name: example\ndescription: example\nruns:\n  using: node24\n  main: index.js\n  post-if: always()\n", []string{"6:12 action-lifecycle-condition/post-if-without-post"}},
		{"pre-if and post-if with their scripts", "name: example\ndescription: example\nruns:\n  using: node24\n  main: index.js\n  pre: index.js\n  pre-if: always()\n  post: index.js\n  post-if: always()\n", nil},
		{"pre-if without pre-entrypoint", "name: example\ndescription: example\nruns:\n  using: docker\n  image: docker://alpine:3\n  pre-if: always()\n", []string{"6:11 action-lifecycle-condition/pre-if-without-pre"}},
		{"post-if without post-entrypoint", "name: example\ndescription: example\nruns:\n  using: docker\n  image: docker://alpine:3\n  post-if: always()\n", []string{"6:12 action-lifecycle-condition/post-if-without-post"}},
		{"pre-if and post-if with their entrypoints", "name: example\ndescription: example\nruns:\n  using: docker\n  image: docker://alpine:3\n  pre-entrypoint: pre.sh\n  pre-if: always()\n  post-entrypoint: post.sh\n  post-if: always()\n", nil},
		{"self-repository reference with a ref", "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n    - uses: $/actions/setup@v1\n", nil},
		{"Dockerfile with a prefix", "name: example\ndescription: example\nruns:\n  using: docker\n  image: build.Dockerfile\n", []string{"5:10 missing-file/missing-file"}},
		{"Dockerfile with a suffix", "name: example\ndescription: example\nruns:\n  using: docker\n  image: Dockerfile.dev\n", []string{"5:10 missing-file/missing-file"}},
		{"registry image with the prefix", "name: example\ndescription: example\nruns:\n  using: docker\n  image: docker://alpine:3\n", nil},
		{"registry image without the prefix", "name: example\ndescription: example\nruns:\n  using: docker\n  image: alpine:3\n", []string{"5:10 invalid-dockerfile/invalid-dockerfile warning"}},
		{"file with another name", "name: example\ndescription: example\nruns:\n  using: docker\n  image: Containerfile\n", []string{"5:10 invalid-dockerfile/invalid-dockerfile warning"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			if got := standaloneFindingLines(meta, missingFiles); !slices.Equal(got, tc.want) {
				t.Fatalf("findings = %q, want %q", got, tc.want)
			}
		})
	}
}

func standaloneFindingLines(meta *actionmeta.Metadata, files actionmeta.ReferencedFiles) []string {
	var lines []string
	for _, finding := range actioncheck.Standalone(meta, files) {
		line := fmt.Sprintf("%d:%d %s/%s", finding.Start.Line, finding.Start.Column, finding.Rule, finding.Code)
		if finding.Severity == severity.Warning {
			line += " warning"
		}
		lines = append(lines, line)
	}
	slices.Sort(lines)
	return lines
}
