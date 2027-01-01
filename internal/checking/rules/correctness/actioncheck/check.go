package actioncheck

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/constantcondition"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/identifier"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/messages"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

type validator struct {
	standalone *actionmeta.Metadata
	metadata   *actionmeta.Metadata
	content    []byte
	errs       []*finding.Finding
	advisories bool
	files      actionmeta.ReferencedFiles
	lifecycle  actionmeta.LifecycleContext
}

func CheckWithAdvisories(meta *actionmeta.Metadata, caller *sourcetext.Position, files actionmeta.ReferencedFiles, context actionmeta.LifecycleContext) []*finding.Finding {
	rule := validator{advisories: true, files: files, lifecycle: context}
	rule.checkLocalActionMetadata(meta, caller)
	return rule.errs
}

func StandaloneWithAdvisories(meta *actionmeta.Metadata, files actionmeta.ReferencedFiles, context actionmeta.LifecycleContext) []*finding.Finding {
	rule := validator{files: files, standalone: meta, advisories: true, lifecycle: context}
	rule.checkLocalActionMetadata(meta, &sourcetext.Position{Line: 1, Column: 1})
	return rule.errs
}

func (rule *validator) expressionFindings(s string, bare bool, place expressionPlace, inputs calls.Inputs) []actionmeta.ExpressionProblem {
	read := actionmeta.ReadExpressions(s, bare, place.field, inputs)
	return append(read.Problems, expressionSemanticFindings(read.Expressions, place, rule.advisories)...)
}

func (rule *validator) Error(pos *sourcetext.Position, code actionmeta.ProblemCode, message string) {
	ruleName, diagnosticCode := ProblemRule(code)
	item := finding.At(pos, ruleName, message)
	item.Code = diagnosticCode
	rule.errs = append(rule.errs, item)
}

// GitHub evaluates format() with an argument that no placeholder uses and ignores the argument.
func problemSeverity(code actionmeta.ProblemCode) severity.Severity {
	if code == actionmeta.CodeUnusedFormatArgument {
		return severity.Warning
	}
	return ""
}

func (rule *validator) Errorf(pos *sourcetext.Position, code actionmeta.ProblemCode, format string, args ...any) {
	rule.Error(pos, code, fmt.Sprintf(format, args...))
}

// Check validates a manifest reached from a workflow call site.
func Check(meta *actionmeta.Metadata, caller *sourcetext.Position, files actionmeta.ReferencedFiles) []*finding.Finding {
	rule := validator{files: files}
	rule.checkLocalActionMetadata(meta, caller)
	return rule.errs
}

// Standalone validates a manifest's declarations at their own source positions.
func Standalone(meta *actionmeta.Metadata, files actionmeta.ReferencedFiles) []*finding.Finding {
	rule := validator{files: files, standalone: meta}
	rule.checkLocalActionMetadata(meta, &sourcetext.Position{Line: 1, Column: 1})
	return rule.errs
}

func Inputs(metadata actionmeta.Definition, exec *definition.ExecAction, description string) []*finding.Finding {
	if !metadata.Present() {
		return nil
	}
	rule := validator{}
	rule.checkAction(metadata, exec, description)
	return rule.errs
}

func (rule *validator) missingRunsProp(pos *sourcetext.Position, prop, ty, action, path string) {
	rule.metadataValueErrorf(pos, []string{"runs"}, actionmeta.CodeMissingField, `%q is required in "runs" section because %q is a %s action. the action is defined at %q`, prop, action, ty, path)
}

func (rule *validator) checkInvalidRunsProps(pos *sourcetext.Position, r *actionmeta.Runs, ty, action, path string, props []string) {
	for _, prop := range props {
		invalid := prop == "main" && r.Main != "" ||
			prop == "pre" && r.Pre != "" ||
			prop == "pre-if" && r.PreIf != "" ||
			prop == "post" && r.Post != "" ||
			prop == "post-if" && r.PostIf != "" ||
			prop == "steps" && len(r.Steps) > 0 ||
			prop == "image" && r.Image != "" ||
			prop == "pre-entrypoint" && r.PreEntrypoint != "" ||
			prop == "entrypoint" && r.Entrypoint != "" ||
			prop == "post-entrypoint" && r.PostEntrypoint != "" ||
			prop == "args" && r.Args != nil ||
			prop == "env" && r.Env != nil

		if invalid {
			rule.metadataDeclarationErrorf(pos, []string{"runs", prop}, actionmeta.CodeUnexpectedField, `%q is not allowed in "runs" section because %q is a %s action. the action is defined at %q`, prop, action, ty, path)
		}
	}
}

