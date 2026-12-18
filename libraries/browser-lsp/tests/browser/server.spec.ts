import { readFile } from 'node:fs/promises';
import { createServer, type Server } from 'node:http';
import { extname, resolve, sep } from 'node:path';

import { expect, type Page, test } from '@playwright/test';

import type {
	BrowserHost,
	BrowserLanguageClient,
	createBrowserLanguageClient,
	FilesystemResponse,
	PublishDiagnosticsParams,
} from '#index';

interface VirtualDiscoveryFilesystem {
	directoryResponses: Record<string, FilesystemResponse>;
	gitConfirmsNoRepository?: boolean;
}

interface BrowserSession {
	client: BrowserLanguageClient;
	publications: PublishDiagnosticsParams[];
	errors: string[];
	files: Record<string, string>;
	uri: string;
	version: number;
	opened: boolean;
	reads: string[];
	holdReads: boolean;
	cancelledReads: number;
}

declare global {
	interface Window {
		browserSession?: BrowserSession;
	}
}

let server: Server;
let origin: string;
const assets = resolve(import.meta.dirname, '../../dist');
const types: Record<string, string> = { '.js': 'text/javascript', '.wasm': 'application/wasm', '.html': 'text/html' };

test.beforeAll(async () => {
	server = createServer((request, response) => {
		void (async () => {
			const url = new URL(request.url ?? '/', 'http://localhost');
			if (url.pathname === '/') {
				response.setHeader('Content-Type', 'text/html');
				response.end('<!doctype html><title>Browser language server test</title>');
				return;
			}
			const file = resolve(assets, `.${url.pathname}`);
			if (!file.startsWith(`${assets}${sep}`)) {
				response.writeHead(403).end();
				return;
			}
			try {
				response.setHeader('Content-Type', types[extname(file)] ?? 'application/octet-stream');
				response.end(await readFile(file));
			} catch {
				response.writeHead(404).end();
			}
		})().catch(error => {
			response.writeHead(500).end(String(error));
		});
	});
	await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('Could not start the browser fixture');
	origin = `http://127.0.0.1:${address.port}`;
});

test.afterAll(async () => {
	await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
});

async function start(
	page: Page,
	root = 'file:///workspace',
	files: Record<string, string> = {},
	discovery?: VirtualDiscoveryFilesystem,
) {
	await page.goto(origin);
	return page.evaluate(async ({ origin, root, files, discovery }) => {
		function isClientModule(
			value: unknown,
		): value is { createBrowserLanguageClient: typeof createBrowserLanguageClient } {
			return typeof value === 'object' && value !== null && 'createBrowserLanguageClient' in value
				&& typeof value.createBrowserLanguageClient === 'function';
		}
		const module: unknown = await import(`${origin}/index.js`);
		if (!isClientModule(module)) throw new Error('The browser package has no client factory');
		const publications: PublishDiagnosticsParams[] = [];
		const errors: string[] = [];
		const worker = new Worker(`${origin}/worker.js`, { type: 'module' });
		const reads: string[] = [];
		const host: BrowserHost = {
			async readFile(uri, cancellation) {
				reads.push(uri);
				const session = window.browserSession;
				if (session?.holdReads) {
					await new Promise<void>(resolve => {
						const listener = cancellation.onCancellationRequested(() => {
							session.cancelledReads++;
							listener.dispose();
							resolve();
						});
					});
				}
				return files[uri] ?? null;
			},
		};
		if (discovery) {
			host.filesystem = async ({ operation, uri }) => {
				const directory = discovery.directoryResponses[uri];
				const file = files[uri];
				if (operation === 'readDirectory') return directory ?? null;
				if (directory === undefined && file === undefined) return null;
				if (operation === 'realpath') return { kind: 'path', path: uri };
				const name = uri.slice(uri.lastIndexOf('/') + 1);
				const kind = directory === undefined ? 'file' : 'directory';
				return { kind: 'metadata', info: { name, kind, size: file?.length ?? 0, modified: 0 } };
			};
			if (discovery.gitConfirmsNoRepository) host.gitQuery = async () => null;
		}
		const client = module.createBrowserLanguageClient(worker, host, {
			rootURI: root,
			onDiagnostics: params => publications.push(params),
			onError: message => errors.push(message),
		});
		window.browserSession = {
			client,
			publications,
			errors,
			files,
			uri: `${root}/.github/workflows/test.yml`,
			version: 0,
			opened: false,
			reads,
			holdReads: false,
			cancelledReads: 0,
		};
		return (await client.initialize()).capabilities;
	}, { origin, root, files, discovery });
}

