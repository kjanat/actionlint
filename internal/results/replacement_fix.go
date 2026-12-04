package results

import (
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
)

// ReplacementFix creates a fix for a validated replacement.
func ReplacementFix(description string, kind applicability.Applicability, replacement sourcetext.Replacement) Fix {
	return Fix{
		Description:   description,
		Applicability: kind,
		Edits:         []Edit{{Start: replacement.Start, End: replacement.End, Replacement: replacement.Text}},
	}
}
