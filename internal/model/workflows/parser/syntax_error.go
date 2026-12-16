package parser

import (
	"fmt"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/severity"
)

type SyntaxError struct {
	Message  string
	Position sourcetext.Position
	Kind     string
	// Code is empty outside the workflow parser.
	Code        Code
	Complete    bool
	Severity    severity.Severity
	Replacement *sourcetext.Replacement
	LoadVerdict LoadVerdict
}

// LoadVerdict is what GitHub does with a workflow file that has the finding.
type LoadVerdict uint8

const (
	// GitHubRejectsTheFile is the verdict of each finding the parser records no other verdict for.
	GitHubRejectsTheFile LoadVerdict = iota
	// GitHubLoadsTheFile marks a finding that GitHub loads the file with. GitHub ignores the part
	// or fails the run later.
	GitHubLoadsTheFile
)

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("%d:%d: %s [%s]", e.Position.Line, e.Position.Column, e.Message, e.Kind)
}