function discoverWorkspaceFiles(page: Page, paths: string[], noIgnore: boolean) {
	return page.evaluate(async ({ paths, noIgnore }) => {
		const session = window.browserSession;
		if (!session) throw new Error('No browser language-server session');
		return session.client.discover(paths, noIgnore);
	}, { paths, noIgnore });
}

async function check(page: Page, source: string) {
	const version = await page.evaluate(async source => {
		const session = window.browserSession;
		if (!session) throw new Error('No browser language-server session');
		const version = ++session.version;
		if (session.opened) await session.client.change(session.uri, source, version);
		else {
			await session.client.open(session.uri, source, version);
			session.opened = true;
		}
		return version;
	}, source);
	await page.waitForFunction(
		version => window.browserSession?.publications.some(params => params.version === version),
		version,
	);
	return page.evaluate(version => {
		const session = window.browserSession;
		const publication = session?.publications.findLast(params => params.version === version);
		if (!publication) throw new Error('No matching publication');
		if (session?.errors.length) throw new Error(session.errors.join('\n'));
		return publication.diagnostics;
	}, version);
}

test.afterEach(async ({ page }) => {
	await page.evaluate(async () => {
		await window.browserSession?.client.stop();
	});
});

for (const failure of ['wasm download', 'worker startup']) {
	test(`${failure} failure rejects initialization instead of leaving the client waiting`, async ({ page }) => {
		if (failure === 'wasm download') {
			await page.route('**/server.wasm', route => route.fulfill({ status: 503, body: 'Unavailable' }));
		} else {
			await page.route(
				'**/worker.js',
				route => route.fulfill({ contentType: 'text/javascript', body: 'throw new Error("Test startup failure")' }),
			);
		}
		await expect(start(page)).rejects.toThrow();
		await expect.poll(() => page.evaluate(() => window.browserSession?.errors.length)).toBeGreaterThan(0);
	});
}

test('real WebAssembly server publishes versioned diagnostics and clears them after edits', async ({ page }) => {
	const capabilities = await start(page);
	expect(capabilities.positionEncoding).toBe('utf-16');
	expect(capabilities.codeActionProvider).toBe(true);
	expect(capabilities.completionProvider).toBeTruthy();
	const missingRunner = await check(
		page,
		'on: push\njobs:\n  test:\n    steps:\n      - run: echo hi\n\npermissions: {}\n',
	);
	expect(missingRunner.some(d => d.code === 'syntax-check/missing-key' && String(d.message).includes('runs-on'))).toBe(
		true,
	);
	const events = await check(
		page,
		'on: foo\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n\npermissions: {}\n',
	);
	const event = events.find(d => d.code === 'events');
	expect(event?.range).toEqual({ start: { line: 0, character: 4 }, end: { line: 0, character: 7 } });
	expect(event?.severity).toBe(1);
	expect(
		await check(
			page,
			'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n\npermissions: {}\n',
		),
	)
		.toEqual([]);
	const information = await check(
		page,
		'on: push # ignore[expression]\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n\npermissions: {}\n',
	);
	expect(information.find(d => d.code === 'unused-suppression')?.severity).toBe(3);
});

test('closed action metadata is read through the virtual workspace host', async ({ page }) => {
	const root = 'vscode-vfs://github/owner/repository';
	await start(page, root, {
		[`${root}/local/action.yml`]:
			'name: Local\ndescription: Fixture\ninputs:\n  valid:\n    description: Accepted input\nruns:\n  using: composite\n  steps:\n    - run: echo hi\n      shell: bash\n',
	});
	const diagnostics = await check(
		page,
		'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./local\n        with:\n          invalid: value\n\npermissions: {}\n',
	);
	expect(diagnostics.some(d => String(d.message).includes('invalid') && String(d.message).includes('input'))).toBe(
		true,
	);
	expect(await page.evaluate(() => window.browserSession?.reads)).toContain(`${root}/local/action.yml`);
});

