package actionmeta

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprtypes"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/messages"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/keycheck"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/sourcemap"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

type actionSchemaKind uint8

const (
	actionSchemaString actionSchemaKind = iota
	actionSchemaBoolean
	actionSchemaMapping
	actionSchemaSequence
	actionSchemaUnion
)

// runsOfAnUnknownRuntime names the schema of a runs mapping whose using value selects no runtime, so its other keys have no known meaning.
const runsOfAnUnknownRuntime = "runs-of-an-unknown-runtime"

type actionSchemaDefinition struct {
	kind       actionSchemaKind
	properties map[string]string
	required   []string
	loose      string
	item       string
	variants   []string
	nonEmpty   bool
}

// Node resolves one YAML alias level without following recursive anchors.
func Node(n *codec.Node) *codec.Node {
	for n != nil && n.Kind == codec.AliasNode && n.Alias != nil && n.Alias.Kind != codec.AliasNode {
		n = n.Alias
	}
	return n
}

func Scalar(n *codec.Node) *string {
	v := actionSchemaLiteralScalar(n)
	if v != nil {
		if literal := syntax.LiteralExpressionValue(*v); literal != nil {
			return literal
		}
	}
	return v
}

func actionSchemaLiteralScalar(n *codec.Node) *string {
	n = Node(n)
	if n == nil || n.Kind != codec.ScalarNode {
		return nil
	}
	v := n.Value
	if n.Tag == "!!null" {
		v = ""
	}
	return &v
}

func (rule *schemaChecker) checkActionMetadataSchema(meta *Metadata) {
	if meta.Root == nil {
		return
	}
	// Inspect physical YAML nodes once. Alias targets already occur in this tree;
	// following aliases here would recurse through self-referential anchors.
	var checkSyntax func(*codec.Node)
	checkSyntax = func(n *codec.Node) {
		if n.Anchor != "" {
			rule.metadataErrorfAt(meta, n.Line, n.Column, nil, CodeYAMLAnchor, "YAML anchors are not supported in action metadata; remove anchor %q", n.Anchor)
		}
		if n.Kind == codec.AliasNode {
			rule.metadataErrorfAt(meta, n.Line, n.Column, nil, CodeYAMLAlias, "YAML aliases are not supported in action metadata; replace alias %q", n.Value)
		}
		if message := parser.ActionManifestYAMLTagError(n); message != "" {
			rule.metadataErrorfAt(meta, n.Line, n.Column, nil, CodeYAMLTag, "%s in action metadata", message)
		}
		for _, child := range n.Content {
			checkSyntax(child)
		}
	}
	checkSyntax(meta.Root)
	if err := parser.AdmitYAMLAliases(meta.Root); err != nil {
		return
	}
	rule.checkActionSchemaValue(meta, meta.Root, "action-root", schemaPath{}, 0, false)
	rule.checkExtraBrandingKeys(meta)
}

// https://docs.github.com/en/actions/reference/workflows-and-actions/metadata-syntax#branding
var documentedBrandingKeys = []string{"color", "icon"}

func (rule *schemaChecker) checkExtraBrandingKeys(meta *Metadata) {
	_, branding := FirstMappingEntryNamed(Node(meta.Root), "branding")
	if branding == nil || branding.Kind != codec.MappingNode {
		return
	}
	for i := 0; i+1 < len(branding.Content); i += 2 {
		key := branding.Content[i]
		name := Scalar(key)
		if name == nil || containsKey(documentedBrandingKeys, *name) {
			continue
		}
		rule.extraKeyAdvisory(meta, key, *name, "branding")
	}
}

// The runner reads "default" and "deprecationMessage" of an input and never reads "required".
// https://github.com/actions/runner/blob/b48fb9722f7a73c5ccdc6701d795c34c4158d81f/src/Runner.Worker/ActionManifestManager.cs#L521-L551
func (rule *schemaChecker) checkRequiredIsABoolean(meta *Metadata, value *codec.Node, location schemaPath) {
	value = Node(value)
	if value == nil || isBoolean(value) {
		return
	}
	message := fmt.Sprintf("the value at %q in action metadata is a %s, and a boolean is expected. write true or false", location.Display(), nonBooleanKindName(value))
	if isNull(value) {
		message = fmt.Sprintf("the value at %q in action metadata is null, and a boolean is expected. write true or false", location.Display())
	}
	if value.Kind == codec.ScalarNode && value.Tag == "!!str" {
		message = fmt.Sprintf("GitHub reads %q as a string at %q in action metadata, and a boolean is expected. write true or false", value.Value, location.Display())
	}
	rule.advisories = append(rule.advisories, MetadataProblem{
		Code: CodeNonBooleanRequired, Path: meta.Path(), Start: sourcetext.Position{Line: value.Line, Column: value.Column}, Message: message,
	})
}

