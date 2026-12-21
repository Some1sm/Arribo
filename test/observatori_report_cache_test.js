/**
 * test/observatori_report_cache_test.js
 *
 * Verifies ObservatoriApp bounded TTL report caches and render-state deduplication:
 *  1. Tab round trip (Overview -> Termòmetre -> Monthly -> Overview -> Termòmetre -> Monthly)
 *     within the TTL window issues each analytics endpoint once and 0 repeat requests.
 *  2. Returning to an unchanged tab skips renderJournalismReport, renderTermometreScorecard,
 *     and renderMonthlyReport, while scope or language changes re-render from cached data
 *     without calling fetch.
 *  3. Default Monthly requests (month=null/empty) alias to res.month so return visits hit cache.
 *  4. Timeframe (24 -> 168 -> 24) and Monthly (2026-11 -> 2026-10 -> 2026-11) switches fetch
 *     uncached keys, cache both keys, and serve earlier keys from cache with re-render.
 *  5. Clicking #btn-observatori-refresh or calling loadActiveTab(true) clears all report caches
 *     and fetches fresh data.
 *  6. HTTP errors (503), network rejections, aborted requests, and success !== true responses
 *     are never cached and retry on next visit.
 *  7. TTL expiry (45000 ms for journalism/Termòmetre, 300000 ms for Monthly), 30-entry cap,
 *     in-flight abort + aria-busy="false" on cache hit, and 60s Moventis polling cache sync.
 */
'use strict';

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function makeEventTarget() {
  const listeners = new Map();
  return {
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(ev) {
      const set = listeners.get(ev.type);
      if (set) {
        for (const fn of [...set]) fn(ev);
      }
      return true;
    }
  };
}

function makeEl(id = '', extra = {}) {
  const et = makeEventTarget();
  const attrs = new Map();
  const classes = new Set();
  return {
    id,
    innerHTML: '',
    textContent: '',
    hidden: false,
    style: {},
    dataset: {},
    isConnected: true,
    ...et,
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    removeAttribute(k) { attrs.delete(k); },
    querySelector: () => null,
    querySelectorAll: () => [],
    closest: () => null,
    contains: () => false,
    focus() {},
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      toggle(c, f) {
        if (f === undefined) {
          if (classes.has(c)) classes.delete(c); else classes.add(c);
        } else if (f) classes.add(c);
        else classes.delete(c);
      },
      contains(c) { return classes.has(c); }
    },
    ...extra
  };
}

