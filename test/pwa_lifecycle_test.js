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
const pwaSrc = fl.read(fl.PWA_FILE);
const swVer = swSrc.match(/const VERSION = '([^']+)';/)?.[1];
const swCacheName = swSrc.match(/const CACHE_NAME = '([^']+)';/)?.[1];

assert.ok(swVer, 'public/sw.js must define VERSION');
assert.ok(swCacheName, 'public/sw.js must define CACHE_NAME');

const EXPECTED_HOME_SHELL = [
  '/index.html',
  '/manifest.webmanifest',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
  `/css/base.css?v=${swVer}`,
  `/css/index.css?v=${swVer}`,
  ...[
    ...fl.SHARED_UTILS_FILES,
    ...fl.I18N_LOCALE_FILES('ca', ['common', 'main']),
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

const EXPECTED_OPTIONAL_SHELL = [
  '/plan.html',
  '/dades.html',
  '/fonts.html',
  '/sobre.html',
  `/css/plan.css?v=${swVer}`,
  `/css/dades.css?v=${swVer}`
];

const FORBIDDEN_STATIC_PRECACHE = [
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
  `/js/i18n/dades/ca.js?v=${swVer}`,
  `/js/i18n/plan/ca.js?v=${swVer}`,
  `/js/i18n/static/ca.js?v=${swVer}`,
  `/js/i18n/common/es.js?v=${swVer}`,
  `/js/i18n/main/es.js?v=${swVer}`,
  `/js/i18n/common/en.js?v=${swVer}`,
  `/js/i18n/main/en.js?v=${swVer}`
];

const FORBIDDEN_INSTALL_PRECACHE = FORBIDDEN_STATIC_PRECACHE.filter(
  asset => !EXPECTED_OPTIONAL_SHELL.includes(asset)
);

function createSwHarness({ initialCaches = {}, failUrl = null } = {}) {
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
  vm.runInContext(swSrc, sandbox, { filename: 'public/sw.js' });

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
  const children = [];
  return {
    tagName: tag.toUpperCase(),
    className: '',
    textContent: '',
    hidden: false,
    disabled: false,
    type: '',
    style: {},
    children,
    appendChild(child) {
      children.push(child);
      return child;
    },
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
    removeAttribute(k) { attrs.delete(k); },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(type, ev) {
      for (const fn of listeners.get(type) || []) fn(ev);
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
  updateReject = false,
  resizeObserverClass = undefined,
  elementsById = {},
  timers = undefined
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
    getElementById(id) { return elementsById[id] || null; },
    createElement(tag) { return createMockElement(tag); },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(type, ev) {
      const eventType = typeof type === 'string' ? type : type?.type;
      const eventObj = typeof type === 'string' ? ev : type;
      for (const fn of docListeners.get(eventType) || []) fn(eventObj);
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
    ResizeObserver: resizeObserverClass,
    setTimeout: timers ? timers.setTimeout : setTimeout,
    clearTimeout: timers ? timers.clearTimeout : clearTimeout,
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    dispatchEvent(type, ev) {
      const eventType = typeof type === 'string' ? type : type?.type;
      const eventObj = typeof type === 'string' ? ev : type;
      for (const fn of winListeners.get(eventType) || []) fn(eventObj);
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
    get updateButton() { return bodyChildren.find(el => el.className === 'update-banner'); },
    get dismissButton() { return bodyChildren.find(el => el.className === 'update-banner-dismiss'); },
    get langErrorNotice() { return bodyChildren.find(el => el.className === 'lang-error-notice'); }
  };
}

async function flushMicrotasks() {
  for (let i = 0; i < 6; i++) await Promise.resolve();
}

async function run() {
  console.log('🧪 Testing PWA precache atomicity and lifecycle hardening...');

  // 1. Cold offline boot of / and secondary routes immediately after install + activate upgrade
  {
    const evalCtx = { self: { addEventListener() {} } };
    vm.createContext(evalCtx);
    vm.runInContext(
      `${swSrc}\nthis.__STATIC__ = STATIC_SHELL_ASSETS; this.__OPTIONAL__ = OPTIONAL_SHELL_ASSETS;`,
      evalCtx,
      { filename: 'public/sw.js' }
    );
    const staticAssets = Array.from(evalCtx.__STATIC__);
    const optionalAssets = Array.from(evalCtx.__OPTIONAL__);
    assert.deepEqual(staticAssets, EXPECTED_HOME_SHELL, 'STATIC_SHELL_ASSETS must stay strictly scoped to the atomic home shell');
    assert.deepEqual(optionalAssets, EXPECTED_OPTIONAL_SHELL, 'OPTIONAL_SHELL_ASSETS must warm secondary HTML shells and CSS');
    for (const forbidden of FORBIDDEN_STATIC_PRECACHE) {
      assert.ok(!staticAssets.includes(forbidden), `Secondary asset must not be in STATIC_SHELL_ASSETS: ${forbidden}`);
    }

    const prevCacheName = 'arribo-mataro-cache-v253';
    const sw = createSwHarness({
      initialCaches: {
        [prevCacheName]: { '/index.html': new Response('prev-shell', { status: 200 }) }
      }
    });
    await sw.install();
    await sw.activate();
    assert.ok(!sw.cacheStore.has(prevCacheName), 'activate must delete previous arribo-mataro-cache-* version');

    const shell = sw.cacheStore.get(swCacheName);
    assert.ok(shell, `Expected shell cache ${swCacheName} after install`);
    const expectedTotal = EXPECTED_HOME_SHELL.length + EXPECTED_OPTIONAL_SHELL.length;
    assert.equal(shell.size, expectedTotal, `Expected ${expectedTotal} precached home + optional shell assets`);
    for (const forbidden of FORBIDDEN_INSTALL_PRECACHE) {
      assert.ok(!shell.has(forbidden), `Asset must not be precached on install: ${forbidden}`);
    }

    sw.setOnline(false);
    for (const route of ['/', '/plan', '/plan.html', '/com-anar-hi', '/dades', '/dades.html', '/fonts', '/fonts.html', '/sobre', '/sobre.html']) {
      const navRes = await sw.swFetch(route, 'navigate');
      assert.equal(navRes.status, 200, `Offline navigation to ${route} must return 200 immediately after install + activate`);
    }
    for (const asset of [...EXPECTED_HOME_SHELL, `/css/plan.css?v=${swVer}`, `/css/dades.css?v=${swVer}`]) {
      const res = await sw.swFetch(asset);
      assert.ok(res, `SW must respond to precached asset ${asset}`);
      assert.equal(res.status, 200, `Offline fetch for ${asset} must return 200`);
    }
    console.log(`  ✓ cold offline boot returns HTTP 200 for all ${EXPECTED_HOME_SHELL.length} home + ${EXPECTED_OPTIONAL_SHELL.length} optional assets and secondary routes`);
  }

  // 1b. Transient failure on any optional secondary asset must NOT abort SW install
  for (const failedOptional of ['/plan.html', `/css/plan.css?v=${swVer}`]) {
    const sw = createSwHarness({ failUrl: failedOptional });
    await sw.install();
    const shell = sw.cacheStore.get(swCacheName);
    for (const asset of EXPECTED_HOME_SHELL) {
      assert.ok(shell.has(asset), `core home asset ${asset} must remain cached when ${failedOptional} fails`);
    }
    assert.ok(!shell.has(failedOptional), `failed optional asset ${failedOptional} must be skipped`);
    const otherOptional = EXPECTED_OPTIONAL_SHELL.find(u => u !== failedOptional);
    assert.ok(shell.has(otherOptional), `other optional asset ${otherOptional} must still cache`);
  }
  console.log('  ✓ optional secondary asset failures are isolated and never abort core home-shell install');

  // 2. Atomic install rejects on any single failed asset and preserves previous cache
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
    console.log('  ✓ atomic install rejects on fetch failure and preserves previous cache');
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
    for (const badNs of ['common', [], ['../sw'], ['common', 'unknown'], [123]]) {
      await sw.message({ type: 'WARM_LOCALE', lang: 'es', namespaces: badNs });
    }
    assert.equal(sw.fetchedUrls.length, fetchesBefore, 'invalid WARM_LOCALE payloads must not trigger fetches');

    // Already-cached ca common+main must not re-fetch
    await sw.message({ type: 'WARM_LOCALE', lang: 'ca', namespaces: ['common', 'main'] });
    assert.equal(sw.fetchedUrls.length, fetchesBefore, 'already-cached ca locale must not re-fetch');

    // Valid es and en locales warm only requested namespaces and serve offline
    await sw.message({ type: 'WARM_LOCALE', lang: 'es', namespaces: ['common', 'plan'] });
    await sw.message({ type: 'WARM_LOCALE', lang: 'en', namespaces: ['common', 'static'] });
    sw.setOnline(false);
    for (const url of [
      `/js/i18n/common/es.js?v=${swVer}`,
      `/js/i18n/plan/es.js?v=${swVer}`,
      `/js/i18n/common/en.js?v=${swVer}`,
      `/js/i18n/static/en.js?v=${swVer}`
    ]) {
      const res = await sw.swFetch(url);
      assert.equal(res.status, 200, `Warmed namespace ${url} must return 200 offline`);
    }
    const unrequested = await sw.swFetch(`/js/i18n/dades/es.js?v=${swVer}`);
    assert.equal(unrequested.status, 503, 'Unrequested namespace must not be warmed');

    // Warming all allowed namespaces serves every es and en slice offline
    sw.setOnline(true);
    const allNamespaces = ['common', 'main', 'plan', 'dades', 'static'];
    await sw.message({ type: 'WARM_LOCALE', lang: 'es', namespaces: allNamespaces });
    await sw.message({ type: 'WARM_LOCALE', lang: 'en', namespaces: allNamespaces });
    sw.setOnline(false);
    for (const lang of ['es', 'en']) {
      for (const ns of allNamespaces) {
        const res = await sw.swFetch(`/js/i18n/${ns}/${lang}.js?v=${swVer}`);
        assert.equal(res.status, 200, `Warmed ${ns}/${lang} locale slice must return 200 offline`);
      }
    }
    console.log('  ✓ WARM_LOCALE validates strictly against [ca, es, en] + allowed namespaces and caches requested slices');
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
    const expectedAllNamespaces = ['common', 'main', 'plan', 'dades', 'static'];
    const postedEs = [];
    const envEs = createPwaClientHarness({
      i18n: { lang: 'es', namespaces: ['common', 'main'], t: k => k },
      active: { postMessage(msg) { postedEs.push({ type: msg.type, lang: msg.lang, namespaces: Array.from(msg.namespaces) }); } }
    });
    envEs.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedEs, [{ type: 'WARM_LOCALE', lang: 'es', namespaces: expectedAllNamespaces }]);

    const postedEn = [];
    const envEn = createPwaClientHarness({
      i18n: { lang: 'en', namespaces: ['common', 'main'], t: k => k },
      active: null,
      readyPromise: Promise.resolve({ active: { postMessage(msg) { postedEn.push({ type: msg.type, lang: msg.lang, namespaces: Array.from(msg.namespaces) }); } } })
    });
    envEn.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedEn, [{ type: 'WARM_LOCALE', lang: 'en', namespaces: expectedAllNamespaces }]);

    const postedCa = [];
    const envCa = createPwaClientHarness({
      i18n: { lang: 'ca', namespaces: ['common', 'main'], t: k => k },
      active: { postMessage(msg) { postedCa.push({ type: msg.type, lang: msg.lang, namespaces: msg.namespaces }); } }
    });
    envCa.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedCa, [], 'default Catalan locale must not post WARM_LOCALE');
    console.log('  ✓ TransitPwa posts WARM_LOCALE with all allowed namespaces for es/en and skips ca');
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

  // 9. Static info pages (/fonts, /sobre, ...) initialize TransitPwa and persist theme via TransitUtils
  for (const { route, script } of fl.STATIC_PAGE_INIT_SCRIPTS) {
    const pageSrc = fl.read(script);
    const storageMap = new Map([['arribo_theme', 'light']]);
    const localStorageStub = {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); },
      removeItem(k) { storageMap.delete(k); }
    };

    const runStaticPage = () => {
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
      vm.runInContext(pageSrc, sandbox, { filename: script });

      for (const fn of docListeners.get('DOMContentLoaded') || []) fn();
      return {
        getTheme: () => currentTheme,
        getPwaInitCalls: () => pwaInitCalls,
        clickToggle: () => toggleBtn.click()
      };
    };

    const firstLoad = runStaticPage();
    assert.equal(firstLoad.getPwaInitCalls(), 1, `${script} must call window.TransitPwa.init() on DOMContentLoaded`);
    assert.equal(firstLoad.getTheme(), 'light', `${script} must restore saved light theme from localStorage[arribo_theme] on DOMContentLoaded`);

    firstLoad.clickToggle();
    assert.equal(firstLoad.getTheme(), 'dark', `${script}: clicking #btn-page-theme-toggle must switch data-theme from light to dark`);
    assert.equal(storageMap.get('arribo_theme'), 'dark', `${script}: clicking #btn-page-theme-toggle must persist dark theme to localStorage[arribo_theme]`);

    firstLoad.clickToggle();
    assert.equal(firstLoad.getTheme(), 'light', `${script}: clicking #btn-page-theme-toggle again must switch data-theme back to light`);
    assert.equal(storageMap.get('arribo_theme'), 'light', `${script}: clicking #btn-page-theme-toggle again must persist light theme to localStorage[arribo_theme]`);

    const reload = runStaticPage();
    assert.equal(reload.getTheme(), 'light', `reloading ${route} must preserve the persisted light theme`);
    console.log(`  ✓ ${script} calls TransitPwa.init() and restores/persists theme via TransitUtils`);
  }

  // 10. applyUpdate() enters disabled busy state, deduplicates SKIP_WAITING, uses trilingual labels, and resets on timeout
  {
    const locales = [
      { lang: 'ca', updating: 'Actualitzant...', available: 'Nova versió disponible · Actualitzar' },
      { lang: 'es', updating: 'Actualizando...', available: 'Nueva versión disponible · Actualizar' },
      { lang: 'en', updating: 'Updating...', available: 'New version available · Update' }
    ];
    for (const loc of locales) {
      const scheduled = [];
      let nextTimerId = 1;
      const timers = {
        setTimeout(fn, ms) {
          const entry = { id: nextTimerId++, fn, ms, cleared: false };
          scheduled.push(entry);
          return entry.id;
        },
        clearTimeout(id) {
          const entry = scheduled.find(e => e.id === id);
          if (entry) entry.cleared = true;
        }
      };
      const skipMessages = [];
      const env = createPwaClientHarness({
        waiting: { postMessage(m) { skipMessages.push({ type: m.type }); } },
        i18n: {
          lang: loc.lang,
          t(key) {
            if (key === 'pwa.updating') return loc.updating;
            if (key === 'pwa.updateAvailable') return loc.available;
            return key;
          }
        },
        timers
      });
      env.windowObj.TransitPwa.init();
      await flushMicrotasks();

      assert.equal(env.updateButton.hidden, false);
      assert.equal(env.dismissButton.hidden, false);

      // Rapid repeat clicks send SKIP_WAITING only once and enter busy state immediately
      env.updateButton.click();
      env.updateButton.click();
      env.windowObj.TransitPwa.applyUpdate();
      assert.equal(env.updateButton.disabled, true, `${loc.lang}: update button must be disabled immediately`);
      assert.equal(env.updateButton.getAttribute('aria-busy'), 'true', `${loc.lang}: update button must set aria-busy="true"`);
      assert.equal(env.updateButton.textContent, loc.updating, `${loc.lang}: update button must show localized updating label`);
      assert.equal(env.dismissButton.hidden, true, `${loc.lang}: dismiss button must hide while updating`);

      await flushMicrotasks();
      assert.deepEqual(skipMessages, [{ type: 'SKIP_WAITING' }], `${loc.lang}: SKIP_WAITING must be sent only once`);

      // Simulate controllerchange never firing -> bounded timeout resets button
      const resetTimer = scheduled.find(e => !e.cleared && e.ms >= 1000);
      assert.ok(resetTimer, `${loc.lang}: bounded reset timeout must be scheduled`);
      resetTimer.fn();
      assert.equal(env.updateButton.disabled, false, `${loc.lang}: update button must re-enable after timeout`);
      assert.equal(env.updateButton.getAttribute('aria-busy'), null, `${loc.lang}: aria-busy must clear after timeout`);
      assert.equal(env.updateButton.textContent, loc.available, `${loc.lang}: update label must restore after timeout`);
      assert.equal(env.dismissButton.hidden, false, `${loc.lang}: dismiss button must reappear after timeout`);
    }
    console.log('  ✓ applyUpdate() disables button, sets aria-busy, hides dismiss, deduplicates SKIP_WAITING, and resets on timeout in ca/es/en');
  }

  // 11. ResizeObserver on update button re-syncs dismiss button position
  {
    const observed = [];
    let roCallback = null;
    class FakeResizeObserver {
      constructor(cb) { roCallback = cb; }
      observe(el) { observed.push(el); }
      disconnect() {}
    }
    const env = createPwaClientHarness({
      waiting: { postMessage() {} },
      resizeObserverClass: FakeResizeObserver
    });
    env.windowObj.TransitPwa.init();
    await flushMicrotasks();

    assert.equal(observed.length, 1, 'ResizeObserver must observe the update button');
    assert.equal(observed[0], env.updateButton);

    let rect = { right: 300, top: 500, width: 200, height: 36 };
    env.updateButton.getBoundingClientRect = () => rect;
    roCallback();
    assert.equal(env.dismissButton.style.left, '266px');
    assert.equal(env.dismissButton.style.top, '504px');

    rect = { right: 360, top: 480, width: 260, height: 40 };
    roCallback();
    assert.equal(env.dismissButton.style.left, '326px');
    assert.equal(env.dismissButton.style.top, '486px');
    console.log('  ✓ ResizeObserver on .update-banner keeps .update-banner-dismiss aligned');
  }

  // 12. Offline language switch failure renders transient dismissible notice
  {
    const scheduled = [];
    let nextTimerId = 1;
    const timers = {
      setTimeout(fn, ms) {
        const entry = { id: nextTimerId++, fn, ms, cleared: false };
        scheduled.push(entry);
        return entry.id;
      },
      clearTimeout(id) {
        const entry = scheduled.find(e => e.id === id);
        if (entry) entry.cleared = true;
      }
    };
    const env = createPwaClientHarness({
      onLine: false,
      i18n: {
        lang: 'ca',
        t(key) {
          if (key === 'pwa.langOfflineError') return "Cal connexió per canviar d'idioma.";
          if (key === 'pwa.dismissNotice') return "Tanca l'avís";
          return key;
        }
      },
      timers
    });
    env.windowObj.TransitPwa.init();

    const notice = env.langErrorNotice;
    assert.ok(notice, 'lang-error-notice element must be mounted');
    assert.equal(notice.hidden, true, 'lang-error-notice must start hidden');

    env.documentObj.dispatchEvent({
      type: 'arribo:lang-error',
      detail: { lang: 'en', currentLang: 'ca', message: "Cal connexió per canviar d'idioma." }
    });
    assert.equal(notice.hidden, false, 'arribo:lang-error must show lang-error-notice');
    assert.equal(notice.children[0].textContent, "Cal connexió per canviar d'idioma.");
    assert.equal(notice.children[1].getAttribute('aria-label'), "Tanca l'avís");

    // Manual dismiss hides immediately
    notice.children[1].click();
    assert.equal(notice.hidden, true, 'clicking dismiss must hide lang-error-notice');

    // Auto-hide timer hides notice when not manually dismissed
    env.documentObj.dispatchEvent({
      type: 'arribo:lang-error',
      detail: { lang: 'es', currentLang: 'ca', message: "Cal connexió per canviar d'idioma." }
    });
    assert.equal(notice.hidden, false);
    const activeTimer = scheduled.filter(e => !e.cleared).pop();
    assert.ok(activeTimer, 'auto-hide timer must be scheduled');
    activeTimer.fn();
    assert.equal(notice.hidden, true, 'lang-error-notice must auto-hide after timeout');
    console.log('  ✓ arribo:lang-error renders a transient, dismissible localized notice');
  }

  // 13. Online recovery retries ensureLeafletLoaded() and initializes unmounted maps without reload
  {
    const calls = [];
    const env = createPwaClientHarness({
      onLine: false,
      elementsById: { 'gps-gaps-map': {} }
    });
    env.windowObj.TransitUtils = {
      async ensureLeafletLoaded() {
        calls.push('ensureLeafletLoaded');
        env.windowObj.L = { map: () => ({}) };
        return true;
      }
    };
    env.windowObj.transitApp = {
      activeLineId: 'L1',
      currentTheme: 'dark',
      refreshAllData() { calls.push('transitApp.refreshAllData'); },
      refreshNetworkMap() { calls.push('transitApp.refreshNetworkMap'); },
      mapController: {
        map: null,
        initMap() {
          calls.push('TransitMap.initMap');
          this.map = { ok: true };
        }
      },
      networkMap: {
        map: null,
        initMap() {
          calls.push('NetworkMap.initMap');
          this.map = { ok: true };
        },
        setTheme() { calls.push('NetworkMap.setTheme'); }
      }
    };
    env.windowObj.planApp = {
      stopPolling() {},
      handleMapPickClick() {},
      mapController: {
        map: null,
        initMap() {
          calls.push('PlanTransitMap.initMap');
          this.map = { setView() { calls.push('PlanTransitMap.setView'); }, on() { calls.push('PlanTransitMap.onClick'); } };
        }
      }
    };
    env.windowObj.observatoriApp = {
      gpsGapMap: null,
      _gpsGapData: { cells: [] },
      ensureGpsGapMap() {
        calls.push('ObservatoriApp.ensureGpsGapMap');
        this.gpsGapMap = { ok: true };
        return this.gpsGapMap;
      },
      renderGpsGaps() { calls.push('ObservatoriApp.renderGpsGaps'); }
    };

    env.windowObj.TransitPwa.init();
    assert.deepEqual(calls, [], 'offline boot must not trigger online recovery');

    env.windowObj.navigator.onLine = true;
    env.windowObj.dispatchEvent('online');
    await flushMicrotasks();

    assert.ok(calls.includes('ensureLeafletLoaded'), 'online recovery must call ensureLeafletLoaded()');
    assert.ok(calls.includes('TransitMap.initMap'), 'online recovery must mount TransitMap');
    assert.ok(calls.includes('NetworkMap.initMap'), 'online recovery must mount NetworkMap');
    assert.ok(calls.includes('PlanTransitMap.initMap'), 'online recovery must mount planner TransitMap');
    assert.ok(calls.includes('ObservatoriApp.ensureGpsGapMap'), 'online recovery must mount Observatori GPS-gaps map');
    assert.ok(calls.includes('ObservatoriApp.renderGpsGaps'), 'online recovery must re-render loaded GPS-gaps data');
    console.log('  ✓ online recovery reloads Leaflet and initializes unmounted TransitMap, NetworkMap, planner, and Observatori maps');
  }

  console.log('🎉 ALL PWA LIFECYCLE TESTS PASSED!');
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