func (rule *validator) checkRunsFileExists(file, dir, prop, name string, fallback *sourcetext.Position) {
	pos := rule.metadataFieldPosition(fallback, "runs", prop)
	f := filepath.FromSlash(file)
	if f == "" {
		return
	}
	availability := rule.files.Lookup(file)
	var message string
	switch availability {
	case actionmeta.FileMissing:
		message = fmt.Sprintf(`file %q does not exist in %q. it is specified at %q key in "runs" section in %q action`, f, dir, prop, name)
	case actionmeta.FileMissingMatchedByGitIgnoreRules:
		message = fmt.Sprintf(`file %q is build output: it is absent from %q and the repository's Git ignore rules match it. it is specified at %q key in "runs" section in %q action. build it before a workflow uses the action from this checkout, and commit it to the refs that other repositories use`, f, dir, prop, name)
	default:
		return
	}
	if meta := rule.metadata; meta != nil && meta.Root != nil {
		position := actionMetadataValuePosition(meta, pos, "runs", prop)
		rule.metadataErrorfAt(meta, position.Line, position.Column, nil, actionmeta.CodeMissingFile, "%s", message)
		rule.attachMetadataDeclarationSuppressionOrigin(rule.errs[len(rule.errs)-1])
	} else {
		rule.metadataValueErrorf(fallback, []string{"runs", prop}, actionmeta.CodeMissingFile, "%s", message)
	}
	if availability == actionmeta.FileMissingMatchedByGitIgnoreRules {
		rule.errs[len(rule.errs)-1].Severity = severity.Info
	}
}

func (rule *validator) checkLocalDockerActionRuns(r *actionmeta.Runs, dir, name string, pos *sourcetext.Position) {
	switch {
	case r.Image == "":
		rule.missingRunsProp(pos, "image", "Docker", name, dir)
	case actionmeta.ImageIsDockerfile(r.Image):
		rule.checkRunsFileExists(r.Image, dir, "image", name, pos)
	case !strings.HasPrefix(strings.ToLower(r.Image), "docker://"):
		// The runner pulls such an image for a ./path call. ActionManager.cs throws NotSupportedException
		// for it while it sets up a job that calls the action by owner/repository@ref.
		rule.metadataValueErrorf(pos, []string{"runs", "image"}, actionmeta.CodeInvalidDockerfile, `"image" key names the registry image %q without the docker:// prefix in %q action, and a call through owner/repository@ref fails when the job sets up. write it as "docker://%s". the action is defined at %q`, r.Image, name, r.Image, dir).Severity = severity.Warning
	}
	rule.checkInvalidRunsProps(pos, r, "Docker", name, dir, []string{"main", "pre", "post", "steps"})
}

func (rule *validator) checkLocalCompositeActionRuns(meta *actionmeta.Metadata, pos *sourcetext.Position) {
	r := &meta.Runs
	if r.Steps == nil {
		rule.missingRunsProp(pos, "steps", "Composite", meta.Name, meta.Dir())
	}
	ids := map[string]bool{}
	for i, s := range r.Steps {
		if s.ID != nil && s.ID.Value != "" {
			id := s.ID.Value
			switch {
			case !identifier.Valid(id) || len(id) >= 100 || strings.HasPrefix(id, "__"):
				rule.compositeStepErrorfAt(meta, i, s.ID.Position.Line, s.ID.Position.Column, nil, actionmeta.CodeInvalidStepID, "has invalid ID %q; IDs must start with a letter or _, contain only alphanumeric characters, - or _, be shorter than 100 characters, and must not start with __", id)
			case ids[strings.ToLower(id)]:
				rule.compositeStepErrorfAt(meta, i, s.ID.Position.Line, s.ID.Position.Column, nil, actionmeta.CodeDuplicateStepID, "has duplicate ID %q; step IDs are case insensitive", id)
			}
			ids[strings.ToLower(id)] = true
		}
		rule.checkCompositeActionStep(meta, s, i)
	}
	rule.checkInvalidRunsProps(pos, r, "Composite", meta.Name, meta.Dir(), []string{"main", "pre", "pre-if", "post", "post-if", "image", "pre-entrypoint", "entrypoint", "post-entrypoint", "args", "env"})
	rule.checkCompositeActionOutputValues(meta, pos)
}

// https://docs.github.com/en/actions/reference/workflows-and-actions/metadata-syntax#outputsoutput_idvalue
func (rule *validator) checkCompositeActionOutputValues(meta *actionmeta.Metadata, pos *sourcetext.Position) {
	_, outputs := actionmeta.FirstMappingEntryNamed(actionmeta.Node(meta.Root), "outputs")
	if outputs == nil || outputs.Kind != codec.MappingNode {
		return
	}
	for i := 0; i+1 < len(outputs.Content); i += 2 {
		name, output := actionmeta.Key(outputs.Content[i]), actionmeta.Node(outputs.Content[i+1])
		if output == nil || output.Kind != codec.MappingNode || compositeOutputHasValue(output) {
			continue
		}
		rule.metadataDeclarationErrorf(
			pos,
			[]string{"outputs", name},
			actionmeta.CodeMissingField,
			`"value" is required in output %q because %q is a composite action. the action is defined at %q`,
			name, meta.Name, meta.Dir(),
		).Severity = severity.Warning
	}
}

func compositeOutputHasValue(output *codec.Node) bool {
	key, _ := actionmeta.FirstMappingEntryNamed(output, "value")
	return key != nil
}

