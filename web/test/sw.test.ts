// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { canonicalRoute, DATA_CACHE_TTL_MS, installWorker, isExpiredDataEntry, PER_ENDPOINT_CAP, type BuildInfo } from '../src/sw/worker';

const ORIGIN = 'https://arribo.test';
const BUILD: BuildInfo = {
  cache: 'arribo-mataro-cache-v260-abc',
  core: ['/index.html', '/assets/a.js'],
  optional: ['/fonts.html', '/assets/fonts-1.js'],
  locales: { es: { common: ['/assets/es-common.js'], main: ['/assets/es-main.js'] }, en: {} },
};
const DATA = `${BUILD.cache}-data`;

const stores = new Map<string, Map<string, Response>>();
let failing = new Set<string>();
let online = true;
let page = '<html></html>';
const listeners = new Map<string, (event: never) => void>();
const scope = {
  location: { origin: ORIGIN },
  clients: { claim: vi.fn(async () => {}) },
  skipWaiting: vi.fn(),
  addEventListener: (type: string, fn: (event: never) => void) => listeners.set(type, fn),
};

const path = (key: Request | string) => {
  const url = new URL(typeof key === 'string' ? key : key.url, ORIGIN);
  return url.pathname + url.search;
};
async function fakeFetch(input: Request | string): Promise<Response> {
  if (!online || failing.has(path(input))) throw new TypeError('offline');
  return new Response(path(input).startsWith('/api/') ? '{"ok":1}' : page, { status: 200 });
}
function cache(name: string) {
  let map = stores.get(name);
  if (!map) stores.set(name, (map = new Map()));
  const add = async (url: string) => {
    const res = await fakeFetch(url);
    map.set(path(url), res);
  };
  return {
    add,
    addAll: async (urls: string[]) => {
      const all = await Promise.all(urls.map(async (u) => [path(u), await fakeFetch(u)] as const));
      for (const [k, v] of all) map.set(k, v);
    },
    match: async (key: Request | string) => map.get(path(key))?.clone(),
    put: async (key: Request | string, value: Response) => void map.set(path(key), value),
    delete: async (key: Request | string) => map.delete(path(key)),
    keys: async () => [...map.keys()].map((k) => new Request(ORIGIN + k)),
  };
}

async function extendable(type: string, extra: object = {}) {
  const tasks: Promise<unknown>[] = [];
  listeners.get(type)!({ waitUntil: (p: Promise<unknown>) => tasks.push(p), ...extra } as never);
  await Promise.all(tasks);
}

async function get(url: string, { mode = 'cors', method = 'GET' } = {}): Promise<Response | undefined> {
  let answer: Promise<Response> | undefined;
  const tasks: Promise<unknown>[] = [];
  const request = { url: new URL(url, ORIGIN).href, mode, method };
  listeners.get('fetch')!({ request, respondWith: (r: Promise<Response>) => { answer = r; }, waitUntil: (p: Promise<unknown>) => tasks.push(p) } as never);
  const response = await answer;
  // Writes are deferred with waitUntil, which is called while the response is being made.
  for (let i = 0; i < tasks.length; i++) await tasks[i];
  await new Promise((r) => setTimeout(r, 0));
  for (const task of tasks) await task;
  return response;
}

beforeEach(() => {
  stores.clear();
  listeners.clear();
  failing = new Set();
  online = true;
  page = '<html></html>';
  vi.stubGlobal('caches', { open: async (n: string) => cache(n), keys: async () => [...stores.keys()], delete: async (n: string) => stores.delete(n) });
  vi.stubGlobal('fetch', fakeFetch);
  // Request wants an absolute URL outside a worker.
  installWorker(scope, BUILD);
});
afterEach(() => vi.useRealTimers());

const data = () => [...(stores.get(DATA)?.keys() ?? [])];
const search = (q: string) => get(`/api/search/stops?q=${q}`);

describe('routes', () => {
  it('knows every alias, with and without a trailing slash', () => {
    for (const [canonical, aliases] of Object.entries({
      '/plan.html': ['/plan', '/plan.html', '/com-anar-hi', '/itinerari', '/rutes'],
      '/dades.html': ['/dades', '/dades.html', '/observatori', '/analytics'],
      '/fonts.html': ['/fonts', '/fonts.html', '/sources', '/fuentes'],
      '/sobre.html': ['/sobre', '/sobre.html', '/about', '/info', '/contacte', '/contacto'],
      '/index.html': ['/', '/index.html'],
    })) {
      for (const alias of aliases) {
        expect([alias, canonicalRoute(alias)]).toEqual([alias, canonical]);
        if (alias !== '/') expect(canonicalRoute(`${alias}/`)).toBe(canonical);
      }
    }
    expect(canonicalRoute('/nope')).toBeNull();
  });
});

