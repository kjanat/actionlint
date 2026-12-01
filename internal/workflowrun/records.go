package workflowrun

import (
	"errors"
	"fmt"
	"strings"
)

// Records decodes both forms of GitHub's environment files.
func Records(text string) (map[string]string, error) {
	result := map[string]string{}
	for text != "" {
		var line string
		line, text, _ = strings.Cut(text, "\n")
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		key, value, eq := strings.Cut(line, "=")
		name, delimiter, heredoc := strings.Cut(line, "<<")
		if eq && (!heredoc || len(key) < len(name)) && key != "" {
			result[key] = value
			continue
		}
		if !heredoc || name == "" || delimiter == "" {
			return nil, errors.New("invalid environment file record")
		}
		var lines []string
		for {
			if text == "" {
				return nil, fmt.Errorf("unterminated environment file value %q", name)
			}
			line, text, _ = strings.Cut(text, "\n")
			line = strings.TrimSuffix(line, "\r")
			if line == delimiter {
				break
			}
			lines = append(lines, line)
		}
		result[name] = strings.Join(lines, "\n")
	}
	return result, nil
}
