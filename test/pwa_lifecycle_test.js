'use strict';

/**
 * test/pwa_lifecycle_test.js
 *
 * Verifies atomic home-shell precaching, locale warming validation, zero
 * caching of dynamic /api/* routes, client i18n banner fallbacks, tab-resume
 * registration.update(), multi-tab controllerchange dismissal, and /fonts
 * TransitPwa.init() wiring.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const swSrc = fl.read('public/sw.js');
const baseCssSrc = fl.read('public/css/base.css');
const pwaSrc = fl.read(fl.PWA_FILE);
const sourcesSrc = fl.read(fl.SOURCES_FILE);
const swVer = swSrc.match(/const VERSION = '([^']+)';/)?.[1];
const swCacheName = swSrc.match(/const CACHE_NAME = '([^']+)';/)?.[1];

assert.ok(swVer, 'public/sw.js must define VERSION');
assert.ok(swCacheName, 'public/sw.js must define CACHE_NAME');

const EXPECTED_BASE_CSS_SLICES = [...baseCssSrc.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/@import\s+(?:url\(\s*)?(?:"([^"]+)"|'([^']+)')\s*\)?\s*;/g)]
  .map(m => {
    const u = new URL(m[1] || m[2], 'https://arribo.example/css/base.css');
    return u.pathname + u.search;
  });
assert.equal(EXPECTED_BASE_CSS_SLICES.length, 30, 'public/css/base.css must declare 30 relative @import slices');

const EXPECTED_HOME_SHELL = [
  '/index.html',
  '/manifest.webmanifest',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
  `/css/base.css?v=${swVer}`,
  ...[
    ...fl.SHARED_UTILS_FILES,
    fl.I18N_LOCALE_FILE('ca'),
    fl.I18N_ENGINE_FILE,
    fl.STORAGE_FILE,
    fl.REQUESTS_FILE,
    fl.PWA_FILE,
    fl.STOP_FEATURES_FILE,
    fl.JOURNEYS_FILE,
    fl.JOURNEY_CONTROLS_FILE,
    ...fl.MAP_FILES,
    ...fl.NETWORK_MAP_FILES,
    ...fl.MAIN_APP_CORE_FILES,
    fl.MAIN_APP_BOOT_FILE
  ].map(rel => `/${rel.replace(/^public\//, '')}?v=${swVer}`)
];

const FORBIDDEN_PRECACHE = [
  '/',
  '/plan',
  '/plan.html',
  '/dades',
  '/dades.html',
  '/fonts',
  '/fonts.html',
  '/sobre',
  '/sobre.html',
  `/css/plan.css?v=${swVer}`,
  `/css/dades.css?v=${swVer}`,
  ...fl.PLANNER_CORE_FILES.map(rel => `/${rel.replace(/^public\//, '')}?v=${swVer}`),
  `/${fl.PLANNER_BOOT_FILE.replace(/^public\//, '')}?v=${swVer}`,
  ...fl.OBSERVATORI_CORE_FILES.map(rel => `/${rel.replace(/^public\//, '')}?v=${swVer}`),
  `/${fl.OBSERVATORI_BOOT_FILE.replace(/^public\//, '')}?v=${swVer}`,
  `/${fl.OPERATORS_FILE.replace(/^public\//, '')}?v=${swVer}`,
  `/${fl.SOURCES_FILE.replace(/^public\//, '')}?v=${swVer}`,
  `/${fl.ABOUT_FILE.replace(/^public\//, '')}?v=${swVer}`,
  `/js/i18n/es.js?v=${swVer}`,
  `/js/i18n/en.js?v=${swVer}`
];

function createSwHarness({ initialCaches = {}, failUrl = null, responses = {}, swSource = swSrc } = {}) {
  const cacheStore = new Map();
  for (const [name, entries] of Object.entries(initialCaches)) {
    cacheStore.set(name, new Map(Object.entries(entries)));
  }

  let online = true;
  const fetchedUrls = [];
  const listeners = {};
  let skipWaitingCalled = false;

  const keyOf = req => {
    const raw = typeof req === 'string' ? req : req.url;
    const u = new URL(raw, 'https://arribo.example');
    return u.pathname + u.search;
  };

  const fetchMock = async req => {
    const k = keyOf(req);
    fetchedUrls.push(k);
    if (!online) throw new Error(`offline:${k}`);
    if (failUrl && k === failUrl) throw new Error(`network-fail:${k}`);
    if (Object.hasOwn(responses, k)) {
      const custom = responses[k];
      if (custom instanceof Response) return custom.clone();
      return new Response(String(custom), { status: 200, headers: { 'Content-Type': 'text/css; charset=utf-8' } });
    }
    return new Response(`net:${k}`, { status: 200, headers: { 'Content-Type': 'text/plain' } });
  };

  const sandbox = {
    URL,
    Response,
    Headers,
    location: { origin: 'https://arribo.example' },
    caches: {
      async open(name) {
        if (!cacheStore.has(name)) cacheStore.set(name, new Map());
        const map = cacheStore.get(name);
        return {
          async add(url) {
            const res = await fetchMock(url);
            if (!res.ok) throw new Error(`http-${res.status}:${url}`);
            map.set(keyOf(url), res);
          },
          async addAll(urls) {
            const staged = [];
            for (const url of urls) {
              const res = await fetchMock(url);
              if (!res.ok) throw new Error(`http-${res.status}:${url}`);
              staged.push([keyOf(url), res]);
            }
            for (const [k, res] of staged) map.set(k, res);
          },
          async put(req, res) { map.set(keyOf(req), res); },
          async match(req) { return map.get(keyOf(req)) || undefined; },
          async delete(req) { map.delete(keyOf(req)); },
          async keys() { return [...map.keys()].map(k => ({ url: `https://arribo.example${k}` })); }
        };
      },
      async keys() { return [...cacheStore.keys()]; },
      async delete(name) { cacheStore.delete(name); }
    },
    fetch: fetchMock,
    addEventListener(type, fn) { listeners[type] = fn; },
    skipWaiting() { skipWaitingCalled = true; },
    clients: { claim: async () => {} }
  };
  sandbox.self = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(swSource, sandbox, { filename: 'public/sw.js' });

  return {
    cacheStore,
    fetchedUrls,
    listeners,
    setOnline(val) { online = val; },
    get skipWaitingCalled() { return skipWaitingCalled; },
    async install() {
      let waitPromise;
      listeners.install({ waitUntil(p) { waitPromise = p; } });
      await waitPromise;
    },
    async activate() {
      let waitPromise;
      listeners.activate({ waitUntil(p) { waitPromise = p; } });
      await waitPromise;
    },
    async message(data) {
      let waitPromise;
      listeners.message({ data, waitUntil(p) { waitPromise = p; } });
      if (waitPromise) await waitPromise;
    },
    async swFetch(pathAndQuery, mode = 'cors') {
      let responsePromise = null;
      const waitPromises = [];
      listeners.fetch({
        request: { method: 'GET', url: `https://arribo.example${pathAndQuery}`, mode },
        respondWith(p) { responsePromise = p; },
        waitUntil(p) { waitPromises.push(Promise.resolve(p)); }
      });
      const response = responsePromise ? await responsePromise : null;
      if (waitPromises.length) await Promise.all(waitPromises);
      return response;
    }
  };
}

function createMockElement(tag) {
  const listeners = new Map();
  const attrs = new Map();
  const classes = new Set();
  return {
    tagName: tag.toUpperCase(),
    className: '',
    textContent: '',
    hidden: false,
    type: '',
    classList: {
      toggle(cls, force) {
        if (force === undefined) {
          if (classes.has(cls)) classes.delete(cls);
          else classes.add(cls);
        } else if (force) {
          classes.add(cls);
        } else {
          classes.delete(cls);
        }
      },
      contains(cls) { return classes.has(cls); }
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? null; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(type) {
      for (const fn of listeners.get(type) || []) fn();
    },
    click() {
      this.dispatchEvent('click');
    }
  };
}

function createPwaClientHarness({
  onLine = true,
  i18n = undefined,
  waiting = null,
  active = null,
  controller = null,
  readyPromise = undefined,
  updateReject = false
} = {}) {
  const docListeners = new Map();
  const winListeners = new Map();
  const swListeners = new Map();
  const regListeners = new Map();
  const bodyChildren = [];
  const docElClasses = new Set();
  let hidden = false;
  let updateCalls = 0;
  let reloadCalls = 0;

  const registration = {
    waiting,
    installing: null,
    active,
    addEventListener(type, fn) {
      if (!regListeners.has(type)) regListeners.set(type, []);
      regListeners.get(type).push(fn);
    },
    update() {
      updateCalls++;
      return updateReject ? Promise.reject(new Error('offline')) : Promise.resolve();
    }
  };

  const documentObj = {
    readyState: 'complete',
    get hidden() { return hidden; },
    documentElement: {
      classList: {
        toggle(cls, force) {
          if (force) docElClasses.add(cls);
          else docElClasses.delete(cls);
        },
        contains(cls) { return docElClasses.has(cls); }
      }
    },
    body: {
      appendChild(el) { bodyChildren.push(el); return el; }
    },
    createElement(tag) { return createMockElement(tag); },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(type) {
      for (const fn of docListeners.get(type) || []) fn();
    }
  };

  const serviceWorker = {
    controller,
    ready: readyPromise,
    async register(url) {
      assert.equal(url, '/sw.js');
      return registration;
    },
    async getRegistration() {
      return registration;
    },
    addEventListener(type, fn) {
      if (!swListeners.has(type)) swListeners.set(type, []);
      swListeners.get(type).push(fn);
    },
    dispatchEvent(type) {
      for (const fn of swListeners.get(type) || []) fn();
    }
  };

  const windowObj = {
    document: documentObj,
    navigator: {
      onLine,
      serviceWorker
    },
    location: {
      reload() { reloadCalls++; }
    },
    ArriboI18n: i18n,
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    }
  };
  windowObj.window = windowObj;
  windowObj.globalThis = windowObj;

  vm.createContext(windowObj);
  vm.runInContext(pwaSrc, windowObj, { filename: fl.PWA_FILE });

  return {
    windowObj,
    documentObj,
    registration,
    serviceWorker,
    bodyChildren,
    setHidden(v) { hidden = v; },
    get updateCalls() { return updateCalls; },
    get reloadCalls() { return reloadCalls; },
    get offlineBanner() { return bodyChildren.find(el => el.className === 'connection-banner'); },
    get updateButton() { return bodyChildren.find(el => el.className === 'update-banner'); }
  };
}

async function flushMicrotasks() {
  for (let i = 0; i < 6; i++) await Promise.resolve();
}

async function run() {
  console.log('🧪 Testing PWA precache atomicity and lifecycle hardening...');

  // 1. Cold offline boot of / immediately after install (unbundled base.css with 30 @import slices)
  {
    const sw = createSwHarness({
      responses: {
        [`/css/base.css?v=${swVer}`]: baseCssSrc
      }
    });
    await sw.install();
    const shell = sw.cacheStore.get(swCacheName);
    assert.ok(shell, `Expected shell cache ${swCacheName} after install`);
    const expectedTotal = EXPECTED_HOME_SHELL.length + EXPECTED_BASE_CSS_SLICES.length;
    assert.equal(shell.size, expectedTotal, `Expected ${expectedTotal} precached home assets (${EXPECTED_HOME_SHELL.length} shell + ${EXPECTED_BASE_CSS_SLICES.length} base CSS slices)`);
    for (const forbidden of FORBIDDEN_PRECACHE) {
      assert.ok(!shell.has(forbidden), `Secondary asset must not be precached: ${forbidden}`);
    }

    sw.setOnline(false);
    const navRes = await sw.swFetch('/', 'navigate');
    assert.equal(navRes.status, 200, 'Offline navigation to / must return 200 immediately after install');
    for (const asset of [...EXPECTED_HOME_SHELL, ...EXPECTED_BASE_CSS_SLICES]) {
      const res = await sw.swFetch(asset);
      assert.ok(res, `SW must respond to precached asset ${asset}`);
      assert.equal(res.status, 200, `Offline fetch for ${asset} must return 200`);
    }
    console.log(`  ✓ cold offline boot of / returns HTTP 200 for all ${EXPECTED_HOME_SHELL.length} home shell assets and ${EXPECTED_BASE_CSS_SLICES.length} base CSS slices`);
  }

  // 1b. Bundled production install with zero @import rules caches no extra CSS slices
  {
    const sw = createSwHarness({
      responses: {
        [`/css/base.css?v=${swVer}`]: ':root{--brand:#10b981}body{margin:0}'
      }
    });
    await sw.install();
    const shell = sw.cacheStore.get(swCacheName);
    assert.ok(shell, `Expected shell cache ${swCacheName} after bundled install`);
    assert.equal(shell.size, EXPECTED_HOME_SHELL.length, `Bundled install must cache only ${EXPECTED_HOME_SHELL.length} shell entries with 0 extra CSS slices`);
    for (const slice of EXPECTED_BASE_CSS_SLICES) {
      assert.ok(!sw.fetchedUrls.includes(slice), `Bundled install must not fetch deleted CSS slice ${slice}`);
    }
    sw.setOnline(false);
    const cssRes = await sw.swFetch(`/css/base.css?v=${swVer}`);
    assert.equal(cssRes.status, 200, 'Bundled base.css must be served offline with HTTP 200');
    console.log('  ✓ bundled production install with zero @import rules fetches no deleted CSS subdirectories');
  }

  // 1c. Secondary page versioned CSS slices cache on runtime fetch, while unversioned slices bypass SW
  {
    const sw = createSwHarness();
    await sw.install();
    const secondarySlices = [
      `/css/plan/layout.css?v=${swVer}`,
      `/css/dades/heatmap.css?v=${swVer}`
    ];
    for (const slice of secondarySlices) {
      const res = await sw.swFetch(slice);
      assert.ok(res && res.status === 200, `Online fetch for ${slice} must succeed via SW`);
    }
    assert.equal(await sw.swFetch('/css/plan/layout.css'), null, 'Unversioned CSS slice must not be intercepted by SW');
    sw.setOnline(false);
    for (const slice of secondarySlices) {
      const res = await sw.swFetch(slice);
      assert.ok(res && res.status === 200, `Cached secondary CSS slice ${slice} must return 200 offline`);
    }
    console.log('  ✓ secondary page versioned CSS slices cache on runtime fetch and serve offline');
  }

  // 2. Atomic install rejects on any single failed asset (shell or CSS slice) and preserves previous cache
  {
    const prevCacheName = 'arribo-mataro-cache-v191';
    const sw = createSwHarness({
      initialCaches: {
        [prevCacheName]: { '/index.html': new Response('prev-shell', { status: 200 }) }
      },
      failUrl: `/js/screens/main/app-core.js?v=${swVer}`
    });

    await assert.rejects(
      () => sw.install(),
      /network-fail/,
      'install must reject when any STATIC_SHELL_ASSETS fetch fails'
    );
    const prev = sw.cacheStore.get(prevCacheName);
    assert.ok(prev && prev.has('/index.html'), 'previous arribo-mataro-cache-* must remain untouched after failed install');
    const next = sw.cacheStore.get(swCacheName);
    assert.equal(next?.size || 0, 0, 'failed atomic addAll must not leave partial entries in new cache');

    const swSliceFail = createSwHarness({
      initialCaches: {
        [prevCacheName]: { '/index.html': new Response('prev-shell', { status: 200 }) }
      },
      responses: {
        [`/css/base.css?v=${swVer}`]: baseCssSrc
      },
      failUrl: EXPECTED_BASE_CSS_SLICES[5]
    });
    await assert.rejects(
      () => swSliceFail.install(),
      /network-fail/,
      'install must reject when any CSS @import slice fetch fails'
    );
    assert.ok(swSliceFail.cacheStore.get(prevCacheName)?.has('/index.html'), 'previous cache must stay intact after CSS slice failure');
    assert.equal(swSliceFail.cacheStore.get(swCacheName)?.size || 0, 0, 'failed CSS slice fetch must roll back partial CACHE_NAME');
    console.log('  ✓ atomic install rejects on shell or CSS slice fetch failure and preserves previous cache');
  }

  // 3. Zero caching of dynamic /api/* routes
  {
    const sw = createSwHarness();
    await sw.install();
    const linesRes = await sw.swFetch('/api/lines');
    assert.equal(linesRes.status, 200);
    const searchRes = await sw.swFetch('/api/search/stops?q=Mataro');
    assert.equal(searchRes.status, 200);

    for (const dynamicApi of [
      '/api/fleet',
      '/api/arrivals/101',
      '/api/plan?from=A&to=B',
      '/api/analytics/summary',
      '/api/search/stops?q=Mataro&extra=1'
    ]) {
      const res = await sw.swFetch(dynamicApi);
      assert.equal(res, null, `Dynamic route ${dynamicApi} must bypass service worker cache`);
    }
    const dataCache = sw.cacheStore.get(`${swCacheName}-data`);
    const cachedApiKeys = [...dataCache.keys()];
    assert.deepEqual(cachedApiKeys.sort(), ['/api/lines', '/api/search/stops?q=Mataro']);
    console.log('  ✓ dynamic /api/* routes bypass SW and never enter DATA_CACHE or CACHE_NAME');
  }

  // 4. WARM_LOCALE message validation and offline serving
  {
    const sw = createSwHarness();
    await sw.install();
    const fetchesBefore = sw.fetchedUrls.length;

    // Invalid / malicious payloads must be ignored
    for (const bad of ['fr', '../index.html', 'es?x=1', '', null, undefined, 123, ['es']]) {
      await sw.message({ type: 'WARM_LOCALE', lang: bad });
    }
    assert.equal(sw.fetchedUrls.length, fetchesBefore, 'invalid WARM_LOCALE payloads must not trigger fetches');

    // Already-cached ca must not re-fetch
    await sw.message({ type: 'WARM_LOCALE', lang: 'ca' });
    assert.equal(sw.fetchedUrls.length, fetchesBefore, 'already-cached ca locale must not re-fetch');

    // Valid es and en locales are warmed and served offline
    await sw.message({ type: 'WARM_LOCALE', lang: 'es' });
    await sw.message({ type: 'WARM_LOCALE', lang: 'en' });
    sw.setOnline(false);
    for (const code of ['es', 'en']) {
      const res = await sw.swFetch(`/js/i18n/${code}.js?v=${swVer}`);
      assert.equal(res.status, 200, `Warmed locale ${code} must return 200 offline`);
    }
    console.log('  ✓ WARM_LOCALE validates strictly against [ca, es, en] and caches non-Catalan bundles');
  }

  // 5. Client banner fallback when ArriboI18n is absent or returns raw key before load
  {
    const noI18n = createPwaClientHarness({ onLine: false, i18n: undefined });
    noI18n.windowObj.TransitPwa.init();
    assert.equal(noI18n.offlineBanner.textContent, 'Sense connexió · Les arribades no estan actualitzades. Els trajectes desats continuen disponibles.');
    assert.equal(noI18n.updateButton.textContent, 'Nova versió disponible · Actualitzar');

    let loaded = false;
    const rawKeyI18n = {
      lang: 'es',
      t(key) {
        if (!loaded) return key;
        if (key === 'pwa.offlineBanner') return 'Sin conexión';
        if (key === 'pwa.updateAvailable') return 'Nueva versión disponible';
        return key;
      }
    };
    const beforeLoad = createPwaClientHarness({ onLine: false, i18n: rawKeyI18n });
    beforeLoad.windowObj.TransitPwa.init();
    assert.ok(!beforeLoad.offlineBanner.textContent.startsWith('pwa.'), 'offline banner must never render raw pwa.* key');
    assert.ok(!beforeLoad.updateButton.textContent.startsWith('pwa.'), 'update banner must never render raw pwa.* key');
    assert.equal(beforeLoad.offlineBanner.textContent, 'Sense connexió · Les arribades no estan actualitzades. Els trajectes desats continuen disponibles.');

    loaded = true;
    beforeLoad.documentObj.dispatchEvent('arribo:lang');
    assert.equal(beforeLoad.offlineBanner.textContent, 'Sin conexión');
    assert.equal(beforeLoad.updateButton.textContent, 'Nueva versión disponible');
    console.log('  ✓ TransitPwa.init() renders Catalan fallback before dictionaries load and updates on arribo:lang');
  }

  // 6. Client WARM_LOCALE posting for non-Catalan locales (active worker & ready fallback)
  {
    const postedEs = [];
    const envEs = createPwaClientHarness({
      i18n: { lang: 'es', t: k => k },
      active: { postMessage(msg) { postedEs.push({ type: msg.type, lang: msg.lang }); } }
    });
    envEs.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedEs, [{ type: 'WARM_LOCALE', lang: 'es' }]);

    const postedEn = [];
    const envEn = createPwaClientHarness({
      i18n: { lang: 'en', t: k => k },
      active: null,
      readyPromise: Promise.resolve({ active: { postMessage(msg) { postedEn.push({ type: msg.type, lang: msg.lang }); } } })
    });
    envEn.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedEn, [{ type: 'WARM_LOCALE', lang: 'en' }]);

    const postedCa = [];
    const envCa = createPwaClientHarness({
      i18n: { lang: 'ca', t: k => k },
      active: { postMessage(msg) { postedCa.push({ type: msg.type, lang: msg.lang }); } }
    });
    envCa.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedCa, [], 'default Catalan locale must not post WARM_LOCALE');
    console.log('  ✓ TransitPwa posts WARM_LOCALE for active es/en locales and skips ca');
  }

  // 7. Resume update check on visibilitychange
  {
    const env = createPwaClientHarness({ updateReject: true });
    env.windowObj.TransitPwa.init();
    await flushMicrotasks();

    env.setHidden(true);
    env.documentObj.dispatchEvent('visibilitychange');
    assert.equal(env.updateCalls, 0, 'hidden tab must not call registration.update()');

    env.setHidden(false);
    env.documentObj.dispatchEvent('visibilitychange');
    await flushMicrotasks();
    assert.equal(env.updateCalls, 1, 'visible tab resume must call registration.update()');
    console.log('  ✓ visibilitychange calls registration.update() when visible and catches rejections');
  }

  // 8. Multi-tab update dismissal vs accepting tab reload on controllerchange
  {
    // Secondary (non-accepting) tab
    const secondary = createPwaClientHarness({ waiting: { postMessage() {} } });
    secondary.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.equal(secondary.updateButton.hidden, false, 'update button must be visible when waiting worker exists');

    secondary.registration.waiting = null;
    secondary.serviceWorker.dispatchEvent('controllerchange');
    assert.equal(secondary.updateButton.hidden, true, 'secondary tab must hide stale update button on controllerchange');
    assert.equal(secondary.reloadCalls, 0, 'secondary tab must not reload when it did not accept the update');

    // Accepting tab
    const skipMessages = [];
    const primary = createPwaClientHarness({ waiting: { postMessage(m) { skipMessages.push({ type: m.type }); } } });
    primary.windowObj.TransitPwa.init();
    await flushMicrotasks();
    primary.updateButton.click();
    await flushMicrotasks();
    assert.deepEqual(skipMessages, [{ type: 'SKIP_WAITING' }]);
    primary.registration.waiting = null;
    primary.serviceWorker.dispatchEvent('controllerchange');
    primary.serviceWorker.dispatchEvent('controllerchange');
    assert.equal(primary.reloadCalls, 1, 'accepting tab must reload exactly once on controllerchange');
    console.log('  ✓ controllerchange hides stale update button in secondary tabs and reloads accepting tab once');
  }

  // 9. /fonts (public/js/screens/sources/sources.js) initializes TransitPwa and persists theme via TransitUtils
  {
    const storageMap = new Map([['arribo_theme', 'light']]);
    const localStorageStub = {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); },
      removeItem(k) { storageMap.delete(k); }
    };

    const runFontsPage = () => {
      let pwaInitCalls = 0;
      let currentTheme = 'dark';
      const docListeners = new Map();
      const toggleListeners = [];
      const toggleBtn = {
        addEventListener(type, fn) {
          if (type === 'click') toggleListeners.push(fn);
        },
        click() {
          for (const fn of toggleListeners) fn();
        }
      };
      const sandbox = {
        console,
        localStorage: localStorageStub,
        matchMedia: () => ({ matches: false, addEventListener() {} }),
        document: {
          documentElement: {
            setAttribute(name, value) { if (name === 'data-theme') currentTheme = value; },
            getAttribute(name) { return name === 'data-theme' ? currentTheme : null; }
          },
          getElementById(id) { return id === 'btn-page-theme-toggle' ? toggleBtn : null; },
          addEventListener(type, fn) {
            if (!docListeners.has(type)) docListeners.set(type, []);
            docListeners.get(type).push(fn);
          }
        },
        fetch: () => Promise.resolve({ ok: true, json: () => Promise.resolve({ operators: [], lines: [] }) }),
        TransitPwa: { init() { pwaInitCalls++; } }
      };
      sandbox.window = sandbox;
      sandbox.globalThis = sandbox;
      vm.createContext(sandbox);
      fl.loadSharedUtils(sandbox);
      vm.runInContext(sourcesSrc, sandbox, { filename: fl.SOURCES_FILE });

      for (const fn of docListeners.get('DOMContentLoaded') || []) fn();
      return {
        getTheme: () => currentTheme,
        getPwaInitCalls: () => pwaInitCalls,
        clickToggle: () => toggleBtn.click()
      };
    };

    const firstLoad = runFontsPage();
    assert.equal(firstLoad.getPwaInitCalls(), 1, 'sources.js must call window.TransitPwa.init() on DOMContentLoaded');
    assert.equal(firstLoad.getTheme(), 'light', 'sources.js must restore saved light theme from localStorage[arribo_theme] on DOMContentLoaded');

    firstLoad.clickToggle();
    assert.equal(firstLoad.getTheme(), 'dark', 'clicking #btn-page-theme-toggle must switch data-theme from light to dark');
    assert.equal(storageMap.get('arribo_theme'), 'dark', 'clicking #btn-page-theme-toggle must persist dark theme to localStorage[arribo_theme]');

    firstLoad.clickToggle();
    assert.equal(firstLoad.getTheme(), 'light', 'clicking #btn-page-theme-toggle again must switch data-theme back to light');
    assert.equal(storageMap.get('arribo_theme'), 'light', 'clicking #btn-page-theme-toggle again must persist light theme to localStorage[arribo_theme]');

    const reload = runFontsPage();
    assert.equal(reload.getTheme(), 'light', 'reloading /fonts must preserve the persisted light theme');
    console.log(`  ✓ ${fl.SOURCES_FILE} calls TransitPwa.init() and restores/persists theme via TransitUtils`);
  }

  console.log('🎉 ALL PWA LIFECYCLE TESTS PASSED!');
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
