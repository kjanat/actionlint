package runners

import (
	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

type ScheduledJobRunner struct {
	OperatingSystem runnerapi.OS
	Hosting         runnerapi.Hosting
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
	alternatives := selectorAlternatives(job)
	if len(answers) == 0 || len(alternatives) != len(answers) {
		return nil, false
	}
	if hasMatrixReference(workflows.RunnerSelection(job.RunsOn)) {
		scheduled := make([]ScheduledJobRunner, 0, len(alternatives))
		for index, alternative := range alternatives {
			system, hosting := answerRunner(answers[index])
			scheduled = append(scheduled, ScheduledJobRunner{OperatingSystem: system, Hosting: hosting, Matrix: alternative.Matrix})
		}
		return scheduled, true
	}
	system, hosting := answerRunner(answers[0])
	for _, answer := range answers[1:] {
		otherSystem, otherHosting := answerRunner(answer)
		if otherSystem != system {
			system = runnerapi.UnknownOS
		}
		if otherHosting != hosting {
			hosting = runnerapi.UnknownHosting
		}
	}
	scheduled := make([]ScheduledJobRunner, 0, len(rows))
	for _, row := range rows {
		scheduled = append(scheduled, ScheduledJobRunner{OperatingSystem: system, Hosting: hosting, Matrix: row})
	}
	return scheduled, true
}

func answerRunner(answer runnerapi.Answer) (runnerapi.OS, runnerapi.Hosting) {
	resolved, ok := answer.Resolution.(runnerapi.Resolved)
	if !ok || len(resolved.Candidates) == 0 || !answer.DatasetStatus.Complete || answer.DatasetStatus.Freshness != runnerapi.Fresh {
		return runnerapi.UnknownOS, runnerapi.UnknownHosting
	}
	system, hosting := resolved.Candidates[0].OS, resolved.Candidates[0].Hosting
	for _, candidate := range resolved.Candidates[1:] {
		if candidate.OS != system {
			system = runnerapi.UnknownOS
		}
		if candidate.Hosting != hosting {
			hosting = runnerapi.UnknownHosting
		}
	}
	if system == "" {
		system = runnerapi.UnknownOS
	}
	return system, hosting
}
