package introducedfindings

import (
	"regexp"

	"actionlint.kjanat.dev/v2/internal/results"
)

type FindingLocation struct {
	Rule           string
	Path           string
	EnclosingNode  string
	MessageSubject string
	LineText       string
	Column         int
}

var (
	elementIndexInAddress = regexp.MustCompile(`\[\d+\]`)
	lineOrColumnInMessage = regexp.MustCompile(`\b(line|column) \d+`)
	lineColumnInMessage   = regexp.MustCompile(`\d+:\d+`)

	messageThroughFirstQuotedValue = regexp.MustCompile(`^[^"]*"(?:[^"\\]|\\.)*"`)
)

func LocationOfFinding(finding results.PublishedDiagnostic, path string) FindingLocation {
	enclosingNode := ""
	if finding.Reference != nil {
		enclosingNode = elementIndexInAddress.ReplaceAllString(finding.Reference.Address, "[]")
	}
	message := lineOrColumnInMessage.ReplaceAllString(finding.Message, "$1 #")
	message = lineColumnInMessage.ReplaceAllString(message, "#:#")
	if subject := messageThroughFirstQuotedValue.FindString(message); subject != "" {
		message = subject
	}
	return FindingLocation{
		Rule: finding.Rule, Path: path, EnclosingNode: enclosingNode, MessageSubject: message,
		LineText: finding.Excerpt.Line, Column: finding.Start.Column,
	}
}

func RemoveFindingsPresentAtBase(
	current []results.PublishedDiagnostic, currentPath func(string) string,
	base []results.PublishedDiagnostic, basePath func(string) string,
) (introduced []results.PublishedDiagnostic, removed int) {
	unmatchedBaseFindings := map[FindingLocation]int{}
	for _, finding := range base {
		unmatchedBaseFindings[LocationOfFinding(finding, basePath(finding.Path))]++
	}
	introduced = make([]results.PublishedDiagnostic, 0, len(current))
	for _, finding := range current {
		location := LocationOfFinding(finding, currentPath(finding.Path))
		if unmatchedBaseFindings[location] > 0 {
			unmatchedBaseFindings[location]--
			removed++
			continue
		}
		introduced = append(introduced, finding)
	}
	return introduced, removed
}
