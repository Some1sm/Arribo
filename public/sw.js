// Arribo shell versions stay isolated until the user accepts an update.
const CACHE_NAME = 'arribo-mataro-cache-v192';
const DATA_CACHE = `${CACHE_NAME}-data`;
const VERSION = '9.4.192';
const STATIC_SHELL_ASSETS = [
  '/index.html',
  '/manifest.webmanifest',
  `/css/base.css?v=${VERSION}`,
  ...['utils', 'i18n', 'storage', 'pwa'].map(name => `/js/${name}.js?v=${VERSION}`)
];

const canonicalRoute = pathname => {
  if (['/plan', '/plan.html', '/com-anar-hi', '/itinerari', '/rutes'].includes(pathname)) return '/plan.html';
  if (['/dades', '/dades.html', '/observatori', '/analytics'].includes(pathname)) return '/dades.html';
  if (['/fonts', '/fonts.html'].includes(pathname)) return '/fonts.html';
  return '/index.html';
};

const isVersionedAsset = url => {
  if (url.searchParams.get('v') !== VERSION) return false;
  return /^\/css\/[^/]+\.css$/.test(url.pathname) || /^\/js\/[^/]+\.js$/.test(url.pathname);
};

const OFFLINE_MESSAGES = {
  ca: 'Sense connexió',
  es: 'Sin conexión',
  en: 'Offline'
};
let preferredLang = null;

const pickOfflineLang = request => {
  if (preferredLang && preferredLang in OFFLINE_MESSAGES) return preferredLang;
  const header = request?.headers?.get?.('Accept-Language') || '';
  for (const part of header.split(',')) {
    const base = part.trim().split(';')[0].trim().toLowerCase().split(/[-_]/)[0];
    if (base in OFFLINE_MESSAGES) return base;
  }
  return 'ca';
};

self.addEventListener('install', event => {
  event.waitUntil(caches.open(CACHE_NAME).then(cache => Promise.all(STATIC_SHELL_ASSETS.map(url => cache.add(url).catch(() => {})))));
});
self.addEventListener('message', event => {
  if (event.data?.type === 'SKIP_WAITING') self.skipWaiting();
  if (event.data?.type === 'SET_LANG') {
    const next = String(event.data.lang || '').toLowerCase();
    preferredLang = next in OFFLINE_MESSAGES ? next : null;
  }
});
self.addEventListener('activate', event => {
  event.waitUntil(caches.keys().then(keys => Promise.all(keys.filter(key => key.startsWith('arribo-mataro-cache-') && ![CACHE_NAME, DATA_CACHE].includes(key)).map(key => caches.delete(key)))).then(() => self.clients.claim()));
});
const offline = request => {
  const lang = pickOfflineLang(request);
  return new Response(OFFLINE_MESSAGES[lang], {
    status: 503,
    headers: { 'Content-Type': 'text/plain; charset=utf-8', 'Content-Language': lang }
  });
};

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
        if (!cached) return offline(request);
        const cachedAt = Number(cached.headers.get('X-Arribo-Cached-At'));
        return (!Number.isFinite(cachedAt) || Date.now() - cachedAt < 86400000) ? cached : offline(request);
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
        if (res.ok) cache.put(canonical, res.clone()).catch(() => {});
        return res;
      } catch {
        return await cache.match(canonical) || offline(request);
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
        return offline(request);
      }
    }));
  }
});