test('JavaScript action entry files are checked through the virtual workspace host', async ({ page }) => {
	const root = 'vscode-vfs://github/owner/repository';
	const manifest = `${root}/local/action.yml`;
	const entry = `${root}/local/index.js`;
	await start(page, root, {
		[manifest]: 'name: Local\ndescription: Fixture\nruns: {using: node24, main: index.js}\n',
		[entry]: 'export {};\n',
	});
	const workflow =
		'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./local\n\npermissions: {}\n';
	expect(await check(page, workflow)).toEqual([]);
	expect(await page.evaluate(() => window.browserSession?.reads)).toContain(entry);
	await page.evaluate(uri => {
		const session = window.browserSession;
		if (!session) throw new Error('The browser session was not started');
		delete session.files[uri];
	}, entry);
	expect(await check(page, workflow)).toEqual([]);
	await page.waitForFunction(
		uri =>
			window.browserSession?.publications.some(publication =>
				publication.uri === uri && publication.diagnostics.some(diagnostic => {
					const message = typeof diagnostic.message === 'string' ? diagnostic.message : diagnostic.message.value;
					return diagnostic.code === 'missing-file/missing-file' && message.includes('index.js')
						&& message.includes('does not exist');
				})
			),
		manifest,
	);
});

test('reusable workflow inputs and permission ceilings use virtual workspace metadata', async ({ page }) => {
	const root = 'vscode-vfs://github/owner/repository';
	const callee = `${root}/.github/workflows/callee.yml`;
	await start(page, root, {
		[callee]: 'on: {workflow_call: {inputs: {valid: {type: string}}}}\n'
			+ 'jobs:\n  build:\n    runs-on: ubuntu-latest\n    permissions: {contents: write}\n    steps: [{run: echo ok}]\n',
	});
	const source =
		'on: push\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/callee.yml\n    with: {invalid: value}\n';
	const diagnostics = await check(page, source);
	const callMessages = diagnostics.filter(d => d.code === 'workflow-call')
		.map(d => typeof d.message === 'string' ? d.message : d.message.value);
	expect(callMessages.some(message => message.includes('input "invalid"'))).toBe(true);
	expect(callMessages.some(message => message.includes('contents: none'))).toBe(true);
	expect(await page.evaluate(() => window.browserSession?.reads)).toContain(callee);
	expect(
		await check(
			page,
			source.replace('permissions: {}', 'permissions: write-all').replace('invalid: value', 'valid: value'),
		),
	)
		.toEqual([]);
});

test('new edits cancel outstanding host reads and cannot publish old findings', async ({ page }) => {
	await start(page);
	await page.evaluate(async () => {
		const session = window.browserSession;
		if (!session) throw new Error('No session');
		session.holdReads = true;
		session.opened = true;
		await session.client.open(
			session.uri,
			'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./slow\n\npermissions: {}\n',
			++session.version,
		);
	});
	await page.waitForFunction(() => window.browserSession?.reads.some(uri => uri.includes('/slow/action.')));
	await page.evaluate(() => {
		if (window.browserSession) window.browserSession.holdReads = false;
	});
	expect(
		await check(
			page,
			'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n\npermissions: {}\n',
		),
	)
		.toEqual([]);
	await expect.poll(() => page.evaluate(() => window.browserSession?.cancelledReads)).toBeGreaterThan(0);
	expect(await page.evaluate(() => window.browserSession?.publications.some(params => params.version === 1))).toBe(
		false,
	);
});

test('virtual workspace URIs survive diagnostics, completion and versioned quick fixes', async ({ page }) => {
	await start(page, 'vscode-vfs://github/owner/repository');
	const diagnostics = await check(
		page,
		'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: https://github.com/actions/checkout@v7\n\npermissions: {}\n',
	);
	expect(diagnostics.some(d => d.code === 'vendor-lock-in')).toBe(true);
	const result = await page.evaluate(async diagnostics => {
		const session = window.browserSession;
		if (!session) throw new Error('No session');
		return session.client.codeActions({
			textDocument: { uri: session.uri },
			range: { start: { line: 5, character: 0 }, end: { line: 5, character: 60 } },
			context: { diagnostics },
		});
	}, diagnostics);
	const action = result?.find(action => 'edit' in action && action.isPreferred);
	expect(action && 'edit' in action ? action.edit?.documentChanges : undefined).toEqual([
		expect.objectContaining({
			textDocument: { uri: 'vscode-vfs://github/owner/repository/.github/workflows/test.yml', version: 1 },
			edits: expect.any(Array),
		}),
	]);
	const completions = await page.evaluate(async () => {
		const session = window.browserSession;
		if (!session) throw new Error('No session');
		const source = 'on: push\nrun-name: ${{ github. }}\njobs: {}\n\npermissions: {}\n';
		await session.client.change(session.uri, source, ++session.version);
		return session.client.complete({ textDocument: { uri: session.uri }, position: { line: 1, character: 21 } });
	});
	expect(
		completions && !Array.isArray(completions) ? completions.items.some(item => item.label === 'repository') : false,
	).toBe(true);
});

