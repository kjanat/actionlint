package parser

import (
	"fmt"

	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
)

// githubYAMLEventLimit is the number of YAML parsing events GitHub reads from a workflow file.
// An alias counts the events of its anchor again. GitHub rejects a file past the limit with
// "Maximum YAML nodes exceeded" and names no position.
//
// https://github.com/actions/runner/blob/34c96b712197f3952e87e3c45135824c8d3b96ab/src/Sdk/WorkflowParser/Conversion/YamlObjectReader.cs#L420-L425
const githubYAMLEventLimit = 50000

// The stream and the document each have a start event and an end event.
const streamAndDocumentEvents = 4

type yamlEventCount struct {
	events int
	// aliasInTheDocument is the alias in the source text whose anchor is being counted.
	aliasInTheDocument *codec.Node
	open               map[*codec.Node]bool
	pastTheLimit       *codec.Node
}

// aliasPastTheYAMLEventLimit returns the alias in the source text whose expansion takes the
// document past the limit, or the node that does so outside any alias.
func aliasPastTheYAMLEventLimit(root *codec.Node) *codec.Node {
	count := yamlEventCount{events: streamAndDocumentEvents, open: map[*codec.Node]bool{}}
	count.read(root)
	return count.pastTheLimit
}

func (c *yamlEventCount) read(node *codec.Node) {
	if node == nil || c.pastTheLimit != nil {
		return
	}
	switch node.Kind {
	case codec.AliasNode:
		if node.Alias == nil || c.open[node.Alias] {
			return
		}
		written := c.aliasInTheDocument == nil
		if written {
			c.aliasInTheDocument = node
		}
		c.open[node.Alias] = true
		c.read(node.Alias)
		delete(c.open, node.Alias)
		if written {
			c.aliasInTheDocument = nil
		}
		return
	case codec.ScalarNode:
		c.add(node, 1)
		return
	case codec.SequenceNode, codec.MappingNode:
		c.add(node, 2)
	case codec.DocumentNode:
	}
	for _, child := range node.Content {
		c.read(child)
	}
}

func (c *yamlEventCount) add(node *codec.Node, events int) {
	c.events += events
	if c.events <= githubYAMLEventLimit {
		return
	}
	c.pastTheLimit = node
	if c.aliasInTheDocument != nil {
		c.pastTheLimit = c.aliasInTheDocument
	}
}

func yamlEventLimitError(at *codec.Node) error {
	message := fmt.Sprintf("the document expands to more than %d YAML events here, and GitHub rejects the file", githubYAMLEventLimit)
	return codec.NewAdmissionError(codec.NewLoadError(message, codec.Mark{Line: at.Line, Column: at.Column}))
}
