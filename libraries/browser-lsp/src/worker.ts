import './wasm_exec.js';

import {
	BrowserMessageReader,
	BrowserMessageWriter,
	type CancellationToken,
	CancellationTokenSource,
	createMessageConnection,
	Message,
	ResponseError,
} from 'vscode-jsonrpc/browser';

import type { openGuest, StepCommand } from '#guest';
import { actionRequest, cacheRequest, withAbort } from '#results-cache';

type Guest = Awaited<ReturnType<typeof openGuest>>;
interface RunningJob {
	controller: AbortController;
	files: Record<string, string>;
	images: Record<string, Uint8Array>;
	guests: Map<string, Promise<Guest>>;
	artifacts: string[];
}
let job: RunningJob | undefined;
const stoppingGuests = new Set<ReturnType<Guest['stop']>>();
const artifactURLs: string[] = [];

declare const self: DedicatedWorkerGlobalScope;
declare class Go {
	importObject: WebAssembly.Imports;
	run(instance: WebAssembly.Instance): Promise<void>;
}

declare global {
	var actionlintGuestAssets: Record<string, string>;
	var actionlintReceiveMessage: ((text: string) => boolean) | undefined;
	var actionlintHostRequest: (id: string, method: string, params: string, data?: Uint8Array) => Promise<unknown>;
	var actionlintCancelHostRequest: (id: string) => void;
	var actionlintSendMessage: (text: string) => void;
	var actionlintReady: () => void;
	var actionlintServerError: (message: string) => void;
}

globalThis.actionlintGuestAssets = Object.fromEntries(
	['debian.erofs', 'crun-arm64', 'node12.tgz', 'node16.tgz', 'node20.tgz', 'node24.tgz'].map(
		name => [name, new URL(name, self.location.href).href],
	),
);
const connection = createMessageConnection(new BrowserMessageReader(self), new BrowserMessageWriter(self));
const requests = new Map<number, { resolve(value: unknown): void; reject(error: Error): void }>();
const hostRequests = new Map<string, CancellationTokenSource>();
let sequence = 0;
const ready = Promise.withResolvers<{ ok: true } | { ok: false; error: Error }>();

function isMessage(value: unknown): value is Message {
	return typeof value === 'object' && value !== null && 'jsonrpc' in value && value.jsonrpc === '2.0';
}

function send(method: string, params: unknown, id?: number): void {
	const message = { jsonrpc: '2.0', method, params, ...(id === undefined ? {} : { id }) };
	if (!globalThis.actionlintReceiveMessage?.(JSON.stringify(message))) {
		throw new Error('The language server input queue is unavailable');
	}
}

