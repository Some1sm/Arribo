'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function flushMicrotasks(rounds = 8) {
  for (let i = 0; i < rounds; i++) {
    await new Promise(resolve => setImmediate(resolve));
  }
}

function makeSelectEl(initialOptions = []) {
  const attrs = new Map();
  const listeners = new Map();
  let html = '';
  let options = [...initialOptions];
  const sel = {
    value: '',
    title: '',
    get options() {
      return options;
    },
    get innerHTML() {
      return html;
    },
    set innerHTML(v) {
      html = String(v ?? '');
      options = [...html.matchAll(/<option\s+value="([^"]*)">([^<]*)<\/option>/g)].map(m => ({
        value: m[1],
        textContent: m[2]
      }));
    },
    setAttribute(k, v) {
      attrs.set(k, String(v));
    },
    getAttribute(k) {
      return attrs.has(k) ? attrs.get(k) : null;
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(type) {
      const ev = typeof type === 'string' ? { type, target: sel } : type;
      for (const fn of [...(listeners.get(ev.type) || [])]) fn(ev);
    }
  };
  return sel;
}

function createI18nHarness(opts = {}) {
  const dicts = {
    ca: { 'list.and': 'i', 'lang.label': 'Idioma', 'sample.title': 'Hola {name}' },
    es: { 'list.and': 'y', 'lang.label': 'Idioma ES', 'sample.title': 'Hola ES {name}' },
    en: { 'list.and': 'and', 'lang.label': 'Language', 'sample.title': 'Hello {name}' },
    ...(opts.dicts || {})
  };
  const preloaded = opts.preloaded || { ca: dicts.ca };
  const storage = new Map();
  if (opts.storedLang) storage.set('arribo_lang', opts.storedLang);

  const appendedScripts = [];
  const docListeners = new Map();
  const langEvents = [];
  const pickers = opts.pickers || [];
  const staticEls = opts.staticEls || [];

  const documentObj = {
    readyState: opts.readyState || 'complete',
    currentScript: { getAttribute: () => '/js/i18n/i18n.js?v=test1' },
    documentElement: { lang: 'ca' },
    head: {
      appendChild(script) {
        appendedScripts.push(script);
        return script;
      }
    },
    createElement(tag) {
      return { tagName: tag.toUpperCase(), src: '', async: false, onload: null, onerror: null };
    },
    querySelector(sel) {
      if (sel.includes('/js/i18n/i18n.js')) return { getAttribute: () => '/js/i18n/i18n.js?v=test1' };
      return null;
    },
    querySelectorAll(sel) {
      if (sel === 'select[data-lang-picker]') return pickers;
      if (sel === '[data-i18n]') return staticEls.filter(el => el.dataset?.i18n !== undefined);
      if (sel === '[data-i18n-placeholder]') return staticEls.filter(el => el.dataset?.i18nPlaceholder !== undefined);
      if (sel === '[data-i18n-title]') return staticEls.filter(el => el.dataset?.i18nTitle !== undefined);
      if (sel === '[data-i18n-aria-label]') return staticEls.filter(el => el.dataset?.i18nAriaLabel !== undefined);
      return [];
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      if (ev.type === 'arribo:lang') langEvents.push(ev.detail.lang);
      for (const fn of [...(docListeners.get(ev.type) || [])]) fn(ev);
    }
  };

  const sandbox = {
    document: documentObj,
    localStorage: {
      getItem(k) { return storage.has(k) ? storage.get(k) : null; },
      setItem(k, v) { storage.set(k, String(v)); }
    },
    navigator: {
      languages: opts.languages || ['ca-ES'],
      language: opts.language || 'ca-ES'
    },
    CustomEvent: class CustomEvent {
      constructor(type, init = {}) {
        this.type = type;
        this.detail = init.detail;
      }
    },
    __ARRIBO_I18N_DICTS__: { ...preloaded },
    Promise,
    Array,
    Object,
    String,
    Boolean,
    RegExp,
    window: null
  };
  sandbox.window = sandbox;

  vm.createContext(sandbox);
  fl.runFilesInContext([fl.I18N_ENGINE_FILE], sandbox);

  function finishScript(script, { ok = true, register = true } = {}) {
    const match = script.src.match(/\/js\/i18n\/(?:common|main|dades|plan|static)\/(ca|es|en)\.js/);
    const code = match ? match[1] : null;
    if (ok) {
      if (register && code && dicts[code]) {
        sandbox.ArriboI18n._register(code, dicts[code]);
      }
      if (typeof script.onload === 'function') script.onload();
    } else if (typeof script.onerror === 'function') {
      script.onerror();
    }
  }

  return {
    sandbox,
    I18n: sandbox.ArriboI18n,
    appendedScripts,
    langEvents,
    storage,
    documentObj,
    pickers,
    finishScript
  };
}

function createUtilsHarness(opts = {}) {
  let now = opts.startNow ?? 1700000000000;
  const fetchCalls = [];
  const storage = new Map(Object.entries(opts.initialStorage || {}));
  const headChildren = [];
  const docAttrs = new Map();
  const docElementsById = new Map();
  let storageThrows = Boolean(opts.storageThrows);
  let preferLight = Boolean(opts.preferLight);

  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(now);
      else super(...args);
    }
    static now() {
      return now;
    }
  }

  function makeStyleEl(tag) {
    const el = {
      tagName: tag.toUpperCase(),
      _id: '',
      textContent: '',
      get id() { return this._id; },
      set id(v) {
        this._id = String(v);
        if (this._id) docElementsById.set(this._id, this);
      }
    };
    return el;
  }

  const documentObj = {
    documentElement: {
      setAttribute(k, v) { docAttrs.set(k, String(v)); },
      getAttribute(k) { return docAttrs.has(k) ? docAttrs.get(k) : null; }
    },
    head: {
      children: headChildren,
      appendChild(el) {
        headChildren.push(el);
        if (el.id) docElementsById.set(el.id, el);
        return el;
      }
    },
    getElementById(id) {
      return docElementsById.has(id) ? docElementsById.get(id) : null;
    },
    createElement(tag) {
      return makeStyleEl(tag);
    },
    addEventListener() {},
    removeEventListener() {}
  };

  function defaultFetch(url) {
    const d = deferred();
    const rec = {
      url: String(url),
      resolveJson(data, { ok = true, status = 200 } = {}) {
        d.resolve({ ok, status, json: async () => data });
      },
      resolveRaw(res) {
        d.resolve(res);
      },
      rejectWith(err) {
        d.reject(err);
      }
    };
    fetchCalls.push(rec);
    return d.promise;
  }

  const sandbox = {
    Date: FakeDate,
    Math,
    JSON,
    Map,
    Set,
    Array,
    Object,
    String,
    Number,
    Boolean,
    RegExp,
    Promise,
    Error,
    TypeError,
    isNaN,
    parseInt,
    encodeURIComponent,
    AbortController,
    setTimeout,
    clearTimeout,
    document: documentObj,
    navigator: { onLine: true },
    localStorage: {
      getItem(k) {
        if (storageThrows) throw new Error('storage disabled');
        return storage.has(k) ? storage.get(k) : null;
      },
      setItem(k, v) {
        if (storageThrows) throw new Error('storage disabled');
        storage.set(k, String(v));
      }
    },
    matchMedia(query) {
      return {
        matches: query === '(prefers-color-scheme: light)' ? preferLight : false,
        addEventListener() {}
      };
    },
    fetch: opts.noFetch ? undefined : (opts.fetchImpl || defaultFetch),
    addEventListener() {},
    removeEventListener() {},
    window: null
  };
  sandbox.window = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);

  return {
    sandbox,
    TransitUtils: sandbox.TransitUtils,
    fetchCalls,
    storage,
    docAttrs,
    headChildren,
    documentObj,
    advanceNow(ms) { now += ms; },
    setNow(ts) { now = ts; },
    setStorageThrows(flag) { storageThrows = flag; },
    setPreferLight(flag) { preferLight = flag; }
  };
}

