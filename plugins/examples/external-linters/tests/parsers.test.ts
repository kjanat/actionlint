import assert from 'node:assert/strict';

import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { delimiter, join, resolve } from 'node:path';

import { test } from 'bun:test';
import { imageReferences } from '@kjanat-actionlint/plugin-sdk/images';
import { parseSarif } from '@kjanat-actionlint/plugin-sdk/sarif';

import actup, { parseActupSarif } from '../actup/actionlint.plugin.ts';
import grant, { parseGrantJSON } from '../grant/actionlint.plugin.ts';
import grype from '../grype/actionlint.plugin.ts';
import { parsePoutineSarif } from '../poutine/actionlint.plugin.ts';
import syft, { validateSyftSBOM } from '../syft/actionlint.plugin.ts';
import { parseYamllint } from '../yamllint/actionlint.plugin.ts';
import { parseZizmorSarif } from '../zizmor/actionlint.plugin.ts';

const root = resolve(import.meta.dirname, '..');

test('Poutine 1.1.6 line-only SARIF highlights the captured source line', async () => {
	const output = await readFile(join(root, 'testdata/poutine-1.1.6.sarif.json'), 'utf8');
	const source = await readFile(join(root, 'testdata/poutine-workflow.yml'), 'utf8');
	const findings = parsePoutineSarif(output, 'workflow.yml', '.', '.github/workflows/workflow.yml', source);
	assert.equal(findings.length, 1);
	assert.equal(findings[0]?.code, 'injection');
	assert.deepEqual(findings[0]?.location, { row: 11, column: 1 });
	assert.deepEqual(findings[0]?.end_location, { row: 11, column: 59 });
});

test('actup 0.1.0 SARIF maps outdated and failed checks to the staged workflow', async () => {
	const output = await readFile(join(root, 'testdata/actup-0.1.0.sarif.json'), 'utf8');
	const source = await readFile(join(root, 'testdata/actup-workflow.yml'), 'utf8');
	const findings = parseActupSarif(output, 'workflow.yml', '/staged', '.github/workflows/captured.yml', source);
	assert.deepEqual(
		findings.map(({ code, severity, location, end_location, filename }) => ({
			code,
			severity,
			location,
			end_location,
			filename,
		})),
		[
			{
				code: 'actup/error',
				severity: 'info',
				location: { row: 6, column: 15 },
				end_location: { row: 6, column: 34 },
				filename: 'workflow.yml',
			},
			{
				code: 'actup/outdated',
				severity: 'warning',
				location: { row: 8, column: 15 },
				end_location: { row: 8, column: 31 },
				filename: 'workflow.yml',
			},
		],
	);
	assert.throws(
		() => parseActupSarif(output, 'workflow.yml', '/staged', '.github/workflows/other.yml', source),
		/outside the captured document/u,
	);
});

test('actup provider stages the captured workflow and accepts the recorded exit status 3', async () => {
	const fixture = join(root, 'testdata/actup-0.1.0.sarif.json');
	const source = await readFile(join(root, 'testdata/actup-workflow.yml'), 'utf8');
	const bin = await mkdtemp(join(tmpdir(), 'actionlint-actup-test-'));
	const path = process.env.PATH;
	try {
		await writeFile(
			join(bin, 'actup'),
			[
				'#!/bin/sh',
				'[ "$*" = "check --format sarif .github/workflows/captured.yml" ] || exit 2',
				'[ -f .github/workflows/captured.yml ] || exit 2',
				`cat '${fixture}'`,
				'exit 3',
				'',
			].join('\n'),
			{ mode: 0o755 },
		);
		process.env.PATH = `${bin}${delimiter}${path ?? ''}`;
		const findings = await actup.check({ filename: 'workflow.yml', kind: 'workflow', source });
		assert.deepEqual(findings.map(({ code, location }) => ({ code, location })), [
			{ code: 'actup/error', location: { row: 6, column: 15 } },
			{ code: 'actup/outdated', location: { row: 8, column: 15 } },
		]);
	} finally {
		process.env.PATH = path;
		await rm(bin, { recursive: true, force: true });
	}
});