func (rule *validator) compositeStepError(meta *actionmeta.Metadata, s *actionmeta.CompositeStep, idx int, code actionmeta.ProblemCode, message string) {
	rule.compositeStepErrorfAt(meta, idx, s.Position.Line, s.Position.Column, nil, code, "%s", message)
}

func (rule *validator) compositeStepValueErrorf(meta *actionmeta.Metadata, s *actionmeta.CompositeStep, idx int, key string, code actionmeta.ProblemCode, format string, args ...any) {
	position := s.Position
	if _, value := actionmeta.FirstMappingEntryNamed(actionmeta.Node(s.Node), key); value != nil {
		position = sourcetext.Position{Line: value.Line, Column: value.Column}
	}
	rule.compositeStepErrorfAt(meta, idx, position.Line, position.Column, nil, code, format, args...)
}

func (rule *validator) compositeStepErrorfAt(meta *actionmeta.Metadata, idx, line, col int, end *sourcetext.Position, code actionmeta.ProblemCode, format string, args ...any) {
	m := fmt.Sprintf(format, args...)
	rule.compositeStepFindingAt(meta, idx, line, col, end, code, fmt.Sprintf(`"runs.steps[%d]" in metadata of %q action %s`, idx, meta.Name, m))
}

func (rule *validator) compositeStepFindingAt(meta *actionmeta.Metadata, idx, line, col int, end *sourcetext.Position, code actionmeta.ProblemCode, message string) {
	ruleName, diagnosticCode := ProblemRule(code)
	err := finding.At(&sourcetext.Position{Line: line, Column: col}, ruleName, message)
	err.Path = meta.Path()
	err.Code = diagnosticCode
	err.Severity = problemSeverity(code)
	err.Source.Content = rule.content
	err.EndAt(end)
	err.IgnoreOrigin = stepIgnoreOrigin(meta, idx)
	rule.errs = append(rule.errs, err)
}

func stepIgnoreOrigin(meta *actionmeta.Metadata, idx int) *workflows.IgnoreOrigin {
	if idx >= 0 && idx < len(meta.Runs.Steps) {
		step := meta.Runs.Steps[idx]
		origin := &workflows.IgnoreOrigin{}
		if step.ID != nil {
			origin.StepID = step.ID.Value
		}
		if step.StepName != nil {
			origin.StepName = step.StepName.Value
		}
		if step.Uses != nil {
			origin.Uses = *step.Uses
		}
		for _, value := range []*string{&origin.StepID, &origin.StepName, &origin.Uses} {
			if literal := syntax.LiteralExpressionValue(*value); literal != nil {
				*value = *literal
			}
		}
		return origin
	}
	return nil
}

func (rule *validator) metadataErrorfAt(meta *actionmeta.Metadata, line, col int, end *sourcetext.Position, code actionmeta.ProblemCode, format string, args ...any) {
	ruleName, diagnosticCode := ProblemRule(code)
	err := finding.Errorf(&sourcetext.Position{Line: line, Column: col}, ruleName, format, args...)
	err.Path = meta.Path()
	err.Code = diagnosticCode
	err.Severity = problemSeverity(code)
	err.Source.Content = rule.content
	err.EndAt(end)
	err.IgnoreOrigin = &workflows.IgnoreOrigin{Metadata: true}
	rule.errs = append(rule.errs, err)
}

func (rule *validator) checkActionInputDefaults(meta *actionmeta.Metadata) {
	for _, kv := range meta.InputDefaults {
		for _, v := range rule.expressionFindings(kv.Value.Value, false, expressionPlace{field: inputDefaultField, moment: contexts.ActionInputDefault}, meta.Inputs) {
			pos := actionmeta.ExpressionPosition(meta, &kv.Value, v.Offset)
			if unsetContextProperty(v.Code) {
				rule.metadataErrorfAt(meta, pos.Line, pos.Column, actionmeta.ExpressionEndPosition(meta, &kv.Value, v), v.Code, "%s", v.Message)
				continue
			}
			message := v.Message
			switch {
			case v.Context != "":
				message = fmt.Sprintf(
					`uses context %q which is not available in input defaults. available contexts are %s%s`,
					v.Context, messages.Quotes(actionmeta.AllowedContexts(inputDefaultField)),
					compositeStepFallbackHint(meta, kv, v.Context),
				)
			case v.Code == actionmeta.CodeUnknownProperty:
				message = "references an unknown property: " + v.Message
			}
			rule.metadataErrorfAt(
				meta, pos.Line, pos.Column, actionmeta.ExpressionEndPosition(meta, &kv.Value, v), v.Code,
				`default value of input %q in metadata of %q action %s`, kv.Name, meta.Name, message,
			)
			if v.Context == "" {
				continue
			}
			if fix, ok := compositeStepFallbackFix(meta, kv); ok {
				rule.errs[len(rule.errs)-1].Fixes = []results.Fix{fix}
			}
		}
	}
}

