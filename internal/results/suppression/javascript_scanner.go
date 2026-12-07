package suppression

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

const maximumScriptReadings = 64

type scriptComment struct {
	offset             int
	text               string
	block              bool
	ambiguous          bool
	ambiguityCharacter byte
}

type scriptFork struct {
	offset    int
	character byte
}

type commentHistory struct {
	comment  scriptComment
	disputed bool
	earlier  *commentHistory
}

type scriptReading struct {
	offset                   int
	openBracesCloseTemplates []bool
	openGroups               []byte
	invalid                  bool
	history                  *commentHistory
}

func (r *scriptReading) clone() *scriptReading {
	copied := *r
	copied.openBracesCloseTemplates = slices.Clone(r.openBracesCloseTemplates)
	copied.openGroups = slices.Clone(r.openGroups)
	return &copied
}

func (r *scriptReading) record(comment scriptComment) {
	r.history = &commentHistory{comment: comment, earlier: r.history}
}

func (r *scriptReading) sameState(other *scriptReading) bool {
	return r.offset == other.offset && r.invalid == other.invalid &&
		slices.Equal(r.openBracesCloseTemplates, other.openBracesCloseTemplates) && slices.Equal(r.openGroups, other.openGroups)
}

func (r *scriptReading) absorb(other *scriptReading) {
	if r.history == other.history {
		return
	}
	shared := sharedHistory(r.history, other.history)
	type entry struct {
		comment       scriptComment
		disputed      bool
		readingsCount int
	}
	entries := map[int]*entry{}
	for _, history := range []*commentHistory{r.history, other.history} {
		for node := history; node != shared; node = node.earlier {
			if existing := entries[node.comment.offset]; existing != nil {
				existing.disputed = existing.disputed || node.disputed
				existing.readingsCount++
			} else {
				entries[node.comment.offset] = &entry{comment: node.comment, disputed: node.disputed, readingsCount: 1}
			}
		}
	}
	offsets := slices.Sorted(maps.Keys(entries))
	merged := shared
	for _, offset := range offsets {
		entry := entries[offset]
		merged = &commentHistory{comment: entry.comment, disputed: entry.disputed || entry.readingsCount < 2, earlier: merged}
	}
	r.history = merged
}

func sharedHistory(first, second *commentHistory) *commentHistory {
	seenFirst, seenSecond := map[*commentHistory]bool{}, map[*commentHistory]bool{}
	for first != nil || second != nil {
		if first != nil {
			if seenSecond[first] {
				return first
			}
			seenFirst[first] = true
			first = first.earlier
		}
		if second != nil {
			if seenFirst[second] {
				return second
			}
			seenSecond[second] = true
			second = second.earlier
		}
	}
	return nil
}

func identifierByte(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= utf8.RuneSelf
}

func javaScriptComments(script string) []scriptComment {
	return scanJavaScriptComments(script, maximumScriptReadings)
}

