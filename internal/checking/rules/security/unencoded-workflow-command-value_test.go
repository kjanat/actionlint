package security

import (
	"slices"
	"testing"

	shellsyntax "mvdan.cc/sh/v3/syntax"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func TestUnencodedWorkflowCommandValuesOfBoundSteps(t *testing.T) {
	t.Parallel()
	text := func(value string) *definition.String { return &definition.String{Value: value} }
	untrusted := func(name string) *definition.Env {
		return &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text(name), Value: text("${{ github.event.issue.title }}")}}}
	}
	runPosition := &sourcetext.Position{Line: 7, Column: 14}
	for _, tc := range []struct {
		name                         string
		script, shell                string
		stepEnvironment, workflowEnv *definition.Env
		want                         int
	}{
		{name: "step environment", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: untrusted("TITLE"), want: 1},
		{name: "workflow environment", script: `echo "::warning::$TITLE"`, shell: "sh", workflowEnv: untrusted("TITLE"), want: 1},
		{name: "step overrides workflow", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text("TITLE"), Value: text("${{ github.sha }}")}}}, workflowEnv: untrusted("TITLE"), want: 0},
		{name: "different case", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: untrusted("Title"), want: 0},
		{name: "missing value", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text("TITLE")}}}, want: 0},
		{name: "invalid value expression", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text("TITLE"), Value: text("${{ github.event. }}")}}}, want: 0},
		{name: "environment expression", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Expression: text("${{ fromJSON(inputs.env) }}")}, workflowEnv: untrusted("TITLE"), want: 0},
		{name: "environment insertion", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{}, Insertions: []*definition.Env{{}}}, workflowEnv: untrusted("TITLE"), want: 0},
		{name: "powershell", script: `echo "::warning::$TITLE"`, shell: "pwsh", stepEnvironment: untrusted("TITLE"), want: 0},
		{name: "no workflow command", script: `echo "$TITLE"`, shell: "bash", stepEnvironment: untrusted("TITLE"), want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			step := &definition.Step{Env: tc.stepEnvironment, Exec: &definition.ExecRun{Run: &definition.String{Value: tc.script, Pos: runPosition}, Shell: text(tc.shell)}}
			workflow := workflows.Bind("unencoded-workflow-command", "", &definition.Workflow{Env: tc.workflowEnv, Jobs: map[string]*definition.Job{"test": {Steps: []*definition.Step{step}}}}, false, "").Workflow()
			job, _ := workflow.Job("test")
			var findings int
			for bound := range job.Steps() {
				for _, item := range UnencodedWorkflowCommandValues(bound, nil) {
					findings++
					if item.Start != *runPosition || item.End != (sourcetext.Position{}) || item.Message == "" || !item.Step.Present() {
						t.Fatalf("unmapped value lost the run position: %+v", item)
					}
				}
			}
			if findings != tc.want {
				t.Fatalf("got %d findings, want %d", findings, tc.want)
			}
		})
	}
	if findings := UnencodedWorkflowCommandValues(workflows.BoundStep{}, nil); findings != nil {
		t.Fatalf("absent step: %+v", findings)
	}
}