// ============================================================================
// PART A: public/js/i18n/i18n.js concurrency, race guards, list, mountPickers
// ============================================================================

async function testI18nPendingLoadsDeduplication() {
  const h = createI18nHarness();
  await h.I18n.ready;
  assert.equal(h.I18n.lang, 'ca');
  assert.equal(h.appendedScripts.length, 0);

  const p1 = h.I18n.setLang('es');
  const p2 = h.I18n.setLang('es');
  assert.equal(h.appendedScripts.length, 1, 'Concurrent setLang for same unloaded locale must append only one script');
  assert.equal(h.appendedScripts[0].src, '/js/i18n/common/es.js?v=test1');

  h.finishScript(h.appendedScripts[0], { ok: true });
  await Promise.all([p1, p2]);

  assert.equal(h.I18n.lang, 'es');
  assert.deepEqual(h.langEvents, ['es'], 'Only the latest sequence commits and emits arribo:lang once');
}

async function testI18nSwitchSeqOutOfOrderRaceGuard() {
  const sampleEl = { dataset: { i18n: 'sample.title' }, textContent: 'Original CA' };
  const h = createI18nHarness({ staticEls: [sampleEl] });
  await h.I18n.ready;

  // Start slow switch to es (#1), then faster switch to en (#2)
  const pEs = h.I18n.setLang('es');
  const pEn = h.I18n.setLang('en');
  assert.equal(h.appendedScripts.length, 2);
  const [esScript, enScript] = h.appendedScripts;

  // Resolve #2 (en) first
  h.finishScript(enScript, { ok: true });
  await pEn;
  assert.equal(h.I18n.lang, 'en');
  assert.equal(sampleEl.textContent, 'Hello {name}');
  assert.deepEqual(h.langEvents, ['en']);

  // Now resolve stale #1 (es): switchSeq mismatch must discard commit
  h.finishScript(esScript, { ok: true });
  await pEs;
  assert.equal(h.I18n.lang, 'en', 'Stale es load must not overwrite newer en selection');
  assert.equal(sampleEl.textContent, 'Hello {name}');
  assert.deepEqual(h.langEvents, ['en'], 'Stale es load must not emit arribo:lang');

  // Verify sync-cached switch to a different locale also invalidates an in-flight async load
  const h2 = createI18nHarness({
    preloaded: {
      ca: { 'list.and': 'i', 'lang.label': 'Idioma' },
      en: { 'list.and': 'and', 'lang.label': 'Language' }
    }
  });
  await h2.I18n.ready;
  const pSlowEs = h2.I18n.setLang('es');
  assert.equal(h2.appendedScripts.length, 1);
  // Switch to already-cached en synchronously (advances switchSeq)
  h2.I18n.setLang('en');
  assert.equal(h2.I18n.lang, 'en');
  h2.finishScript(h2.appendedScripts[0], { ok: true });
  await pSlowEs;
  assert.equal(h2.I18n.lang, 'en', 'Sync switch to cached en must invalidate earlier in-flight es');
  assert.deepEqual(h2.langEvents, ['en']);
}

async function testI18nSetLangLoadFailureRecovery() {
  const picker = makeSelectEl();
  const h = createI18nHarness({ pickers: [picker] });
  await h.I18n.ready;
  assert.equal(picker.value, 'ca');

  // Simulate user changing picker to es, then script failing via onerror
  picker.value = 'es';
  const pFail = h.I18n.setLang('es');
  assert.equal(h.appendedScripts.length, 1);
  h.finishScript(h.appendedScripts[0], { ok: false });
  await pFail;

  assert.equal(h.I18n.lang, 'ca', 'Failed load keeps current language');
  assert.equal(picker.value, 'ca', 'Failed load resets picker value via mountPickers');
  assert.deepEqual(h.langEvents, [], 'Failed load must not emit arribo:lang');

  // Simulate onload without _register() calling into STRINGS (also fails)
  picker.value = 'es';
  const pNoDict = h.I18n.setLang('es');
  assert.equal(h.appendedScripts.length, 2, 'Failed load must clear pendingLoads so retry fetches again');
  h.finishScript(h.appendedScripts[1], { ok: true, register: false });
  await pNoDict;
  assert.equal(h.I18n.lang, 'ca');
  assert.equal(picker.value, 'ca');

  // Third attempt succeeds cleanly
  const pRetry = h.I18n.setLang('es');
  assert.equal(h.appendedScripts.length, 3);
  h.finishScript(h.appendedScripts[2], { ok: true, register: true });
  await pRetry;
  assert.equal(h.I18n.lang, 'es');
  assert.equal(picker.value, 'es');
  assert.deepEqual(h.langEvents, ['es']);
}

async function testI18nListFormatting() {
  const h = createI18nHarness({
    preloaded: {
      ca: { 'list.and': 'i', 'lang.label': 'Idioma' },
      es: { 'list.and': 'y', 'lang.label': 'Idioma ES' },
      en: { 'list.and': 'and', 'lang.label': 'Language' }
    }
  });
  await h.I18n.ready;

  assert.equal(h.I18n.list([]), '');
  assert.equal(h.I18n.list([null, '', undefined]), '');
  assert.equal(h.I18n.list(['L1']), 'L1');
  assert.equal(h.I18n.list(['L1', 'L2']), 'L1 i L2');
  assert.equal(h.I18n.list(['L1', '', 'L2', 'L3']), 'L1, L2 i L3');

  h.I18n.setLang('es');
  assert.equal(h.I18n.list(['L1', 'L2', 'L3']), 'L1, L2 y L3');

  h.I18n.setLang('en');
  assert.equal(h.I18n.list(['L1', 'L2']), 'L1 and L2');
  assert.equal(h.I18n.list(['L1', 'L2', 'L3']), 'L1, L2 and L3');
}

