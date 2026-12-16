import assert from 'node:assert/strict';
import test from 'node:test';

import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';

import { ToolchainUnavailableError, updateToolchain } from './update-go-toolchain.mjs';

const oldRevision = 'a'.repeat(40);
const newRevision = 'b'.repeat(40);
const stagingHead = 'c'.repeat(40);
const stagingCached = 'd'.repeat(40);
const unrelatedCommit = 'e'.repeat(40);
const oldPackageSet = 'f'.repeat(40);
/** @param {string} revision */
const linuxOutputs = revision => [
	`/nix/store/${revision}-go-x86_64-linux`,
	`/nix/store/${revision}-go-aarch64-linux`,
];

/**
 * @param {import('node:test').TestContext} t
 * @param {{available?: boolean, mismatch?: boolean, darwinMismatch?: boolean, checkFails?: boolean, lockFails?: boolean, invalidLock?: boolean, wrongRevision?: boolean, currentMatches?: boolean, missingFamily?: boolean, cachedRevision?: string, packageSetChanged?: boolean}} options
 */
function fixture(
	t,
	{
		available = true,
		mismatch = false,
		darwinMismatch = false,
		checkFails = false,
		lockFails = false,
		invalidLock = false,
		wrongRevision = false,
		currentMatches = false,
		missingFamily = false,
		cachedRevision = newRevision,
		packageSetChanged = false,
	} = {},
) {
	const root = mkdtempSync(join(tmpdir(), 'actionlint-go-update-'));
	t.after(() => rmSync(root, { recursive: true, force: true }));
	/** @type {Record<string, string>} */
	const files = {
		'go.mod': 'module test\n\ngo 1.26.0\n\ntoolchain go1.98.2\n',
		'plugins/sdk/go/go.mod': 'module test/sdk\n\ngo 1.26.0\n\ntoolchain go1.98.2\n',
		'plugins/examples/insecure-download/go.mod': 'module test/example\n\ngo 1.26.0\n\ntoolchain go1.98.2\n',
		'distribution/docker/Dockerfile': 'ARG GOLANG_VER=1.98.2\n# Keep other settings\n',
		'flake.nix': `{
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
  inputs.nixpkgs-go = {
    url = "github:NixOS/nixpkgs/${oldRevision}";
    flake = false;
  };
  outputs = _: let
    goVersion = "1.98.2";
  in { };
}
`,
		'flake.lock': JSON.stringify({
			nodes: {
				nixpkgs: { locked: { rev: oldPackageSet }, original: { ref: 'nixpkgs-unstable' } },
				'nixpkgs-go': { locked: { rev: oldRevision }, original: { rev: oldRevision }, flake: false },
			},
		}),
	};
	for (const [name, content] of Object.entries(files)) {
		mkdirSync(dirname(join(root, name)), { recursive: true });
		writeFileSync(join(root, name), content);
	}
	/** @type {string[][]} */
	const calls = [];
	const cachedOutputs = new Set([
		linuxOutputs(newRevision)[0],
		...(cachedRevision ? linuxOutputs(cachedRevision) : []),
	]);
	const run = (/** @type {string} */ command, /** @type {string[]} */ args) => {
		calls.push([command, ...args]);
		if (command === 'gh') {
			assert.equal(args[0], 'api');
			if (args[1] === 'repos/NixOS/nixpkgs/git/ref/heads/nixpkgs-unstable') return newRevision;
			assert.equal(args[1], 'repos/NixOS/nixpkgs/commits?sha=staging-next&per_page=100');
			return `${stagingHead}\t${stagingCached}\n${unrelatedCommit}\t${oldRevision}\n${stagingCached}\t${oldRevision}\n${oldRevision}`;
		}
		if (command === 'curl') {
			const url = args.at(-1);
			assert.ok(typeof url === 'string');
			assert.match(
				url,
				/^https:\/\/raw\.githubusercontent\.com\/NixOS\/nixpkgs\/[a-f0-9]{40}\/pkgs\/development\/compilers\/go\/1\.99\.nix$/,
			);
			if (missingFamily && url.includes(oldRevision)) return 'Not Found\n404';
			const matches = available && (currentMatches || !url.includes(oldRevision));
			return `version = "${matches ? '1.99.3' : '1.98.2'}";\n200`;
		}
		assert.equal(command, 'nix');
		if (args[0] === 'eval') {
			const revision = args.at(-1)?.match(/github:NixOS\/nixpkgs\/([a-f0-9]{40})/)?.[1];
			assert.ok(revision);
			const outputs = linuxOutputs(revision);
			return JSON.stringify({
				linuxOutputs: mismatch ? [outputs[0], null] : outputs,
				darwinVersion: darwinMismatch ? '1.99.2' : '1.99.3',
			});
		}
		if (args[0] === 'path-info') {
			return JSON.stringify(Object.fromEntries(args.slice(4).map(path => [path, cachedOutputs.has(path) ? {} : null])));
		}
		if (args[1] === 'lock') {
			const lock = JSON.parse(files['flake.lock']);
			const revision = wrongRevision ? unrelatedCommit : currentMatches ? oldRevision : cachedRevision;
			lock.nodes['nixpkgs-go'].locked.rev = revision;
			lock.nodes['nixpkgs-go'].original.rev = revision;
			if (packageSetChanged) lock.nodes.nixpkgs.locked.rev = newRevision;
			writeFileSync(join(root, 'flake.lock'), invalidLock ? '{partial' : JSON.stringify(lock));
			if (lockFails) throw new Error('flake lock fetch failed');
		}
		if (args[1] === 'check' && checkFails) throw new Error('flake validation failed');
		return '';
	};
	return { root, run, files, calls };
}