func (rule *validator) checkCompositeActionStep(meta *actionmeta.Metadata, s *actionmeta.CompositeStep, idx int) {
	if !s.IsMapping {
		rule.compositeStepError(meta, s, idx, actionmeta.CodeInvalidStep, `must be a mapping with "run" or "uses" key`)
		return
	}

	hasRun, hasUses := s.HasKey("run"), s.HasKey("uses")
	switch {
	case hasRun && hasUses:
		rule.compositeStepError(meta, s, idx, actionmeta.CodeConflictingStepKind, `cannot have both "run" and "uses" keys`)
	case hasRun:
		if s.Run == nil {
			rule.compositeStepValueErrorf(meta, s, idx, "run", actionmeta.CodeInvalidFieldType, `must have a string value at "run" key`)
		}
		if !s.HasKey("shell") {
			rule.compositeStepError(meta, s, idx, actionmeta.CodeMissingShell, `requires "shell" key since it has "run" key`)
		} else if s.Shell == nil {
			rule.compositeStepValueErrorf(meta, s, idx, "shell", actionmeta.CodeInvalidFieldType, `must have a string value at "shell" key`)
		}
	case hasUses:
		if s.Uses == nil {
			rule.compositeStepValueErrorf(meta, s, idx, "uses", actionmeta.CodeInvalidFieldType, `must have a string value at "uses" key`)
		} else if *s.Uses == "" {
			rule.compositeStepValueErrorf(meta, s, idx, "uses", actionmeta.CodeInvalidReference, `has empty "uses" value`)
		} else if u, _, _ := strings.Cut(*s.Uses, "@"); strings.HasSuffix(u, ".yml") || strings.HasSuffix(u, ".yaml") {
			rule.compositeStepValueErrorf(meta, s, idx, "uses", actionmeta.CodeReusableWorkflow, `cannot call reusable workflow %q at "uses" key`, *s.Uses)
		}
	default:
		rule.compositeStepError(meta, s, idx, actionmeta.CodeMissingStepKind, `requires either "run" or "uses" key`)
	}

	rule.checkCompositeActionStepExprs(meta, s, idx)
}

func (rule *validator) checkCompositeActionStepExprs(meta *actionmeta.Metadata, s *actionmeta.CompositeStep, idx int) {
	report := func(key, field string, v *actionmeta.ExprString, bare bool) {
		if v == nil {
			return
		}
		for _, violation := range rule.expressionFindings(v.Value, bare, compositeStepPlace(meta, idx, key, field), meta.Inputs) {
			pos := actionmeta.ExpressionPosition(meta, v, violation.Offset)
			end := actionmeta.ExpressionEndPosition(meta, v, violation)
			if unsetContextProperty(violation.Code) {
				rule.compositeStepFindingAt(meta, idx, pos.Line, pos.Column, end, violation.Code, violation.Message)
			} else if ctx := violation.Context; ctx != "" {
				rule.compositeStepErrorfAt(
					meta, idx, pos.Line, pos.Column, end, violation.Code,
					`uses context %q at %q key which is not available in a composite action. %s`,
					ctx, key, compositeStepContextHint(ctx),
				)
			} else {
				rule.compositeStepErrorfAt(meta, idx, pos.Line, pos.Column, end, violation.Code, `%s at %q key`, violation.Message, key)
			}
		}
	}

	report("if", "if", s.If, true)
	report("run", "run", s.Run, false)
	report("working-directory", "working-directory", s.WorkingDirectory, false)
	report("name", "name", s.StepName, false)
	report("shell", "shell", s.Shell, false)
	report("continue-on-error", "continue-on-error", s.ContinueOnError, false)
	report("with", "with", s.WithExpression, false)
	report("env", "env", s.EnvExpression, false)
	for _, kv := range s.With {
		report(`with.`+kv.Name, "with.*", &kv.Value, false)
	}
	for _, kv := range s.Env {
		report(`env.`+kv.Name, "env.*", &kv.Value, false)
	}
}

func compositeStepContextHint(ctx string) string {
	switch ctx {
	case "secrets":
		return "pass secrets to the action as inputs instead"
	case "vars":
		return "the runner does not provide the vars context to actions; pass the values as inputs instead"
	case "needs":
		return "the needs context is only available in workflow jobs"
	default:
		return "see https://docs.github.com/en/actions/reference/workflows-and-actions/contexts for details"
	}
}

func (rule *validator) checkLocalJavaScriptActionRuns(r *actionmeta.Runs, dir, name string, pos *sourcetext.Position) {
	if r.Main == "" {
		rule.missingRunsProp(pos, "main", "JavaScript", name, dir)
	} else {
		rule.checkRunsFileExists(r.Main, dir, "main", name, pos)
	}

	rule.checkRunsFileExists(r.Pre, dir, "pre", name, pos)
	rule.checkRunsFileExists(r.Post, dir, "post", name, pos)

	rule.checkInvalidRunsProps(pos, r, "JavaScript", name, dir, []string{"steps", "image", "pre-entrypoint", "entrypoint", "post-entrypoint", "args", "env"})
}