async function testI18nMountPickersWiring() {
  const picker1 = makeSelectEl();
  const picker2 = makeSelectEl();
  const h = createI18nHarness({
    pickers: [picker1, picker2],
    preloaded: {
      ca: { 'list.and': 'i', 'lang.label': 'Idioma' },
      en: { 'list.and': 'and', 'lang.label': 'Language' }
    }
  });
  await h.I18n.ready;

  assert.deepEqual(
    picker1.options.map(o => [o.value, o.textContent]),
    [['ca', 'CA'], ['es', 'ES'], ['en', 'EN']]
  );
  assert.equal(picker1.value, 'ca');
  assert.equal(picker1.getAttribute('aria-label'), 'Idioma');
  assert.equal(picker1.title, 'Idioma');

  // Re-mounting must not duplicate options or listeners
  h.I18n.mountPickers();
  assert.equal(picker1.options.length, 3);

  // Triggering change event on picker1 switches language and syncs picker2
  picker1.value = 'en';
  picker1.dispatchEvent('change');
  assert.equal(h.I18n.lang, 'en');
  assert.equal(picker2.value, 'en');
  assert.equal(picker2.getAttribute('aria-label'), 'Language');
  assert.equal(picker2.title, 'Language');
  assert.deepEqual(h.langEvents, ['en']);
}

// ============================================================================
// PART B: public/js/shared/utils.js async fetch coordinator & helpers
// ============================================================================

async function testUtilsAwaitWithSignalAndAbortHandling() {
  const h = createUtilsHarness();

  // 1. Pre-aborted signal rejects immediately with AbortError and never calls fetch
  const preCtrl = new AbortController();
  preCtrl.abort();
  await assert.rejects(
    () => h.TransitUtils.fetchLines({ signal: preCtrl.signal }),
    err => err && err.name === 'AbortError'
  );
  assert.equal(h.fetchCalls.length, 0, 'Pre-aborted signal must not invoke fetch');

  // 2. Mid-flight abort rejects only the aborted caller; concurrent caller still resolves
  const ctrlA = new AbortController();
  const ctrlB = new AbortController();
  const pA = h.TransitUtils.fetchLines({ signal: ctrlA.signal });
  const pB = h.TransitUtils.fetchLines({ signal: ctrlB.signal });
  assert.equal(h.fetchCalls.length, 1, 'Concurrent callers share one in-flight fetch');

  ctrlA.abort();
  await assert.rejects(() => pA, err => err && err.name === 'AbortError');

  const payload = { lines: [{ id: '1', code: 'L1' }] };
  h.fetchCalls[0].resolveJson(payload);
  const resB = await pB;
  assert.deepEqual(resB, payload, 'Non-aborted caller still resolves from shared in-flight fetch');

  // Aborting ctrlB after settlement has no effect and triggers no unhandled rejections
  ctrlB.abort();
  await flushMicrotasks();
}

async function testUtilsFetchSharedJsonDedupTtlForceAndEviction() {
  const h = createUtilsHarness();

  // Concurrent deduplication (3 callers -> 1 network request)
  const p1 = h.TransitUtils.fetchLines();
  const p2 = h.TransitUtils.fetchLines();
  const p3 = h.TransitUtils.fetchLines();
  assert.equal(h.fetchCalls.length, 1);
  assert.equal(h.fetchCalls[0].url, '/api/lines');

  const linesV1 = { lines: [{ id: '1' }] };
  h.fetchCalls[0].resolveJson(linesV1);
  const [r1, r2, r3] = await Promise.all([p1, p2, p3]);
  assert.deepEqual(r1, linesV1);
  assert.deepEqual(r2, linesV1);
  assert.deepEqual(r3, linesV1);

  // TTL cache hit (within 60000 ms for fetchLines)
  h.advanceNow(59000);
  const rCached = await h.TransitUtils.fetchLines();
  assert.deepEqual(rCached, linesV1);
  assert.equal(h.fetchCalls.length, 1, 'Within TTL must hit cache without refetching');

  // force: true bypasses valid TTL cache
  const pForced = h.TransitUtils.fetchLines({ force: true });
  assert.equal(h.fetchCalls.length, 2, 'force: true must trigger a new fetch');
  const linesV2 = { lines: [{ id: '2' }] };
  h.fetchCalls[1].resolveJson(linesV2);
  assert.deepEqual(await pForced, linesV2);

  // Expiry after TTL triggers fresh fetch
  h.advanceNow(60001);
  const pExpired = h.TransitUtils.fetchLines();
  assert.equal(h.fetchCalls.length, 3);
  // Non-OK response returns null and evicts cache entry
  h.fetchCalls[2].resolveJson({ error: 'down' }, { ok: false, status: 503 });
  assert.equal(await pExpired, null);

  // Because null was evicted, next call immediately refetches
  const pAfterNull = h.TransitUtils.fetchLines();
  assert.equal(h.fetchCalls.length, 4);
  h.fetchCalls[3].resolveJson(null, { ok: true, status: 200 });
  assert.equal(await pAfterNull, null);

  // Error rejection evicts cache entry so next call refetches
  const pErr = h.TransitUtils.fetchLines();
  assert.equal(h.fetchCalls.length, 5);
  h.fetchCalls[4].rejectWith(new Error('network down'));
  await assert.rejects(() => pErr, /network down/);

  const pRecovered = h.TransitUtils.fetchLines();
  assert.equal(h.fetchCalls.length, 6);
  const linesV3 = { lines: [{ id: '3' }] };
  h.fetchCalls[5].resolveJson(linesV3);
  assert.deepEqual(await pRecovered, linesV3);

  // Synchronous throw from fetch is returned as rejected promise without poisoning cache
  const hSyncErr = createUtilsHarness({
    fetchImpl() {
      throw new Error('sync fetch boom');
    }
  });
  await assert.rejects(() => hSyncErr.TransitUtils.fetchLines(), /sync fetch boom/);

  // Missing global.fetch resolves to null
  const hNoFetch = createUtilsHarness({ noFetch: true });
  assert.equal(await hNoFetch.TransitUtils.fetchLines(), null);
}

async function testUtilsFetchMoventisSummary() {
  const h = createUtilsHarness();

  // Default 24h + invalid hours fallback to 24h share same cache key
  const p24 = h.TransitUtils.fetchMoventisSummary();
  const pZero = h.TransitUtils.fetchMoventisSummary(0);
  assert.equal(h.fetchCalls.length, 1);
  assert.equal(h.fetchCalls[0].url, '/api/moventis?hours=24&includeVehicles=false');
  h.fetchCalls[0].resolveJson({ ok: true, hours: 24 });
  assert.deepEqual(await p24, { ok: true, hours: 24 });
  assert.deepEqual(await pZero, { ok: true, hours: 24 });

  // Different hours uses distinct cache key
  const p48 = h.TransitUtils.fetchMoventisSummary(48);
  assert.equal(h.fetchCalls.length, 2);
  assert.equal(h.fetchCalls[1].url, '/api/moventis?hours=48&includeVehicles=false');
  h.fetchCalls[1].resolveJson({ ok: true, hours: 48 });
  assert.deepEqual(await p48, { ok: true, hours: 48 });

  // TTL is 15000 ms for Moventis summary
  h.advanceNow(15001);
  const p48Fresh = h.TransitUtils.fetchMoventisSummary(48);
  assert.equal(h.fetchCalls.length, 3);
  h.fetchCalls[2].resolveJson({ ok: true, hours: 48, fresh: true });
  assert.deepEqual(await p48Fresh, { ok: true, hours: 48, fresh: true });
}