test('checks all three compiler versions and looks up only the Linux outputs', t => {
	const f = fixture(t);
	assert.equal(updateToolchain('go1.99.3', f), newRevision);
	for (const name of Object.keys(f.files).filter(name => name.endsWith('go.mod'))) {
		assert.match(readFileSync(join(f.root, name), 'utf8'), /go 1\.26\.0\n\ntoolchain go1\.99\.3/);
	}
	assert.match(readFileSync(join(f.root, 'distribution/docker/Dockerfile'), 'utf8'), /GOLANG_VER=1\.99\.3/);
	assert.equal(
		readFileSync(join(f.root, 'flake.nix'), 'utf8'),
		f.files['flake.nix'].replace(oldRevision, newRevision).replace('1.98.2', '1.99.3'),
	);
	const evals = f.calls.filter(call => call[0] === 'nix' && call[1] === 'eval');
	assert.equal(evals.length, 1);
	assert.match(evals[0].at(-1) ?? '', /\.go_1_99 or null/);
	assert.match(evals[0].at(-1) ?? '', /"x86_64-linux" "aarch64-linux"/);
	assert.ok(evals[0].at(-1)?.includes(`github:NixOS/nixpkgs/${oldPackageSet}").legacyPackages.aarch64-darwin`));
	assert.ok(evals[0].at(-1)?.includes('darwinPkgs.callPackage (src + "/pkgs/development/compilers/go/1.99.nix")'));
	assert.deepEqual(f.calls.find(call => call[1] === 'path-info'), [
		'nix',
		'path-info',
		'--json',
		'--store',
		'https://cache.nixos.org',
		...linuxOutputs(newRevision),
	]);
	const lock = JSON.parse(readFileSync(join(f.root, 'flake.lock'), 'utf8'));
	assert.equal(lock.nodes['nixpkgs-go'].locked.rev, newRevision);
	assert.deepEqual(lock.nodes.nixpkgs, JSON.parse(f.files['flake.lock']).nodes.nixpkgs);
	assert.deepEqual(f.calls.at(-1), ['nix', 'flake', 'check', '--all-systems', '--no-build', '--no-update-lock-file']);
});

