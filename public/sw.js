// Arribo shell versions stay isolated until the user accepts an update.
const CACHE_NAME = 'arribo-mataro-cache-dev';
const DATA_CACHE = `${CACHE_NAME}-data`;
const VERSION = 'dev';
const IS_DEV = VERSION === 'dev';
const ASSET_QUERY = IS_DEV ? '' : `?v=${VERSION}`;
const DATA_CACHE_TTL_MS = 86400000;
const PER_ENDPOINT_CAP = 32;
const ALLOWED_LOCALES = ['ca', 'es', 'en'];
const ALLOWED_I18N_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static'];
const STATIC_SHELL_ASSETS = [
  '/index.html',
  '/manifest.webmanifest',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
  `/css/base.css${ASSET_QUERY}`,
  `/css/index.css${ASSET_QUERY}`,
  ...[
    'shared/formatters',
    'shared/fetchCache',
    'shared/theme',
    'shared/clipboard',
    'shared/a11y',
    'shared/combobox',
    'shared/utils',
    'i18n/common/ca',
    'i18n/main/ca',
    'i18n/i18n',
    'shared/storage',
    'shared/requests',
    'shared/pwa',
    'features/stops/stopFeatures',
    'features/journeys/journeys',
    'features/journeys/journeyControls',
    'features/map/map-helpers',
    'features/map/map-core',
    'features/map/map-stops',
    'features/map/map-vehicles',
    'features/map/network-core',
    'features/map/network-routes',
    'features/map/network-vehicles',
    'screens/main/app-core',
    'screens/main/fleet-realtime',
    'screens/main/landing-catalog',
    'screens/main/landing-favorites',
    'screens/main/landing-search',
    'screens/main/line-status',
    'screens/main/line-alerts',
    'screens/main/departures',
    'screens/main/telemetry-timeline',
    'screens/main/stops-browser',
    'screens/main/stops-schematic',
    'screens/main/stop-modal',
    'screens/main/traffic-overlay',
    'screens/main/proximity-alarm',
    'screens/main/network-controls',
    'screens/main/network-lifecycle',
    'screens/main/line-desktop',
    'screens/main/line-mobile',
    'screens/main/network-filters',
    'screens/main/main-boot'
  ].map(name => `/js/${name}.js${ASSET_QUERY}`)
];

const canonicalRoute = pathname => {
  const normalized = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
  if (['/plan', '/plan.html', '/com-anar-hi', '/itinerari', '/rutes'].includes(normalized)) return '/plan.html';
  if (['/dades', '/dades.html', '/observatori', '/analytics'].includes(normalized)) return '/dades.html';
  if (['/fonts', '/fonts.html', '/sources', '/fuentes'].includes(normalized)) return '/fonts.html';
  if (['/sobre', '/sobre.html', '/about', '/info', '/contacte', '/contacto'].includes(normalized)) return '/sobre.html';
  if (normalized === '/' || normalized === '/index.html') return '/index.html';
  return null;
};

const isVersionedAsset = url => {
  const isLocal = !url.pathname.includes('..') && (/^\/css\/(?:[A-Za-z0-9_-]+\/)*[A-Za-z0-9_.-]+\.css$/.test(url.pathname) || /^\/js\/(?:[A-Za-z0-9_-]+\/)*[A-Za-z0-9_.-]+\.js$/.test(url.pathname));
  if (!isLocal) return false;
  if (VERSION === 'dev') return url.search === '';
  return url.searchParams.get('v') === VERSION;
};

const isModularCssSlice = url => {
  if (url.search !== '') return false;
  return !url.pathname.includes('..') && /^\/css\/(?:[A-Za-z0-9_-]+\/)+[A-Za-z0-9_.-]+\.css$/.test(url.pathname);
};

