import { createHash } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { readFile, stat } from 'node:fs/promises';
import { createServer, type Server } from 'node:http';
import { extname, resolve, sep } from 'node:path';
import { pipeline } from 'node:stream/promises';

import { expect, type Page, test } from '@playwright/test';

import type { BrowserLanguageClient, createBrowserLanguageClient, PublishDiagnosticsParams } from '#index';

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
const postgresArchive = process.env.ACTIONLINT_TEST_POSTGRES_OCI;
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
				await stat(file);
				response.setHeader('Content-Type', types[extname(file)] ?? 'application/octet-stream');
				await pipeline(createReadStream(file), response);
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
	gitBaseURL = process.env.ACTIONLINT_TEST_GIT_BASE_URL,
) {
	await page.goto(origin);
	return page.evaluate(async ({ origin, root, files, gitBaseURL }) => {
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
		const client = module.createBrowserLanguageClient(worker, {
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
		}, {
			rootURI: root,
			gitBaseURL,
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
	}, { origin, root, files, gitBaseURL });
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
	expect(missingRunner.some(d => d.code === 'syntax-check' && String(d.message).includes('runs-on'))).toBe(true);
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
		'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./local\n\npermissions: {}\n';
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

test('runs a composite and shell steps in the Linux guest', async ({ page }) => {
	const workflow = await readFile(
		new URL('../../../../internal/workflowrun/testdata/job.yml', import.meta.url),
		'utf8',
	);
	const action = await readFile(
		new URL('../../../../internal/workflowrun/testdata/action.yml', import.meta.url),
		'utf8',
	);
	await start(page);
	await check(page, workflow);
	const report = await page.evaluate(async action => {
		const session = window.browserSession;
		if (!session) throw new Error('No browser session');
		return session.client.runJob(session.uri, session.version, 'test', { '.github/actions/emit/action.yml': action });
	}, action);
	expect(report.Code).toBe(7);
	expect(report.Steps.map(step => step.Status)).toEqual(['success', 'skipped', 'success', 'failure', 'skipped']);
	expect(report.Steps[2]?.Stdout).toBe('dist:shared:built:aarch64\n');
	expect(report.Steps[3]?.Stderr).toBe('deliberate-failure\n');
});

test('retains command outputs when a successful step exceeds the log limit', async ({ page }) => {
	await start(page);
	await check(
		page,
		`on: push
jobs:
  verbose:
    runs-on: ubuntu-latest
    steps:
      - id: emit
        run: |
          head -c 2097152 /dev/zero | tr '\\000' x
          echo diagnostic >&2
          echo answer=42 >> "$GITHUB_OUTPUT"
`,
	);
	const actual = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		const report = await s.client.runJob(s.uri, s.version, 'verbose');
		const step = report.Steps[0];
		if (!step) throw new Error('Missing step result');
		return {
			code: report.Code,
			size: step.Stdout.length,
			notice: step.Stdout.slice(1048576),
			truncated: [step.StdoutTruncated, step.StderrTruncated ?? false],
			output: step.Outputs.answer,
			stderr: step.Stderr,
		};
	});
	expect(actual.code).toBe(0);
	expect(actual.size).toBeLessThan(1048704);
	expect(actual.notice).toContain('log truncated');
	expect(actual.truncated).toEqual([true, false]);
	expect(actual.output).toBe('42');
	expect(actual.stderr).toBe('diagnostic\n');
});

test('runs a root action at document version zero and rejects a missing version', async ({ page }) => {
	await start(page);
	await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		await s.client.open(s.uri, 'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps: [{uses: ./.}]\n', 0);
	});
	await page.waitForFunction(() => window.browserSession?.publications.some(p => p.version === 0));
	const missing = page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		return s.client.connection.sendRequest('actionlint/runJob', { uri: s.uri, job: 'test' });
	});
	await expect(missing).rejects.toThrow(/requested version/);

	const output = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		const docker = { Dockerfile: 'FROM scratch\nENTRYPOINT ["/run/actionlint/busybox","echo","docker"]\n' };
		const manifest = {
			'action.yml':
				'name: root\ndescription: fixture\nruns:\n  using: composite\n  steps: [{shell: sh, run: echo manifest}]\n',
			'action.yaml': 'invalid manifest',
		};
		const first = await s.client.runJob(s.uri, 0, 'test', { ...manifest, ...docker });
		const second = await s.client.runJob(s.uri, 0, 'test', docker);
		return [first, second].map(report => ({ code: report.Code, output: report.Steps[0]?.Stdout }));
	});
	expect(output).toEqual([{ code: 0, output: 'manifest\n' }, { code: 0, output: 'docker\n' }]);
});

