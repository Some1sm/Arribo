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
  `/js/i18n/dades/ca.js?v=${swVer}`,
  `/js/i18n/plan/ca.js?v=${swVer}`,
  `/js/i18n/static/ca.js?v=${swVer}`,
  `/js/i18n/common/es.js?v=${swVer}`,
  `/js/i18n/main/es.js?v=${swVer}`,
  `/js/i18n/common/en.js?v=${swVer}`,
  `/js/i18n/main/en.js?v=${swVer}`
];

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
  return {
    tagName: tag.toUpperCase(),
    className: '',
    textContent: '',
    hidden: false,
    type: '',
    style: {},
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
  updateReject = false,
  requestAnimationFrame = undefined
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
    dispatchEvent(type) {
      for (const fn of regListeners.get(type) || []) fn();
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
    requestAnimationFrame,
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    dispatchEvent(type) {
      for (const fn of winListeners.get(type) || []) fn();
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
    get dismissButton() { return bodyChildren.find(el => el.className === 'update-banner-dismiss'); }
  };
}

async function flushMicrotasks() {
  for (let i = 0; i < 6; i++) await Promise.resolve();
}

async function run() {
  console.log('🧪 Testing PWA precache atomicity and lifecycle hardening...');

  // 1. Cold offline boot of / immediately after install
  {
    const sw = createSwHarness();
    await sw.install();
    const shell = sw.cacheStore.get(swCacheName);
    assert.ok(shell, `Expected shell cache ${swCacheName} after install`);
    assert.equal(shell.size, EXPECTED_HOME_SHELL.length, `Expected ${EXPECTED_HOME_SHELL.length} precached home assets`);
    for (const forbidden of FORBIDDEN_PRECACHE) {
      assert.ok(!shell.has(forbidden), `Secondary asset must not be precached: ${forbidden}`);
    }

    sw.setOnline(false);
    const navRes = await sw.swFetch('/', 'navigate');
    assert.equal(navRes.status, 200, 'Offline navigation to / must return 200 immediately after install');
    for (const asset of EXPECTED_HOME_SHELL) {
      const res = await sw.swFetch(asset);
      assert.ok(res, `SW must respond to precached asset ${asset}`);
      assert.equal(res.status, 200, `Offline fetch for ${asset} must return 200`);
    }
    console.log(`  ✓ cold offline boot of / returns HTTP 200 for all ${EXPECTED_HOME_SHELL.length} home shell assets and icons`);
  }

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
    console.log('  ✓ WARM_LOCALE validates strictly against [ca, es, en] + allowed namespaces and caches only requested slices');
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
      i18n: { lang: 'es', namespaces: ['common', 'plan'], t: k => k },
      active: { postMessage(msg) { postedEs.push({ type: msg.type, lang: msg.lang, namespaces: msg.namespaces }); } }
    });
    envEs.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedEs, [{ type: 'WARM_LOCALE', lang: 'es', namespaces: ['common', 'plan'] }]);

    const postedEn = [];
    const envEn = createPwaClientHarness({
      i18n: { lang: 'en', namespaces: ['common', 'static'], t: k => k },
      active: null,
      readyPromise: Promise.resolve({ active: { postMessage(msg) { postedEn.push({ type: msg.type, lang: msg.lang, namespaces: msg.namespaces }); } } })
    });
    envEn.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedEn, [{ type: 'WARM_LOCALE', lang: 'en', namespaces: ['common', 'static'] }]);

    const postedCa = [];
    const envCa = createPwaClientHarness({
      i18n: { lang: 'ca', namespaces: ['common', 'main'], t: k => k },
      active: { postMessage(msg) { postedCa.push({ type: msg.type, lang: msg.lang, namespaces: msg.namespaces }); } }
    });
    envCa.windowObj.TransitPwa.init();
    await flushMicrotasks();
    assert.deepEqual(postedCa, [], 'default Catalan locale must not post WARM_LOCALE');
    console.log('  ✓ TransitPwa posts WARM_LOCALE with active namespaces for es/en and skips ca');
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

  // 8b. Update banner dismiss button: creation, aria-label localization, syncDismissPos, resize/lang/rAF, worker suppression & re-display
  {
    let lang = 'ca';
    const labelsByLang = {
      ca: {
        'pwa.updateAvailable': 'Nova versió disponible · Actualitzar',
        'pwa.dismissUpdate': "Amaga l'avís d'actualització",
        'pwa.offlineBanner': 'Sense connexió'
      },
      en: {
        'pwa.updateAvailable': 'New version available · Update',
        'pwa.dismissUpdate': 'Dismiss update notice',
        'pwa.offlineBanner': 'Offline'
      }
    };
    const i18n = {
      get lang() { return lang; },
      t(key) { return labelsByLang[lang][key] || key; }
    };

    const rafQueue = [];
    const workerListeners = new Map();
    const makeWorker = (id) => ({
      id,
      postMessage() {},
      addEventListener(type, fn) {
        if (!workerListeners.has(id)) workerListeners.set(id, new Map());
        const m = workerListeners.get(id);
        if (!m.has(type)) m.set(type, []);
        m.get(type).push(fn);
      },
      dispatchEvent(type) {
        for (const fn of workerListeners.get(id)?.get(type) || []) fn();
      }
    });

    const workerA = makeWorker('sw-v1');
    const h = createPwaClientHarness({
      onLine: true,
      i18n,
      waiting: null,
      requestAnimationFrame(fn) { rafQueue.push(fn); }
    });

    h.windowObj.TransitPwa.init();
    await flushMicrotasks();

    // Button creation, initial hidden state, fallback/localized aria-label
    assert.ok(h.dismissButton, 'init() must append .update-banner-dismiss button');
    assert.equal(h.dismissButton.type, 'button');
    assert.equal(h.dismissButton.textContent, '×');
    assert.equal(h.dismissButton.hidden, true, 'dismiss button starts hidden when no waiting worker');
    assert.equal(h.dismissButton.getAttribute('aria-label'), "Amaga l'avís d'actualització");

    // No-op when hidden: resize must not touch style
    let rect = { right: 320, top: 640, height: 40, width: 280 };
    h.updateButton.getBoundingClientRect = () => rect;
    h.windowObj.dispatchEvent('resize');
    assert.equal(h.dismissButton.style.left, undefined, 'syncDismissPos must no-op while dismiss button is hidden');

    // No-op when rect has zero width
    h.registration.waiting = workerA;
    h.registration.dispatchEvent('updatefound');
    assert.equal(h.updateButton.hidden, false);
    assert.equal(h.dismissButton.hidden, false);
    assert.equal(rafQueue.length, 1, 'inspect() must schedule syncDismissPos via requestAnimationFrame when available');

    rect = { right: 320, top: 640, height: 40, width: 0 };
    rafQueue.shift()();
    assert.equal(h.dismissButton.style.left, undefined, 'syncDismissPos must no-op when update banner width is 0');

    // Valid rect via resize positions dismiss button precisely
    rect = { right: 320.4, top: 640.2, height: 41, width: 280 };
    h.windowObj.dispatchEvent('resize');
    assert.equal(h.dismissButton.style.left, `${Math.round(320.4 - 34)}px`);
    assert.equal(h.dismissButton.style.top, `${Math.round(640.2 + (41 - 28) / 2)}px`);
    assert.equal(h.dismissButton.style.bottom, 'auto');
    assert.equal(h.dismissButton.style.right, 'auto');
    assert.equal(h.dismissButton.style.transform, 'none');

    // Language change updates aria-label and repositions when visible
    lang = 'en';
    rect = { right: 410, top: 500, height: 36, width: 300 };
    h.documentObj.dispatchEvent('arribo:lang');
    assert.equal(h.dismissButton.getAttribute('aria-label'), 'Dismiss update notice');
    assert.equal(h.dismissButton.style.left, `${Math.round(410 - 34)}px`);
    assert.equal(h.dismissButton.style.top, `${Math.round(500 + (36 - 28) / 2)}px`);

    // Clicking dismiss hides both update banner and dismiss button and suppresses same worker
    h.dismissButton.click();
    assert.equal(h.updateButton.hidden, true, 'dismiss click must hide update banner');
    assert.equal(h.dismissButton.hidden, true, 'dismiss click must hide dismiss button');

    // Subsequent inspect() for the same waiting worker keeps banner suppressed
    h.setHidden(false);
    h.documentObj.dispatchEvent('visibilitychange');
    h.registration.dispatchEvent('updatefound');
    workerA.dispatchEvent('statechange');
    assert.equal(h.updateButton.hidden, true, 'same waiting worker must remain suppressed after dismiss');
    assert.equal(h.dismissButton.hidden, true, 'dismiss button must remain hidden for dismissed worker');

    // New waiting worker re-displays banner & dismiss button and schedules repositioning via rAF
    const workerB = makeWorker('sw-v2');
    h.registration.waiting = workerB;
    rect = { right: 500, top: 700, height: 44, width: 310 };
    h.registration.dispatchEvent('updatefound');
    assert.equal(h.updateButton.hidden, false, 'new waiting worker must re-display update banner');
    assert.equal(h.dismissButton.hidden, false, 'new waiting worker must re-display dismiss button');
    assert.equal(rafQueue.length, 1, 'new waiting worker inspect() must schedule rAF syncDismissPos');
    rafQueue.shift()();
    assert.equal(h.dismissButton.style.left, `${Math.round(500 - 34)}px`);
    assert.equal(h.dismissButton.style.top, `${Math.round(700 + (44 - 28) / 2)}px`);

    // Synchronous fallback when requestAnimationFrame is absent & fallback aria-label without ArriboI18n
    const syncH = createPwaClientHarness({ onLine: true, i18n: undefined, waiting: makeWorker('sw-sync') });
    syncH.windowObj.TransitPwa.init();
    assert.equal(syncH.dismissButton.getAttribute('aria-label'), "Amaga l'avís d'actualització");
    syncH.updateButton.getBoundingClientRect = () => ({ right: 200, top: 100, height: 32, width: 180 });
    await flushMicrotasks();
    assert.equal(syncH.updateButton.hidden, false);
    assert.equal(syncH.dismissButton.hidden, false);
    assert.equal(syncH.dismissButton.style.left, `${Math.round(200 - 34)}px`);
    assert.equal(syncH.dismissButton.style.top, `${Math.round(100 + (32 - 28) / 2)}px`);

    console.log('  ✓ update-banner dismiss button positions on resize/lang/rAF, suppresses dismissed worker, and re-shows for new worker');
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

  console.log('🎉 ALL PWA LIFECYCLE TESTS PASSED!');
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
