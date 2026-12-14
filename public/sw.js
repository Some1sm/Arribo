// Arribo shell versions stay isolated until the user accepts an update.
const CACHE_NAME = 'arribo-mataro-cache-v186';
const DATA_CACHE = `${CACHE_NAME}-data`;
const VERSION = '9.4.186';
const STATIC_SHELL_ASSETS = ['/', '/index.html', '/plan', '/plan.html', '/dades', '/dades.html', '/observatori', '/fonts', '/fonts.html', '/manifest.webmanifest',
  `/css/style.css?v=${VERSION}`, ...['utils', 'i18n', 'storage', 'requests', 'stopFeatures', 'journeys', 'journeyControls', 'pwa', 'app', 'plan', 'map', 'networkMap', 'observatori', 'operators', 'sources'].map(name => `/js/${name}.js?v=${VERSION}`)];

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
    event.respondWith(fetch(request).catch(async () => {
      const planner = ['/plan', '/plan.html', '/com-anar-hi', '/itinerari', '/rutes'].includes(url.pathname);
      const dades = ['/dades', '/dades.html', '/observatori', '/analytics'].includes(url.pathname);
      const fonts = ['/fonts', '/fonts.html'].includes(url.pathname);
      const cache = await caches.open(CACHE_NAME);
      return await cache.match(planner ? '/plan.html' : (dades ? '/dades.html' : (fonts ? '/fonts.html' : '/index.html'))) || offline();
    }));
    return;
  }
  if (STATIC_SHELL_ASSETS.includes(url.pathname + url.search)) {
    event.respondWith(caches.open(CACHE_NAME).then(async cache => {
      const cached = await cache.match(request);
      if (cached) return cached;
      try {
        const res = await fetch(request);
        if (res.ok) cache.put(request, res.clone());
        return res;
      } catch {
        return offline();
      }
    }));
  }
});
