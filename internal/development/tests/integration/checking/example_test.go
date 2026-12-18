package checking_test

import (
	"context"
	"fmt"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func ExampleAnalyze() {
	source := []byte(`on: push
jobs:
  build:
    runs-on: ubuntu-latest
    needs: deploy
    steps:
      - run: echo hello
permissions: {}
`)
	result, err := checking.Analyze(context.Background(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: source}})
	if err != nil {
		fmt.Println("incomplete:", err)
	}
	for _, finding := range result.Diagnostics {
		fmt.Printf("%s:%d:%d %s [%s]\n", finding.Path, finding.Start.Line, finding.Start.Column, finding.Message, finding.Rule)
	}
	// Output:
	// workflow.yml:3:3 every job has "needs", so no job can start and GitHub rejects the workflow. give at least one job no "needs" [job-needs]
	// workflow.yml:5:12 job "build" needs job "deploy" which does not exist in this workflow [job-needs]
}