func isBoolean(node *codec.Node) bool {
	return node != nil && node.Kind == codec.ScalarNode && node.Tag == "!!bool"
}

func nonBooleanKindName(node *codec.Node) string {
	if node.Kind == codec.ScalarNode {
		return "number"
	}
	return parser.NodeKindName(node.Kind)
}

func containsKey(keys []string, name string) bool {
	return slices.ContainsFunc(keys, func(key string) bool { return strings.EqualFold(key, name) })
}

func (rule *schemaChecker) extraKeyAdvisory(meta *Metadata, key *codec.Node, name, mapping string) {
	at := ""
	if mapping != "" {
		at = fmt.Sprintf(" at %q", mapping)
	}
	rule.advisories = append(rule.advisories, MetadataProblem{
		Code: CodeExtraKey, Path: meta.Path(), Start: sourcetext.Position{Line: key.Line, Column: key.Column},
		Message: fmt.Sprintf("GitHub ignores key %q%s in action metadata", name, at),
	})
}

func (rule *schemaChecker) actionSchemaError(meta *Metadata, n *codec.Node, path schemaPath, code ProblemCode, message string) {
	if path.Display() == "" {
		rule.metadataErrorfAt(meta, n.Line, n.Column, nil, code, "%s in action metadata", message)
		return
	}
	rule.metadataErrorfAt(meta, n.Line, n.Column, nil, code, "%s at \"%s\" in action metadata", message, path.Display())
}

func (rule *schemaChecker) checkActionSchemaValue(meta *Metadata, node *codec.Node, definitionName string, location schemaPath, depth int, evaluated bool) {
	rule.checkActionSchemaMappingValue(meta, node, definitionName, location, depth, evaluated, nil)
}

