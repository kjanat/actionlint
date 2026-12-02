import { createKernel } from 'unkernel/web';

export interface StepCommand {
	Session: string;
	Rich: boolean;
	Script: string;
	Shell: string;
	Directory: string;
	Env: Record<string, string>;
	TimeoutMillis: number;
}

export async function openGuest(signal: AbortSignal, files: Record<string, string>, rich = false) {
	const vm = await createKernel({
		memoryMiB: rich ? 384 : 128,
		worker: rich,
		signal,
		...(rich
			? {
				disks: [{
					kind: 'data',
					template: 'bundled',
					mode: 'snapshot',
					name: 'actionlint-job',
					snapshotLimit: 1024 * 1024 * 1024,
				}],
			}
			: {}),
	});
	const exec = (file: string, args: string[], input?: string) =>
		vm.exec(file, args, { signal, maxBuffer: 1024 * 1024, input });
	const checked = async (file: string, args: string[], input?: string) => {
		const r = await exec(file, args, input);
		if (r.exitCode !== 0) throw new Error(r.stderr || `Guest ${file} exited ${r.exitCode}`);
		return r.stdout;
	};
	let sequence = 0;
	try {
		await checked('/bin/mkdir', ['-p', '/workspace', '/run/actionlint-files']);
		if (rich) {
			await checked('/bin/sh', [
				'-ec',
				'mkdir -p /data /opt/actionlint; mountpoint -q /data || mount -t ext4 /dev/wda /data; mkdir -p /data/runtime; mount --bind /data/runtime /opt/actionlint',
			]);
		}
		for (const [path, contents] of Object.entries(files)) {
			if (
				path.split('/').some(part => !part || part === '.' || part === '..') || path.includes('\\')
				|| path.includes('\0')
			) throw new Error('Invalid workspace path');
			const target = `/workspace/${path}`;
			await checked('/bin/mkdir', ['-p', target.slice(0, target.lastIndexOf('/'))]);
			await checked('/bin/sh', ['-ec', 'cat > "$1"', 'write', target], contents);
		}
	} catch (error) {
		await vm.stop();
		throw error;
	}
	return {
		stop: () => vm.stop(),
		async get(name: string, size: number, cancellation: AbortSignal) {
			const child = await vm.spawn('/bin/busybox', ['head', '-c', String(size), name], { pty: false });
			const bytes = new Uint8Array(size);
			let offset = 0;
			const stream = child.stdout.pipeTo(
				new WritableStream<Uint8Array>({
					write(chunk) {
						bytes.set(chunk, offset);
						offset += chunk.byteLength;
					},
				}),
				{ signal: AbortSignal.any([signal, cancellation]) },
			);
			const [, err, status] = await Promise.all([stream, new Response(child.stderr).text(), child.ended]);
			if (status.type !== 'exit' || status.code !== 0 || offset !== size) {
				throw new Error(err || 'Incomplete guest file transfer');
			}
			return bytes;
		},
		async put(name: string, bytes: Uint8Array) {
			await checked('/bin/mkdir', ['-p', name.slice(0, name.lastIndexOf('/'))]);
			const child = await vm.spawn('/bin/sh', ['-ec', 'cat > "$1"', 'stage', name], { pty: false });
			const done = Promise.all([new Response(child.stderr).text(), child.ended]);
			// A remote kernel may clone each chunk, including its backing buffer.
			let offset = 0;
			const input = new ReadableStream<Uint8Array>({
				pull(controller) {
					if (offset === bytes.length) {
						controller.close();
						return;
					}
					const chunk = bytes.slice(offset, offset + 65536);
					offset += chunk.length;
					controller.enqueue(chunk);
				},
			});
			await input.pipeTo(child.stdin, { signal });
			const [err, status] = await done;
			if (status.type !== 'exit' || status.code !== 0) throw new Error(err || 'Guest file transfer failed');
		},
		async putRuntime(name: string, asset: string, uri: string, integrity: string, cancellation: AbortSignal) {
			const transferSignal = AbortSignal.any([signal, cancellation]);
			const response = await fetch(uri, { signal: transferSignal, integrity });
			if (!response.ok || !response.body) throw new Error(`Cannot read guest asset ${asset}`);
			await checked('/bin/mkdir', ['-p', name.slice(0, name.lastIndexOf('/'))]);
			const tgz = asset.endsWith('.tgz');
			const input = tgz ? response.body.pipeThrough(new DecompressionStream('gzip')) : response.body;
			const child = await vm.spawn('/bin/sh', [
				'-ec',
				tgz ? 'tar -xOf - package/bin/node > "$1"; chmod 755 "$1"' : 'cat > "$1"',
				'stage',
				name,
			], { pty: false });
			const done = Promise.all([new Response(child.stderr).text(), child.ended]);
			await input.pipeTo(child.stdin, { signal: transferSignal });
			const [err, status] = await done;
			if (status.type !== 'exit' || status.code !== 0) throw new Error(err || 'Guest runtime transfer failed');
		},
		async exec(cmd: StepCommand, cancellation: AbortSignal) {
			const stepSignal = AbortSignal.any([
				signal,
				cancellation,
				...(cmd.TimeoutMillis > 0 ? [AbortSignal.timeout(cmd.TimeoutMillis)] : []),
			]);
			const prefix = `/run/actionlint-files/${++sequence}`;
			const [script, env, output, state, path] = [
				`${prefix}.sh`,
				`${prefix}.env`,
				`${prefix}.out`,
				`${prefix}.state`,
				`${prefix}.path`,
			];
			await checked(
				'/bin/sh',
				[
					'-ec',
					'cat > "$1" && : > "$2" && : > "$3" && : > "$4" && : > "$5"',
					'prepare',
					script,
					env,
					output,
					state,
					path,
				],
				cmd.Script,
			);
			const res = await vm.exec(
				cmd.Shell,
				cmd.Shell === 'bash' ? ['--noprofile', '--norc', '-eo', 'pipefail', script] : ['-e', script],
				{
					cwd: cmd.Directory,
					env: {
						...cmd.Env,
						GITHUB_ENV: env,
						GITHUB_OUTPUT: output,
						GITHUB_STATE: state,
						GITHUB_PATH: path,
						GITHUB_WORKSPACE: '/workspace',
					},
					maxBuffer: 1024 * 1024,
					signal: stepSignal,
				},
			);
			if (res.exitCode === null) throw new Error(`Guest shell was killed by signal ${res.signal}`);
			return JSON.stringify({
				Code: res.exitCode,
				Stdout: res.stdout,
				Stderr: res.stderr,
				Environment: await checked('/bin/cat', [env]),
				Outputs: await checked('/bin/cat', [output]),
				State: await checked('/bin/cat', [state]),
				Path: await checked('/bin/cat', [path]),
			});
		},
	};
}
