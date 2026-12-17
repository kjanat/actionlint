package correctness

import (
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

var ContainerActionOverridePrecedenceRule = &define.Rule{
	Name:            "container-action-override-precedence",
	Description:     "Report when the manifest supplies a Docker command field also supplied by the caller",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	DefaultLevel:    "info",
	SupportsActions: true,
	Explanation:     "For the main container command the runner prefers a nonempty runs.entrypoint and any runs.args sequence, including an empty one. Manifest expressions can still read caller inputs.",
	Help:            "Use the inputs the manifest references to configure the container command.",
	DeclaredBy:      "action metadata traversal",
}

var MissingFileRule = &define.Rule{
	Scope:           rule.CompositeConfiguration,
	Name:            "missing-file",
	Description:     "Report referenced files confirmed missing from the inspected source",
	Category:        "correctness",
	Subcategory:     "files",
	Recommended:     true,
	SupportsActions: true,
	Explanation:     "Report missing files that action metadata references in runs.main, runs.pre, runs.post or a local Dockerfile. Paths resolve from the action directory. A missing file that the repository's Git ignore rules match is build output, and the rule reports it as information.",
	Help:            "Fix the path or add the file. Build output must exist before a workflow runs the action from a checkout, and the refs that other repositories use must contain it.",
	DeclaredBy:      "action metadata traversal",
}

var UnknownInputRule = &define.Rule{
	Name:            "unknown-input",
	Description:     "Report action inputs absent from the available input declaration",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Help:            "Use an input declared by the referenced action.",
	DeclaredBy:      "action metadata traversal",
}

var RequiredInputRule = &define.Rule{
	Name:            "required-input",
	Description:     "Report required action inputs missing from a known input mapping",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Help:            "Supply the input, or use an action version that gives it a default.",
	DeclaredBy:      "action metadata traversal",
}

var DeprecatedInputRule = &define.Rule{
	Name:            "deprecated-input",
	Description:     "Report supplied action inputs marked as deprecated",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Help:            "Follow the action's deprecation message.",
	DeclaredBy:      "action metadata traversal",
}

var ActionRuntimeRule = &define.Rule{
	Name:            "action-runtime",
	Description:     "Validate action runtimes accepted by GitHub Actions runners",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Explanation:     "Report unsupported, removed or deprecated runs.using values in action metadata and referenced actions.",
	Help:            "Use a supported runtime, or update the referenced action.",
	DeclaredBy:      "action metadata traversal",
}

var ActionBrandingRule = &define.Rule{
	Name:            "action-branding",
	Description:     "Validate action branding icons and colors",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Help:            "Use a supported icon and color.",
	DeclaredBy:      "action metadata traversal",
}

var ActionInputDeprecationRule = &define.Rule{
	Name:            "action-input-deprecation",
	Description:     "Report empty deprecation messages in action input declarations",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Help:            "Say what replaces the input, or remove deprecationMessage.",
	DeclaredBy:      "action metadata traversal",
}

var InvalidDockerfileRule = &define.Rule{
	Name:            "invalid-dockerfile",
	Description:     "Validate that a Docker action's image is a Dockerfile or a docker:// image",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Help:            "Point runs.image at a Dockerfile or write a registry image as docker://<image>.",
	DeclaredBy:      "action metadata traversal",
}

var ActionMetadataReadRule = &define.Rule{
	Name:            "action-metadata-read",
	Description:     "Report action metadata that could not be read",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Help:            "Check access to the metadata file and fix the reported error.",
	DeclaredBy:      "action metadata traversal",
}
