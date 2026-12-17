package suspicious

import "actionlint.kjanat.dev/v2/internal/checking/define"

var MisspelledActionMetadataKeyRule = &define.Rule{
	Name:            "misspelled-action-metadata-key",
	Description:     "Report action metadata keys that misspell an absent documented key",
	Category:        "suspicious",
	Subcategory:     "actions",
	Recommended:     true,
	DefaultLevel:    "warn",
	SupportsActions: true,
	Explanation:     "The runner accepts extra keys at the top level of action metadata and in each input declaration, and GitHub ignores them. The rule reports an extra key when it is one edit away from a documented key that the same mapping lacks, for example outputz in metadata without outputs. The syntax-check rule reports every other extra key as a warning.",
	Help:            "Rename the key to the suggested documented key. To keep an extension key, rename it or suppress the finding.",
	DeclaredBy:      "action metadata traversal",
}
