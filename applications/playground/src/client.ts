import type { BrowserClientOptions, BrowserLanguageClient } from '@kjanat-actionlint/language-server';
import workerURL from '@kjanat-actionlint/language-server/worker?worker&url';

import { loadShellcheck } from '#shellcheck';

export const workspaceURI = 'file:///workspace';
export const documentURI = `${workspaceURI}/.github/workflows/playground.yml`;
export type PlaygroundClient = Pick<
	BrowserLanguageClient,
	'open' | 'change' | 'runJob' | 'complete' | 'codeActions' | 'stop'
>;

export async function startPlaygroundClient(
	options: Pick<BrowserClientOptions, 'onDiagnostics' | 'onError'>,
): Promise<PlaygroundClient> {
	const { createBrowserLanguageClient } = await import('@kjanat-actionlint/language-server');
	const shellcheck = await loadShellcheck();
	const gitBase = import.meta.env.VITE_ACTIONLINT_GIT_BASE_URL || (import.meta.env.DEV ? '/github-git/' : undefined);
	const gitBaseURL = gitBase ? new URL(gitBase, location.href).href : undefined;
	const worker = new Worker(workerURL, { type: 'module', name: 'actionlint language server' });
	const client = createBrowserLanguageClient(
		worker,
		{
			readFile: () => Promise.resolve(null),
			async runTool(name, args, stdin, cancellation) {
				if (name !== 'shellcheck') throw new Error(`Tool ${name} is not available in this playground`);
				const listener = cancellation.onCancellationRequested(() => {
					shellcheck.cancel();
				});
				try {
					return await shellcheck.check(args, stdin);
				} finally {
					listener.dispose();
				}
			},
		},
		{ ...options, gitBaseURL, rootURI: workspaceURI, tools: ['shellcheck'] },
	);
	await client.initialize();
	return client;
}
