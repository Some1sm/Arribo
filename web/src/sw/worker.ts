/**
 * The service worker: the shell of this build in a cache of its own, the last catalogue and
 * stop-search answers for offline use, never live arrivals, fleet or planner answers. A new
 * version waits until the user accepts it.
 *
 * During the rewrite the shell holds old pages (`/js|/css` with `?v=`) and new ones (`/assets/`).
 */

/** Written in front of the built worker by scripts/build_public.js. */
export interface BuildInfo {
  /** The `?v=` stamp of the old pages' files. */
  version: string;
  /** Cache name; the `arribo-mataro-cache-` prefix is what every version's clean-up looks for. */
  cache: string;
  /** Must all be cached for the install to succeed. */
  core: string[];
  /** Cached if possible. */
  optional: string[];
  /** The es/en files of each namespace, cached when the page asks (WARM_LOCALE). */
  locales: Record<'es' | 'en', Record<string, string[]>>;
}

export const DATA_CACHE_TTL_MS = 86400000;
export const PER_ENDPOINT_CAP = 32;
const NAMESPACES = ['common', 'main', 'dades', 'plan', 'static'];

export function canonicalRoute(pathname: string): string | null {
  const path = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
  if (['/plan', '/plan.html', '/com-anar-hi', '/itinerari', '/rutes'].includes(path)) return '/plan.html';
  if (['/dades', '/dades.html', '/observatori', '/analytics'].includes(path)) return '/dades.html';
  if (['/fonts', '/fonts.html', '/sources', '/fuentes'].includes(path)) return '/fonts.html';
  if (['/sobre', '/sobre.html', '/about', '/info', '/contacte', '/contacto'].includes(path)) return '/sobre.html';
  return path === '/' || path === '/index.html' ? '/index.html' : null;
}

export interface WorkerScope {
  location: { origin: string };
  clients: { claim: () => Promise<void> };
  skipWaiting: () => Promise<void> | void;
  addEventListener: (type: string, listener: (event: never) => void) => void;
}

interface ExtendableEvent {
  waitUntil: (task: Promise<unknown>) => void;
}
interface MessageLike extends Partial<ExtendableEvent> {
  data?: { type?: string; lang?: unknown; namespaces?: unknown } | null;
}
interface FetchLike extends Partial<ExtendableEvent> {
  request: Request;
  respondWith: (response: Promise<Response>) => void;
}

const offline = () => new Response('Sense connexió', { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });

export function isExpiredDataEntry(response: Response, now = Date.now()): boolean {
  const raw = response.headers.get('X-Arribo-Cached-At');
  if (raw === null || raw.trim() === '') return false;
  const cachedAt = Number(raw);
  return Number.isFinite(cachedAt) && now - cachedAt >= DATA_CACHE_TTL_MS;
}

