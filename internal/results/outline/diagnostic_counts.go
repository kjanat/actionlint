package outline

import (
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/results"
)

func (d Outlines) WithDiagnosticCounts(diagnostics []results.Diagnostic) Outlines {
	if d == nil {
		return nil
	}
	counted := make(Outlines, 0, len(d))
	for _, document := range d {
		addresses := diagnosticReferenceAddressesInDocument(document.DocumentPath(), diagnostics)
		switch document := document.(type) {
		case WorkflowOutline:
			document.DiagnosticCount = len(addresses)
			jobs := make([]JobOutline, len(document.Jobs))
			for i, job := range document.Jobs {
				address := "jobs[" + strconv.Quote(strings.ToLower(job.ID)) + "]"
				job.DiagnosticCount = countDiagnosticsOwnedByAddress(addresses, address)
				job.Steps = stepsWithDiagnosticCounts(job.Steps, address+".steps", addresses)
				jobs[i] = job
			}
			document.Jobs = jobs
			counted = append(counted, document)
		case Action:
			document.DiagnosticCount = len(addresses)
			if runs, composite := document.Runs.(CompositeRuns); composite {
				runs.Steps = stepsWithDiagnosticCounts(runs.Steps, "runs.steps", addresses)
				document.Runs = runs
			}
			counted = append(counted, document)
		default:
			counted = append(counted, document)
		}
	}
	return counted
}

func diagnosticReferenceAddressesInDocument(path string, diagnostics []results.Diagnostic) []string {
	var addresses []string
	for _, diagnostic := range diagnostics {
		if diagnostic.Path != path {
			continue
		}
		address := ""
		if diagnostic.Reference != nil {
			address = diagnostic.Reference.Address
		}
		addresses = append(addresses, address)
	}
	return addresses
}

func stepsWithDiagnosticCounts(steps []StepOutline, sequenceAddress string, addresses []string) []StepOutline {
	if steps == nil {
		return nil
	}
	counted := make([]StepOutline, len(steps))
	for i, step := range steps {
		address := sequenceAddress + "[" + strconv.Itoa(i) + "]"
		step.DiagnosticCount = countDiagnosticsOwnedByAddress(addresses, address)
		step.Steps = stepsWithDiagnosticCounts(step.Steps, address+".parallel", addresses)
		counted[i] = step
	}
	return counted
}

func countDiagnosticsOwnedByAddress(addresses []string, owner string) int {
	count := 0
	for _, address := range addresses {
		if address == owner || strings.HasPrefix(address, owner+".") {
			count++
		}
	}
	return count
}