describe('install and activate', () => {
  it('caches the whole core, and the optional files it can', async () => {
    failing = new Set(['/assets/fonts-1.js']);
    await extendable('install');
    expect([...stores.get(BUILD.cache)!.keys()].sort()).toEqual(['/assets/a.js', '/fonts.html', '/index.html']);
  });

  it('fails the install when a core file fails, leaving the old cache', async () => {
    cache('arribo-mataro-cache-v259');
    failing = new Set(['/index.html']);
    await expect(extendable('install')).rejects.toThrow();
    expect([...stores.keys()]).toContain('arribo-mataro-cache-v259');
  });

  it('takes over from the old worker: drops its caches only, then claims', async () => {
    for (const name of ['arribo-mataro-cache-v259', 'arribo-mataro-cache-v259-data', 'other', BUILD.cache, DATA]) cache(name);
    await extendable('activate');
    expect([...stores.keys()].sort()).toEqual([BUILD.cache, DATA, 'other'].sort());
    expect(scope.clients.claim).toHaveBeenCalled();
  });

  it('waits for the user before skipping', async () => {
    await extendable('install');
    expect(scope.skipWaiting).not.toHaveBeenCalled();
    await extendable('message', { data: { type: 'SKIP_WAITING' } });
    expect(scope.skipWaiting).toHaveBeenCalledOnce();
  });

  it('serves the shell cache-first, offline too', async () => {
    await extendable('install');
    online = false;
    for (const url of ['/assets/a.js', '/assets/fonts-1.js']) expect((await get(url))!.status).toBe(200);
    for (const url of ['/', '/fonts', '/unknown']) expect((await get(url, { mode: 'navigate' }))!.status).toBe(200);
  });

  it('keeps a page of a newer deployment out of the shell', async () => {
    await extendable('install');
    page = '<script src="/assets/newer-9.js"></script>';
    await get('/', { mode: 'navigate' });
    online = false;
    expect(await (await get('/', { mode: 'navigate' }))!.text()).toBe('<html></html>');
    online = true;
    page = '<script src="/assets/fonts-1.js"></script><p>fresh</p>';
    await get('/fonts', { mode: 'navigate' });
    online = false;
    expect(await (await get('/fonts', { mode: 'navigate' }))!.text()).toContain('fresh');
  });
});

describe('pages', () => {
  it.each(['/sources', '/fuentes'])('keeps %s under its own page, never the home page', async (alias) => {
    await extendable('install');
    page = '<script src="/assets/fonts-1.js"></script><p>sources</p>';
    await get(alias, { mode: 'navigate' });
    online = false;
    expect(await (await get('/fonts', { mode: 'navigate' }))!.text()).toContain('sources');
    expect(await (await get('/', { mode: 'navigate' }))!.text()).not.toContain('sources');
  });

  it('does not keep an unknown address, and answers it with the home page offline', async () => {
    await extendable('install');
    page = '<p>unknown</p>';
    await get('/nope', { mode: 'navigate' });
    expect([...stores.get(BUILD.cache)!.keys()]).not.toContain('/nope');
    online = false;
    expect(await (await get('/nope', { mode: 'navigate' }))!.text()).toBe('<html></html>');
  });
});

describe('data cache', () => {
  it('never touches live data, other origins or writes', async () => {
    for (const url of ['/api/arrivals/1', '/api/fleet', '/api/fleet/events', '/api/plan?from=a', '/api/search/stops?q=a&x=1', 'https://other.test/api/lines']) {
      expect([url, await get(url)]).toEqual([url, undefined]);
    }
    expect(await get('/api/lines', { method: 'POST' })).toBeUndefined();
    expect(data()).toEqual([]);
  });

  it('answers catalogue and stop search offline, else 503', async () => {
    await get('/api/lines');
    await search('a');
    online = false;
    expect((await get('/api/lines'))!.status).toBe(200);
    expect((await search('a'))!.status).toBe(200);
    expect((await search('zz'))!.status).toBe(503);
  });

  it('keeps the home search, which asks for no streets, apart from the planner\'s', async () => {
    await search('a&streets=0');
    online = false;
    expect((await search('a&streets=0'))!.status).toBe(200);
    expect((await search('a'))!.status).toBe(503);
  });

  it('keeps the newest 32 searches and always the catalogue', async () => {
    await get('/api/lines');
    for (let i = 1; i <= PER_ENDPOINT_CAP; i++) await search(`s${i}`);
    await search('s1');
    await search('s33');
    expect(data()).toContain('/api/lines');
    expect(data()).toContain('/api/search/stops?q=s1');
    expect(data()).not.toContain('/api/search/stops?q=s2');
    expect(data()).toHaveLength(PER_ENDPOINT_CAP + 1);
  });

  it('expires after 24 h, on read and on write', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(1_000_000);
    await search('old');
    await search('older');
    vi.setSystemTime(1_000_000 + DATA_CACHE_TTL_MS);
    online = false;
    expect((await search('old'))!.status).toBe(503);
    expect(data()).not.toContain('/api/search/stops?q=old');
    online = true;
    await search('new');
    expect(data()).toEqual(['/api/search/stops?q=new']);
  });

  it('treats an entry without a date as current', () => {
    expect(isExpiredDataEntry(new Response(''))).toBe(false);
    expect(isExpiredDataEntry(new Response('', { headers: { 'X-Arribo-Cached-At': 'x' } }))).toBe(false);
    expect(isExpiredDataEntry(new Response('', { headers: { 'X-Arribo-Cached-At': '0' } }), DATA_CACHE_TTL_MS)).toBe(true);
  });
});

describe('WARM_LOCALE', () => {
  const warm = (lang: unknown, namespaces?: unknown) => extendable('message', { data: { type: 'WARM_LOCALE', lang, namespaces } });
  const cached = () => [...(stores.get(BUILD.cache)?.keys() ?? [])].sort();

  it('caches the files of the asked namespaces, old and new', async () => {
    await warm('es', ['common', 'main']);
    expect(cached()).toEqual(['/assets/es-common.js', '/assets/es-main.js']);
  });

  it('refuses anything else', async () => {
    await warm('ca', ['common']);
    await warm('fr', ['common']);
    await warm('es', ['common', '../x']);
    await warm('es', 'common');
    expect(cached()).toEqual([]);
  });
});