test('finds a cached staging-next ancestor when the newer revisions lack a Linux output', t => {
	const f = fixture(t, { cachedRevision: stagingCached });
	assert.equal(updateToolchain('go1.99.3', f), stagingCached);
	const evals = f.calls.filter(call => call[0] === 'nix' && call[1] === 'eval');
	assert.deepEqual(
		evals.map(call => call.at(-1)?.match(/github:NixOS\/nixpkgs\/([a-f0-9]{40})/)?.[1]),
		[newRevision, stagingHead, stagingCached],
	);
	const cacheChecks = f.calls.filter(call => call[1] === 'path-info');
	assert.deepEqual(
		cacheChecks.map(call => call.slice(5)),
		[newRevision, stagingHead, stagingCached].map(linuxOutputs),
	);
});

for (
	const [name, options]
		of /** @type {[string, {available?: boolean, mismatch?: boolean, darwinMismatch?: boolean, cachedRevision?: string}][]} */ ([
			['unavailable target', { available: false }],
			['unavailable Linux compiler attribute or version', { mismatch: true }],
			['unavailable Darwin compiler version', { darwinMismatch: true }],
			['uncached Linux compiler', { cachedRevision: '' }],
		])
) {
	test(`${name} rejects without modifying files`, t => {
		const f = fixture(t, options);
		assert.throws(() => updateToolchain('go1.99.3', f), ToolchainUnavailableError);
		for (const [name, before] of Object.entries(f.files)) {
			assert.equal(readFileSync(join(f.root, name), 'utf8'), before);
		}
		assert.equal(f.calls.some(call => call[1] === 'flake'), false);
	});
}

test('a failed cache query propagates as a command failure', t => {
	const f = fixture(t);
	const failure = new Error('could not contact the Nix cache');
	const run = (/** @type {string} */ command, /** @type {string[]} */ args) => {
		if (command === 'nix' && args[0] === 'path-info') throw failure;
		return f.run(command, args);
	};
	assert.throws(() => updateToolchain('go1.99.3', { ...f, run }), error => error === failure);
	for (const [name, before] of Object.entries(f.files)) {
		assert.equal(readFileSync(join(f.root, name), 'utf8'), before);
	}
});

test('leaves an already synchronized toolchain untouched', t => {
	const f = fixture(t, { currentMatches: true });
	for (const name of Object.keys(f.files).filter(name => name !== 'flake.lock')) {
		f.files[name] = f.files[name].replace('1.98.2', '1.99.3');
		writeFileSync(join(f.root, name), f.files[name]);
	}
	assert.equal(updateToolchain('go1.99.3', { ...f, write: () => assert.fail('wrote synchronized file') }), oldRevision);
	assert.deepEqual(f.calls.map(call => call.slice(0, 2)), [['curl', '--silent'], ['nix', 'eval']]);
	for (const [name, before] of Object.entries(f.files)) assert.equal(readFileSync(join(f.root, name), 'utf8'), before);
});

test('Upkeep synchronizes Go and Docker while the pinned Nix compiler is still usable', t => {
	const f = fixture(t, { available: false });
	t.mock.method(console, 'log', () => {});
	assert.equal(updateToolchain('go1.99.3', { ...f, allowPendingNix: true }), undefined);
	for (const [name, before] of Object.entries(f.files)) {
		const expected = name.startsWith('flake.') ? before : before.replace('1.98.2', '1.99.3');
		assert.equal(readFileSync(join(f.root, name), 'utf8'), expected);
	}
	assert.equal(f.calls.some(call => call[1] === 'flake'), false);
});

