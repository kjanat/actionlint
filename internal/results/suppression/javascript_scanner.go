package suppression

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

const maximumScriptReadings = 64

var regexKeywords = []string{"case", "delete", "do", "else", "in", "instanceof", "new", "return", "throw", "typeof", "void"}

var ambiguousKeywords = []string{"await", "of", "yield"}

var controlKeywords = []string{"for", "if", "while", "with"}

type scriptComment struct {
	offset    int
	text      string
	block     bool
	ambiguous bool
}

type slashRole uint8

const (
	slashStartsRegex slashRole = iota
	slashDivides
	slashAmbiguous
)

type scriptReading struct {
	offset                         int
	slash                          slashRole
	word                           string
	property                       bool
	openBracesCloseTemplates       []bool
	openGroupsAreControlConditions []bool
	invalid                        bool
	markupSeen                     bool
	comments                       map[int]scriptComment
	disputed                       map[int]scriptComment
}

func (r *scriptReading) record(comment scriptComment) {
	if r.markupSeen {
		r.disputed[comment.offset] = comment
	} else {
		r.comments[comment.offset] = comment
	}
}

func (r *scriptReading) clone() *scriptReading {
	copied := *r
	copied.openBracesCloseTemplates = slices.Clone(r.openBracesCloseTemplates)
	copied.openGroupsAreControlConditions = slices.Clone(r.openGroupsAreControlConditions)
	copied.comments = maps.Clone(r.comments)
	copied.disputed = maps.Clone(r.disputed)
	return &copied
}

func (r *scriptReading) sameState(other *scriptReading) bool {
	return r.offset == other.offset && r.slash == other.slash && r.word == other.word && r.property == other.property &&
		r.invalid == other.invalid && r.markupSeen == other.markupSeen && slices.Equal(r.openBracesCloseTemplates, other.openBracesCloseTemplates) && slices.Equal(r.openGroupsAreControlConditions, other.openGroupsAreControlConditions)
}

func (r *scriptReading) absorb(other *scriptReading) {
	maps.Copy(r.disputed, other.disputed)
	for offset, comment := range other.comments {
		if _, shared := r.comments[offset]; !shared {
			r.disputed[offset] = comment
		}
	}
	for offset, comment := range r.comments {
		if _, shared := other.comments[offset]; !shared {
			r.disputed[offset] = comment
			delete(r.comments, offset)
		}
	}
}

func identifierByte(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= utf8.RuneSelf
}

func javaScriptComments(script string) []scriptComment {
	return scanJavaScriptComments(script, maximumScriptReadings)
}

func scanJavaScriptComments(script string, limit int) []scriptComment {
	readings := []*scriptReading{{comments: map[int]scriptComment{}, disputed: map[int]scriptComment{}}}
	guessed := false
	for {
		current := -1
		for i, reading := range readings {
			if reading.offset < len(script) && (current < 0 || reading.offset < readings[current].offset) {
				current = i
			}
		}
		if current < 0 {
			break
		}
		reading := readings[current]
		if fork := reading.step(script, !guessed); fork != nil {
			readings = append(readings, fork)
		}
		readings = mergeReadings(readings)
		if len(readings) > limit {
			readings, guessed = readings[:1], true
		}
	}
	for _, reading := range readings {
		reading.invalid = reading.invalid || len(reading.openBracesCloseTemplates) > 0 || len(reading.openGroupsAreControlConditions) > 0
	}
	voters := slices.DeleteFunc(slices.Clone(readings), func(reading *scriptReading) bool { return reading.invalid })
	if len(voters) == 0 {
		voters = readings
	}
	found := map[int]scriptComment{}
	for _, voter := range voters {
		maps.Copy(found, voter.disputed)
		maps.Copy(found, voter.comments)
	}
	comments := make([]scriptComment, 0, len(found))
	for offset, comment := range found {
		comment.ambiguous = guessed || slices.ContainsFunc(voters, func(voter *scriptReading) bool {
			_, seen := voter.comments[offset]
			_, disputed := voter.disputed[offset]
			return !seen || disputed
		})
		comments = append(comments, comment)
	}
	slices.SortFunc(comments, func(a, b scriptComment) int { return a.offset - b.offset })
	return comments
}

func mergeReadings(readings []*scriptReading) []*scriptReading {
	valid := slices.ContainsFunc(readings, func(reading *scriptReading) bool { return !reading.invalid })
	var merged []*scriptReading
	for _, reading := range readings {
		if valid && reading.invalid {
			continue
		}
		if index := slices.IndexFunc(merged, reading.sameState); index >= 0 {
			merged[index].absorb(reading)
			continue
		}
		merged = append(merged, reading)
	}
	return merged
}