function createObservatoriEnv({ search = '', fetchImpl, startNow = 1_700_000_000_000 } = {}) {
  const winEt = makeEventTarget();
  const docEt = makeEventTarget();
  const elements = new Map();
  const register = (id, extra) => {
    const el = makeEl(id, extra);
    elements.set(id, el);
    return el;
  };

  register('journalism-content-container');
  register('journalism-termometre-container');
  register('journalism-incidents-container');
  register('journalism-monthly-container');
  register('journalism-operators-container');
  register('journalism-search-bar-wrap');
  register('journalism-line-filter');
  register('data-health-grid');
  register('data-health-timestamp');
  register('btn-observatori-refresh');
  register('dades-tab-status');

  const body = makeEl('body');
  body.dataset.dadesScope = 'bus';
  const docEl = makeEl('html');
  const storage = new Map();

  class CustomEventPoly {
    constructor(type, init = {}) {
      this.type = type;
      this.detail = init.detail;
    }
  }

  let fakeNow = startNow;
  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(fakeNow);
      else super(...args);
    }

    static now() {
      return fakeNow;
    }
  }

  const locationObj = {
    pathname: '/dades',
    search,
    href: `http://localhost/dades${search}`
  };

  const documentObj = {
    ...docEt,
    hidden: false,
    activeElement: null,
    body,
    documentElement: docEl,
    getElementById: id => elements.get(id) || null,
    querySelector: () => null,
    querySelectorAll: () => []
  };

  const i18nObj = {
    lang: 'ca',
    t: k => k
  };

  const windowObj = {
    ...winEt,
    ArriboI18n: i18nObj,
    location: locationObj,
    document: documentObj,
    history: {
      replaceState(_s, _t, u) {
        const parsed = new URL(String(u), 'http://localhost');
        locationObj.pathname = parsed.pathname;
        locationObj.search = parsed.search;
        locationObj.href = parsed.href;
      }
    },
    localStorage: {
      getItem: k => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: k => storage.delete(k)
    },
    fetch: fetchImpl,
    AbortController,
    CustomEvent: CustomEventPoly,
    URL,
    URLSearchParams
  };

  const timers = [];
  const sandbox = {
    window: windowObj,
    document: documentObj,
    history: windowObj.history,
    localStorage: windowObj.localStorage,
    fetch: fetchImpl,
    AbortController,
    CustomEvent: CustomEventPoly,
    URL,
    URLSearchParams,
    console,
    requestAnimationFrame: fn => fn(),
    setTimeout: (fn, ms) => { const id = timers.length + 1; timers.push({ id, fn, ms, kind: 'timeout' }); return id; },
    clearTimeout: () => {},
    setInterval: (fn, ms) => { const id = timers.length + 1; timers.push({ id, fn, ms, kind: 'interval' }); return id; },
    clearInterval: () => {},
    Intl,
    Date: FakeDate,
    Math, JSON, Object, Array, String, Number, Boolean, Promise, RegExp, Map, Set, Error, isNaN, parseInt, parseFloat, encodeURIComponent
  };
  sandbox.globalThis = sandbox;
  windowObj.globalThis = sandbox;

  fl.loadSharedUtils(sandbox);
  fl.loadObservatori(sandbox, { includeBoot: true });
  sandbox.__ObservatoriApp = sandbox.ObservatoriApp;

  return {
    sandbox,
    windowObj,
    documentObj,
    elements,
    timers,
    i18nObj,
    advanceTime(ms) { fakeNow += ms; }
  };
}

function makeDefaultFetch(calls, overrides = {}) {
  return async (url, opts) => {
    const u = String(url);
    calls.push({ url: u, signal: opts?.signal || null });
    if (overrides.handler) {
      const custom = overrides.handler(u, opts);
      if (custom !== undefined) return custom;
    }
    if (u === '/api/lines') {
      return { ok: true, status: 200, json: async () => ({ success: true, lines: [{ code: 'L1' }], operators: [] }) };
    }
    if (u.startsWith('/api/analytics/health') || u.startsWith('/api/health')) {
      return { ok: true, status: 200, json: async () => ({ success: true }) };
    }
    if (u.startsWith('/api/analytics/journalism')) {
      const h = new URL(u, 'http://localhost').searchParams.get('hours') || '24';
      return {
        ok: true,
        status: 200,
        json: async () => ({
          success: true,
          report: { hours: Number(h), summary: { totalStopVisits: Number(h) * 10 }, rankingMostDelayed: [], allStopDelays: [] }
        })
      };
    }
    if (u.startsWith('/api/analytics/network')) {
      return { ok: true, status: 200, json: async () => ({ success: true, operators: [] }) };
    }
    if (u.startsWith('/api/moventis')) {
      return {
        ok: true,
        status: 200,
        json: async () => ({
          success: true,
          enabled: true,
          lines: [],
          vehicles: [],
          vehicleCount: 2,
          vehicleCountsByLine: {},
          status: { requests: 5, lastOkAt: Date.now() },
          delays: { summary: { observations: 0 } }
        })
      };
    }
    if (u.startsWith('/api/analytics/termometre')) {
      const h = new URL(u, 'http://localhost').searchParams.get('hours') || '24';
      return {
        ok: true,
        status: 200,
        json: async () => ({
          success: true,
          termometre: {
            hours: Number(h),
            grade: 'B+',
            totalTripsAnalyzed: 120,
            onTimePct: 84,
            avgDelayMins: 1.4
          }
        })
      };
    }
    if (u.startsWith('/api/analytics/report/monthly')) {
      const m = new URL(u, 'http://localhost').searchParams.get('month') || '2026-11';
      return {
        ok: true,
        status: 200,
        json: async () => ({
          success: true,
          month: m,
          summary: { totalVisits: 500, onTimePct: 86 },
          linesPunctuality: [],
          hourlyPunctuality: [],
          worstStops: [],
          dataCoverage: {},
          methodology: 'test'
        })
      };
    }
    return { ok: true, status: 200, json: async () => ({ success: true }) };
  };
}

