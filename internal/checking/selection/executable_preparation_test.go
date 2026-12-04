package selection_test

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/define"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/executor/registration"
	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"
)

func TestExecutableIndexPreparation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, level string
		failure     error
		unavailable bool
	}{
		{name: "available", level: "on"},
		{name: "disabled", level: "off"},
		{name: "missing index", level: "on", failure: fs.ErrNotExist, unavailable: true},
		{name: "access denied", level: "on", failure: fs.ErrPermission},
		{name: "cancellation", level: "on", failure: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			indexPath := filepath.Join(root, ".git", "index")
			rules := checking.ConfigurationRules()
			config, err := rules.ParseConfig([]byte("lint: {rules: {correctness: {executable-bit: " + tc.level + "}}}"))
			if err != nil {
				t.Fatal(err)
			}
			loads := 0
			var recorded []string
			snapshot := execution.NewIndexSnapshot(indexPath, map[string]string{"script.sh": "100644"}, tc.failure)
			input := define.RuleInputs{
				Rules: rules, Config: config, Context: t.Context(), ProjectRoot: root,
				Reader: files.New(t.Context(), nil, func(path string) { recorded = append(recorded, path) }),
				Index: func(_ context.Context, path string) *execution.IndexSnapshot {
					if path != root {
						t.Fatalf("loaded wrong repository: %s", path)
					}
					loads++
					return snapshot
				},
			}
			native, found := registration.Find("executable-bit")
			if !found || native.Prepare == nil || native.Enabled == nil {
				t.Fatal("executable-bit has no preparation")
			}
			if enabled := native.Enabled(input); enabled != (tc.level != "off") {
				t.Fatalf("executable-bit enabled=%v at level %s", enabled, tc.level)
			}
			if tc.level == "off" {
				if loads != 0 || len(recorded) != 0 {
					t.Fatal("disabled rule read the index")
				}
				return
			}
			outcome, err := native.Prepare(input)
			if tc.failure != nil && !tc.unavailable {
				if !errors.Is(err, tc.failure) {
					t.Fatalf("operation failure changed: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.unavailable {
				unavailable, ok := outcome.(define.UnavailableInputs)
				if !ok || unavailable.Reason == "" || len(recorded) != 0 {
					t.Fatalf("missing index became usable: %+v", outcome)
				}
				return
			}
			prepared, ok := outcome.(define.PreparedInputs)
			if !ok {
				t.Fatalf("inputs not supplied: %T", outcome)
			}
			if loads != 1 || !slices.Equal(recorded, []string{indexPath}) || prepared.RuleInputs.ExecutableIndex != snapshot || input.ExecutableIndex != nil {
				t.Fatalf("executable index snapshot misplaced: loads=%d recorded=%v", loads, recorded)
			}
			native.NewVisitor(prepared.RuleInputs)
			if loads != 1 {
				t.Fatal("constructor loaded the index again")
			}
		})
	}
}
