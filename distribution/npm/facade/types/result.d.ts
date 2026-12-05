/** Public analysis result v1. Additive fields do not change schema_version. */
export type Position = { line: number; column: number };
export type Edit = { path: string; start: Position; end: Position; replacement: string };
export type SourceReference = { document: string; revision: string; node: string; address: string };
export type SourceRevision = { document: string; digest: string };
export type SourceCoordinates = 'yaml' | 'raw-lf';
export type RelatedLocation =
	& { message: string; path: string; start: Position; end: Position }
	& (
		| { revision?: never; coordinates?: never }
		| { revision: SourceRevision; coordinates: SourceCoordinates }
	);
export type Fix = {
	description: string;
	edits: Edit[];
	applicability?: 'safe' | 'unsafe' | 'suggested';
	revisions?: Record<string, string>;
};
export type Diagnostic = {
	origin?: 'project' | 'dependency';
	non_blocking?: boolean;
	reference?: SourceReference;
	explanation?: string;
	help?: string;
	documentation_url?: string;
	related?: RelatedLocation[];
	rule: string;
	message: string;
	path: string;
	start: Position;
	end: Position;
	snippet?: string;
	severity?: string;
	code?: string;
	fixes?: Fix[];
};
export type ConfigOrigin = {
	source: string;
	state: string;
	file?: string;
	input?: string;
	line?: number;
	column?: number;
};
export type ConfigWarning = { message: string; line: number; column: number; file?: string };
export type ResultConfig = {
	file: string;
	project: string;
	overrides: string[] | null;
	origins?: Record<string, ConfigOrigin>;
	warnings?: ConfigWarning[];
};

/** Selected declarations observed by the workflow parser. */
export type WorkflowOutline = {
	kind: 'workflow';
	path: string;
	name?: string;
	/** Parser outcome and recovery; validity is reported separately in diagnostics. */
	parse_status: 'complete' | 'partial' | 'failed';
	triggers: string[];
	jobs: JobOutline[];
	/** Diagnostics located in this document. */
	diagnostic_count?: number;
	description?: never;
	inputs?: never;
	outputs?: never;
	runs?: never;
};
/** Selected declarations observed by the action metadata decoder. */
export type ActionOutline = {
	kind: 'action';
	path: string;
	name?: string;
	description?: string;
	/** Decoder outcome and recovery; complete does not guarantee valid or executable metadata. */
	parse_status: 'complete' | 'partial' | 'failed';
	inputs: ActionInputOutline[];
	outputs: ActionOutputOutline[];
	runs: ActionRunsOutline;
	/** Diagnostics located in this document. */
	diagnostic_count?: number;
	triggers?: never;
	jobs?: never;
};
/** Lossy report projection; parser checks differ between workflow and action documents. */
export type DocumentOutline = WorkflowOutline | ActionOutline;
export type ActionInputOutline = {
	id: string;
	description?: string;
	required?: boolean;
	default?: string;
	start?: Position;
};
export type ActionOutputOutline = { id: string; description?: string; value?: string; start?: Position };
/** Observed runtime declarations, with no guarantee of runner support or executability. */
export type ActionRunsOutline =
	| { kind: 'composite'; steps: StepOutline[] }
	| { kind: 'javascript'; using: string; main?: string; pre?: string; post?: string; pre_if?: string; post_if?: string }
	| {
		kind: 'docker';
		image?: string;
		entrypoint?: string;
		pre_entrypoint?: string;
		post_entrypoint?: string;
		args: string[];
	}
	| { kind: 'plugin'; plugin: string }
	| { kind: 'unknown'; using?: string };
/** Declared source of an action or reusable workflow. */
export type UsesReference =
	| {
		kind: 'repository';
		owner: string;
		repo: string;
		subpath: string;
		ref: string;
		host?: string;
		scheme?: string;
		host_source: 'default' | 'explicit' | 'self';
	}
	| { kind: 'workspace' | 'self-repository'; path: string }
	| { kind: 'container'; image: string }
	| { kind: 'builtin'; name: string }
	| { kind: 'unknown' };
export type JobOutline = {
	id: string;
	name?: string;
	start?: Position;
	needs: string[];
	uses?: string;
	reference?: UsesReference;
	steps: StepOutline[];
	/** Diagnostics whose reference address names this job or one of its steps. */
	diagnostic_count?: number;
};
export type StepOutline = {
	id?: string;
	name?: string;
	start?: Position;
	/** Known kinds: run, uses, wait, cancel, parallel, unknown. */
	kind: string;
	uses?: string;
	reference?: UsesReference;
	/** Children of a parallel step, in declaration order. */
	steps?: StepOutline[];
	/** Diagnostics whose reference address names this step or one of its children. */
	diagnostic_count?: number;
};