function testUtilsSafeUrl() {
  const { TransitUtils } = createUtilsHarness();

  assert.equal(TransitUtils.safeUrl('https://example.org/a?x=1&y=2'), 'https://example.org/a?x=1&amp;y=2');
  assert.equal(TransitUtils.safeUrl('  http://example.org/info  '), 'http://example.org/info');
  assert.equal(TransitUtils.safeUrl('/dades?line=1&tab="a"'), '/dades?line=1&amp;tab=&quot;a&quot;');

  assert.equal(TransitUtils.safeUrl('javascript:alert(1)'), '#');
  assert.equal(TransitUtils.safeUrl('JAVASCRIPT:void(0)'), '#');
  assert.equal(TransitUtils.safeUrl('data:text/html,<script>alert(1)</script>'), '#');
  assert.equal(TransitUtils.safeUrl('//evil.example/phish'), '#');
  assert.equal(TransitUtils.safeUrl('ftp://files.example/a'), '#');
  assert.equal(TransitUtils.safeUrl(''), '#');
  assert.equal(TransitUtils.safeUrl(null), '#');
}

function testUtilsApplyLineColors() {
  const h = createUtilsHarness();
  const { TransitUtils } = h;

  // Non-array input is a no-op
  TransitUtils.applyLineColors(null);
  assert.equal(h.headChildren.length, 0);

  TransitUtils.applyLineColors([
    { id: '1', color: '#000000', textColor: '#ffffff' },
    { id: '7', color: '#00ffff', textColor: '#ffffff' }, // poor contrast preferred ink -> falls back to #111315
    { id: 'R1', agencyId: 'renfe_rodalies', color: '#78be20' },
    { id: 'bad', color: 'rgb(1,2,3)' }, // non-hex skipped
    { id: 'quote"id\nx', agencyId: 'op', color: '#123' }
  ]);

  assert.equal(h.headChildren.length, 1);
  const styleEl = h.documentObj.getElementById('arribo-line-colors');
  assert.ok(styleEl);
  assert.match(styleEl.textContent, /\[data-line="mataro:1"\]\{--line-color:#000000;--line-ink:#ffffff\}/);
  assert.match(styleEl.textContent, /\[data-line="mataro:7"\]\{--line-color:#00ffff;--line-ink:#111315\}/);
  assert.match(styleEl.textContent, /\[data-line="renfe_rodalies:R1"\]\{--line-color:#78be20;--line-ink:#111315\}/);
  assert.ok(!styleEl.textContent.includes('mataro:bad'), 'Non-hex colors must be skipped');
  assert.match(styleEl.textContent, /\[data-line="op:quote\\"id x"\]\{--line-color:#123;--line-ink:#ffffff\}/);

  // Calling again updates existing <style> element in place
  TransitUtils.applyLineColors([{ id: '2', color: '#ff0000' }]);
  assert.equal(h.headChildren.length, 1);
  assert.equal(styleEl.textContent, '[data-line="mataro:2"]{--line-color:#ff0000;--line-ink:#111315}');
}

function testUtilsTimeHelpers() {
  const { TransitUtils } = createUtilsHarness();

  assert.equal(TransitUtils.timeStringToSeconds('00:00'), 0);
  assert.equal(TransitUtils.timeStringToSeconds('08:30'), 8 * 3600 + 30 * 60);
  assert.equal(TransitUtils.timeStringToSeconds('23:59'), 23 * 3600 + 59 * 60);
  assert.equal(TransitUtils.timeStringToSeconds('invalid'), 0);
  assert.equal(TransitUtils.timeStringToSeconds('ab:cd'), 0);
  assert.equal(TransitUtils.timeStringToSeconds(''), 0);
  assert.equal(TransitUtils.timeStringToSeconds(null), 0);

  assert.equal(TransitUtils.formatTimeHHMM('11:53:00'), '11:53');
  assert.equal(TransitUtils.formatTimeHHMM('7:05:30'), '7:05');
  assert.equal(TransitUtils.formatTimeHHMM('11:53'), '11:53');
  assert.equal(TransitUtils.formatTimeHHMM(''), '--:--');
  assert.equal(TransitUtils.formatTimeHHMM(null), '--:--');
}

function testUtilsThemeStorageAndMigration() {
  // 1. Primary key wins
  const h1 = createUtilsHarness({ initialStorage: { arribo_theme: 'light', bad_amb_theme: 'dark' } });
  assert.equal(h1.TransitUtils.getStoredTheme(), 'light');

  // 2. Legacy key migration (bad_amb_theme -> arribo_theme)
  const h2 = createUtilsHarness({ initialStorage: { bad_amb_theme: 'light' } });
  assert.equal(h2.TransitUtils.getStoredTheme(), 'light');
  assert.equal(h2.storage.get('arribo_theme'), 'light', 'Legacy bad_amb_theme must be migrated to arribo_theme');

  // 3. Second legacy key migration (transit-theme -> arribo_theme) when primary is invalid
  const h3 = createUtilsHarness({ initialStorage: { arribo_theme: 'sepia', 'transit-theme': 'light' } });
  assert.equal(h3.TransitUtils.getStoredTheme(), 'light');
  assert.equal(h3.storage.get('arribo_theme'), 'light');

  // 4. matchMedia fallback when nothing stored
  const h4 = createUtilsHarness({ preferLight: true });
  assert.equal(h4.TransitUtils.getStoredTheme(), 'light');
  h4.setPreferLight(false);
  assert.equal(h4.TransitUtils.getStoredTheme(), 'dark');

  // 5. localStorage throwing falls back to matchMedia / dark
  const h5 = createUtilsHarness({ storageThrows: true, preferLight: false });
  assert.equal(h5.TransitUtils.getStoredTheme(), 'dark');

  // 6. setStoredTheme writes primary + both legacy keys + documentElement[data-theme], ignores invalid
  const h6 = createUtilsHarness();
  h6.TransitUtils.setStoredTheme('sepia');
  assert.equal(h6.storage.size, 0, 'Invalid theme must be ignored');
  assert.equal(h6.docAttrs.get('data-theme'), undefined);

  h6.TransitUtils.setStoredTheme('light');
  assert.equal(h6.storage.get('arribo_theme'), 'light');
  assert.equal(h6.storage.get('bad_amb_theme'), 'light');
  assert.equal(h6.storage.get('transit-theme'), 'light');
  assert.equal(h6.docAttrs.get('data-theme'), 'light');

  h6.TransitUtils.setStoredTheme('dark');
  assert.equal(h6.storage.get('arribo_theme'), 'dark');
  assert.equal(h6.storage.get('bad_amb_theme'), 'dark');
  assert.equal(h6.storage.get('transit-theme'), 'dark');
  assert.equal(h6.docAttrs.get('data-theme'), 'dark');
}

async function testI18nBootPickerLabelGuardAndFailure() {
  // 1. Async boot: before loadLocale(bootLang) resolves, picker keeps HTML aria-label="Idioma"
  const picker1 = makeSelectEl();
  picker1.setAttribute('aria-label', 'Idioma');
  const h1 = createI18nHarness({
    pickers: [picker1],
    preloaded: {},
    storedLang: 'en'
  });

  // Immediately after boot (before dictionary script resolves)
  assert.equal(picker1.options.length, 3, 'mountPickers must populate options immediately during async boot');
  assert.equal(picker1.value, 'en');
  assert.equal(picker1.getAttribute('aria-label'), 'Idioma', 'Must retain HTML aria-label="Idioma" before locale loads');
  assert.equal(picker1.title, '', 'Must not write raw lang.label to title before locale loads');
  assert.equal(h1.appendedScripts.length, 1);

  // Resolve boot locale -> picker aria-label and title update to English label
  h1.finishScript(h1.appendedScripts[0], { ok: true });
  await h1.I18n.ready;
  assert.equal(picker1.getAttribute('aria-label'), 'Language');
  assert.equal(picker1.title, 'Language');

  // 2. Failed boot locale: picker retains HTML aria-label="Idioma" and never leaks lang.label
  const picker2 = makeSelectEl();
  picker2.setAttribute('aria-label', 'Idioma');
  const h2 = createI18nHarness({
    pickers: [picker2],
    preloaded: {},
    storedLang: 'en'
  });
  assert.equal(h2.appendedScripts.length, 1);
  h2.finishScript(h2.appendedScripts[0], { ok: false });
  await h2.I18n.ready;
  assert.equal(picker2.getAttribute('aria-label'), 'Idioma', 'Failed boot load must retain aria-label="Idioma"');
  assert.notEqual(picker2.getAttribute('aria-label'), 'lang.label');
  assert.notEqual(picker2.title, 'lang.label');
}

async function testI18nDynamicKeyMutationSnapshots() {
  const staticOnlyEl = {
    dataset: { i18n: 'static.only' },
    textContent: 'Text estàtic HTML'
  };
  const tierChip = {
    dataset: { i18n: 'tier.measured' },
    textContent: 'Mesurat'
  };
  const methodEl = {
    dataset: { i18n: 'tier.method.gps' },
    textContent: 'Posicions GPS dels busos'
  };
  const fsBtnAttrs = new Map([['aria-label', 'Pantalla completa']]);
  const fsBtn = {
    dataset: { i18nTitle: 'netMap.fullscreen', i18nAriaLabel: 'netMap.fullscreen' },
    title: 'Pantalla completa',
    getAttribute(k) { return fsBtnAttrs.has(k) ? fsBtnAttrs.get(k) : null; },
    setAttribute(k, v) { fsBtnAttrs.set(k, String(v)); }
  };

  const h = createI18nHarness({
    staticEls: [staticOnlyEl, tierChip, methodEl, fsBtn],
    preloaded: {
      ca: {
        'list.and': 'i',
        'lang.label': 'Idioma',
        'tier.measured': 'Mesurat',
        'tier.predicted': 'Previsió',
        'tier.method.gps': 'Posicions GPS dels busos',
        'tier.method.stop_predictions': 'Previsions per parada',
        'netMap.fullscreen': 'Pantalla completa',
        'netMap.exitFullscreen': 'Sortir de pantalla completa'
      },
      en: {
        'list.and': 'and',
        'lang.label': 'Language',
        'static.only': 'Static HTML text',
        'tier.measured': 'Measured',
        'tier.predicted': 'Predicted',
        'tier.method.gps': 'Bus GPS positions',
        'tier.method.stop_predictions': 'Stop arrival predictions',
        'netMap.fullscreen': 'Fullscreen',
        'netMap.exitFullscreen': 'Exit fullscreen'
      }
    }
  });
  await h.I18n.ready;

  // Simulate switching from Mataró Bus to Moventis + entering fullscreen
  tierChip.dataset.i18n = 'tier.predicted';
  tierChip.textContent = h.I18n.t('tier.predicted');
  methodEl.dataset.i18n = 'tier.method.stop_predictions';
  methodEl.textContent = h.I18n.t('tier.method.stop_predictions');
  fsBtn.dataset.i18nTitle = 'netMap.exitFullscreen';
  fsBtn.dataset.i18nAriaLabel = 'netMap.exitFullscreen';
  fsBtn.title = h.I18n.t('netMap.exitFullscreen');
  fsBtn.setAttribute('aria-label', h.I18n.t('netMap.exitFullscreen'));

  // Switch to English
  h.I18n.setLang('en');
  assert.equal(staticOnlyEl.textContent, 'Static HTML text');
  assert.equal(tierChip.textContent, 'Predicted');
  assert.equal(methodEl.textContent, 'Stop arrival predictions');
  assert.equal(fsBtn.title, 'Exit fullscreen');
  assert.equal(fsBtn.getAttribute('aria-label'), 'Exit fullscreen');

  // Switch back to Catalan
  h.I18n.setLang('ca');
  assert.equal(staticOnlyEl.textContent, 'Text estàtic HTML', 'Unchanged static element must restore exact HTML Catalan fallback even without STRINGS.ca entry');
  assert.equal(tierChip.textContent, 'Previsió', 'Mutated data-i18n key must resolve from STRINGS.ca instead of restoring stale snapshot');
  assert.equal(methodEl.textContent, 'Previsions per parada', 'Mutated method key must resolve from STRINGS.ca');
  assert.equal(fsBtn.title, 'Sortir de pantalla completa', 'Mutated data-i18n-title must resolve from STRINGS.ca');
  assert.equal(fsBtn.getAttribute('aria-label'), 'Sortir de pantalla completa', 'Mutated data-i18n-aria-label must resolve from STRINGS.ca');

  // Mutate fullscreen back to original key -> restores original HTML snapshot
  fsBtn.dataset.i18nTitle = 'netMap.fullscreen';
  fsBtn.dataset.i18nAriaLabel = 'netMap.fullscreen';
  h.I18n.apply();
  assert.equal(fsBtn.title, 'Pantalla completa');
  assert.equal(fsBtn.getAttribute('aria-label'), 'Pantalla completa');
}

async function testObservatoriOnLangChangeHeaderAndMoventisWarming() {
  const langDicts = {
    ca: {
      'tier.measured': 'Mesurat',
      'tier.predicted': 'Previsió',
      'tier.method.gps': 'GPS oficial',
      'tier.method.operator_delay': 'Retard operador',
      'tier.method.stop_predictions': 'Previsions per parada',
      'dades.movScopeNote': 'Nota àmbit Moventis CA',
      'dades.movDelayWarming': 'Recopilant dades Moventis CA',
      'dades.movLinesTitle': 'Línies Moventis CA',
      'dades.contrastColLine': 'Línia',
      'dades.movColRoutes': 'Recorreguts',
      'dades.ecColStops': 'Parades',
      'dades.movColBuses': 'Busos',
      'dades.movColAvgDelay': 'Retard mitjà',
      'dades.movColOnTime': 'Puntualitat',
      'dades.movOpen': 'Obrir',
      'dades.movNoRoutes': 'Sense recorreguts',
      'dades.movNoLines': 'Sense línies'
    },
    en: {
      'tier.measured': 'Measured',
      'tier.predicted': 'Predicted',
      'tier.method.gps': 'Official GPS',
      'tier.method.operator_delay': 'Operator delay',
      'tier.method.stop_predictions': 'Stop predictions',
      'dades.movScopeNote': 'Moventis scope note EN',
      'dades.movDelayWarming': 'Collecting Moventis data EN',
      'dades.movLinesTitle': 'Moventis Lines EN',
      'dades.contrastColLine': 'Line',
      'dades.movColRoutes': 'Routes',
      'dades.ecColStops': 'Stops',
      'dades.movColBuses': 'Buses',
      'dades.movColAvgDelay': 'Avg delay',
      'dades.movColOnTime': 'On time',
      'dades.movOpen': 'Open',
      'dades.movNoRoutes': 'No routes',
      'dades.movNoLines': 'No lines'
    }
  };
  let activeLang = 'ca';

  function makeEl(id) {
    const attrs = new Map();
    const classes = new Set();
    return {
      id,
      innerHTML: '',
      textContent: '',
      hidden: false,
      dataset: {},
      classList: {
        add(...cs) { cs.forEach(c => classes.add(c)); },
        remove(...cs) { cs.forEach(c => classes.delete(c)); },
        contains(c) { return classes.has(c); }
      },
      setAttribute(k, v) {
        attrs.set(k, String(v));
        if (k === 'data-i18n') this.dataset.i18n = String(v);
      },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      querySelector() { return null; }
    };
  }

  const titleEl = makeEl('mataro-bus-title');
  const chipEl = makeEl('tier-chip');
  const methodEl = makeEl('op-method');
  const headEl = makeEl('mataro-bus-tier-header');
  headEl.querySelector = sel => (sel === '[data-tier]' ? chipEl : (sel === '.op-method' ? methodEl : null));
  const contentContainer = makeEl('journalism-content-container');
  const byId = new Map([
    ['mataro-bus-title', titleEl],
    ['mataro-bus-tier-header', headEl],
    ['journalism-content-container', contentContainer]
  ]);

  const body = { dataset: { dadesScope: 'rail' } };
  const sandbox = {
    URLSearchParams,
    Map,
    Set,
    Array,
    Object,
    String,
    Number,
    Boolean,
    Date,
    Math,
    document: {
      body,
      getElementById(id) { return byId.get(id) || null; },
      querySelectorAll() { return []; }
    },
    location: { search: '?xarxa=renfe_rodalies', pathname: '/dades' },
    ArriboI18n: {
      get lang() { return activeLang; },
      t(key) { return langDicts[activeLang]?.[key] ?? key; }
    },
    TransitUtils: {
      esc: s => String(s ?? ''),
      formatSignedDelay: v => `${v} min`,
      renderScrollableRegion: ({ className, label, content }) => `<div class="${className || ''}" tabindex="0" role="region" aria-label="${label || ''}">${content || ''}</div>`
    },
    window: null
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  fl.runFilesInContext([
    'public/js/screens/observatori/obs-core.js',
    'public/js/screens/observatori/obs-adapters.js',
    'public/js/screens/observatori/obs-report.js'
  ], sandbox);

  const app = Object.create(sandbox.ObservatoriApp.prototype);
  app.currentTab = 'journalism';
  app.currentReport = null;
  app.availableLines = [];
  app.initObservatoriTableScrolls = () => {};
  app.networkReport = {
    operators: [
      { agencyId: 'renfe_rodalies', agency: 'Rodalies de Catalunya', tier: 'measured', method: 'operator_delay' }
    ]
  };
  app.moventisData = {
    lines: [{ code: 'C10', name: 'Mataró - Barcelona', routes: [{ dest: 'Barcelona', stops: 12 }], lineRef: 'moventis:C10' }],
    delays: { summary: { observations: 0 } }
  };

  // 1. Rail scope with currentReport === null still refreshes header on language switch
  activeLang = 'en';
  app.onLangChange();
  assert.equal(titleEl.textContent, 'Rodalies de Catalunya');
  assert.equal(chipEl.textContent, 'Measured');
  assert.equal(methodEl.textContent, 'Operator delay');

  activeLang = 'ca';
  app.onLangChange();
  assert.equal(chipEl.textContent, 'Mesurat');
  assert.equal(methodEl.textContent, 'Retard operador');

  // 2. Moventis scope with currentReport === null and zero observations re-renders warming view
  body.dataset.dadesScope = 'est';
  activeLang = 'en';
  app.onLangChange();
  assert.equal(titleEl.textContent, 'Moventis');
  assert.equal(chipEl.textContent, 'Predicted');
  assert.equal(methodEl.textContent, 'Stop predictions');
  assert.ok(contentContainer.innerHTML.includes('Moventis scope note EN'));
  assert.ok(contentContainer.innerHTML.includes('Collecting Moventis data EN'));
  assert.ok(contentContainer.innerHTML.includes('Moventis Lines EN'));
  assert.ok(contentContainer.innerHTML.includes('>Routes<'));

  activeLang = 'ca';
  app.onLangChange();
  assert.equal(chipEl.textContent, 'Previsió');
  assert.equal(methodEl.textContent, 'Previsions per parada');
  assert.ok(contentContainer.innerHTML.includes('Nota àmbit Moventis CA'));
  assert.ok(contentContainer.innerHTML.includes('Recopilant dades Moventis CA'));
  assert.ok(contentContainer.innerHTML.includes('Línies Moventis CA'));
  assert.ok(contentContainer.innerHTML.includes('>Recorreguts<'));
}

async function testStopFeaturesAndLandingSearchLangSwitchNoRefetch() {
  const dicts = {
    ca: {
      'zones.previewLoading': 'Cercant parades...',
      'zones.previewFound': '{stops} parades · {lines} línies dins de {r}',
      'zones.previewEmpty': 'Cap parada dins de {r}',
      'zones.previewError': 'Error previsualització CA',
      'zones.linesInArea': "{n} línies a l'àrea:",
      'stopFeat.nearbyDefault': 'A prop',
      'stopFeat.loadingNearby': 'Cercant parades properes...',
      'stopFeat.noneNearbyTitle': 'Cap parada dins de {r}',
      'stopFeat.noneNearbyHint': 'Amplia el radi CA',
      'stopFeat.towards': 'cap a',
      'stopFeat.code': 'Codi #{code}',
      'stopFeat.nearbyError': 'Error parades CA',
      'common.now': 'Ara',
      'common.destination': 'Destí',
      'stopFeat.clickFull': 'Fes clic CA'
    },
    en: {
      'zones.previewLoading': 'Searching stops...',
      'zones.previewFound': '{stops} stops · {lines} lines within {r}',
      'zones.previewEmpty': 'No stops within {r}',
      'zones.previewError': 'Preview error EN',
      'zones.linesInArea': '{n} lines in area:',
      'stopFeat.nearbyDefault': 'Near you',
      'stopFeat.loadingNearby': 'Searching nearby stops...',
      'stopFeat.noneNearbyTitle': 'No stops within {r}',
      'stopFeat.noneNearbyHint': 'Expand radius EN',
      'stopFeat.towards': 'towards',
      'stopFeat.code': 'Code #{code}',
      'stopFeat.nearbyError': 'Nearby error EN',
      'common.now': 'Now',
      'common.destination': 'Destination',
      'stopFeat.clickFull': 'Click for full departures EN'
    }
  };
  let activeLang = 'ca';
  const docListeners = new Map();
  let fetchCount = 0;
  let nextResponse = null;

  const section = { style: {}, scrollIntoView() {} };
  const titleEl = { textContent: '' };
  const grid = { innerHTML: '', addEventListener() {} };
  const previewPill = { textContent: '' };
  const byId = new Map([
    ['landing-nearby-section', section],
    ['nearby-zone-title', titleEl],
    ['landing-nearby-grid', grid],
    ['zone-preview-pill', previewPill]
  ]);

  const sandbox = {
    Map,
    Set,
    Array,
    Object,
    String,
    Number,
    Boolean,
    Promise,
    Error,
    Math,
    console: { error() {} },
    document: {
      getElementById(id) { return byId.get(id) || null; },
      addEventListener(type, fn) {
        if (!docListeners.has(type)) docListeners.set(type, []);
        docListeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of [...(docListeners.get(ev.type) || [])]) fn(ev);
      }
    },
    TransitApp: class TransitApp {},
    TransitRequest: class TransitRequest {
      async json() {
        fetchCount++;
        if (nextResponse instanceof Error) throw nextResponse;
        return nextResponse;
      }
    },
    TransitUtils: {
      esc: s => String(s ?? ''),
      t(key, vars, fallback) {
        const raw = dicts[activeLang]?.[key] ?? fallback ?? key;
        return vars ? raw.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m)) : raw;
      },
      announceStatus() {}
    },
    window: null
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  fl.runFilesInContext([
    fl.STOP_FEATURES_FILE,
    'public/js/screens/main/line-status.js',
    'public/js/screens/main/landing-search.js'
  ], sandbox);

  const app = new sandbox.TransitApp();
  app.esc = s => String(s ?? '');
  app.updateThemeButton = () => {};
  app.renderLandingFilterTabs = () => {};
  app.renderLandingHeader = () => {};
  app.renderLandingLines = () => {};
  app.renderPickerFilterTabs = () => {};
  app.renderLinePickerHeader = () => {};
  app.renderLinePicker = () => {};
  app.setupLandingControls();

  const dispatchLang = (next) => {
    activeLang = next;
    sandbox.document.dispatchEvent({ type: 'arribo:lang', detail: { lang: next } });
  };

  // 1. Nearby stops: populated stops state
  nextResponse = {
    stops: [{
      id: 'S1',
      code: '101',
      name: 'Plaça Santa Anna',
      distanceMeters: 250,
      walkingMinutes: 3,
      lines: [{ id: '1', code: 'L1', color: '#112233' }],
      departures: [{ lineId: '1', destination: 'Hospital', minutesAway: 0 }]
    }]
  };
  await app.loadNearbyStops(41.54, 2.44, '', 800);
  assert.equal(fetchCount, 1);
  assert.equal(titleEl.textContent, 'A prop · 800 m');
  assert.ok(grid.innerHTML.includes("1 línies a l'àrea:"));
  assert.ok(grid.innerHTML.includes('Codi #101'));
  assert.ok(grid.innerHTML.includes('cap a Hospital'));
  assert.ok(grid.innerHTML.includes('>Ara<'));

  dispatchLang('en');
  assert.equal(fetchCount, 1, 'Language switch must not refetch /api/stops/nearby');
  assert.equal(titleEl.textContent, 'Near you · 800 m');
  assert.ok(grid.innerHTML.includes('1 lines in area:'));
  assert.ok(grid.innerHTML.includes('Code #101'));
  assert.ok(grid.innerHTML.includes('towards Hospital'));
  assert.ok(grid.innerHTML.includes('>Now<'));

  // 2. Nearby stops: empty state
  nextResponse = { stops: [] };
  await app.loadNearbyStops(41.54, 2.44, 'Centre', 500);
  assert.equal(fetchCount, 2);
  assert.ok(grid.innerHTML.includes('No stops within 500 m'));
  assert.ok(grid.innerHTML.includes('Expand radius EN'));

  dispatchLang('ca');
  assert.equal(fetchCount, 2, 'Empty nearby state re-render must not refetch');
  assert.ok(grid.innerHTML.includes('Cap parada dins de 500 m'));
  assert.ok(grid.innerHTML.includes('Amplia el radi CA'));

  // 3. Nearby stops: error state
  nextResponse = new Error('network failed');
  await app.loadNearbyStops(41.54, 2.44, 'Centre', 500);
  assert.equal(fetchCount, 3);
  assert.ok(grid.innerHTML.includes('Error parades CA'));

  dispatchLang('en');
  assert.equal(fetchCount, 3, 'Error nearby state re-render must not refetch');
  assert.ok(grid.innerHTML.includes('Nearby error EN'));

  // 4. Zone preview pill: found, empty, and error states
  app._zonePickerState = { lat: 41.54, lon: 2.44, radius: 800, label: 'Mataró' };
  nextResponse = { stops: [{ id: 'S1', name: 'Stop 1', lines: [{ id: '1', code: 'L1' }] }] };
  await sandbox.TransitStopFeatures.refreshZonePreview.call(app);
  assert.equal(fetchCount, 4);
  assert.equal(previewPill.textContent, '1 stops · 1 lines within 800 m');

  dispatchLang('ca');
  assert.equal(fetchCount, 4, 'Zone preview found re-render must not refetch');
  assert.equal(previewPill.textContent, '1 parades · 1 línies dins de 800 m');

  nextResponse = { stops: [] };
  await sandbox.TransitStopFeatures.refreshZonePreview.call(app);
  assert.equal(fetchCount, 5);
  assert.equal(previewPill.textContent, 'Cap parada dins de 800 m');

  dispatchLang('en');
  assert.equal(fetchCount, 5, 'Zone preview empty re-render must not refetch');
  assert.equal(previewPill.textContent, 'No stops within 800 m');

  nextResponse = new Error('preview failed');
  await sandbox.TransitStopFeatures.refreshZonePreview.call(app);
  assert.equal(fetchCount, 6);
  assert.equal(previewPill.textContent, 'Preview error EN');

  dispatchLang('ca');
  assert.equal(fetchCount, 6, 'Zone preview error re-render must not refetch');
  assert.equal(previewPill.textContent, 'Error previsualització CA');
}

async function testSourcesLoadErrorRerendersOnLangSwitch() {
  const dicts = {
    ca: { 'sources.loadError': 'No s’han pogut carregar les fonts de dades.' },
    en: { 'sources.loadError': 'Could not load data sources.' },
    es: { 'sources.loadError': 'No se han podido cargar las fuentes de datos.' }
  };
  let activeLang = 'ca';
  let capturedHandlers = null;
  const docListeners = new Map();
  const grid = { innerHTML: '' };
  const summary = { textContent: '' };

  const sandbox = {
    Map,
    Array,
    Object,
    String,
    document: {
      getElementById(id) {
        if (id === 'sources-operators-grid') return grid;
        if (id === 'sources-summary-pill') return summary;
        return null;
      },
      addEventListener(type, fn) {
        if (!docListeners.has(type)) docListeners.set(type, []);
        docListeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of [...(docListeners.get(ev.type) || [])]) fn(ev);
      }
    },
    TransitUtils: {
      esc: s => String(s ?? ''),
      t(key, _vars, fallback) { return dicts[activeLang]?.[key] ?? fallback ?? key; },
      announceStatus() {},
      initStaticPageShell(handlers) { capturedHandlers = handlers; }
    },
    window: null
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  fl.runFilesInContext([fl.SOURCES_FILE], sandbox);

  assert.ok(capturedHandlers && typeof capturedHandlers.onLinesError === 'function');
  capturedHandlers.onLinesError();
  assert.ok(grid.innerHTML.includes('No s’han pogut carregar les fonts de dades.'));

  activeLang = 'en';
  sandbox.document.dispatchEvent({ type: 'arribo:lang', detail: { lang: 'en' } });
  assert.ok(grid.innerHTML.includes('Could not load data sources.'), 'arribo:lang must re-render sources.loadError in English');

  activeLang = 'es';
  sandbox.document.dispatchEvent({ type: 'arribo:lang', detail: { lang: 'es' } });
  assert.ok(grid.innerHTML.includes('No se han podido cargar las fuentes de datos.'), 'arribo:lang must re-render sources.loadError in Spanish');
}

async function testEnsureLeafletLoadedSelfHealingAndReplacement() {
  const headChildren = [];
  const makeEl = (tag) => {
    const el = {
      tagName: tag.toUpperCase(),
      src: '',
      href: '',
      rel: '',
      integrity: '',
      crossOrigin: '',
      onload: null,
      onerror: null,
      parentNode: null,
      remove() {
        const idx = headChildren.indexOf(el);
        if (idx >= 0) headChildren.splice(idx, 1);
        el.parentNode = null;
      }
    };
    return el;
  };
  const head = {
    appendChild(el) {
      el.parentNode = head;
      headChildren.push(el);
      return el;
    },
    removeChild(el) {
      const idx = headChildren.indexOf(el);
      if (idx >= 0) headChildren.splice(idx, 1);
      el.parentNode = null;
    }
  };
  const preExistingScript = makeEl('script');
  preExistingScript.src = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.js';
  head.appendChild(preExistingScript);

  const sandbox = {
    console,
    Promise,
    Map,
    Set,
    Array,
    Object,
    String,
    Boolean,
    RegExp,
    document: {
      head,
      documentElement: { getAttribute: () => 'dark' },
      createElement: makeEl,
      querySelector(sel) {
        const hrefMatch = sel.match(/^link\[href="([^"]+)"\]$/);
        if (hrefMatch) return headChildren.find(c => c.tagName === 'LINK' && c.href === hrefMatch[1]) || null;
        const srcMatch = sel.match(/^script\[src="([^"]+)"\]$/);
        if (srcMatch) return headChildren.find(c => c.tagName === 'SCRIPT' && c.src === srcMatch[1]) || null;
        return null;
      }
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);

  // 1. Pre-existing failed script tag from offline boot is replaced, and onerror clears promise + removes script
  const p1 = sandbox.TransitUtils.ensureLeafletLoaded();
  const scriptsAfterFirst = headChildren.filter(c => c.tagName === 'SCRIPT');
  assert.equal(scriptsAfterFirst.length, 1, 'pre-existing failed Leaflet script must be replaced, not duplicated');
  assert.notEqual(scriptsAfterFirst[0], preExistingScript, 'a fresh script tag must replace the dead boot script');
  assert.equal(scriptsAfterFirst[0].integrity, 'sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo=');
  scriptsAfterFirst[0].onerror();
  const r1 = await p1;
  assert.equal(r1, false, 'failed Leaflet script load must resolve false');
  assert.equal(headChildren.filter(c => c.tagName === 'SCRIPT').length, 0, 'failed script element must be removed from head');

  // 2. onload finishing without defining L also clears promise and removes script
  const p2 = sandbox.TransitUtils.ensureLeafletLoaded();
  const scriptsAfterSecond = headChildren.filter(c => c.tagName === 'SCRIPT');
  assert.equal(scriptsAfterSecond.length, 1, 'retry after error must append a new script tag');
  scriptsAfterSecond[0].onload();
  const r2 = await p2;
  assert.equal(r2, false, 'onload without global L must resolve false');
  assert.equal(headChildren.filter(c => c.tagName === 'SCRIPT').length, 0, 'script that did not define L must be removed');

  // 3. Subsequent retry after connectivity returns defines L and resolves cleanly
  const p3 = sandbox.TransitUtils.ensureLeafletLoaded();
  const scriptsAfterThird = headChildren.filter(c => c.tagName === 'SCRIPT');
  assert.equal(scriptsAfterThird.length, 1);
  sandbox.L = { version: '1.9.4' };
  scriptsAfterThird[0].onload();
  const r3 = await p3;
  assert.equal(r3, true, 'retry that defines L must resolve true');
  assert.equal(await sandbox.TransitUtils.ensureLeafletLoaded(), true, 'subsequent calls when L is defined resolve true immediately');
}

async function testI18nOfflineFailureAnnouncesAndEmitsEvent() {
  const picker = makeSelectEl();
  const announcements = [];
  const errorEvents = [];
  const h = createI18nHarness({
    pickers: [picker],
    dicts: {
      ca: {
        'list.and': 'i',
        'lang.label': 'Idioma',
        'pwa.langOfflineError': "Cal connexió per canviar d'idioma."
      }
    }
  });
  h.sandbox.TransitUtils = {
    announceStatus(msg, priority) {
      announcements.push({ msg, priority });
    }
  };
  h.documentObj.addEventListener('arribo:lang-error', (ev) => {
    errorEvents.push({ ...ev.detail });
  });

  picker.value = 'en';
  const req = h.I18n.setLang('en');
  assert.equal(h.appendedScripts.length, 1);
  h.finishScript(h.appendedScripts[0], { ok: false });
  await req;

  assert.equal(h.I18n.lang, 'ca', 'language must remain ca on offline failure');
  assert.equal(picker.value, 'ca', 'select[data-lang-picker] must revert to ca');
  assert.deepEqual(announcements, [
    { msg: "Cal connexió per canviar d'idioma.", priority: 'assertive' }
  ], 'offline language failure must announce localized error assertively');
  assert.deepEqual(errorEvents, [
    { lang: 'en', currentLang: 'ca', message: "Cal connexió per canviar d'idioma." }
  ], 'offline language failure must dispatch arribo:lang-error with details');
}

(async () => {
  await testI18nPendingLoadsDeduplication();
  await testI18nSwitchSeqOutOfOrderRaceGuard();
  await testI18nSetLangLoadFailureRecovery();
  await testI18nListFormatting();
  await testI18nMountPickersWiring();
  await testI18nBootPickerLabelGuardAndFailure();
  await testI18nDynamicKeyMutationSnapshots();
  await testObservatoriOnLangChangeHeaderAndMoventisWarming();
  await testStopFeaturesAndLandingSearchLangSwitchNoRefetch();
  await testSourcesLoadErrorRerendersOnLangSwitch();
  await testEnsureLeafletLoadedSelfHealingAndReplacement();
  await testI18nOfflineFailureAnnouncesAndEmitsEvent();
  await testUtilsAwaitWithSignalAndAbortHandling();
  await testUtilsFetchSharedJsonDedupTtlForceAndEviction();
  await testUtilsFetchMoventisSummary();
  testUtilsSafeUrl();
  testUtilsApplyLineColors();
  testUtilsTimeHelpers();
  testUtilsThemeStorageAndMigration();
  console.log('PASS i18n_utils_async_test.js (19 tests)');
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
