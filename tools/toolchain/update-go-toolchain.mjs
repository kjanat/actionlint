import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { isDeepStrictEqual } from 'node:util';

const linuxSystems = ['x86_64-linux', 'aarch64-linux'];
const nixpkgsRepo = 'NixOS/nixpkgs';
const cacheURL = 'https://cache.nixos.org';
const compilerPin =
	/^(?<prefix>[ \t]*inputs\.nixpkgs-go\s*=\s*\{\s*url\s*=\s*"github:NixOS\/nixpkgs\/)(?<revision>[a-f0-9]{40})(?<suffix>";)/m;

/** @typedef {(command: string, args: string[]) => string} Run */

/** @param {Run} run */
function* compilerCandidates(run) {
	yield run('gh', ['api', `repos/${nixpkgsRepo}/git/ref/heads/nixpkgs-unstable`, '--jq', '.object.sha']);

	// Walk the first parents to stay on staging-next when it merges another branch.
	const firstParents = new Map();
	let ref = 'staging-next';
	for (let remaining = 10; ref && remaining > 0; remaining--) {
		if (!firstParents.has(ref)) {
			const commits = run('gh', [
				'api',
				`repos/${nixpkgsRepo}/commits?sha=${ref}&per_page=100`,
				'--jq',
				'.[] | [.sha, .parents[0].sha] | @tsv',
			]);
			const rows = commits.split('\n').filter(Boolean).map(line => line.split('\t'));
			for (const [revision, parent] of rows) firstParents.set(revision, parent);
			if (ref === 'staging-next') ref = rows[0]?.[0];
			if (!ref || !firstParents.has(ref)) throw new Error('GitHub did not return the requested staging-next history');
		}
		yield ref;
		ref = firstParents.get(ref);
	}
}

/**
 * @param {string} revision
 * @param {string} expected
 * @param {string} attribute
 * @param {string} recipe
 * @param {Run} run
 * @returns {string[] | undefined}
 */
function compilerOutputs(revision, expected, attribute, recipe, run) {
	if (!/^[a-f0-9]{40}$/.test(revision)) throw new Error('Invalid nixpkgs commit ID');
	// Check the recipe before downloading and evaluating a full nixpkgs snapshot.
	const response = run('curl', [
		'--silent',
		'--show-error',
		'--location',
		'--max-time',
		'30',
		'--write-out',
		'\n%{http_code}',
		`https://raw.githubusercontent.com/${nixpkgsRepo}/${revision}/${recipe}`,
	]);
	const statusLine = response.lastIndexOf('\n');
	const status = response.slice(statusLine + 1);
	if (status === '404') return;
	if (status !== '200') throw new Error(`Could not read the Go recipe at nixpkgs ${revision} (HTTP ${status})`);
	if (response.slice(0, statusLine).match(/\bversion\s*=\s*"([^"]+)"\s*;/)?.[1] !== expected) return;

	// Import the same snapshot with the same system as goFor does on Linux.
	const outputs = JSON.parse(run('nix', [
		'eval',
		'--json',
		'--expr',
		`let
  src = (builtins.getFlake "github:${nixpkgsRepo}/${revision}").outPath;
  output = system:
    let go = (import src { inherit system; }).${attribute} or null;
    in if go != null && go.version == "${expected}" then go.outPath else null;
in map output [ ${linuxSystems.map(system => `"${system}"`).join(' ')} ]`,
	]));
	if (
		outputs.length === linuxSystems.length && outputs.every((/** @type {unknown} */ path) => typeof path === 'string')
	) {
		return outputs;
	}
}

/** @param {string[]} outputs @param {Run} run */
function availableInCache(outputs, run) {
	try {
		run('nix', ['path-info', '--store', cacheURL, ...outputs]);
		return true;
	} catch {
		return false;
	}
}

/**
 * @param {string} version
 * @param {{root?: string, run?: Run, write?: (path: string, content: string) => void}} options
 */
export function updateToolchain(version, { root = process.cwd(), run, write = writeFileSync } = {}) {
	const match = /^go(\d+)\.(\d+)\.(\d+)$/.exec(version);
	if (!match) throw new Error(`Invalid Go toolchain: ${version}`);
	const expected = version.slice(2);
	const attribute = `go_${match[1]}_${match[2]}`;
	const recipe = `pkgs/development/compilers/go/${match[1]}.${match[2]}.nix`;
	run ??= (command, args) => execFileSync(command, args, { cwd: root, encoding: 'utf8' }).trim();
	const read = (/** @type {string} */ name) => readFileSync(resolve(root, name), 'utf8');
	const originalLock = read('flake.lock');
	const lock = JSON.parse(originalLock);
	const current = read('flake.nix').match(compilerPin)?.groups?.revision;
	if (!current || current !== lock.nodes['nixpkgs-go']?.locked.rev) {
		throw new Error('Expected the same nixpkgs-go pin in flake.nix and flake.lock');
	}
	let revision = compilerOutputs(current, expected, attribute, recipe, run) ? current : undefined;
	if (!revision) {
		const seen = new Set([current]);
		for (const candidate of compilerCandidates(run)) {
			if (seen.has(candidate)) continue;
			seen.add(candidate);
			const outputs = compilerOutputs(candidate, expected, attribute, recipe, run);
			if (outputs && availableInCache(outputs, run)) {
				revision = candidate;
				break;
			}
		}
	}
	if (!revision) throw new Error(`${version} is not available on ${cacheURL} for both Linux systems yet`);

	// Validate every replacement before touching the repository.
	const replacements = (/** @type {[string, RegExp, string][]} */ ([
		['go.mod', /^toolchain go\d+\.\d+\.\d+$/m, `toolchain ${version}`],
		['distribution/docker/Dockerfile', /^ARG GOLANG_VER=\d+\.\d+\.\d+$/m, `ARG GOLANG_VER=${expected}`],
		['flake.nix', compilerPin, `$<prefix>${revision}$<suffix>`],
	])).map(([name, pattern, replacement]) => {
		const before = read(name);
		if (!pattern.test(before)) throw new Error(`Missing toolchain setting in ${name}`);
		return { name, before, after: before.replace(pattern, replacement) };
	}).filter(({ before, after }) => before !== after);
	if (!replacements.length) return revision;
	try {
		for (const { name, after } of replacements) write(resolve(root, name), after);
		run('nix', ['flake', 'lock']);
		const updated = JSON.parse(read('flake.lock'));
		if (updated.nodes['nixpkgs-go']?.locked.rev !== revision) {
			throw new Error('Nix locked an unexpected compiler revision');
		}
		if (!isDeepStrictEqual(updated.nodes.nixpkgs, lock.nodes.nixpkgs)) {
			throw new Error('Nix changed the package-set lock');
		}
		run('nix', ['flake', 'check', '--all-systems', '--no-build', '--no-update-lock-file']);
	} catch (error) {
		const failures = [error];
		for (const { name, before } of [...replacements, { name: 'flake.lock', before: originalLock }]) {
			try {
				write(resolve(root, name), before);
			} catch (restoreError) {
				const detail = restoreError instanceof Error ? restoreError.message : String(restoreError);
				failures.push(new Error(`Could not restore ${name}: ${detail}`));
			}
		}
		if (failures.length > 1) throw new AggregateError(failures, 'Toolchain update failed and rollback was incomplete');
		throw error;
	}
	return revision;
}

/** @param {unknown} error */
export function reportFailure(error) {
	console.error(error instanceof Error ? error.message : String(error));
	if (error instanceof AggregateError) {
		for (const cause of error.errors) reportFailure(cause);
	}
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
	try {
		updateToolchain(process.argv[2] ?? '');
	} catch (error) {
		reportFailure(error);
		process.exitCode = 1;
	}
}
