package introducedfindings

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/kjanat/go-yaml/v4"

	"actionlint.kjanat.dev/v2/internal/results"
)

type FindingLocation struct {
	Rule           string
	Code           string
	Path           string
	EnclosingNode  string
	MessageSubject string
	LineText       string
	Column         int
}

var (
	elementIndexInAddress = regexp.MustCompile(`\[\d+\]`)
	lineOrColumnInMessage = regexp.MustCompile(`\b(line|column) \d+`)
	lineColumnInMessage   = regexp.MustCompile(`\d+:\d+`)

	messageThroughFirstQuotedValue = regexp.MustCompile(`^[^"]*"(?:[^"\\]|\\.)*"`)

	addressSegment = regexp.MustCompile(`^(?:\.?([A-Za-z_][\w-]*)|\[("(?:[^"\\]|\\.)*")\]|\[(\d+)\])`)
)

func LocationOfFinding(finding results.PublishedDiagnostic, path, enclosingNode string) FindingLocation {
	message := lineOrColumnInMessage.ReplaceAllString(finding.Message, "$1 #")
	message = lineColumnInMessage.ReplaceAllString(message, "#:#")
	if subject := messageThroughFirstQuotedValue.FindString(message); subject != "" {
		message = subject
	}
	return FindingLocation{
		Rule: finding.Rule, Code: finding.Code, Path: path, EnclosingNode: enclosingNode, MessageSubject: message,
		LineText: finding.Excerpt.Line, Column: finding.Start.Column,
	}
}

type DecodedYAMLDocument struct {
	firstDocumentNode *yaml.Node
}

func DecodeYAMLDocument(content []byte) DecodedYAMLDocument {
	var root yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(content)).Decode(&root); err != nil || len(root.Content) == 0 {
		return DecodedYAMLDocument{}
	}
	return DecodedYAMLDocument{firstDocumentNode: root.Content[0]}
}

func EnclosingNodeOfFinding(finding results.PublishedDiagnostic, document DecodedYAMLDocument) string {
	if finding.Reference == nil {
		return ""
	}
	return document.StableAddress(finding.Reference.Address)
}

func (document DecodedYAMLDocument) StableAddress(address string) string {
	if document.firstDocumentNode == nil {
		return addressWithoutIndices(address)
	}
	node := document.firstDocumentNode
	var stable strings.Builder
	for rest := strings.TrimPrefix(address, "$"); rest != ""; {
		match := addressSegment.FindStringSubmatch(rest)
		if match == nil {
			return addressWithoutIndices(address)
		}
		rest = rest[len(match[0]):]
		switch {
		case match[3] != "":
			index, _ := strconv.Atoi(match[3])
			node = sequenceElement(node, index)
			stable.WriteByte('[')
			stable.WriteString(stepIdentity(node))
			stable.WriteByte(']')
		default:
			key := match[1]
			if match[2] != "" {
				key, _ = strconv.Unquote(match[2])
			}
			node = mappingValue(node, key)
			stable.WriteString(match[0])
		}
	}
	return stable.String()
}

func addressWithoutIndices(address string) string {
	return elementIndexInAddress.ReplaceAllString(address, "[]")
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func sequenceElement(node *yaml.Node, index int) *yaml.Node {
	if node == nil || node.Kind != yaml.SequenceNode || index >= len(node.Content) {
		return nil
	}
	return node.Content[index]
}

func stepIdentity(node *yaml.Node) string {
	for _, key := range []string{"id", "name"} {
		if value := mappingValue(node, key); value != nil && value.Kind == yaml.ScalarNode {
			return key + "=" + strconv.Quote(value.Value)
		}
	}
	return ""
}

func RemoveFindingsPresentAtBase(
	current []results.PublishedDiagnostic, currentLocation func(results.PublishedDiagnostic) FindingLocation,
	base []results.PublishedDiagnostic, baseLocation func(results.PublishedDiagnostic) FindingLocation,
) (introduced []results.PublishedDiagnostic, removed int) {
	unmatchedBaseFindings := map[FindingLocation]int{}
	for _, finding := range base {
		unmatchedBaseFindings[baseLocation(finding)]++
	}
	introduced = make([]results.PublishedDiagnostic, 0, len(current))
	for _, finding := range current {
		location := currentLocation(finding)
		if unmatchedBaseFindings[location] > 0 {
			unmatchedBaseFindings[location]--
			removed++
			continue
		}
		introduced = append(introduced, finding)
	}
	return introduced, removed
}
