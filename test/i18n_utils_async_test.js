'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const i18nSrc = fs.readFileSync(path.join(ROOT, 'public/js/i18n.js'), 'utf8');
const utilsSrc = fs.readFileSync(path.join(ROOT, 'public/js/utils.js'), 'utf8');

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
    currentScript: { getAttribute: () => '/js/i18n.js?v=test1' },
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
      if (sel.includes('/js/i18n.js')) return { getAttribute: () => '/js/i18n.js?v=test1' };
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
  vm.runInContext(i18nSrc, sandbox, { filename: 'public/js/i18n.js' });

  function finishScript(script, { ok = true, register = true } = {}) {
    const match = script.src.match(/i18n-([a-z]+)\.js/);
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
  vm.runInContext(utilsSrc, sandbox, { filename: 'public/js/utils.js' });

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
// PART A: public/js/i18n.js concurrency, race guards, list, mountPickers
// ============================================================================

async function testI18nPendingLoadsDeduplication() {
  const h = createI18nHarness();
  await h.I18n.ready;
  assert.equal(h.I18n.lang, 'ca');
  assert.equal(h.appendedScripts.length, 0);

  const p1 = h.I18n.setLang('es');
  const p2 = h.I18n.setLang('es');
  assert.equal(h.appendedScripts.length, 1, 'Concurrent setLang for same unloaded locale must append only one script');
  assert.equal(h.appendedScripts[0].src, '/js/i18n-es.js?v=test1');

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
// PART B: public/js/utils.js async fetch coordinator & helpers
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

(async () => {
  await testI18nPendingLoadsDeduplication();
  await testI18nSwitchSeqOutOfOrderRaceGuard();
  await testI18nSetLangLoadFailureRecovery();
  await testI18nListFormatting();
  await testI18nMountPickersWiring();
  await testUtilsAwaitWithSignalAndAbortHandling();
  await testUtilsFetchSharedJsonDedupTtlForceAndEviction();
  await testUtilsFetchMoventisSummary();
  testUtilsSafeUrl();
  testUtilsApplyLineColors();
  testUtilsTimeHelpers();
  testUtilsThemeStorageAndMigration();
  console.log('PASS i18n_utils_async_test.js (12 tests)');
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
