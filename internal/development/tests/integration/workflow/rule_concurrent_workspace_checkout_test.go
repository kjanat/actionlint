package workflow_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/results"
)

func TestConcurrentWorkspaceCheckoutProbes(t *testing.T) {
	t.Parallel()
	want := map[string][]int{
		"01-bg-checkout-then-run.yaml":                 {8},
		"02-parallel-checkout-path-dot-slash-dot.yaml": {9},
		"03-parallel-github-workspace-path.yaml":       {9},
		"04-parallel-sha-pinned.yaml":                  {9},
		"05-parallel-sparse-workspace.yaml":            {9},
		"06-bg-wait-by-id-ok.yaml":                     nil,
		"07-bg-wait-other-id.yaml":                     {8},
		"08-bg-wait-all-ok.yaml":                       nil,
		"09-bg-wait-case.yaml":                         nil,
		"10-parallel-if-false.yaml":                    nil,
		"11-two-path-checkouts-ok.yaml":                nil,
		"12-sequential-ok.yaml":                        nil,
		"13-path-empty-string.yaml":                    {9},
		"14-path-trailing-slash-dotdot.yaml":           {9},
		"15-bg-path-checkout-then-workspace.yaml":      {12},
		"16-bg-no-id.yaml":                             {8},
		"17-uppercase-uses.yaml":                       {9},
		"18-wait-list.yaml":                            nil,
		"19-parallel-workspace-and-run.yaml":           {9},
		"20-path-dollar-workspace-env.yaml":            nil,
		"21-bg-then-parallel.yaml":                     {8},
		"22-cancel.yaml":                               nil,
		"24-fd2-redirect.yaml":                         {8},
		"25-fd1-redirect.yaml":                         {8},
		"26-exec-redirect.yaml":                        {8},
		"27-dup-stderr-fp.yaml":                        nil,
		"28-comment-fp.yaml":                           nil,
		"29-quoted-fp.yaml":                            nil,
		"30-test-compare-fp.yaml":                      nil,
		"31-arith-fp.yaml":                             nil,
		"32-home-fp.yaml":                              nil,
		"33-workspace-env.yaml":                        {8},
		"34-heredoc.yaml":                              {8},
		"35-touch.yaml":                                nil,
		"36-if-and-false-fp.yaml":                      nil,
		"37-redirect-in-subshell.yaml":                 {8},
		"38-runner-temp-fp.yaml":                       nil,
		"39-noclobber-heredoc-var.yaml":                {8},
		"40-wd-github-workspace.yaml":                  {8},
		"41-tilde-fp.yaml":                             nil,
		"42-container-workspace.yaml":                  {9},
		"50-braced.yaml":                               {8},
		"51-quoted-var-only.yaml":                      {8},
		"52-dotdot-out-fp.yaml":                        nil,
		"53-reassigned-fp.yaml":                        nil,
		"54-tee-append.yaml":                           {8},
		"55-lowercase-fp.yaml":                         nil,
		"56-dotdot-back-in.yaml":                       {8},
		"60-quoted-var-suffix.yaml":                    {8},
		"61-quoted-braced-suffix.yaml":                 {8},
		"62-unknown-runner.yaml":                       {8},
		"63-windows-bash.yaml":                         {8},
		"64-windows-drive-fp.yaml":                     nil,
		"65-dup-out-file.yaml":                         {8},
		"66-dup-stderr-fp.yaml":                        nil,
		"67-uncalled-fn-cd.yaml":                       {8},
		"68-called-fn-cd-fp.yaml":                      nil,
		"69-called-fn-redirect.yaml":                   {8},
		"70-prefix-assign.yaml":                        {8},
		"71-readwrite-open.yaml":                       {8},
		"72-computed-cmd.yaml":                         {8},
		"73-windows-backslash-fp.yaml":                 nil,
		"80-assign-after-write.yaml":                   {8},
		"81-unset-after-write.yaml":                    {8},
		"82-cd-after-write.yaml":                       {8},
		"83-subshell-assign.yaml":                      {8},
		"84-subshell-cd.yaml":                          {8},
		"85-export-before-fp.yaml":                     nil,
		"86-cd-before-fp.yaml":                         nil,
		"87-pipeline-cd.yaml":                          {8},
		"90-fn-cd-called-after-write.yaml":             {8},
		"91-fn-cd-called-before-fp.yaml":               nil,
		"92-fn-subshell-body.yaml":                     {8},
		"93-bg-cd.yaml":                                {8},
		"94-loop-cd-fp.yaml":                           nil,
		"95-pushd-popd.yaml":                           {8},
		"96-cd-back-dash.yaml":                         {8},
		"97-cd-github-workspace.yaml":                  {8},
		"98-cd-github-workspace-sub.yaml":              {8},
		"100-sub-up-one.yaml":                          {8},
		"101-sub-up-two-fp.yaml":                       nil,
		"102-sub-dotdot.yaml":                          {8},
		"104-or-exit.yaml":                             {8},
		"106-pushd-ws-sub.yaml":                        {8},
		"108-export-then-cd-fp.yaml":                   nil,
		"109-dash-to-tmp-fp.yaml":                      nil,
		"110-dash-to-start.yaml":                       {8},
		"111-wd-sub-cd-dotdot.yaml":                    {8},
		"112-wd-sub-cd-dot-slash.yaml":                 {8},
		"113-cd-tmp-dotdot-fp.yaml":                    nil,
		"120-root-up-and-back-fp.yaml":                 nil,
		"121-sibling-subdir.yaml":                      {8},
		"122-pushd-dotdot.yaml":                        {8},
		"123-cd-dot.yaml":                              {8},
		"124-leave-and-name-fp.yaml":                   nil,
		"125-tmp-wd-dotdot-fp.yaml":                    nil,
		"130-linux-drive-like.yaml":                    {8},
		"131-linux-backslash-name.yaml":                {8},
		"133-windows-backslash-sub.yaml":               {8},
		"134-windows-backslash-up-fp.yaml":             nil,
		"135-windows-other-drive-fp.yaml":              nil,
		"137-unknown-backslash-fp.yaml":                nil,
		"138-macos-colon.yaml":                         {8},
		"139-windows-cd-backslash.yaml":                nil,
		"140-windows-checkout-dot-backslash.yaml":      {9},
		"141-linux-checkout-dot-backslash-fp.yaml":     nil,
		"142-linux-backslash-single-quoted.yaml":       {8},
		"144-windows-backslash-single-quoted.yaml":     {8},
		"146-linux-dquote-escaped-backslash.yaml":      {8},
		"147-linux-dquote-plain.yaml":                  {8},
		"148-windows-dquote-escaped-backslash.yaml":    {8},
		"149-windows-unquoted-escaped-backslash.yaml":  {8},
		"150-dq-kept-backslash.yaml":                   {8},
		"151-escaped-tilde.yaml":                       {8},
		"152-tilde-home-fp.yaml":                       nil,
		"153-dq-tilde.yaml":                            {8},
		"154-dq-glob.yaml":                             {8},
		"155-sq-brace.yaml":                            {8},
		"156-brace-ambiguous-fp.yaml":                  nil,
		"157-ansi-c-quote.yaml":                        {8},
		"158-line-continuation.yaml":                   {8},
		"159-ws-suffix-escaped.yaml":                   {8},
		"160-ansi-dotdot-fp.yaml":                      nil,
		"161-ansi-octal-root-fp.yaml":                  nil,
		"162-ansi-control-char.yaml":                   {8},
		"163-ansi-dot-slash.yaml":                      {8},
		"164-ansi-sub-up-up-fp.yaml":                   nil,
		"165-ansi-nul-truncates.yaml":                  {8},
		"167-ansi-invalid-utf8.yaml":                   {8},
		"170-if-true-cd-fp.yaml":                       nil,
		"171-if-false-cd.yaml":                         {8},
		"172-cond-and-cd-fp.yaml":                      nil,
		"173-pipe-last-cd.yaml":                        {8},
		"174-lastpipe-cd-fp.yaml":                      nil,
		"175-cd-shadowed.yaml":                         {8},
		"176-local-ws-in-fn.yaml":                      {8},
		"177-source-fp.yaml":                           nil,
		"178-heredoc-cmdsubst-cd.yaml":                 {8},
		"179-while-false-cd.yaml":                      {8},
		"181-command-cd-fp.yaml":                       nil,
		"182-builtin-cd-ws.yaml":                       {8},
		"183-not-false-and-cd-fp.yaml":                 nil,
		"184-exit-before-write-fp.yaml":                nil,
		"186-fn-defined-after-call.yaml":               {8},
		"187-recursion-fp.yaml":                        nil,
		"188-if-both-branches-ws.yaml":                 {8},
		"189-if-both-branches-same.yaml":               {8},
		"190-if-cd-same-as-start.yaml":                 {8},
		"191-until-true-cd.yaml":                       {8},
		"192-exit-in-if-fp.yaml":                       nil,
		"193-if-noop-dynamic-cond.yaml":                {8},
		"194-if-noop-literal-cond.yaml":                {8},
		"195-if-cd-ws-literal-cond.yaml":               {8},
		"196-and-cd-ws.yaml":                           {8},
		"197-cd-ws-then-write.yaml":                    {8},
		"198-bracket-test-literal.yaml":                {8},
		"199-echo-dynamic-arg.yaml":                    {8},
		"200-double-bracket.yaml":                      {8},
	}
	dir := filepath.Join("internal", "development", "tests", "integration", "workflow", "testdata", "concurrent_workspace_checkout")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(want) {
		t.Fatalf("%d probe files, want %d", len(entries), len(want))
	}
	for _, entry := range entries {
		expected, listed := want[entry.Name()]
		if !listed {
			t.Fatalf("probe %s has no expected result", entry.Name())
		}
		t.Run(entry.Name(), func(t *testing.T) {
			t.Parallel()
			source, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			var lines []int
			for _, finding := range testutil.WorkflowDiagnosticsWithOptions(t, string(source), "lint: {experimental: true}", checking.Options{}) {
				if finding.Rule == "concurrent-workspace-checkout" {
					lines = append(lines, finding.Start.Line)
				}
			}
			if !slices.Equal(lines, expected) {
				t.Fatalf("finding lines=%v, want %v", lines, expected)
			}
		})
	}
}