func (rule *schemaChecker) checkActionSchemaMappingValue(meta *Metadata, node *codec.Node, definitionName string, location schemaPath, depth int, evaluated bool, seen map[string]bool) {
	path := location.Schema()
	n := Node(node)
	if n == nil || definitionName == "any" {
		return
	}
	visit := actionSchemaVisit{node: n, definition: definitionName}
	if rule.active[visit] {
		return
	}
	if rule.active == nil {
		rule.active = make(map[actionSchemaVisit]bool)
	}
	rule.active[visit] = true
	defer delete(rule.active, visit)
	// The runner counts mappings and sequences and fails on the 101st nested collection (TemplateMemory.cs).
	if depth >= 100 && (n.Kind == codec.MappingNode || n.Kind == codec.SequenceNode) {
		rule.actionSchemaError(meta, n, location, CodeNestingDepth, "action metadata exceeds maximum nesting depth of 100")
		return
	}
	d, ok := actionMetadataSchema[definitionName]
	if definitionName == runsOfAnUnknownRuntime {
		d, ok = actionSchemaDefinition{kind: actionSchemaMapping, properties: map[string]string{"using": "non-empty-string"}, loose: "any"}, true
	}
	if !ok && definitionName != "string" {
		return
	}
	if d.kind == actionSchemaUnion {
		variant := ""
		switch definitionName {
		case "runs":
			switch strings.ToLower(meta.Runs.Using) {
			case "docker":
				variant = "container-runs"
			case "composite":
				variant = "composite-runs"
			default:
				variant = "node-runs"
				if meta.Runs.Plugin != "" && meta.Runs.Using == "" {
					variant = "plugin-runs"
				}
				if _, known := Runtimes[strings.ToLower(meta.Runs.Using)]; !known && meta.Runs.Using != "" {
					rule.checkActionSchemaMappingValue(meta, n, runsOfAnUnknownRuntime, location, depth, evaluated, seen)
					return
				}
			}
		case "composite-step":
			variant = "uses-step"
			for i := 0; i+1 < len(n.Content); i += 2 {
				key := n.Content[i].Value
				if !evaluated {
					key = Key(n.Content[i])
				}
				if strings.EqualFold(key, "run") {
					variant = "run-step"
				}
			}
		}
		if slices.Contains(d.variants, variant) {
			rule.checkActionSchemaMappingValue(meta, n, variant, location, depth, evaluated, seen)
		}
		return
	}

	if value := yamlExprString(n); !evaluated && value != nil && strings.Contains(value.Value, "${{") {
		if _, allowed := actionMetadataAvailability[path]; allowed {
			if !strings.HasPrefix(path, "runs.steps.*.") && path != "inputs.*.default" {
				for _, violation := range rule.expressionFindings(value, path, location.Display(), false, meta.Inputs) {
					message := violation.Message
					if violation.Context != "" {
						message = fmt.Sprintf("context %q is not available", violation.Context)
					}
					pos := ExpressionPosition(meta, value, violation.Offset)
					rule.metadataErrorfAt(meta, pos.Line, pos.Column, ExpressionEndPosition(meta, value, violation), violation.Code, "%s at \"%s\" in action metadata", message, location.Display())
				}
			}
			if definitionName == "step-if" {
				return // Conditions use expression truthiness, including object and array values.
			}
			if literal, known := definition.WorkflowExpressionLiteral(&definition.String{Value: value.Value}); known {
				result, err := codec.Encode(literal)
				if err != nil {
					rule.actionSchemaError(meta, n, location, CodeExpressionType, fmt.Sprintf("could not validate expression value: %v", err))
					return
				}
				actionSchemaSetPosition(result, n.Line, n.Column)
				n, evaluated = result, true
			} else if d.kind == actionSchemaString {
				return // The runner validates the evaluated value's type at runtime.
			} else if expression := syntax.ParseAssignedExpression(value.Value); expression != nil {
				rule.expressionResultTypeRequirements = append(rule.expressionResultTypeRequirements, ExpressionResultTypeRequirement{
					Expression: expression, SchemaPath: path, FieldPath: location.Display(),
					Start:    sourcetext.Position{Line: n.Line, Column: n.Column},
					Expected: d.kind.expressionResultKind(), Message: actionSchemaTypeExpectations[d.kind],
				})
				return
			} else if actionExpressionHasSyntaxError(value.Value, path) {
				return
			}
		} else if !actionLiteralExpression(value.Value) {
			rule.actionSchemaError(meta, n, location, CodeExpressionForbidden, "expressions are not allowed")
		}
	}

	scalar := Scalar
	if evaluated {
		scalar = actionSchemaLiteralScalar
	}
	switch d.kind {
	case actionSchemaString:
		v := scalar(n)
		if v == nil {
			if evaluated || path != "runs.steps.*.run" && path != "runs.steps.*.shell" && path != "runs.steps.*.uses" {
				rule.actionSchemaError(meta, n, location, CodeInvalidFieldType, actionSchemaTypeExpectations[actionSchemaString])
			}
		} else if d.nonEmpty && *v == "" && path != "runs.steps.*.uses" {
			rule.actionSchemaError(meta, n, location, CodeInvalidFieldType, "expected a non-empty string")
		}
	case actionSchemaBoolean:
		if n.Kind != codec.ScalarNode || n.Tag != "!!bool" {
			rule.actionSchemaError(meta, n, location, CodeInvalidFieldType, actionSchemaTypeExpectations[actionSchemaBoolean])
		}
	case actionSchemaSequence:
		if n.Kind != codec.SequenceNode {
			if path != "runs.steps" {
				rule.actionSchemaError(meta, n, location, CodeInvalidFieldType, actionSchemaTypeExpectations[actionSchemaSequence])
			}
			return
		}
		for index, value := range n.Content {
			rule.checkActionSchemaValue(meta, value, d.item, location.Index(index), depth+1, evaluated)
		}
	case actionSchemaMapping:
		if n.Kind != codec.MappingNode {
			if path != "runs.steps.*" && (path != "runs" || n.Kind != codec.ScalarNode || n.Tag != "!!null") {
				rule.actionSchemaError(meta, n, location, CodeInvalidFieldType, actionSchemaTypeExpectations[actionSchemaMapping])
			}
			return
		}
		isTopLevel := seen == nil
		if isTopLevel {
			seen = map[string]bool{}
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if expr := yamlExprString(key); !evaluated && expr != nil && strings.Contains(expr.Value, "${{") && !actionLiteralExpression(expr.Value) {
				if _, allowed := actionMetadataAvailability[path]; !allowed {
					rule.actionSchemaError(meta, key, location, CodeExpressionForbidden, "expressions are not allowed in keys")
				} else if syntax.IsMappingInsertion(expr.Value) {
					// The template reader treats insert as a mapping directive,
					// whose value is another mapping or a mapping expression.
					if d.loose == "string" && (value.Kind == codec.MappingNode || value.Kind == codec.SequenceNode) {
						// The runner fails the step that uses the action with "A mapping was not expected" (GitHub run 49587897453).
						rule.actionSchemaError(meta, value, location, CodeInvalidFieldType, "\"${{ insert }}\" takes an expression, and the runner fails the step that uses the action for a "+parser.NodeKindName(value.Kind))
						rule.checkNestingDepthBelowInsertedCollection(meta, value, location, depth+1)
						continue
					}
					rule.checkActionSchemaMappingValue(meta, value, definitionName, location, depth+1, evaluated, seen)
					continue
				} else {
					for _, violation := range rule.expressionFindings(expr, path, location.Display(), true, meta.Inputs) {
						message := violation.Message
						if violation.Context != "" {
							message = fmt.Sprintf("context %q is not available in keys", violation.Context)
						}
						pos := ExpressionPosition(meta, expr, violation.Offset)
						rule.metadataErrorfAt(meta, pos.Line, pos.Column, ExpressionEndPosition(meta, expr, violation), violation.Code, "%s at \"%s\" in action metadata", message, location.Display())
					}
				}
			}
			name := scalar(key)
			if name == nil || *name == "" {
				rule.actionSchemaError(meta, key, location, CodeInvalidFieldType, "expected a non-empty scalar key")
				continue
			}
			lower := strings.ToLower(*name)
			if seen[lower] {
				rule.actionSchemaError(meta, key, location, CodeDuplicateField, fmt.Sprintf("duplicate key %q", *name))
				continue
			}
			seen[lower] = true
			child, known := d.properties[lower]
			childPath := location.Key(*name)
			if !known {
				child, childPath = d.loose, location.LooseKey(*name)
				// Step keys depend on the presence of run and uses.
				if path == "runs.steps.*" {
					continue
				}
				if child == "" && path == "runs" && meta.Runs.Using != "" && actionRunsPropertyChecked(meta, lower) {
					continue
				}
				if child == "" {
					suggestion := messages.CloseKey(*name, slices.Collect(maps.Keys(d.properties)))
					rule.addKeyRename(&rule.problems, MetadataProblem{
						Code: CodeUnexpectedField, Path: meta.Path(), Start: sourcetext.Position{Line: key.Line, Column: key.Column},
						Message: fmt.Sprintf("unexpected key %q%s at %q in action metadata", *name, keycheck.Hint(suggestion), location.Display()),
					}, editableKeyPosition(key, evaluated), *name, suggestion)
					continue
				}
				if documented := documentedLooseMappingKeys[definitionName]; documented != nil && !containsKey(documented, *name) && !strings.Contains(*name, "${{") && !rule.checkLooseKeySpelling(meta, n, key, *name, documented, location, evaluated, scalar) {
					rule.extraKeyAdvisory(meta, key, *name, location.Display())
				}
			}
			if definitionName == "input" && lower == "required" {
				rule.checkRequiredIsABoolean(meta, value, childPath)
			}
			rule.checkActionSchemaValue(meta, value, child, childPath, depth+1, evaluated)
		}
		for _, key := range d.required {
			if isTopLevel && !seen[key] && (path != "runs.steps.*" || !slices.Contains([]string{"run", "shell", "uses"}, key)) {
				rule.actionSchemaError(meta, n, location, CodeMissingField, fmt.Sprintf("missing required key %q", key))
			}
		}
	case actionSchemaUnion:
	}
}

