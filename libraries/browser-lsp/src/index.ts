import {
	CancellationTokenSource,
	type CodeAction,
	type CodeActionParams,
	type Command,
	type CompletionItem,
	type CompletionList,
	type CompletionParams,
	DidChangeTextDocumentNotification,
	DidCloseTextDocumentNotification,
	DidOpenTextDocumentNotification,
	ExitNotification,
	InitializedNotification,
	InitializeRequest,
	type InitializeResult,
	LogMessageNotification,
	type ProtocolConnection,
	PublishDiagnosticsNotification,
	type PublishDiagnosticsParams,
	ShutdownRequest,
} from 'vscode-languageserver-protocol';
import {
	BrowserMessageReader,
	BrowserMessageWriter,
	CodeActionRequest,
	CompletionRequest,
	createProtocolConnection,
} from 'vscode-languageserver-protocol/browser';

import { type BrowserHost, provideBrowserHost } from '#host';

export type {
	CodeAction,
	CompletionItem,
	Diagnostic,
	Position,
	PublishDiagnosticsParams,
	Range,
	TextEdit,
	WorkspaceEdit,
} from 'vscode-languageserver-protocol';

export {
	type BrowserHost,
	type FileMetadata,
	type FilesystemRequest,
	type FilesystemResponse,
	type GitQueryParams,
	type GitQueryResult,
	provideBrowserHost,
	ReadFileRequest,
	RunToolRequest,
} from '#host';

export interface WorkflowStepResult {
	ID: string;
	Status: string;
	Code: number;
	Stdout: string;
	Stderr: string;
	StdoutTruncated?: boolean;
	StderrTruncated?: boolean;
	Environment: Record<string, string>;
	Outputs: Record<string, string>;
}
export interface WorkflowReport {
	Code: number;
	Steps: WorkflowStepResult[];
	Artifacts?: {
		ID: string;
		Name: string;
		Filename: string;
		ContentType: string;
		Digest: string;
		Size: number;
		Location: string;
	}[];
	Jobs: {
		ID: string;
		Index: number;
		Matrix: Record<string, unknown> | null;
		Status: string;
		Code: number;
		Outputs: Record<string, string> | null;
		Steps: WorkflowStepResult[] | null;
	}[];
}
export interface BrowserLanguageClient {
	runJob(
		uri: string,
		version: number,
		job?: string,
		files?: Record<string, string>,
		signal?: AbortSignal,
		images?: Record<string, Uint8Array>,
	): Promise<WorkflowReport>;
	discover(paths: string[], noIgnore?: boolean): Promise<string[]>;
	connection: ProtocolConnection;
	initialize(): Promise<InitializeResult>;
	open(uri: string, text: string, version: number): Promise<void>;
	change(uri: string, text: string, version: number): Promise<void>;
	close(uri: string): Promise<void>;
	complete(params: CompletionParams): Promise<CompletionItem[] | CompletionList | null>;
	codeActions(params: CodeActionParams): Promise<(CodeAction | Command)[] | null>;
	stop(): Promise<void>;
	/** Terminate immediately, including during startup or a failed connection. */
	dispose(): void;
}

export interface BrowserClientOptions {
	/** Trusted Git smart HTTP base for public GitHub repositories, accessible from the worker. */
	gitBaseURL?: string;
	platform?: 'windows' | 'darwin' | 'linux';
	/** Absolute workspace URI, which may use a virtual scheme such as vscode-vfs. */
	rootURI: string;
	/** Omission disables external tools. */
	tools?: readonly string[];
	onDiagnostics(params: PublishDiagnosticsParams): void;
	onError(message: string): void;
}

