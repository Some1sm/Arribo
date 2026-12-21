/**
 * test/operators_panel_state_test.js
 *
 * Offline Node VM behavioral test suite for public/js/screens/observatori/operators.js:
 *  1. Scope synchronization (applyScope, setScope, popstate, arribo:set-scope,
 *     unknown scope fallback to 'all', Moventis scope, focus preservation, arribo:scope events)
 *  2. Tier grouping & card rendering (tierBadge, methodLine, renderTierGroup,
 *     bucketBar, feedLine, linesTable, stationsList, card, wordHeader)
 *  3. 30-day & 90-day trend caching, missing-day gaps, partial-day & cancellation notes,
 *     and fetch error fallback (dayList, trendHtml, fillTrend, loadTrend, loadTrends)
 *  4. Line drilldown behavior (hourStrip service-day ordering from 04h, lineDetailHtml,
 *     loadLine with lineSeq stale-response rejection, close-button cleanup, error fallback)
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
  const el = {
    id,
    innerHTML: '',
    textContent: '',
    hidden: false,
    style: {},
    dataset: {},
    isConnected: true,
    focused: 0,
    ...et,
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    removeAttribute(k) { attrs.delete(k); },
    querySelector: () => null,
    querySelectorAll: () => [],
    closest: () => null,
    contains: () => false,
    appendChild: child => child,
    focus() { el.focused++; },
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
  return el;
}

function makeFakeDate(initialNow) {
  let nowMs = initialNow;
  const RealDate = Date;
  class FakeDate extends RealDate {
    constructor(...args) {
      if (args.length === 0) super(nowMs);
      else super(...args);
    }
    static now() { return nowMs; }
    static advance(ms) { nowMs += ms; }
    static setNow(ms) { nowMs = ms; }
  }
  return FakeDate;
}

function createOperatorsEnv({
  search = '',
  fetchImpl,
  initialNow = Date.UTC(2026, 9, 15, 10, 0, 0),
  loadUtils = true,
  i18n = null
} = {}) {
  const winEt = makeEventTarget();
  const docEt = makeEventTarget();
  const elements = new Map();
  const register = (id, extra) => {
    const el = makeEl(id, extra);
    elements.set(id, el);
    return el;
  };

  // Track synthetic bar elements parsed from data-bar-h attributes on demand
  const parseBars = (html) => {
    const bars = [];
    for (const m of String(html || '').matchAll(/data-bar-h="(\d+)"/g)) {
      bars.push({ dataset: { barH: m[1] }, style: {} });
    }
    return bars;
  };

  const section = register('operators-section');
  const body = register('operators-body', {
    _bars: [],
    querySelectorAll(sel) {
      if (sel === '[data-bar-h]') {
        this._bars = parseBars(this.innerHTML);
        return this._bars;
      }
      return [];
    }
  });
  register('operators-updated');
  register('dades-scope-wrap');
  const scopeDock = register('dades-scope');
  const eyebrow = register('dades-eyebrow');
  eyebrow.setAttribute('data-i18n', 'dades.eyebrow');
  const intro = register('dades-intro');
  intro.setAttribute('data-i18n', 'dades.intro');

  // Helper to ensure dynamic hosts (op-trend-*, op-trend-line-*, op-line-detail-*)
  // exist when public/js/screens/observatori/operators.js looks them up after setting body.innerHTML.
  const ensureDynamicEl = (id) => {
    if (elements.has(id)) return elements.get(id);
    if (id.startsWith('op-trend-line-') || id.startsWith('op-trend-') || id.startsWith('op-line-detail-')) {
      const el = register(id, {
        _bars: [],
        querySelectorAll(sel) {
          if (sel === '[data-bar-h]') {
            this._bars = parseBars(this.innerHTML);
            return this._bars;
          }
          return [];
        }
      });
      return el;
    }
    return null;
  };

  // Keep dynamic op-trend-line-<agency>.dataset.line in sync when body or detail innerHTML updates
  const syncLineHostDataset = (html) => {
    for (const m of String(html || '').matchAll(/id="(op-trend-line-[^"]+)"[^>]*data-line="([^"]*)"/g)) {
      const host = ensureDynamicEl(m[1]);
      if (host) host.dataset.line = m[2];
    }
  };
  const wrapInnerHtml = (el, isRootBody = false) => {
    let val = '';
    Object.defineProperty(el, 'innerHTML', {
      get() { return val; },
      set(v) {
        val = String(v);
        if (isRootBody) {
          for (const [id, child] of elements.entries()) {
            if (id.startsWith('op-line-detail-')) child.innerHTML = '';
          }
        }
        syncLineHostDataset(val);
      },
      enumerable: true,
      configurable: true
    });
  };
  wrapInnerHtml(body, true);

  const docBody = makeEl('body');
  const docEl = makeEl('html');
  const storage = new Map();
  const FakeDate = makeFakeDate(initialNow);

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

  const replaceStateCalls = [];
  const documentObj = {
    ...docEt,
    title: 'Initial Title',
    hidden: false,
    activeElement: null,
    head: makeEl('head', { appendChild() {} }),
    body: docBody,
    documentElement: docEl,
    createElement: tag => makeEl(tag),
    getElementById(id) {
      if (elements.has(id)) return elements.get(id);
      if (id.startsWith('op-line-detail-')) {
        const el = ensureDynamicEl(id);
        if (el) wrapInnerHtml(el);
        return el;
      }
      if (id.startsWith('op-trend-')) {
        return ensureDynamicEl(id);
      }
      return null;
    },
    querySelector: () => null,
    querySelectorAll: () => []
  };

  const defaultI18n = i18n || {
    lang: 'ca',
    t(key, vars) {
      if (!vars || !Object.keys(vars).length) return key;
      const pairs = Object.keys(vars).sort().map(k => `${k}=${vars[k]}`).join(',');
      return `${key}[${pairs}]`;
    },
    list(xs) {
      return xs.length <= 1 ? (xs[0] || '') : `${xs.slice(0, -1).join(', ')} i ${xs[xs.length - 1]}`;
    }
  };

  const windowObj = {
    ...winEt,
    location: locationObj,
    document: documentObj,
    ArriboI18n: defaultI18n,
    history: {
      replaceState(_s, _t, u) {
        replaceStateCalls.push(String(u));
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
  const clearedIntervals = [];
  const sandbox = {
    window: windowObj,
    document: documentObj,
    history: windowObj.history,
    localStorage: windowObj.localStorage,
    fetch: fetchImpl,
    AbortController,
    CustomEvent: CustomEventPoly,
    CSS: { escape: s => String(s).replace(/[^a-zA-Z0-9_-]/g, '\\$&') },
    URL,
    URLSearchParams,
    console,
    requestAnimationFrame: fn => fn(),
    setTimeout: (fn, ms) => { const id = timers.length + 1; timers.push({ id, fn, ms, kind: 'timeout' }); return id; },
    clearTimeout: () => {},
    setInterval: (fn, ms) => { const id = timers.length + 1; timers.push({ id, fn, ms, kind: 'interval' }); return id; },
    clearInterval: (id) => { clearedIntervals.push(id); },
    Date: FakeDate,
    Intl, Math, JSON, Object, Array, String, Number, Boolean, Promise, RegExp, Map, Set, Error, isNaN, parseInt, parseFloat, encodeURIComponent
  };
  sandbox.globalThis = sandbox;
  windowObj.globalThis = sandbox;

  fl.runFilesInContext(loadUtils ? fl.SHARED_UTILS_FILES : [], sandbox);
  return {
    sandbox,
    windowObj,
    documentObj,
    elements,
    section,
    body,
    scopeDock,
    locationObj,
    replaceStateCalls,
    FakeDate,
    timers,
    clearedIntervals
  };
}

async function flushMicrotasks(n = 15) {
  for (let i = 0; i < n; i++) await Promise.resolve();
}

function jsonResponse(payload, { ok: isOk = true, status = 200 } = {}) {
  return Promise.resolve({
    ok: isOk,
    status,
    json: async () => payload
  });
}

(async () => {
  console.log('🧪 Testing public/js/screens/observatori/operators.js offline VM behavioral suite...');

  // ── 1. Scope synchronization: applyScope, setScope, popstate, arribo:set-scope ──
  {
    const scopeEvents = [];
    const fetchImpl = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) {
        return jsonResponse({ success: true, enabled: true, lines: [], vehicles: [] });
      }
      if (u === '/api/lines') {
        return jsonResponse({ success: true, lines: [], operators: [] });
      }
      if (u.startsWith('/api/analytics/operators?')) {
        return jsonResponse({
          success: true,
          generatedAt: Date.UTC(2026, 9, 15, 10, 0, 0),
          operators: [
            { id: 'rodalies', name: 'Rodalies de Catalunya', shortName: 'Rodalies', mode: 'rail', tier: 'measured', visits: 120, trips: 14, onTimeMaxMins: 5, onTimePct: 84, avgDelay: 3.2, maxDelay: 18, hasHistory: false },
            { id: 'fgc', name: 'Ferrocarrils', shortName: 'FGC', mode: 'rail', tier: 'measured', visits: 80, trips: 10, onTimeMaxMins: 3, onTimePct: 96, avgDelay: 0.4, maxDelay: 4, hasHistory: false }
          ]
        });
      }
      return jsonResponse({ success: true });
    };

    // 1a. Unknown ?xarxa= falls back to 'all' and emits arribo:scope
    const env = createOperatorsEnv({ search: '?xarxa=unknown_net', fetchImpl });
    env.documentObj.addEventListener('arribo:scope', ev => scopeEvents.push(ev.detail));

    // Simulate active focus on a scope pill before render to verify focus restoration
    const focusedPill = makeEl('', { dataset: { dadesScope: 'rodalies' } });
    focusedPill.closest = sel => (sel === '[data-dades-scope]' ? focusedPill : null);
    env.documentObj.activeElement = focusedPill;
    const restoredPill = makeEl('', { dataset: { dadesScope: 'rodalies' } });
    env.scopeDock.querySelector = sel => (sel === '[data-dades-scope="rodalies"]' ? restoredPill : null);

    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(20);

    assert.equal(env.documentObj.body.dataset.dadesScope, 'all', 'unknown ?xarxa falls back to all');
    assert.equal(scopeEvents.length, 1, 'initial render emits arribo:scope once');
    assert.deepEqual({ ...scopeEvents[0] }, { scope: 'all', dadesScope: 'all' });
    assert.equal(env.elements.get('dades-scope-wrap').hidden, false, 'scope selector is visible');
    assert.ok(env.scopeDock.innerHTML.includes('data-dades-scope="all"') && env.scopeDock.innerHTML.includes('data-dades-scope="mataro"'), 'scope dock includes all and mataro');
    assert.ok(env.scopeDock.innerHTML.includes('data-dades-scope="rodalies"') && env.scopeDock.innerHTML.includes('data-dades-scope="fgc"'), 'scope dock includes rail operators');
    assert.ok(env.scopeDock.innerHTML.includes('data-dades-scope="moventis"'), 'scope dock includes moventis when enabled');
    assert.equal(restoredPill.focused, 1, 'applyScope restores focus to previously focused scope pill');

    // 1b. Clicking a scope pill updates URL ?xarxa=, dataset.dadesScope, and emits arribo:scope
    env.scopeDock.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-dades-scope]' ? { dataset: { dadesScope: 'rodalies' } } : null) }
    });
    assert.equal(env.locationObj.search, '?xarxa=rodalies', 'setScope updates URL with ?xarxa=rodalies');
    assert.equal(env.documentObj.body.dataset.dadesScope, 'rail', 'rodalies maps to rail dadesScope');
    assert.deepEqual({ ...scopeEvents[scopeEvents.length - 1] }, { scope: 'rodalies', dadesScope: 'rail' });
    assert.ok(env.body.innerHTML.includes('id="op-rodalies"') && !env.body.innerHTML.includes('id="op-fgc"'), 'rail scope filters cards to selected operator');

    // 1c. Switching between two rail operators emits arribo:scope even though dadesScope stays 'rail'
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'fgc' } });
    assert.equal(env.locationObj.search, '?xarxa=fgc', 'arribo:set-scope updates URL to fgc');
    assert.equal(env.documentObj.body.dataset.dadesScope, 'rail');
    assert.deepEqual({ ...scopeEvents[scopeEvents.length - 1] }, { scope: 'fgc', dadesScope: 'rail' });
    assert.ok(env.body.innerHTML.includes('id="op-fgc"') && !env.body.innerHTML.includes('id="op-rodalies"'), 'switching to fgc renders only FGC card');

    // 1d. Switching to mataro and moventis via arribo:set-scope
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'mataro' } });
    assert.equal(env.documentObj.body.dataset.dadesScope, 'bus', 'mataro maps to bus');
    assert.equal(env.locationObj.search, '?xarxa=mataro');

    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'moventis' } });
    assert.equal(env.documentObj.body.dataset.dadesScope, 'est', 'moventis maps to est');
    assert.equal(env.locationObj.search, '?xarxa=moventis');

    // 1e. Switching back to 'all' removes ?xarxa from URL
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'all' } });
    assert.equal(env.locationObj.search, '', 'setScope(all) removes ?xarxa query param');
    assert.equal(env.documentObj.body.dataset.dadesScope, 'all');

    // 1f. Repeating same scope does not emit duplicate arribo:scope
    const countBeforeRepeat = scopeEvents.length;
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'all' } });
    assert.equal(scopeEvents.length, countBeforeRepeat, 'unchanged scope does not re-emit arribo:scope');

    // 1g. popstate updates scope from window.location.search
    env.locationObj.search = '?xarxa=rodalies';
    env.locationObj.href = 'http://localhost/dades?xarxa=rodalies';
    env.windowObj.dispatchEvent({ type: 'popstate' });
    assert.equal(env.documentObj.body.dataset.dadesScope, 'rail', 'popstate syncs scope to rodalies');
    assert.deepEqual({ ...scopeEvents[scopeEvents.length - 1] }, { scope: 'rodalies', dadesScope: 'rail' });
    ok('scope sync (applyScope, setScope, popstate, arribo:set-scope, unknown fallback, focus restore) verified');
  }

  // ── 1h. Inactive operators with movEnabled=false hides scope wrap and resets dadesScope ──
  {
    const scopeEvents = [];
    const fetchImpl = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) return jsonResponse({ success: true, operators: [] });
      return jsonResponse({ success: true });
    };
    const env = createOperatorsEnv({ search: '?xarxa=moventis', fetchImpl });
    env.documentObj.body.dataset.dadesScope = 'est';
    env.documentObj.addEventListener('arribo:scope', ev => scopeEvents.push(ev.detail));
    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(20);

    assert.equal(env.section.hidden, true, 'section hidden when no operators active');
    assert.equal(env.elements.get('dades-scope-wrap').hidden, true, 'scope wrap hidden when no train/moventis data');
    assert.equal(env.documentObj.body.dataset.dadesScope, undefined, 'dadesScope cleared when inactive');
    assert.deepEqual({ ...scopeEvents[0] }, { scope: 'mataro', dadesScope: '' });
    ok('inactive operators with Moventis disabled hides scope selector and resets dadesScope');
  }

  // ── 1i. Collapsible scope ranking (opWeight, Mataró Bus/Moventis pinning, MAX_PRIMARY=3), activeInExtra, and scopeDock toggle ──
  {
    const rankedOperatorsPayload = () => ({
      success: true,
      generatedAt: Date.UTC(2026, 9, 15, 10, 0, 0),
      operators: [
        // Deliberately unsorted to verify opWeight fallback order & pinning:
        // op_lines (lines.length=3 -> 3), op_vehicles (vehicles=5 -> 500),
        // op_obs (observations=5000 -> 5000), op_trains (trains=12 -> 1200),
        // op_summary_obs (summary.observations=2500 -> 2500)
        { id: 'op_lines', name: 'Line Net', shortName: 'LineNet', mode: 'bus', tier: 'measured', visits: 10, lines: [{ line: 'A' }, { line: 'B' }, { line: 'C' }], hasHistory: false },
        { id: 'op_vehicles', name: 'Vehicle Net', shortName: 'VehNet', mode: 'bus', tier: 'measured', visits: 10, vehicles: 5, lines: [{ line: 'V1' }], hasHistory: false },
        { id: 'op_obs', name: 'Obs Net', shortName: 'ObsNet', mode: 'rail', tier: 'measured', visits: 10, observations: 5000, trains: 1, lines: [{ line: 'O1' }], hasHistory: false },
        { id: 'op_trains', name: 'Train Net', shortName: 'TrainNet', mode: 'rail', tier: 'measured', visits: 10, trains: 12, lines: [{ line: 'T1' }], hasHistory: false },
        { id: 'op_summary_obs', name: 'Summary Obs Net', shortName: 'SumObs', mode: 'rail', tier: 'measured', visits: 10, summary: { observations: 2500 }, vehicles: 1, hasHistory: false }
      ]
    });

    const makeRankedFetch = ({ moventisEnabled = true } = {}) => (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: moventisEnabled, lines: [], vehicles: [] });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) return jsonResponse(rankedOperatorsPayload());
      return jsonResponse({ success: true });
    };

    // Ranking order, MAX_PRIMARY=3 split, collapsed initial state, and toggle click handler
    const env = createOperatorsEnv({ search: '', fetchImpl: makeRankedFetch({ moventisEnabled: true }) });
    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(25);

    const dockHtml = env.scopeDock.innerHTML;
    const toggleIdx = dockHtml.indexOf('data-dades-scope-toggle="1"');
    const extraMatch = /<span id="dades-scope-extra" class="dades-scope-extra([^"]*)" aria-hidden="([^"]+)"(?:\s+inert)?>([\s\S]*?)<\/span>/.exec(dockHtml);
    assert.ok(toggleIdx > 0, 'renders [data-dades-scope-toggle] when items exceed MAX_PRIMARY = 3');
    assert.ok(extraMatch, 'renders .dades-scope-extra wrapper for overflow scope pills');

    const primaryHtml = dockHtml.slice(0, toggleIdx);
    const primaryScopes = Array.from(primaryHtml.matchAll(/data-dades-scope="([^"]+)"/g), m => m[1]);
    const extraScopes = Array.from(extraMatch[3].matchAll(/data-dades-scope="([^"]+)"/g), m => m[1]);

    assert.deepEqual(
      primaryScopes,
      ['all', 'mataro', 'op_obs'],
      'MAX_PRIMARY=3 keeps all, Mataró Bus (pinned 1e9), and highest-weight operator in primary pills'
    );
    assert.deepEqual(
      extraScopes,
      ['op_summary_obs', 'op_trains', 'op_vehicles', 'op_lines', 'moventis'],
      'extra pills follow opWeight fallback order (observations, summary.observations, trains*100, vehicles*100, lines.length) with Moventis pinned at weight 1'
    );
    assert.ok(
      dockHtml.includes('class="pill dades-scope-toggle" data-dades-scope-toggle="1" aria-expanded="false"'),
      'toggle starts collapsed with aria-expanded="false" when active scope is in primary'
    );
    assert.equal(extraMatch[1].includes('is-open'), false, '.dades-scope-extra starts without is-open');
    assert.equal(extraMatch[2], 'true', '.dades-scope-extra starts with aria-hidden="true"');

    // Clicking [data-dades-scope-toggle] on scopeDock toggles .is-open, aria-expanded, and .dades-scope-extra aria-hidden
    const toggleEl = makeEl('scope-toggle');
    toggleEl.setAttribute('aria-expanded', 'false');
    const extraEl = makeEl('scope-extra');
    extraEl.setAttribute('aria-hidden', 'true');
    env.scopeDock.querySelector = sel => (sel === '.dades-scope-extra' ? extraEl : null);

    env.scopeDock.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-dades-scope-toggle]' ? toggleEl : null) }
    });
    assert.equal(toggleEl.classList.contains('is-open'), true, 'first toggle click adds .is-open to toggle');
    assert.equal(toggleEl.getAttribute('aria-expanded'), 'true', 'first toggle click sets aria-expanded="true"');
    assert.equal(extraEl.classList.contains('is-open'), true, 'first toggle click adds .is-open to .dades-scope-extra');
    assert.equal(extraEl.getAttribute('aria-hidden'), 'false', 'first toggle click sets .dades-scope-extra aria-hidden="false"');

    env.scopeDock.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-dades-scope-toggle]' ? toggleEl : null) }
    });
    assert.equal(toggleEl.classList.contains('is-open'), false, 'second toggle click removes .is-open from toggle');
    assert.equal(toggleEl.getAttribute('aria-expanded'), 'false', 'second toggle click sets aria-expanded="false"');
    assert.equal(extraEl.classList.contains('is-open'), false, 'second toggle click removes .is-open from .dades-scope-extra');
    assert.equal(extraEl.getAttribute('aria-hidden'), 'true', 'second toggle click sets .dades-scope-extra aria-hidden="true"');

    // activeInExtra auto-expands scopeExpanded on initial load when URL selects an extra operator
    const envExtra = createOperatorsEnv({ search: '?xarxa=op_lines', fetchImpl: makeRankedFetch({ moventisEnabled: true }) });
    fl.runFilesInContext([fl.OPERATORS_FILE], envExtra.sandbox);
    await flushMicrotasks(25);

    const extraDockHtml = envExtra.scopeDock.innerHTML;
    assert.ok(
      extraDockHtml.includes('class="pill dades-scope-toggle is-open" data-dades-scope-toggle="1" aria-expanded="true"'),
      'activeInExtra sets scopeExpanded=true and renders open toggle with aria-expanded="true"'
    );
    assert.ok(
      extraDockHtml.includes('<span id="dades-scope-extra" class="dades-scope-extra is-open" aria-hidden="false">'),
      'activeInExtra renders .dades-scope-extra.is-open with aria-hidden="false"'
    );
    assert.ok(
      extraDockHtml.includes('class="pill is-active" aria-pressed="true" data-dades-scope="op_lines"'),
      'active extra operator pill is marked is-active'
    );

    // No toggle or extra container when total scope items <= MAX_PRIMARY (all + mataro + 1 operator)
    const smallFetch = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) {
        return jsonResponse({
          success: true,
          operators: [{ id: 'rodalies', name: 'Rodalies', shortName: 'Rodalies', mode: 'rail', tier: 'measured', visits: 10, observations: 100, hasHistory: false }]
        });
      }
      return jsonResponse({ success: true });
    };
    const envSmall = createOperatorsEnv({ search: '', fetchImpl: smallFetch });
    fl.runFilesInContext([fl.OPERATORS_FILE], envSmall.sandbox);
    await flushMicrotasks(20);
    assert.equal(envSmall.scopeDock.innerHTML.includes('data-dades-scope-toggle'), false, 'omits toggle when scope items <= MAX_PRIMARY');
    assert.equal(envSmall.scopeDock.innerHTML.includes('dades-scope-extra'), false, 'omits .dades-scope-extra when scope items <= MAX_PRIMARY');

    ok('collapsible scope ranking (opWeight, Mataró Bus/Moventis pinning, MAX_PRIMARY=3), activeInExtra auto-expansion, and scopeDock toggle verified');
  }

  // ── 1j. Scope toggle accessibility: aria-label/title, aria-controls, inert/tabindex, click sync, and focus restoration ──
  {
    let currentLang = 'ca';
    const dict = {
      ca: { 'ops.scopeMore': 'Mostrar més xarxes', 'ops.scopeLess': 'Amagar xarxes', 'ops.scopeAll': 'Tot' },
      en: { 'ops.scopeMore': 'Show more networks', 'ops.scopeLess': 'Hide networks', 'ops.scopeAll': 'All' }
    };
    const i18nMock = {
      get lang() { return currentLang; },
      t: (k) => dict[currentLang][k] || k,
      list: xs => xs.join(', ')
    };
    const fetchImpl = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: true, lines: [], vehicles: [] });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) {
        return jsonResponse({
          success: true,
          generatedAt: Date.UTC(2026, 9, 15, 10, 0, 0),
          operators: [
            { id: 'rodalies', name: 'Rodalies', shortName: 'Rodalies', mode: 'rail', tier: 'measured', visits: 120, observations: 200, onTimeMaxMins: 5, hasHistory: false },
            { id: 'fgc', name: 'FGC', shortName: 'FGC', mode: 'rail', tier: 'measured', visits: 80, observations: 100, onTimeMaxMins: 3, hasHistory: false },
            { id: 'tram', name: 'TRAM', shortName: 'TRAM', mode: 'tram', tier: 'predicted', visits: 40, observations: 50, onTimeMaxMins: 5, hasHistory: false }
          ]
        });
      }
      return jsonResponse({ success: true });
    };

    const env = createOperatorsEnv({ search: '', fetchImpl, i18n: i18nMock });
    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(20);

    // Initial collapsed markup
    const html = env.scopeDock.innerHTML;
    assert.ok(html.includes('data-dades-scope-toggle="1"'), 'renders scope toggle when overflow operators exist');
    assert.ok(html.includes('aria-expanded="false"'), 'collapsed toggle sets aria-expanded="false"');
    assert.ok(html.includes('aria-controls="dades-scope-extra"'), 'toggle sets aria-controls="dades-scope-extra"');
    assert.ok(html.includes('aria-label="Mostrar més xarxes"'), 'collapsed toggle sets localized aria-label');
    assert.ok(html.includes('title="Mostrar més xarxes"'), 'collapsed toggle sets localized title');
    assert.ok(
      /<span id="dades-scope-extra" class="dades-scope-extra" aria-hidden="true" inert>/.test(html),
      'collapsed extra wrapper has id, aria-hidden="true", and inert'
    );
    const extraStart = html.indexOf('<span id="dades-scope-extra"');
    const primaryHtml = html.slice(0, extraStart);
    const extraHtml = html.slice(extraStart);
    assert.ok(!primaryHtml.includes('tabindex="-1"'), 'primary pills remain keyboard-focusable');
    const extraBtnsHtml = extraHtml.match(/<button\b[^>]*data-dades-scope="[^"]+"[^>]*>/g) || [];
    assert.ok(extraBtnsHtml.length >= 2, 'overflow wrapper contains extra network pills');
    for (const btnTag of extraBtnsHtml) {
      assert.ok(btnTag.includes('tabindex="-1"'), `collapsed overflow pill has tabindex="-1": ${btnTag}`);
    }

    // Wire synthetic DOM nodes to test click expand/collapse state sync and focus relocation
    const toggleBtn = makeEl('', { dataset: { dadesScopeToggle: '1' } });
    toggleBtn.setAttribute('aria-expanded', 'false');
    toggleBtn.setAttribute('aria-label', 'Mostrar més xarxes');
    toggleBtn.setAttribute('title', 'Mostrar més xarxes');
    toggleBtn.closest = sel => (sel === '[data-dades-scope-toggle]' ? toggleBtn : null);

    const overflowPill1 = makeEl('', { dataset: { dadesScope: 'fgc' } });
    overflowPill1.setAttribute('tabindex', '-1');
    const overflowPill2 = makeEl('', { dataset: { dadesScope: 'tram' } });
    overflowPill2.setAttribute('tabindex', '-1');
    const extraEl = makeEl('dades-scope-extra', {
      inert: true,
      querySelectorAll: sel => (sel === '[data-dades-scope]' ? [overflowPill1, overflowPill2] : []),
      contains: node => node === overflowPill1 || node === overflowPill2
    });
    extraEl.setAttribute('aria-hidden', 'true');
    extraEl.setAttribute('inert', '');
    overflowPill1.closest = sel => (sel === '.dades-scope-extra' ? extraEl : (sel === '[data-dades-scope]' ? overflowPill1 : null));
    overflowPill2.closest = sel => (sel === '.dades-scope-extra' ? extraEl : (sel === '[data-dades-scope]' ? overflowPill2 : null));

    const reRenderedToggle = makeEl('', { dataset: { dadesScopeToggle: '1' } });
    env.scopeDock.querySelector = sel => {
      if (sel === '.dades-scope-extra') return extraEl;
      if (sel === '[data-dades-scope-toggle]') return reRenderedToggle;
      if (sel === '[data-dades-scope="fgc"]') return overflowPill1;
      return null;
    };

    // Click to expand
    env.scopeDock.dispatchEvent({ type: 'click', target: toggleBtn });
    assert.equal(toggleBtn.classList.contains('is-open'), true, 'expand adds is-open to toggle');
    assert.equal(toggleBtn.getAttribute('aria-expanded'), 'true', 'expand sets aria-expanded="true"');
    assert.equal(toggleBtn.getAttribute('aria-label'), 'Amagar xarxes', 'expand updates aria-label to ops.scopeLess');
    assert.equal(toggleBtn.getAttribute('title'), 'Amagar xarxes', 'expand updates title to ops.scopeLess');
    assert.equal(extraEl.classList.contains('is-open'), true, 'expand adds is-open to extra wrapper');
    assert.equal(extraEl.getAttribute('aria-hidden'), 'false', 'expand sets aria-hidden="false"');
    assert.equal(extraEl.inert, false, 'expand clears inert property');
    assert.equal(extraEl.hasAttribute('inert'), false, 'expand removes inert attribute');
    assert.equal(overflowPill1.getAttribute('tabindex'), null, 'expand removes tabindex="-1" on overflow pill 1');
    assert.equal(overflowPill2.getAttribute('tabindex'), null, 'expand removes tabindex="-1" on overflow pill 2');

    // Language change while expanded and toggle focused preserves expanded state, updates localized labels, and restores toggle focus
    env.documentObj.activeElement = toggleBtn;
    currentLang = 'en';
    env.documentObj.dispatchEvent({ type: 'arribo:lang' });
    assert.ok(env.scopeDock.innerHTML.includes('aria-expanded="true"'), 'arribo:lang preserves expanded toggle state');
    assert.ok(env.scopeDock.innerHTML.includes('aria-label="Hide networks"'), 'arribo:lang updates toggle aria-label');
    assert.ok(env.scopeDock.innerHTML.includes('title="Hide networks"'), 'arribo:lang updates toggle title');
    assert.ok(!env.scopeDock.innerHTML.includes(' inert>'), 'expanded extra wrapper omits inert on re-render');
    assert.equal(reRenderedToggle.focused, 1, 'applyScope restores focus to [data-dades-scope-toggle] on re-render');

    // Click to collapse while an overflow pill has focus -> re-applies inert/tabindex and returns focus to toggle
    env.documentObj.activeElement = overflowPill1;
    env.scopeDock.dispatchEvent({ type: 'click', target: toggleBtn });
    assert.equal(toggleBtn.classList.contains('is-open'), false, 'collapse removes is-open from toggle');
    assert.equal(toggleBtn.getAttribute('aria-expanded'), 'false', 'collapse sets aria-expanded="false"');
    assert.equal(toggleBtn.getAttribute('aria-label'), 'Show more networks', 'collapse updates aria-label to ops.scopeMore');
    assert.equal(toggleBtn.getAttribute('title'), 'Show more networks', 'collapse updates title to ops.scopeMore');
    assert.equal(extraEl.getAttribute('aria-hidden'), 'true', 'collapse sets aria-hidden="true"');
    assert.equal(extraEl.inert, true, 'collapse sets inert property');
    assert.equal(extraEl.hasAttribute('inert'), true, 'collapse sets inert attribute');
    assert.equal(overflowPill1.getAttribute('tabindex'), '-1', 'collapse restores tabindex="-1" on overflow pill 1');
    assert.equal(overflowPill2.getAttribute('tabindex'), '-1', 'collapse restores tabindex="-1" on overflow pill 2');
    assert.equal(toggleBtn.focused, 1, 'collapsing while focus is inside extra wrapper moves focus to toggle');

    // Re-render while focus was on a collapsed overflow pill falls back to [data-dades-scope-toggle]
    env.documentObj.activeElement = overflowPill1;
    const prevToggleFocus = reRenderedToggle.focused;
    env.documentObj.dispatchEvent({ type: 'arribo:lang' });
    assert.equal(reRenderedToggle.focused, prevToggleFocus + 1, 're-render falls back to toggle when focused overflow pill is collapsed');
    assert.equal(overflowPill1.focused, 0, 'collapsed overflow pill does not receive focus on re-render');

    // Deep-link ?xarxa=<overflow_op> renders expanded without inert or tabindex="-1"
    const deepEnv = createOperatorsEnv({ search: '?xarxa=fgc', fetchImpl, i18n: i18nMock });
    fl.runFilesInContext([fl.OPERATORS_FILE], deepEnv.sandbox);
    await flushMicrotasks(20);
    const deepHtml = deepEnv.scopeDock.innerHTML;
    assert.ok(deepHtml.includes('aria-expanded="true"'), 'deep-link to overflow operator expands scope bar');
    assert.ok(deepHtml.includes('aria-label="Hide networks"'), 'deep-link uses ops.scopeLess aria-label');
    assert.ok(deepHtml.includes('<span id="dades-scope-extra" class="dades-scope-extra is-open" aria-hidden="false">'), 'deep-link renders extra wrapper open without inert');
    assert.ok(!deepHtml.includes('tabindex="-1"'), 'deep-link overflow pills are keyboard-focusable');
    ok('scope toggle labeling, inert/tabindex exclusion, click sync, deep-link, and focus restoration verified');
  }

  // ── 2. Tier grouping, card rendering, bucketBar, feedLine, linesTable, stationsList, wordHeader ──
  {
    const fetchImpl = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: true });
      if (u === '/api/lines') {
        return jsonResponse({
          success: true,
          lines: [{ code: 'L1', color: '#1976d2' }],
          operators: [
            { id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró Bus', trackable: true },
            { id: 'rodalies', name: 'Rodalies de Catalunya', shortName: 'Rodalies', trackable: false },
            { id: 'sagales', name: 'Sagalés', shortName: 'Sagalés', trackable: false },
            { id: 'tmg', name: 'TMG Girona', shortName: 'Girona', trackable: false }
          ]
        });
      }
      if (u.startsWith('/api/analytics/operators?')) {
        return jsonResponse({
          success: true,
          generatedAt: Date.UTC(2026, 9, 15, 11, 30, 0),
          operators: [
            {
              id: 'rodalies',
              name: 'Rodalies de Catalunya',
              shortName: 'Rodalies',
              mode: 'rail',
              tier: 'measured',
              method: 'operator_gps',
              source: 'GTFS-RT Renfe',
              visits: 300,
              trips: 42,
              cancelled: 2,
              onTimeMaxMins: 5,
              onTimePct: 82.5,
              avgDelay: 4.1,
              maxDelay: 22,
              hasHistory: false,
              buckets: { early: 15, onTime: 225, late15: 30, late30: 15, late60: 10, lateOver60: 5 },
              lines: [
                { line: 'R1', avgDelay: 4.1, onTimePct: 82.5, maxDelay: 22, visits: 300, cancelled: 2 }
              ],
              worstStations: [
                { station: 'Station North', avgDelay: 7.5, visits: 45 }
              ],
              feed: { vehiclesNow: 18, fetchAgeSec: 12, implausibleDropped: 3 }
            },
            {
              id: 'sagales',
              name: 'Sagalés',
              shortName: 'Sagalés',
              mode: 'bus',
              tier: 'predicted',
              method: 'operator_prediction',
              source: 'Sagalés API',
              visits: 90,
              trips: 12,
              onTimeMaxMins: 3,
              onTimePct: 91,
              avgDelay: 1.2,
              maxDelay: 7,
              hasHistory: false,
              buckets: {},
              lines: [
                { line: 'e11.1', avgDelay: 1.2, onTimePct: 91, maxDelay: 7, visits: 90 }
              ],
              worstStations: [
                { station: 'Stop Plaza', avgDelay: 2.8, visits: 20 }
              ],
              feed: { vehiclesNow: 6, fetchAgeSec: 30, vehiclesError: 'timeout' }
            },
            {
              id: 'tram',
              name: 'TRAM Barcelona',
              shortName: 'TRAM',
              mode: 'tram',
              tier: 'measured',
              method: 'operator_delay',
              visits: 0,
              trips: 0,
              onTimeMaxMins: 3,
              hasHistory: false,
              feed: null
            },
            {
              id: 'tmg',
              name: 'TMG Girona',
              shortName: 'Girona',
              mode: 'bus',
              tier: 'timetable',
              method: 'unknown_method',
              source: 'Static GTFS',
              visits: 0,
              hasHistory: false
            }
          ]
        });
      }
      return jsonResponse({ success: true });
    };

    const env = createOperatorsEnv({ search: '', fetchImpl });
    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(25);

    const html = env.body.innerHTML;
    // Grouped by tier
    assert.equal(env.body.classList.contains('op-grid-grouped'), true, 'mixed tiers enable op-grid-grouped');
    assert.ok(html.includes('data-tier-group="measured"'), 'renders measured tier group');
    assert.ok(html.includes('data-tier-group="predicted"'), 'renders predicted tier group');
    assert.ok(html.includes('class="op-tier-group-note"') && html.includes('tier.predictedNote'), 'predicted tier group renders explanatory note');
    assert.ok(html.includes('data-tier-group="timetable"'), 'renders timetable tier group');

    // tierBadge & methodLine
    assert.ok(html.includes('chip-live" data-tier="measured"'), 'measured badge uses chip-live');
    assert.ok(html.includes('chip-estimated" data-tier="predicted"'), 'predicted badge uses chip-estimated');
    assert.ok(html.includes('chip-scheduled" data-tier="timetable"'), 'timetable badge uses chip-scheduled');
    assert.ok(html.includes('data-method="operator_gps"') && html.includes('tier.method.gps'), 'operator_gps maps to tier.method.gps');
    assert.ok(html.includes('data-method="operator_prediction"') && html.includes('tier.method.operator_prediction'), 'operator_prediction renders methodLine');
    assert.ok(!html.includes('data-method="unknown_method"'), 'unknown method omits methodLine');

    // bucketBar (populated for rodalies, empty for sagales)
    assert.ok(html.includes('<svg class="op-bar"') && html.includes('op-seg-ontime') && html.includes('width="75.000%"'), 'bucketBar renders proportional SVG rects');
    assert.ok(html.includes('<ul class="op-legend">') && html.includes('<strong>75 %</strong>'), 'bucketBar renders legend percentages');

    // feedLine (live trains + dropped chip, danger error chip for sagales, paused chip for tram with null feed)
    assert.ok(html.includes('ops.feedLiveTrains[n=18]') && html.includes('ops.feedAgeSec[n=12]'), 'feedLine formats live rail vehicles and fetch age');
    assert.ok(html.includes('op-dropped-chip') && html.includes('ops.feedDroppedShort[n=3]'), 'feedLine renders implausibleDropped chip');
    assert.ok(html.includes('chip-danger') && html.includes('ops.feedError[err=timeout]'), 'feedLine renders danger chip on feed error');
    assert.ok(html.includes('ops.feedPaused'), 'feedLine renders paused chip when feed is null');

    // linesTable (rail cancelled column vs bus without cancelled column)
    assert.ok(html.includes('ops.colCancelled') && html.includes('class="op-severe">2</td>'), 'rail linesTable includes cancelled column');
    assert.ok(html.includes('data-op-agency="sagales" data-op-line="e11.1"'), 'bus linesTable renders clickable line buttons');

    // stationsList (rail vs bus heading)
    assert.ok(html.includes('ops.worstStationsTitle') && html.includes('Station North'), 'rail stationsList uses worstStationsTitle');
    assert.ok(html.includes('ops.worstStopsTitle') && html.includes('Stop Plaza'), 'bus stationsList uses worstStopsTitle');

    // card empty states & timetable footer omission
    assert.ok(html.includes('data-tier-empty="timetable"') && html.includes('tier.noRealtime'), 'timetable card renders noRealtime notice');
    assert.ok(html.includes('ops.noVisitsPeriod'), 'zero-visit measured card renders noVisitsPeriod');
    assert.ok(!html.includes('data-jump-scope="tmg"'), 'timetable card omits inspect operator button');
    assert.ok(html.includes('data-jump-scope="rodalies"'), 'non-timetable card includes inspect operator button');

    // wordHeader updates eyebrow, intro, removes data-i18n, updates document.title
    const eyebrow = env.elements.get('dades-eyebrow');
    const intro = env.elements.get('dades-intro');
    assert.equal(eyebrow.hasAttribute('data-i18n'), false, 'wordHeader removes data-i18n from eyebrow');
    assert.ok(eyebrow.textContent.includes('Mataró Bus · Rodalies · Sagalés · Girona · Moventis'), `wordHeader lists all active networks + Moventis, got: ${eyebrow.textContent}`);
    assert.equal(intro.hasAttribute('data-i18n'), false, 'wordHeader removes data-i18n from intro');
    assert.equal(intro.textContent, 'ops.headerIntro', `wordHeader sets ops.headerIntro without unused vars, got: ${intro.textContent}`);
    assert.equal(env.documentObj.title, 'dades.pageTitleMulti', 'wordHeader sets multi-network page title');

    // Ungrouped layout when scoped to a single measured operator
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'rodalies' } });
    assert.equal(env.body.classList.contains('op-grid-grouped'), false, 'single measured operator disables op-grid-grouped');
    assert.ok(!env.body.innerHTML.includes('data-tier-group='), 'ungrouped render omits tier group wrappers');
    ok('tier grouping, card rendering, bucketBar, feedLine, linesTable, stationsList, and wordHeader verified');
  }

  // ── 3. 30-day & 90-day trend caching, missing-day gaps, partial/cancel notes, error fallback ──
  {
    const trendCalls = [];
    let failNextHistory = false;

    const makeHistoryPayload = (days) => {
      if (days === 30) {
        return {
          success: true,
          onTimeMaxMins: 5,
          from: '2026-10-01',
          to: '2026-10-06',
          firstDate: '2026-10-02', // triggers ops.trendSince
          cancellationsSince: '2026-10-04', // triggers ops.trendCancelSince
          daily: [
            { date: '2026-10-02', onTimePct: 92, avgDelay: 1.5, visits: 40, partial: true, partialReason: 'first_day' },
            // 2026-10-03 intentionally missing -> gap column (op-fill-none, '—')
            { date: '2026-10-04', onTimePct: 80, avgDelay: 3.0, visits: 50, cancelled: 1 },
            { date: '2026-10-05', onTimePct: 68, avgDelay: 6.2, visits: 60, partial: true, cancelled: 2 },
            { date: '2026-10-06', onTimePct: 95, avgDelay: 0.8, visits: 55, cancelled: 0 }
          ],
          total: { onTimePct: 83.8, avgDelay: 2.9, daysWithData: 4, visits: 205, cancelled: 3 }
        };
      }
      // 90-day dense payload (> 31 days)
      const daily = [];
      for (let d = 1; d <= 35; d++) {
        const dt = new Date(Date.UTC(2026, 8, d));
        const iso = dt.toISOString().slice(0, 10);
        if (d !== 10) daily.push({ date: iso, onTimePct: 88, avgDelay: 2.0, visits: 30 });
      }
      return {
        success: true,
        onTimeMaxMins: 5,
        from: '2026-09-01',
        to: '2026-10-05',
        firstDate: '2026-09-01',
        daily,
        total: { onTimePct: 88, avgDelay: 2.0, daysWithData: 34, visits: 1020 }
      };
    };

    const fetchImpl = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) {
        return jsonResponse({
          success: true,
          operators: [
            { id: 'rodalies', name: 'Rodalies', shortName: 'Rodalies', mode: 'rail', tier: 'measured', visits: 100, trips: 12, onTimeMaxMins: 5, onTimePct: 85, avgDelay: 2.5, maxDelay: 12, hasHistory: true },
            { id: 'nohist', name: 'NoHist', shortName: 'NoHist', mode: 'bus', tier: 'measured', visits: 20, trips: 4, onTimeMaxMins: 3, onTimePct: 90, avgDelay: 1, maxDelay: 4, hasHistory: false }
          ]
        });
      }
      if (u.startsWith('/api/analytics/operators/history?')) {
        trendCalls.push(u);
        if (failNextHistory) return Promise.reject(new Error('network down'));
        const days = Number(new URL(u, 'http://localhost').searchParams.get('days')) || 30;
        return jsonResponse(makeHistoryPayload(days));
      }
      return jsonResponse({ success: true });
    };

    const env = createOperatorsEnv({ search: '', fetchImpl });
    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(25);

    assert.equal(trendCalls.length, 1, 'initial load fetches 30-day trend for hasHistory operator only');
    assert.equal(trendCalls[0], '/api/analytics/operators/history?agency=rodalies&days=30');

    const trendHost = env.documentObj.getElementById('op-trend-rodalies');
    const html30 = trendHost.innerHTML;
    assert.ok(html30.includes('op-fill-none') && html30.includes('>—<'), 'missing day renders gap bar with op-fill-none and —');
    assert.ok(html30.includes('op-fill-good is-partial'), 'partial day renders is-partial class');
    assert.ok(html30.includes('ops.trendTooltipFirst'), 'first_day uses ops.trendTooltipFirst');
    assert.ok(html30.includes('ops.trendTooltipPartial'), 'partial day uses ops.trendTooltipPartial');
    assert.ok(html30.includes('ops.trendCancelled[n=2]'), 'daily tooltip includes cancellation count');
    assert.ok(html30.includes('ops.trendSummaryCancelled[n=3]'), 'summary includes total cancellation count');
    assert.ok(html30.includes('ops.trendSince'), 'firstDate > from renders ops.trendSince note');
    assert.ok(html30.includes('ops.trendCancelSince'), 'cancellationsSince > start renders ops.trendCancelSince note');
    assert.ok(html30.includes('ops.trendPartialNote'), 'partial days render ops.trendPartialNote');
    assert.ok(html30.includes('ops.trendToday'), 'final day uses ops.trendToday label');
    assert.ok(trendHost._bars.length > 0 && trendHost._bars.every(b => b.style.height === `${b.dataset.barH}%`), 'applyBarHeights applies inline height to trend bars');

    // Re-clicking 30d within 5-min TTL must reuse cache (no extra fetch)
    env.FakeDate.advance(60 * 1000);
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '30' } } : null) }
    });
    await flushMicrotasks(15);
    assert.equal(trendCalls.length, 1, '30-day trend stays cached within 5-minute TTL');

    // Switching to 90d fetches ?days=90 and renders dense chart
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '90' } } : null) }
    });
    await flushMicrotasks(15);
    assert.equal(trendCalls.length, 2, 'switching to 90d triggers history fetch');
    assert.equal(trendCalls[1], '/api/analytics/operators/history?agency=rodalies&days=90');
    assert.ok(trendHost.innerHTML.includes('is-dense'), '90-day trend enables is-dense class');

    // Switching back to 30d within TTL uses cache; after 5+ min TTL expires it re-fetches,
    // and if that refresh fails, the stale cached chart is preserved (not replaced by ops.loadError).
    env.FakeDate.advance(6 * 60 * 1000);
    failNextHistory = true;
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '30' } } : null) }
    });
    await flushMicrotasks(15);
    assert.equal(trendCalls.length, 3, 'expired TTL triggers refresh fetch');
    assert.ok(trendHost.innerHTML.includes('ops.trendSummary') && !trendHost.innerHTML.includes('ops.loadError'), 'failed refresh keeps stale cached trend chart');

    // Brand-new operator whose initial trend fetch fails shows ops.loadError
    const errEnv = createOperatorsEnv({
      search: '',
      fetchImpl: (url) => {
        const u = String(url);
        if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
        if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
        if (u.startsWith('/api/analytics/operators?')) {
          return jsonResponse({
            success: true,
            operators: [{ id: 'fgc', name: 'FGC', shortName: 'FGC', mode: 'rail', tier: 'measured', visits: 50, trips: 6, onTimeMaxMins: 3, onTimePct: 95, avgDelay: 0.5, maxDelay: 3, hasHistory: true }]
          });
        }
        if (u.startsWith('/api/analytics/operators/history?')) {
          return jsonResponse({ success: false }, { ok: false, status: 500 });
        }
        return jsonResponse({ success: true });
      }
    });
    fl.runFilesInContext([fl.OPERATORS_FILE], errEnv.sandbox);
    await flushMicrotasks(25);
    const fgcTrendHost = errEnv.documentObj.getElementById('op-trend-fgc');
    assert.ok(fgcTrendHost.innerHTML.includes('ops.loadError'), 'initial trend failure renders ops.loadError fallback');
    ok('30/90-day trend caching, missing-day gaps, partial/cancellation notes, and error fallback verified');
  }

  // ── 4. Line drilldown: hourStrip (04h service-day order), lineDetailHtml, lineSeq guard, close cleanup ──
  {
    const pendingLineReqs = [];
    const trendLineCalls = [];
    const fetchImpl = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) {
        return jsonResponse({
          success: true,
          operators: [
            {
              id: 'rodalies',
              name: 'Rodalies',
              shortName: 'Rodalies',
              mode: 'rail',
              tier: 'measured',
              visits: 150,
              trips: 18,
              onTimeMaxMins: 5,
              onTimePct: 86,
              avgDelay: 2.2,
              maxDelay: 14,
              hasHistory: true,
              lines: [
                { line: 'R1', avgDelay: 2.2, onTimePct: 86, maxDelay: 14, visits: 100 },
                { line: 'R2', avgDelay: 4.5, onTimePct: 78, maxDelay: 19, visits: 50 }
              ]
            }
          ]
        });
      }
      if (u.startsWith('/api/analytics/operators/line?')) {
        return new Promise((resolve, reject) => {
          pendingLineReqs.push({ url: u, resolve, reject });
        });
      }
      if (u.startsWith('/api/analytics/operators/history?')) {
        trendLineCalls.push(u);
        return jsonResponse({
          success: true,
          onTimeMaxMins: 5,
          from: '2026-10-14',
          to: '2026-10-15',
          firstDate: '2026-10-14',
          daily: [{ date: '2026-10-14', onTimePct: 90, avgDelay: 1.5, visits: 40 }],
          total: { onTimePct: 90, avgDelay: 1.5, daysWithData: 1, visits: 40 }
        });
      }
      return jsonResponse({ success: true });
    };

    const env = createOperatorsEnv({ search: '', fetchImpl });
    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(20);

    // Click R1, then immediately click R2 before R1 resolves -> lineSeq race guard test
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? { dataset: { opAgency: 'rodalies', opLine: 'R1' } } : null) }
    });
    assert.equal(pendingLineReqs.length, 1);
    assert.ok(pendingLineReqs[0].url.includes('line=R1'), 'first click requests R1');

    const detailHost = env.documentObj.getElementById('op-line-detail-rodalies');
    assert.ok(detailHost.innerHTML.includes('ops.loading'), 'loading placeholder shown while fetching line detail');

    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? { dataset: { opAgency: 'rodalies', opLine: 'R2' } } : null) }
    });
    assert.equal(pendingLineReqs.length, 2);
    assert.ok(pendingLineReqs[1].url.includes('line=R2'), 'second click requests R2');

    // Resolve R2 first with service-day hours spanning 05h -> 23h -> 00h -> 01h (with 06h missing gap)
    pendingLineReqs[1].resolve({
      ok: true,
      status: 200,
      json: async () => ({
        success: true,
        agencyId: 'rodalies',
        line: 'R2',
        visits: 50,
        onTimeMaxMins: 5,
        stationOrder: 'line',
        byHour: [
          { hour: 1, avgDelay: 6.5, visits: 5 },   // after midnight -> must appear LAST
          { hour: 5, avgDelay: -1.5, visits: 8 },  // early morning -> must appear FIRST
          { hour: 23, avgDelay: 3.0, visits: 12 }, // late evening -> before 00h/01h
          { hour: 0, avgDelay: 0, visits: 6 }      // midnight -> between 23h and 01h
        ],
        stations: [
          { station: 'Station Alpha', avgDelay: 2.0, onTimePct: 92, maxDelay: 6, visits: 30, onProfile: true },
          { station: 'Station Branch', avgDelay: 7.5, onTimePct: 60, maxDelay: 19, visits: 20, onProfile: false }
        ]
      })
    });
    await flushMicrotasks(20);

    const r2Html = detailHost.innerHTML;
    assert.ok(r2Html.includes('data-line="rodalies:R2"'), 'R2 detail rendered');
    assert.ok(r2Html.includes('ops.orderLine'), 'stationOrder=line uses ops.orderLine caption');
    assert.ok(r2Html.includes('class="op-off-profile"') && r2Html.includes('Station Branch'), 'off-profile station gets op-off-profile class');

    // Verify service-day ordering from 04h: 5h ... 23h, 0h, 1h (and interior gap 6h has op-fill-none)
    const stripHtml = r2Html.slice(0, r2Html.indexOf('id="op-trend-line-'));
    const labels = [...stripHtml.matchAll(/<span class="hourly-bar-label">([^<]+)<\/span>/g)].map(m => m[1]);
    assert.equal(labels[0], '5h', 'service-day hourStrip starts at earliest hour from 04h (5h)');
    assert.equal(labels[labels.length - 3], '23h', '23h precedes post-midnight hours');
    assert.equal(labels[labels.length - 2], '0h', '0h follows 23h');
    assert.equal(labels[labels.length - 1], '1h', '1h is last in service-day order');
    assert.ok(r2Html.includes('op-fill-none') && r2Html.includes('ops.hourNoData[hour=6]'), 'interior gap 6h renders op-fill-none');
    assert.ok(r2Html.includes('−1,5m') && r2Html.includes('+6,5m'), 'hourStrip formats negative and positive delays');
    assert.ok(trendLineCalls.some(u => u.includes('agency=rodalies&line=R2&days=30')), 'loadLine triggers per-line trend load');

    // Now resolve stale R1 response: MUST be ignored by lineSeq guard
    pendingLineReqs[0].resolve({
      ok: true,
      status: 200,
      json: async () => ({
        success: true,
        agencyId: 'rodalies',
        line: 'R1',
        visits: 100,
        byHour: [],
        stations: [{ station: 'Stale R1 Station', avgDelay: 9, onTimePct: 50, maxDelay: 14, visits: 100 }]
      })
    });
    await flushMicrotasks(20);
    assert.ok(detailHost.innerHTML.includes('data-line="rodalies:R2"'), 'stale R1 response does not overwrite R2 detail');
    assert.ok(!detailHost.innerHTML.includes('Stale R1 Station'), 'stale R1 station data is discarded');

    // Click close button: clears openLine, lastLineData, bumps lineSeq, re-renders without expanded line
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line-close]' ? {} : null) }
    });
    await flushMicrotasks(10);
    assert.ok(!env.body.innerHTML.includes('aria-expanded="true"'), 'close button clears openLine expanded state');
    assert.equal(detailHost.innerHTML, '', 'close button clears line detail host');

    // Zero-visit line detail & error fallback
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? { dataset: { opAgency: 'rodalies', opLine: 'R1' } } : null) }
    });
    assert.equal(pendingLineReqs.length, 3);
    pendingLineReqs[2].resolve({
      ok: true,
      status: 200,
      json: async () => ({ success: true, agencyId: 'rodalies', line: 'R1', visits: 0, byHour: [], stations: [] })
    });
    await flushMicrotasks(15);
    assert.ok(detailHost.innerHTML.includes('ops.lineEmpty[line=R1]'), 'zero-visit line payload renders ops.lineEmpty');

    // Error response renders ops.lineError
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? { dataset: { opAgency: 'rodalies', opLine: 'R2' } } : null) }
    });
    assert.equal(pendingLineReqs.length, 4);
    pendingLineReqs[3].reject(new Error('network fail'));
    await flushMicrotasks(15);
    assert.ok(detailHost.innerHTML.includes('ops.lineError'), 'failed line fetch renders ops.lineError');

    ok('line drilldown (hourStrip 04h service-day order, lineDetailHtml, lineSeq race guard, close cleanup, error fallback) verified');
  }

  // ── 5. Regression: line click & close patch only #op-line-detail-<agency> in place ──
  {
    const fetchImpl = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) {
        return jsonResponse({
          success: true,
          operators: [
            {
              id: 'rodalies', name: 'Rodalies', shortName: 'Rodalies', mode: 'rail', tier: 'measured',
              visits: 120, trips: 15, onTimeMaxMins: 5, onTimePct: 86, avgDelay: 2.0, maxDelay: 12,
              hasHistory: true,
              trend: {
                onTimeMaxMins: 5, from: '2026-10-14', to: '2026-10-15', firstDate: '2026-10-14',
                daily: [{ date: '2026-10-14', onTimePct: 88, avgDelay: 1.8, visits: 50 }],
                total: { onTimePct: 88, avgDelay: 1.8, daysWithData: 1, visits: 50 }
              },
              lines: [{ line: 'R1', avgDelay: 2.0, onTimePct: 86, maxDelay: 12, visits: 120 }]
            },
            {
              id: 'fgc', name: 'FGC', shortName: 'FGC', mode: 'rail', tier: 'measured',
              visits: 90, trips: 10, onTimeMaxMins: 3, onTimePct: 95, avgDelay: 0.6, maxDelay: 5,
              hasHistory: true,
              trend: {
                onTimeMaxMins: 3, from: '2026-10-14', to: '2026-10-15', firstDate: '2026-10-14',
                daily: [{ date: '2026-10-14', onTimePct: 95, avgDelay: 0.6, visits: 40 }],
                total: { onTimePct: 95, avgDelay: 0.6, daysWithData: 1, visits: 40 }
              },
              lines: [{ line: 'S1', avgDelay: 0.6, onTimePct: 95, maxDelay: 5, visits: 90 }]
            }
          ]
        });
      }
      if (u.startsWith('/api/analytics/operators/line?')) {
        const sp = new URL(u, 'http://localhost').searchParams;
        const agencyId = sp.get('agency');
        const line = sp.get('line');
        return jsonResponse({
          success: true, agencyId, line, visits: 50, onTimeMaxMins: 5, stationOrder: 'line',
          byHour: [{ hour: 8, avgDelay: 1.5, visits: 20 }],
          stations: [{ station: `${line} Central`, avgDelay: 1.5, onTimePct: 90, maxDelay: 5, visits: 50 }]
        });
      }
      if (u.startsWith('/api/analytics/operators/history?')) {
        return jsonResponse({
          success: true, onTimeMaxMins: 5, from: '2026-10-14', to: '2026-10-15', firstDate: '2026-10-14',
          daily: [{ date: '2026-10-14', onTimePct: 90, avgDelay: 1.5, visits: 40 }],
          total: { onTimePct: 90, avgDelay: 1.5, daysWithData: 1, visits: 40 }
        });
      }
      return jsonResponse({ success: true });
    };

    const env = createOperatorsEnv({ search: '', fetchImpl });
    const btnR1 = makeEl('', { dataset: { opAgency: 'rodalies', opLine: 'R1' } });
    btnR1.setAttribute('aria-expanded', 'false');
    const btnS1 = makeEl('', { dataset: { opAgency: 'fgc', opLine: 'S1' } });
    btnS1.setAttribute('aria-expanded', 'false');
    env.body.querySelector = (sel) => {
      if (sel === '[data-op-agency="rodalies"][data-op-line="R1"]') return btnR1;
      if (sel === '[data-op-agency="fgc"][data-op-line="S1"]') return btnS1;
      return null;
    };

    let bodyWrites = 0;
    const origBodyDesc = Object.getOwnPropertyDescriptor(env.body, 'innerHTML');
    Object.defineProperty(env.body, 'innerHTML', {
      get: origBodyDesc.get,
      set(v) { bodyWrites++; origBodyDesc.set.call(this, v); },
      enumerable: true,
      configurable: true
    });

    const trendHostRodalies = env.documentObj.getElementById('op-trend-rodalies');
    const trendHostFgc = env.documentObj.getElementById('op-trend-fgc');
    let trendWrites = 0;
    for (const host of [trendHostRodalies, trendHostFgc]) {
      let val = host.innerHTML;
      Object.defineProperty(host, 'innerHTML', {
        get() { return val; },
        set(v) { trendWrites++; val = String(v); },
        enumerable: true,
        configurable: true
      });
    }

    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(25);

    assert.equal(bodyWrites, 1, 'initial load writes #operators-body once');
    assert.equal(trendWrites, 0, 'initial load with op.trend performs zero duplicate #op-trend-* overwrites');

    // Click R1 in rodalies
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? btnR1 : null) }
    });
    await flushMicrotasks(20);
    assert.equal(bodyWrites, 1, 'clicking [data-op-line] must not rewrite #operators-body');
    assert.equal(trendWrites, 0, 'clicking [data-op-line] must not overwrite #op-trend-<agency>');
    assert.equal(btnR1.getAttribute('aria-expanded'), 'true', 'clicked line button sets aria-expanded="true"');
    assert.ok(env.documentObj.getElementById('op-line-detail-rodalies').innerHTML.includes('R1 Central'), 'R1 detail patched into #op-line-detail-rodalies');

    // Switch to S1 in fgc: clears previous operator detail host and aria-expanded in place
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? btnS1 : null) }
    });
    await flushMicrotasks(20);
    assert.equal(bodyWrites, 1, 'switching lines across operators must not rewrite #operators-body');
    assert.equal(trendWrites, 0, 'switching lines across operators must not overwrite #op-trend-<agency>');
    assert.equal(btnR1.getAttribute('aria-expanded'), 'false', 'previous operator line button resets aria-expanded="false"');
    assert.equal(btnS1.getAttribute('aria-expanded'), 'true', 'new operator line button sets aria-expanded="true"');
    assert.equal(env.documentObj.getElementById('op-line-detail-rodalies').innerHTML, '', 'previous operator #op-line-detail-<prevAgency> cleared in place');
    assert.ok(env.documentObj.getElementById('op-line-detail-fgc').innerHTML.includes('S1 Central'), 'S1 detail patched into #op-line-detail-fgc');

    // Close via [data-op-line-close]
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line-close]' ? {} : null) }
    });
    await flushMicrotasks(10);
    assert.equal(bodyWrites, 1, 'clicking [data-op-line-close] must not rewrite #operators-body');
    assert.equal(trendWrites, 0, 'clicking [data-op-line-close] must not overwrite #op-trend-<agency>');
    assert.equal(btnS1.getAttribute('aria-expanded'), 'false', 'close button resets aria-expanded="false"');
    assert.equal(env.documentObj.getElementById('op-line-detail-fgc').innerHTML, '', 'close button clears #op-line-detail-fgc in place');

    // Open and toggle same line closed in place
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? btnR1 : null) }
    });
    await flushMicrotasks(20);
    assert.equal(btnR1.getAttribute('aria-expanded'), 'true');
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? btnR1 : null) }
    });
    await flushMicrotasks(10);
    assert.equal(bodyWrites, 1, 'toggling same line closed must not rewrite #operators-body');
    assert.equal(btnR1.getAttribute('aria-expanded'), 'false', 'toggling same line closed resets aria-expanded="false"');
    assert.equal(env.documentObj.getElementById('op-line-detail-rodalies').innerHTML, '', 'toggling same line closed clears detail host');
    ok('in-place line drill-down patching (0 #operators-body writes, 0 #op-trend overwrites, cross-operator cleanup) verified');
  }

  // ── 6. Regression: cached Intl.DateTimeFormat (0 toLocaleDateString) & single-render 120s poll ──
  {
    const makeTrend = (days) => {
      const daily = [];
      for (let d = 1; d <= days; d++) {
        const dt = new Date(Date.UTC(2026, 6, d));
        daily.push({ date: dt.toISOString().slice(0, 10), onTimePct: 90, avgDelay: 1.2, visits: 40 });
      }
      return {
        onTimeMaxMins: 5,
        from: daily[0].date,
        to: daily[daily.length - 1].date,
        firstDate: daily[0].date,
        daily,
        total: { onTimePct: 90, avgDelay: 1.2, daysWithData: daily.length, visits: daily.length * 40 }
      };
    };

    const fetchImpl = (url) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) {
        return jsonResponse({
          success: true,
          generatedAt: Date.UTC(2026, 9, 15, 10, 0, 0),
          operators: [
            { id: 'rodalies', name: 'Rodalies', shortName: 'Rodalies', mode: 'rail', tier: 'measured', visits: 100, trips: 10, onTimeMaxMins: 5, onTimePct: 90, avgDelay: 1.2, maxDelay: 8, hasHistory: true, trend: makeTrend(30) },
            { id: 'fgc', name: 'FGC', shortName: 'FGC', mode: 'rail', tier: 'measured', visits: 80, trips: 8, onTimeMaxMins: 3, onTimePct: 95, avgDelay: 0.5, maxDelay: 4, hasHistory: true, trend: makeTrend(30) }
          ]
        });
      }
      return jsonResponse({ success: true });
    };

    const env = createOperatorsEnv({ search: '', fetchImpl });
    let toLocaleDateCalls = 0;
    env.FakeDate.prototype.toLocaleDateString = function () {
      toLocaleDateCalls++;
      return 'bad';
    };

    const dtfConstructedLocales = [];
    const RealDTF = Intl.DateTimeFormat;
    env.sandbox.Intl = {
      ...Intl,
      DateTimeFormat: function (loc, opts) {
        dtfConstructedLocales.push(loc);
        return new RealDTF(loc, opts);
      }
    };

    const trendHostR = env.documentObj.getElementById('op-trend-rodalies');
    const trendHostF = env.documentObj.getElementById('op-trend-fgc');
    let trendOverwrites = 0;
    for (const host of [trendHostR, trendHostF]) {
      let val = host.innerHTML;
      Object.defineProperty(host, 'innerHTML', {
        get() { return val; },
        set(v) { trendOverwrites++; val = String(v); },
        enumerable: true,
        configurable: true
      });
    }

    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(25);

    assert.equal(toLocaleDateCalls, 0, 'fmtDay must never call Date.prototype.toLocaleDateString');
    assert.deepEqual(dtfConstructedLocales, ['ca-ES', 'ca-ES'], 'Intl.DateTimeFormat constructed once per format (shortDate + clock) for ca-ES and reused');
    assert.equal(trendOverwrites, 0, 'initial load with op.trend must not double-render #op-trend-*');

    // Trigger 120s poll
    const poll = env.timers.find(t => t.kind === 'interval' && t.ms === 120000);
    assert.ok(poll, '120s poll interval registered');
    env.FakeDate.advance(120000);
    poll.fn();
    await flushMicrotasks(25);

    assert.equal(toLocaleDateCalls, 0, '120s poll makes zero toLocaleDateString calls');
    assert.deepEqual(dtfConstructedLocales, ['ca-ES', 'ca-ES'], '120s poll reuses cached ca-ES Intl.DateTimeFormat instances');
    assert.equal(trendOverwrites, 0, '120s poll with op.trend must not double-render #op-trend-*');

    // Switch UI language to es and en
    env.windowObj.ArriboI18n.lang = 'es';
    env.documentObj.dispatchEvent({ type: 'arribo:lang' });
    env.windowObj.ArriboI18n.lang = 'en';
    env.documentObj.dispatchEvent({ type: 'arribo:lang' });
    env.windowObj.ArriboI18n.lang = 'ca';
    env.documentObj.dispatchEvent({ type: 'arribo:lang' });
    await flushMicrotasks(15);

    assert.equal(toLocaleDateCalls, 0, 'language switches make zero toLocaleDateString calls');
    assert.deepEqual(dtfConstructedLocales, ['ca-ES', 'ca-ES', 'es-ES', 'es-ES', 'en-GB', 'en-GB'], 'each locale constructs Intl.DateTimeFormat once per format and caches it');
    assert.equal(trendOverwrites, 0, 'language re-renders with fresh cache perform zero duplicate #op-trend-* writes');
    ok('cached Intl.DateTimeFormat across polls & arribo:lang switches and single-render fresh trends verified');
  }

  // ── 7. Regression: batched 30d->90d trend toggle, open-line history, race guard, error fallback, focus ──
  {
    const opIds = Array.from({ length: 8 }, (_, i) => `op${i}`);
    const makeBatchTrend = (days) => {
      const daily = [];
      for (let d = 1; d <= days; d++) {
        const dt = new Date(Date.UTC(2026, 5, d));
        daily.push({ date: dt.toISOString().slice(0, 10), onTimePct: 85 + (days === 90 ? 5 : 0), avgDelay: 1.5, visits: 30 });
      }
      return {
        onTimeMaxMins: 5,
        from: daily[0].date,
        to: daily[daily.length - 1].date,
        firstDate: daily[0].date,
        daily,
        total: { onTimePct: days === 90 ? 90 : 85, avgDelay: 1.5, daysWithData: daily.length, visits: daily.length * 30 }
      };
    };

    const operatorsReqs = [];
    const historyReqs = [];
    let holdNextOperatorsBatch = null;
    let failNextOperatorsBatch = false;

    const buildOperatorsResponse = (td) => ({
      success: true,
      generatedAt: Date.UTC(2026, 9, 15, 10, 0, 0),
      operators: [
        ...opIds.map(id => ({
          id, name: `Op ${id}`, shortName: id, mode: 'rail', tier: 'measured',
          visits: 100, trips: 10, onTimeMaxMins: 5, onTimePct: 88, avgDelay: 1.8, maxDelay: 10,
          hasHistory: true,
          trend: makeBatchTrend(td),
          lines: [{ line: 'L1', avgDelay: 1.8, onTimePct: 88, maxDelay: 10, visits: 100 }]
        })),
        { id: 'nohist', name: 'NoHist', shortName: 'NoHist', mode: 'bus', tier: 'measured', visits: 40, trips: 5, onTimeMaxMins: 3, onTimePct: 92, avgDelay: 1, maxDelay: 4, hasHistory: false },
        { id: 'sched', name: 'Sched', shortName: 'Sched', mode: 'bus', tier: 'timetable', visits: 0, hasHistory: false }
      ]
    });

    const fetchImpl = (url, init) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
      if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
      if (u.startsWith('/api/analytics/operators?')) {
        operatorsReqs.push({ url: u, signal: init?.signal });
        if (failNextOperatorsBatch) {
          failNextOperatorsBatch = false;
          return jsonResponse({ success: false }, { ok: false, status: 500 });
        }
        const td = Number(new URL(u, 'http://localhost').searchParams.get('trendDays')) || 30;
        if (holdNextOperatorsBatch) {
          const holder = holdNextOperatorsBatch;
          holdNextOperatorsBatch = null;
          return new Promise((resolve) => {
            holder.resolve = () => resolve({ ok: true, status: 200, json: async () => buildOperatorsResponse(td) });
          });
        }
        return jsonResponse(buildOperatorsResponse(td));
      }
      if (u.startsWith('/api/analytics/operators/history?')) {
        historyReqs.push(u);
        const days = Number(new URL(u, 'http://localhost').searchParams.get('days')) || 30;
        return jsonResponse({ success: true, ...makeBatchTrend(days) });
      }
      if (u.startsWith('/api/analytics/operators/line?')) {
        return jsonResponse({
          success: true, agencyId: 'op0', line: 'L1', visits: 60, onTimeMaxMins: 5, stationOrder: 'line',
          byHour: [{ hour: 8, avgDelay: 1.5, visits: 20 }],
          stations: [{ station: 'Central', avgDelay: 1.5, onTimePct: 90, maxDelay: 5, visits: 60 }]
        });
      }
      return jsonResponse({ success: true });
    };

    const env = createOperatorsEnv({ search: '', fetchImpl });
    let bodyWrites = 0;
    const origBodyDesc = Object.getOwnPropertyDescriptor(env.body, 'innerHTML');
    Object.defineProperty(env.body, 'innerHTML', {
      get: origBodyDesc.get,
      set(v) { bodyWrites++; origBodyDesc.set.call(this, v); },
      enumerable: true,
      configurable: true
    });

    // Wire focus tracking on #op-trend-op0
    const trendHost0 = env.documentObj.getElementById('op-trend-op0');
    const focusedToggleBtn = makeEl('', { dataset: { opTrendDays: '90' } });
    const restoredBtn90 = makeEl('', { dataset: { opTrendDays: '90' } });
    trendHost0.contains = (el) => el === focusedToggleBtn || el === restoredBtn90;
    trendHost0.querySelector = (sel) => (sel === '[data-op-trend-days="90"]' ? restoredBtn90 : null);

    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(25);

    assert.equal(operatorsReqs.length, 1, 'initial load issues 1 /api/analytics/operators request');
    assert.equal(historyReqs.length, 0, 'initial load with op.trend issues 0 history requests');
    assert.equal(bodyWrites, 1);

    // Toggle 30d -> 90d with 8 history-enabled operators (no open line)
    env.documentObj.activeElement = focusedToggleBtn;
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? focusedToggleBtn : null) }
    });
    await flushMicrotasks(25);

    assert.equal(bodyWrites, 1, '30d->90d toggle must not rewrite #operators-body');
    assert.equal(operatorsReqs.length, 2, '30d->90d toggle issues exactly 1 batched /api/analytics/operators request');
    assert.equal(operatorsReqs[1].url, '/api/analytics/operators?hours=24&trendDays=90');
    assert.equal(historyReqs.length, 0, '30d->90d toggle with no open line issues 0 per-operator /api/analytics/operators/history requests');
    for (const id of opIds) {
      assert.ok(env.documentObj.getElementById(`op-trend-${id}`).innerHTML.includes('is-dense'), `#op-trend-${id} patched in place with 90d chart`);
    }
    assert.ok(restoredBtn90.focused >= 1, 'focus stays on active [data-op-trend-days="90"] button after in-place trend patch');

    // Toggle back 90d -> 30d within TTL: renders from cache with 0 network requests
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '30' } } : null) }
    });
    await flushMicrotasks(15);
    assert.equal(operatorsReqs.length, 2, 'cached 30d toggle issues 0 batched requests');
    assert.equal(historyReqs.length, 0, 'cached 30d toggle issues 0 history requests');
    assert.ok(!trendHost0.innerHTML.includes('is-dense'), 'cached 30d toggle renders 30d chart from cache');

    // Open a line (op0:L1), expire TTL, then toggle 30d -> 90d:
    // must issue 1 batched operators request + 1 line history request (NOT 8-9 history requests)
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-line]' ? { dataset: { opAgency: 'op0', opLine: 'L1' } } : null) }
    });
    await flushMicrotasks(25);
    assert.equal(historyReqs.length, 1, 'opening L1 fetches its 30d line history');

    env.FakeDate.advance(6 * 60 * 1000);
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '90' } } : null) }
    });
    await flushMicrotasks(25);
    assert.equal(operatorsReqs.length, 3, '90d toggle with open line issues 1 batched /api/analytics/operators request');
    assert.equal(historyReqs.length, 2, '90d toggle with open line issues only 1 /api/analytics/operators/history request for the open line');
    assert.equal(historyReqs[1], '/api/analytics/operators/history?agency=op0&line=L1&days=90');
    assert.ok(env.documentObj.getElementById('op-trend-line-op0').innerHTML.includes('is-dense'), 'open line trend updated to 90d');

    // Rapid toggle race guard: expire TTL, start slow 30d batched fetch, immediately toggle to 90d (fresh)
    env.FakeDate.advance(6 * 60 * 1000);
    const delayedBatch = {};
    holdNextOperatorsBatch = delayedBatch;
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '30' } } : null) }
    });
    const slowReq = operatorsReqs[operatorsReqs.length - 1];
    assert.equal(slowReq.url, '/api/analytics/operators?hours=24&trendDays=30');
    // Immediately toggle back to 90d before 30d resolves
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '90' } } : null) }
    });
    await flushMicrotasks(25);
    assert.equal(slowReq.signal?.aborted, true, 'rapid toggle aborts superseded batched trend request');
    // Even if delayed 30d response resolves out of order, it must be ignored
    delayedBatch.resolve();
    await flushMicrotasks(20);
    assert.ok(trendHost0.innerHTML.includes('is-dense'), 'out-of-order 30d response does not overwrite active 90d chart');

    // Batched fetch error fallback on uncached 90d toggle
    const errBatchEnv = createOperatorsEnv({
      search: '',
      fetchImpl: (url) => {
        const u = String(url);
        if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
        if (u === '/api/lines') return jsonResponse({ success: true, lines: [], operators: [] });
        if (u.startsWith('/api/analytics/operators?')) {
          if (u.includes('trendDays=90')) return jsonResponse({ success: false }, { ok: false, status: 500 });
          return jsonResponse(buildOperatorsResponse(30));
        }
        return jsonResponse({ success: true });
      }
    });
    fl.runFilesInContext([fl.OPERATORS_FILE], errBatchEnv.sandbox);
    await flushMicrotasks(25);
    errBatchEnv.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '90' } } : null) }
    });
    await flushMicrotasks(25);
    assert.ok(errBatchEnv.documentObj.getElementById('op-trend-op0').innerHTML.includes('ops.loadError'), 'failed batched trend toggle renders ops.loadError fallback');
    ok('batched 30d->90d trend toggle, open-line history, rapid toggle race guard, error fallback, and focus preservation verified');
  }

  // ── 8. Regression: scope/view visibility gating, lazy refresh, in-flight aborts, pagehide, and obs-core view events ──
  {
    const makeOpsPayload = () => ({
      success: true,
      generatedAt: Date.UTC(2026, 9, 15, 10, 0, 0),
      operators: [
        {
          id: 'rodalies',
          name: 'Rodalies de Catalunya',
          shortName: 'Rodalies',
          mode: 'rail',
          tier: 'measured',
          visits: 120,
          trips: 14,
          onTimeMaxMins: 5,
          onTimePct: 84,
          avgDelay: 3.2,
          maxDelay: 18,
          hasHistory: true,
          trend: {
            onTimeMaxMins: 5,
            from: '2026-10-01',
            to: '2026-10-02',
            firstDate: '2026-10-01',
            daily: [
              { date: '2026-10-01', onTimePct: 85, avgDelay: 2.0, visits: 40 },
              { date: '2026-10-02', onTimePct: 88, avgDelay: 1.5, visits: 45 }
            ],
            total: { onTimePct: 86.5, avgDelay: 1.7, daysWithData: 2, visits: 85 }
          }
        },
        {
          id: 'fgc',
          name: 'Ferrocarrils',
          shortName: 'FGC',
          mode: 'rail',
          tier: 'measured',
          visits: 80,
          trips: 10,
          onTimeMaxMins: 3,
          onTimePct: 96,
          avgDelay: 0.4,
          maxDelay: 4,
          hasHistory: false
        }
      ]
    });

    const opsReqs = [];
    let holdNextOps = null;
    const fetchImpl = (url, init) => {
      const u = String(url);
      if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: true, lines: [], vehicles: [] });
      if (u === '/api/lines') {
        return jsonResponse({
          success: true,
          lines: [],
          operators: [
            { id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró Bus', trackable: true },
            { id: 'rodalies', name: 'Rodalies de Catalunya', shortName: 'Rodalies', trackable: false }
          ]
        });
      }
      if (u.startsWith('/api/analytics/operators?')) {
        opsReqs.push({ url: u, signal: init?.signal || null });
        if (holdNextOps) {
          const holder = holdNextOps;
          holdNextOps = null;
          return new Promise((resolve, reject) => {
            holder.resolve = () => resolve({ ok: true, status: 200, json: async () => makeOpsPayload() });
            init?.signal?.addEventListener('abort', () => {
              const err = new Error('aborted');
              err.name = 'AbortError';
              reject(err);
            }, { once: true });
          });
        }
        return jsonResponse(makeOpsPayload());
      }
      return jsonResponse({ success: true });
    };

    const env = createOperatorsEnv({ search: '', fetchImpl });
    fl.loadObservatori(env.sandbox);
    const app = Object.create(env.sandbox.ObservatoriApp.prototype);
    app.currentView = 'overview';
    app.currentHours = 24;

    const viewEvents = [];
    env.documentObj.addEventListener('arribo:dades-view', ev => viewEvents.push(ev.detail));

    // obs-core syncToolbarUi dispatches arribo:dades-view only when dadesView changes
    app.syncToolbarUi();
    app.syncToolbarUi();
    assert.deepEqual(viewEvents.map(e => ({ ...e })), [{ view: 'overview' }], 'syncToolbarUi dispatches arribo:dades-view once on initial view set');

    fl.runFilesInContext([fl.OPERATORS_FILE], env.sandbox);
    await flushMicrotasks(25);
    assert.equal(opsReqs.length, 1, 'initial load issues 1 /api/analytics/operators request');
    const pollInterval = env.timers.find(t => t.kind === 'interval' && t.ms === 120000);
    assert.ok(pollInterval, '120s poll interval registered');

    // 8a. Zero fetches while hidden in bus scope, est scope, or any non-overview view
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'mataro' } });
    assert.equal(env.documentObj.body.dataset.dadesScope, 'bus');
    env.FakeDate.advance(120000);
    pollInterval.fn();
    env.documentObj.dispatchEvent({ type: 'visibilitychange' });
    env.documentObj.dispatchEvent({ type: 'arribo:dades-hours', detail: { hours: 48 } });
    await flushMicrotasks(15);
    assert.equal(opsReqs.length, 1, '0 fetches in bus scope during 120s tick, visibilitychange, and arribo:dades-hours');

    // Return to 'all' in overview -> pendingRefresh triggers immediate fetch for updated hours=48
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'all' } });
    await flushMicrotasks(25);
    assert.equal(opsReqs.length, 2, 'returning from bus to all triggers deferred refresh');
    assert.equal(opsReqs[1].url, '/api/analytics/operators?hours=48&trendDays=30', 'deferred refresh uses updated hours=48');

    // Switch to est (Moventis) scope: 0 fetches during poll, visibilitychange, and hours change
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'moventis' } });
    assert.equal(env.documentObj.body.dataset.dadesScope, 'est');
    env.FakeDate.advance(30000);
    pollInterval.fn();
    env.documentObj.dispatchEvent({ type: 'visibilitychange' });
    await flushMicrotasks(15);
    assert.equal(opsReqs.length, 2, '0 fetches in est scope during poll and visibilitychange');

    // Returning within < 120s without pendingRefresh issues 0 fetches
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'rodalies' } });
    await flushMicrotasks(15);
    assert.equal(env.documentObj.body.dataset.dadesScope, 'rail');
    assert.equal(opsReqs.length, 2, 'returning to rail within 120s without pendingRefresh issues 0 fetches');

    // Non-overview views hide #operators-section via rework.css: 0 fetches across all 5 views
    for (const hiddenView of ['rankings', 'signal', 'termometre', 'incidents', 'monthly']) {
      app.currentView = hiddenView;
      app.syncToolbarUi();
      env.FakeDate.advance(20000);
      pollInterval.fn();
      env.documentObj.dispatchEvent({ type: 'visibilitychange' });
    }
    assert.deepEqual(
      viewEvents.map(e => e.view),
      ['overview', 'rankings', 'signal', 'termometre', 'incidents', 'monthly'],
      'syncToolbarUi emits arribo:dades-view for each view transition'
    );
    env.documentObj.dispatchEvent({ type: 'arribo:dades-hours', detail: { hours: 168 } });
    await flushMicrotasks(15);
    assert.equal(opsReqs.length, 2, '0 fetches across non-overview views on poll, visibilitychange, and arribo:dades-hours');

    // Returning to overview triggers lazy refresh with updated hours=168
    app.currentView = 'overview';
    app.syncToolbarUi();
    await flushMicrotasks(25);
    assert.equal(opsReqs.length, 3, 'returning to overview triggers deferred refresh for hours=168');
    assert.equal(opsReqs[2].url, '/api/analytics/operators?hours=168&trendDays=30');

    // Stale refresh (>= 120s hidden without hours change) via popstate transition into visible scope
    env.locationObj.search = '?xarxa=mataro';
    env.locationObj.href = 'http://localhost/dades?xarxa=mataro';
    env.windowObj.dispatchEvent({ type: 'popstate' });
    assert.equal(env.documentObj.body.dataset.dadesScope, 'bus');
    env.FakeDate.advance(120000);
    pollInterval.fn();
    await flushMicrotasks(15);
    assert.equal(opsReqs.length, 3, 'still 0 fetches while hidden in bus via popstate');
    env.locationObj.search = '';
    env.locationObj.href = 'http://localhost/dades';
    env.windowObj.dispatchEvent({ type: 'popstate' });
    await flushMicrotasks(25);
    assert.equal(opsReqs.length, 4, 'popstate return to visible all scope after >= 120s triggers stale refresh');

    // Visible polling still works normally in all + overview
    env.FakeDate.advance(120000);
    pollInterval.fn();
    await flushMicrotasks(25);
    assert.equal(opsReqs.length, 5, '120s poll fetches normally when visible in all + overview');

    // 8b. Hiding via scope or view aborts in-flight loadAbort and trendAbort when opsLoaded is true
    const heldLoad = {};
    holdNextOps = heldLoad;
    env.FakeDate.advance(120000);
    pollInterval.fn();
    const inFlightLoad = opsReqs[opsReqs.length - 1];
    assert.equal(inFlightLoad.signal?.aborted, false, 'poll load starts in flight');
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'mataro' } });
    assert.equal(inFlightLoad.signal?.aborted, true, 'switching to bus scope aborts in-flight loadAbort');
    // Returning to visible retries the aborted load (pendingRefresh was marked)
    env.documentObj.dispatchEvent({ type: 'arribo:set-scope', detail: { scope: 'all' } });
    await flushMicrotasks(25);
    assert.equal(opsReqs.length, 7, 'returning to visible after aborted in-flight load retries fetch');

    // In-flight batched trendAbort aborted when switching to non-overview view
    const heldTrend = {};
    holdNextOps = heldTrend;
    env.body.dispatchEvent({
      type: 'click',
      target: { closest: sel => (sel === '[data-op-trend-days]' ? { dataset: { opTrendDays: '90' } } : null) }
    });
    const inFlightTrend = opsReqs[opsReqs.length - 1];
    assert.equal(inFlightTrend.url, '/api/analytics/operators?hours=168&trendDays=90');
    assert.equal(inFlightTrend.signal?.aborted, false, 'trend batch request starts in flight');
    app.currentView = 'rankings';
    app.syncToolbarUi();
    assert.equal(inFlightTrend.signal?.aborted, true, 'switching to rankings view aborts in-flight trendAbort');

    // 8c. pagehide clears pollTimer and aborts any in-flight request
    app.currentView = 'overview';
    app.syncToolbarUi();
    const heldPagehide = {};
    holdNextOps = heldPagehide;
    env.FakeDate.advance(120000);
    pollInterval.fn();
    const pagehideReq = opsReqs[opsReqs.length - 1];
    assert.equal(pagehideReq.signal?.aborted, false);
    env.windowObj.dispatchEvent({ type: 'pagehide' });
    assert.ok(env.clearedIntervals.includes(pollInterval.id), 'pagehide clears 120s pollTimer');
    assert.equal(pagehideReq.signal?.aborted, true, 'pagehide aborts in-flight request');

    // 8d. Deep-link initial load (?xarxa=mataro, rankings view) still initializes #dades-scope and wordHeader()
    const deepOpsReqs = [];
    const deepHolder = {};
    const deepEnv = createOperatorsEnv({
      search: '?xarxa=mataro',
      fetchImpl: (url, init) => {
        const u = String(url);
        if (u.startsWith('/api/moventis')) return jsonResponse({ success: true, enabled: false });
        if (u === '/api/lines') {
          return jsonResponse({
            success: true,
            lines: [],
            operators: [
              { id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró Bus', trackable: true },
              { id: 'rodalies', name: 'Rodalies de Catalunya', shortName: 'Rodalies', trackable: false }
            ]
          });
        }
        if (u.startsWith('/api/analytics/operators?')) {
          deepOpsReqs.push({ url: u, signal: init?.signal || null });
          return new Promise((resolve) => {
            deepHolder.resolve = () => resolve({ ok: true, status: 200, json: async () => makeOpsPayload() });
          });
        }
        return jsonResponse({ success: true });
      }
    });
    deepEnv.documentObj.body.dataset.dadesView = 'rankings';
    fl.runFilesInContext([fl.OPERATORS_FILE], deepEnv.sandbox);
    // Early arribo:dades-view before opsLoaded must NOT abort the initial deep-link load
    deepEnv.documentObj.dispatchEvent({ type: 'arribo:dades-view', detail: { view: 'rankings' } });
    assert.equal(deepOpsReqs.length, 1, 'deep-link initial load runs unconditionally');
    assert.equal(deepOpsReqs[0].signal?.aborted, false, 'early arribo:dades-view does not abort initial load before opsLoaded');
    deepHolder.resolve();
    await flushMicrotasks(25);
    assert.equal(deepEnv.documentObj.body.dataset.dadesScope, 'bus', 'deep-link initializes dadesScope=bus');
    assert.ok(deepEnv.scopeDock.innerHTML.includes('data-dades-scope="mataro"'), 'deep-link initializes #dades-scope pills');
    assert.ok(deepEnv.elements.get('dades-eyebrow').textContent.includes('ops.headerEyebrow'), 'deep-link initializes wordHeader()');

    ok('scope/view visibility gating, deferred refresh, stale refresh, in-flight aborts, pagehide teardown, deep-link init, and obs-core arribo:dades-view verified');
  }

  console.log('🎉 ALL OPERATORS PANEL STATE TESTS PASSED!');
})().catch(err => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
