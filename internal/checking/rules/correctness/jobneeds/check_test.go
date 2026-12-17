package jobneeds

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/results"
)

func at(line int) sourcetext.Position { return sourcetext.Position{Line: line, Column: 3} }

func need(line, index int) sourcetext.Position {
	return sourcetext.Position{Line: line, Column: 20 + index}
}

func job(line int, id string, needs ...string) JobDependencies {
	j := JobDependencies{ID: Name{Value: id, Start: at(line)}}
	for i, name := range needs {
		j.Needs = append(j.Needs, Name{Value: name, Start: need(line, i)})
	}
	return j
}

func messages(findings []results.Diagnostic) []string {
	result := make([]string, len(findings))
	for i, finding := range findings {
		result[i] = finding.Message
	}
	return result
}

const noJobWithoutNeeds = `every job has "needs", so no job can start and GitHub rejects the workflow. give at least one job no "needs"`

func TestCheck(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		jobs []JobDependencies
		want []results.Diagnostic
	}{
		{"valid graph", []JobDependencies{job(1, "build"), job(2, "test", "build"), job(3, "deploy", "Build", "test")}, nil},
		{"missing dependency", []JobDependencies{job(1, "test", "build")}, []results.Diagnostic{
			{Start: at(1), Code: "no-job-without-needs", Message: noJobWithoutNeeds},
			{Start: need(1, 0), Message: `job "test" needs job "build" which does not exist in this workflow`},
		}},
		// On github.com, a workflow with `needs: [build, BUILD]` ran.
		{"need repeated in another case", []JobDependencies{job(1, "build"), job(2, "test", "build", "BUILD")}, nil},
		{"duplicate job", []JobDependencies{job(1, "build"), job(2, "BUILD")}, []results.Diagnostic{
			{Start: at(2), Message: `job ID "BUILD" duplicates. previously defined at line:1,col:3. note that job ID is case insensitive`},
		}},
		{"self cycle", []JobDependencies{job(1, "build", "build")}, []results.Diagnostic{
			{Start: at(1), Code: "no-job-without-needs", Message: noJobWithoutNeeds},
			{Start: need(1, 0), Message: `cyclic dependencies in "needs" job configurations are detected. detected cycle is "build" -> "build"`},
		}},
		{"cycle is reported at each need on it, from the earliest job", []JobDependencies{job(1, "c", "b"), job(2, "a", "c"), job(3, "b", "a")}, []results.Diagnostic{
			{Start: at(1), Code: "no-job-without-needs", Message: noJobWithoutNeeds},
			{Start: need(1, 0), Message: `cyclic dependencies in "needs" job configurations are detected. detected cycle is "c" -> "b" -> "a" -> "c"`},
			{Start: need(3, 0), Message: `cyclic dependencies in "needs" job configurations are detected. detected cycle is "c" -> "b" -> "a" -> "c"`},
			{Start: need(2, 0), Message: `cyclic dependencies in "needs" job configurations are detected. detected cycle is "c" -> "b" -> "a" -> "c"`},
		}},
		{"missing dependency suppresses cycle detection", []JobDependencies{job(1, "a", "b"), job(2, "b", "a", "missing")}, []results.Diagnostic{
			{Start: at(1), Code: "no-job-without-needs", Message: noJobWithoutNeeds},
			{Start: need(2, 1), Message: `job "b" needs job "missing" which does not exist in this workflow`},
		}},
		{"empty ids are skipped", []JobDependencies{job(1, ""), job(2, "build", "")}, nil},
		{"no jobs", nil, nil},
		{"every job needs a job that exists", []JobDependencies{job(4, "a", "b"), job(5, "b", "c"), job(6, "c", "a")}, []results.Diagnostic{
			{Start: at(4), Code: "no-job-without-needs", Message: noJobWithoutNeeds},
			{Start: need(4, 0), Message: `cyclic dependencies in "needs" job configurations are detected. detected cycle is "a" -> "b" -> "c" -> "a"`},
			{Start: need(5, 0), Message: `cyclic dependencies in "needs" job configurations are detected. detected cycle is "a" -> "b" -> "c" -> "a"`},
			{Start: need(6, 0), Message: `cyclic dependencies in "needs" job configurations are detected. detected cycle is "a" -> "b" -> "c" -> "a"`},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.want, Check(test.jobs)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestCheckReportsOneCycleDeterministically(t *testing.T) {
	t.Parallel()
	jobs := []JobDependencies{job(1, "x", "y"), job(2, "y", "x"), job(3, "p", "q"), job(4, "q", "p")}
	first := messages(Check(jobs))
	for range 20 {
		if again := messages(Check(jobs)); !slices.Equal(again, first) {
			t.Fatalf("nondeterministic cycle report: %v vs %v", first, again)
		}
	}
}
