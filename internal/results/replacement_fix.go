package results

import (
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
)

// SafeReplacementFix creates an automatic fix for a validated replacement.
func SafeReplacementFix(description string, replacement sourcetext.Replacement) Fix {
	return Fix{
		Description:   description,
		Applicability: applicability.Safe,
		Edits:         []Edit{{Start: replacement.Start, End: replacement.End, Replacement: replacement.Text}},
	}
}
