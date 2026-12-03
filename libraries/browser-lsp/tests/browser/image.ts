import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmod, mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

// The test image uses the guest BusyBox executable. It can be built on any
// architecture and exercised without a network connection or a Docker daemon.
export async function serviceImage(): Promise<Uint8Array> {
	const dir = await mkdtemp(join(tmpdir(), 'actionlint-oci-'));
	try {
		const root = join(dir, 'root'), layout = join(dir, 'layout');
		await mkdir(join(root, 'bin'), { recursive: true });
		await mkdir(join(layout, 'blobs/sha256'), { recursive: true });
		await writeFile(join(root, 'bin/sh'), '#!/run/actionlint/busybox sh\nexec /run/actionlint/busybox sh "$@"\n');
		await chmod(join(root, 'bin/sh'), 0o755);
		await writeFile(
			join(root, 'bin/respond'),
			`#!/bin/sh
printf 'HTTP/1.0 200 OK\\r\\nConnection: close\\r\\n\\r\\n'
exec /run/actionlint/busybox cat /workspace/message
`,
		);
		await chmod(join(root, 'bin/respond'), 0o755);
		const pack = (path: string, files: string[]) => execFileSync('tar', ['-cf', '-', '-C', path, ...files]);
		const blob = async (mediaType: string, b: Buffer) => {
			const hash = createHash('sha256').update(b).digest('hex');
			await writeFile(join(layout, 'blobs/sha256', hash), b);
			return { mediaType, digest: `sha256:${hash}`, size: b.length };
		};
		const bytes = (v: unknown) => Buffer.from(JSON.stringify(v));
		const layer = await blob('application/vnd.oci.image.layer.v1.tar', pack(root, ['bin']));
		const config = await blob(
			'application/vnd.oci.image.config.v1+json',
			bytes({
				os: 'linux',
				architecture: 'arm64',
				rootfs: { type: 'layers', diff_ids: [layer.digest] },
				config: { Cmd: ['/run/actionlint/busybox', 'nc', '-lk', '-p', '8080', '-e', '/bin/respond'] },
			}),
		);
		const manifest = await blob(
			'application/vnd.oci.image.manifest.v1+json',
			bytes({ schemaVersion: 2, config, layers: [layer] }),
		);
		await writeFile(join(layout, 'oci-layout'), bytes({ imageLayoutVersion: '1.0.0' }));
		await writeFile(join(layout, 'index.json'), bytes({ schemaVersion: 2, manifests: [manifest] }));
		return pack(layout, ['oci-layout', 'index.json', 'blobs']);
	} finally {
		await rm(dir, { recursive: true, force: true });
	}
}