func (rule *validator) checkLifecycleConditions(meta *actionmeta.Metadata) {
	_, runs := actionmeta.FirstMappingEntryNamed(actionmeta.Node(meta.Root), "runs")
	script := map[string]string{"pre": meta.Runs.Pre, "post": meta.Runs.Post}
	scriptKeySuffix := ""
	if strings.EqualFold(meta.Runs.Using, "docker") {
		script = map[string]string{"pre": meta.Runs.PreEntrypoint, "post": meta.Runs.PostEntrypoint}
		scriptKeySuffix = "-entrypoint"
	}
	for _, condition := range [...]struct {
		key, schemaPath, stage string
		withoutScript          actionmeta.ProblemCode
	}{
		{"pre-if", actionmeta.PreIfField, "pre", actionmeta.CodePreIfWithoutPre},
		{"post-if", actionmeta.PostIfField, "post", actionmeta.CodePostIfWithoutPost},
	} {
		schemaPath := condition.schemaPath
		_, node := actionmeta.FirstMappingEntryNamed(runs, condition.key)
		if node == nil || node.Kind != codec.ScalarNode || node.Tag == "!!null" || node.Value == "" {
			continue
		}
		if script[condition.stage] == "" {
			scriptKey := condition.stage + scriptKeySuffix
			// The runner reads the condition and runs a pre or post step only for an action that names its script (ActionManifestManager.cs, ActionManager.cs, ActionRunner.cs).
			rule.metadataErrorfAt(meta, node.Line, node.Column, nil, condition.withoutScript, "the runner evaluates runs.%s only for an action with runs.%s, and \"runs\" has no %q. add runs.%s, or remove runs.%s", condition.key, scriptKey, scriptKey, scriptKey, condition.key)
		}
		rule.checkConstantLifecycleCondition(meta, condition.key, node)
		if node.Tag != "!!str" {
			continue
		}
		value := &actionmeta.ExprString{Value: node.Value, Position: sourcetext.Position{Line: node.Line, Column: node.Column}}
		for _, v := range rule.expressionFindings(value.Value, true, expressionPlace{field: schemaPath, moment: contexts.ActionCondition}, meta.Inputs) {
			pos := actionmeta.ExpressionPosition(meta, value, v.Offset)
			message := v.Message
			if v.Context != "" {
				message = fmt.Sprintf("uses context %q which is not available. available contexts are %s", v.Context, messages.Quotes(actionmeta.AllowedContexts(schemaPath)))
			}
			if !unsetContextProperty(v.Code) {
				message = fmt.Sprintf("%s at %q in action metadata", message, schemaPath)
			}
			rule.metadataErrorfAt(meta, pos.Line, pos.Column, actionmeta.ExpressionEndPosition(meta, value, v), v.Code, "%s", message)
		}
	}
}

// The runner reads pre-if and post-if as bare conditions, and the manifest schema takes no ${{ }} there.
func (rule *validator) checkConstantLifecycleCondition(meta *actionmeta.Metadata, key string, node *codec.Node) {
	if strings.Contains(node.Value, "${{") {
		return
	}
	verdict, text := constantcondition.Of(node.Value)
	if verdict == constantcondition.AlwaysTruthy {
		rule.metadataErrorfAt(meta, node.Line, node.Column, nil, actionmeta.CodeConstantCondition, "constant expression %q in runs.%s is always truthy. remove runs.%s", text, key, key)
	}
	if verdict == constantcondition.AlwaysFalsy {
		rule.metadataErrorfAt(meta, node.Line, node.Column, nil, actionmeta.CodeConstantCondition, "constant expression %q in runs.%s is always falsy. the %s step of the action never runs", text, key, strings.TrimSuffix(key, "-if"))
	}
}

func (rule *validator) checkLocalActionInputs(meta *actionmeta.Metadata, pos *sourcetext.Position) {
	for _, i := range meta.Inputs {
		if i.Deprecated && i.DeprecationMessage == "" {
			rule.metadataValueErrorf(
				pos,
				[]string{"inputs", i.Name, "deprecationMessage"},
				actionmeta.CodeEmptyDeprecationMessage,
				"input %q is deprecated but \"deprecationMessage\" is empty in metadata of %q action at %q",
				i.Name,
				meta.Name,
				meta.Path(),
			)
		}
	}
}

// https://docs.github.com/en/actions/reference/workflows-and-actions/metadata-syntax#inputsinput_id
func (rule *validator) checkActionIdentifiers(meta *actionmeta.Metadata, pos *sourcetext.Position) {
	for _, declared := range []struct {
		section, kind string
		code          actionmeta.ProblemCode
		names         []string
	}{
		{"inputs", "input", actionmeta.CodeInvalidInputID, meta.Inputs.Names()},
		{"outputs", "output", actionmeta.CodeInvalidOutputID, meta.Outputs.Names()},
	} {
		for _, name := range declared.names {
			if name == "" || identifier.Valid(name) {
				continue
			}
			rule.metadataDeclarationErrorf(
				pos,
				[]string{declared.section, name},
				declared.code,
				"invalid %s ID %q in metadata of %q action at %q. %s ID must start with a letter or _ and contain only alphanumeric characters, -, or _",
				declared.kind, name, meta.Name, meta.Path(), declared.kind,
			).Severity = severity.Warning
		}
	}
}