test('cancels a running guest and starts a fresh job in the same worker', async ({ page }) => {
	await start(page);
	const source =
		'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: while true; do :; done\n';
	await check(page, source);
	const failure = await page.evaluate(async () => {
		const session = window.browserSession;
		if (!session) throw new Error('No session');
		try {
			await session.client.runJob(session.uri, session.version, 'test', {}, AbortSignal.timeout(1500));
		} catch (error) {
			return String(error);
		}
		return '';
	});
	expect(failure).toMatch(/cancel|abort/i);
	await check(page, source.replace('while true; do :; done', 'echo fresh'));
	const next = await page.evaluate(async () => {
		const session = window.browserSession;
		if (!session) throw new Error('No session');
		return session.client.runJob(session.uri, session.version);
	});
	expect(next.Code).toBe(0);
	expect(next.Steps[0]?.Stdout).toBe('fresh\n');
});

test('runs a generated matrix in separate guests', async ({ page }) => {
	await start(page);
	await check(
		page,
		`on: push
jobs:
  plan:
    runs-on: ubuntu-latest
    outputs:
      rows: \${{ steps.data.outputs.rows }}
    steps:
      - id: data
        run: echo 'rows={"include":[{"name":"one"},{"name":"two"}]}' >> "$GITHUB_OUTPUT"
  test:
    runs-on: ubuntu-latest
    needs: plan
    strategy:
      max-parallel: 1
      matrix: \${{ fromJSON(needs.plan.outputs.rows) }}
    steps:
      - run: test ! -e marker && touch marker && echo \${{ matrix.name }}
`,
	);
	const report = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		return s.client.runJob(s.uri, s.version, 'test');
	});
	expect(report.Code).toBe(0);
	expect(report.Jobs.map(job => job.Steps?.[0]?.Stdout)).toEqual(['', 'one\n', 'two\n']);
});

test('runs an ARM64 Node action with state and outputs', async ({ page }) => {
	test.setTimeout(180000);
	await start(page);
	await check(
		page,
		'on: push\njobs:\n  js:\n    runs-on: ubuntu-latest\n    steps:\n      - id: node\n        uses: ./action\n      - run: echo "${{ steps.node.outputs.value }}"\n',
	);
	const report = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		return s.client.runJob(s.uri, s.version, 'js', {
			'action/action.yml':
				'name: node\ndescription: guest Node\nruns:\n  using: node24\n  pre: pre.js\n  main: main.js\n  post: post.js\n',
			'action/pre.js': "require('node:fs').appendFileSync(process.env.GITHUB_STATE,'key=from-pre\\n')",
			'action/main.js':
				"require('node:fs').appendFileSync(process.env.GITHUB_OUTPUT,'value='+process.env.STATE_key+'\\n');console.log(process.platform,process.arch,process.versions.node)",
			'action/post.js': 'console.log(process.env.STATE_key)',
		});
	});
	expect(report.Code).toBe(0);
	expect(report.Steps.map(s => s.Stdout.trim())).toEqual(['', 'linux arm64 24.13.0', 'from-pre', 'from-pre']);
});