func TestUnencodedWorkflowCommandValues(t *testing.T) {
	t.Parallel()
	untrusted := func(name string) string {
		if name == "TITLE" || name == "BODY" {
			return "${{ github.event.issue.title }}"
		}
		return ""
	}
	for _, tc := range []struct {
		name, script string
		posix        bool
		want         []string
	}{
		{"double-quoted variable", `echo "::warning::Version '${TITLE}' is old"`, false, []string{"warning ${TITLE}"}},
		{"short variable", `echo "::error::$TITLE"`, false, []string{"error $TITLE"}},
		{"unquoted variable", `echo ::notice:: $TITLE`, false, []string{"notice $TITLE"}},
		{"properties", `echo "::error title=$TITLE::message"`, false, []string{"error $TITLE"}},
		{"separate arguments", `echo -n "::warning::" "$TITLE"`, false, []string{"warning $TITLE"}},
		{"two variables", `echo "::notice::$TITLE $BODY"`, false, []string{"notice $TITLE", "notice $BODY"}},
		{"uppercase command", `echo "::WARNING::$TITLE"`, false, []string{"warning $TITLE"}},
		{"leading whitespace", `echo "  ::debug::$TITLE"`, false, []string{"debug $TITLE"}},
		{"untrusted expression", `echo "::warning::${{ github.event.issue.title }}"`, false, []string{"warning ${{ github.event.issue.title }}"}},
		{"single-quoted expression", `echo '::warning::${{ github.event.issue.body }}'`, false, []string{"warning ${{ github.event.issue.body }}"}},
		{"expression after literal", `echo "::add-mask::x${{ github.head_ref }}y"`, false, []string{"add-mask ${{ github.head_ref }}"}},
		{"stderr", `echo "::warning::$TITLE" >&2`, false, []string{"warning $TITLE"}},
		{"stderr redirect only", `echo "::warning::$TITLE" 2>/dev/null`, false, []string{"warning $TITLE"}},
		{"input redirect", `echo "::warning::$TITLE" </dev/null`, false, []string{"warning $TITLE"}},
		{"inside condition", "if true; then\n  echo \"::warning::$TITLE\"\nfi", false, []string{"warning $TITLE"}},
		{"posix shell", `echo "::warning::$TITLE"`, true, []string{"warning $TITLE"}},
		{"command after unknown value", `echo "::notice::$(date) $TITLE"`, false, []string{"notice $TITLE"}},
		{"line after literal break", "echo \"note\n::warning::$TITLE\"", false, []string{"warning $TITLE"}},

		{"trusted variable", `echo "::warning::$OTHER"`, false, nil},
		{"trusted expression", `echo "::warning::${{ github.sha }}"`, false, nil},
		{"not a command line", `echo "Version $TITLE"`, false, nil},
		{"value before command", `echo "$TITLE ::warning::"`, false, nil},
		{"literal break ends command", "echo \"::warning::text\n$TITLE\"", false, nil},
		{"unknown command", `echo "::warn::$TITLE"`, false, nil},
		{"unclosed name", `echo "::warning:$TITLE"`, false, nil},
		{"pending name", `echo "::warning$TITLE"`, false, nil},
		{"pending colon", `echo "::warning:" "$TITLE"`, false, nil},
		{"pending prefix", `echo ":$TITLE"`, false, nil},
		{"dynamic command name", `echo "::${{ inputs.level }}::$TITLE"`, false, nil},
		{"replacement encodes", `echo "::warning::${TITLE//$'\n'/%0A}"`, false, nil},
		{"default value", `echo "::warning::${TITLE:-none}"`, false, nil},
		{"reassigned", "TITLE=\"${TITLE//%/%25}\"\necho \"::warning::$TITLE\"", false, nil},
		{"read into variable", "read -r TITLE\necho \"::warning::$TITLE\"", false, nil},
		{"loop variable", "for TITLE in a b; do echo \"::warning::$TITLE\"; done", false, nil},
		{"default assignment", ": \"${TITLE:=x}\"\necho \"::warning::$TITLE\"", false, nil},
		{"encoding command", `echo "::warning::$(encode "$TITLE")"`, false, nil},
		{"captured", `message=$(echo "::warning::$TITLE")`, false, nil},
		{"process substitution", `cat <(echo "::warning::$TITLE")`, false, nil},
		{"piped", `echo "::warning::$TITLE" | tee log`, false, nil},
		{"file", `echo "::warning::$TITLE" >> "$GITHUB_OUTPUT"`, false, nil},
		{"overwrite file", `echo "::warning::$TITLE" > log`, false, nil},
		{"all streams to file", `echo "::warning::$TITLE" &> log`, false, nil},
		{"stdout to other descriptor", `echo "::warning::$TITLE" 1>&3`, false, nil},
		{"printf", `printf '::warning::%s\n' "$TITLE"`, false, nil},
		{"escape sequence", `echo -e "::warning::\n$TITLE"`, false, nil},
		{"single-quoted escape", `echo '::warning::\n' "$TITLE"`, false, nil},
		{"ansi-c quoting", `echo $'::warning::' "$TITLE"`, false, nil},
		{"locale quoting", `echo $"::warning::$TITLE"`, false, nil},
		{"echo without arguments", `echo`, false, nil},
		{"shell syntax error", `echo "::warning::$TITLE`, false, nil},
		{"expression syntax error", `echo "::warning::${{ github.event. }}"`, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			variant := shellsyntax.LangBash
			if tc.posix {
				variant = shellsyntax.LangPOSIX
			}
			var got []string
			for _, value := range unencodedWorkflowCommandValues(tc.script, variant, untrusted) {
				got = append(got, value.command+" "+tc.script[value.first:value.last])
				if value.source == "" {
					t.Fatalf("value without source: %+v", value)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
