package document

import (
	"bytes"
	"encoding/json"
	"strings"
)

type formattedListItem struct {
	leading              string
	raw                  string
	betweenValueAndComma string
	commentOnTheSameLine string
}

type endOfCommentsOnTheSameLine func(src []byte, start, end int) int

func scannedListItem(src []byte, leading string, elemStart, elemEnd, afterComma, end int, hadComma bool, endOfComments endOfCommentsOnTheSameLine) (item formattedListItem, next int) {
	item = formattedListItem{leading: leading, raw: string(src[elemStart:elemEnd])}
	commentStart := elemEnd
	if hadComma {
		item.betweenValueAndComma = string(src[elemEnd : afterComma-1])
		commentStart = afterComma
	}
	next = endOfComments(src, commentStart, end)
	item.commentOnTheSameLine = string(src[commentStart:next])
	return item, next
}

func (item formattedListItem) hasCommentOutsideLeading() bool {
	return strings.TrimSpace(item.betweenValueAndComma) != "" || item.commentOnTheSameLine != ""
}

func startsOnNewLine(trivia string) bool {
	return strings.HasPrefix(strings.TrimLeft(trivia, " \t\r"), "\n")
}

func endOfJSONCommentsOnTheSameLine(src []byte, start, end int) int {
	endOfAcceptedComments := start
	for i := start; i < end; {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\r':
			i++
		case src[i] == '\n':
			return endOfAcceptedComments
		case src[i] == '/' && i+1 < end && src[i+1] == '/':
			return endOfLineCommentBeforeItsLineBreak(src, i, end)
		case src[i] == '/' && i+1 < end && src[i+1] == '*':
			closeIdx := bytes.Index(src[i+2:end], []byte("*/"))
			if closeIdx < 0 {
				return start
			}
			afterComment := i + 2 + closeIdx + 2
			if bytes.IndexByte(src[i:afterComment], '\n') >= 0 {
				return endOfAcceptedComments
			}
			i = afterComment
			endOfAcceptedComments = i
		default:
			return start
		}
	}
	return endOfAcceptedComments
}

func endOfTOMLCommentsOnTheSameLine(src []byte, start, end int) int {
	for i := start; i < end; i++ {
		switch src[i] {
		case ' ', '\t', '\r':
		case '#':
			return endOfLineCommentBeforeItsLineBreak(src, i, end)
		default:
			return start
		}
	}
	return start
}

func endOfLineCommentBeforeItsLineBreak(src []byte, commentStart, end int) int {
	i := commentStart
	for i < end && src[i] != '\n' {
		i++
	}
	if i < end && src[i-1] == '\r' {
		return i - 1
	}
	return i
}

type formattedList struct {
	hasLayout     bool
	items         []formattedListItem
	trailingComma bool
	tail          string
	newline       string
}

func scanJSONArrayLayout(src []byte) (formattedList, bool) {
	if len(src) < 2 || src[0] != '[' || src[len(src)-1] != ']' {
		return formattedList{}, false
	}
	res := formattedList{newline: string(lineEnding(src))}
	i := 1
	end := len(src) - 1
	for i < end {
		triviaStart := i
		next, comment := skipJSONTrivia(src, i, end)
		if next < 0 {
			return formattedList{}, false
		}
		if comment {
			res.hasLayout = true
		}
		i = next
		if i >= end {
			res.tail = string(src[triviaStart:end])
			res.hasLayout = res.hasLayout || strings.ContainsRune(res.tail, '\n')
			break
		}
		leading := string(src[triviaStart:i])
		res.hasLayout = res.hasLayout || strings.ContainsRune(leading, '\n')
		elemStart := i
		elemEnd, afterComma, hadComma, ok := scanJSONValueEnd(src, elemStart, end)
		if !ok {
			return formattedList{}, false
		}
		item, afterItem := scannedListItem(src, leading, elemStart, elemEnd, afterComma, end, hadComma, endOfJSONCommentsOnTheSameLine)
		res.items = append(res.items, item)
		res.hasLayout = res.hasLayout || item.hasCommentOutsideLeading()
		res.trailingComma = hadComma
		if !hadComma {
			res.tail = string(src[afterItem:end])
			res.hasLayout = res.hasLayout || strings.ContainsRune(res.tail, '\n')
			break
		}
		i = afterItem
	}
	return res, true
}

