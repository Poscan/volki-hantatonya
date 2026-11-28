/* Cache only tiles requested by a visible map. OSMF prohibits startup prefetch. */
const cacheName = 'surgut-visible-osm-v1';
const expiresHeader = 'X-Surgut-Tile-Expires';
const maxTiles = 256;
let writes = 0;

self.addEventListener('install', (event) => event.waitUntil(self.skipWaiting()));
self.addEventListener('activate', (event) => event.waitUntil(self.clients.claim()));

self.addEventListener('fetch', (event) => {
	const { request } = event;
	if (request.method !== 'GET' || request.destination !== 'image' || request.mode !== 'cors' ||
		!/^https:\/\/tile\.openstreetmap\.org\/\d+\/\d+\/\d+\.png$/.test(request.url)) return;

	event.respondWith(visibleTile(event));
});

function expiration(response) {
	const control = response.headers.get('Cache-Control') ?? '';
	if (response.status !== 200 || !response.headers.get('Content-Type')?.startsWith('image/') ||
		/(?:^|,)\s*(?:no-cache|no-store)(?:\s*(?:,|=|$))/i.test(control)) return NaN;

	const expires = Date.parse(response.headers.get('Expires'));
	const maxAge = control.match(/(?:^|,)\s*max-age\s*=\s*"?(\d+)"?/i);
	const sentAt = Date.parse(response.headers.get('Date'));
	if (!maxAge) return expires;

	const seconds = Number(maxAge[1]);
	if (!seconds) return NaN;
	// Cross-origin responses may omit Date. Only add our cache when an absolute
	// deadline is readable; otherwise rely on the browser's native max-age handling.
	const deadlines = [expires, sentAt + seconds * 1000].filter(Number.isFinite);
	return deadlines.length ? Math.min(...deadlines, Date.now() + seconds * 1000) : NaN;
}

async function remember(cache, request, response, until) {
	const headers = new Headers({
		'Content-Type': response.headers.get('Content-Type'),
		'Expires': new Date(until).toUTCString(),
		[expiresHeader]: String(until),
	});
	await cache.put(request, new Response(response.body, { headers }));
	if (++writes % 16 !== 0) return;

	const requests = await cache.keys();
	await Promise.all(requests.slice(0, Math.max(0, requests.length - maxTiles)).map((old) => cache.delete(old)));
}

async function visibleTile(event) {
	const { request } = event;
	let cache;
	try {
		cache = await caches.open(cacheName);
		if (request.cache === 'default' || request.cache === 'force-cache') {
			const cached = await cache.match(request);
			if (cached && Number(cached.headers.get(expiresHeader)) > Date.now()) return cached;
			if (cached) await cache.delete(request);
		}
	} catch {
		// Storage may be unavailable. The browser's network cache still works.
	}

	const response = await fetch(request);
	const until = expiration(response);
	if (cache && until > Date.now()) {
		event.waitUntil(remember(cache, request, response.clone(), until).catch(() => undefined));
	}
	return response;
}
