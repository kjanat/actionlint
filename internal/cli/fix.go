package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/displaypath"
	"actionlint.kjanat.dev/v2/internal/input/discovery"
	"actionlint.kjanat.dev/v2/internal/output"
	"actionlint.kjanat.dev/v2/internal/results/edits"
)

type fixOutcome struct {
	Written []string        `json:"written"`
	Skipped []edits.Skipped `json:"skipped"`
}

func checkFixTargets(plan edits.Plan) error {
	for _, change := range plan.Changes {
		target, err := filepath.EvalSymlinks(change.Path)
		if err != nil {
			return err
		}
		inside := target
		if root := discovery.RepositoryRoot(filepath.Dir(change.Path)); root != "" {
			physicalRoot, err := filepath.EvalSymlinks(root)
			if err != nil {
				return err
			}
			inside, err = filepath.Rel(physicalRoot, target)
			if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) {
				return fmt.Errorf("fix target %s resolves to %s outside the repository %s", change.Path, target, root)
			}
		}
		if slices.ContainsFunc(strings.Split(filepath.ToSlash(inside), "/"), func(element string) bool { return strings.EqualFold(element, ".git") }) {
			return fmt.Errorf("fix target %s resolves to %s inside Git metadata", change.Path, target)
		}
	}
	return nil
}

func previewFixes(out, log io.Writer, workingDir string, plan edits.Plan, jsonOutput, quiet bool) error {
	if jsonOutput {
		return output.WriteJSONRecord(out, plan)
	}
	for _, change := range plan.Changes {
		name := displaypath.FromDirectory(workingDir, change.Path)
		oldName, newName := filepath.ToSlash(name), filepath.ToSlash(name)
		if !filepath.IsAbs(name) {
			oldName, newName = "a/"+oldName, "b/"+newName
		}
		if err := output.WriteUnifiedDiff(out, oldName, newName, change.Before, change.After); err != nil {
			return err
		}
	}
	if quiet {
		return nil
	}
	var b strings.Builder
	if len(plan.Changes) == 0 {
		b.WriteString("No fixes to preview.\n")
	}
	writeSkippedFixes(&b, workingDir, plan.Skipped)
	_, err := io.WriteString(log, b.String())
	return err
}

func writeFixOutcome(w io.Writer, workingDir string, outcome fixOutcome, jsonOutput bool) error {
	if jsonOutput {
		if outcome.Written == nil {
			outcome.Written = []string{}
		}
		return output.WriteJSONRecord(w, map[string]fixOutcome{"fix": outcome})
	}
	var b strings.Builder
	for _, path := range outcome.Written {
		fmt.Fprintf(&b, "Fixed %s\n", displaypath.FromDirectory(workingDir, path))
	}
	if len(outcome.Written) == 0 {
		b.WriteString("No fixes written.\n")
	}
	writeSkippedFixes(&b, workingDir, outcome.Skipped)
	_, err := io.WriteString(w, b.String())
	return err
}

func writeSkippedFixes(b *strings.Builder, workingDir string, skipped []edits.Skipped) {
	if len(skipped) == 0 {
		return
	}
	noun := "fixes"
	if len(skipped) == 1 {
		noun = "fix"
	}
	fmt.Fprintf(b, "Skipped %d %s:\n", len(skipped), noun)
	for _, fix := range skipped {
		path := displaypath.FromDirectory(workingDir, fix.Path)
		rule := fix.Rule
		if fix.Code != "" {
			rule += "/" + fix.Code
		}
		fmt.Fprintf(b, "  %s:%d:%d %s: %s\n", path, fix.Start.Line, fix.Start.Column, rule, fix.Description)
		for _, edit := range fix.Edits {
			location := ""
			if edit.Path != fix.Path {
				location = displaypath.FromDirectory(workingDir, edit.Path) + ":"
			}
			fmt.Fprintf(b, "    replace %s%d:%d-%d:%d with %s\n", location, edit.Start.Line, edit.Start.Column, edit.End.Line, edit.End.Column, strconv.Quote(edit.Replacement))
		}
		switch fix.Reason {
		case edits.SkipRemoteSource:
			b.WriteString("    reason: the fix edits a remote source\n")
		case edits.SkipReviewRequired:
			fmt.Fprintf(b, "    reason: the fix is %s and needs review\n", fix.Applicability)
			fmt.Fprintf(b, "    preview: actionlint fix --diff --include-suggested %s\n", shellWord(path))
			fmt.Fprintf(b, "    apply: actionlint fix --include-suggested %s\n", shellWord(path))
		}
	}
}