test('yamllint parser handles captured 1.38.0 parsable output', async () => {
	const output = await readFile(join(root, 'testdata/yamllint.parsable.txt'), 'utf8');
	const findings = parseYamllint(output, '.github/workflows/test.yml');
	assert.deepEqual(findings.map(({ code, severity, location }) => ({ code, severity, location })), [
		{ code: 'document-start', severity: 'warning', location: { row: 1, column: 1 } },
		{ code: 'truthy', severity: 'warning', location: { row: 2, column: 1 } },
	]);
	assert.throws(() => parseYamllint('unexpected scanner output\n', 'workflow.yml'), /unrecognized output/u);
});

test('zizmor parser maps captured SARIF findings to the supplied document', async () => {
	const output = await readFile(join(root, 'testdata/zizmor.sarif.json'), 'utf8');
	const source = await readFile(join(root, 'testdata/workflow.yml'), 'utf8');
	const findings = parseZizmorSarif(output, '.github/workflows/test.yml', source);
	assert.ok(findings.some((finding) => finding.code === 'zizmor/unpinned-uses'));
	assert.ok(findings.every((finding) => finding.filename === '.github/workflows/test.yml'));
	assert.throws(
		() => parseZizmorSarif(output.replaceAll('<stdin>', 'other.yml'), 'workflow.yml', source),
		/outside the captured document/u,
	);
});

test('Runner Guard 3.1.5 SARIF without columns maps to captured workflow lines', async () => {
	const output = await readFile(join(root, 'testdata/runner-guard.sarif.json'), 'utf8');
	const findings = parseSarif(
		output,
		'.github/workflows/test.yml',
		(uri) => uri.toLowerCase().endsWith('\\.github\\workflows\\captured.yml'),
	);
	assert.deepEqual(findings.map(({ code, severity, location }) => ({ code, severity, location })), [
		{ code: 'RGS-001', severity: 'error', location: { row: 9, column: 1 } },
		{ code: 'RGS-002', severity: 'error', location: { row: 12, column: 1 } },
	]);
});

test('Syft 1.55.0 emits a structured SBOM artifact', async () => {
	const output = await readFile(join(root, 'testdata/syft.sbom.json'), 'utf8');
	assert.doesNotThrow(() => validateSyftSBOM(output));
	assert.throws(() => validateSyftSBOM('{"artifacts":[]}'), /complete Syft JSON SBOM/u);
});

for (const provider of [syft, grype, grant]) {
	test(`${provider.name} rejects aliased Docker steps instead of reporting success`, async () => {
		await assert.rejects(
			() =>
				provider.check({
					filename: 'workflow.yml',
					kind: 'workflow',
					source: 'env:\n  IMAGE: &image docker://alpine:3\njobs:\n  scan:\n    steps:\n      - uses: *image\n',
				}),
			/jobs\.scan\.steps\[0\]\.uses uses a YAML alias/u,
		);
	});
}

test('Grant 0.6.8 JSON maps denied package findings to the captured image scalar', async () => {
	const output = await readFile(join(root, 'testdata/grant.json'), 'utf8');
	const imageSource = 'jobs:\n  scan:\n    container: ghcr.io/example/app:1\n';
	const image = imageReferences(imageSource, 'workflow')[0];
	if (image === undefined) throw new Error('fixture did not contain an image');
	assert.deepEqual(parseGrantJSON(output, '.github/workflows/test.yml', image), [
		{
			filename: '.github/workflows/test.yml',
			code: 'grant/license-policy',
			message: 'Grant denied sample-denied-package@1.2.3 in ghcr.io/example/app:1: denied licenses: GPL-3.0-only',
			severity: 'error',
			location: { row: 3, column: 16 },
			end_location: { row: 3, column: 37 },
		},
	]);
	assert.throws(
		() =>
			parseGrantJSON(
				output.replace('"status": "noncompliant"', '"status": "error"'),
				'.github/workflows/test.yml',
				image,
			),
		/could not evaluate/u,
	);
});
