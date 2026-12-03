/// <reference types="vitest/config" />

import { execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { copyFile, mkdir, readFile, realpath } from 'node:fs/promises';
import { globalAgent as httpsAgent } from 'node:https';
import { resolve } from 'node:path';

import { defaultClientConditions, defineConfig, searchForWorkspaceRoot } from 'vite';

import { buildVersion, renderBuildVersion } from '#build-version';
import { goMetadata, renderGoMetadata, writeGoImportPage } from '#go-metadata';

const here = import.meta.dirname;
const repositoryRoot = resolve(here, '../..');
const outDir = resolve(here, 'dist');

const manual = resolve(repositoryRoot, 'man/actionlint.1.html');
const manualStyle = resolve(repositoryRoot, 'man/manual.css');

const version = buildVersion(repositoryRoot, process.env.ACTIONLINT_LATEST_RELEASE);
const metadata = goMetadata(repositoryRoot);

function buildLanguageServer(): void {
	execFileSync('bun', ['run', '--cwd', resolve(repositoryRoot, 'libraries/browser-lsp'), 'build'], {
		cwd: repositoryRoot,
		stdio: 'inherit',
	});
}

function browserLanguageServer(): import('vite').Plugin {
	return {
		name: 'actionlint:browser-language-server',
		apply: (_config, environment) => environment.mode !== 'test',
		buildStart() {
			buildLanguageServer();
		},
	};
}

function sitePages(): import('vite').Plugin {
	return {
		name: 'actionlint:site-pages',
		apply: 'build',
		async writeBundle() {
			await copyFile(resolve(outDir, 'index.html'), resolve(outDir, '404.html'));
			for (const name of ['unkernel-LICENSE', 'unkernel-LICENSE-MIT', 'unkernel-THIRD-PARTY.md']) {
				await copyFile(resolve(repositoryRoot, 'libraries/browser-lsp/dist', name), resolve(outDir, name));
			}
			const manifest: Record<string, unknown> = JSON.parse(
				await readFile(resolve(repositoryRoot, 'internal/workflowrun/assets/runtime.json'), 'utf8'),
			);
			// Copy Linux runtime data directly; the worker downloads individual files on demand.
			await mkdir(resolve(outDir, 'assets'), { recursive: true });
			for (const name of Object.keys(manifest)) {
				await copyFile(resolve(repositoryRoot, 'libraries/browser-lsp/dist', name), resolve(outDir, 'assets', name));
			}
			await writeGoImportPage(outDir, metadata);

			if (!existsSync(manual)) {
				this.warn(`${manual} does not exist, so man.html and usage.html are not emitted. Run \`mise run man\` first.`);
				return;
			}
			await copyFile(manual, resolve(outDir, 'man.html'));
			await copyFile(manual, resolve(outDir, 'usage.html'));
			await copyFile(manualStyle, resolve(outDir, 'manual.css'));
		},
	};
}

export default defineConfig({
	base: './',
	plugins: [
		browserLanguageServer(),
		{
			name: 'actionlint:workspace-reader',
			apply: 'build',
			async buildStart() {
				const reader = await this.resolve('@kjlint/changelog-rss', resolve(here, 'github-changelog/index.html'));
				const expected = await realpath(resolve(repositoryRoot, 'libraries/github-changelog/src/index.ts'));
				if (!reader || reader.external || await realpath(reader.id) !== expected) {
					this.error(
						'The changelog reader must resolve to this checkout’s libraries/github-changelog/src/index.ts. Check the workspace dependency and source export condition.',
					);
				}
			},
		},
		{
			name: 'actionlint:version',
			transformIndexHtml: html =>
				renderGoMetadata(renderBuildVersion(html, version), metadata.root, metadata.repository),
		},
		sitePages(),
	],
	resolve: {
		conditions: ['source', ...defaultClientConditions],
	},
	server: {
		fs: { allow: [searchForWorkspaceRoot(here)] },
		proxy: {
			'/github-git/': {
				target: 'https://github.com',
				agent: httpsAgent,
				changeOrigin: true,
				rewrite: path => path.slice('/github-git'.length),
				bypass(req) {
					const path = req.url ?? '';
					const match =
						/^\/github-git\/[a-z\d-]+\/[a-z\d_.-]+\.git\/(info\/refs\?service=git-upload-pack|git-upload-pack)$/i.exec(
							path,
						);
					if (!match) return false;
					const list = match[1] === 'info/refs?service=git-upload-pack';
					if (req.method !== (list ? 'GET' : 'POST')) return false;
					const length = req.headers['content-length'];
					req.headers = { 'git-protocol': 'version=2' };
					if (!list) {
						req.headers['content-type'] = 'application/x-git-upload-pack-request';
						if (length) req.headers['content-length'] = length;
					}
					return undefined;
				},
			},
		},
	},
	build: {
		outDir,
		emptyOutDir: true,
		sourcemap: true,
		rolldownOptions: {
			external: (source, importer) =>
				Boolean(importer?.endsWith('/xml-viewer.ts'))
				&& (source.startsWith('@codemirror/') || source === '@lezer/highlight' || source === 'xml-formatter'),
			input: {
				main: resolve(here, 'index.html'),
				changelog: resolve(here, 'github-changelog/index.html'),
			},
		},
	},
	test: {
		include: ['src/test.ts', 'src/*.spec.ts'],
		environment: 'jsdom',
	},
});
