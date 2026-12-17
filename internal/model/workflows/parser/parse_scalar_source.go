package parser

import (
	"slices"
	"strings"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"

	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/sourcemap"
)

func (p *Parser) IndexScalarSources(root *codec.Node) {
	p.scalarContexts = make(map[sourcetext.Position]sourcemap.Context)
	p.scalarSources = make(map[sourcetext.Position]*definition.ScriptSource)
	anchorKeys := make(map[sourcetext.Position]string)
	aliasKeys := make(map[sourcetext.Position][]string)
	p.indexScalarComments(root)
	var visit func(*codec.Node, sourcemap.Context)
	visit = func(n *codec.Node, context sourcemap.Context) {
		if n == nil {
			return
		}
		if n.Kind == codec.ScalarNode {
			p.scalarContexts[*PosAt(n)] = context
		}
		switch n.Kind {
		case codec.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				key, value := n.Content[i].Value, n.Content[i+1]
				if value.Kind == codec.ScalarNode && value.Anchor != "" {
					anchorKeys[*PosAt(value)] = key
				}
				if value.Kind == codec.AliasNode && value.Alias != nil && value.Alias.Kind == codec.ScalarNode {
					aliasKeys[*PosAt(value.Alias)] = append(aliasKeys[*PosAt(value.Alias)], key)
				}
			}
		case codec.SequenceNode:
			for _, value := range n.Content {
				if value.Kind == codec.AliasNode && value.Alias != nil && value.Alias.Kind == codec.ScalarNode {
					aliasKeys[*PosAt(value.Alias)] = append(aliasKeys[*PosAt(value.Alias)], "")
				}
			}
		case codec.DocumentNode, codec.ScalarNode, codec.AliasNode:
		}
		if n.Kind == codec.MappingNode || n.Kind == codec.SequenceNode {
			context.Flow = context.Flow || n.Style&codec.FlowStyle != 0
			if !context.Flow {
				context.Indent = scalarCollectionIndent(n, p.sourceLines)
			}
		}
		for _, child := range n.Content {
			visit(child, context)
		}
	}
	visit(root, sourcemap.Context{Indent: -1})
	p.scalarsRepeatedByAnotherKey = make(map[sourcetext.Position]bool)
	for anchored, keys := range aliasKeys {
		anchorKey, keyed := anchorKeys[anchored]
		p.scalarsRepeatedByAnotherKey[anchored] = !keyed || slices.ContainsFunc(keys, func(key string) bool { return key != anchorKey })
	}
}

// Collection positions can point at properties preceding their first entry.
func scalarCollectionIndent(node *codec.Node, lines []string) int {
	indent := node.Column - 1
	if len(node.Content) == 0 {
		return indent
	}
	first := node.Content[0]
	if node.Kind == codec.MappingNode {
		if node.Anchor != "" || node.Style&codec.TaggedStyle != 0 {
			indent = first.Column - 1
			if len(node.Content) > 1 && node.Content[1].Line > first.Line {
				declaration := lines[node.Content[1].Line-1]
				prefix := strings.TrimLeft(declaration, " ")
				if prefix == ":" || strings.HasPrefix(prefix, ": ") || strings.HasPrefix(prefix, ":\t") {
					indent = len(declaration) - len(prefix)
				}
			}
		}
	} else if first.Line != node.Line {
		for line := node.Line; line <= first.Line; line++ {
			declaration := []rune(lines[line-1])
			start := 0
			if line == node.Line {
				start = node.Column - 1
			}
			prefix := strings.TrimLeft(string(declaration[start:]), " ")
			if prefix == "-" || strings.HasPrefix(prefix, "- ") || strings.HasPrefix(prefix, "-\t") {
				return len(declaration) - utf8.RuneCountInString(prefix)
			}
		}
	}
	return indent
}

func (p *Parser) ScriptSource(n *codec.Node) *definition.ScriptSource {
	if n == nil || n.Kind != 0 && n.Kind != codec.ScalarNode {
		return nil
	}
	if p.scalarContexts == nil {
		// Standalone parser users can request a source map before parsing a tree.
		scriptSource := strings.Join(p.sourceLines, "\n")
		if p.scalarDocument != nil {
			scriptSource = scalarDocumentSource(p.scalarDocument)
		}
		root, err := codec.ParseYAML([]byte(scriptSource))
		if err != nil {
			return nil
		}
		p.IndexScalarSources(root)
	}
	cached := p.scalarSource(*PosAt(n), n.Value)
	if cached == nil {
		return nil
	}
	cloned := cloneScriptSource(*cached)
	return &cloned
}

func (p *Parser) scalarSource(key sourcetext.Position, value string) *definition.ScriptSource {
	if scriptSource, exists := p.scalarSources[key]; exists {
		if scriptSource != nil && scriptSource.Value != value {
			return nil
		}
		return scriptSource
	}
	p.scalarSources[key] = nil
	context, exists := p.scalarContexts[key]
	if !exists {
		return nil
	}
	decoded, err := p.scalarDocument.Decode(key, context)
	if err != nil || decoded.Value != value {
		return nil
	}
	scriptSource := definition.NewScriptSource(decoded.Value)
	scriptSource.Literal = decoded.Literal
	scriptSource.ContentStart = decoded.Start
	scriptSource.ScalarEnd = decoded.End
	scriptSource.Comments = p.scalarComments[key].comments(p.sourceLines, scriptSource)
	scriptSource.Spans = decoded.Spans
	scriptSource.RepeatedByAnotherKey = p.scalarsRepeatedByAnotherKey[key]
	p.scalarSources[key] = scriptSource
	return scriptSource
}

// A new reference field in ScriptSource shares storage until cloneScriptSource detaches it.
func cloneScriptSource(scriptSource definition.ScriptSource) definition.ScriptSource {
	scriptSource.Lines = slices.Clone(scriptSource.Lines)
	scriptSource.Spans = slices.Clone(scriptSource.Spans)
	scriptSource.Comments = slices.Clone(scriptSource.Comments)
	return scriptSource
}

func scalarDocumentSource(document *sourcemap.Document) string {
	var scriptSource strings.Builder
	for i := range document.LineCount() {
		line, ending := document.Line(i)
		scriptSource.WriteString(line)
		scriptSource.WriteString(ending)
	}
	return scriptSource.String()
}
