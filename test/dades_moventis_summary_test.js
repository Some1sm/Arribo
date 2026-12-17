/**
 * test/dades_moventis_summary_test.js
 *
 * Verifies:
 *  1. Loading utils.js, observatori.js, and operators.js together on /dades?h=168
 *     issues 1 /api/lines call, 1 /api/moventis?hours=168&includeVehicles=false call,
 *     and 1 /api/analytics/operators?hours=168... call.
 *  2. Changing the period in operators.js aborts any in-flight /api/analytics/operators
 *     request via AbortController.
 *  3. renderMovHealth and renderMoventisLinesTableHtml render exact bus counts from
 *     vehicleCount and vehicleCountsByLine when vehicles is empty, with fallback to
 *     vehicles when summary fields are absent.
 *  4. Initial arribo:scope dispatch does not invoke renderJournalismReport twice when
 *     the active scope has not changed, while genuine scope changes still re-render.
 */
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..');
const read = f => fs.readFileSync(path.join(root, f), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const utilsSrc = read('public/js/utils.js');
const obsSrc = read('public/js/observatori.js');
const opsSrc = read('public/js/operators.js');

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

function createDadesEnv({ search = '?h=168', fetchImpl, loadUtils = true } = {}) {
  const winEt = makeEventTarget();
  const docEt = makeEventTarget();
  const elements = new Map();
  const register = (id, extra) => {
    const el = makeEl(id, extra);
    elements.set(id, el);
    return el;
  };

  register('operators-section');
  register('operators-body');
  register('operators-updated');
  register('dades-scope-wrap');
  register('dades-scope');
  register('journalism-content-container');
  register('journalism-line-filter');
  register('data-health-grid');
  register('data-health-timestamp');
  const footerSources = register('footer-sources');
  footerSources.setAttribute('data-autoload', '');

  const body = makeEl('body');
  const docEl = makeEl('html');
  const storage = new Map();

  class CustomEventPoly {
    constructor(type, init = {}) {
      this.type = type;
      this.detail = init.detail;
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

  const windowObj = {
    ...winEt,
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
    Intl, Date, Math, JSON, Object, Array, String, Number, Boolean, Promise, RegExp, Map, Set, Error, isNaN, parseInt, parseFloat, encodeURIComponent
  };
  sandbox.globalThis = sandbox;
  windowObj.globalThis = sandbox;

  vm.createContext(sandbox);
  if (loadUtils) {
    vm.runInContext(utilsSrc, sandbox, { filename: 'utils.js' });
  }
  return { sandbox, windowObj, documentObj, elements, timers };
}

async function flushMicrotasks(n = 10) {
  for (let i = 0; i < n; i++) await Promise.resolve();
}

(async () => {
  console.log('🧪 Testing /dades Moventis summary mode & shared fetches...');

  // ── 1. Cold /dades?h=168 load: deduplicated /api/lines, /api/moventis, /api/analytics/operators ──
  {
    const calls = [];
    const fetchImpl = async (url, opts) => {
      calls.push({ url: String(url), signal: opts?.signal || null });
      const u = String(url);
      if (u === '/api/lines') {
        return { ok: true, status: 200, json: async () => ({ success: true, lines: [{ code: 'L1' }, { code: 'L2' }], operators: [{ id: 'mataro' }] }) };
      }
      if (u.startsWith('/api/moventis')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            enabled: true,
            lines: [{ code: 'C-10', name: 'Mataró - BCN', lineRef: 'moventis:C-10', routes: [{ dest: 'BCN', stops: 20 }] }],
            vehicles: [],
            vehicleCount: 4,
            vehicleCountsByLine: { 'C-10': 4 },
            status: { requests: 10, lastOkAt: Date.now(), sampledStops: 12 },
            delays: { summary: { observations: 0 } }
          })
        };
      }
      if (u.startsWith('/api/analytics/operators')) {
        return { ok: true, status: 200, json: async () => ({ success: true, operators: [{ id: 'rodalies', name: 'Rodalies', shortName: 'Rodalies', visits: 100, tier: 'measured' }] }) };
      }
      if (u.startsWith('/api/analytics/journalism')) {
        return { ok: true, status: 200, json: async () => ({ success: true, report: { summary: { totalStopVisits: 10 }, rankingMostDelayed: [], allStopDelays: [] } }) };
      }
      if (u.startsWith('/api/analytics/network')) {
        return { ok: true, status: 200, json: async () => ({ success: true, operators: [] }) };
      }
      return { ok: true, status: 200, json: async () => ({ success: true }) };
    };

    const { sandbox, windowObj, documentObj } = createDadesEnv({ search: '?h=168', fetchImpl, loadUtils: true });
    // Execute deferred scripts in exact public/dades.html order: utils.js -> observatori.js -> operators.js
    vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori.js' });
    vm.runInContext(opsSrc, sandbox, { filename: 'operators.js' });
    // Now fire DOMContentLoaded (which triggers utils.js #footer-sources and observatori.js init)
    documentObj.dispatchEvent({ type: 'DOMContentLoaded' });
    windowObj.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushMicrotasks(20);

    const linesCalls = calls.filter(c => c.url === '/api/lines');
    const movCalls = calls.filter(c => c.url.startsWith('/api/moventis'));
    const opsCalls = calls.filter(c => c.url === '/api/analytics/operators' || c.url.startsWith('/api/analytics/operators?'));

    assert.equal(linesCalls.length, 1, `expected 1 /api/lines call, got ${linesCalls.length}: ${JSON.stringify(linesCalls.map(c => c.url))}`);
    assert.equal(movCalls.length, 1, `expected 1 /api/moventis call, got ${movCalls.length}: ${JSON.stringify(movCalls.map(c => c.url))}`);
    assert.equal(movCalls[0].url, '/api/moventis?hours=168&includeVehicles=false', `expected summary Moventis URL, got ${movCalls[0].url}`);
    assert.equal(opsCalls.length, 1, `expected 1 /api/analytics/operators call, got ${opsCalls.length}: ${JSON.stringify(opsCalls.map(c => c.url))}`);
    assert.ok(opsCalls[0].url.startsWith('/api/analytics/operators?hours=168'), `expected hours=168 on first operators call, got ${opsCalls[0].url}`);
    ok('cold /dades?h=168 load issues 1 /api/lines, 1 /api/moventis?hours=168&includeVehicles=false, and 1 /api/analytics/operators?hours=168');
  }

  // ── 2. Period change in operators.js aborts in-flight /api/analytics/operators via AbortController ──
  {
    const pendingOps = [];
    const fetchImpl = (url, opts) => {
      const u = String(url);
      if (u.startsWith('/api/analytics/operators')) {
        return new Promise((resolve, reject) => {
          const entry = { url: u, signal: opts?.signal || null, resolve, reject };
          pendingOps.push(entry);
          opts?.signal?.addEventListener('abort', () => {
            const err = new Error('aborted');
            err.name = 'AbortError';
            reject(err);
          }, { once: true });
        });
      }
      return Promise.resolve({ ok: true, status: 200, json: async () => ({ success: true, enabled: false, lines: [], vehicles: [] }) });
    };

    // Also verifies operators.js runs safely without utils.js or observatori.js
    const { sandbox, documentObj } = createDadesEnv({ search: '?h=24', fetchImpl, loadUtils: false });
    vm.runInContext(opsSrc, sandbox, { filename: 'operators.js' });
    await flushMicrotasks(5);

    assert.equal(pendingOps.length, 1, 'initial operators load in flight');
    assert.ok(pendingOps[0].signal, 'operators fetch receives an AbortSignal');
    assert.equal(pendingOps[0].signal.aborted, false, 'initial signal starts un-aborted');

    // Trigger period change via arribo:dades-hours
    documentObj.dispatchEvent({ type: 'arribo:dades-hours', detail: { hours: 48 } });
    await flushMicrotasks(5);

    assert.equal(pendingOps.length, 2, 'period change issues a second operators load');
    assert.equal(pendingOps[0].signal.aborted, true, 'first in-flight /api/analytics/operators request is aborted');
    assert.equal(pendingOps[1].signal.aborted, false, 'new /api/analytics/operators request stays active');
    assert.ok(pendingOps[1].url.includes('hours=48'), 'second operators request uses new hours=48');

    // Trigger another period change via section click on [data-op-hours]
    const section = documentObj.getElementById('operators-section');
    section.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-hours]' ? { dataset: { opHours: '168' } } : null) }
    });
    await flushMicrotasks(5);

    assert.equal(pendingOps.length, 3, 'button click issues a third operators load');
    assert.equal(pendingOps[1].signal.aborted, true, 'second in-flight request is aborted on click');
    assert.equal(pendingOps[2].signal.aborted, false, 'third request stays active');
    assert.ok(pendingOps[2].url.includes('hours=168'), 'third request uses hours=168');
    ok('period changes in operators.js abort in-flight /api/analytics/operators requests via AbortController');
  }

  // ── 3. renderMovHealth & renderMoventisLinesTableHtml read vehicleCount/vehicleCountsByLine with fallback ──
  {
    const { sandbox, elements } = createDadesEnv({ search: '?xarxa=moventis', fetchImpl: async () => ({ ok: true, json: async () => ({}) }), loadUtils: true });
    vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori.js' });
    const app = Object.create(sandbox.__ObservatoriApp.prototype);

    const summaryPayload = {
      enabled: true,
      lines: [
        { code: 'C-10', name: 'Mataró - BCN', lineRef: 'moventis:C-10', routes: [{ dest: 'BCN', stops: 30 }] },
        { code: 'C-30', name: 'Mataró - Vilassar', lineRef: 'moventis:C-30', routes: [{ dest: 'Vilassar', stops: 15 }] }
      ],
      vehicles: [],
      vehicleCount: 7,
      vehicleCountsByLine: { 'C-10': 5, 'C-30': 2 },
      status: { requests: 20, lastOkAt: Date.now(), sampledStops: 14, requestGapSec: 11 }
    };

    app.renderMovHealth(summaryPayload);
    const healthHtml = elements.get('data-health-grid').innerHTML;
    assert.ok(healthHtml.includes('>7<'), `renderMovHealth should display vehicleCount 7, got: ${healthHtml}`);

    const tableHtml = app.renderMoventisLinesTableHtml(summaryPayload);
    assert.ok(tableHtml.includes('<td>5</td>'), `renderMoventisLinesTableHtml should display C-10 count 5, got: ${tableHtml}`);
    assert.ok(tableHtml.includes('<td>2</td>'), `renderMoventisLinesTableHtml should display C-30 count 2, got: ${tableHtml}`);

    // Fallback when summary fields are absent and legacy vehicles[] is present
    const legacyPayload = {
      enabled: true,
      lines: [
        { code: 'C-10', name: 'Mataró - BCN', lineRef: 'moventis:C-10', routes: [{ dest: 'BCN', stops: 30 }] }
      ],
      vehicles: [{ lineCode: 'C-10' }, { lineCode: 'C-10' }, { lineCode: 'C-10' }],
      status: { requests: 20, lastOkAt: Date.now(), sampledStops: 14, requestGapSec: 11 }
    };
    app.renderMovHealth(legacyPayload);
    assert.ok(elements.get('data-health-grid').innerHTML.includes('>3<'), 'renderMovHealth falls back to vehicles.length');
    const legacyTableHtml = app.renderMoventisLinesTableHtml(legacyPayload);
    assert.ok(legacyTableHtml.includes('<td>3</td>'), 'renderMoventisLinesTableHtml falls back to vehicles[] counts');
    ok('renderMovHealth and renderMoventisLinesTableHtml render exact bus counts from summary fields and fall back to vehicles[]');
  }

  // ── 4. Initial arribo:scope dispatch does not invoke renderJournalismReport twice for same scope ──
  {
    const { sandbox, documentObj } = createDadesEnv({ search: '?xarxa=mataro', fetchImpl: async () => ({ ok: true, json: async () => ({}) }), loadUtils: true });
    vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori.js' });
    const app = Object.create(sandbox.__ObservatoriApp.prototype);
    app.currentTab = 'journalism';
    app.currentReport = { summary: { totalStopVisits: 5 } };
    app.renderLineFilter = () => {};
    app.updateUrl = () => {};
    app.syncGpsGapScope = () => {};
    app.renderDataHealth = () => {};

    let renderCalls = 0;
    app.renderJournalismReport = function () {
      renderCalls++;
      this._lastRenderedScope = this._activeScopeKey();
    };

    // Simulate initial render under bus/mataro scope
    documentObj.body.dataset.dadesScope = 'bus';
    app.renderJournalismReport(app.currentReport);
    assert.equal(renderCalls, 1, 'initial render runs once');

    // Dispatching arribo:scope for the same scope must NOT trigger a second render
    app.onScopeChange({ detail: { scope: 'mataro', dadesScope: 'bus' } });
    assert.equal(renderCalls, 1, 'same-scope arribo:scope skips redundant renderJournalismReport');

    // Switching to a genuinely different scope MUST re-render
    documentObj.body.dataset.dadesScope = 'all';
    app.onScopeChange({ detail: { scope: 'all', dadesScope: 'all' } });
    assert.equal(renderCalls, 2, 'actual scope change triggers renderJournalismReport');

    // Repeating the new scope again must not re-render
    app.onScopeChange({ detail: { scope: 'all', dadesScope: 'all' } });
    assert.equal(renderCalls, 2, 'repeated all-scope arribo:scope skips redundant render');
    ok('initial arribo:scope dispatch deduplicates renderJournalismReport when scope is unchanged');
  }

  // ── 5. renderDataHealth: all-unknown neutral summary, single HTML escaping, and fleetHtml ──
  {
    const { sandbox, elements } = createDadesEnv({ search: '?xarxa=mataro', fetchImpl: async () => ({ ok: true, json: async () => ({}) }), loadUtils: true });
    vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori.js' });
    const app = Object.create(sandbox.__ObservatoriApp.prototype);

    // Stub i18n so interpolation values (including special characters) appear in rendered output
    sandbox.window.ArriboI18n = {
      lang: 'ca',
      t(key, vars) {
        if (!vars) return key;
        return `${key}:${Object.entries(vars).map(([k, v]) => `${k}=${v}`).join(',')}`;
      }
    };

    // 5a. Null payload -> all items unknown -> dh-none neutral summary and no dh-cols-3
    app.renderDataHealth(null);
    const nullHtml = elements.get('data-health-grid').innerHTML;
    assert.ok(nullHtml.includes('class="dh-summary dh-none"'), `expected dh-none neutral summary for null payload, got: ${nullHtml}`);
    assert.ok(nullHtml.includes('dades.dhSummaryNone'), 'all-unknown summary uses dhSummaryNone');
    assert.ok(!nullHtml.includes('dh-cols-3'), 'renderDataHealth never adds dh-cols-3');
    assert.ok(nullHtml.includes('<div class="dh-fleet">'), 'renderDataHealth renders empty fleet block');
    assert.ok(elements.get('data-health-timestamp').textContent.length > 0, 'renderDataHealth updates timestamp');

    // 5b. Special characters in descriptions are escaped once (no double-escaping) + fleetHtml chips & tone
    const specialMsg = '<img src=x> & "quote" \'single\'';
    app.renderDataHealth({
      upstreamCanary: { ok: false, error: specialMsg },
      upstreamKnown: true,
      lastError: null,
      fleetAnomaly: { detected: true, message: specialMsg },
      fleet: {
        totalLiveGps: 2,
        totalEstimated: 1,
        totalScheduledBuses: 5,
        complete: true,
        lines: [
          { lineCode: 'L1', available: true, liveGpsVehicles: 2, estimatedVehicles: 1, scheduledBuses: 5, notDrawn: { colocated: 2 } }
        ]
      },
      scheduleDrift: { drift: false },
      season: { seasonKnown: true, season: 'winter', seasonSource: 'calendar' },
      seasonOutlook: { warning: specialMsg },
      holidaysKnownForYear: true,
      reportFreshness: [{ fresh: true }]
    });
    const fullHtml = elements.get('data-health-grid').innerHTML;
    assert.ok(fullHtml.includes('class="dh-summary dh-bad"'), `expected dh-bad summary when canary fails, got: ${fullHtml}`);
    assert.ok(!fullHtml.includes('dh-cols-3'), 'renderDataHealth omits dh-cols-3');
    assert.ok(fullHtml.includes('&lt;img src=x&gt; &amp; &quot;quote&quot;'), 'special HTML characters are escaped');
    assert.ok(!fullHtml.includes('&amp;lt;'), 'descriptions must not be double-escaped');
    assert.ok(!fullHtml.includes('&amp;amp;'), 'ampersands must not be double-escaped');
    assert.ok(!fullHtml.includes('<img src=x>'), 'raw HTML tags must not appear in descriptions');
    assert.ok(fullHtml.includes('<div class="dh-fleet">') && fullHtml.includes('<div class="dh-lines">') && fullHtml.includes('L1'), 'fleetHtml renders fleet summary and line chips');
    // Fleet has 2/5 GPS (< 70%) -> status-warning -> contributes to problem count (1 bad + 3 warn = 4)
    assert.ok(fullHtml.includes('dades.dhSummaryWarnMany:n=4'), `fleet warning tone should count in summary problems, got: ${fullHtml}`);

    // 5c. Mixed ok + unknown items appends dhSummaryUnknown
    app.renderDataHealth({
      upstreamCanary: { ok: true, checkedAt: Date.now() },
      upstreamKnown: true,
      lastError: null,
      fleetAnomaly: { detected: false },
      fleet: null,
      scheduleDrift: { drift: false },
      season: { seasonKnown: true, season: 'winter', seasonSource: 'calendar' },
      seasonOutlook: {},
      holidaysKnownForYear: true,
      reportFreshness: [{ fresh: true }]
    });
    const mixedHtml = elements.get('data-health-grid').innerHTML;
    assert.ok(mixedHtml.includes('class="dh-summary dh-ok"'), 'mixed ok+unknown summary stays dh-ok');
    assert.ok(mixedHtml.includes('dades.dhSummaryUnknown:n=1'), 'mixed ok+unknown appends unknown count');
    ok('renderDataHealth handles all-unknown neutral summary, single HTML escaping, fleetHtml, and mixed unknown counts');
  }

  // ── 6. renderRailHealth: dh-cols-3 toggling, escaping, and tone summary ──
  {
    const { sandbox, elements } = createDadesEnv({ search: '?xarxa=rodalies', fetchImpl: async () => ({ ok: true, json: async () => ({}) }), loadUtils: true });
    vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori.js' });
    const app = Object.create(sandbox.__ObservatoriApp.prototype);
    app.currentHours = 24;
    sandbox.window.ArriboI18n = {
      lang: 'ca',
      t(key, vars) {
        if (!vars) return key;
        return `${key}:${Object.entries(vars).map(([k, v]) => `${k}=${v}`).join(',')}`;
      }
    };

    // 6a. 6 items (feed + fresh + trains + dropped + cancelled + tier) -> dh-cols-3 enabled
    app.renderRailHealth({
      feed: { fetchAgeSec: 30, vehiclesNow: 12, implausibleDropped: 0 },
      staleAfterSec: 180,
      agencyStats: { cancelled: 2 },
      tier: 'measured',
      method: 'gtfs_rt'
    });
    const sixItemHtml = elements.get('data-health-grid').innerHTML;
    assert.ok(sixItemHtml.includes('class="dh-list dh-cols-3"'), `6 items should enable dh-cols-3, got: ${sixItemHtml}`);
    assert.ok(sixItemHtml.includes('class="dh-summary dh-ok"'), 'all healthy rail checks produce dh-ok');

    // 6b. 5 items (without cancelled) -> dh-cols-3 omitted; error description escaped once
    app.renderRailHealth({
      feed: { vehiclesError: '<script>&"err"', fetchAgeSec: 250, vehiclesNow: 0, implausibleDropped: 1 },
      staleAfterSec: 180,
      agencyStats: {},
      tier: 'measured',
      method: 'gtfs_rt'
    });
    const fiveItemHtml = elements.get('data-health-grid').innerHTML;
    assert.ok(fiveItemHtml.includes('class="dh-list"') && !fiveItemHtml.includes('dh-cols-3'), `5 items should not enable dh-cols-3, got: ${fiveItemHtml}`);
    assert.ok(fiveItemHtml.includes('class="dh-summary dh-bad"'), 'feed error produces dh-bad summary');
    assert.ok(fiveItemHtml.includes('&lt;script&gt;&amp;&quot;err&quot;'), 'rail feed error is HTML-escaped');
    assert.ok(!fiveItemHtml.includes('&amp;lt;'), 'rail feed error is not double-escaped');
    ok('renderRailHealth toggles dh-cols-3 by item count and escapes descriptions once');
  }

  // ── 7. buildHealthItem & renderHealthPanel edge cases: tone fallback and missing DOM nodes ──
  {
    const { sandbox, elements } = createDadesEnv({ search: '?xarxa=mataro', fetchImpl: async () => ({ ok: true, json: async () => ({}) }), loadUtils: true });
    vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori.js' });
    const app = Object.create(sandbox.__ObservatoriApp.prototype);

    const unknownItem = app.buildHealthItem('T<1>', 'status-unknown', 'B&2', 'D"3"');
    assert.equal(unknownItem.tone, 'none', 'unknown badgeClass falls back to tone none');
    assert.ok(unknownItem.html.includes('class="data-health-item dh-none"'), 'unknown badgeClass uses dh-none class');
    assert.ok(unknownItem.html.includes('T&lt;1&gt;') && unknownItem.html.includes('B&amp;2') && unknownItem.html.includes('D&quot;3&quot;'), 'buildHealthItem escapes title, badgeText, and description');

    // Missing #data-health-timestamp does not throw and still renders #data-health-grid
    elements.delete('data-health-timestamp');
    app.renderHealthPanel([unknownItem], { includeUnknownSummary: true });
    assert.ok(elements.get('data-health-grid').innerHTML.includes('class="dh-summary dh-none"'), 'renderHealthPanel succeeds without #data-health-timestamp');

    // Missing #data-health-grid returns early without throwing or touching timestamp
    elements.delete('data-health-grid');
    const tsEl = makeEl('data-health-timestamp');
    tsEl.textContent = 'unchanged';
    elements.set('data-health-timestamp', tsEl);
    app.renderHealthPanel([unknownItem], { includeUnknownSummary: true });
    assert.equal(tsEl.textContent, 'unchanged', 'renderHealthPanel returns early without updating timestamp when #data-health-grid is absent');
    ok('buildHealthItem tone fallback and renderHealthPanel missing-DOM edge cases pass');
  }

  console.log('🎉 ALL DADES MOVENTIS SUMMARY & SHARED FETCH TESTS PASSED!');
})().catch(err => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
