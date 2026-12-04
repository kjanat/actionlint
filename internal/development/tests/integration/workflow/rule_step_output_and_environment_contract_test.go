package workflow_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
)

const stepContractRuleEnabled = "lint: {rules: {suspicious: {step-output-and-environment-contract: on}}}"

func TestStepOutputAndEnvironmentContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, steps, config string
		want                []string
	}{
		{
			name: "undeclared output reference",
			steps: `      - id: metadata
        # actionlint: outputs url: string, age: json<number>
        run: python scripts/metadata.py
      - run: echo "$URL" "$AGE"
        env:
          URL: ${{ steps.metadata.outputs.uri }}
          AGE: ${{ fromJSON(steps.metadata.outputs.age) }}
`,
			config: stepContractRuleEnabled,
			want:   []string{"12:20 undeclared-step-output steps.metadata.outputs.uri"},
		},
		{
			name:   "nursery rule off by default",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        run: python scripts/metadata.py\n      - run: echo \"${{ steps.metadata.outputs.uri }}\"\n",
			config: "",
		},
		{
			name:   "rule off",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        run: python scripts/metadata.py\n      - run: echo \"${{ steps.metadata.outputs.uri }}\"\n",
			config: "lint: {rules: {suspicious: {step-output-and-environment-contract: off}}}",
		},
		{
			name:   "index access ignores case",
			steps:  "      - id: Metadata\n        # actionlint: outputs URL\n        run: python scripts/metadata.py\n      - run: echo \"${{ steps['metadata'].outputs['url'] }}\" \"${{ STEPS.METADATA.OUTPUTS.NAME }}\"\n",
			config: stepContractRuleEnabled,
			want:   []string{"10:66 undeclared-step-output STEPS.METADATA.OUTPUTS.NAME"},
		},
		{
			name:   "trailing comment on the run line",
			steps:  "      - id: metadata\n        run: python scripts/metadata.py # actionlint: outputs url\n      - run: echo \"${{ steps.metadata.outputs.name }}\"\n",
			config: stepContractRuleEnabled,
			want:   []string{"9:24 undeclared-step-output steps.metadata.outputs.name"},
		},
		{
			name:   "job output mapping",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        run: python scripts/metadata.py\n    outputs:\n      name: ${{ steps.metadata.outputs.name }}\n",
			config: stepContractRuleEnabled,
			want:   []string{"11:17 undeclared-step-output steps.metadata.outputs.name"},
		},
		{
			name:   "unreachable reference",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        run: python scripts/metadata.py\n      - run: echo \"${{ false && steps.metadata.outputs.name }}\"\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "step without a contract",
			steps:  "      - id: metadata\n        run: python scripts/metadata.py\n      - run: echo \"${{ steps.metadata.outputs.anything }}\"\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "contract with env exports only",
			steps:  "      - id: metadata\n        # actionlint: provides env.URL\n        run: python scripts/metadata.py\n      - run: echo \"${{ steps.metadata.outputs.anything }}\"\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "action step keeps action outputs",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        uses: docker://alpine:3\n      - run: echo \"${{ steps.metadata.outputs.anything }}\"\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "same step",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        run: echo \"${{ steps.metadata.outputs.name }}\"\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "other job",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        run: python scripts/metadata.py\n  second:\n    runs-on: ubuntu-latest\n    steps:\n      - id: metadata\n        run: python scripts/other.py\n      - run: echo \"${{ steps.metadata.outputs.name }}\"\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "step id from an expression",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        run: python scripts/metadata.py\n      - id: ${{ vars.ID }}\n        run: python scripts/other.py\n      - run: echo \"${{ steps.metadata.outputs.name }}\"\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "suppressed reference",
			steps:  "      - id: metadata\n        # actionlint: outputs url\n        run: python scripts/metadata.py\n      - run: echo \"${{ steps.metadata.outputs.name }}\" # ignore[step-output-and-environment-contract/undeclared-step-output]\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "script writes output names from variables",
			steps:  "      - id: metadata\n        # actionlint: outputs url, name\n        run: echo \"${key}=${value}\" >> \"$GITHUB_OUTPUT\"\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "malformed contract",
			steps:  "      - id: metadata\n        # actionlint: outputs url: number\n        run: python scripts/metadata.py\n",
			config: stepContractRuleEnabled,
			want:   []string{`8:31 malformed-step-contract step contract entry "url" has an invalid type. "number" is not a supported type. Use string, json<KIND> with KIND one of string, number, boolean, object, array or null, or a union of double-quoted strings such as "a" | "b"`},
		},
		{
			name:   "malformed contract with the rule off",
			steps:  "      - id: metadata\n        # actionlint: outputs url: number\n        run: python scripts/metadata.py\n",
			config: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n" + tc.steps
			var got []string
			for _, finding := range testutil.WorkflowDiagnostics(t, source, tc.config) {
				if finding.Rule != "step-output-and-environment-contract" {
					continue
				}
				if finding.Severity != "warning" {
					t.Fatalf("severity=%q, want warning: %+v", finding.Severity, finding)
				}
				subject := finding.Message
				if finding.Code == "undeclared-step-output" {
					if _, err := fmt.Sscanf(finding.Message, "%s is missing from the step contract", &subject); err != nil {
						t.Fatalf("message %q: %v", finding.Message, err)
					}
				}
				got = append(got, fmt.Sprintf("%d:%d %s %s", finding.Start.Line, finding.Start.Column, finding.Code, subject))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q\n%s", got, tc.want, source)
			}
		})
	}
}