self.addEventListener('install', event => {
  event.waitUntil(caches.open(CACHE_NAME).then(cache => cache.addAll(STATIC_SHELL_ASSETS)));
});
self.addEventListener('message', event => {
  if (event.data?.type === 'SKIP_WAITING') {
    self.skipWaiting();
    return;
  }
  if (event.data?.type === 'WARM_LOCALE') {
    const lang = event.data?.lang;
    if (!ALLOWED_LOCALES.includes(lang)) return;
    const rawNs = event.data?.namespaces;
    if (rawNs !== undefined && !Array.isArray(rawNs)) return;
    const uniqueRaw = rawNs === undefined ? ['common', 'main'] : [...new Set(rawNs)];
    const namespaces = uniqueRaw.filter(ns => typeof ns === 'string' && ALLOWED_I18N_NAMESPACES.includes(ns));
    if (!namespaces.length || namespaces.length !== uniqueRaw.length) return;
    const urls = namespaces.map(ns => `/js/i18n/${ns}/${lang}.js${ASSET_QUERY}`);
    const task = caches.open(CACHE_NAME).then(async cache => {
      await Promise.all(urls.map(async url => {
        if (await cache.match(url)) return;
        await cache.add(url);
      }));
    }).catch(() => {});
    event.waitUntil?.(task);
  }
});
self.addEventListener('activate', event => {
  event.waitUntil(caches.keys().then(keys => Promise.all(keys.filter(key => key.startsWith('arribo-mataro-cache-') && ![CACHE_NAME, DATA_CACHE].includes(key)).map(key => caches.delete(key)))).then(() => self.clients.claim()));
});
const offline = () => new Response('Sense connexió', { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
const isExpiredDataEntry = (response, now = Date.now()) => {
  const raw = response.headers.get('X-Arribo-Cached-At');
  if (raw === null || raw.trim() === '') return false;
  const cachedAt = Number(raw);
  return Number.isFinite(cachedAt) && now - cachedAt >= DATA_CACHE_TTL_MS;
};
let dataCacheWriteChain = Promise.resolve();

self.addEventListener('fetch', event => {
  const request = event.request;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== self.location.origin) return;
  const staticData = url.pathname === '/api/lines' || (url.pathname === '/api/search/stops' && [...url.searchParams.keys()].every(key => key === 'q') && url.searchParams.has('q'));
  if (staticData) {
    event.respondWith((async () => {
      try {
        const response = await fetch(request);
        if (response.ok) {
          const responseClone = response.clone();
          const now = Date.now();
          const task = dataCacheWriteChain.then(async () => {
            const cache = await caches.open(DATA_CACHE);
            const headers = new Headers(responseClone.headers);
            headers.set('X-Arribo-Cached-At', String(now));
            const copy = new Response(await responseClone.arrayBuffer(), { status: responseClone.status, headers });
            await cache.delete(request);
            await cache.put(request, copy);
            // Prune expired entries and trim DATA_CACHE oldest-first per pathname; never evict /api/lines.
            const keys = await cache.keys();
            const nonLineKeys = keys.filter(key => new URL(key.url).pathname !== '/api/lines');
            const matched = await Promise.all(nonLineKeys.map(key => cache.match(key)));
            const perPath = new Map();
            const evictions = [];
            for (let i = 0; i < nonLineKeys.length; i++) {
              const key = nonLineKeys[i];
              const entry = matched[i];
              if (!entry) continue;
              if (isExpiredDataEntry(entry, now)) {
                evictions.push(cache.delete(key));
                continue;
              }
              const path = new URL(key.url).pathname;
              let group = perPath.get(path);
              if (!group) {
                group = [];
                perPath.set(path, group);
              }
              group.push(key);
            }
            for (const group of perPath.values()) {
              const excess = group.length - PER_ENDPOINT_CAP;
              for (let i = 0; i < excess; i++) evictions.push(cache.delete(group[i]));
            }
            await Promise.all(evictions);
          }).catch(() => {});
          dataCacheWriteChain = task;
          event.waitUntil?.(task);
        }
        return response;
      } catch {
        try {
          const cache = await caches.open(DATA_CACHE);
          const cached = await cache.match(request);
          if (!cached) return offline();
          if (isExpiredDataEntry(cached, Date.now())) {
            await cache.delete(request);
            return offline();
          }
          return cached;
        } catch {
          return offline();
        }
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
  if (!request.url.includes('..') && !/%2e%2e/i.test(request.url) && (STATIC_SHELL_ASSETS.includes(url.pathname + url.search) || isVersionedAsset(url) || isModularCssSlice(url))) {
    event.respondWith(caches.open(CACHE_NAME).then(async cache => {
      if (IS_DEV) {
        try {
          const res = await fetch(request);
          if (res.ok) cache.put(request, res.clone()).catch(() => {});
          return res;
        } catch {
          return await cache.match(request) || offline();
        }
      }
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