func (rule *schemaChecker) checkNestingDepthBelowInsertedCollection(meta *Metadata, n *codec.Node, location schemaPath, depth int) {
	if n.Kind != codec.MappingNode && n.Kind != codec.SequenceNode {
		return
	}
	if depth >= 100 {
		rule.actionSchemaError(meta, n, location, CodeNestingDepth, "action metadata exceeds maximum nesting depth of 100")
		return
	}
	for _, child := range n.Content {
		rule.checkNestingDepthBelowInsertedCollection(meta, child, location, depth+1)
	}
}

func actionSchemaSetPosition(n *codec.Node, line, column int) {
	n.Line, n.Column = line, column
	for _, child := range n.Content {
		actionSchemaSetPosition(child, line, column)
	}
}

func actionRunsPropertyChecked(meta *Metadata, key string) bool {
	r := &meta.Runs
	switch key {
	case "main":
		return r.Main != ""
	case "pre":
		return r.Pre != ""
	case "post":
		return r.Post != ""
	case "pre-if":
		return r.PreIf != ""
	case "post-if":
		return r.PostIf != ""
	case "steps":
		return len(r.Steps) > 0
	case "image":
		return r.Image != ""
	case "entrypoint":
		return r.Entrypoint != ""
	case "pre-entrypoint":
		return r.PreEntrypoint != ""
	case "post-entrypoint":
		return r.PostEntrypoint != ""
	case "args":
		return r.Args != nil
	case "env":
		return r.Env != nil
	default:
		return false
	}
}

