package workflowrun

import (
	"context"
	"maps"
	"slices"
	"testing"
)

func TestFailureConditions(t *testing.T) {
	source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - id: tolerated
        continue-on-error: true
        run: exit 5
      - id: fail
        if: steps.tolerated.outcome == 'failure' && steps.tolerated.conclusion == 'success'
        run: exit 7
      - id: skip
        run: exit 99
      - id: cleanup
        if: always() && failure() && !cancelled()
        run: exit 8
`
	ids := []string{}
	report, err := Run(t.Context(), source, Request{}, func(_ context.Context, cmd Command) (Result, error) {
		ids = append(ids, cmd.ID)
		return Result{Code: map[string]int{"tolerated": 5, "fail": 7, "cleanup": 8}[cmd.ID]}, nil
	})
	if err != nil || report.Code != 7 || !slices.Equal(ids, []string{"tolerated", "fail", "cleanup"}) {
		t.Fatalf("ran %v, report %+v, error %v", ids, report, err)
	}
}

func TestEnvironmentRecords(t *testing.T) {
	got, err := Records("A=x=y\r\nB<<END\r\none\r\n\r\nthree\r\nEND\r\n")
	if err != nil || !maps.Equal(got, map[string]string{"A": "x=y", "B": "one\n\nthree"}) {
		t.Fatalf("records: %v, %v", got, err)
	}
	if _, err := Records("A<<EOF\nunterminated"); err == nil {
		t.Fatal("accepted unterminated value")
	}
}
