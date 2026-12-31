package scripts

import (
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
)

// MayExportEnvironment reports whether a script or an input can add variables to the env context of later steps.
func MayExportEnvironment(text string) bool {
	lower := strings.ToLower(text)
	for _, marker := range []string{"github_env", "set-env", "exportvariable"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	found := false
	complete := syntax.VisitEmbedded(text, func(node syntax.Node) { found = found || readsEnvironmentFile(node) })
	return found || !complete
}

func readsEnvironmentFile(node syntax.Node) bool {
	switch node := node.(type) {
	case *syntax.ObjectDerefNode:
		variable, ok := node.Receiver.(*syntax.VariableNode)
		return ok && strings.EqualFold(variable.Name, "github") && strings.EqualFold(node.Property, "env")
	case *syntax.IndexAccessNode:
		variable, ok := node.Operand.(*syntax.VariableNode)
		if !ok || !strings.EqualFold(variable.Name, "github") {
			return false
		}
		key, literal := node.Index.(*syntax.StringNode)
		return !literal || strings.EqualFold(key.Value, "env")
	default:
		return false
	}
}
