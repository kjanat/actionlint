package introducedfindings

import "actionlint.kjanat.dev/v2/internal/results"

type FindingLocation struct {
	Rule     string
	Path     string
	LineText string
	Column   int
}

func LocationOfFinding(finding results.PublishedDiagnostic, path string) FindingLocation {
	return FindingLocation{Rule: finding.Rule, Path: path, LineText: finding.Excerpt.Line, Column: finding.Start.Column}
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