for (
	const [name, options, message]
		of /** @type {[string, {checkFails?: boolean, lockFails?: boolean, invalidLock?: boolean, wrongRevision?: boolean, packageSetChanged?: boolean}, RegExp][]} */ ([
			['lock command failure', { lockFails: true }, /flake lock fetch failed/],
			['invalid lock JSON', { invalidLock: true }, /JSON|property name/],
			['unexpected locked revision', { wrongRevision: true }, /Nix locked an unexpected compiler revision/],
			['modified package set lock', { packageSetChanged: true }, /Nix changed the package-set lock/],
			['final flake validation failure', { checkFails: true }, /flake validation failed/],
		])
) {
	test(`${name} restores every original file`, t => {
		const f = fixture(t, options);
		f.files['distribution/docker/Dockerfile'] += '\r\n# Keep the contributor’s uncommitted notes.\r\n';
		writeFileSync(join(f.root, 'distribution/docker/Dockerfile'), f.files['distribution/docker/Dockerfile']);
		assert.throws(() => updateToolchain('go1.99.3', f), message);
		assert.ok(f.calls.some(call => call[0] === 'nix' && call[2] === 'lock'));
		for (const [path, before] of Object.entries(f.files)) {
			assert.deepEqual(readFileSync(join(f.root, path)), Buffer.from(before), `${path} was not restored`);
		}
	});
}

test('a partial replacement write restores all files', t => {
	const f = fixture(t);
	const write = (/** @type {string} */ path, /** @type {string} */ content) => {
		if (path === join(f.root, 'distribution/docker/Dockerfile') && content.includes('1.99.3')) {
			writeFileSync(path, 'partial write');
			throw new Error('replacement write failed');
		}
		writeFileSync(path, content);
	};
	assert.throws(() => updateToolchain('go1.99.3', { ...f, write }), /replacement write failed/);
	for (const [path, before] of Object.entries(f.files)) {
		assert.deepEqual(readFileSync(join(f.root, path)), Buffer.from(before));
	}
	assert.equal(f.calls.some(call => call[1] === 'flake'), false);
});

test('incomplete rollback identifies every failed restoration and keeps restoring other files', t => {
	const f = fixture(t, { checkFails: true });
	const write = (/** @type {string} */ path, /** @type {string} */ content) => {
		for (const name of ['distribution/docker/Dockerfile', 'flake.nix']) {
			if (path === join(f.root, name) && content === f.files[name]) throw new Error('write denied');
		}
		writeFileSync(path, content);
	};
	assert.throws(() => updateToolchain('go1.99.3', { ...f, write }), error => {
		assert.ok(error instanceof AggregateError);
		assert.match(error.message, /rollback was incomplete/);
		assert.equal(error.errors.length, 3);
		assert.equal(error.errors[0].message, 'flake validation failed');
		assert.match(error.errors[1].message, /Could not restore distribution\/docker\/Dockerfile: write denied/);
		assert.match(error.errors[2].message, /Could not restore flake.nix: write denied/);
		return true;
	});
	for (const name of ['go.mod', 'flake.lock']) {
		assert.deepEqual(readFileSync(join(f.root, name)), Buffer.from(f.files[name]));
	}
});

test('CLI failure reporting writes the original and all rollback errors to stderr', () => {
	const script = `
import { reportFailure } from ${JSON.stringify(import.meta.resolve('./update-go-toolchain.mjs'))};
reportFailure(new AggregateError([
  new Error('flake validation failed'),
  new Error('Could not restore distribution/docker/Dockerfile: write denied'),
  new Error('Could not restore flake.lock: resource busy'),
], 'Toolchain update failed and rollback was incomplete'));
`;
	const result = spawnSync(process.execPath, ['--input-type=module', '-e', script], { encoding: 'utf8' });
	assert.equal(result.status, 0, result.stderr);
	assert.equal(result.stdout, '');
	assert.equal(
		result.stderr.replaceAll('\r\n', '\n'),
		[
			'Toolchain update failed and rollback was incomplete',
			'flake validation failed',
			'Could not restore distribution/docker/Dockerfile: write denied',
			'Could not restore flake.lock: resource busy',
			'',
		].join('\n'),
	);
});

test('a family absent from the old pin can resolve from a new compiler commit', t => {
	const f = fixture(t, { missingFamily: true });
	assert.equal(updateToolchain('go1.99.3', f), newRevision);
});

test('invalid target rejects before external commands or file writes', t => {
	const f = fixture(t);
	assert.throws(() => updateToolchain('latest', f), /Invalid Go toolchain/);
	assert.deepEqual(f.calls, []);
});
