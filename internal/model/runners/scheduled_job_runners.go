package runners

import (
	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

type ScheduledJobRunner struct {
	OperatingSystem runnerapi.OS
	Matrix          matrix.Combination
}

func (k *Knowledge) ScheduledJobRunners(job workflows.BoundJob) ([]ScheduledJobRunner, bool) {
	if k == nil || !job.Present() || job.RunsOn == nil {
		return nil, false
	}
	rows, complete := workflows.MatrixResolution(job.Strategy).Combinations(256)
	if !complete {
		return nil, false
	}
	if len(rows) == 0 {
		return nil, true
	}
	answers := k.Job(job).Answers
	if len(selectorAlternatives(job)) != len(answers) {
		return nil, false
	}
	alternatives := Alternatives(job)
	scheduled := make([]ScheduledJobRunner, 0, len(alternatives))
	for _, alternative := range alternatives {
		if alternative.Selector.Incomplete {
			return nil, false
		}
		scheduled = append(scheduled, ScheduledJobRunner{OperatingSystem: answerOperatingSystem(answers[alternative.AnswerIndex]), Matrix: alternative.Matrix})
	}
	return scheduled, true
}

func answerOperatingSystem(answer runnerapi.Answer) runnerapi.OS {
	resolved, ok := answer.Resolution.(runnerapi.Resolved)
	if !ok || len(resolved.Candidates) == 0 || !answer.DatasetStatus.Complete || answer.DatasetStatus.Freshness != runnerapi.Fresh {
		return runnerapi.UnknownOS
	}
	system := resolved.Candidates[0].OS
	for _, candidate := range resolved.Candidates[1:] {
		if candidate.OS != system {
			return runnerapi.UnknownOS
		}
	}
	if system == "" {
		return runnerapi.UnknownOS
	}
	return system
}