const discoveryRoot = 'file:///workspace';
const discoveryManifest = `${discoveryRoot}/b/action.yml`;
const discoveryFiles = {
	[discoveryManifest]: 'name: B\ndescription: Fixture\nruns: {using: composite, steps: []}\n',
};

function directoryListingResponse(...entries: [string, 'file' | 'directory'][]): FilesystemResponse {
	return { kind: 'directory', entries: entries.map(([name, kind]) => ({ name, kind, size: 0, modified: 0 })) };
}

const responseWithoutEntries: FilesystemResponse = JSON.parse('{"kind":"directory"}');
const malformedDirectoryResponses: [string, FilesystemResponse, RegExp][] = [
	[
		'a metadata response',
		{ kind: 'metadata', info: { name: 'a', kind: 'directory', size: 0, modified: 0 } },
		/filesystem response kind is "metadata", want "directory"/,
	],
	['a missing entries array', responseWithoutEntries, /filesystem response contains no directory entries/],
	[
		'an entry name with a slash',
		directoryListingResponse(['nested/action.yml', 'file']),
		/"nested\/action\.yml" is not a single child name/,
	],
	['a parent entry name', directoryListingResponse(['..', 'directory']), /"\.\." is not a single child name/],
];

for (const [name, response, rejection] of malformedDirectoryResponses) {
	test(`discovery rejects ${name} beside a valid subtree`, async ({ page }) => {
		await start(page, discoveryRoot, discoveryFiles, {
			directoryResponses: {
				[discoveryRoot]: directoryListingResponse(['a', 'directory'], ['b', 'directory']),
				[`${discoveryRoot}/a`]: response,
				[`${discoveryRoot}/b`]: directoryListingResponse(['action.yml', 'file']),
			},
		});
		await expect(discoverWorkspaceFiles(page, [discoveryRoot], true)).rejects.toThrow(rejection);
	});
}

test('discovery accepts an empty directory listing beside a valid subtree', async ({ page }) => {
	await start(page, discoveryRoot, discoveryFiles, {
		directoryResponses: {
			[discoveryRoot]: directoryListingResponse(['a', 'directory'], ['b', 'directory']),
			[`${discoveryRoot}/a`]: directoryListingResponse(),
			[`${discoveryRoot}/b`]: directoryListingResponse(['action.yml', 'file']),
		},
	});
	expect(await discoverWorkspaceFiles(page, [discoveryRoot], true)).toEqual([discoveryManifest]);
});

const repositoryWithoutVisibleGitMetadata = {
	[discoveryRoot]: directoryListingResponse(['b', 'directory']),
	[`${discoveryRoot}/b`]: directoryListingResponse(['action.yml', 'file']),
};

test('discovery with Git ignore rules rejects a host without gitQuery', async ({ page }) => {
	await start(page, discoveryRoot, discoveryFiles, { directoryResponses: repositoryWithoutVisibleGitMetadata });
	await expect(discoverWorkspaceFiles(page, [discoveryRoot], false)).rejects.toThrow(
		/could not locate the Git work tree.*This host does not provide Git metadata queries/,
	);
});

test('discovery skips Git ignore rules when gitQuery confirms no repository', async ({ page }) => {
	await start(page, discoveryRoot, discoveryFiles, {
		directoryResponses: repositoryWithoutVisibleGitMetadata,
		gitConfirmsNoRepository: true,
	});
	expect(await discoverWorkspaceFiles(page, [discoveryRoot], false)).toEqual([discoveryManifest]);
});
