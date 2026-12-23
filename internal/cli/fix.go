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
	"actionlint.kjanat.dev/v2/internal/results/report"
)

type fixOutcome struct {
	Written []string        `json:"written"`
	Skipped []edits.Skipped `json:"skipped"`
}

type fixTargets map[string]report.LintedFile

func linkedFixTargets(files []report.LintedFile) fixTargets {
	targets := make(fixTargets)
	for _, file := range files {
		if file.LinkedWorkflow.Target != "" {
			targets[absPath(file.Path)] = file
			if first, ok := targets[file.LinkedWorkflow.Target]; !ok || file.Path < first.Path {
				targets[file.LinkedWorkflow.Target] = file
			}
		}
	}
	return targets
}

func (targets fixTargets) target(path string) edits.Target {
	file, ok := targets[absPath(path)]
	if !ok {
		return edits.Target{Path: path}
	}
	relative, err := filepath.Rel(file.LinkedWorkflow.Repository, file.LinkedWorkflow.Target)
	// One logical name per physical workflow lets the edit planner combine
	// identical edits and reject overlapping alternatives before preview.
	return edits.Target{Path: targets[file.LinkedWorkflow.Target].Path, ReadOnly: err != nil || !filepath.IsLocal(relative)}
}

func (targets fixTargets) destination(path string) (output.Destination, error) {
	target, err := targets.resolve(path)
	if err != nil {
		return output.Destination{}, err
	}
	dest := output.Destination{Path: target}
	if file, ok := targets[path]; ok {
		dest.Verify = file.LinkedWorkflow.VerifyDestination
	}
	return dest, nil
}

// Resolve once for both the boundary check and the write. A replacement
// checkout beneath .github must never become the owner of the fix.
func (targets fixTargets) resolve(path string) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	var root string
	if file, ok := targets[path]; ok {
		if file.LinkedWorkflow.Target != target {
			return "", fmt.Errorf("fix target %s changed since discovery", path)
		}
		root = file.LinkedWorkflow.Repository
	} else {
		if repository := discovery.SelectingRepository(path); repository != "" {
			root, err = filepath.EvalSymlinks(repository)
			if err != nil {
				return "", err
			}
		}
	}
	inside := target
	if root != "" {
		inside, err = filepath.Rel(root, target)
		if err != nil || !filepath.IsLocal(inside) {
			return "", fmt.Errorf("fix target %s resolves to %s outside the repository %s", path, target, root)
		}
	}
	if slices.ContainsFunc(strings.Split(filepath.ToSlash(inside), "/"), func(element string) bool { return strings.EqualFold(element, ".git") }) {
		return "", fmt.Errorf("fix target %s resolves to %s inside Git metadata", path, target)
	}
	return target, nil
}

func previewFixes(out, log io.Writer, workingDir string, plan edits.Plan, jsonOutput, reportsInformation bool) error {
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
	if !reportsInformation {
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
		case edits.SkipSharedWorkflow:
			b.WriteString("    reason: the fix edits a shared workflow outside the repository\n")
		case edits.SkipRemoteSource:
			b.WriteString("    reason: the fix edits a remote source\n")
		case edits.SkipReviewRequired:
			fmt.Fprintf(b, "    reason: the fix is %s and needs review\n", fix.Applicability)
			fmt.Fprintf(b, "    preview: actionlint fix --diff --include-suggested %s\n", shellWord(path))
			fmt.Fprintf(b, "    apply: actionlint fix --include-suggested %s\n", shellWord(path))
		}
	}
}
