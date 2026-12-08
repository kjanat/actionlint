package suppression

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/messages"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/results"
)

type Directive struct {
	Position  sourcetext.Position
	Lines     sourcetext.LineRange
	Selectors []Selector
	Reason    string
}

func (directive Directive) SelectorTexts() []string {
	texts := make([]string, len(directive.Selectors))
	for i, selector := range directive.Selectors {
		texts[i] = selector.String()
	}
	return texts
}

type Selector struct {
	RuleName       string
	DiagnosticCode string
}

func (selector Selector) String() string {
	if selector.DiagnosticCode == "" {
		return selector.RuleName
	}
	if selector.SelectsDiagnosticCodeOfAnyRule() {
		return selector.DiagnosticCode
	}
	return selector.RuleName + "/" + selector.DiagnosticCode
}

func (selector Selector) SelectsDiagnosticCodeOfAnyRule() bool {
	return selector.RuleName == "" && selector.DiagnosticCode != ""
}

func (selector Selector) MatchesDiagnostic(names rule.Names, ruleName, diagnosticCode string) bool {
	if selector.SelectsDiagnosticCodeOfAnyRule() {
		return selector.DiagnosticCode == diagnosticCode
	}
	return names.ResolveAlias(selector.RuleName) == names.ResolveAlias(ruleName) && (selector.DiagnosticCode == "" || selector.DiagnosticCode == diagnosticCode)
}

// ParseSelector accepts plugin rule names that contain "/".
func ParseSelector(text string, isKnownRule func(string) bool) Selector {
	if isKnownRule(text) {
		return Selector{RuleName: text}
	}
	for end := strings.LastIndex(text, "/"); end > 0; end = strings.LastIndex(text[:end], "/") {
		if isKnownRule(text[:end]) {
			return Selector{RuleName: text[:end], DiagnosticCode: text[end+1:]}
		}
	}
	return Selector{DiagnosticCode: text}
}

func KnownRulePredicate(allowed []string, names rule.Names) func(string) bool {
	return func(name string) bool {
		return slices.ContainsFunc(allowed, func(candidate string) bool { return names.ResolveAlias(candidate) == names.ResolveAlias(name) })
	}
}

func ParseInlineSuppressions(source []byte, rules []string, names rule.Names) ([]Directive, []results.Diagnostic) {
	directives, _, findings := ParseInlineSuppressionsAndPlainIgnoreCommentsNamingNoRule(source, rules, names)
	return directives, findings
}

func ParseInlineSuppressionsAndPlainIgnoreCommentsNamingNoRule(source []byte, rules []string, names rule.Names) (directives, plainIgnoreCommentsNamingNoRule []Directive, findings []results.Diagnostic) {
	isKnownRule := KnownRulePredicate(rules, names)
	for _, comment := range collectInlineSuppressionComments(source) {
		if words := strings.Fields(comment.text); len(words) > 0 && words[0] == "ignore" {
			if len(words) == 1 {
				continue
			}
			if firstSelector, _, _ := strings.Cut(words[1], ","); !isKnownRule(ParseSelector(firstSelector, isKnownRule).RuleName) {
				if directive, err := parseInlineSuppression(comment, rules, names); err == nil {
					plainIgnoreCommentsNamingNoRule = append(plainIgnoreCommentsNamingNoRule, directive)
				}
				continue
			}
		}
		directive, err := parseInlineSuppression(comment, rules, names)
		if err != nil {
			findings = append(findings, *err)
		} else {
			directives = append(directives, directive)
		}
	}
	return directives, plainIgnoreCommentsNamingNoRule, findings
}

