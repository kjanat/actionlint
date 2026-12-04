package stepcontracts

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

type DeclaredValueType interface{ declaredValueType() }

type StringValueType struct{}

type SerializedJSONValueType struct{ JSONKind string }

type StringLiteralUnionValueType struct{ Literals []string }

func (StringValueType) declaredValueType()             {}
func (SerializedJSONValueType) declaredValueType()     {}
func (StringLiteralUnionValueType) declaredValueType() {}

type DeclaredContractEntry struct {
	Name      string
	ValueType DeclaredValueType
	Position  sourcetext.Position
}

type DeclaredContractEntries struct {
	Entries []DeclaredContractEntry
	kind    stepContractDirectiveKind
}

func (declared *DeclaredContractEntries) Lookup(name string) (DeclaredContractEntry, bool) {
	if declared == nil {
		return DeclaredContractEntry{}, false
	}
	key := declared.kind.key(name)
	index := slices.IndexFunc(declared.Entries, func(entry DeclaredContractEntry) bool { return declared.kind.key(entry.Name) == key })
	if index < 0 {
		return DeclaredContractEntry{}, false
	}
	return declared.Entries[index], true
}

type MalformedStepContractDirective struct {
	Position sourcetext.Position
	Message  string
}

type StepContract struct {
	EnvironmentExports  *DeclaredContractEntries
	Outputs             *DeclaredContractEntries
	MalformedDirectives []MalformedStepContractDirective
}

type stepContractDirectiveKind uint8

const (
	environmentExportDirective stepContractDirectiveKind = iota + 1
	outputDirective
)

var (
	environmentVariableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	outputNamePattern              = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
	serializedJSONKinds            = []string{"string", "number", "boolean", "object", "array", "null"}
)

func (kind stepContractDirectiveKind) key(name string) string {
	if kind == environmentExportDirective {
		return runnerjson.OrdinalIgnoreCaseKey(name)
	}
	return strings.ToLower(name)
}

func IsStepContractDirective(commentTextAfterMarker string) bool {
	_, _, ok := stepContractDirective(commentTextAfterMarker)
	return ok
}

func stepContractDirective(commentTextAfterMarker string) (stepContractDirectiveKind, int, bool) {
	afterPrefix, found := strings.CutPrefix(commentTextAfterMarker, "actionlint:")
	if !found {
		return 0, 0, false
	}
	keywordText := strings.TrimLeftFunc(afterPrefix, unicode.IsSpace)
	keywordEnd := strings.IndexFunc(keywordText, unicode.IsSpace)
	if keywordEnd < 0 {
		keywordEnd = len(keywordText)
	}
	var kind stepContractDirectiveKind
	switch keywordText[:keywordEnd] {
	case "provides":
		kind = environmentExportDirective
	case "outputs":
		kind = outputDirective
	default:
		return 0, 0, false
	}
	return kind, len(commentTextAfterMarker) - len(keywordText) + keywordEnd, true
}

func ParseStepContractFromRunComments(comments []definition.ScalarComment) StepContract {
	var contract StepContract
	for _, comment := range comments {
		afterMarker := strings.TrimPrefix(comment.Text, "#")
		leadingWhitespace := len(afterMarker) - len(strings.TrimLeftFunc(afterMarker, unicode.IsSpace))
		directiveText := strings.TrimRightFunc(afterMarker[leadingWhitespace:], unicode.IsSpace)
		kind, entriesOffset, ok := stepContractDirective(directiveText)
		if !ok {
			continue
		}
		directiveOffset := len(comment.Text) - len(afterMarker) + leadingWhitespace
		positionAt := func(offset int) sourcetext.Position {
			return sourcetext.Position{Line: comment.Pos.Line, Column: comment.Pos.Column + utf8.RuneCountInString(comment.Text[:directiveOffset+offset])}
		}
		declared := &contract.EnvironmentExports
		if kind == outputDirective {
			declared = &contract.Outputs
		}
		if *declared == nil {
			*declared = &DeclaredContractEntries{kind: kind}
		}
		if strings.TrimSpace(directiveText[entriesOffset:]) == "" {
			contract.MalformedDirectives = append(contract.MalformedDirectives, MalformedStepContractDirective{
				Position: positionAt(0),
				Message:  fmt.Sprintf("step contract directive %q declares no names. %s", directiveText, kind.usage()),
			})
			continue
		}
		for _, entry := range splitContractEntries(directiveText[entriesOffset:], entriesOffset) {
			parsed, problem := kind.parseEntry(entry.text)
			if problem == "" {
				if earlier, duplicate := (*declared).Lookup(parsed.Name); duplicate {
					problem = fmt.Sprintf("step contract declares %q twice. Line %d declares it first", parsed.Name, earlier.Position.Line)
				}
			}
			if problem != "" {
				contract.MalformedDirectives = append(contract.MalformedDirectives, MalformedStepContractDirective{Position: positionAt(entry.offset), Message: problem})
				continue
			}
			parsed.Position = positionAt(entry.offset)
			(*declared).Entries = append((*declared).Entries, parsed)
		}
	}
	return contract
}