func skipJSONTrivia(src []byte, i, end int) (int, bool) {
	sawComment := false
	for i < end {
		switch src[i] {
		case ' ', '\t', '\r', '\n':
			i++
		case '/':
			if i+1 < end && src[i+1] == '/' {
				sawComment = true
				i += 2
				for i < end && src[i] != '\n' {
					i++
				}
				continue
			}
			if i+1 < end && src[i+1] == '*' {
				sawComment = true
				closeIdx := bytes.Index(src[i+2:end], []byte("*/"))
				if closeIdx < 0 {
					return -1, false
				}
				i = i + 2 + closeIdx + 2
				continue
			}
			return i, sawComment
		default:
			return i, sawComment
		}
	}
	return i, sawComment
}

func scanJSONValueEnd(src []byte, start, end int) (elemEnd, next int, hadComma, ok bool) {
	depth := 0
	inString := false
	escaped := false
	lastCode := start
	for i := start; i < end; i++ {
		b := src[i]
		if inString {
			lastCode = i + 1
			if escaped {
				escaped = false
				continue
			}
			switch b {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
			lastCode = i + 1
		case '{', '[':
			depth++
			lastCode = i + 1
		case '}', ']':
			if depth == 0 {
				return 0, 0, false, false
			}
			depth--
			lastCode = i + 1
		case '/':
			if i+1 < end && src[i+1] == '/' {
				i += 2
				for i < end && src[i] != '\n' {
					i++
				}
				continue
			}
			if i+1 < end && src[i+1] == '*' {
				closeIdx := bytes.Index(src[i+2:end], []byte("*/"))
				if closeIdx < 0 {
					return 0, 0, false, false
				}
				i = i + 2 + closeIdx + 1
				continue
			}
			lastCode = i + 1
		case ',':
			if depth == 0 {
				return lastCode, i + 1, true, true
			}
			lastCode = i + 1
		case ' ', '\t', '\r', '\n':
		default:
			lastCode = i + 1
		}
	}
	if depth != 0 || inString {
		return 0, 0, false, false
	}
	return lastCode, end, false, true
}

func scanTOMLArrayLayout(src []byte) (formattedList, bool) {
	if len(src) < 2 || src[0] != '[' || src[len(src)-1] != ']' {
		return formattedList{}, false
	}
	res := formattedList{newline: string(lineEnding(src))}
	i := 1
	end := len(src) - 1
	for i < end {
		triviaStart := i
		next, comment := skipTOMLTrivia(src, i, end)
		if comment {
			res.hasLayout = true
		}
		i = next
		if i >= end {
			res.tail = string(src[triviaStart:end])
			res.hasLayout = res.hasLayout || strings.ContainsRune(res.tail, '\n')
			break
		}
		leading := string(src[triviaStart:i])
		res.hasLayout = res.hasLayout || strings.ContainsRune(leading, '\n')
		elemStart := i
		elemEnd, afterComma, hadComma, ok := scanTOMLValueEnd(src, elemStart, end)
		if !ok {
			return formattedList{}, false
		}
		item, afterItem := scannedListItem(src, leading, elemStart, elemEnd, afterComma, end, hadComma, endOfTOMLCommentsOnTheSameLine)
		res.items = append(res.items, item)
		res.hasLayout = res.hasLayout || item.hasCommentOutsideLeading()
		res.trailingComma = hadComma
		if !hadComma {
			res.tail = string(src[afterItem:end])
			res.hasLayout = res.hasLayout || strings.ContainsRune(res.tail, '\n')
			break
		}
		i = afterItem
	}
	return res, true
}

func skipTOMLTrivia(src []byte, i, end int) (int, bool) {
	sawComment := false
	for i < end {
		switch src[i] {
		case ' ', '\t', '\r', '\n':
			i++
		case '#':
			sawComment = true
			i++
			for i < end && src[i] != '\n' {
				i++
			}
		default:
			return i, sawComment
		}
	}
	return i, sawComment
}

func scanTOMLValueEnd(src []byte, start, end int) (elemEnd, next int, hadComma, ok bool) {
	depth := 0
	lastCode := start
	for i := start; i < end; i++ {
		b := src[i]
		switch {
		case b == '"' && i+2 < end && src[i+1] == '"' && src[i+2] == '"':
			closeIdx := findTOMLMultilineBasicEnd(src, i+3, end)
			if closeIdx < 0 {
				return 0, 0, false, false
			}
			i = closeIdx - 1
			lastCode = closeIdx
		case b == '\'' && i+2 < end && src[i+1] == '\'' && src[i+2] == '\'':
			closeIdx := findTOMLMultilineLiteralEnd(src, i+3, end)
			if closeIdx < 0 {
				return 0, 0, false, false
			}
			i = closeIdx - 1
			lastCode = closeIdx
		case b == '"':
			i++
			escaped := false
			closed := false
			for i < end && !closed {
				switch {
				case escaped:
					escaped = false
				case src[i] == '\\':
					escaped = true
				case src[i] == '"':
					closed = true
				}
				if !closed {
					i++
				}
			}
			if !closed {
				return 0, 0, false, false
			}
			lastCode = i + 1
		case b == '\'':
			closeIdx := bytes.IndexByte(src[i+1:end], '\'')
			if closeIdx < 0 {
				return 0, 0, false, false
			}
			i = i + 1 + closeIdx
			lastCode = i + 1
		case b == '{' || b == '[':
			depth++
			lastCode = i + 1
		case b == '}' || b == ']':
			if depth == 0 {
				return 0, 0, false, false
			}
			depth--
			lastCode = i + 1
		case b == '#':
			for i < end && src[i] != '\n' {
				i++
			}
		case b == ',':
			if depth == 0 {
				return lastCode, i + 1, true, true
			}
			lastCode = i + 1
		case b == ' ' || b == '\t' || b == '\r' || b == '\n':
		default:
			lastCode = i + 1
		}
	}
	if depth != 0 {
		return 0, 0, false, false
	}
	return lastCode, end, false, true
}

func findTOMLMultilineBasicEnd(src []byte, i, end int) int {
	escaped := false
	for i < end {
		if escaped {
			escaped = false
			i++
			continue
		}
		if src[i] == '\\' {
			escaped = true
			i++
			continue
		}
		if i+2 < end && src[i] == '"' && src[i+1] == '"' && src[i+2] == '"' {
			j := i + 3
			quotes := 0
			for j < end && src[j] == '"' && quotes < 2 {
				j++
				quotes++
			}
			return j
		}
		i++
	}
	return -1
}

func findTOMLMultilineLiteralEnd(src []byte, i, end int) int {
	for i < end {
		if i+2 < end && src[i] == '\'' && src[i+1] == '\'' && src[i+2] == '\'' {
			j := i + 3
			quotes := 0
			for j < end && src[j] == '\'' && quotes < 2 {
				j++
				quotes++
			}
			return j
		}
		i++
	}
	return -1
}

func rebuildFormattedList(
	parsed formattedList,
	oldValues []any,
	sequence []any,
	renderItem func(any) (string, error),
	allowTrailingComma bool,
) ([]byte, bool, error) {
	if !parsed.hasLayout || len(parsed.items) == 0 || len(sequence) == 0 || len(oldValues) != len(parsed.items) {
		return nil, false, nil
	}

	oldKeys := make([]string, len(oldValues))
	oldIDs := make([]string, len(oldValues))
	for i, val := range oldValues {
		encoded, err := json.Marshal(val)
		if err != nil {
			return nil, false, err
		}
		oldKeys[i] = string(encoded)
		oldIDs[i] = listEntryIdentity(val)
	}

	matched := make([]int, len(sequence))
	exact := make([]bool, len(sequence))
	used := make([]bool, len(oldValues))
	for i := range matched {
		matched[i] = -1
	}

	newKeys := make([]string, len(sequence))
	newIDs := make([]string, len(sequence))
	for j, entry := range sequence {
		encoded, err := json.Marshal(entry)
		if err != nil {
			return nil, false, err
		}
		newKeys[j] = string(encoded)
		newIDs[j] = listEntryIdentity(entry)
		for i, oldKey := range oldKeys {
			if !used[i] && oldKey == newKeys[j] {
				used[i] = true
				matched[j] = i
				exact[j] = true
				break
			}
		}
	}

	for j := range sequence {
		if matched[j] >= 0 || newIDs[j] == "" {
			continue
		}
		for i, oldID := range oldIDs {
			if !used[i] && listEntryIdentitiesNameTheSameEntry(oldID, newIDs[j]) {
				used[i] = true
				matched[j] = i
				break
			}
		}
	}

	indent := detectListItemIndent(parsed.items)
	var buf strings.Builder
	buf.WriteByte('[')
	previousEntryEndsWithComment := false
	for j, entry := range sequence {
		var leading, raw string
		var kept formattedListItem
		if idx := matched[j]; idx >= 0 {
			kept = parsed.items[idx]
			leading = parsed.items[idx].leading
			if exact[j] {
				raw = parsed.items[idx].raw
			} else {
				rendered, err := renderItem(entry)
				if err != nil {
					return nil, false, err
				}
				raw = rendered
			}
		} else {
			leading = parsed.newline + indent
			rendered, err := renderItem(entry)
			if err != nil {
				return nil, false, err
			}
			raw = rendered
		}
		if j > 0 && !strings.ContainsRune(leading, '\n') || previousEntryEndsWithComment && !startsOnNewLine(leading) {
			leading = parsed.newline + indent + strings.TrimLeft(leading, " \t")
		}
		buf.WriteString(leading)
		buf.WriteString(raw)
		writesComma := j < len(sequence)-1 || (allowTrailingComma && parsed.trailingComma)
		if writesComma || strings.TrimSpace(kept.betweenValueAndComma) != "" {
			buf.WriteString(kept.betweenValueAndComma)
		}
		if writesComma {
			buf.WriteByte(',')
		}
		buf.WriteString(kept.commentOnTheSameLine)
		previousEntryEndsWithComment = kept.commentOnTheSameLine != ""
	}
	if previousEntryEndsWithComment && !startsOnNewLine(parsed.tail) {
		buf.WriteString(parsed.newline)
		buf.WriteString(strings.TrimLeft(parsed.tail, " \t"))
	} else {
		buf.WriteString(parsed.tail)
	}
	buf.WriteByte(']')
	return []byte(buf.String()), true, nil
}

func detectListItemIndent(items []formattedListItem) string {
	for _, item := range items {
		if idx := strings.LastIndexByte(item.leading, '\n'); idx >= 0 {
			lastLine := item.leading[idx+1:]
			indent := lastLine[:len(lastLine)-len(strings.TrimLeft(lastLine, " \t"))]
			if indent != "" {
				return indent
			}
		}
	}
	return "  "
}

func listEntryIdentitiesNameTheSameEntry(oldIdentity, newIdentity string) bool {
	if oldIdentity == newIdentity {
		return true
	}
	oldName, oldIsString := strings.CutPrefix(oldIdentity, "str:")
	newName, newIsString := strings.CutPrefix(newIdentity, "str:")
	if !oldIsString || !newIsString {
		return false
	}
	oldName, newName = strings.ToLower(oldName), strings.ToLower(newName)
	return oldName == newName || strings.HasSuffix(newName, "/"+oldName) || strings.HasSuffix(oldName, "/"+newName)
}

func listEntryIdentity(entry any) string {
	switch value := entry.(type) {
	case string:
		if at := strings.LastIndexByte(value, '@'); at > 0 {
			return "str:" + value[:at]
		}
		return "str:" + value
	case map[string]any:
		name, ok := value["name"].(string)
		if !ok || name == "" {
			return ""
		}
		registry, _ := value["registry"].(string)
		if registry == "" {
			return "str:" + name
		}
		return "obj:" + registry + "\x00" + name
	default:
		return ""
	}
}