export function installWorker(scope: WorkerScope, build: BuildInfo): void {
  const dataCache = `${build.cache}-data`;
  const shell = new Set([...build.core, ...build.optional]);
  let dataWrites: Promise<unknown> = Promise.resolve();

  const isVersionedAsset = (url: URL) =>
    url.searchParams.get('v') === build.version && !url.pathname.includes('..')
    && (/^\/css\/(?:[A-Za-z0-9_-]+\/)*[A-Za-z0-9_.-]+\.css$/.test(url.pathname)
      || /^\/js\/(?:[A-Za-z0-9_-]+\/)*[A-Za-z0-9_.-]+\.js$/.test(url.pathname));
  /** Vite's files: the name carries the content hash. */
  const isHashedAsset = (url: URL) => url.search === '' && /^\/assets\/[A-Za-z0-9_.-]+$/.test(url.pathname) && !url.pathname.includes('..');

  /** A page of a newer deployment must not enter this shell: its files are not here. */
  const belongsHere = (html: string) =>
    [...html.matchAll(/(?:src|href)="(\/(?:assets|js|css)\/[^"]+)"/g)].every(([, ref]) => {
      const url = new URL(ref!, scope.location.origin);
      return shell.has(url.pathname + url.search) || isVersionedAsset(url);
    });

  async function storeData(request: Request, response: Response, now: number): Promise<void> {
    const cache = await caches.open(dataCache);
    const headers = new Headers(response.headers);
    headers.set('X-Arribo-Cached-At', String(now));
    const copy = new Response(await response.arrayBuffer(), { status: response.status, headers });
    await cache.delete(request);
    await cache.put(request, copy);
    // Drop expired answers and keep the newest per path; /api/lines is never evicted by count.
    const keys = (await cache.keys()).filter((key) => new URL(key.url).pathname !== '/api/lines');
    const entries = await Promise.all(keys.map((key) => cache.match(key)));
    const perPath = new Map<string, Request[]>();
    const evictions: Promise<boolean>[] = [];
    keys.forEach((key, i) => {
      const entry = entries[i];
      if (!entry) return;
      if (isExpiredDataEntry(entry, now)) {
        evictions.push(cache.delete(key));
        return;
      }
      const path = new URL(key.url).pathname;
      perPath.set(path, [...(perPath.get(path) ?? []), key]);
    });
    for (const group of perPath.values()) {
      for (const key of group.slice(0, Math.max(0, group.length - PER_ENDPOINT_CAP))) evictions.push(cache.delete(key));
    }
    await Promise.all(evictions);
  }

  async function staticData(event: FetchLike): Promise<Response> {
    const { request } = event;
    try {
      const response = await fetch(request);
      if (response.ok) {
        const clone = response.clone();
        const now = Date.now();
        dataWrites = dataWrites.then(() => storeData(request, clone, now)).catch(() => {});
        event.waitUntil?.(dataWrites as Promise<unknown>);
      }
      return response;
    } catch {
      try {
        const cache = await caches.open(dataCache);
        const cached = await cache.match(request);
        if (!cached) return offline();
        if (isExpiredDataEntry(cached)) {
          await cache.delete(request);
          return offline();
        }
        return cached;
      } catch {
        return offline();
      }
    }
  }

  async function navigate(event: FetchLike, url: URL): Promise<Response> {
    const canonical = canonicalRoute(url.pathname);
    const cache = await caches.open(build.cache);
    try {
      const response = await fetch(event.request);
      if (response.ok && canonical) {
        const copy = response.clone();
        event.waitUntil?.(response.clone().text()
          .then((html) => (belongsHere(html) ? cache.put(canonical, copy) : undefined))
          .catch(() => {}));
      }
      return response;
    } catch {
      return (await cache.match(canonical || '/index.html')) || offline();
    }
  }

  async function cacheFirst(request: Request): Promise<Response> {
    const cache = await caches.open(build.cache);
    const cached = await cache.match(request);
    if (cached) return cached;
    try {
      const response = await fetch(request);
      if (response.ok) cache.put(request, response.clone()).catch(() => {});
      return response;
    } catch {
      return offline();
    }
  }

  scope.addEventListener('install', (event: ExtendableEvent) => {
    event.waitUntil(caches.open(build.cache).then(async (cache) => {
      await cache.addAll(build.core);
      await Promise.allSettled(build.optional.map((url) => cache.add(url)));
    }));
  });

  scope.addEventListener('message', (event: MessageLike) => {
    if (event.data?.type === 'SKIP_WAITING') {
      void scope.skipWaiting();
      return;
    }
    if (event.data?.type !== 'WARM_LOCALE') return;
    const { lang, namespaces: raw } = event.data;
    if (lang !== 'ca' && lang !== 'es' && lang !== 'en') return;
    if (raw !== undefined && !Array.isArray(raw)) return;
    const wanted = raw === undefined ? ['common', 'main'] : [...new Set(raw as unknown[])];
    const valid = wanted.filter((ns): ns is string => typeof ns === 'string' && NAMESPACES.includes(ns));
    if (!valid.length || valid.length !== wanted.length || lang === 'ca') return;
    const urls = valid.flatMap((ns) => build.locales[lang][ns] ?? []);
    const task = caches.open(build.cache).then(async (cache) => {
      await Promise.all(urls.map(async (url) => {
        if (!(await cache.match(url))) await cache.add(url);
      }));
    }).catch(() => {});
    event.waitUntil?.(task);
  });

  scope.addEventListener('activate', (event: ExtendableEvent) => {
    event.waitUntil(caches.keys()
      .then((keys) => Promise.all(keys
        .filter((key) => key.startsWith('arribo-mataro-cache-') && key !== build.cache && key !== dataCache)
        .map((key) => caches.delete(key))))
      .then(() => scope.clients.claim()));
  });

  scope.addEventListener('fetch', (event: FetchLike) => {
    const { request } = event;
    const url = new URL(request.url);
    if (request.method !== 'GET' || url.origin !== scope.location.origin) return;
    const catalogue = url.pathname === '/api/lines'
      || (url.pathname === '/api/search/stops' && url.searchParams.has('q') && [...url.searchParams.keys()].every((key) => key === 'q'));
    if (catalogue) event.respondWith(staticData(event));
    else if (url.pathname.startsWith('/api/')) return;
    else if (request.mode === 'navigate') event.respondWith(navigate(event, url));
    else if (shell.has(url.pathname + url.search) || isVersionedAsset(url) || isHashedAsset(url)) event.respondWith(cacheFirst(request));
  });
}
