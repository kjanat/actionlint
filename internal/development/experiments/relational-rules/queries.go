package relationalrules

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/identifier"
)

type QueryFinding struct {
	Rule    string
	Start   sourcetext.Position
	Message string
	Cycle   []CycleMember
}

type CycleMember struct {
	JobIdentifier string
	Start         sourcetext.Position
}

func QueryIdentifierRuleFindings(relations WorkflowRelations) []QueryFinding {
	var findings []QueryFinding
	report := func(start sourcetext.Position, message string) {
		findings = append(findings, QueryFinding{Rule: "id", Start: start, Message: message})
	}
	reportConventionViolation := func(evidence IdentifierEvidence, kind string) {
		if evidence.Text != "" && !evidence.Dynamic && !identifier.Valid(evidence.Text) {
			report(evidence.Start, fmt.Sprintf("invalid %s ID %q. %s ID must start with a letter or _ and contain only alphanumeric characters, -, or _", kind, evidence.Text, kind))
		}
	}
	for _, job := range relations.JobDeclarations {
		if job.Identifier.Present {
			reportConventionViolation(job.Identifier, "job")
		}
	}
	for _, edge := range relations.JobNeedsEdges {
		reportConventionViolation(edge.NeededJob, "job")
	}
	for _, step := range relations.StepDeclarations {
		reportConventionViolation(step.Identifier, "step")
		if strings.HasPrefix(step.Identifier.Text, "__") {
			report(step.Identifier.Start, fmt.Sprintf("step ID %q must not start with reserved prefix __", step.Identifier.Text))
		}
		if len(step.Identifier.Text) >= 100 {
			report(step.Identifier.Start, fmt.Sprintf("step ID %q must be shorter than 100 characters", step.Identifier.Text))
		}
		first := firstStepWithSameIdentifierInJob(relations.StepDeclarations, step)
		if first.Ordinal < step.Ordinal {
			report(step.Identifier.Start, fmt.Sprintf("step ID %q duplicates. previously defined at line:%d,col:%d. step ID must be unique within a job. note that step ID is case insensitive", step.Identifier.Text, first.Identifier.Start.Line, first.Identifier.Start.Column))
		}
	}
	return findings
}

func firstStepWithSameIdentifierInJob(steps []StepDeclarationRow, step StepDeclarationRow) StepDeclarationRow {
	first := step
	for _, candidate := range steps {
		if candidate.JobKey == step.JobKey && candidate.Ordinal < first.Ordinal && strings.EqualFold(candidate.Identifier.Text, step.Identifier.Text) {
			first = candidate
		}
	}
	return first
}

type dependencyGraphNode struct {
	identifier string
	jobKey     string
	start      sourcetext.Position
}

type dependencyGraphEdge struct {
	dependent, dependency string
}

func QueryJobNeedsRuleFindings(relations WorkflowRelations) []QueryFinding {
	var findings []QueryFinding
	report := func(start sourcetext.Position, message string, cycle []CycleMember) {
		findings = append(findings, QueryFinding{Rule: "job-needs", Start: start, Message: message, Cycle: cycle})
	}
	for _, edge := range relations.JobNeedsEdges {
		if isRepeatedNeedsEdge(relations.JobNeedsEdges, edge) {
			report(edge.NeededJob.Start, fmt.Sprintf("job ID %q duplicates in \"needs\" section. note that job ID is case insensitive", edge.NeededJob.Text), nil)
		}
	}
	jobsInSourceOrder := slices.Clone(relations.JobDeclarations)
	slices.SortStableFunc(jobsInSourceOrder, func(a, b JobDeclarationRow) int {
		return cmp.Or(cmp.Compare(a.DeclarationStart.Line, b.DeclarationStart.Line), cmp.Compare(a.DeclarationStart.Column, b.DeclarationStart.Column))
	})
	nodes := map[string]dependencyGraphNode{}
	for _, job := range jobsInSourceOrder {
		lowered := strings.ToLower(job.Identifier.Text)
		if lowered == "" {
			continue
		}
		if previous, exists := nodes[lowered]; exists {
			report(job.Identifier.Start, fmt.Sprintf("job ID %q duplicates. previously defined at line:%d,col:%d. note that job ID is case insensitive", job.Identifier.Text, previous.start.Line, previous.start.Column), nil)
		}
		nodes[lowered] = dependencyGraphNode{identifier: lowered, jobKey: job.JobKey, start: job.Identifier.Start}
	}
	edges := dependencyGraphEdges(relations.JobNeedsEdges, nodes)
	missing := false
	for _, edge := range edges {
		if _, exists := nodes[edge.dependency]; !exists {
			report(nodes[edge.dependent].start, fmt.Sprintf("job %q needs job %q which does not exist in this workflow", edge.dependent, edge.dependency), nil)
			missing = true
		}
	}
	if missing {
		return findings
	}
	if cycle := shortestCycleThroughEarliestCyclicJob(nodes, edges); len(cycle) > 0 {
		quoted := make([]string, 0, len(cycle)+1)
		for _, member := range cycle {
			quoted = append(quoted, strconv.Quote(member.JobIdentifier))
		}
		quoted = append(quoted, quoted[0])
		report(cycle[0].Start, "cyclic dependencies in \"needs\" job configurations are detected. detected cycle is "+strings.Join(quoted, " -> "), cycle)
	}
	return findings
}

