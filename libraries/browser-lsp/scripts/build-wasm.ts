import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFile, mkdir, readFile, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const root = resolve(import.meta.dirname, '../../..');
const output = resolve(import.meta.dirname, '../dist');
const built = spawnSync('go', /* dprint-ignore */ [
	'build',
	'-p=1',
	'-trimpath',
	'-o', join(output, 'server.wasm'),
	'./cmd/actionlint-lsp-wasm',
], {
	cwd: root,
	env: { ...process.env, GOOS: 'js', GOARCH: 'wasm', GOMAXPROCS: process.env.GOMAXPROCS ?? '2' },
	stdio: 'inherit',
});
if (built.error) throw built.error;
if (built.status !== 0) throw new Error('Could not compile the browser language server');
const goroot = spawnSync('go', ['env', 'GOROOT'], { cwd: root, encoding: 'utf8' });
if (goroot.error) throw goroot.error;
if (goroot.status !== 0) throw new Error('Could not locate the Go WebAssembly runtime');
await copyFile(join(goroot.stdout.trim(), 'lib/wasm/wasm_exec.js'), join(output, 'wasm_exec.js'));
const kernel = new URL(import.meta.resolve('unkernel/unkernel.wasm'));
for (const name of ['unkernel.wasm', 'virgl.mjs', 'virgl.wasm', 'kwvk-naga.wasm']) {
	await copyFile(new URL(name, kernel), join(output, name));
}
for (const name of ['LICENSE', 'LICENSE-MIT', 'THIRD-PARTY.md']) {
	await copyFile(new URL(`../${name}`, kernel), join(output, `unkernel-${name}`));
}

// Ship the Linux runtime alongside the worker so release-asset redirects and
// their CORS headers do not determine which actions a browser can run.
const cache = join(tmpdir(), 'actionlint-linux-assets');
await mkdir(cache, { recursive: true });

const manifest: Record<string, { url: string; sha256?: string; sha512?: string; limit: number }> = JSON.parse(
	await readFile(join(root, 'internal/workflowrun/assets/runtime.json'), 'utf8'),
);
for (const [file, asset] of Object.entries(manifest)) {
	const hash = (b: Uint8Array) =>
		asset.sha256 ? createHash('sha256').update(b).digest('hex') : createHash('sha512').update(b).digest('base64');
	const digest = asset.sha256 ?? asset.sha512;
	if (!digest) throw new Error(`Missing digest for ${file}`);
	const local = join(cache, digest.replaceAll('/', '_'));
	let bytes = await readFile(local).catch(() => undefined);
	if (!bytes || hash(bytes) !== digest) {
		const response = await fetch(asset.url, { headers: { Accept: 'application/octet-stream' } });
		if (!response.ok) throw new Error(`Failed to download ${file}: ${response.status}`);
		bytes = Buffer.from(await response.arrayBuffer());
		if (bytes.length > asset.limit || hash(bytes) !== digest) throw new Error(`Digest mismatch for ${file}`);
		await writeFile(local, bytes);
	}
	await writeFile(join(output, file), bytes);
}