func (rule *validator) checkLocalActionRuns(meta *actionmeta.Metadata, caller *sourcetext.Position) {
	pos := rule.metadataFieldPosition(caller, "runs", "using")
	r := &meta.Runs
	using := strings.ToLower(r.Using)
	switch using {
	case "":
		if r.Plugin == "" {
			rule.metadataValueErrorf(caller, []string{"runs"}, actionmeta.CodeMissingField, `"runs.using" is missing in local action %q defined at %q`, meta.Name, meta.Dir())
		}
	case "docker":
		rule.checkLocalDockerActionRuns(r, meta.Dir(), meta.Name, pos)
		rule.checkLifecycleConditions(meta)
	case "composite":
		rule.checkLocalCompositeActionRuns(meta, pos)
	default:
		if _, ok := actionmeta.Runtimes[using]; !ok {
			rule.metadataValueErrorf(caller, []string{"runs", "using"}, actionmeta.CodeRuntimeUnsupported, `invalid runner name %q at runs.using in %q action defined at %q. valid runners are %s. see https://docs.github.com/en/actions/creating-actions/metadata-syntax-for-github-actions#runs`, r.Using, meta.Name, meta.Dir(), actionmeta.ValidRuntimes())
			return
		}
		if problem := actionmeta.RuntimeProblem(using, rule.lifecycle); problem.Code != "" {
			rule.runtimeFinding(actionMetadataValuePosition(rule.standalone, pos, "runs", "using"), problem, fmt.Sprintf("update runs.using in local action %q to a current runtime", meta.Name))
			item := rule.errs[len(rule.errs)-1]
			if called := rule.calledMetadataWithSource(); called != nil {
				item.Start = *actionMetadataValuePosition(called, pos, "runs", "using")
				item.Path, item.Source.Content, item.IgnoreOrigin = called.Path(), rule.content, &workflows.IgnoreOrigin{Metadata: true}
			}
			rule.attachMetadataDeclarationSuppressionOrigin(item)
		}

		// Validate JavaScript fields even when the runtime declaration has a finding.
		if strings.HasPrefix(using, "node") {
			rule.checkLocalJavaScriptActionRuns(r, meta.Dir(), meta.Name, pos)
			rule.checkLifecycleConditions(meta)
		}
	}
}

func (rule *validator) checkLocalActionMetadata(meta *actionmeta.Metadata, caller *sourcetext.Position) {
	rule.metadata = meta
	if text, ok := meta.Text(); ok {
		rule.content = []byte(text)
	}
	rule.checkActionMetadataSchema(meta)
	if meta.Branding.Icon != "" {
		if _, ok := brandingIcons[strings.ToLower(meta.Branding.Icon)]; !ok {
			rule.metadataValueErrorf(
				caller,
				[]string{"branding", "icon"},
				actionmeta.CodeBrandingIcon,
				"incorrect icon name %q at branding.icon in metadata of %q action at %q. see the official document to know the exhaustive list of supported icons: https://docs.github.com/en/actions/creating-actions/metadata-syntax-for-github-actions#brandingicon",
				meta.Branding.Icon,
				meta.Name,
				meta.Path(),
			)
		}
	}
	if meta.Branding.Color != "" {
		if _, ok := brandingColors[strings.ToLower(meta.Branding.Color)]; !ok {
			// GitHub loads and runs an action with an unknown branding color.
			rule.metadataValueErrorf(
				caller,
				[]string{"branding", "color"},
				actionmeta.CodeBrandingColor,
				"incorrect color %q at branding.color in metadata of %q action at %q. see the official document to know the exhaustive list of supported colors: https://docs.github.com/en/actions/creating-actions/metadata-syntax-for-github-actions#brandingcolor",
				meta.Branding.Color,
				meta.Name,
				meta.Path(),
			).Severity = severity.Warning
		}
	}
	rule.checkLocalActionInputs(meta, caller)
	rule.checkActionIdentifiers(meta, caller)
	rule.checkActionInputDefaults(meta)
	rule.checkLocalActionRuns(meta, caller)
}

var reNewlineWithIndent = regexp.MustCompile(`\s*\r?\n\s*`)