export type ActionMetadataProblem = {
	message: string;
	path: string;
	/** One-based manifest coordinates; zero means unavailable. */
	start: Position;
	end: Position;
};
export type ActionMetadataSelection = {
	host: string;
	repository: string;
	repository_id?: number;
	commit: string;
	directory?: string;
	observed_at?: string;
	manifest: string;
	selected_object: string;
	selected_ref?: string;
};
export type ActionMetadata =
	& { reference: string }
	& (
		| {
			state: 'unavailable';
			dockerfile_only?: never;
			reason:
				| 'not-fetched'
				| 'offline'
				| 'lookup-disabled'
				| 'denied'
				| 'failed'
				| 'not-found'
				| 'unsupported'
				| 'cache-miss'
				| 'not-found-or-inaccessible'
				| 'limit-exceeded';
		}
		| (Omit<ActionMetadataSelection, 'manifest'> & {
			state: 'unavailable';
			reason: 'not-found';
			dockerfile_only: true;
			manifest?: never;
			problems?: never;
		})
		| (ActionMetadataSelection & { state: 'available'; reason?: never; problems?: never })
		| (ActionMetadataSelection & { state: 'invalid'; reason?: never; problems: ActionMetadataProblem[] })
	);

export type IncompleteCheck = {
	source: SourceReference;
	/** Absent when the failure occurred before a call could be identified. */
	invocation?: { entry: SourceReference; id: string };
	rule?: string;
	reason: string;
};

export type ProviderStatus = {
	kind: 'plugin' | 'tool';
	name: string;
	version?: string;
	digest?: string;
	on_demand?: true;
	inactive?: string;
	incomplete?: string[];
};
export type RuleOutcome =
	& { rule: string; collected: number }
	& (
		| { completed: number; added_during_suppression_evaluation?: number }
		| { completed?: never; added_during_suppression_evaluation: number }
	);

export type EntryFileAnalysis = {
	path: string;
	analysis: 'complete' | 'incomplete' | 'failed';
	/** Configuration files that applied to the file, bases first. */
	configuration?: string[];
};
export type SourceLocation = { path: string; address: string; start?: Position };
export type ActionInvocation = {
	entry: string;
	id: string;
	/** Calling invocation of a nested composite call. */
	parent?: string;
	site: SourceLocation;
	uses?: string;
	/** Known outcomes: expanded, opaque, unavailable, unresolved, dynamic, cycle, depth-limit, interrupted. */
	outcome: string;
	reason?: string;
	/** Action manifest that an expanded call analyzed. */
	target?: SourceLocation;
};
export type RunStepExecution = {
	entry: string;
	/** Invocation that ran the step of a composite action. */
	invocation?: string;
	step: SourceLocation;
	shell?: string;
	implicit_shell?: true;
	/** Relative to the repository root. */
	working_directory?: string;
};

export type ResultData = {
	failure_threshold?: 'warning' | 'error';
	/** Checks that could not finish in at least one invocation of a source revision. */
	incomplete_checks?: IncompleteCheck[];
	providers?: ProviderStatus[];
	rules?: RuleOutcome[];
	files?: EntryFileAnalysis[];
	invocations?: ActionInvocation[];
	run_steps?: RunStepExecution[];
	schema_version: 1;
	file_count: number | null;
	diagnostics: Diagnostic[];
	configurations: ResultConfig[];
	hints: string[];
	documents?: DocumentOutline[];
	/** Outcomes for distinct remote references requested by metadata checks. */
	action_metadata?: ActionMetadata[];
	sarif?: Record<string, unknown>;
	error?: string;
};

export type CheckResultV1 =
	& ResultData
	& (
		| { completed: true; status: 'success'; exit_code: 0 }
		| { completed: true; status: 'problems-found'; exit_code: 1 }
		| { completed: false; status: 'invalid-options'; exit_code: 2 }
		| { completed: false; status: 'failure'; exit_code: 3 }
	);

/** Result emitted by the matching npm package version. */
export type CheckResult = CheckResultV1;

/** JSONL record; completion status is conveyed separately. */
export type DiagnosticRecord = Diagnostic & { schema_version: 1 };