func actionLiteralExpression(s string) bool {
	return syntax.LiteralExpressionValue(s) != nil
}

type ExpressionField struct {
	Value ExprString
	// SchemaPath selects availability rules, for example outputs.*.value.
	SchemaPath string
	// FieldPath appears in diagnostics, for example outputs.result.value.
	FieldPath   string
	IsKey       bool
	Expressions []ParsedExpression
}

type ExpressionResultTypeRequirement struct {
	Expression syntax.Node
	SchemaPath string
	FieldPath  string
	Start      sourcetext.Position
	Expected   exprtypes.TypeKind
	Message    string
}

type MetadataValidation struct {
	Problems []MetadataProblem
	// The runner schema accepts the keys that Advisories report.
	Advisories                       []MetadataProblem
	ExpressionFields                 []ExpressionField
	ExpressionResultTypeRequirements []ExpressionResultTypeRequirement
}

func Validate(meta *Metadata) MetadataValidation {
	checker := &schemaChecker{}
	checker.checkActionMetadataSchema(meta)
	if strings.EqualFold(meta.Runs.Using, "composite") {
		for index, step := range meta.Runs.Steps {
			checker.checkStepKeys(meta, step, index)
		}
	}
	if text, ok := meta.Text(); ok && checker.keyRenames.Pending() {
		checker.keyRenames.Resolve(meta.Root, sourcemap.NewDocument(text).Lines())
	}
	return MetadataValidation{Problems: checker.problems, Advisories: checker.advisories, ExpressionFields: checker.expressions, ExpressionResultTypeRequirements: checker.expressionResultTypeRequirements}
}

// StructuralProblems returns the schema findings about the shape of a manifest whose YAML parsed.
func StructuralProblems(meta *Metadata) []MetadataProblem {
	if meta == nil || meta.Root == nil {
		return nil
	}
	problems := slices.DeleteFunc(Validate(meta).Problems, func(problem MetadataProblem) bool { return !problem.Code.Structural() })
	if root := Node(meta.Root); root.Kind == codec.MappingNode {
		if key, _ := FirstMappingEntryNamed(root, "runs"); key == nil {
			problems = append(problems, MetadataProblem{
				Code: CodeMissingField, Path: meta.Path(), Start: sourcetext.Position{Line: 1, Column: 1},
				Message: `"runs" section is missing in action metadata`,
			})
		}
	}
	return problems
}

var actionSchemaTypeExpectations = map[actionSchemaKind]string{
	actionSchemaString:   "expected a scalar string",
	actionSchemaBoolean:  "expected a boolean or expression",
	actionSchemaMapping:  "expected a mapping",
	actionSchemaSequence: "expected a sequence",
}

func (kind actionSchemaKind) expressionResultKind() exprtypes.TypeKind {
	switch kind {
	case actionSchemaBoolean:
		return exprtypes.KindBool
	case actionSchemaMapping:
		return exprtypes.KindObject
	case actionSchemaSequence:
		return exprtypes.KindArray
	case actionSchemaString:
		return exprtypes.KindString
	case actionSchemaUnion:
	}
	return exprtypes.KindAny
}

func actionExpressionHasSyntaxError(s, field string) bool {
	return slices.ContainsFunc(ReadExpressions(s, false, field, nil).Problems, func(problem ExpressionProblem) bool {
		return problem.Code == CodeExpressionSyntax
	})
}