func (kind stepContractDirectiveKind) usage() string {
	if kind == environmentExportDirective {
		return `Use "actionlint: provides env.NAME: TYPE, env.OTHER: TYPE"`
	}
	return `Use "actionlint: outputs NAME: TYPE, OTHER: TYPE"`
}

func (kind stepContractDirectiveKind) parseEntry(text string) (DeclaredContractEntry, string) {
	nameText, typeText, typed := strings.Cut(text, ":")
	name := strings.TrimSpace(nameText)
	if kind == environmentExportDirective {
		variable, found := strings.CutPrefix(name, "env.")
		if !found {
			return DeclaredContractEntry{}, fmt.Sprintf("step contract entry %q must name an env variable as env.NAME. %s", name, kind.usage())
		}
		if !environmentVariableNamePattern.MatchString(variable) {
			return DeclaredContractEntry{}, fmt.Sprintf("step contract env variable name %q is invalid. Use letters, digits and '_', starting with a letter or '_'", variable)
		}
		name = variable
	} else if !outputNamePattern.MatchString(name) {
		return DeclaredContractEntry{}, fmt.Sprintf("step contract output name %q is invalid. Use letters, digits, '_' and '-', starting with a letter or '_'", name)
	}
	entry := DeclaredContractEntry{Name: name, ValueType: StringValueType{}}
	if !typed {
		return entry, ""
	}
	valueType, problem := parseDeclaredValueType(strings.TrimSpace(typeText))
	if problem != "" {
		return DeclaredContractEntry{}, fmt.Sprintf("step contract entry %q has an invalid type. %s", name, problem)
	}
	entry.ValueType = valueType
	return entry, ""
}

func parseDeclaredValueType(text string) (DeclaredValueType, string) {
	const usage = `Use string, json<KIND> with KIND one of string, number, boolean, object, array or null, or a union of double-quoted strings such as "a" | "b"`
	if text == "string" {
		return StringValueType{}, ""
	}
	if inner, found := strings.CutPrefix(text, "json<"); found {
		jsonKind, closed := strings.CutSuffix(inner, ">")
		jsonKind = strings.TrimSpace(jsonKind)
		if !closed || !slices.Contains(serializedJSONKinds, jsonKind) {
			return nil, fmt.Sprintf("%q is not a supported type. %s", text, usage)
		}
		return SerializedJSONValueType{JSONKind: jsonKind}, ""
	}
	if strings.HasPrefix(text, `"`) {
		var literals []string
		for part := range strings.SplitSeq(text, "|") {
			literal := strings.TrimSpace(part)
			if len(literal) < 2 || !strings.HasPrefix(literal, `"`) || !strings.HasSuffix(literal, `"`) || strings.Contains(literal[1:len(literal)-1], `"`) {
				return nil, fmt.Sprintf("%q is not a union of double-quoted strings. %s", text, usage)
			}
			literals = append(literals, literal[1:len(literal)-1])
		}
		return StringLiteralUnionValueType{Literals: literals}, ""
	}
	return nil, fmt.Sprintf("%q is not a supported type. %s", text, usage)
}

type contractEntryText struct {
	text   string
	offset int
}

func splitContractEntries(text string, offset int) []contractEntryText {
	var entries []contractEntryText
	start, quoted := 0, false
	appendEntry := func(end int) {
		segment := text[start:end]
		trimmedLeft := strings.TrimLeftFunc(segment, unicode.IsSpace)
		entries = append(entries, contractEntryText{text: strings.TrimRightFunc(trimmedLeft, unicode.IsSpace), offset: offset + start + len(segment) - len(trimmedLeft)})
	}
	for index := range len(text) {
		switch text[index] {
		case '"':
			quoted = !quoted
		case ',':
			if !quoted {
				appendEntry(index)
				start = index + 1
			}
		}
	}
	appendEntry(len(text))
	return entries
}