test('runs job, service and action containers from an OCI layout', async ({ page }) => {
	test.setTimeout(120000);
	const { serviceImage } = await import('./image');
	await start(page);
	await check(
		page,
		`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    container: fixture:latest
    services:
      web:
        image: fixture:latest
        ports: ['18080:8080']
    steps:
      - run: |
          echo service-ok > message
          /run/actionlint/busybox wget -qO- http://web:8080/message
      - uses: docker://fixture:latest
        with:
          entrypoint: /run/actionlint/busybox
          args: echo docker-action-ok
      - id: build
        uses: ./build
      - run: echo "\${{ steps.build.outputs.value }}"
`,
	);
	const report = await page.evaluate(async bytes => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		return s.client.runJob(
			s.uri,
			s.version,
			'test',
			{
				'build/action.yml': 'name: build\ndescription: build an image\nruns:\n  using: docker\n  image: Dockerfile\n',
				'build/Dockerfile':
					'FROM fixture:latest AS build\nWORKDIR /build\nCOPY . .\nRUN test ! -e ignored && /run/actionlint/busybox chmod +x entry\nFROM fixture:latest\nCOPY --from=build /build/entry /entry\nENTRYPOINT ["/entry"]\n',
				'build/.dockerignore': 'ignored\n',
				'build/ignored': 'excluded',
				'build/entry': '#!/bin/sh\necho built\necho value=from-built-image >> "$GITHUB_OUTPUT"\n',
			},
			undefined,
			{ 'fixture:latest': Uint8Array.from(bytes) },
		);
	}, Array.from(await serviceImage()));
	expect(report.Code, JSON.stringify(report)).toBe(0);
	expect(report.Steps.map(s => s.Stdout.trim())).toEqual([
		'service-ok',
		'docker-action-ok',
		'built',
		'from-built-image',
	]);
});

test('queries PostgreSQL by service name from a job container', async ({ page }) => {
	if (!postgresArchive) return test.skip(true, 'Requires a Linux ARM64 postgres:17-alpine OCI layout tar');
	test.setTimeout(360_000);
	await start(page);
	await check(
		page,
		`on: push
jobs:
  sql:
    runs-on: ubuntu-latest
    container: postgres:17-alpine
    services:
      db:
        image: postgres:17-alpine
        env:
          POSTGRES_PASSWORD: local-test
          POSTGRES_INITDB_ARGS: --no-sync --locale=C -c shared_buffers=8MB -c max_connections=12
        options: >-
          --health-cmd "pg_isready -h 127.0.0.1"
          --health-interval 1s --health-retries 300
    steps:
      - run: PGPASSWORD=local-test psql -h db -U postgres -Atc 'SELECT 42'
`,
	);
	await page.evaluate(() => {
		const input = document.createElement('input');
		input.type = 'file';
		input.id = 'postgres-fixture';
		document.body.append(input);
	});
	await page.locator('#postgres-fixture').setInputFiles(postgresArchive);
	const report = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		const file = document.querySelector<HTMLInputElement>('#postgres-fixture')?.files?.[0];
		if (!file) throw new Error('Missing PostgreSQL fixture');
		const images = { 'postgres:17-alpine': new Uint8Array(await file.arrayBuffer()) };
		return s.client.runJob(s.uri, s.version, 'sql', {}, undefined, images);
	});
	expect(report.Code, JSON.stringify(report)).toBe(0);
	expect(report.Steps[0]?.Stdout).toBe('42\n');
});