func TestStepContractEnvironmentExportsReplaceTheGitHubEnvGuess(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, steps, config string
		want                []string
	}{
		{
			name:   "declared export covers the earlier step env",
			steps:  "      - env: { FILE: a }\n        # actionlint: provides env.FILE\n        run: echo \"FILE=${FILE}\" >> \"${GITHUB_ENV}\"\n      - name: ${{ env.FILE }}\n        run: 'true'\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "contract exports another variable",
			steps:  "      - env: { FILE: a }\n        # actionlint: provides env.OTHER\n        run: echo \"OTHER=${FILE}\" >> \"${GITHUB_ENV}\"\n      - name: ${{ env.FILE }}\n        run: 'true'\n",
			config: stepContractRuleEnabled,
			want:   []string{"10:19 step-local-env-reference"},
		},
		{
			name:  "without the nursery rule the GITHUB_ENV mention still disables the check",
			steps: "      - env: { FILE: a }\n        # actionlint: provides env.OTHER\n        run: echo \"OTHER=${FILE}\" >> \"${GITHUB_ENV}\"\n      - name: ${{ env.FILE }}\n        run: 'true'\n",
		},
		{
			name:   "contract without env exports keeps the GITHUB_ENV guess",
			steps:  "      - env: { FILE: a }\n        # actionlint: outputs url\n        run: echo \"FILE=${FILE}\" >> \"${GITHUB_ENV}\"\n      - name: ${{ env.FILE }}\n        run: 'true'\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "export covers only later steps",
			steps:  "      - env: { FILE: a }\n        run: 'true'\n      - name: ${{ env.FILE }}\n        run: 'true'\n      - name: export\n        # actionlint: provides env.FILE\n        run: echo \"FILE=a\" >> \"${GITHUB_ENV}\"\n      - name: ${{ env.FILE }}\n        run: 'true'\n",
			config: stepContractRuleEnabled,
			want:   []string{"9:19 step-local-env-reference"},
		},
		{
			name:   "shell that writes GITHUB_ENV stays a guess",
			steps:  "      - env: { FILE: a }\n        # actionlint: provides env.OTHER\n        shell: bash -c 'echo FILE=a >> $GITHUB_ENV; bash {0}'\n        run: 'true'\n      - name: ${{ env.FILE }}\n        run: 'true'\n",
			config: stepContractRuleEnabled,
		},
		{
			name:   "malformed contract keeps the GITHUB_ENV guess",
			steps:  "      - env: { FILE: a }\n        # actionlint: provides FILE\n        run: echo \"FILE=${FILE}\" >> \"${GITHUB_ENV}\"\n      - name: ${{ env.FILE }}\n        run: 'true'\n",
			config: stepContractRuleEnabled,
			want:   []string{"8:32 step-output-and-environment-contract"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n" + tc.steps
			var got []string
			for _, finding := range testutil.WorkflowDiagnostics(t, source, tc.config) {
				got = append(got, fmt.Sprintf("%d:%d %s", finding.Start.Line, finding.Start.Column, finding.Rule))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q\n%s", got, tc.want, source)
			}
		})
	}
}