func (rule *schemaChecker) checkStepKeys(meta *Metadata, step *CompositeStep, index int) {
	if !step.IsMapping {
		return
	}
	hasRun, hasUses := step.HasKey("run"), step.HasKey("uses")
	var allowed []string
	switch {
	case hasRun && hasUses:
		return // The step-kind check reports the conflict.
	case hasRun:
		allowed = StepKeys("run-step")
	case hasUses:
		allowed = StepKeys("uses-step")
	default:
		allowed = slices.Concat(StepKeys("run-step"), StepKeys("uses-step"))
		slices.Sort(allowed)
		allowed = slices.Compact(allowed)
	}
	for name, sourcePos := range step.declaredKeys() {
		if slices.Contains(allowed, strings.ToLower(name)) {
			continue
		}
		suggestion := messages.CloseKey(name, allowed)
		pos := step.Position
		if sourcePos.Line > 0 {
			pos = sourcePos
		}
		hint := keycheck.Hint(suggestion)
		if suggestion == "" {
			hint = ". expected one of " + messages.SortedQuotes(allowed)
		}
		rule.addKeyRename(&rule.problems, MetadataProblem{
			Code: CodeUnexpectedField, Path: meta.Path(), Start: pos, StepIndex: &index,
			Message: fmt.Sprintf(`"runs.steps[%d]" in metadata of %q action has unexpected key %q%s`, index, meta.Name, name, hint),
		}, sourcePos, name, suggestion)
	}
}

type actionSchemaVisit struct {
	node       *codec.Node
	definition string
}

type schemaChecker struct {
	keyRenames                       keycheck.Renames
	problems                         []MetadataProblem
	advisories                       []MetadataProblem
	active                           map[actionSchemaVisit]bool
	expressions                      []ExpressionField
	expressionResultTypeRequirements []ExpressionResultTypeRequirement
}

func (rule *schemaChecker) addKeyRename(problems *[]MetadataProblem, problem MetadataProblem, sourcePos sourcetext.Position, original, suggestion string) {
	index := len(*problems)
	*problems = append(*problems, problem)
	// The problem keeps its index while the checker appends more problems.
	rule.keyRenames.Add(sourcePos, original, suggestion, func(replacement sourcetext.Replacement) {
		(*problems)[index].Replacement = &replacement
	})
}

func editableKeyPosition(key *codec.Node, evaluated bool) sourcetext.Position {
	if evaluated {
		return sourcetext.Position{}
	}
	return sourcetext.Position{Line: key.Line, Column: key.Column}
}

// https://docs.github.com/en/actions/reference/workflows-and-actions/metadata-syntax
var documentedLooseMappingKeys = map[string][]string{
	"action-root": {"author", "branding", "description", "inputs", "name", "outputs", "runs"},
	"input":       {"default", "deprecationMessage", "description", "required"},
}

func (rule *schemaChecker) checkLooseKeySpelling(meta *Metadata, mapping, key *codec.Node, name string, documented []string, location schemaPath, evaluated bool, scalar func(*codec.Node) *string) (advised bool) {
	absent := slices.DeleteFunc(slices.Clone(documented), func(candidate string) bool {
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if declared := scalar(mapping.Content[i]); declared != nil && strings.EqualFold(*declared, candidate) {
				return true
			}
		}
		return false
	})
	suggestion := messages.CloseKey(name, absent)
	if suggestion == "" {
		return false
	}
	at := ""
	if display := location.Display(); display != "" {
		at = fmt.Sprintf(" at %q", display)
	}
	rule.addKeyRename(&rule.advisories, MetadataProblem{
		Code: CodeMisspelledActionMetadataKey, Path: meta.Path(), Start: sourcetext.Position{Line: key.Line, Column: key.Column},
		Message: fmt.Sprintf("GitHub ignores key %q%s in action metadata%s", name, at, keycheck.Hint(suggestion)),
	}, editableKeyPosition(key, evaluated), name, suggestion)
	return true
}

func (rule *schemaChecker) expressionFindings(value *ExprString, field, location string, key bool, inputs calls.Inputs) []ExpressionProblem {
	read := ReadExpressions(value.Value, false, field, inputs)
	rule.expressions = append(rule.expressions, ExpressionField{Value: *value, SchemaPath: field, FieldPath: location, IsKey: key, Expressions: read.Expressions})
	return read.Problems
}

func (rule *schemaChecker) metadataErrorfAt(meta *Metadata, line, column int, end *sourcetext.Position, code ProblemCode, format string, args ...any) {
	d := MetadataProblem{Path: meta.Path(), Start: sourcetext.Position{Line: line, Column: column}, Code: code, Message: fmt.Sprintf(format, args...)}
	if end != nil {
		d.End = *end
	}
	rule.problems = append(rule.problems, d)
}