func parseInlineSuppression(comment inlineSuppressionComment, allowed []string, index rule.Names) (Directive, *results.Diagnostic) {
	invalid := func(message string) *results.Diagnostic {
		return &results.Diagnostic{Start: comment.pos, Rule: "inline-suppression", Message: message}
	}
	declaration, reason, hasReason := strings.Cut(comment.text, " -- ")
	if !hasReason && strings.HasSuffix(declaration, " --") {
		declaration = strings.TrimSuffix(declaration, " --")
		hasReason = true
	}
	if hasReason && strings.TrimSpace(reason) == "" {
		return Directive{}, invalid("inline suppression requires a reason after \" -- \"")
	}
	command, selectors := declaration, ""
	if strings.HasPrefix(declaration, "ignore[") {
		command = "ignore"
		bracketContent, trailingText, closed := strings.Cut(strings.TrimPrefix(declaration, "ignore["), "]")
		if !closed || strings.Contains(bracketContent, "[") {
			return Directive{}, invalid("inline suppression must use \"ignore[RULE ...]\" with a closing bracket")
		}
		if trailingText = strings.TrimRightFunc(trailingText, unicode.IsSpace); trailingText != "" {
			return Directive{}, trailingTextAfterClosingBracket(comment, bracketContent, trailingText, reason)
		}
		selectors = bracketContent
	} else if boundary := strings.IndexAny(declaration, " \t"); boundary >= 0 {
		command, selectors = declaration[:boundary], declaration[boundary+1:]
	}
	target := comment.pos.Line
	switch command {
	case "actionlint:ignore", "actionlint-ignore", "ignore":
		if comment.standalone {
			return Directive{}, invalid("use \"ignore-next-line\", \"actionlint-ignore-next-line\" or \"actionlint:ignore-next-line\" in a comment before the declaration")
		}
	case "actionlint:ignore-next-line", "actionlint-ignore-next-line", "ignore-next-line":
		if !comment.standalone {
			return Directive{}, invalid(strconv.Quote(command) + " must be on its own line immediately before the declaration")
		}
		target++
	default:
		return Directive{}, invalid("unknown inline suppression directive. use \"ignore RULE\", \"ignore[RULE ...]\" or \"ignore-next-line RULE\" (\"actionlint-ignore\", \"actionlint:ignore\" and their next-line forms also work)")
	}
	if comment.startLine > 0 {
		target = min(target, comment.startLine)
	}
	isKnownRule := KnownRulePredicate(allowed, index)
	var parsedSelectors []Selector
	for group := range strings.SplitSeq(selectors, ",") {
		// Commas still require a selector on either side; whitespace can
		// separate additional selectors without creating empty ones.
		names := strings.Fields(group)
		if len(names) == 0 {
			names = []string{""}
		}
		for _, name := range names {
			selector := ParseSelector(name, isKnownRule)
			if err := rule.SplitRuleError(name); err != nil && !isKnownRule(selector.RuleName) {
				return Directive{}, invalid(err.Error() + ".")
			}
			if !selector.SelectsDiagnosticCodeOfAnyRule() && !isKnownRule(selector.RuleName) {
				return Directive{}, invalid(UnknownRuleMessage(selector.RuleName, allowed))
			}
			if selector.String() != name {
				return Directive{}, invalid("inline suppression selector " + strconv.Quote(name) + " needs a diagnostic code after \"/\", as in " + strconv.Quote(selector.RuleName+"/CODE"))
			}
			if !slices.Contains(parsedSelectors, selector) {
				parsedSelectors = append(parsedSelectors, selector)
			}
		}
	}
	return Directive{Position: comment.pos, Lines: sourcetext.LineRange{First: target, Last: max(target, comment.endLine)}, Selectors: parsedSelectors, Reason: strings.TrimSpace(reason)}, nil
}

func UnknownRuleMessage(selectorText string, allowed []string) string {
	name, _, _ := strings.Cut(selectorText, "/")
	message := "unknown inline suppression rule " + strconv.Quote(name) + "."
	if suggestion := messages.CloseName(name, allowed); suggestion != "" {
		message += " Did you mean " + strconv.Quote(suggestion) + "?"
	}
	return message + " Run actionlint rules to list available rules."
}

func trailingTextAfterClosingBracket(comment inlineSuppressionComment, bracketContent, trailingText, reasonAfterDelimiter string) *results.Diagnostic {
	visibleTrailingText := strings.TrimLeftFunc(trailingText, unicode.IsSpace)
	textBeforeTrailingText := "ignore[" + bracketContent + "]" + trailingText[:len(trailingText)-len(visibleTrailingText)]
	suggestedReason := strings.TrimSpace(strings.TrimLeft(visibleTrailingText, ":;,-"))
	if suggestedReason == "" || strings.ContainsAny(suggestedReason, "[]") {
		suggestedReason = "REASON"
	}
	if reasonAfterDelimiter = strings.TrimSpace(reasonAfterDelimiter); reasonAfterDelimiter != "" {
		suggestedReason += " -- " + reasonAfterDelimiter
	}
	return &results.Diagnostic{
		Start:   sourcetext.Position{Line: comment.pos.Line, Column: comment.textColumn + utf8.RuneCountInString(textBeforeTrailingText)},
		Rule:    "inline-suppression",
		Message: "unexpected text " + strconv.Quote(visibleTrailingText) + " after the closing bracket. Put a reason after \" -- \", as in " + strconv.Quote("ignore["+bracketContent+"] -- "+suggestedReason),
	}
}