func (r *scriptReading) step(script string, fork bool) *scriptReading {
	i := r.offset
	c := script[i]
	word, property, slash := "", false, slashStartsRegex
	switch {
	case c == ' ' || c == '\t' || c == '\r' || c == '\n':
		r.offset++
		return nil
	case strings.HasPrefix(script[i:], "${{"):
		end, closed := skipExpression(script, i)
		r.offset, r.invalid, slash = end, r.invalid || !closed, slashAmbiguous
	case strings.HasPrefix(script[i:], "//"):
		end := len(script)
		if newline := strings.IndexByte(script[i:], '\n'); newline >= 0 {
			end = i + newline
		}
		r.record(scriptComment{offset: i, text: strings.TrimSpace(script[i+2 : end])})
		r.offset = end
		return nil
	case strings.HasPrefix(script[i:], "/*"):
		end, closed := len(script), false
		if closing := strings.Index(script[i+2:], "*/"); closing >= 0 {
			end, closed = i+2+closing, true
		}
		r.record(scriptComment{offset: i, text: strings.TrimSpace(script[i+2 : end]), block: true})
		r.offset, r.invalid = min(end+2, len(script)), r.invalid || !closed
		return nil
	case c == '/' && r.slash == slashAmbiguous && fork:
		regex := r.clone()
		regex.regex(script)
		r.offset++
		r.word, r.property, r.slash = "", false, slashStartsRegex
		return regex
	case c == '/' && r.slash == slashStartsRegex:
		r.regex(script)
		return nil
	case c == '\'' || c == '"':
		end, closed := skipQuoted(script, i+1, c)
		r.offset, r.invalid, slash = end, r.invalid || !closed, slashDivides
	case c == '`':
		r.template(script, i+1)
		return nil
	case strings.HasPrefix(script[i:], "++"), strings.HasPrefix(script[i:], "--"):
		r.offset, slash = i+2, slashDivides
	case strings.HasPrefix(script[i:], "=>"), strings.HasPrefix(script[i:], "??"):
		r.offset = i + 2
	case strings.HasPrefix(script[i:], "..."):
		r.offset = i + 3
	case strings.HasPrefix(script[i:], "?."), c == '.':
		r.offset, property, slash = i+strings.IndexByte(script[i:], '.')+1, true, slashDivides
	case c == '{':
		r.openBracesCloseTemplates = append(r.openBracesCloseTemplates, false)
		r.offset++
	case c == '}' && len(r.openBracesCloseTemplates) > 0 && r.openBracesCloseTemplates[len(r.openBracesCloseTemplates)-1]:
		r.openBracesCloseTemplates = r.openBracesCloseTemplates[:len(r.openBracesCloseTemplates)-1]
		r.template(script, i+1)
		return nil
	case c == '}':
		if len(r.openBracesCloseTemplates) == 0 {
			r.invalid = true
		} else {
			r.openBracesCloseTemplates = r.openBracesCloseTemplates[:len(r.openBracesCloseTemplates)-1]
		}
		r.offset, slash = i+1, slashAmbiguous
	case c == '(' || c == '[':
		r.openGroupsAreControlConditions = append(r.openGroupsAreControlConditions, c == '(' && slices.Contains(controlKeywords, r.word))
		r.offset++
	case c == ')' || c == ']':
		control := len(r.openGroupsAreControlConditions) > 0 && r.openGroupsAreControlConditions[len(r.openGroupsAreControlConditions)-1]
		if len(r.openGroupsAreControlConditions) == 0 {
			r.invalid = true
		} else {
			r.openGroupsAreControlConditions = r.openGroupsAreControlConditions[:len(r.openGroupsAreControlConditions)-1]
		}
		r.offset, slash = i+1, slashDivides
		if control {
			slash = slashStartsRegex
		}
	case identifierByte(c):
		end := i + 1
		for end < len(script) && identifierByte(script[end]) {
			end++
		}
		r.offset, slash = end, slashDivides
		switch name := script[i:end]; {
		case r.property:
		case slices.Contains(regexKeywords, name):
			word, slash = name, slashStartsRegex
		case slices.Contains(ambiguousKeywords, name):
			word, slash = name, slashAmbiguous
		default:
			word = name
		}
	case c == '<' && r.slash == slashStartsRegex:
		r.markupSeen = true
		r.offset++
	case strings.IndexByte(",=:!&|?+-*%<>~^;/", c) >= 0:
		r.offset++
	default:
		r.offset, slash = i+1, slashDivides
	}
	r.word, r.property, r.slash = word, property, slash
	return nil
}

func (r *scriptReading) regex(script string) {
	end, closed := skipRegex(script, r.offset+1)
	r.offset, r.invalid = end, r.invalid || !closed
	r.word, r.property, r.slash = "", false, slashDivides
}

func (r *scriptReading) template(script string, i int) {
	end, expression, closed := skipTemplate(script, i)
	r.offset, r.invalid = end, r.invalid || !closed
	r.word, r.property, r.slash = "", false, slashDivides
	if expression {
		r.openBracesCloseTemplates = append(r.openBracesCloseTemplates, true)
		r.slash = slashStartsRegex
	}
}

func skipExpression(script string, i int) (int, bool) {
	for i += 3; i < len(script); i++ {
		if strings.HasPrefix(script[i:], "}}") {
			return i + 2, true
		}
		if script[i] != '\'' {
			continue
		}
		for i++; i < len(script) && (script[i] != '\'' || strings.HasPrefix(script[i:], "''")); i++ {
			if script[i] == '\'' {
				i++
			}
		}
	}
	return len(script), false
}

func skipQuoted(script string, i int, quote byte) (int, bool) {
	for i < len(script) {
		if strings.HasPrefix(script[i:], "${{") {
			line := script
			if newline := strings.IndexByte(script[i:], '\n'); newline >= 0 {
				line = script[:i+newline]
			}
			if end, closed := skipExpression(line, i); closed {
				i = end
				continue
			}
		}
		switch script[i] {
		case '\\':
			i += 2
		case quote:
			return i + 1, true
		case '\n':
			return i, false
		default:
			i++
		}
	}
	return len(script), false
}

func skipTemplate(script string, i int) (int, bool, bool) {
	for i < len(script) {
		switch {
		case script[i] == '\\':
			i += 2
		case script[i] == '`':
			return i + 1, false, true
		case strings.HasPrefix(script[i:], "${{"):
			i, _ = skipExpression(script, i)
		case strings.HasPrefix(script[i:], "${"):
			return i + 2, true, true
		default:
			i++
		}
	}
	return len(script), false, false
}

func skipRegex(script string, i int) (int, bool) {
	class := false
	for i < len(script) {
		switch script[i] {
		case '\\':
			i += 2
			continue
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return i + 1, true
			}
		case '\n':
			return i, false
		}
		i++
	}
	return len(script), false
}
