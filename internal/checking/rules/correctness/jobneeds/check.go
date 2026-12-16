// Package jobneeds checks a complete dependency graph.
package jobneeds

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/results"
)

type Name struct {
	Value string
	Start sourcetext.Position
}
type JobDependencies struct {
	ID    Name
	Needs []Name
}
type node struct {
	id    string
	needs []Name
	start sourcetext.Position
}

// Check walks sorted IDs for deterministic cycle selection. It takes the jobs in source order.
func Check(jobs []JobDependencies) []results.Diagnostic {
	var findings []results.Diagnostic
	report := func(pos sourcetext.Position, message string) {
		findings = append(findings, results.Diagnostic{Start: pos, Message: message})
	}
	if len(jobs) != 0 && !slices.ContainsFunc(jobs, func(job JobDependencies) bool { return len(job.Needs) == 0 }) {
		// GitHub rejects a workflow whose jobs all have "needs" at the first job key.
		findings = append(findings, results.Diagnostic{Start: jobs[0].ID.Start, Code: "no-job-without-needs", Message: "every job has \"needs\", so no job can start and GitHub rejects the workflow. give at least one job no \"needs\""})
	}
	nodes := map[string]node{}
	for _, job := range jobs {
		var needs []Name
		for _, dep := range job.Needs {
			id := strings.ToLower(dep.Value)
			if id != "" && !slices.ContainsFunc(needs, func(need Name) bool { return need.Value == id }) {
				needs = append(needs, Name{Value: id, Start: dep.Start})
			}
		}
		id := strings.ToLower(job.ID.Value)
		if id == "" {
			continue
		}
		if previous, ok := nodes[id]; ok {
			report(job.ID.Start, fmt.Sprintf("job ID %q duplicates. previously defined at line:%d,col:%d. note that job ID is case insensitive", job.ID.Value, previous.start.Line, previous.start.Column))
		}
		nodes[id] = node{id, needs, job.ID.Start}
	}
	keys := slices.Sorted(maps.Keys(nodes))
	valid := true
	for _, id := range keys {
		for _, dep := range nodes[id].needs {
			if _, exists := nodes[dep.Value]; !exists {
				report(dep.Start, fmt.Sprintf("job %q needs job %q which does not exist in this workflow", id, dep.Value))
				valid = false
			}
		}
	}
	if !valid {
		return findings
	}
	state := map[string]uint8{}
	var stack, cycle []string
	var visit func(string) bool
	visit = func(id string) bool {
		state[id] = 1
		stack = append(stack, id)
		for _, dep := range nodes[id].needs {
			if state[dep.Value] == 1 {
				cycle = slices.Clone(stack[slices.Index(stack, dep.Value):])
				return true
			}
			if state[dep.Value] == 0 && visit(dep.Value) {
				return true
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = 2
		return false
	}
	for _, id := range keys {
		if state[id] == 0 && visit(id) {
			break
		}
	}
	if len(cycle) > 0 {
		first := 0
		for i, id := range cycle {
			pos, start := nodes[id].start, nodes[cycle[first]].start
			if pos.Line < start.Line || pos.Line == start.Line && pos.Column < start.Column {
				first = i
			}
		}
		ordered := append(slices.Clone(cycle[first:]), cycle[:first]...)
		ordered = append(ordered, ordered[0])
		quoted := make([]string, len(ordered))
		for i, id := range ordered {
			quoted[i] = strconv.Quote(id)
		}
		message := "cyclic dependencies in \"needs\" job configurations are detected. detected cycle is " + strings.Join(quoted, " -> ")
		for i, id := range ordered[:len(ordered)-1] {
			for _, dep := range nodes[id].needs {
				if dep.Value == ordered[i+1] {
					report(dep.Start, message)
				}
			}
		}
	}
	return findings
}