async function flushMicrotasks(n = 15) {
  for (let i = 0; i < n; i++) await Promise.resolve();
}

function attachRenderSpies(app) {
  const counts = { journalism: 0, termometre: 0, monthly: 0 };
  const origJ = app.renderJournalismReport.bind(app);
  const origT = app.renderTermometreScorecard.bind(app);
  const origM = app.renderMonthlyReport.bind(app);

  app.renderJournalismReport = function (...args) {
    counts.journalism++;
    return origJ(...args);
  };
  app.renderTermometreScorecard = function (...args) {
    counts.termometre++;
    return origT(...args);
  };
  app.renderMonthlyReport = function (...args) {
    counts.monthly++;
    return origM(...args);
  };
  return counts;
}

(async () => {
  console.log('🧪 Testing ObservatoriApp TTL report caches and DOM rebuild skipping...');

  // ── 1. Round trip across Overview, Termòmetre, Monthly, and back within TTL ──
  {
    const calls = [];
    const env = createObservatoriEnv({ fetchImpl: makeDefaultFetch(calls) });
    const app = new env.sandbox.__ObservatoriApp();
    const renders = attachRenderSpies(app);
    await flushMicrotasks();

    const countByPrefix = p => calls.filter(c => c.url.startsWith(p)).length;
    assert.equal(countByPrefix('/api/analytics/journalism'), 1, 'initial Overview fetches journalism once');
    assert.equal(countByPrefix('/api/analytics/network'), 1, 'initial Overview fetches network once');
    assert.equal(countByPrefix('/api/moventis'), 1, 'initial Overview fetches moventis once');
    assert.equal(renders.journalism, 1, 'initial Overview renders once');

    // Track arribo:dades-hours events on return to Overview
    const hoursEvents = [];
    env.documentObj.addEventListener('arribo:dades-hours', e => hoursEvents.push(e.detail.hours));

    // Switch to Termòmetre (first visit)
    app.setView('termometre');
    await flushMicrotasks();
    assert.equal(countByPrefix('/api/analytics/termometre'), 1, 'first Termòmetre visit fetches once');
    assert.equal(renders.termometre, 1, 'first Termòmetre visit renders once');

    // Switch to Monthly (first visit, default month resolves to 2026-11)
    app.setView('monthly');
    await flushMicrotasks();
    assert.equal(countByPrefix('/api/analytics/report/monthly'), 1, 'first Monthly visit fetches once');
    assert.equal(renders.monthly, 1, 'first Monthly visit renders once');
    assert.equal(app._currentMonthlyMonth, '2026-11', 'Monthly resolves default month from response');

    // Return to Overview -> Termòmetre -> Monthly within TTL
    app.setView('overview');
    await flushMicrotasks();
    app.setView('termometre');
    await flushMicrotasks();
    app.setView('monthly');
    await flushMicrotasks();

    assert.equal(countByPrefix('/api/analytics/journalism'), 1, 'return to Overview issues 0 repeat journalism fetches');
    assert.equal(countByPrefix('/api/analytics/network'), 1, 'return to Overview issues 0 repeat network fetches');
    assert.equal(countByPrefix('/api/moventis'), 1, 'return to Overview issues 0 repeat moventis fetches');
    assert.equal(countByPrefix('/api/analytics/termometre'), 1, 'return to Termòmetre issues 0 repeat fetches');
    assert.equal(countByPrefix('/api/analytics/report/monthly'), 1, 'return to Monthly issues 0 repeat fetches');

    // Zero repeat DOM rebuilds on unchanged return visits
    assert.equal(renders.journalism, 1, 'return to unchanged Overview skips renderJournalismReport');
    assert.equal(renders.termometre, 1, 'return to unchanged Termòmetre skips renderTermometreScorecard');
    assert.equal(renders.monthly, 1, 'return to unchanged Monthly skips renderMonthlyReport');

    // arribo:dades-hours still dispatched on Overview cache hit
    assert.deepEqual(hoursEvents, [24], 'arribo:dades-hours still dispatched on journalism cache hit');

    // Default Monthly aliasing when month is null/empty and _currentMonthlyMonth is cleared
    app._currentMonthlyMonth = null;
    await app.loadMonthlyReport(null);
    assert.equal(countByPrefix('/api/analytics/report/monthly'), 1, 'default Monthly request aliases to resolved res.month and hits cache');
    assert.equal(renders.monthly, 1, 'unchanged default Monthly hit skips renderMonthlyReport');

    ok('round trip across Overview, Termòmetre, Monthly, and Overview issues 0 repeat fetches and 0 redundant renders');
  }

  // ── 2. Scope and language changes re-render from cached data without fetch ──
  {
    const calls = [];
    const env = createObservatoriEnv({ fetchImpl: makeDefaultFetch(calls) });
    const app = new env.sandbox.__ObservatoriApp();
    await flushMicrotasks();
    const renders = attachRenderSpies(app);

    // Load Termòmetre and Monthly into cache
    app.setView('termometre');
    await flushMicrotasks();
    app.setView('monthly');
    await flushMicrotasks();
    const totalFetchesAfterWarm = calls.length;

    // Switch language to 'es' while on Monthly -> Monthly re-renders immediately from cache
    env.i18nObj.lang = 'es';
    env.documentObj.dispatchEvent({ type: 'arribo:lang' });
    await flushMicrotasks();
    assert.equal(renders.monthly, 2, 'language change re-renders active Monthly tab from memory');
    assert.equal(calls.length, totalFetchesAfterWarm, 'language change issues 0 fetch calls');

    // Switching back to Termòmetre (which was rendered in 'ca') re-renders in 'es' from cache without fetch
    app.setView('termometre');
    await flushMicrotasks();
    assert.equal(renders.termometre, 2, 'returning to Termòmetre after language change re-renders from cache');
    assert.equal(calls.length, totalFetchesAfterWarm, 'Termòmetre language re-render issues 0 fetch calls');

    // Switching back to Overview (which was rendered in 'ca') re-renders in 'es' from cache without fetch
    app.setView('overview');
    await flushMicrotasks();
    assert.equal(renders.journalism, 1, 'returning to Overview after language change re-renders from cache');
    assert.equal(calls.length, totalFetchesAfterWarm, 'Overview language re-render issues 0 fetch calls');

    // Switching scope to 'all' triggers re-render from cached data without fetch
    env.documentObj.body.dataset.dadesScope = 'all';
    env.documentObj.dispatchEvent({ type: 'arribo:scope', detail: { scope: 'all', dadesScope: 'all' } });
    await flushMicrotasks();
    assert.equal(renders.journalism, 2, 'scope change re-renders Overview from cached data');
    assert.equal(calls.length, totalFetchesAfterWarm, 'scope change issues 0 fetch calls');

    ok('scope and language changes re-render from cached data with 0 fetch calls');
  }

  // ── 3. Timeframe (24 -> 168 -> 24) and Month (2026-11 -> 2026-10 -> 2026-11) switching ──
  {
    const calls = [];
    const env = createObservatoriEnv({ fetchImpl: makeDefaultFetch(calls) });
    const app = new env.sandbox.__ObservatoriApp();
    await flushMicrotasks();
    const renders = attachRenderSpies(app);

    const journalismUrls = () => calls.filter(c => c.url.startsWith('/api/analytics/journalism')).map(c => c.url);
    assert.deepEqual(journalismUrls(), ['/api/analytics/journalism?hours=24']);

    // Switch to 168h -> uncached, fetches once and renders
    await app.loadJournalismReport(168);
    assert.deepEqual(journalismUrls(), ['/api/analytics/journalism?hours=24', '/api/analytics/journalism?hours=168']);
    assert.equal(renders.journalism, 1, '168h renders once');
    assert.equal(app.currentReport.hours, 168);

    // Switch back to 24h -> served from cache, re-renders because displayed key changed
    await app.loadJournalismReport(24);
    assert.deepEqual(journalismUrls(), ['/api/analytics/journalism?hours=24', '/api/analytics/journalism?hours=168']);
    assert.equal(renders.journalism, 2, 'switching back to 24h re-renders cached 24h report');
    assert.equal(app.currentReport.hours, 24);

    // Calling 24h again -> cache hit AND same rendered key, skips render
    await app.loadJournalismReport(24);
    assert.equal(renders.journalism, 2, 'repeating 24h skips redundant render');

    // Monthly switching: 2026-11 -> 2026-10 -> 2026-11
    const monthlyUrls = () => calls.filter(c => c.url.startsWith('/api/analytics/report/monthly')).map(c => c.url);
    await app.loadMonthlyReport(null); // resolves to 2026-11
    assert.equal(monthlyUrls().length, 1);
    assert.equal(renders.monthly, 1);

    await app.loadMonthlyReport('2026-10');
    assert.equal(monthlyUrls().length, 2);
    assert.equal(renders.monthly, 2);
    assert.equal(app._currentMonthlyMonth, '2026-10');

    await app.loadMonthlyReport('2026-11');
    assert.equal(monthlyUrls().length, 2, 'returning to 2026-11 serves from cache');
    assert.equal(renders.monthly, 3, 'returning to 2026-11 re-renders because displayed month changed');
    assert.equal(app._currentMonthlyMonth, '2026-11');

    ok('timeframe and month switching cache each key independently and serve earlier keys from cache');
  }

  // ── 4. Manual refresh button & loadActiveTab(true) clear all caches and refetch ──
  {
    const calls = [];
    const env = createObservatoriEnv({ fetchImpl: makeDefaultFetch(calls) });
    const app = new env.sandbox.__ObservatoriApp();
    await flushMicrotasks();

    // Populate all three report caches + incident cache
    app.setView('termometre');
    await flushMicrotasks();
    app.setView('monthly');
    await flushMicrotasks();
    app._incidentCache.set('all:168', { data: { success: true }, timestamp: env.sandbox.Date.now() });

    assert.equal(app._journalismCache.size, 1);
    assert.equal(app._termometreCache.size, 1);
    assert.equal(app._monthlyCache.size, 1);
    assert.equal(app._incidentCache.size, 1);

    // Click #btn-observatori-refresh while on Monthly
    env.elements.get('btn-observatori-refresh').dispatchEvent({ type: 'click', preventDefault() {} });
    await flushMicrotasks();

    assert.equal(app._journalismCache.size, 0, 'refresh button clears journalism cache');
    assert.equal(app._termometreCache.size, 0, 'refresh button clears termometre cache');
    assert.equal(app._incidentCache.size, 0, 'refresh button clears incident cache');
    assert.equal(app._monthlyCache.size, 1, 'refresh button repopulates active Monthly cache with fresh fetch');
    assert.equal(calls.filter(c => c.url.startsWith('/api/analytics/report/monthly')).length, 2, 'refresh button issues fresh Monthly request');

    // Repopulate Overview cache, then call loadActiveTab(true) directly
    app.setView('overview');
    await flushMicrotasks();
    assert.equal(app._journalismCache.size, 1);
    assert.equal(app._monthlyCache.size, 1);

    app.loadActiveTab(true);
    await flushMicrotasks();
    assert.equal(app._monthlyCache.size, 0, 'loadActiveTab(true) clears non-active Monthly cache');
    assert.equal(app._journalismCache.size, 1, 'loadActiveTab(true) repopulates active Overview cache');
    assert.equal(calls.filter(c => c.url.startsWith('/api/analytics/journalism')).length, 3, 'loadActiveTab(true) issues fresh journalism fetch');

    ok('manual refresh button and loadActiveTab(true) clear all report caches and issue fresh requests');
  }

  // ── 5. Failed HTTP (503), network errors, and success: false are never cached ──
  {
    const calls = [];
    let failMode = 'http503';
    const fetchImpl = makeDefaultFetch(calls, {
      handler(u) {
        if (u.startsWith('/api/analytics/journalism') || u.startsWith('/api/analytics/termometre') || u.startsWith('/api/analytics/report/monthly')) {
          if (failMode === 'http503') {
            return Promise.resolve({ ok: false, status: 503, json: async () => ({ success: false, error: 'warming up' }) });
          }
          if (failMode === 'successFalse') {
            return Promise.resolve({ ok: true, status: 200, json: async () => ({ success: false, error: 'not ready' }) });
          }
          if (failMode === 'http500WithSuccessTrue') {
            return Promise.resolve({ ok: false, status: 500, json: async () => ({ success: true, report: { summary: {} }, termometre: { grade: 'A', totalTripsAnalyzed: 1 }, month: '2026-11' }) });
          }
        }
        return undefined;
      }
    });

    const env = createObservatoriEnv({ fetchImpl });
    const app = new env.sandbox.__ObservatoriApp();
    await flushMicrotasks();

    await app.loadTermometre(24);
    await app.loadMonthlyReport(null);
    assert.equal(app._journalismCache.size, 0, '503 journalism response is never cached');
    assert.equal(app._termometreCache.size, 0, '503 termometre response is never cached');
    assert.equal(app._monthlyCache.size, 0, '503 monthly response is never cached');

    failMode = 'successFalse';
    await app.loadJournalismReport(24);
    await app.loadTermometre(24);
    await app.loadMonthlyReport(null);
    assert.equal(app._journalismCache.size, 0, 'success:false journalism response is never cached');
    assert.equal(app._termometreCache.size, 0, 'success:false termometre response is never cached');
    assert.equal(app._monthlyCache.size, 0, 'success:false monthly response is never cached');

    failMode = 'http500WithSuccessTrue';
    await app.loadJournalismReport(24);
    await app.loadTermometre(24);
    await app.loadMonthlyReport(null);
    assert.equal(app._journalismCache.size, 0, 'HTTP error journalism response is never cached');
    assert.equal(app._termometreCache.size, 0, 'HTTP error termometre response is never cached');
    assert.equal(app._monthlyCache.size, 0, 'HTTP error monthly response is never cached');

    // Now succeed and verify retry works and caches properly
    failMode = 'ok';
    await app.loadJournalismReport(24);
    await app.loadTermometre(24);
    await app.loadMonthlyReport(null);
    assert.equal(app._journalismCache.size, 1, 'successful journalism response caches after earlier failures');
    assert.equal(app._termometreCache.size, 1, 'successful termometre response caches after earlier failures');
    assert.equal(app._monthlyCache.size, 1, 'successful monthly response caches after earlier failures');

    ok('HTTP errors, 503 warm-up responses, and success:false payloads are never cached and retry cleanly');
  }

  // ── 6. TTL expiry, 30-entry cap, in-flight abort + aria-busy on hit, Moventis polling sync ──
  {
    const calls = [];
    let pendingTermometre = null;
    const fetchImpl = makeDefaultFetch(calls, {
      handler(u, opts) {
        if (u === '/api/analytics/termometre?hours=48') {
          return new Promise((resolve, reject) => {
            pendingTermometre = { signal: opts?.signal, resolve, reject };
            opts?.signal?.addEventListener('abort', () => {
              const err = new Error('aborted');
              err.name = 'AbortError';
              reject(err);
            }, { once: true });
          });
        }
        return undefined;
      }
    });

    const env = createObservatoriEnv({ fetchImpl });
    const app = new env.sandbox.__ObservatoriApp();
    await flushMicrotasks();

    await app.loadTermometre(24);
    await app.loadMonthlyReport('2026-11');

    // Trigger an in-flight Termòmetre request for 48h, then immediately switch back to cached 24h
    const p48 = app.loadTermometre(48);
    await flushMicrotasks(2);
    assert.ok(pendingTermometre && pendingTermometre.signal, '48h Termòmetre request is in flight');
    assert.equal(env.elements.get('journalism-termometre-container').getAttribute('aria-busy'), 'true');

    await app.loadTermometre(24);
    await p48;
    assert.equal(pendingTermometre.signal.aborted, true, 'cache hit aborts superseded in-flight request');
    assert.equal(env.elements.get('journalism-termometre-container').getAttribute('aria-busy'), 'false', 'cache hit clears aria-busy');
    assert.equal(app._termometreCache.has('48'), false, 'aborted request is not cached');

    // TTL expiry: advance 46000 ms (> 45000 ms for journalism & Termòmetre, < 300000 ms for Monthly)
    env.advanceTime(46000);
    await app.loadJournalismReport(24);
    await app.loadTermometre(24);
    await app.loadMonthlyReport('2026-11');
    assert.equal(calls.filter(c => c.url.startsWith('/api/analytics/journalism')).length, 2, 'journalism refetches after 45000 ms TTL');
    assert.equal(calls.filter(c => c.url === '/api/analytics/termometre?hours=24').length, 2, 'Termòmetre refetches after 45000 ms TTL');
    assert.equal(calls.filter(c => c.url.startsWith('/api/analytics/report/monthly')).length, 1, 'Monthly remains cached at 46000 ms (< 300000 ms TTL)');

    // Advance another 260000 ms (total 306000 ms > 300000 ms for Monthly)
    env.advanceTime(260000);
    await app.loadMonthlyReport('2026-11');
    assert.equal(calls.filter(c => c.url.startsWith('/api/analytics/report/monthly')).length, 2, 'Monthly refetches after 300000 ms TTL');

    // Bounded cache cap at 30 entries
    for (let i = 1; i <= 35; i++) {
      app._setBoundedCache(app._monthlyCache, `2025-${String(i).padStart(2, '0')}`, { data: { month: `2025-${i}` }, timestamp: env.sandbox.Date.now() });
    }
    assert.equal(app._monthlyCache.size, 30, 'cache map is capped at 30 entries');
    assert.equal(app._monthlyCache.has('2026-11'), false, 'oldest entry is evicted when cap is exceeded');
    assert.equal(app._monthlyCache.has('2025-35'), true, 'newest entry is retained');

    // 60-second Moventis polling updates this.moventisData and cached journalism entry for currentHours
    env.documentObj.body.dataset.dadesScope = 'est';
    app.currentTab = 'journalism';
    app.currentHours = 24;
    const movInterval = env.timers.find(t => t.kind === 'interval' && t.ms === 60000);
    assert.ok(movInterval, '60s Moventis polling interval is registered');
    const beforeMovCount = calls.filter(c => c.url.startsWith('/api/moventis')).length;
    await movInterval.fn();
    assert.equal(calls.filter(c => c.url.startsWith('/api/moventis')).length, beforeMovCount + 1, '60s Moventis poll fetches /api/moventis');
    assert.strictEqual(app._journalismCache.get('24').moventisData, app.moventisData, '60s Moventis poll updates cached journalism entry for currentHours');

    ok('TTL expiry, 30-entry eviction, in-flight abort + aria-busy clear, and 60s Moventis cache sync all pass');
  }

  // ── 7. Journalism report error recovery: HTTP 500, network failure, TimeoutError & retry ──
  {
    const calls = [];
    let mode = 'http500';
    const fetchImpl = makeDefaultFetch(calls, {
      handler(u) {
        if (!u.startsWith('/api/analytics/journalism')) return undefined;
        if (mode === 'http500') {
          return Promise.resolve({ ok: false, status: 500, json: async () => ({ error: 'boom' }) });
        }
        if (mode === 'network') {
          return Promise.reject(new TypeError('Failed to fetch'));
        }
        if (mode === 'timeout') {
          const err = new Error('Request timed out after 10000ms');
          err.name = 'TimeoutError';
          return Promise.reject(err);
        }
        return undefined;
      }
    });

    const env = createObservatoriEnv({ fetchImpl });
    env.i18nObj.t = (k, p) => (p && p.err ? `${k}:${p.err}` : (p && p.status ? `${k}:${p.status}` : k));
    const container = env.elements.get('journalism-content-container');
    let retryClick = null;
    container.querySelector = sel => (sel === '[data-observatori-retry]'
      ? { addEventListener(type, fn) { if (type === 'click') retryClick = fn; } }
      : null);

    const app = new env.sandbox.__ObservatoriApp();
    await flushMicrotasks();

    // HTTP 500 renders role="alert" + localized HTTP error (never noReportData or raw "HTTP 500")
    assert.match(container.innerHTML, /role="alert"/, 'HTTP 500 renders role="alert"');
    assert.ok(!container.innerHTML.includes('dades.noReportData'), 'HTTP 500 does not fall back to noReportData');
    assert.match(container.innerHTML, /common\.errHttp/, 'HTTP 500 uses localized common.errHttp');
    assert.equal(typeof retryClick, 'function', 'HTTP 500 wires retry button');

    // Network failure renders common.errNetwork without leaking "Failed to fetch"
    mode = 'network';
    await app.loadJournalismReport(24, true);
    assert.match(container.innerHTML, /role="alert"/, 'network error renders role="alert"');
    assert.ok(!container.innerHTML.includes('Failed to fetch'), 'network error does not leak raw TypeError message');
    assert.match(container.innerHTML, /common\.errNetwork/, 'network error uses localized common.errNetwork');

    // TimeoutError renders common.errTimeout without leaking raw message
    mode = 'timeout';
    await app.loadJournalismReport(168, true);
    assert.match(container.innerHTML, /role="alert"/, 'TimeoutError renders role="alert"');
    assert.ok(!container.innerHTML.includes('10000ms'), 'TimeoutError does not leak raw Error message');
    assert.match(container.innerHTML, /common\.errTimeout/, 'TimeoutError uses localized common.errTimeout');

    // Language switch re-renders active journalism error in the new language
    env.i18nObj.t = (k, p) => `ES:${k}${p && p.err ? ':' + p.err : ''}`;
    app.onLangChange();
    assert.match(container.innerHTML, /ES:dades\.reportLoadError:ES:common\.errTimeout/, 'onLangChange re-renders journalism error');

    // Clicking retry reloads the exact failed timeframe (168h) and recovers
    mode = 'ok';
    const beforeRetry = calls.filter(c => c.url === '/api/analytics/journalism?hours=168').length;
    retryClick();
    await flushMicrotasks(8);
    assert.equal(
      calls.filter(c => c.url === '/api/analytics/journalism?hours=168').length,
      beforeRetry + 1,
      'retry button reloads failed timeframe (168h)'
    );
    assert.ok(!container.innerHTML.includes('role="alert"'), 'successful retry replaces alert with report');

    ok('Journalism report HTTP 500, network failure, TimeoutError, lang re-render, and retry recovery verified');
  }

  console.log('🎉 ALL OBSERVATORI REPORT CACHE TESTS PASSED!');
})().catch(err => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
