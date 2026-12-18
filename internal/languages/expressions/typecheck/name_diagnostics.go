package typecheck

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/messages"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprtypes"
)

func (sema *Checker) readsAnUnavailableContext(reference syntax.Node) bool {
	for {
		switch node := reference.(type) {
		case *syntax.VariableNode:
			_, declared := sema.vars[node.Name]
			return declared && !slices.Contains(sema.availableContexts, node.Name)
		case *syntax.ObjectDerefNode:
			reference = node.Receiver
		case *syntax.ArrayDerefNode:
			reference = node.Receiver
		case *syntax.IndexAccessNode:
			reference = node.Operand
		default:
			return false
		}
	}
}

func (sema *Checker) missingProperty(node, receiver syntax.Node, name string, object exprtypes.ObjectType) {
	if sema.readsAnUnavailableContext(receiver) {
		return
	}
	path := syntax.DisplayReference(receiver)
	kind := unknownProperty
	suffix := ""
	key := strings.ToLower(path)
	if key == "github.event" || strings.HasPrefix(key, "github.event.") || strings.HasPrefix(key, "github.event[") {
		kind = unknownEventProperty
		suffix = " for the configured workflow events"
	}
	if path == "" {
		path = "this object"
	}
	var candidates []string
	for candidate := range object.Properties() {
		candidates = append(candidates, candidate)
	}
	suggestion := messages.CloseName(name, candidates)
	if suggestion != "" {
		sema.dereferenceErrorf(kind, node, "property %q is not defined in %s; did you mean %q?", name, path, object.PropertyName(suggestion))
	} else {
		sema.dereferenceErrorf(kind, node, "property %q is not defined in %s%s", name, path, suffix)
	}
}
