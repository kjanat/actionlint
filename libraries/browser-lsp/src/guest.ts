import { createKernel } from 'unkernel/web';

export interface StepCommand {
	Script: string;
	Shell: string;
	Directory: string;
	Env: Record<string, string>;
	TimeoutMillis: number;
}

export async function openGuest(signal: AbortSignal, files: Record<string, string>) {
	const vm = await createKernel({ memoryMiB: 128, signal });
	const exec = (file: string, args: string[], input?: string) =>
		vm.exec(file, args, { signal, maxBuffer: 1024 * 1024, input });
	const checked = async (file: string, args: string[], input?: string) => {
		const r = await exec(file, args, input);
		if (r.exitCode !== 0) throw new Error(r.stderr || `Guest ${file} exited ${r.exitCode}`);
		return r.stdout;
	};
	let sequence = 0;
	try {
		await checked('/bin/mkdir', ['-p', '/workspace', '/tmp/actionlint']);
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
		async exec(cmd: StepCommand, cancellation: AbortSignal) {
			const stepSignal = AbortSignal.any([
				signal,
				cancellation,
				...(cmd.TimeoutMillis > 0 ? [AbortSignal.timeout(cmd.TimeoutMillis)] : []),
			]);
			const prefix = `/tmp/actionlint/${++sequence}`;
			const [script, env, output] = [`${prefix}.sh`, `${prefix}.env`, `${prefix}.out`];
			await checked(
				'/bin/sh',
				['-ec', 'cat > "$1" && : > "$2" && : > "$3"', 'prepare', script, env, output],
				cmd.Script,
			);
			const res = await vm.exec(
				cmd.Shell,
				cmd.Shell === 'bash' ? ['--noprofile', '--norc', '-eo', 'pipefail', script] : ['-e', script],
				{
					cwd: cmd.Directory,
					env: { ...cmd.Env, GITHUB_ENV: env, GITHUB_OUTPUT: output, GITHUB_WORKSPACE: '/workspace' },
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
			});
		},
	};
}
