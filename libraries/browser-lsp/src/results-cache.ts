interface CacheRequest {
	scope: string;
	id: string;
	entry: { Key: string; Version: string; Created: string };
}

let database: Promise<IDBDatabase> | undefined;

export async function cacheRequest(method: string, params: string, data?: Uint8Array) {
	const { scope, id, entry } = JSON.parse(params) as CacheRequest;
	database ??= new Promise<IDBDatabase>((resolve, reject) => {
		const open = indexedDB.open('actionlint-workflow-caches', 1);
		open.onupgradeneeded = () => {
			open.result.createObjectStore('entries').createIndex('scope', 'scope');
			open.result.createObjectStore('blobs');
		};
		open.onsuccess = () => resolve(open.result);
		open.onerror = () => {
			database = undefined;
			reject(open.error);
		};
	});
	const db = await database;
	return new Promise<unknown>((resolve, reject) => {
		const save = method === 'actionlint/cacheSave';
		const tx = db.transaction(['entries', 'blobs'], save ? 'readwrite' : 'readonly');
		const entries = tx.objectStore('entries');
		const blobs = tx.objectStore('blobs');
		let result: unknown;
		tx.oncomplete = () => resolve(result);
		tx.onabort = () => reject(tx.error ?? new Error('Local cache transaction aborted'));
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