func scanJavaScriptComments(script string, limit int) []scriptComment {
	readings := []*scriptReading{{}}
	var forks []scriptFork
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
			forks = append(forks, scriptFork{offset: reading.offset - 1, character: script[reading.offset-1]})
			readings = append(readings, fork)
		}
		readings = mergeReadings(readings)
		if len(readings) > limit {
			readings, guessed = readings[:1], true
		}
	}
	for _, reading := range readings {
		reading.invalid = reading.invalid || len(reading.openBracesCloseTemplates) > 0 || len(reading.openGroups) > 0
	}
	voters := slices.DeleteFunc(slices.Clone(readings), func(reading *scriptReading) bool { return reading.invalid })
	if len(voters) == 0 {
		voters = readings
	}
	type vote struct {
		comment       scriptComment
		disputed      bool
		readingsCount int
	}
	votes := map[int]*vote{}
	for _, voter := range voters {
		for node := voter.history; node != nil; node = node.earlier {
			if existing := votes[node.comment.offset]; existing != nil {
				existing.disputed = existing.disputed || node.disputed
				existing.readingsCount++
			} else {
				votes[node.comment.offset] = &vote{comment: node.comment, disputed: node.disputed, readingsCount: 1}
			}
		}
	}
	comments := make([]scriptComment, 0, len(votes))
	for offset, vote := range votes {
		comment := vote.comment
		comment.ambiguous = guessed || vote.disputed || vote.readingsCount < len(voters)
		if comment.ambiguous {
			comment.ambiguityCharacter = '/'
			for _, fork := range forks {
				if fork.offset < offset {
					comment.ambiguityCharacter = fork.character
				}
			}
		}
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
	switch {
	case strings.HasPrefix(script[i:], "${{"):
		end, closed := skipExpression(script, i)
		r.offset, r.invalid = end, r.invalid || !closed
	case strings.HasPrefix(script[i:], "//"):
		end := len(script)
		if newline := strings.IndexByte(script[i:], '\n'); newline >= 0 {
			end = i + newline
		}
		r.record(scriptComment{offset: i, text: strings.TrimSpace(script[i+2 : end])})
		r.offset = end
	case strings.HasPrefix(script[i:], "/*"):
		end, closed := skipBlockComment(script, i+2)
		r.record(scriptComment{offset: i, text: strings.TrimSpace(script[i+2 : end]), block: true})
		r.offset, r.invalid = min(end+2, len(script)), r.invalid || !closed
	case c == '/':
		end, closed := skipRegex(script, i+1)
		r.offset++
		if !fork || !closed {
			return nil
		}
		regex := r.clone()
		regex.offset = end
		return regex
	case c == '<':
		end, element := skipJSXElement(script, i)
		r.offset++
		if !fork || !element {
			return nil
		}
		markup := r.clone()
		markup.offset = end
		return markup
	case c == '\'' || c == '"':
		end, closed := skipQuoted(script, i+1, c)
		r.offset, r.invalid = end, r.invalid || !closed
	case c == '`':
		r.template(script, i+1)
	case c == '{':
		r.openBracesCloseTemplates = append(r.openBracesCloseTemplates, false)
		r.offset++
	case c == '}' && len(r.openBracesCloseTemplates) > 0 && r.openBracesCloseTemplates[len(r.openBracesCloseTemplates)-1]:
		r.openBracesCloseTemplates = r.openBracesCloseTemplates[:len(r.openBracesCloseTemplates)-1]
		r.template(script, i+1)
	case c == '}':
		if len(r.openBracesCloseTemplates) == 0 {
			r.invalid = true
		} else {
			r.openBracesCloseTemplates = r.openBracesCloseTemplates[:len(r.openBracesCloseTemplates)-1]
		}
		r.offset++
	case c == '(' || c == '[':
		r.openGroups = append(r.openGroups, c)
		r.offset++
	case c == ')' || c == ']':
		opening := byte('(')
		if c == ']' {
			opening = '['
		}
		if len(r.openGroups) == 0 || r.openGroups[len(r.openGroups)-1] != opening {
			r.invalid = true
		} else {
			r.openGroups = r.openGroups[:len(r.openGroups)-1]
		}
		r.offset++
	default:
		r.offset++
	}
	return nil
}

