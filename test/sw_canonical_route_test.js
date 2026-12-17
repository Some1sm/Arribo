'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const swSrc = fs.readFileSync(path.join(ROOT, 'public/sw.js'), 'utf8');

function createSwHarness({ initialCaches = {}, fetchImpl } = {}) {
  const cacheStore = new Map();
  for (const [cacheName, entries] of Object.entries(initialCaches)) {
    const map = new Map();
    for (const [k, v] of Object.entries(entries)) {
      map.set(k, typeof v === 'string' ? new Response(v, { status: 200 }) : v);
    }
    cacheStore.set(cacheName, map);
  }

  let online = true;
  let putCount = 0;
  const putLog = [];
  const listeners = {};
  const origin = 'https://arribo.example';

  const keyOf = req => {
    if (typeof req === 'string') return req;
    const u = new URL(req.url, origin);
    return u.pathname + u.search;
  };

  const sandbox = {
    URL,
    Response,
    Headers,
    Map,
    Promise,
    Date,
    Number,
    location: { origin },
    caches: {
      async open(name) {
        if (!cacheStore.has(name)) cacheStore.set(name, new Map());
        const map = cacheStore.get(name);
        return {
          async add(url) {
            map.set(keyOf(url), new Response(`precached:${url}`, { status: 200 }));
          },
          async addAll(urls) {
            for (const url of urls) {
              map.set(keyOf(url), new Response(`precached:${url}`, { status: 200 }));
            }
          },
          async put(req, res) {
            const key = keyOf(req);
            putCount++;
            putLog.push({ cache: name, key });
            map.set(key, res);
          },
          async match(req) {
            const res = map.get(keyOf(req));
            return res ? res.clone() : undefined;
          },
          async delete(req) {
            map.delete(keyOf(req));
          },
          async keys() {
            return [...map.keys()].map(k => ({ url: `${origin}${k}` }));
          }
        };
      },
      async keys() {
        return [...cacheStore.keys()];
      },
      async delete(name) {
        return cacheStore.delete(name);
      }
    },
    fetch: async req => {
      if (!online) throw new Error('offline');
      if (fetchImpl) return fetchImpl(req);
      const u = typeof req === 'string' ? req : req.url;
      return new Response(`net:${u}`, { status: 200 });
    },
    addEventListener(type, fn) {
      listeners[type] = fn;
    },
    skipWaiting() {},
    clients: { claim: async () => {} }
  };
  sandbox.self = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(swSrc, sandbox, { filename: 'public/sw.js' });

  async function install() {
    let p;
    listeners.install({ waitUntil(promise) { p = promise; } });
    await p;
  }

  async function activate() {
    let p;
    listeners.activate({ waitUntil(promise) { p = promise; } });
    await p;
  }

  async function swFetch(pathAndQuery, mode = 'cors') {
    let responsePromise = null;
    listeners.fetch({
      request: { method: 'GET', url: `${origin}${pathAndQuery}`, mode },
      respondWith(p) { responsePromise = p; }
    });
    return responsePromise ? await responsePromise : null;
  }

  return {
    cacheStore,
    putLog,
    getPutCount: () => putCount,
    setOnline: val => { online = val; },
    install,
    activate,
    swFetch
  };
}