func (rule *validator) checkAction(meta actionmeta.Definition, exec *definition.ExecAction, description string) {
	inputs := workflows.ResolvedInputs(exec)
	known := inputs.Complete()
	for key := range inputs.KeyedEntries() {
		name, scalar := key.ScalarString()
		if !scalar {
			continue
		}
		id := strings.ToLower(name)
		position := key.Origin().Span.Start
		pos := &position
		m, ok := meta.Input(id)
		if !ok && meta.ManifestSelectsContainerCommandField(id) {
			rule.errs = append(rule.errs, finding.Errorf(pos, "container-action-override-precedence", "the runner uses runs.%s from the action manifest in preference to with.%s for the container command", id, name))
		}
		if !ok {
			if meta.AcceptsUndeclaredInput(id) {
				continue
			}
			rule.Errorf(
				pos,
				actionmeta.CodeUnknownInput,
				"input %q is not defined in action %s. available inputs are %s",
				name,
				description,
				messages.SortedQuotes(meta.AvailableInputNames()),
			)
		} else if m.Deprecated {
			msg := fmt.Sprintf(
				"avoid using deprecated input %q in action %s",
				name,
				description,
			)
			d := reNewlineWithIndent.ReplaceAllString(strings.TrimRight(m.DeprecationMessage, ". "), " ")
			if d != "" {
				msg += ": " + d
			}
			rule.Error(pos, actionmeta.CodeDeprecatedInput, msg)
		}
	}

	if !known {
		return
	}
	supplied := func(id string) bool { return inputs.Lookup(id).State() != value.Missing }
	for _, i := range meta.MissingRequiredInputs(supplied) {
		rule.Errorf(
			sourcetext.NilUnlessPresent(exec.Uses.Position()),
			actionmeta.CodeRequiredInput,
			"missing input %q which is required by action %s. all required inputs are %s",
			i.Name,
			description,
			messages.SortedQuotes(meta.RequiredInputNames()),
		)
	}
}

func (rule *validator) checkActionMetadataSchema(meta *actionmeta.Metadata) {
	validation := actionmeta.Validate(meta)
	problems := validation.Problems
	if rule.advisories {
		problems = append(problems, validation.Advisories...)
	}
	for _, field := range validation.ExpressionFields {
		items := expressionSemanticFindings(field.Expressions, metadataPlace(meta, field.SchemaPath), rule.advisories)
		if containerRunsField(field.SchemaPath) {
			items = append(items, undeclaredInputFindings(field.Expressions, field.SchemaPath, actionmeta.NewDefinition(meta).AvailableInputNames())...)
		}
		for _, item := range items {
			position := actionmeta.ExpressionPosition(meta, &field.Value, item.Offset)
			end := actionmeta.ExpressionEndPosition(meta, &field.Value, item)
			message := item.Message
			if !unsetContextProperty(item.Code) {
				message = fmt.Sprintf("%s at %q in action metadata", message, field.FieldPath)
			}
			problem := actionmeta.MetadataProblem{Path: meta.Path(), Code: item.Code, Message: message, Start: *position}
			if end != nil {
				problem.End = *end
			}
			problems = append(problems, problem)
		}
	}
	for _, requirement := range validation.ExpressionResultTypeRequirements {
		if expressionResultTypeMismatch(requirement) {
			problems = append(problems, actionmeta.MetadataProblem{Path: meta.Path(), Code: actionmeta.CodeInvalidFieldType, Message: fmt.Sprintf("%s at \"%s\" in action metadata", requirement.Message, requirement.FieldPath), Start: requirement.Start})
		}
	}
	for _, problem := range problems {
		ruleName, diagnosticCode := ProblemRule(problem.Code)
		item := finding.FromDiagnostic(results.Diagnostic{
			Rule: ruleName, Code: diagnosticCode, Path: problem.Path,
			Message: problem.Message, Start: problem.Start, End: problem.End,
		})
		item.Severity = problemSeverity(problem.Code)
		if replacement := problem.Replacement; replacement != nil {
			kind := applicability.Safe
			if problem.Code == actionmeta.CodeMisspelledActionMetadataKey {
				kind = applicability.Suggested
			}
			item.Fixes = []results.Fix{results.ReplacementFix("Rename key to "+replacement.Text, kind, *replacement)}
		}
		if problem.Code == actionmeta.CodeExtraKey || problem.Code == actionmeta.CodeNonBooleanRequired {
			item.Severity = severity.Warning
		}
		item.Source.Content = rule.content
		item.IgnoreOrigin = &workflows.IgnoreOrigin{Metadata: true}
		if problem.StepIndex != nil {
			item.IgnoreOrigin = stepIgnoreOrigin(meta, *problem.StepIndex)
		}
		rule.errs = append(rule.errs, item)
	}
}

func (rule *validator) metadataDeclarationErrorf(fallback *sourcetext.Position, fields []string, code actionmeta.ProblemCode, format string, args ...any) *finding.Finding {
	if meta := rule.calledMetadataWithSource(); meta != nil {
		position := actionMetadataFieldPosition(meta, fallback, fields...)
		rule.metadataErrorfAt(meta, position.Line, position.Column, nil, code, format, args...)
	} else {
		rule.Errorf(rule.metadataFieldPosition(fallback, fields...), code, format, args...)
	}
	item := rule.errs[len(rule.errs)-1]
	rule.attachMetadataDeclarationSuppressionOrigin(item)
	return item
}

func (rule *validator) calledMetadataWithSource() *actionmeta.Metadata {
	if rule.standalone != nil || rule.metadata == nil || rule.content == nil {
		return nil
	}
	return rule.metadata
}

func (rule *validator) metadataValueErrorf(fallback *sourcetext.Position, fields []string, code actionmeta.ProblemCode, format string, args ...any) *finding.Finding {
	if meta := rule.calledMetadataWithSource(); meta != nil {
		position := actionMetadataValuePosition(meta, fallback, fields...)
		rule.metadataErrorfAt(meta, position.Line, position.Column, nil, code, format, args...)
	} else {
		rule.Errorf(actionMetadataValuePosition(rule.standalone, fallback, fields...), code, format, args...)
	}
	item := rule.errs[len(rule.errs)-1]
	rule.attachMetadataDeclarationSuppressionOrigin(item)
	return item
}

