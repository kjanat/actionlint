package expressions

import (
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/model/workflows"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"

	"actionlint.kjanat.dev/v2/internal/model/contexts/value"

	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

type scriptValueProof uint8

const (
	scriptUnsafe scriptValueProof = iota
	scriptArgumentOnly
	scriptLiteralWord
)

func (proof scriptValueProof) safe(argument bool) bool {
	return proof == scriptLiteralWord || argument && proof == scriptArgumentOnly
}

func scriptLiteralProof(value string) scriptValueProof {
	if correctness.SafeScriptWord(value) {
		return scriptLiteralWord
	}
	if correctness.SafeScriptArgumentLiteral(value) {
		return scriptArgumentOnly
	}
	return scriptUnsafe
}

func (rule *Visitor) safeScriptEnv(name string, argument bool) bool {
	if rule.scriptEnv == nil {
		return false
	}
	text, known := rule.lookupScriptEnv(name).ScalarString()
	return known && scriptLiteralProof(text).safe(argument)
}

func (rule *Visitor) lookupScriptEnv(name string) value.Value {
	systems := []runnerapi.OS{runnerapi.UnknownOS}
	if rule.scriptJob.Present() {
		systems = rule.dependencies.Runners.Job(rule.scriptJob).OperatingSystems()
	}
	env := workflows.Environment(rule.scriptEnv)
	if environmentNameComparisonFor(systems).caseSensitivePossible {
		return env.LookupExact(name)
	}
	return env.Lookup(name)
}

func environmentVariableReference(node syntax.Node) (string, bool) {
	path, static := syntax.SpelledReferencePath(node)
	if !static || len(path) != 2 || !strings.EqualFold(path[0], "env") {
		return "", false
	}
	return path[1], true
}

func (rule *Visitor) safeScriptArgumentList(node syntax.Node) bool {
	var values []string
	var complete bool
	if name, env := environmentVariableReference(node); env {
		if rule.scriptEnv == nil {
			return false
		}
		values, complete = rule.lookupScriptEnv(name).StringAlternatives()
	} else {
		values, complete = evaluate.StringAlternatives(node)
	}
	if !complete || len(values) == 0 {
		return false
	}
	for _, text := range values {
		if !correctness.SafeScriptArguments(text) {
			return false
		}
	}
	return true
}

func (rule *Visitor) matrixResolution(strategy *definition.Strategy) matrix.Resolution {
	if strategy == nil {
		return matrix.Resolution{}
	}
	return workflows.MatrixResolution(strategy)
}

// Includes apply after exclusions, so an excluded match may become a sparse job.
func safeMatrixScriptReferences(resolution matrix.Resolution) map[string]scriptValueProof {
	result := map[string]scriptValueProof{}
	for name := range resolution.ReachableNames() {
		if !scriptPathName(name) {
			continue
		}
		reachable := resolution.Reachable(name)
		if !reachable.Complete {
			return nil
		}
		paths := map[string]scriptValueProof{}
		counts := map[string]int{}
		for _, candidate := range reachable.Values {
			current := map[string]scriptValueProof{}
			if !matrixScriptValuePaths("matrix."+name, candidate, current) {
				return nil
			}
			for path, proof := range current {
				if previous, exists := paths[path]; exists {
					paths[path] = min(previous, proof)
				} else {
					paths[path] = proof
				}
				counts[path]++
			}
		}
		for path, proof := range paths {
			if counts[path] != len(reachable.Values) || reachable.MayBeMissing {
				proof = min(proof, scriptArgumentOnly)
			}
			if proof != scriptUnsafe {
				result[path] = proof
			}
		}
	}
	return result
}

func matrixScriptValuePaths(path string, item value.Value, safe map[string]scriptValueProof) bool {
	if item.State() == value.Dynamic || item.State() == value.Invalid || item.State() == value.Missing {
		return false
	}
	switch item.Kind() {
	case value.String:
		text, ok := item.Text()
		if !ok {
			return false
		}
		safe[path] = scriptLiteralProof(text)
	case value.Number, value.Bool, value.Null:
		safe[path] = scriptArgumentOnly
	case value.Object:
		safe[path] = scriptUnsafe
		allSafe := scriptLiteralWord
		names := map[string]bool{}
		for name, property := range item.Props() {
			key := strings.ToLower(name)
			if names[key] {
				return false
			}
			names[key] = true
			paths := map[string]scriptValueProof{}
			if !matrixScriptValuePaths("", property, paths) {
				return false
			}
			allSafe = min(allSafe, paths[""])
			if scriptPathName(name) {
				copyScriptPaths(path+"."+strings.ToLower(name), paths, safe)
			}
		}
		// A wildcard can select no value or a missing member.
		safe[path+"[*]"] = min(allSafe, scriptArgumentOnly)
	case value.Array:
		safe[path] = scriptUnsafe
		allSafe := scriptLiteralWord
		for index := range item.Len() {
			child := path + "[" + strconv.Itoa(index) + "]"
			element, _ := item.Index(index)
			if !matrixScriptValuePaths(child, element, safe) {
				return false
			}
			allSafe = min(allSafe, safe[child])
		}
		// A wildcard can select no value or a missing member.
		safe[path+"[*]"] = min(allSafe, scriptArgumentOnly)
	case value.KindUnknown:
		return false
	default:
		return false
	}
	return true
}

func copyScriptPaths(prefix string, paths, destination map[string]scriptValueProof) {
	for suffix, safe := range paths {
		destination[prefix+suffix] = safe
	}
}

func safeMatrixScriptReference(node syntax.Node, proofs map[string]scriptValueProof, argument bool) bool {
	path := matrixScriptReferencePath(node)
	if path != "" {
		if proof, exists := proofs[path]; exists {
			return proof.safe(argument)
		}
	}
	if !argument {
		return false
	}
	base := ""
	switch node := node.(type) {
	case *syntax.IndexAccessNode:
		base = matrixScriptReferencePath(node.Operand)
	case *syntax.ObjectDerefNode:
		base = matrixScriptReferencePath(node.Receiver)
	}
	return base != "" && proofs[base+"[*]"].safe(true)
}

func matrixScriptReferencePath(node syntax.Node) string {
	switch node := node.(type) {
	case *syntax.VariableNode:
		if strings.EqualFold(node.Name, "matrix") {
			return "matrix"
		}
	case *syntax.ObjectDerefNode:
		if base := matrixScriptReferencePath(node.Receiver); base != "" && scriptPathName(node.Property) {
			return base + "." + strings.ToLower(node.Property)
		}
	case *syntax.IndexAccessNode:
		base := matrixScriptReferencePath(node.Operand)
		if base == "" {
			return ""
		}
		switch index := node.Index.(type) {
		case *syntax.IntNode:
			return base + "[" + strconv.Itoa(index.Value) + "]"
		case *syntax.StringNode:
			if scriptPathName(index.Value) {
				return base + "." + strings.ToLower(index.Value)
			}
		}
	}
	return ""
}

func scriptPathName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}