async function run() {
  const cacheNameMatch = swSrc.match(/const CACHE_NAME = '([^']+)';/);
  assert.ok(cacheNameMatch, 'CACHE_NAME must be defined in public/sw.js');
  const shellCacheName = cacheNameMatch[1];

  // 1. Online visits to /sources and /fuentes cache under /fonts.html and never poison /index.html
  {
    const sw = createSwHarness({
      fetchImpl: req => {
        const pathname = new URL(req.url).pathname;
        if (['/fonts', '/fonts.html', '/sources', '/fuentes', '/sources/', '/fuentes/'].includes(pathname)) {
          return new Response(`fonts-page:${pathname}`, { status: 200 });
        }
        return new Response(`page:${pathname}`, { status: 200 });
      }
    });
    await sw.install();

    const resSources = await sw.swFetch('/sources', 'navigate');
    assert.equal(resSources.status, 200);
    assert.equal(await resSources.text(), 'fonts-page:/sources');

    const shell = sw.cacheStore.get(shellCacheName);
    assert.equal(await shell.get('/index.html').clone().text(), 'precached:/index.html', '/sources must not overwrite /index.html');
    assert.equal(await shell.get('/fonts.html').clone().text(), 'fonts-page:/sources', '/sources must cache under /fonts.html');

    const resFuentes = await sw.swFetch('/fuentes', 'navigate');
    assert.equal(resFuentes.status, 200);
    assert.equal(await resFuentes.text(), 'fonts-page:/fuentes');
    assert.equal(await shell.get('/index.html').clone().text(), 'precached:/index.html', '/fuentes must not overwrite /index.html');
    assert.equal(await shell.get('/fonts.html').clone().text(), 'fonts-page:/fuentes', '/fuentes must cache under /fonts.html');

    // Offline recovery: / still serves index.html, while /fonts, /sources, /fuentes serve fonts.html
    sw.setOnline(false);
    const offlineRoot = await sw.swFetch('/', 'navigate');
    assert.equal(offlineRoot.status, 200);
    assert.equal(await offlineRoot.text(), 'precached:/index.html', 'Offline / must return /index.html after visiting /sources and /fuentes');

    for (const route of ['/fonts', '/fonts.html', '/sources', '/fuentes']) {
      const offlineFonts = await sw.swFetch(route, 'navigate');
      assert.equal(offlineFonts.status, 200, `Offline ${route} must succeed`);
      assert.equal(await offlineFonts.text(), 'fonts-page:/fuentes', `Offline ${route} must resolve to cached /fonts.html`);
    }
  }

  // 1b. Online visits to /sobre aliases cache under /sobre.html and never poison /index.html
  {
    const sobreAliases = ['/sobre', '/sobre.html', '/about', '/info', '/contacte', '/contacto'];
    const sw = createSwHarness({
      fetchImpl: req => {
        const pathname = new URL(req.url).pathname;
        const normalized = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
        if (sobreAliases.includes(normalized)) {
          return new Response(`sobre-page:${pathname}`, { status: 200 });
        }
        return new Response(`page:${pathname}`, { status: 200 });
      }
    });
    await sw.install();
    const shell = sw.cacheStore.get(shellCacheName);

    for (const alias of sobreAliases) {
      const res = await sw.swFetch(alias, 'navigate');
      assert.equal(res.status, 200, `Online ${alias} must succeed`);
      assert.equal(await res.text(), `sobre-page:${alias}`);
      assert.equal(await shell.get('/index.html').clone().text(), 'precached:/index.html', `${alias} must not overwrite /index.html`);
      assert.equal(await shell.get('/sobre.html').clone().text(), `sobre-page:${alias}`, `${alias} must cache under /sobre.html`);
    }

    // Offline recovery: / still serves index.html, while all six /sobre aliases serve cached /sobre.html
    sw.setOnline(false);
    const offlineRoot = await sw.swFetch('/', 'navigate');
    assert.equal(offlineRoot.status, 200);
    assert.equal(await offlineRoot.text(), 'precached:/index.html', 'Offline / must return /index.html after visiting /sobre aliases');

    for (const alias of sobreAliases) {
      const offlineSobre = await sw.swFetch(alias, 'navigate');
      assert.equal(offlineSobre.status, 200, `Offline ${alias} must succeed`);
      assert.equal(await offlineSobre.text(), 'sobre-page:/contacto', `Offline ${alias} must resolve to cached /sobre.html`);
    }
  }

  // 2. Trailing-slash route variants normalize cleanly without breaking root /
  {
    const sw = createSwHarness();
    await sw.install();
    const shell = sw.cacheStore.get(shellCacheName);

    const trailingCases = [
      ['/sources/', '/fonts.html'],
      ['/fuentes/', '/fonts.html'],
      ['/fonts/', '/fonts.html'],
      ['/sobre/', '/sobre.html'],
      ['/sobre.html/', '/sobre.html'],
      ['/about/', '/sobre.html'],
      ['/info/', '/sobre.html'],
      ['/contacte/', '/sobre.html'],
      ['/contacto/', '/sobre.html'],
      ['/plan/', '/plan.html'],
      ['/com-anar-hi/', '/plan.html'],
      ['/dades/', '/dades.html'],
      ['/observatori/', '/dades.html'],
      ['/index.html/', '/index.html'],
      ['/', '/index.html']
    ];

    for (const [route, expectedKey] of trailingCases) {
      sw.setOnline(true);
      const res = await sw.swFetch(route, 'navigate');
      assert.equal(res.status, 200);
      assert.equal(
        await shell.get(expectedKey).clone().text(),
        `net:https://arribo.example${route}`,
        `${route} must cache under ${expectedKey}`
      );

      sw.setOnline(false);
      const offlineRes = await sw.swFetch(route, 'navigate');
      assert.equal(offlineRes.status, 200, `Offline ${route} must succeed`);
      assert.equal(await offlineRes.text(), `net:https://arribo.example${route}`);
    }
  }

  // 3. Unknown routes load online without writing to cache and fall back to /index.html offline
  {
    const sw = createSwHarness();
    await sw.install();
    const shell = sw.cacheStore.get(shellCacheName);

    // Seed /index.html via an online visit to /
    const rootRes = await sw.swFetch('/', 'navigate');
    assert.equal(rootRes.status, 200);
    assert.equal(await shell.get('/index.html').clone().text(), 'net:https://arribo.example/');

    const putsBefore = sw.getPutCount();
    const keysBefore = [...shell.keys()];

    for (const unknown of ['/does-not-exist', '/unknown/', '/foo/bar/', '///']) {
      const res = await sw.swFetch(unknown, 'navigate');
      assert.equal(res.status, 200, `Online ${unknown} must still return server response`);
      assert.equal(await res.text(), `net:https://arribo.example${unknown}`);
    }

    assert.equal(sw.getPutCount(), putsBefore, 'Unknown routes must not write to CACHE_NAME');
    assert.deepEqual([...shell.keys()], keysBefore, 'Unknown routes must not add keys to CACHE_NAME');
    assert.equal(
      await shell.get('/index.html').clone().text(),
      'net:https://arribo.example/',
      'Unknown routes must not overwrite cached /index.html'
    );

    // Offline unknown route falls back to cached /index.html without writing to cache
    sw.setOnline(false);
    const offlineUnknown = await sw.swFetch('/unknown-offline', 'navigate');
    assert.equal(offlineUnknown.status, 200);
    assert.equal(await offlineUnknown.text(), 'net:https://arribo.example/', 'Offline unknown route must fall back to /index.html');
    assert.equal(sw.getPutCount(), putsBefore, 'Offline unknown route must not write to cache');

    // Offline unknown route when /index.html is absent returns 503 offline response
    shell.delete('/index.html');
    const offlineNoIndex = await sw.swFetch('/unknown-offline', 'navigate');
    assert.equal(offlineNoIndex.status, 503, 'Offline unknown route without cached /index.html must return 503');
    assert.equal(sw.getPutCount(), putsBefore, 'Offline 503 fallback must not write to cache');
  }

  // 4. Activation evicts previous poisoned cache version while keeping active caches
  {
    const sw = createSwHarness({
      initialCaches: {
        'arribo-mataro-cache-v192': { '/index.html': 'poisoned-fonts-html' },
        'arribo-mataro-cache-v192-data': { '/api/lines': '[]' }
      }
    });
    await sw.install();
    await sw.activate();

    assert.ok(!sw.cacheStore.has('arribo-mataro-cache-v192'), 'Activate must evict old v192 shell cache');
    assert.ok(!sw.cacheStore.has('arribo-mataro-cache-v192-data'), 'Activate must evict old v192 data cache');
    assert.ok(sw.cacheStore.has(shellCacheName), 'Activate must preserve current shell cache');
  }

  // 5. Dynamic /api/* routes are never intercepted or cached
  {
    const sw = createSwHarness();
    await sw.install();
    const putsBefore = sw.getPutCount();

    for (const apiPath of ['/api/fleet/live', '/api/vehicles', '/api/plan?from=a&to=b', '/api/line/1/stop/10/departures']) {
      const intercepted = await sw.swFetch(apiPath, 'cors');
      assert.equal(intercepted, null, `Dynamic endpoint ${apiPath} must not be intercepted by SW`);
    }
    assert.equal(sw.getPutCount(), putsBefore, 'Dynamic /api/* endpoints must never write to cache');
  }

  console.log('sw_canonical_route_test: OK (aliases, trailing slashes, unknown-route guard, activation eviction, /api/* non-caching verified)');
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