func (rule *validator) attachMetadataDeclarationSuppressionOrigin(item *finding.Finding) {
	if rule.standalone != nil || rule.metadata == nil {
		return
	}
	item.MetadataDeclarationSuppressionOrigin = &results.SuppressionOrigin{
		Path:  rule.metadata.Path(),
		Lines: sourcetext.LineRange{First: item.Start.Line, Last: item.Start.Line},
	}
}

func (rule *validator) metadataFieldPosition(fallback *sourcetext.Position, fields ...string) *sourcetext.Position {
	return actionMetadataFieldPosition(rule.standalone, fallback, fields...)
}

func actionMetadataFieldPosition(meta *actionmeta.Metadata, fallback *sourcetext.Position, fields ...string) *sourcetext.Position {
	if meta == nil {
		return fallback
	}
	node := actionmeta.Node(meta.Root)
	pos := &sourcetext.Position{Line: 1, Column: 1}
	for _, field := range fields {
		key, value := actionmeta.FirstMappingEntryNamed(node, field)
		if key == nil {
			break
		}
		pos = &sourcetext.Position{Line: key.Line, Column: key.Column}
		node = value
	}
	return pos
}

func actionMetadataValuePosition(meta *actionmeta.Metadata, fallback *sourcetext.Position, fields ...string) *sourcetext.Position {
	if meta == nil {
		return fallback
	}
	node := actionmeta.Node(meta.Root)
	for _, field := range fields {
		key, value := actionmeta.FirstMappingEntryNamed(node, field)
		if key == nil || value == nil {
			return actionMetadataFieldPosition(meta, fallback, fields...)
		}
		node = value
	}
	return &sourcetext.Position{Line: node.Line, Column: node.Column}
}

func ProblemRule(code actionmeta.ProblemCode) (ruleName, diagnosticCode string) {
	switch code {
	case actionmeta.CodeCoercion, actionmeta.CodeStringCondition, actionmeta.CodeJoinLiteral, actionmeta.CodeSwappedStartsWithEndsWithArguments, actionmeta.CodeCollectionComparison, actionmeta.CodeObjectStringComparison:
		ruleName = string(code)
	case actionmeta.CodeEmptyContextProperty, actionmeta.CodeForeignContextProperty, actionmeta.CodeOwnStepEnvironment, actionmeta.CodeActionStepEnvironment:
		ruleName = unsetContextPropertyRule
	case actionmeta.CodeInvalidJSON, actionmeta.CodeFormatPlaceholder, actionmeta.CodeUnusedFormatArgument, actionmeta.CodeJSONMemberCollision, actionmeta.CodeExpressionCall:
		ruleName = "expression-call"
	case actionmeta.CodeConstantCondition:
		ruleName = "if-cond"
	case actionmeta.CodeExpressionSyntax:
		ruleName = "expression-syntax"
	case actionmeta.CodeExpressionContext:
		ruleName = "context-availability"
	case actionmeta.CodeExpressionReference, actionmeta.CodeUnknownProperty:
		ruleName = "expression-reference"
	case actionmeta.CodeExpressionType:
		ruleName = "expression-type"
	case actionmeta.CodeInvalidStepID, actionmeta.CodeDuplicateStepID, actionmeta.CodeInvalidInputID, actionmeta.CodeInvalidOutputID:
		ruleName = "id"
	case actionmeta.CodeMissingShell:
		ruleName = "shell-name"
	case actionmeta.CodeInvalidReference:
		ruleName = "invalid-action-reference"
	case actionmeta.CodeReusableWorkflow:
		ruleName = "workflow-call"
	case actionmeta.CodeMissingFile:
		ruleName = "missing-file"
	case actionmeta.CodeInvalidDockerfile:
		ruleName = "invalid-dockerfile"
	case actionmeta.CodeRuntimeUnsupported, actionmeta.CodeRuntimeRemoved, actionmeta.CodeRuntimeDeprecated:
		ruleName = "action-runtime"
	case actionmeta.CodePreIfWithoutPre, actionmeta.CodePostIfWithoutPost:
		ruleName = "action-lifecycle-condition"
	case actionmeta.CodeBrandingIcon, actionmeta.CodeBrandingColor:
		ruleName = "action-branding"
	case actionmeta.CodeEmptyDeprecationMessage:
		ruleName = "action-input-deprecation"
	case actionmeta.CodeUnknownInput, actionmeta.CodeDeprecatedInput, actionmeta.CodeRequiredInput, actionmeta.CodeMisspelledActionMetadataKey:
		ruleName = string(code)
	case actionmeta.CodeMetadataRead:
		ruleName = "action-metadata-read"
	default:
		if !code.Structural() {
			panic(fmt.Sprintf("unclassified action metadata problem code %q", code))
		}
		ruleName = "syntax-check"
	}
	return ruleName, string(code)
}