func TestConcurrentWorkspaceCheckoutSelectionAndSuppression(t *testing.T) {
	t.Parallel()
	const workflow = "on: push\npermissions: {}\njobs:\n  build:\n    timeout-minutes: 5\n    runs-on: ubuntu-latest\n    steps:\n      - parallel:\n          - uses: actions/checkout@v6%s\n          - uses: actions/checkout@v6\n            with: { repository: octo-org/wiki, path: wiki }\n"
	for _, tc := range []struct {
		name, config, comment, severity string
		strict                          bool
	}{
		{"default", "", "", "", false},
		{"strict", "", "", "", true},
		{"enabled", "lint: {rules: {suspicious: {concurrent-workspace-checkout: on}}}", "", "warning", false},
		{"experimental", "lint: {experimental: true}", "", "warning", false},
		{"configured error", "lint: {rules: {suspicious: {concurrent-workspace-checkout: error}}}", "", "error", false},
		{"suppressed", "lint: {rules: {suspicious: {concurrent-workspace-checkout: on}}}", " # ignore[concurrent-workspace-checkout]", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings := slices.DeleteFunc(
				testutil.WorkflowDiagnosticsWithOptions(t, fmt.Sprintf(workflow, tc.comment), tc.config, checking.Options{Presets: configuration.Presets{Strict: tc.strict}}),
				func(finding results.Diagnostic) bool { return finding.Rule == "unpinned-reference" },
			)
			if tc.severity == "" {
				if len(findings) != 0 {
					t.Fatalf("unexpected findings: %+v", findings)
				}
				return
			}
			if len(findings) != 1 || findings[0].Rule != "concurrent-workspace-checkout" || string(findings[0].Severity) != tc.severity || findings[0].Start.Line != 9 || findings[0].Start.Column != 19 {
				t.Fatalf("unexpected findings: %+v", findings)
			}
		})
	}
}
