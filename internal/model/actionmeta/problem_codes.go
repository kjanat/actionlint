package actionmeta

// ProblemCode is chosen at detection, and messages are never parsed to recover it.
type ProblemCode string

const (
	CodeCoercion                           ProblemCode = "coercion"
	CodeStringCondition                    ProblemCode = "string-conditions"
	CodeJoinLiteral                        ProblemCode = "join-literal"
	CodeSwappedStartsWithEndsWithArguments ProblemCode = "swapped-startswith-endswith-arguments"
	CodeCollectionComparison               ProblemCode = "collection-comparison"
	CodeObjectStringComparison             ProblemCode = "object-string-comparison"
	CodeEmptyContextProperty               ProblemCode = "empty-context-property"
	CodeForeignContextProperty             ProblemCode = "context-property-of-another-step"
	CodeOwnStepEnvironment                 ProblemCode = "env-of-the-same-step"
	CodeActionStepEnvironment              ProblemCode = "env-of-action-steps"
	CodeConstantCondition                  ProblemCode = "constant-condition"
	CodeInvalidJSON                        ProblemCode = "invalid-json"
	CodeFormatPlaceholder                  ProblemCode = "format-placeholder"
	CodeUnusedFormatArgument               ProblemCode = "unused-format-argument"
	CodeMissingField                       ProblemCode = "missing-field"
	CodeUnexpectedField                    ProblemCode = "unexpected-field"
	CodeMisspelledActionMetadataKey        ProblemCode = "misspelled-action-metadata-key"
	CodeExtraKey                           ProblemCode = "extra-key"
	CodeNonBooleanRequired                 ProblemCode = "non-boolean-required"
	CodeInvalidFieldType                   ProblemCode = "invalid-field-type"
	CodeDuplicateField                     ProblemCode = "duplicate-field"
	CodeNestingDepth                       ProblemCode = "nesting-depth"
	CodeExpressionForbidden                ProblemCode = "expression-forbidden"
	CodeMissingFile                        ProblemCode = "missing-file"
	CodeInvalidDockerfile                  ProblemCode = "invalid-dockerfile"
	CodeInvalidStepID                      ProblemCode = "invalid-step-id"
	CodeDuplicateStepID                    ProblemCode = "duplicate-step-id"
	CodeInvalidInputID                     ProblemCode = "invalid-input-id"
	CodeInvalidOutputID                    ProblemCode = "invalid-output-id"
	CodeInvalidStep                        ProblemCode = "invalid-step"
	CodeConflictingStepKind                ProblemCode = "conflicting-step-kind"
	CodeMissingStepKind                    ProblemCode = "missing-step-kind"
	CodeMissingShell                       ProblemCode = "missing-shell"
	CodeInvalidReference                   ProblemCode = "invalid-reference"
	CodeReusableWorkflow                   ProblemCode = "reusable-workflow"
	CodeExpressionSyntax                   ProblemCode = "expression-syntax"
	CodeExpressionContext                  ProblemCode = "expression-context"
	CodeExpressionReference                ProblemCode = "expression-reference"
	CodeUnknownProperty                    ProblemCode = "unknown-property"
	CodeExpressionCall                     ProblemCode = "expression-call"
	CodeExpressionType                     ProblemCode = "expression-type"
	CodeJSONMemberCollision                ProblemCode = "json-member-collision"
	CodeRuntimeUnsupported                 ProblemCode = "runtime-unsupported"
	CodeRuntimeRemoved                     ProblemCode = "runtime-removed"
	CodeRuntimeDeprecated                  ProblemCode = "runtime-deprecated"
	CodePreIfWithoutPre                    ProblemCode = "pre-if-without-pre"
	CodePostIfWithoutPost                  ProblemCode = "post-if-without-post"
	CodeBrandingIcon                       ProblemCode = "invalid-branding-icon"
	CodeBrandingColor                      ProblemCode = "invalid-branding-color"
	CodeEmptyDeprecationMessage            ProblemCode = "empty-deprecation-message"
	CodeUnknownInput                       ProblemCode = "unknown-input"
	CodeDeprecatedInput                    ProblemCode = "deprecated-input"
	CodeRequiredInput                      ProblemCode = "required-input"
	CodeYAMLAnchor                         ProblemCode = "yaml-anchor"
	CodeYAMLAlias                          ProblemCode = "yaml-alias"
	CodeYAMLTag                            ProblemCode = "yaml-tag"
	CodeMetadataParse                      ProblemCode = "yaml"
	CodeMetadataRead                       ProblemCode = "metadata-read"
	CodeMetadataEmpty                      ProblemCode = "metadata-empty"
)

// Structural reports whether the code describes the shape of the manifest, which the schema checks read from the YAML tree.
func (code ProblemCode) Structural() bool {
	switch code {
	case CodeMissingField, CodeUnexpectedField, CodeExtraKey, CodeNonBooleanRequired, CodeInvalidFieldType,
		CodeDuplicateField, CodeNestingDepth, CodeExpressionForbidden,
		CodeInvalidStep, CodeConflictingStepKind, CodeMissingStepKind,
		CodeYAMLAnchor, CodeYAMLAlias, CodeYAMLTag,
		CodeMetadataParse, CodeMetadataEmpty:
		return true
	default:
		return false
	}
}
