package scripts

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// unknownText stands for output that only the run knows.
	unknownText = "\uE000"

	// A script takes one of the two paths in pathStart + first + pathNext + second + pathEnd.
	pathStart = "\uE001"
	pathNext  = "\uE002"
	pathEnd   = "\uE003"
	// pathStop follows the last output of a path that exits.
	pathStop = "\uE004"
	// unknownLineEnd makes the rest of an unfinished line unknown.
	unknownLineEnd = "\uE005"

	pathMarkers = pathStart + pathNext + pathEnd + pathStop + unknownLineEnd

	// maximumPaths bounds the unfinished records of a script. Further paths give no names.
	maximumPaths = 32
)

var expressionInsertion = regexp.MustCompile(`(?s)\$\{\{.*?\}\}`)

// EnvironmentFileNames returns the variables that a script writes to GITHUB_ENV on at least one path. It omits names that only the run knows.
func EnvironmentFileNames(text, shell string) []string {
	if strings.ContainsAny(text, unknownText+pathMarkers) {
		return nil
	}
	text = expressionInsertion.ReplaceAllString(text, unknownText)
	var reader pathReader
	switch ShellExecutableName(shell) {
	case "bash", "sh":
		reader.rest = shellEnvironmentFile(text)
	case "pwsh", "powershell":
		reader.rest = powerShellEnvironmentFile(text)
	}
	reader.finish(reader.read([]recordState{{}}))
	return reader.names
}

// pathReader reads the records of every path through a script.
type pathReader struct {
	rest  string
	names []string
}

// read stops at the end of the current path and returns the state of the runner's reader for each way to get there.
func (r *pathReader) read(states []recordState) []recordState {
	for {
		index := strings.IndexAny(r.rest, pathMarkers)
		if index < 0 {
			states = r.write(states, r.rest)
			r.rest = ""
			return states
		}
		_, size := utf8.DecodeRuneInString(r.rest[index:])
		text, marker := r.rest[:index], r.rest[index:index+size]
		r.rest = r.rest[index+size:]
		states = r.write(states, text)
		switch marker {
		case pathStart:
			first := r.read(states)
			states = distinctStates(append(slices.Clone(first), r.read(states)...))
		case pathStop:
			r.finish(states)
			states = nil
		case unknownLineEnd:
			for i := range states {
				if states[i].line != "" {
					states[i].line += unknownText
				}
			}
		default:
			return states
		}
	}
}

func (r *pathReader) write(states []recordState, text string) []recordState {
	var next []recordState
	for _, state := range states {
		lines := strings.Split(state.line+text, "\n")
		valid := true
		for _, line := range lines[:len(lines)-1] {
			if state, valid = r.readLine(state, line); !valid {
				break
			}
		}
		if valid {
			state.line = lines[len(lines)-1]
			next = append(next, state)
		}
	}
	return distinctStates(next)
}

func (r *pathReader) readLine(state recordState, line string) (next recordState, valid bool) {
	next, name, problem := state.readLine(line)
	if name != "" && !strings.Contains(name, unknownText) && !slices.Contains(r.names, name) {
		r.names = append(r.names, name)
	}
	return next, problem == ""
}

func (r *pathReader) finish(states []recordState) {
	for _, state := range states {
		r.readLine(state, state.line)
	}
}

func distinctStates(states []recordState) []recordState {
	var distinct []recordState
	for _, state := range states {
		if len(distinct) < maximumPaths && !slices.Contains(distinct, state) {
			distinct = append(distinct, state)
		}
	}
	return distinct
}