func (r *scriptReading) template(script string, i int) {
	end, expression, closed := skipTemplate(script, i)
	r.offset, r.invalid = end, r.invalid || !closed
	if expression {
		r.openBracesCloseTemplates = append(r.openBracesCloseTemplates, true)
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

func skipBlockComment(script string, i int) (int, bool) {
	for i < len(script) {
		switch {
		case strings.HasPrefix(script[i:], "*/"):
			return i, true
		case strings.HasPrefix(script[i:], "${{"):
			end, closed := skipExpression(script, i)
			if !closed {
				end = i + 1
			}
			i = end
		default:
			i++
		}
	}
	return len(script), false
}

func skipExpressionOnLine(script string, i int) (int, bool) {
	line := script
	if newline := strings.IndexByte(script[i:], '\n'); newline >= 0 {
		line = script[:i+newline]
	}
	return skipExpression(line, i)
}

func skipQuoted(script string, i int, quote byte) (int, bool) {
	for i < len(script) {
		if strings.HasPrefix(script[i:], "${{") {
			if end, closed := skipExpressionOnLine(script, i); closed {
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
		if strings.HasPrefix(script[i:], "${{") {
			if end, closed := skipExpressionOnLine(script, i); closed {
				i = end
				continue
			}
		}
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

func skipSpace(script string, i int) int {
	for i < len(script) && strings.IndexByte(" \t\r\n", script[i]) >= 0 {
		i++
	}
	return i
}

func jsxName(script string, i int) (string, int) {
	start := i
	for i < len(script) && (identifierByte(script[i]) || strings.IndexByte(".:-", script[i]) >= 0) {
		i++
	}
	if start == i || !identifierByte(script[start]) || script[start] >= '0' && script[start] <= '9' {
		return "", start
	}
	return script[start:i], i
}

func skipJSXExpression(script string, i int) (int, bool) {
	depth := 0
	for i < len(script) {
		switch c := script[i]; {
		case strings.HasPrefix(script[i:], "${{"):
			end, closed := skipExpression(script, i)
			if !closed {
				return i, false
			}
			i = end
		case c == '\'' || c == '"':
			end, closed := skipQuoted(script, i+1, c)
			if !closed {
				return i, false
			}
			i = end
		case c == '`':
			end, _, closed := skipTemplate(script, i+1)
			if !closed {
				return i, false
			}
			i = end
		case c == '{':
			depth++
			i++
		case c == '}':
			depth--
			i++
			if depth == 0 {
				return i, true
			}
		default:
			i++
		}
	}
	return i, false
}

func skipJSXElement(script string, i int) (int, bool) {
	i = skipSpace(script, i+1)
	name := ""
	if i < len(script) && script[i] != '>' {
		if name, i = jsxName(script, i); name == "" {
			return i, false
		}
	}
	for {
		i = skipSpace(script, i)
		switch {
		case i >= len(script):
			return i, false
		case strings.HasPrefix(script[i:], "/>"):
			return i + 2, true
		case script[i] == '>':
			return skipJSXChildren(script, i+1, name)
		case script[i] == '{':
			end, closed := skipJSXExpression(script, i)
			if !closed {
				return end, false
			}
			i = end
		default:
			attribute, end := jsxName(script, i)
			if attribute == "" {
				return end, false
			}
			if i = skipSpace(script, end); i < len(script) && script[i] == '=' {
				if i = skipSpace(script, i+1); i >= len(script) {
					return i, false
				}
				var closed bool
				switch script[i] {
				case '"', '\'':
					i, closed = skipQuoted(script, i+1, script[i])
				case '{':
					i, closed = skipJSXExpression(script, i)
				case '<':
					i, closed = skipJSXElement(script, i)
				}
				if !closed {
					return i, false
				}
			}
		}
	}
}

func skipJSXChildren(script string, i int, name string) (int, bool) {
	for i < len(script) {
		switch {
		case strings.HasPrefix(script[i:], "${{"):
			end, closed := skipExpression(script, i)
			if !closed {
				return end, false
			}
			i = end
		case strings.HasPrefix(script[i:], "</"):
			closing, end := jsxName(script, skipSpace(script, i+2))
			if end = skipSpace(script, end); closing != name || end >= len(script) || script[end] != '>' {
				return end, false
			}
			return end + 1, true
		case script[i] == '<':
			end, closed := skipJSXElement(script, i)
			if !closed {
				return end, false
			}
			i = end
		case script[i] == '{':
			end, closed := skipJSXExpression(script, i)
			if !closed {
				return end, false
			}
			i = end
		default:
			i++
		}
	}
	return i, false
}
