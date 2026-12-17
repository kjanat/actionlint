package correctness

import (
	"maps"
	"slices"

	"actionlint.kjanat.dev/v2/internal/checking/cachepolicy"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/workflowcall"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/cachegrant"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

var WorkflowCallRule = &define.Rule{
	SupportsActions: true,
	Name:            "workflow-call",
	Description:     "Validate reusable workflow references and their declared inputs and outputs",
	Category:        "correctness",
	Subcategory:     "workflows",
	MovedOptions:    []rule.MovedOption{{Option: "default-permissions", Repository: "default-workflow-permissions"}},
	Recommended:     true,
	Explanation:     "Report invalid reusable workflow references, missing or undeclared inputs and secrets, and token permission conflicts with the called workflow.",
	Help:            "Fix the reference and supply the required inputs and secrets.",
	Prepare:         define.PrepareWorkflowMetadata,
	Checks: func(c define.RuleInputs) define.Checks {
		workflow, _ := c.SourceSnapshot.WorkflowView()
		logger := reporting.Logger{Tag: "workflow-call", Writer: c.Debug}
		return WorkflowCallChecks(workflow, c.Workflows, configuration.RepositoryFacts(c.Config, c.Repository), logger.Debug)
	},
}

type workflowCallCheck struct {
	reporting.Collector
	defaultPermissions  calls.ResolvedPermissions
	workflowPermissions *definition.Permissions
	workflowCacheMode   *definition.CacheMode
	cache               *reusableworkflows.ResolvedWorkflows
	log                 func(string, ...any)
}

// WorkflowCallChecks disables debug output for a nil log.
func WorkflowCallChecks(workflow workflows.BoundWorkflow, resolvedWorkflows *reusableworkflows.ResolvedWorkflows, facts repository.Settings, log func(string, ...any)) define.Checks {
	var defaults calls.ResolvedPermissions
	if permissions, known := facts.DefaultWorkflowPermissions.Value(); known {
		defaults = calls.ResolvedPermissions{Kind: calls.PermissionsDeclared, Levels: calls.DefaultPermissionLevels(permissions.String() == "write")}
	}
	return define.Checks{
		Job: func(job workflows.BoundJob) []reporting.StepFinding {
			check := workflowCallCheck{
				workflowPermissions: workflow.Permissions, workflowCacheMode: workflow.CacheMode,
				cache: resolvedWorkflows, defaultPermissions: defaults, log: log,
			}
			check.checkJob(job)
			return check.Findings
		},
	}
}

func (rule *workflowCallCheck) debug(format string, args ...any) {
	if rule.log != nil {
		rule.log(format, args...)
	}
}

func (rule *workflowCallCheck) checkJob(n workflows.BoundJob) {
	if n.WorkflowCall == nil {
		rule.usesNamesAWorkflowFileOutsideTheWorkflowsDirectory(n.DeclaredUses)
		return
	}

	u := n.WorkflowCall.Uses
	if u == nil || u.Value == "" || u.ContainsExpression() {
		return
	}
	if _, hosted := callreferences.ParseRepositoryURL(u.Value); hosted {
		return // vendor-lock-in reports URL-form uses declarations.
	}
	if rule.usesNamesAWorkflowFileOutsideTheWorkflowsDirectory(u) {
		return
	}
	if isWorkflowFileReference(u.Value) {
		rule.checkWorkflowCall(n.WorkflowCall, n.Permissions, n.CacheMode)
		return
	}

	rule.Errorf(
		reporting.SourcePosition(u),
		"reusable workflow call %q at \"uses\" is not following the format \"owner/repo/path/to/workflow.yml@ref\", \"./path/to/workflow.yml\", nor \"$/path/to/workflow.yml\". see https://docs.github.com/en/actions/learn-github-actions/reusing-workflows for more details",
		u.Value,
	)
}

func isWorkflowFileReference(uses string) bool {
	_, local := callreferences.LocalWorkflow(uses)
	_, remote := callreferences.WorkflowRef(uses)
	return local || remote
}

func (rule *workflowCallCheck) usesNamesAWorkflowFileOutsideTheWorkflowsDirectory(u *definition.String) bool {
	if u == nil || u.ContainsExpression() || !isWorkflowFileReference(u.Value) || callreferences.WorkflowFileInWorkflowsDirectory(u.Value) {
		return false
	}
	if _, hosted := callreferences.ParseRepositoryURL(u.Value); hosted {
		return false
	}
	// GitHub rejects the calling workflow: "references to workflows must be rooted in '.github/workflows'".
	rule.Errorf(
		reporting.SourcePosition(u),
		"reusable workflow call %q at \"uses\" names a file outside \".github/workflows\". GitHub calls only a workflow file that lies directly in that directory",
		u.Value,
	)
	return true
}

func (rule *workflowCallCheck) loopOfCallsReachedFrom(called string, metadata *calls.Metadata) (closesAt string, found bool) {
	start, local := callreferences.LocalWorkflow(called)
	if !local {
		return "", false
	}
	active := map[string]bool{start: true}
	finished := map[string]bool{}
	var search func(*calls.Metadata) (string, bool)
	search = func(current *calls.Metadata) (string, bool) {
		for _, id := range slices.Sorted(maps.Keys(current.JobCacheAccess)) {
			next := current.JobCacheAccess[id].Uses
			if next == "" || finished[next] {
				continue
			}
			if active[next] {
				return next, true
			}
			active[next] = true
			if nested, err := rule.cache.LookupForCall(next); err == nil && nested != nil {
				if closesAt, found := search(nested); found {
					return closesAt, true
				}
			}
			active[next] = false
			finished[next] = true
		}
		return "", false
	}
	return search(metadata)
}

type defectBehindACall struct {
	uses                         string
	outsideTheWorkflowsDirectory bool
	rejection                    reusableworkflows.LoadRejection
}

func (rule *workflowCallCheck) defectBehind(called string, metadata *calls.Metadata) (defectBehindACall, bool) {
	visited := map[string]bool{}
	var search func(*calls.Metadata, bool) (defectBehindACall, bool)
	search = func(current *calls.Metadata, remote bool) (defectBehindACall, bool) {
		for _, id := range slices.Sorted(maps.Keys(current.WorkflowCallOfJob)) {
			next := current.WorkflowCallOfJob[id]
			if visited[next] || !isWorkflowFileReference(next) {
				continue
			}
			if _, hosted := callreferences.ParseRepositoryURL(next); hosted {
				continue
			}
			_, local := callreferences.LocalWorkflow(next)
			// A local reference in a remote workflow names a file of that remote repository and
			// revision. The local cache holds only files of the caller's repository, so skip it.
			if remote && local {
				continue
			}
			visited[next] = true
			if !callreferences.WorkflowFileInWorkflowsDirectory(next) {
				return defectBehindACall{uses: next, outsideTheWorkflowsDirectory: true}, true
			}
			if !local {
				continue
			}
			nested, err := rule.cache.LookupForCall(next)
			if rejection, rejected := rule.cache.RejectionAtLoad(next); rejected {
				return defectBehindACall{uses: next, rejection: rejection}, true
			}
			if err == nil && nested != nil {
				if defect, found := search(nested, remote || !local); found {
					return defect, true
				}
			}
		}
		return defectBehindACall{}, false
	}
	_, local := callreferences.LocalWorkflow(called)
	return search(metadata, !local)
}

func (rule *workflowCallCheck) checkWorkflowCall(call *definition.WorkflowCall, jobPerms *definition.Permissions, jobCacheMode *definition.CacheMode) {
	u := call.Uses
	m, err := rule.cache.LookupForCall(u.Value)
	if err != nil {
		// Lookup failures belong to this rule even if inference loaded them first.
		rule.Error(reporting.SourcePosition(u), err.Error())
		return
	}
	if m == nil {
		rule.debug("Skip workflow call %q since no metadata was found", u.Value)
		return
	}
	if rejection, rejected := rule.cache.RejectionAtLoad(u.Value); rejected {
		rule.Errorf(reporting.SourcePosition(u), "reusable workflow %q has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:%d, column:%d: %s", u.Value, rejection.Line, rejection.Column, rejection.Message)
	} else if defect, found := rule.defectBehind(u.Value, m); found && defect.outsideTheWorkflowsDirectory {
		rule.Errorf(reporting.SourcePosition(u), "reusable workflow %q leads to a call of %q, a file outside \".github/workflows\", and GitHub rejects the workflow that calls it", u.Value, defect.uses)
	} else if found {
		rule.Errorf(reporting.SourcePosition(u), "reusable workflow %q leads to %q, which has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:%d, column:%d: %s", u.Value, defect.uses, defect.rejection.Line, defect.rejection.Column, defect.rejection.Message)
	}

	if closesAt, found := rule.loopOfCallsReachedFrom(u.Value, m); found {
		// GitHub rejects a workflow file in a loop of workflow calls.
		if start, _ := callreferences.LocalWorkflow(u.Value); closesAt == start {
			rule.Errorf(reporting.SourcePosition(u), "reusable workflow %q is in a loop of workflow calls, and GitHub rejects a workflow file whose calls lead back to a workflow that is already running", u.Value)
		} else {
			rule.Errorf(reporting.SourcePosition(u), "reusable workflow %q leads to %q, which is in a loop of workflow calls, and GitHub rejects a workflow file whose calls lead back to a workflow that is already running", u.Value, closesAt)
		}
		return
	}

	rule.Findings = append(rule.Findings, reporting.FromDiagnostics(workflowcall.CheckArguments(call, m))...)

	rule.checkWorkflowCallPermissions(call, jobPerms, m)
	rule.Findings = append(rule.Findings, reporting.FromDiagnostics(cachepolicy.CheckCeiling(call, cachegrant.EffectiveMode(rule.workflowCacheMode, jobCacheMode), m, rule.cache, rule.debug))...)

	rule.debug("Validated reusable workflow %q", u.Value)
}

func (rule *workflowCallCheck) checkWorkflowCallPermissions(call *definition.WorkflowCall, jobPerms *definition.Permissions, m *calls.Metadata) {
	granted := calls.EffectivePermissions(rule.workflowPermissions, jobPerms, rule.defaultPermissions)

	rule.Findings = append(rule.Findings, reporting.FromDiagnostics(workflowcall.CheckPermissions(call, granted, m))...)
}
