// Compile against the package export, as an npm consumer would.
import type {
	ActionInvocation,
	ActionRunsOutline,
	CheckResult,
	CheckResultV1,
	DiagnosticRecord,
	DocumentOutline,
	EntryFileAnalysis,
	JobOutline,
	ProviderStatus,
	RelatedLocation,
	RuleOutcome,
	RunStepExecution,
	SourceLocation,
	SourceRevision,
	StepOutline,
	UsesReference,
	WorkflowOutline,
} from '@kjanat/actionlint/result';

type AssertFalse<T extends false> = T;
type LocationFields = {
	message: string;
	path: string;
	start: { line: number; column: number };
	end: { line: number; column: number };
};
export type RevisionAloneRejected = AssertFalse<
	LocationFields & { revision: SourceRevision } extends RelatedLocation ? true : false
>;
export type CoordinatesAloneRejected = AssertFalse<
	LocationFields & { coordinates: 'yaml' } extends RelatedLocation ? true : false
>;
export const boundRelated: RelatedLocation = {
	message: 'declaration',
	path: 'ci.yml',
	start: { line: 1, column: 1 },
	end: { line: 1, column: 1 },
	revision: { document: '/repo/ci.yml', digest: '0'.repeat(64) },
	coordinates: 'yaml',
};
export const unboundRelated: RelatedLocation = {
	message: 'declaration',
	path: 'ci.yml',
	start: { line: 1, column: 1 },
	end: { line: 1, column: 1 },
};

export function completedStatus(result: CheckResult): 0 | 1 | undefined {
	if (result.completed) return result.exit_code;
	return undefined;
}

export function failureStatus(result: CheckResultV1): 2 | 3 | undefined {
	if (!result.completed) return result.exit_code;
	return undefined;
}

export function recordVersion(record: DiagnosticRecord): 1 {
	return record.schema_version;
}

export function workflowJobs(workflow: WorkflowOutline): JobOutline[] {
	return workflow.jobs;
}

export function jobSteps(job: JobOutline): StepOutline[] {
	return job.steps;
}

export function documentOutlines(result: CheckResult): DocumentOutline[] {
	return result.documents ?? [];
}

export function runtimeSteps(runs: ActionRunsOutline): StepOutline[] {
	return runs.kind === 'composite' ? runs.steps : [];
}

export function inactiveProviders(result: CheckResult): ProviderStatus[] {
	return (result.providers ?? []).filter((provider) => provider.inactive !== undefined);
}

export function rulesWithCollectedFindings(result: CheckResult): RuleOutcome[] {
	return (result.rules ?? []).filter((rule) => rule.collected > 0);
}

export function filesWithIncompleteAnalysis(result: CheckResult): EntryFileAnalysis[] {
	return (result.files ?? []).filter((file) => file.analysis !== 'complete');
}

export function actionSourcesCalledFrom(result: CheckResult, path: string): SourceLocation[] {
	return (result.invocations ?? []).flatMap((call: ActionInvocation) =>
		call.site.path === path && call.target !== undefined ? [call.target] : []
	);
}

export function runStepShells(result: CheckResult): string[] {
	return (result.run_steps ?? []).flatMap((step: RunStepExecution) => step.shell === undefined ? [] : [step.shell]);
}

export function stepDiagnosticCount(step: StepOutline): number {
	return step.diagnostic_count ?? 0;
}

export function referenceHost(reference: UsesReference): string | undefined {
	return reference.kind === 'repository' ? reference.host : undefined;
}