globalThis.actionlintReady = () => ready.resolve({ ok: true });
globalThis.actionlintServerError = message => {
	for (const pending of requests.values()) pending.reject(new Error(message));
	requests.clear();
	void connection.sendNotification('window/logMessage', { type: 1, message });
};
globalThis.actionlintSendMessage = text => {
	const message: unknown = JSON.parse(text);
	if (!isMessage(message)) {
		throw new Error('The language server emitted an invalid JSON-RPC message');
	}
	if (Message.isResponse(message) && typeof message.id === 'number') {
		const request = requests.get(message.id);
		requests.delete(message.id);
		if (message.error) {
			request?.reject(new ResponseError(message.error.code, message.error.message, message.error.data));
		} else request?.resolve(message.result);
	} else if (Message.isNotification(message)) {
		void connection.sendNotification(message.method, message.params);
	}
};
globalThis.actionlintHostRequest = async (id, method, params, data) => {
	const cancellation = new CancellationTokenSource();
	hostRequests.set(id, cancellation);
	const abort = new AbortController();
	cancellation.token.onCancellationRequested(() => abort.abort());
	try {
		if (method === 'actionlint/actionLoad' || method === 'actionlint/actionSave') {
			return await withAbort(actionRequest(method, params, data), abort.signal);
		}
		if (method === 'actionlint/publishArtifact') {
			if (!data || !job) throw new Error('Missing active artifact');
			job.controller.signal.throwIfAborted();
			const type = JSON.parse(params) as string;
			const url = URL.createObjectURL(new Blob([Uint8Array.from(data)], { type }));
			job.artifacts.push(url);
			return url;
		}
		if (['actionlint/cacheEntries', 'actionlint/cacheLoad', 'actionlint/cacheSave'].includes(method)) {
			return await cacheRequest(method, params, abort.signal, data);
		}
		if (method === 'actionlint/localImage') {
			const ref = JSON.parse(params) as string;
			return job && Object.hasOwn(job.images, ref) ? job.images[ref] : null;
		}
		if (
			[
				'actionlint/execStep',
				'actionlint/putFile',
				'actionlint/getFile',
				'actionlint/putRuntime',
				'actionlint/endGuest',
			].includes(method)
		) {
			const active = job;
			if (!active) throw new Error('No active workflow run');
			const req = JSON.parse(params) as StepCommand & { Name: string; Integrity: string; Asset: string; Size: number };
			let pending = active.guests.get(req.Session);
			if (method === 'actionlint/endGuest') {
				active.guests.delete(req.Session);
				if (pending) {
					const stopping = pending.then(guest => guest.stop());
					stoppingGuests.add(stopping);
					const done = stopping.finally(() => stoppingGuests.delete(stopping));
					await withAbort(done, abort.signal);
				}
				return null;
			}
			if (!pending) {
				pending = import('#guest').then(({ openGuest }) =>
					openGuest(active.controller.signal, active.files, req.Rich || method !== 'actionlint/execStep')
				);
				active.guests.set(req.Session, pending);
			}
			const guest = await pending;
			if (method === 'actionlint/putRuntime') {
				const uri = globalThis.actionlintGuestAssets[req.Asset];
				if (!uri) throw new Error(`Unknown runtime ${req.Asset}`);
				await guest.putRuntime(req.Name, req.Asset, uri, req.Integrity, abort.signal);
				return null;
			}
			if (method === 'actionlint/getFile') return await guest.get(req.Name, req.Size, abort.signal);
			if (method === 'actionlint/putFile') {
				if (!data) throw new Error('Missing guest artifact');
				await guest.put(req.Name, data);
				return null;
			}
			return await guest.exec(req, abort.signal);
		}
		const cancelled = new Promise<never>((_resolve, reject) => {
			cancellation.token.onCancellationRequested(() => reject(new Error('Host request cancelled')));
		});
		const parameters: unknown = JSON.parse(params);
		return await Promise.race([connection.sendRequest(method, parameters, cancellation.token), cancelled]);
	} finally {
		hostRequests.delete(id);
		cancellation.dispose();
	}
};
globalThis.actionlintCancelHostRequest = id => hostRequests.get(id)?.cancel();

connection.onRequest(async (method: string, params: unknown, cancellation: CancellationToken) => {
	const startup = await ready.promise;
	if (!startup.ok) throw startup.error;
	let active: RunningJob | undefined;
	if (method === 'actionlint/runJob') {
		if (job) throw new Error('A workflow is already running in this worker');
		for (const url of artifactURLs.splice(0)) URL.revokeObjectURL(url);
		const { files = {}, images = {}, ...request } = params as {
			files?: Record<string, string>;
			images?: Record<string, Uint8Array>;
		};
		params = request;
		active = { controller: new AbortController(), files, images, guests: new Map(), artifacts: [] };
		job = active;
	}
	const id = ++sequence;
	const reply = new Promise<unknown>((resolve, reject) => requests.set(id, { resolve, reject }));
	const cancel = () => {
		active?.controller.abort();
		send('$/cancelRequest', { id });
	};
	const listener = cancellation.onCancellationRequested(cancel);
	const timer = active ? setTimeout(cancel, 300000) : undefined;
	try {
		send(method, params, id);
		const result = await reply;
		if (active) {
			active.controller.signal.throwIfAborted();
			artifactURLs.push(...active.artifacts.splice(0));
		}
		return result;
	} finally {
		listener.dispose();
		clearTimeout(timer);
		if (active) {
			active.controller.abort();
			for (const url of active.artifacts) URL.revokeObjectURL(url);
			try {
				await Promise.allSettled([...active.guests.values()].map(async g => (await g).stop()));
			} catch { /* Boot errors already reach the request. */ }
			job = undefined;
		}
		requests.delete(id);
	}
});
connection.onNotification(async (method: string, params: unknown) => {
	const startup = await ready.promise;
	if (!startup.ok) return;
	send(method, params);
});
connection.listen();

void (async () => {
	const go = new Go();
	const response = await fetch(new URL('./server.wasm', import.meta.url));
	if (!response.ok) throw new Error(`Could not load actionlint WebAssembly: HTTP ${response.status}`);
	const bytes = await response.arrayBuffer();
	const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
	await go.run(instance);
	connection.dispose();
})().catch((error: unknown) => {
	const failure = error instanceof Error ? error : new Error(String(error));
	ready.resolve({ ok: false, error: failure });
	globalThis.actionlintServerError(failure.message);
});
