// Arribo shell versions stay isolated until the user accepts an update.
const CACHE_NAME = 'arribo-mataro-cache-v193';
const DATA_CACHE = `${CACHE_NAME}-data`;
const VERSION = '9.4.193';
const STATIC_SHELL_ASSETS = [
  '/index.html',
  '/manifest.webmanifest',
  `/css/base.css?v=${VERSION}`,
  ...['utils', 'i18n', 'storage', 'pwa'].map(name => `/js/${name}.js?v=${VERSION}`)
];

const canonicalRoute = pathname => {
  const normalized = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
  if (['/plan', '/plan.html', '/com-anar-hi', '/itinerari', '/rutes'].includes(normalized)) return '/plan.html';
  if (['/dades', '/dades.html', '/observatori', '/analytics'].includes(normalized)) return '/dades.html';
  if (['/fonts', '/fonts.html', '/sources', '/fuentes'].includes(normalized)) return '/fonts.html';
  if (normalized === '/' || normalized === '/index.html') return '/index.html';
  return null;
};

const isVersionedAsset = url => {
  if (url.searchParams.get('v') !== VERSION) return false;
  return /^\/css\/[^/]+\.css$/.test(url.pathname) || /^\/js\/[^/]+\.js$/.test(url.pathname);
};

self.addEventListener('install', event => {
  event.waitUntil(caches.open(CACHE_NAME).then(cache => Promise.all(STATIC_SHELL_ASSETS.map(url => cache.add(url).catch(() => {})))));
});
self.addEventListener('message', event => {
  if (event.data?.type === 'SKIP_WAITING') self.skipWaiting();
});
self.addEventListener('activate', event => {
  event.waitUntil(caches.keys().then(keys => Promise.all(keys.filter(key => key.startsWith('arribo-mataro-cache-') && ![CACHE_NAME, DATA_CACHE].includes(key)).map(key => caches.delete(key)))).then(() => self.clients.claim()));
});
const offline = () => new Response('Sense connexió', { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });

self.addEventListener('fetch', event => {
  const request = event.request;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== self.location.origin) return;
  const staticData = url.pathname === '/api/lines' || (url.pathname === '/api/search/stops' && [...url.searchParams.keys()].every(key => key === 'q') && url.searchParams.has('q'));
  if (staticData) {
    event.respondWith((async () => {
      const cache = await caches.open(DATA_CACHE);
      try {
        const response = await fetch(request);
        if (response.ok) {
          const headers = new Headers(response.headers);
          headers.set('X-Arribo-Cached-At', String(Date.now()));
          const copy = new Response(await response.clone().arrayBuffer(), { status: response.status, headers });
          await cache.delete(request);
          await cache.put(request, copy);
          // Trim DATA_CACHE per endpoint pathname; never evict /api/lines.
          const PER_ENDPOINT_CAP = 32;
          const keys = await cache.keys();
          const perPath = new Map();
          const evictions = [];
          for (const key of keys) {
            const path = new URL(key.url).pathname;
            if (path === '/api/lines') continue;
            const count = (perPath.get(path) || 0) + 1;
            perPath.set(path, count);
            if (count > PER_ENDPOINT_CAP) evictions.push(cache.delete(key));
          }
          await Promise.all(evictions);
        }
        return response;
      } catch {
        const cached = await cache.match(request);
        if (!cached) return offline();
        const cachedAt = Number(cached.headers.get('X-Arribo-Cached-At'));
        return (!Number.isFinite(cachedAt) || Date.now() - cachedAt < 86400000) ? cached : offline();
      }
    })());
    return;
  }
  if (url.pathname.startsWith('/api/')) return;
  if (request.mode === 'navigate') {
    event.respondWith((async () => {
      const canonical = canonicalRoute(url.pathname);
      const cache = await caches.open(CACHE_NAME);
      try {
        const res = await fetch(request);
        if (res.ok && canonical) cache.put(canonical, res.clone()).catch(() => {});
        return res;
      } catch {
        return await cache.match(canonical || '/index.html') || offline();
      }
    })());
    return;
  }
  if (STATIC_SHELL_ASSETS.includes(url.pathname + url.search) || isVersionedAsset(url)) {
    event.respondWith(caches.open(CACHE_NAME).then(async cache => {
      const cached = await cache.match(request);
      if (cached) return cached;
      try {
        const res = await fetch(request);
        if (res.ok) cache.put(request, res.clone()).catch(() => {});
        return res;
      } catch {
        return offline();
      }
    }));
  }
});
