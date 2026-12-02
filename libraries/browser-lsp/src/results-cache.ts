interface CacheRequest {
	scope: string;
	id: string;
	entry: { Key: string; Version: string; Created: string };
}

let database: Promise<IDBDatabase> | undefined;

export function withAbort<T>(work: Promise<T>, signal: AbortSignal): Promise<T> {
	return new Promise<T>((resolve, reject) => {
		const abort = () => reject(signal.reason);
		if (signal.aborted) abort();
		else signal.addEventListener('abort', abort, { once: true });
		work.then(resolve, reject).finally(() => signal.removeEventListener('abort', abort));
	});
}

function openDatabase(): Promise<IDBDatabase> {
	const opening = new Promise<IDBDatabase>((resolve, reject) => {
		const open = indexedDB.open('actionlint-workflow-caches', 1);
		open.onupgradeneeded = () => {
			open.result.createObjectStore('entries').createIndex('scope', 'scope');
			open.result.createObjectStore('blobs');
		};
		const clear = () => {
			if (database === opening) database = undefined;
		};
		open.onsuccess = () => {
			const db = open.result;
			db.onclose = clear;
			db.onversionchange = () => {
				db.close();
				clear();
			};
			resolve(db);
		};
		open.onerror = () => {
			clear();
			reject(open.error);
		};
	});
	return opening;
}

export async function cacheRequest(method: string, params: string, signal: AbortSignal, data?: Uint8Array) {
	const { scope, id, entry } = JSON.parse(params) as CacheRequest;
	database ??= openDatabase();
	const db = await withAbort(database, signal);
	signal.throwIfAborted();
	return new Promise<unknown>((resolve, reject) => {
		const save = method === 'actionlint/cacheSave';
		const tx = db.transaction(['entries', 'blobs'], save ? 'readwrite' : 'readonly');
		const entries = tx.objectStore('entries');
		const blobs = tx.objectStore('blobs');
		let result: unknown;
		const abort = () => {
			try {
				tx.abort();
			} catch { /* A finished transaction has a queued completion event. */ }
		};
		signal.addEventListener('abort', abort, { once: true });
		tx.oncomplete = () => {
			signal.removeEventListener('abort', abort);
			resolve(result);
		};
		tx.onabort = () => {
			signal.removeEventListener('abort', abort);
			reject(tx.error ?? signal.reason ?? new Error('Local cache transaction aborted'));
		};
		if (method === 'actionlint/cacheEntries') {
			const read = entries.index('scope').getAll(scope);
			read.onsuccess = () => {
				result = JSON.stringify((read.result as { entry: CacheRequest['entry'] }[]).map(row => row.entry));
			};
		} else if (save) {
			const check = entries.getKey([scope, id]);
			check.onsuccess = () => {
				result = check.result === undefined;
				if (result) {
					entries.add({ scope, entry }, [scope, id]);
					blobs.add(data, [scope, id]);
				}
			};
		} else {
			const read = blobs.get([scope, id]);
			read.onsuccess = () => {
				result = read.result;
			};
		}
	});
}

// Shared across workspaces, since each tree is public and addressed by its Git commit.
export async function actionRequest(method: string, params: string, data?: Uint8Array) {
	const key = JSON.parse(params) as string;
	const cache = await caches.open('actionlint-github-actions-v1');
	const request = new URL(`./.cached-action/${encodeURIComponent(key)}`, globalThis.location.href);
	if (method === 'actionlint/actionLoad') {
		const res = await cache.match(request);
		return res ? new Uint8Array(await res.arrayBuffer()) : null;
	}
	if (!data) throw new Error('Missing public action bytes');
	await cache.put(request, new Response(Uint8Array.from(data)));
	return null;
}