func isRepeatedNeedsEdge(edges []JobNeedsEdgeRow, edge JobNeedsEdgeRow) bool {
	if edge.NeededJob.Text == "" {
		return false
	}
	for _, earlier := range edges {
		if earlier.JobKey == edge.JobKey && earlier.Ordinal < edge.Ordinal && strings.EqualFold(earlier.NeededJob.Text, edge.NeededJob.Text) {
			return true
		}
	}
	return false
}

func dependencyGraphEdges(needsEdges []JobNeedsEdgeRow, nodes map[string]dependencyGraphNode) []dependencyGraphEdge {
	var edges []dependencyGraphEdge
	for _, node := range sortedNodes(nodes) {
		for _, edge := range needsEdges {
			if edge.JobKey == node.jobKey && edge.NeededJob.Text != "" && !isRepeatedNeedsEdge(needsEdges, edge) {
				edges = append(edges, dependencyGraphEdge{dependent: node.identifier, dependency: strings.ToLower(edge.NeededJob.Text)})
			}
		}
	}
	return edges
}

func sortedNodes(nodes map[string]dependencyGraphNode) []dependencyGraphNode {
	sorted := make([]dependencyGraphNode, 0, len(nodes))
	for _, node := range nodes {
		sorted = append(sorted, node)
	}
	slices.SortFunc(sorted, func(a, b dependencyGraphNode) int { return strings.Compare(a.identifier, b.identifier) })
	return sorted
}

func transitiveReachability(edges []dependencyGraphEdge) map[dependencyGraphEdge]bool {
	reachable := map[dependencyGraphEdge]bool{}
	delta := make([]dependencyGraphEdge, 0, len(edges))
	for _, edge := range edges {
		if !reachable[edge] {
			reachable[edge] = true
			delta = append(delta, edge)
		}
	}
	for len(delta) > 0 {
		var next []dependencyGraphEdge
		for _, known := range delta {
			for _, edge := range edges {
				derived := dependencyGraphEdge{dependent: known.dependent, dependency: edge.dependency}
				if edge.dependent == known.dependency && !reachable[derived] {
					reachable[derived] = true
					next = append(next, derived)
				}
			}
		}
		delta = next
	}
	return reachable
}

func shortestCycleThroughEarliestCyclicJob(nodes map[string]dependencyGraphNode, edges []dependencyGraphEdge) []CycleMember {
	reachable := transitiveReachability(edges)
	var cyclic []dependencyGraphNode
	for _, node := range sortedNodes(nodes) {
		if reachable[dependencyGraphEdge{node.identifier, node.identifier}] {
			cyclic = append(cyclic, node)
		}
	}
	if len(cyclic) == 0 {
		return nil
	}
	origin := slices.MinFunc(cyclic, func(a, b dependencyGraphNode) int {
		return cmp.Or(cmp.Compare(a.start.Line, b.start.Line), cmp.Compare(a.start.Column, b.start.Column))
	})
	sameComponent := func(identifier string) bool {
		return reachable[dependencyGraphEdge{origin.identifier, identifier}] && reachable[dependencyGraphEdge{identifier, origin.identifier}]
	}
	predecessor := map[string]string{}
	queue := []string{origin.identifier}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, edge := range edges {
			if edge.dependent != current || !sameComponent(edge.dependency) {
				continue
			}
			if edge.dependency == origin.identifier {
				return cycleMembers(nodes, predecessor, origin.identifier, current)
			}
			if _, visited := predecessor[edge.dependency]; !visited {
				predecessor[edge.dependency] = current
				queue = append(queue, edge.dependency)
			}
		}
	}
	return nil
}

func cycleMembers(nodes map[string]dependencyGraphNode, predecessor map[string]string, origin, last string) []CycleMember {
	var reversed []string
	for current := last; current != origin; current = predecessor[current] {
		reversed = append(reversed, current)
	}
	reversed = append(reversed, origin)
	slices.Reverse(reversed)
	members := make([]CycleMember, len(reversed))
	for i, identifier := range reversed {
		members[i] = CycleMember{JobIdentifier: identifier, Start: nodes[identifier].start}
	}
	return members
}