type Decision struct{ Suppress, Report bool }

type ruleAndDiagnosticCode struct{ ruleName, diagnosticCode string }

// Evaluation matches rule names, diagnostic codes and line ranges in Suppresses. Callers check that the finding comes from the directives' document and invocation.
type Evaluation struct {
	ranges                              map[ruleAndDiagnosticCode][]sourcetext.LineRange
	directivesByDiagnosticCodeOfAnyRule map[string][]Directive
	policy                              func(string) Decision
	names                               rule.Names
}

func (e Evaluation) decisionForRule(current string) Decision {
	if e.policy == nil {
		return Decision{Suppress: true}
	}
	return e.policy(current)
}

// Evaluate permits every exception when policy is nil.
func Evaluate(directives []Directive, policy func(string) Decision, names rule.Names) (Evaluation, []results.Diagnostic) {
	result := Evaluation{ranges: make(map[ruleAndDiagnosticCode][]sourcetext.LineRange), directivesByDiagnosticCodeOfAnyRule: make(map[string][]Directive), policy: policy, names: names}
	var reports []results.Diagnostic
	for _, directive := range directives {
		var prohibited []string
		for _, selector := range directive.Selectors {
			if selector.SelectsDiagnosticCodeOfAnyRule() {
				result.directivesByDiagnosticCodeOfAnyRule[selector.DiagnosticCode] = append(result.directivesByDiagnosticCodeOfAnyRule[selector.DiagnosticCode], directive)
				continue
			}
			current := names.ResolveAlias(selector.RuleName)
			decision := Decision{Suppress: true}
			if policy != nil {
				decision = policy(current)
			}
			if decision.Report {
				prohibited = append(prohibited, selector.String())
			}
			if decision.Suppress {
				selected := ruleAndDiagnosticCode{current, selector.DiagnosticCode}
				result.ranges[selected] = append(result.ranges[selected], directive.Lines)
			}
		}
		if len(prohibited) != 0 {
			reports = append(reports, results.Diagnostic{Start: directive.Position, Rule: "forbidden-suppression", Message: "inline suppression of " + strings.Join(prohibited, ", ") + " is disallowed by policy.forbidden-suppression"})
		}
	}
	return result, reports
}

func (e Evaluation) Suppresses(ruleName string, origin sourcetext.LineRange) bool {
	return e.SuppressesDiagnostic(ruleName, "", origin)
}

func (e Evaluation) SuppressesDiagnostic(ruleName, diagnosticCode string, origin sourcetext.LineRange) bool {
	current := e.names.ResolveAlias(ruleName)
	return slices.ContainsFunc(e.ranges[ruleAndDiagnosticCode{current, ""}], origin.Overlaps) ||
		diagnosticCode != "" && slices.ContainsFunc(e.ranges[ruleAndDiagnosticCode{current, diagnosticCode}], origin.Overlaps) ||
		e.decisionForRule(current).Suppress && len(e.directivesSelectingDiagnosticCodeOfAnyRule(diagnosticCode, origin)) != 0
}

func (e Evaluation) directivesSelectingDiagnosticCodeOfAnyRule(diagnosticCode string, origin sourcetext.LineRange) []Directive {
	var selecting []Directive
	for _, directive := range e.directivesByDiagnosticCodeOfAnyRule[diagnosticCode] {
		if origin.Overlaps(directive.Lines) {
			selecting = append(selecting, directive)
		}
	}
	return selecting
}

// ReportsForDiagnostic returns one report for each directive that selects the diagnostic by its code alone while the policy reports suppressions of its rule.
func (e Evaluation) ReportsForDiagnostic(ruleName, diagnosticCode string, origin sourcetext.LineRange) []results.Diagnostic {
	if !e.decisionForRule(e.names.ResolveAlias(ruleName)).Report {
		return nil
	}
	var reports []results.Diagnostic
	for _, directive := range e.directivesSelectingDiagnosticCodeOfAnyRule(diagnosticCode, origin) {
		reports = append(reports, results.Diagnostic{Start: directive.Position, Rule: "forbidden-suppression", Message: "inline suppression of " + diagnosticCode + " is disallowed by policy.forbidden-suppression"})
	}
	return reports
}