export function createBrowserLanguageClient(
	worker: Worker,
	host: BrowserHost,
	options: BrowserClientOptions,
): BrowserLanguageClient {
	const connection = createProtocolConnection(new BrowserMessageReader(worker), new BrowserMessageWriter(worker));
	const operations = provideBrowserHost(connection, host);
	let initialized = false;
	let disposed = false;
	function dispose(): void {
		if (disposed) return;
		disposed = true;
		operations.dispose();
		connection.dispose();
		worker.removeEventListener('error', workerError);
		worker.terminate();
	}
	connection.onNotification(PublishDiagnosticsNotification.type, options.onDiagnostics);
	connection.onNotification(LogMessageNotification.type, ({ type, message }) => {
		if (type === 1) options.onError(message);
	});
	const workerError = (event: ErrorEvent) => {
		options.onError(event.message || 'Language server worker failed');
		dispose();
	};
	worker.addEventListener('error', workerError);
	connection.listen();
	return {
		connection,
		async initialize(): Promise<InitializeResult> {
			try {
				const result = await connection.sendRequest(InitializeRequest.type, {
					processId: null,
					clientInfo: { name: 'actionlint browser client' },
					rootUri: options.rootURI,
					capabilities: {
						general: { positionEncodings: ['utf-16'] },
						textDocument: {
							publishDiagnostics: { relatedInformation: true, versionSupport: true, codeDescriptionSupport: true },
							completion: { completionItem: { snippetSupport: false } },
							codeAction: { codeActionLiteralSupport: { codeActionKind: { valueSet: ['quickfix'] } } },
						},
						workspace: { workspaceEdit: { documentChanges: true } },
					},
					initializationOptions: {
						tools: options.tools ?? [],
						platform: options.platform,
						gitBaseURL: options.gitBaseURL,
					},
				});
				await connection.sendNotification(InitializedNotification.type, {});
				initialized = true;
				return result;
			} catch (error) {
				dispose();
				throw error;
			}
		},
		async runJob(uri, version, job = '', files = {}, signal, images = {}) {
			signal?.throwIfAborted();
			const cancellation = new CancellationTokenSource();
			const abort = () => cancellation.cancel();
			signal?.addEventListener('abort', abort, { once: true });
			try {
				const actions: Record<string, string> = Object.create(null);
				const dockerfiles: string[] = [];
				for (const [name, text] of Object.entries(files)) {
					const slash = name.lastIndexOf('/');
					const base = name.slice(slash + 1);
					const key = slash < 0 ? './.' : `./${name.slice(0, slash)}`;
					if (base === 'action.yml' || (base === 'action.yaml' && !Object.hasOwn(actions, key))) {
						actions[key] = text;
					} else if (base === 'Dockerfile') {
						dockerfiles.push(key);
					}
				}
				for (const key of dockerfiles) {
					actions[key] ??=
						'name: Dockerfile action\ndescription: Run the action Dockerfile\nruns:\n  using: docker\n  image: Dockerfile\n';
				}
				return await connection.sendRequest<WorkflowReport>(
					'actionlint/runJob',
					{ uri, version, job, actions, files, images },
					cancellation.token,
				);
			} finally {
				signal?.removeEventListener('abort', abort);
				cancellation.dispose();
			}
		},
		discover(paths: string[], noIgnore = false): Promise<string[]> {
			return connection.sendRequest('actionlint/discover', { paths, noIgnore });
		},
		open(uri: string, text: string, version: number) {
			return connection.sendNotification(DidOpenTextDocumentNotification.type, {
				textDocument: { uri, languageId: 'yaml', text, version },
			});
		},
		change(uri: string, text: string, version: number) {
			return connection.sendNotification(DidChangeTextDocumentNotification.type, {
				textDocument: { uri, version },
				contentChanges: [{ text }],
			});
		},
		close(uri: string) {
			return connection.sendNotification(DidCloseTextDocumentNotification.type, { textDocument: { uri } });
		},
		complete(params: CompletionParams) {
			return connection.sendRequest(CompletionRequest.type, params);
		},
		codeActions(params: CodeActionParams) {
			return connection.sendRequest(CodeActionRequest.type, params);
		},
		async stop(): Promise<void> {
			try {
				if (!initialized || disposed) return;
				await connection.sendRequest(ShutdownRequest.type);
				await connection.sendNotification(ExitNotification.type);
			} finally {
				dispose();
			}
		},
		dispose,
	};
}
