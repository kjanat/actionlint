import type { DocumentDiagnostic } from '@kjanat-actionlint/plugin-sdk';
import { defineDocumentProvider } from '@kjanat-actionlint/plugin-sdk';
import { withCapturedFile } from '@kjanat-actionlint/plugin-sdk/files';
import { runCommand } from '@kjanat-actionlint/plugin-sdk/process';
import { exactStagedUri, parseSarif } from '@kjanat-actionlint/plugin-sdk/sarif';

export function parseActupSarif(
	output: string,
	filename: string,
	directory: string,
	relativeFile: string,
	source?: string,
): DocumentDiagnostic[] {
	return parseSarif(output, filename, exactStagedUri(directory, relativeFile), source);
}

export default defineDocumentProvider({
	id: 'github.com/kjanat/actionlint/examples/external-linters/actup',
	version: '0.1.0-plugins.1',
	name: 'actup document provider',
	description: 'Runs actup check against an isolated copy of the captured workflow or action.',
	license: 'MIT',
	repository: 'https://github.com/kjanat/actionlint',
	documentKinds: ['workflow', 'action'],
	requiredInputs: ['source'],
	env_passthrough: [
		'PATH',
		'SystemRoot',
		'COMSPEC',
		'PATHEXT',
		'TEMP',
		'TMP',
		'HOME',
		'USERPROFILE',
		'XDG_CACHE_HOME',
		'LOCALAPPDATA',
		'GITHUB_TOKEN',
	],
	rule: {
		name: 'actup',
		category: 'conventions',
		subcategory: 'actions',
		maturity: 'nursery',
		description: 'Report outdated action references from actup.',
		provider: 'github.com/kjanat/actionlint/examples/external-linters/actup',
	},
	check: async (request) =>
		withCapturedFile(request, async (directory, relativeFile) => {
			const result = await runCommand('actup', ['check', '--format', 'sarif', relativeFile], {
				cwd: directory,
				allowedExitCodes: [0, 3],
			});
			if (result.stdout.trim().length === 0) {
				throw new Error(`actup produced no SARIF output${result.stderr ? `: ${result.stderr.trim()}` : ''}`);
			}
			return parseActupSarif(result.stdout, request.filename, directory, relativeFile, request.source);
		}),
});