test('runs a cold remote action with Git ref discovery while the commits API is unavailable', async ({ page }) => {
	const commit = '1234567890123456789012345678901234567890';
	const manifest =
		'name: git ref\ndescription: fixture\nruns:\n  using: composite\n  steps:\n    - shell: sh\n      run: echo resolved-through-git\n';
	const sha = createHash('sha1').update(`blob ${Buffer.byteLength(manifest)}\0${manifest}`).digest('hex');
	const packet = (text: string) => (text.length + 4).toString(16).padStart(4, '0') + text;
	const advertisement = packet('# service=git-upload-pack\n') + '0000'
		+ packet(`${commit} HEAD\0symref=HEAD:refs/heads/main object-format=sha1\n`)
		+ packet(`${commit} refs/heads/main\n`) + '0000';
	let discoveries = 0;
	let restRefs = 0;
	await page.context().route(`${origin}/github-git/fixture/action.git/info/refs?service=git-upload-pack`, route => {
		discoveries++;
		return route.fulfill({ contentType: 'application/x-git-upload-pack-advertisement', body: advertisement });
	});
	await page.context().route('https://api.github.com/repos/fixture/action/commits/**', route => {
		restRefs++;
		return route.fulfill({ status: 429 });
	});
	await page.context().route(
		`https://api.github.com/repos/fixture/action/git/trees/${commit}?recursive=1`,
		route =>
			route.fulfill({
				json: { tree: [{ path: 'action.yml', type: 'blob', mode: '100644', sha, size: Buffer.byteLength(manifest) }] },
			}),
	);
	await page.context().route(
		`https://raw.githubusercontent.com/fixture/action/${commit}/action.yml`,
		route => route.fulfill({ body: manifest }),
	);
	await start(page, 'file:///workspace', {}, `${origin}/github-git`);
	await check(
		page,
		'on: push\njobs:\n  demo:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: fixture/action@main\n',
	);
	const report = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		return s.client.runJob(s.uri, s.version);
	});
	expect(report.Code, JSON.stringify(report)).toBe(0);
	expect(report.Steps[0]?.Stdout.trim()).toBe('resolved-through-git');
	expect(discoveries).toBe(1);
	expect(restRefs).toBe(0);
});

test('resolves and executes a public GitHub JavaScript action', async ({ page }) => {
	test.skip(!process.env.ACTIONLINT_LIVE_REMOTE, 'Requires access to GitHub');
	test.setTimeout(180_000);
	await start(page);
	await check(
		page,
		`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/hello-world-javascript-action@main
        with:
          who-to-greet: Kaj
`,
	);
	const report = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		return s.client.runJob(s.uri, s.version);
	});
	expect(report.Code, JSON.stringify(report)).toBe(0);
	expect(report.Steps[0]?.Stdout).toContain('Hello, Kaj!');
});

test('official actions share an artifact and cache across isolated guests', async ({ page }) => {
	test.skip(!process.env.ACTIONLINT_LIVE_REMOTE, 'Requires access to GitHub');
	test.setTimeout(400_000);
	await start(page);
	const workflow = await readFile(
		new URL('../../../../internal/workflowrun/testdata/results.yml', import.meta.url),
		'utf8',
	);
	await check(page, workflow);
	const report = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		return s.client.runJob(s.uri, s.version, 'consume');
	});
	expect(report.Code, JSON.stringify(report)).toBe(0);
	expect(report.Steps.at(-1)?.Stdout).toBe('both round trips passed\n');
	const artifact = report.Artifacts?.[0];
	expect(artifact?.Filename).toBe('payload.zip');
	const digest = await page.evaluate(async location => {
		const res = await fetch(location);
		if (!res.ok) throw new Error('Cannot download artifact');
		const bytes = await res.arrayBuffer();
		const hash = await crypto.subtle.digest('SHA-256', bytes);
		return `sha256:${Array.from(new Uint8Array(hash), byte => byte.toString(16).padStart(2, '0')).join('')}`;
	}, artifact?.Location ?? '');
	expect(digest).toBe(artifact?.Digest);
	await check(
		page,
		`on: push
jobs:
  restore:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/cache/restore@v6
        with:
          key: test-local-v1
          path: saved
          fail-on-cache-miss: true
      - run: cat saved/data
`,
	);
	// The second invocation must be able to restore while GitHub is rate limiting.
	await page.context().route('https://api.github.com/**', route => route.fulfill({ status: 429 }));
	if (process.env.ACTIONLINT_TEST_GIT_BASE_URL) {
		const base = process.env.ACTIONLINT_TEST_GIT_BASE_URL.replace(/\/$/, '');
		await page.context().route(`${base}/**`, route => route.fulfill({ status: 429 }));
	}
	const restored = await page.evaluate(async () => {
		const s = window.browserSession;
		if (!s) throw new Error('No browser session');
		return s.client.runJob(s.uri, s.version);
	});
	expect(restored.Code, JSON.stringify(restored)).toBe(0);
	expect(restored.Steps.at(-1)?.Stdout).toBe('cache-payload\n');
});
