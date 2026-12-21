/**
 * test/observatori_gps_gaps_and_panels_test.js
 *
 * Dedicated offline Node VM test suite covering previously untested flows in:
 *  1. public/js/screens/observatori/obs-gps-gaps.js (L97-L145, L179-L186, L251-L255, L262-L292)
 *     - Delegated #gps-gaps-section click handler (close, retry, agency switch &
 *       Moventis-to-other gpsGapMode reset, mode toggle, bus hide, vehicle toggle/clear,
 *       line filter, hotspot focus).
 *     - IntersectionObserver lazy trigger & no-IntersectionObserver fallback.
 *     - HTTP 429 Retry-After timer callback with active and stale reqId guards.
 *     - ensureLeafletLoaded SRI <link>/<script> creation, reuse, and load/error resolution.
 *  2. public/js/screens/observatori/obs-report-render.js (L256-L361)
 *     - Non-realtime samplingBreakdown honesty notice (shown vs omitted / all-scope).
 *     - delayMeasurementComparison panel (operator_trip gating, chip tones, per-line
 *       table with active lineFilter, and comparedVisits >= 20 hourly pills).
 *     - Multi-operator #dades-hourly-op-select dropdown in all-scope.
 *  3. public/js/screens/observatori/obs-report.js (L292-L297, L415-L522)
 *     - setWorstStopsLimit setter & fallback.
 *     - All-stops notice branch with data-toggle-stop-mode="bottlenecks".
 *     - groupByLine operator ordering, numeric line sorting, average delay calculation,
 *       severity tone, and slowest-stop header rows.
 *  4. public/js/screens/observatori/obs-incidents.js (L8-L25, L70-L73, L104-L137, L143-L163)
 *     - openDelayIncidentsTab container toggling and showGpsGaps(false).
 *     - 2-second retry timer callback with active and stale seq matching.
 *     - Populated _renderIncidentDataQualityBanner output (and empty fallback).
 *     - Real renderIncidentErrorState card and cache-clearing #btn-retry-incidents-tab click.
 */
'use strict';

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function dataKey(attrName) {
  return attrName.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
}

function matchesSimpleSelector(el, sel) {
  let rest = sel.trim();
  const tagMatch = rest.match(/^[a-zA-Z0-9-]+/);
  if (tagMatch) {
    if (el.tagName !== tagMatch[0].toUpperCase()) return false;
    rest = rest.slice(tagMatch[0].length);
  }
  const idMatches = rest.match(/#([a-zA-Z0-9_-]+)/g);
  if (idMatches) {
    for (const token of idMatches) {
      if (el.id !== token.slice(1)) return false;
    }
    rest = rest.replace(/#[a-zA-Z0-9_-]+/g, '');
  }
  const attrMatches = [...rest.matchAll(/\[([a-zA-Z0-9_-]+)(?:="([^"]*)")?\]/g)];
  for (const m of attrMatches) {
    const attrName = m[1];
    const expected = m[2];
    const has = el.hasAttribute(attrName) || (attrName.startsWith('data-') && dataKey(attrName) in el.dataset);
    if (!has) return false;
    if (expected !== undefined) {
      const val = el.hasAttribute(attrName) ? el.getAttribute(attrName) : String(el.dataset[dataKey(attrName)]);
      if (val !== expected) return false;
    }
  }
  rest = rest.replace(/\[[^\]]+\]/g, '');
  const classMatches = rest.match(/\.([a-zA-Z0-9_-]+)/g);
  if (classMatches) {
    for (const token of classMatches) {
      if (!el.classList.contains(token.slice(1))) return false;
    }
  }
  return true;
}

function makeEventTarget() {
  const listeners = new Map();
  return {
    addEventListener(type, fn, opts) {
      if (!listeners.has(type)) listeners.set(type, new Map());
      listeners.get(type).set(fn, Boolean(opts && opts.once));
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(ev) {
      const map = listeners.get(ev.type);
      if (map) {
        for (const [fn, once] of [...map.entries()]) {
          if (once) map.delete(fn);
          fn(ev);
        }
      }
      return true;
    },
    listenerCount(type) {
      return listeners.get(type)?.size || 0;
    }
  };
}

function makeEl({
  id = '',
  tag = 'div',
  classes = [],
  attrs = {},
  dataset = {},
  parent = null,
  extra = {}
} = {}) {
  const et = makeEventTarget();
  const attrMap = new Map(Object.entries(attrs).map(([k, v]) => [k, String(v)]));
  const classSet = new Set(classes);
  const children = [];
  const el = {
    id,
    tagName: tag.toUpperCase(),
    parentElement: parent,
    children,
    innerHTML: '',
    textContent: '',
    value: '',
    hidden: false,
    style: {},
    dataset: { ...dataset },
    scrollCalls: [],
    ...et,
    appendChild(child) {
      child.parentElement = el;
      children.push(child);
      return child;
    },
    scrollIntoView(opts) {
      el.scrollCalls.push(opts);
    },
    setAttribute(k, v) { attrMap.set(k, String(v)); },
    getAttribute(k) { return attrMap.has(k) ? attrMap.get(k) : null; },
    hasAttribute(k) { return attrMap.has(k); },
    classList: {
      add(c) { classSet.add(c); },
      remove(c) { classSet.delete(c); },
      contains(c) { return classSet.has(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (classSet.has(c)) { classSet.delete(c); return false; }
          classSet.add(c);
          return true;
        }
        if (force) { classSet.add(c); return true; }
        classSet.delete(c);
        return false;
      }
    },
    closest(selector) {
      let cur = el;
      while (cur) {
        if (matchesSimpleSelector(cur, selector)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    querySelectorAll(selector) {
      const out = [];
      const walk = (node) => {
        for (const ch of node.children || []) {
          if (matchesSimpleSelector(ch, selector)) out.push(ch);
          walk(ch);
        }
      };
      walk(el);
      return out;
    },
    ...extra
  };
  if (parent && Array.isArray(parent.children)) {
    parent.children.push(el);
  }
  return el;
}

function makeFakeTimers() {
  let nextId = 1;
  const timeouts = new Map();
  const cleared = [];
  return {
    timeouts,
    cleared,
    setTimeout(fn, ms = 0) {
      const id = nextId++;
      timeouts.set(id, { id, fn, ms });
      return id;
    },
    clearTimeout(id) {
      if (id !== undefined && id !== null) cleared.push(id);
      timeouts.delete(id);
    },
    runById(id) {
      const entry = timeouts.get(id);
      if (!entry) return false;
      timeouts.delete(id);
      entry.fn();
      return true;
    },
    runByDelay(ms) {
      let ran = 0;
      for (const [id, entry] of [...timeouts.entries()]) {
        if (entry.ms === ms) {
          timeouts.delete(id);
          entry.fn();
          ran++;
        }
      }
      return ran;
    }
  };
}

function flushMicrotasks() {
  return new Promise(resolve => setImmediate(resolve));
}

function createSandbox({
  elements = new Map(),
  bodyDataset = {},
  locationSearch = '',
  fetchImpl = null,
  timers = null,
  withHead = true,
  querySelectorImpl = null,
  intersectionObserver = undefined,
  leafletGlobal = undefined
} = {}) {
  const head = withHead ? makeEl({ id: 'head', tag: 'head' }) : null;
  const createdElements = [];
  const docBody = makeEl({ id: 'body', tag: 'body', dataset: { ...bodyDataset } });
  const docEl = makeEl({ id: 'html', tag: 'html' });

  const documentObj = {
    body: docBody,
    documentElement: docEl,
    head,
    activeElement: null,
    getElementById: id => elements.get(id) || null,
    querySelector: sel => (querySelectorImpl ? querySelectorImpl(sel) : null),
    querySelectorAll: () => [],
    createElement: tag => {
      const el = makeEl({ tag });
      createdElements.push(el);
      return el;
    },
    dispatchEvent() { return true; }
  };

  const windowObj = {
    document: documentObj,
    location: { pathname: '/dades', search: locationSearch, href: `http://localhost/dades${locationSearch}` },
    history: { replaceState() {} },
    localStorage: { getItem: () => null, setItem() {} },
    navigator: { language: 'ca', languages: ['ca'] },
    addEventListener() {}
  };

  if (intersectionObserver !== undefined) {
    windowObj.IntersectionObserver = intersectionObserver;
  }

  const sandbox = {
    window: windowObj,
    document: documentObj,
    localStorage: windowObj.localStorage,
    navigator: windowObj.navigator,
    fetch: fetchImpl || (async () => { throw new Error('Unexpected live fetch in offline test'); }),
    AbortController,
    DOMException,
    URLSearchParams,
    console,
    setTimeout: timers ? timers.setTimeout : setTimeout,
    clearTimeout: timers ? timers.clearTimeout : clearTimeout,
    setInterval,
    clearInterval,
    requestAnimationFrame: fn => fn(),
    cancelAnimationFrame() {},
    Date,
    Intl,
    Math,
    JSON,
    Object,
    Array,
    String,
    Number,
    Boolean,
    Promise,
    RegExp,
    Map,
    Set,
    Error,
    isNaN,
    parseInt,
    parseFloat,
    encodeURIComponent
  };
  if (intersectionObserver !== undefined) {
    sandbox.IntersectionObserver = intersectionObserver;
  }
  if (leafletGlobal !== undefined) {
    sandbox.L = leafletGlobal;
    windowObj.L = leafletGlobal;
  }
  sandbox.globalThis = sandbox;
  windowObj.globalThis = sandbox;

  fl.runFilesInContext([
    fl.I18N_ENGINE_FILE,
    fl.I18N_NAMESPACE_FILE('dades', 'ca')
  ], sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadObservatori(sandbox);

  return {
    sandbox,
    ObservatoriApp: sandbox.ObservatoriApp,
    windowObj,
    documentObj,
    docBody,
    head,
    createdElements
  };
}

function makeBaseApp(ObservatoriApp, overrides = {}) {
  const app = Object.create(ObservatoriApp.prototype);
  app.currentHours = 24;
  app.currentTab = 'journalism';
  app.currentView = 'overview';
  app.filterText = '';
  app.lineCode = '';
  app.sorts = {
    mostDelayed: { key: 'avgDelay', asc: false },
    worstStops: { key: 'avgDelay', asc: false },
    agencies: { key: 'totalSamples', asc: false }
  };
  app.linesLimit = 15;
  app.rankingTierFilter = 'measured';
  app.minVisitsOnly = true;
  app.hourlyOp = 'mataro';
  app.worstStopsLimit = 10;
  app.groupByLine = false;
  app.stopFilterMode = 'bottlenecks';
  app.availableLines = [];
  app._incidentCache = new Map();
  app._journalismCache = new Map();
  app.initObservatoriTableScrolls = () => {};
  return Object.assign(app, overrides);
}

async function runTests() {
  console.log('=== Observatori GPS-Gaps & Report/Incidents Panels VM Suite ===');

  // ── 1. obs-gps-gaps.js: delegated #gps-gaps-section click handler (L97-L145) ──
  {
    const section = makeEl({ id: 'gps-gaps-section', tag: 'section' });
    const mapEl = makeEl({ id: 'gps-gaps-map', tag: 'div', parent: section });
    const elements = new Map([
      ['gps-gaps-section', section],
      ['gps-gaps-map', mapEl]
    ]);
    const { ObservatoriApp } = createSandbox({ elements });

    const calls = { clear: 0, load: 0, focus: [] };
    const app = makeBaseApp(ObservatoriApp, {
      clearGpsGapSelection() { calls.clear++; },
      loadGpsGaps() { calls.load++; },
      focusGpsGapCell(idx) { calls.focus.push(idx); }
    });

    app.initGpsGaps();
    // No IntersectionObserver in window => initial loadGpsGaps() runs once
    assert.equal(calls.load, 1, 'initGpsGaps falls back to immediate loadGpsGaps without IntersectionObserver');
    calls.load = 0;

    // 1a. Close button
    const closeBtn = makeEl({ tag: 'button', attrs: { 'data-gps-close': '' }, parent: section });
    section.dispatchEvent({ type: 'click', target: closeBtn });
    assert.equal(calls.clear, 1, '[data-gps-close] invokes clearGpsGapSelection');
    assert.equal(calls.load, 0);

    // 1b. Retry button
    const retryBtn = makeEl({ tag: 'button', attrs: { 'data-gps-retry': '' }, parent: section });
    section.dispatchEvent({ type: 'click', target: retryBtn });
    assert.equal(calls.load, 1, '[data-gps-retry] invokes loadGpsGaps');

    // 1c. Agency switch: same agency is a no-op
    calls.load = 0;
    const mataroBtn = makeEl({ tag: 'button', dataset: { gpsAgency: 'mataro' }, parent: section });
    section.dispatchEvent({ type: 'click', target: mataroBtn });
    assert.equal(calls.load, 0, 'clicking active agency does not reload');

    // Switch to moventis, then toggle mode to stop
    const movBtn = makeEl({ tag: 'button', dataset: { gpsAgency: 'moventis' }, parent: section });
    app.gpsGapLine = 'L3';
    app.gpsGapVehicle = '2601';
    app.gpsGapHide = 'suspect';
    section.dispatchEvent({ type: 'click', target: movBtn });
    assert.equal(app.gpsGapAgency, 'moventis', 'switches gpsGapAgency to moventis');
    assert.equal(app.gpsGapLine, 'all', 'agency switch resets gpsGapLine');
    assert.equal(app.gpsGapVehicle, '', 'agency switch resets gpsGapVehicle');
    assert.equal(app.gpsGapHide, '', 'agency switch resets gpsGapHide');
    assert.equal(calls.load, 1, 'agency switch calls loadGpsGaps');

    // 1d. Mode toggle (gps -> stop, redundant stop ignored, then back via agency switch)
    const modeStopBtn = makeEl({ tag: 'button', dataset: { gpsMode: 'stop' }, parent: section });
    const modeGpsBtn = makeEl({ tag: 'button', dataset: { gpsMode: 'gps' }, parent: section });
    app.gpsGapVehicle = 'MOV-1';
    calls.load = 0;
    section.dispatchEvent({ type: 'click', target: modeStopBtn });
    assert.equal(app.gpsGapMode, 'stop', 'mode toggle switches to stop');
    assert.equal(app.gpsGapVehicle, '', 'mode toggle clears gpsGapVehicle');
    assert.equal(calls.load, 1, 'mode toggle calls loadGpsGaps');

    section.dispatchEvent({ type: 'click', target: modeStopBtn });
    assert.equal(calls.load, 1, 'clicking already-active mode is a no-op');

    // Moventis -> other agency resets gpsGapMode back to 'gps' (obs-gps-gaps.js:L115)
    const ambBtn = makeEl({ tag: 'button', dataset: { gpsAgency: 'amb' }, parent: section });
    section.dispatchEvent({ type: 'click', target: ambBtn });
    assert.equal(app.gpsGapAgency, 'amb');
    assert.equal(app.gpsGapMode, 'gps', 'switching away from moventis resets gpsGapMode to gps');
    assert.equal(calls.load, 2);

    // Toggle mode back to stop then explicitly to gps
    section.dispatchEvent({ type: 'click', target: modeStopBtn });
    assert.equal(app.gpsGapMode, 'stop');
    section.dispatchEvent({ type: 'click', target: modeGpsBtn });
    assert.equal(app.gpsGapMode, 'gps', 'mode toggle switches back to gps');

    // Agency button with empty dataset defaults to 'mataro'
    const defaultAgencyBtn = makeEl({ tag: 'button', attrs: { 'data-gps-agency': '' }, dataset: { gpsAgency: '' }, parent: section });
    section.dispatchEvent({ type: 'click', target: defaultAgencyBtn });
    assert.equal(app.gpsGapAgency, 'mataro', 'empty data-gps-agency defaults to mataro');

    // 1e. Bus hide filter buttons toggle active class and clear gpsGapVehicle
    const hideAllBtn = makeEl({ tag: 'button', classes: ['active'], dataset: { gpsHide: '' }, parent: section });
    const hideSuspectBtn = makeEl({ tag: 'button', dataset: { gpsHide: 'suspect' }, parent: section });
    app.gpsGapVehicle = '2650';
    calls.load = 0;
    section.dispatchEvent({ type: 'click', target: hideSuspectBtn });
    assert.equal(app.gpsGapHide, 'suspect');
    assert.equal(app.gpsGapVehicle, '', 'bus hide clears gpsGapVehicle');
    assert.equal(hideSuspectBtn.classList.contains('active'), true);
    assert.equal(hideAllBtn.classList.contains('active'), false);
    assert.equal(calls.load, 1);

    // 1f. Vehicle toggle and clear (+ smooth scrollIntoView only when selecting a bus)
    calls.load = 0;
    mapEl.scrollCalls.length = 0;
    const bus2601 = makeEl({ tag: 'button', dataset: { gpsBus: '2601' }, parent: section });
    const busClear = makeEl({ tag: 'button', attrs: { 'data-gps-bus-clear': '' }, parent: section });
    section.dispatchEvent({ type: 'click', target: bus2601 });
    assert.equal(app.gpsGapVehicle, '2601', 'bus click selects vehicle');
    assert.equal(calls.load, 1);
    assert.equal(mapEl.scrollCalls.length, 1, 'selecting bus scrolls map into view');
    assert.equal(mapEl.scrollCalls[0].block, 'nearest');
    assert.equal(mapEl.scrollCalls[0].behavior, 'smooth');

    // Clicking the same bus again toggles it off without scrolling
    section.dispatchEvent({ type: 'click', target: bus2601 });
    assert.equal(app.gpsGapVehicle, '', 'clicking same bus again clears selection');
    assert.equal(calls.load, 2);
    assert.equal(mapEl.scrollCalls.length, 1, 'clearing bus does not scroll map');

    // Select bus again, then clear with [data-gps-bus-clear]
    section.dispatchEvent({ type: 'click', target: bus2601 });
    assert.equal(app.gpsGapVehicle, '2601');
    assert.equal(mapEl.scrollCalls.length, 2);
    section.dispatchEvent({ type: 'click', target: busClear });
    assert.equal(app.gpsGapVehicle, '', '[data-gps-bus-clear] clears gpsGapVehicle');
    assert.equal(mapEl.scrollCalls.length, 2, '[data-gps-bus-clear] does not scroll map');

    // 1g. Line filter buttons toggle active class and clear gpsGapVehicle
    const lineAllBtn = makeEl({ tag: 'button', classes: ['active'], dataset: { gpsLine: 'all' }, parent: section });
    const lineL2Btn = makeEl({ tag: 'button', dataset: { gpsLine: 'L2' }, parent: section });
    app.gpsGapVehicle = '2601';
    calls.load = 0;
    section.dispatchEvent({ type: 'click', target: lineL2Btn });
    assert.equal(app.gpsGapLine, 'L2', 'line filter updates gpsGapLine');
    assert.equal(app.gpsGapVehicle, '', 'line filter clears gpsGapVehicle');
    assert.equal(lineL2Btn.classList.contains('active'), true);
    assert.equal(lineAllBtn.classList.contains('active'), false);
    assert.equal(calls.load, 1);

    // 1h. Hotspot focus
    const cellItem = makeEl({ tag: 'button', dataset: { gpsCell: '4' }, parent: section });
    section.dispatchEvent({ type: 'click', target: cellItem });
    assert.deepEqual(calls.focus, [4], '[data-gps-cell] calls focusGpsGapCell with numeric index');

    // Unmatched target is a no-op
    calls.load = 0;
    const unrelated = makeEl({ tag: 'span', parent: section });
    section.dispatchEvent({ type: 'click', target: unrelated });
    assert.equal(calls.load, 0);

    ok('obs-gps-gaps.js delegated #gps-gaps-section click handler covers all branches & Moventis mode reset');
  }

  // ── 2. obs-gps-gaps.js: IntersectionObserver, 429 Retry-After, ensureLeafletLoaded ──
  {
    // 2a. IntersectionObserver lazy trigger (L179-L186)
    const observed = [];
    const observers = [];
    class FakeIntersectionObserver {
      constructor(cb, opts) {
        this.cb = cb;
        this.opts = opts;
        this.disconnected = 0;
        observers.push(this);
      }
      observe(el) { observed.push(el); }
      disconnect() { this.disconnected++; }
    }
    const section = makeEl({ id: 'gps-gaps-section', tag: 'section' });
    const { ObservatoriApp } = createSandbox({
      elements: new Map([['gps-gaps-section', section]]),
      intersectionObserver: FakeIntersectionObserver
    });
    let loadCalls = 0;
    const app = makeBaseApp(ObservatoriApp, {
      loadGpsGaps() { loadCalls++; }
    });
    app.initGpsGaps();
    assert.equal(observers.length, 1, 'constructs IntersectionObserver when available');
    assert.equal(observers[0].opts?.rootMargin, '200px', 'passes rootMargin 200px');
    assert.equal(observed[0], section, 'observes #gps-gaps-section');
    assert.equal(loadCalls, 0, 'does not eagerly loadGpsGaps before intersection');

    observers[0].cb([{ isIntersecting: false }]);
    assert.equal(observers[0].disconnected, 0, 'non-intersecting entry does not disconnect');
    assert.equal(loadCalls, 0, 'non-intersecting entry does not loadGpsGaps');

    observers[0].cb([{ isIntersecting: false }, { isIntersecting: true }]);
    assert.equal(observers[0].disconnected, 1, 'intersecting entry disconnects observer');
    assert.equal(loadCalls, 1, 'intersecting entry triggers loadGpsGaps');

    // 2b. HTTP 429 Retry-After timer callback with active and stale reqId guards (L251-L255)
    const timers = makeFakeTimers();
    const summaryEl = makeEl({ id: 'gps-gaps-summary' });
    let fetchAttempt = 0;
    const fetchCalls = [];
    const renderedPayloads = [];
    const { ObservatoriApp: ObsRetry } = createSandbox({
      elements: new Map([['gps-gaps-summary', summaryEl]]),
      timers,
      leafletGlobal: { map() {} },
      fetchImpl: async (url) => {
        fetchCalls.push(url);
        fetchAttempt++;
        if (fetchAttempt === 1 || fetchAttempt === 3) {
          return {
            ok: false,
            status: 429,
            headers: { get: (k) => (k === 'Retry-After' ? '3' : null) }
          };
        }
        return {
          ok: true,
          status: 200,
          json: async () => ({ success: true, agency: 'mataro', gaps: [], cells: [], fleet: [], summary: { total: 2 } })
        };
      }
    });
    const appRetry = makeBaseApp(ObsRetry, {
      gpsGapDays: 1,
      gpsGapAgency: 'mataro',
      gpsGapMode: 'gps',
      gpsGapLine: 'all',
      gpsGapVehicle: '',
      gpsGapHide: '',
      renderGpsGaps(data) { renderedPayloads.push(data); }
    });

    // First attempt -> 429 with Retry-After: 3 -> schedules 3000ms timer
    const p1 = appRetry.loadGpsGaps();
    assert.equal(timers.runByDelay(200), 1, 'runs 200ms debounce timer for first GPS gaps load');
    await p1;
    assert.equal(fetchCalls.length, 1);
    assert.ok(summaryEl.innerHTML.includes('3'), 'summary shows Retry-After seconds on 429');
    const firstRetryId = appRetry._gpsGapRetry;
    assert.equal(timers.timeouts.get(firstRetryId)?.ms, 3000, 'schedules retry timer for Retry-After * 1000 ms');

    // Active reqId: invoking retry callback triggers second loadGpsGaps which succeeds
    const loadSpies = [];
    const origLoad = appRetry.loadGpsGaps.bind(appRetry);
    appRetry.loadGpsGaps = (...args) => {
      const p = origLoad(...args);
      loadSpies.push(p);
      return p;
    };
    timers.runById(firstRetryId);
    assert.equal(loadSpies.length, 1, 'active reqId retry callback invokes loadGpsGaps');
    assert.equal(timers.runByDelay(200), 1, 'runs 200ms debounce for retried load');
    await loadSpies[0];
    assert.equal(fetchCalls.length, 2);
    assert.equal(renderedPayloads[renderedPayloads.length - 1]?.summary?.total, 2, 'successful retry renders payload');

    // Stale reqId: trigger another 429 (on a different line to bypass 60s cache), supersede reqId, run timer -> skipped
    appRetry.gpsGapLine = 'L2';
    const p3 = origLoad();
    assert.equal(timers.runByDelay(200), 1);
    await p3;
    assert.equal(fetchCalls.length, 3);
    const staleRetryId = appRetry._gpsGapRetry;
    assert.equal(timers.timeouts.get(staleRetryId)?.ms, 3000);
    appRetry._gpsGapReq += 1; // supersede reqId
    const prevSpyCount = loadSpies.length;
    timers.runById(staleRetryId);
    assert.equal(loadSpies.length, prevSpyCount, 'stale reqId retry callback does not invoke loadGpsGaps');

    // 2c. ensureLeafletLoaded SRI <link>/<script> creation, reuse, and load/error resolution (L262-L292)
    // Case 1: L already defined -> resolves without creating tags
    {
      const env = createSandbox({ leafletGlobal: { version: '1.9.4' } });
      const appL = makeBaseApp(env.ObservatoriApp);
      const before = env.head.children.length;
      await appL.ensureLeafletLoaded();
      assert.equal(env.head.children.length, before, 'skips loading when L is already defined');
    }

    // Case 2: missing document.head -> resolves safely
    {
      const env = createSandbox({ withHead: false });
      const appNoHead = makeBaseApp(env.ObservatoriApp);
      await appNoHead.ensureLeafletLoaded();
      assert.equal(appNoHead._leafletPromise, undefined, 'returns resolved promise without setting _leafletPromise when document.head is missing');
    }

    // Case 3: fresh load -> creates SRI <link> and <script>, reuses promise, resolves on onload
    {
      const env = createSandbox();
      const appFresh = makeBaseApp(env.ObservatoriApp);
      const before = env.head.children.length;
      const promA = appFresh.ensureLeafletLoaded();
      const promB = appFresh.ensureLeafletLoaded();
      assert.strictEqual(promA, promB, 'reuses in-flight _leafletPromise');
      const added = env.head.children.slice(before);
      assert.equal(added.length, 2, 'appends stylesheet link and script to document.head');

      const [linkEl, scriptEl] = added;
      assert.equal(linkEl.tagName, 'LINK');
      assert.equal(linkEl.rel, 'stylesheet');
      assert.equal(linkEl.href, 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.css');
      assert.equal(linkEl.integrity, 'sha256-p4NxAoJBhIIN+hmNHrzRCf9tD/miZyoHS5obTRR9BMY=');
      assert.equal(linkEl.crossOrigin, '');

      assert.equal(scriptEl.tagName, 'SCRIPT');
      assert.equal(scriptEl.src, 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.js');
      assert.equal(scriptEl.integrity, 'sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo=');
      assert.equal(scriptEl.crossOrigin, '');

      let settled = false;
      promA.then(() => { settled = true; });
      await flushMicrotasks();
      assert.equal(settled, false, 'promise stays pending until script loads or errors');
      scriptEl.onload();
      await promA;
      assert.equal(settled, true, 'promise resolves on script.onload');
    }

    // Case 4: fresh load resolves cleanly on script.onerror
    {
      const env = createSandbox();
      const appErr = makeBaseApp(env.ObservatoriApp);
      const before = env.head.children.length;
      const prom = appErr.ensureLeafletLoaded();
      const scriptEl = env.head.children[before + 1];
      scriptEl.onerror();
      await prom;
    }

    // Case 5: existing <link> and <script> in DOM -> attaches once load/error listeners without appending
    {
      const existingLink = makeEl({ tag: 'link' });
      const existingScript = makeEl({ tag: 'script' });
      const env = createSandbox({
        querySelectorImpl: (sel) => {
          if (sel.includes('leaflet.css')) return existingLink;
          if (sel.includes('leaflet.js')) return existingScript;
          return null;
        }
      });
      const appReuse = makeBaseApp(env.ObservatoriApp);
      const before = env.head.children.length;
      const prom = appReuse.ensureLeafletLoaded();
      assert.equal(env.head.children.length, before, 'does not append duplicate link or script when already present');
      assert.equal(existingScript.listenerCount('load'), 1, 'attaches load listener to existing script');
      assert.equal(existingScript.listenerCount('error'), 1, 'attaches error listener to existing script');
      existingScript.dispatchEvent({ type: 'load' });
      await prom;
      assert.equal(existingScript.listenerCount('load'), 0, 'once load listener is removed after firing');

      // Also verify existing script error path resolves
      const existingScript2 = makeEl({ tag: 'script' });
      const env2 = createSandbox({
        querySelectorImpl: (sel) => (sel.includes('leaflet.css') ? existingLink : (sel.includes('leaflet.js') ? existingScript2 : null))
      });
      const appReuseErr = makeBaseApp(env2.ObservatoriApp);
      const promErr = appReuseErr.ensureLeafletLoaded();
      existingScript2.dispatchEvent({ type: 'error' });
      await promErr;
      assert.equal(existingScript2.listenerCount('error'), 0, 'once error listener is removed after firing');
    }

    ok('obs-gps-gaps.js IntersectionObserver, 429 Retry-After guards, and ensureLeafletLoaded SRI paths work');
  }

  // ── 3. obs-report-render.js: samplingBreakdown, delayMeasurementComparison, #dades-hourly-op-select (L256-L361) ──
  {
    const contentEl = makeEl({ id: 'journalism-content-container' });
    const operatorsEl = makeEl({ id: 'journalism-operators-container' });
    const env = createSandbox({
      elements: new Map([
        ['journalism-content-container', contentEl],
        ['journalism-operators-container', operatorsEl]
      ]),
      bodyDataset: { dadesScope: 'bus' }
    });
    const app = makeBaseApp(env.ObservatoriApp, {
      availableLines: [
        { agencyId: 'mataro', code: 'L1', color: '#1976d2' },
        { agencyId: 'mataro', code: 'L2', color: '#d32f2f' }
      ]
    });

    const baseReport = {
      summary: {
        totalRecordedArrivals: 1200,
        monitoredLinesCount: 2,
        networkPunctualityPct: 86,
        networkAvgDelay: 1.4,
        networkMaxDelay: 12,
        samplingBreakdown: {
          totalSamples: 1200,
          nonRealtimeSamples: 180,
          nonRealtimePct: 15
        },
        delayMeasurementComparison: {
          hasData: true,
          method: 'operator_trip',
          comparedVisits: 340,
          agreementPct: 79,
          operatorAvgDelay: 2.1,
          measuredAvgDelay: 1.6,
          biasMins: -0.5,
          tripConfirmedPct: 84,
          tripConfirmedVisits: 286,
          tripCheckedVisits: 340,
          byLine: [
            { lineCode: 'L1', comparedVisits: 200, agreementPct: 82, biasMins: -0.3, tripConfirmedPct: 88 },
            { lineCode: 'L2', comparedVisits: 140, agreementPct: 68, biasMins: -0.9, tripConfirmedPct: 77 },
            { lineCode: 'L3', comparedVisits: 40, agreementPct: 52, biasMins: null, tripConfirmedPct: null }
          ],
          byHour: [
            { hour: '06', comparedVisits: 19, agreementPct: 90 }, // excluded (< 20)
            { hour: '08', comparedVisits: 20, agreementPct: 80 }, // included (>= 20, >= 75 -> live)
            { hour: '09', comparedVisits: 45, agreementPct: 65 }, // included (60..74 -> warning)
            { hour: '14', comparedVisits: 30, agreementPct: 50 }  // included (< 60 -> danger)
          ]
        }
      },
      agencyStats: [{ agency: 'Mataró Bus', linesCount: 2, totalSamples: 1200, totalVisits: 1200, avgDelay: 1.4, onTimePct: 86 }],
      rankingMostDelayed: [],
      allStopDelays: [],
      hourlyDelays: [
        { hour: '08', timeWindow: '08:00-08:59', avgDelay: 2.1, latePercentage: 15, sampleCount: 120 }
      ]
    };

    // 3a. Single-operator scope renders samplingBreakdown notice and full delayMeasurementComparison panel
    app.renderJournalismReport(baseReport);
    assert.ok(contentEl.innerHTML.includes('class="dades-sampling-notice"'), 'renders non-realtime samplingBreakdown honesty notice');
    assert.ok(contentEl.innerHTML.includes('180') && contentEl.innerHTML.includes('15'), 'sampling notice interpolates nonRealtimeSamples and pct');
    assert.ok(contentEl.innerHTML.includes('class="dades-contrast-panel"'), 'renders delayMeasurementComparison panel for method=operator_trip');
    assert.ok(contentEl.innerHTML.includes('chip-live'), 'agreementPct >= 75 uses chip-live');
    assert.ok(contentEl.innerHTML.includes('dades-contrast-conf'), 'renders trip confirmation summary');
    assert.ok(contentEl.innerHTML.includes('>L1</span>') && contentEl.innerHTML.includes('>L2</span>') && contentEl.innerHTML.includes('>L3</span>'), 'renders all byLine rows when no lineFilter is active');
    assert.ok(contentEl.innerHTML.includes('var(--accent-live)') && contentEl.innerHTML.includes('var(--accent-warning)') && contentEl.innerHTML.includes('var(--accent-danger)'), 'renders all three tone colors across lines and hourly pills');
    assert.ok(!contentEl.innerHTML.includes('06h 90%'), 'excludes hourly pills with comparedVisits < 20');
    assert.ok(contentEl.innerHTML.includes('08h 80%'), 'includes hourly pill at comparedVisits === 20 boundary');
    assert.ok(contentEl.innerHTML.includes('09h 65%') && contentEl.innerHTML.includes('14h 50%'), 'includes hourly pills with comparedVisits > 20');
    assert.ok(!contentEl.innerHTML.includes('id="dades-hourly-op-select"'), 'omits #dades-hourly-op-select outside all-scope');

    // 3b. Active Mataró lineFilter narrows delayMeasurementComparison byLine table
    app.lineCode = 'L1';
    app.renderJournalismReport(baseReport);
    const contrastStart = contentEl.innerHTML.indexOf('class="dades-contrast-panel"');
    const contrastEnd = contentEl.innerHTML.indexOf('class="hourly-delays-section"');
    const contrastHtml = contentEl.innerHTML.slice(contrastStart, contrastEnd);
    assert.ok(contrastHtml.includes('>L1</span>'), 'filtered contrast table keeps active line L1');
    assert.ok(!contrastHtml.includes('>L2</span>'), 'filtered contrast table excludes non-matching line L2');
    app.lineCode = '';

    // 3c. Method !== 'operator_trip' and nonRealtimeSamples === 0 omit respective panels
    app.renderJournalismReport({
      ...baseReport,
      summary: {
        ...baseReport.summary,
        samplingBreakdown: { totalSamples: 1200, nonRealtimeSamples: 0, nonRealtimePct: 0 },
        delayMeasurementComparison: { ...baseReport.summary.delayMeasurementComparison, method: 'nearest_departure' }
      }
    });
    assert.ok(!contentEl.innerHTML.includes('dades-sampling-notice'), 'omits sampling notice when nonRealtimeSamples === 0');
    assert.ok(!contentEl.innerHTML.includes('dades-contrast-panel'), 'gates out delayMeasurementComparison when method !== operator_trip');

    // Also cover null agreementPct -> chip-neutral, and 60..74 -> chip-estimated, <60 -> chip-danger
    for (const [pct, expectedChip] of [[null, 'chip-neutral'], [65, 'chip-estimated'], [45, 'chip-danger']]) {
      app.renderJournalismReport({
        ...baseReport,
        summary: {
          ...baseReport.summary,
          delayMeasurementComparison: {
            ...baseReport.summary.delayMeasurementComparison,
            agreementPct: pct,
            byLine: [],
            byHour: []
          }
        }
      });
      assert.ok(contentEl.innerHTML.includes(`chip chip-plain ${expectedChip}`), `agreementPct=${pct} renders ${expectedChip}`);
    }

    // 3d. All-scope omits sampling/contrast panels and renders #dades-hourly-op-select dropdown
    env.docBody.dataset.dadesScope = 'all';
    const railHourlyCalls = [];
    app.renderRailHourly = (op, showTitle, selectHtml) => {
      railHourlyCalls.push({ agencyId: op.agencyId, showTitle, selectHtml });
      return `<div class="mock-rail-hourly">${selectHtml}</div>`;
    };
    app.networkReport = {
      operators: [
        {
          agencyId: 'rodalies',
          agency: 'Rodalies de Catalunya',
          shortName: 'Rodalies',
          tier: 'measured',
          onTimeMaxMins: 5,
          agencyStats: { agency: 'Rodalies de Catalunya', linesCount: 5, totalSamples: 500, totalVisits: 500, avgDelay: 3.2, onTimePct: 81 },
          rankingMostDelayed: [],
          allStopDelays: [],
          hourlyDelays: [{ hour: '08', visitCount: 40, avgDelay: 3.1 }]
        },
        {
          agencyId: 'empty_op',
          agency: 'Empty Op',
          shortName: 'Empty',
          tier: 'measured',
          onTimeMaxMins: 3,
          agencyStats: { agency: 'Empty Op', linesCount: 1, totalSamples: 10, totalVisits: 10, avgDelay: 0, onTimePct: 100 },
          rankingMostDelayed: [],
          allStopDelays: [],
          hourlyDelays: [{ hour: '08', visitCount: 0, avgDelay: 0 }]
        }
      ]
    };

    app.hourlyOp = 'mataro';
    app.renderJournalismReport(baseReport);
    assert.ok(!contentEl.innerHTML.includes('dades-sampling-notice'), 'all-scope omits samplingBreakdown notice');
    assert.ok(!contentEl.innerHTML.includes('dades-contrast-panel'), 'all-scope omits delayMeasurementComparison panel');
    assert.ok(contentEl.innerHTML.includes('id="dades-hourly-op-select"'), 'all-scope renders #dades-hourly-op-select');
    assert.ok(contentEl.innerHTML.includes('<option value="mataro" selected>Mataró Bus</option>'), 'mataro option is selected by default');
    assert.ok(contentEl.innerHTML.includes('<option value="rodalies">Rodalies</option>'), 'includes network operator with hourly visitCount > 0');
    assert.ok(!contentEl.innerHTML.includes('value="empty_op"'), 'omits network operator with zero hourly visits');
    assert.equal(railHourlyCalls.length, 0, 'does not call renderRailHourly when hourlyOp is mataro');

    app.hourlyOp = 'rodalies';
    app.renderJournalismReport(baseReport);
    assert.equal(railHourlyCalls.length, 1, 'calls renderRailHourly when hourlyOp selects an active network operator');
    assert.equal(railHourlyCalls[0].agencyId, 'rodalies');
    assert.ok(railHourlyCalls[0].selectHtml.includes('<option value="rodalies" selected>Rodalies</option>'), 'marks rodalies option selected in hourly select');

    ok('obs-report-render.js samplingBreakdown, delayMeasurementComparison, and #dades-hourly-op-select work');
  }

  // ── 4. obs-report.js: setWorstStopsLimit, all-stops notice, and groupByLine (L292-L297, L415-L522) ──
  {
    const contentEl = makeEl({ id: 'journalism-content-container' });
    const operatorsEl = makeEl({ id: 'journalism-operators-container' });
    const env = createSandbox({
      elements: new Map([
        ['journalism-content-container', contentEl],
        ['journalism-operators-container', operatorsEl]
      ]),
      bodyDataset: { dadesScope: 'all' }
    });
    const renderCalls = [];
    const app = makeBaseApp(env.ObservatoriApp, {
      minVisitsOnly: false,
      rankingTierFilter: 'all',
      availableLines: [
        { agencyId: 'mataro', code: 'L1', name: 'Circular L1' },
        { agencyId: 'rodalies', code: 'R1', name: 'Maresme R1' }
      ],
      renderStopHeatmap() { return ''; }
    });

    // 4a. setWorstStopsLimit without currentReport updates state and falls back to 10 on invalid input
    const origRender = app.renderJournalismReport.bind(app);
    app.renderJournalismReport = (rep) => {
      renderCalls.push(rep);
      return origRender(rep);
    };
    app.currentReport = null;
    app.setWorstStopsLimit(25);
    assert.equal(app.worstStopsLimit, 25, 'setWorstStopsLimit sets numeric limit');
    assert.equal(renderCalls.length, 0, 'does not render when currentReport is null');
    app.setWorstStopsLimit('invalid');
    assert.equal(app.worstStopsLimit, 10, 'setWorstStopsLimit falls back to 10 on invalid value');

    // 4b. setWorstStopsLimit with currentReport re-renders; all-stops notice renders data-toggle-stop-mode="bottlenecks"
    app.stopFilterMode = 'all';
    app.groupByLine = true;
    app.sorts.worstStops = { key: 'overallRank', asc: true };
    app.networkReport = {
      operators: [
        {
          agencyId: 'rodalies',
          agency: 'Rodalies',
          shortName: 'Rodalies',
          tier: 'measured',
          onTimeMaxMins: 5,
          agencyStats: { agency: 'Rodalies', linesCount: 2, totalSamples: 100, totalVisits: 100, avgDelay: 4, onTimePct: 80 },
          rankingMostDelayed: [],
          allStopDelays: [
            { stopName: 'Mataró Rodalies', lineCode: 'R2', agency: 'Rodalies', agencyId: 'rodalies', avgDelay: 3.5, maxDelay: 8, arrivalCount: 20, severeLatePct: 25, isBottleneck: true },
            { stopName: 'Vilassar', lineCode: 'R1', agency: 'Rodalies', agencyId: 'rodalies', avgDelay: 2.0, maxDelay: 5, arrivalCount: 20, severeLatePct: 10, isBottleneck: false }
          ]
        },
        {
          agencyId: 'fgc',
          agency: 'FGC',
          shortName: 'FGC',
          tier: 'measured',
          onTimeMaxMins: 3,
          agencyStats: { agency: 'FGC', linesCount: 1, totalSamples: 50, totalVisits: 50, avgDelay: 1.2, onTimePct: 92 },
          rankingMostDelayed: [],
          allStopDelays: [
            { stopName: 'Pl. Catalunya', lineCode: 'S2', agency: 'FGC', agencyId: 'fgc', avgDelay: 1.2, maxDelay: 3, arrivalCount: 15, severeLatePct: 0, isBottleneck: false }
          ]
        }
      ]
    };

    const stopsReport = {
      summary: { totalRecordedArrivals: 200, monitoredLinesCount: 3, networkPunctualityPct: 82, networkAvgDelay: 2.5, networkMaxDelay: 11 },
      agencyStats: [{ agency: 'Mataró Bus', linesCount: 3, totalSamples: 200, totalVisits: 200, avgDelay: 2.5, onTimePct: 82 }],
      rankingMostDelayed: [],
      allStopDelays: [
        { stopName: 'Hospital', lineCode: 'L10', agency: 'Mataró Bus', agencyId: 'mataro', avgDelay: 4.2, maxDelay: 11, arrivalCount: 30, severeLatePct: 35, isBottleneck: true, criticalHour: '08:00', criticalHourAvgDelay: 5.1 },
        { stopName: 'Pl. Tereses', lineCode: 'L2', agency: 'Mataró Bus', agencyId: 'mataro', avgDelay: 3.8, maxDelay: 9, arrivalCount: 25, severeLatePct: 28, isBottleneck: true },
        { stopName: 'Rodalies Bus', lineCode: 'L1', agency: 'Mataró Bus', agencyId: 'mataro', avgDelay: 4.0, maxDelay: 10, arrivalCount: 40, severeLatePct: 30, isBottleneck: true },
        { stopName: 'Parc Central', lineCode: 'L1', agency: 'Mataró Bus', agencyId: 'mataro', avgDelay: 2.0, maxDelay: 6, arrivalCount: 35, severeLatePct: 12, isBottleneck: false }
      ],
      hourlyDelays: []
    };

    app.currentReport = stopsReport;
    app.setWorstStopsLimit(50);
    assert.equal(app.worstStopsLimit, 50);
    assert.equal(renderCalls.length, 1, 'setWorstStopsLimit re-renders when currentReport is present');

    const html = contentEl.innerHTML;
    // All-stops notice branch (L415-L427)
    assert.ok(html.includes('class="observatori-filter-notice is-all"'), 'renders all-stops notice container');
    assert.ok(html.includes('data-toggle-stop-mode="bottlenecks"'), 'all-stops notice includes toggle back to bottlenecks');

    // groupByLine operator & numeric line ordering (L484-L492):
    // mataro first (L1, L2, L10 — numeric order, NOT L1, L10, L2), then fgc (S2), then rodalies (R1, R2)
    const groupHeaders = [...html.matchAll(/<tr class="observatori-group-header-row">[\s\S]*?<\/tr>/g)].map(m => m[0]);
    const headerBadges = groupHeaders.map(row => row.match(/class="observatori-line-badge"[^>]*>([^<]+)</)?.[1]);
    assert.deepEqual(headerBadges, ['L1', 'L2', 'L10', 'S2', 'R1', 'R2'], 'groupByLine orders mataro first, other operators alphabetically, and lines numerically');

    // L1 group: matched name from availableLines, 2 stops (plural), avg = (4.0 + 2.0)/2 = 3.0 (>= 3 => u-text-danger), slowest stop is Rodalies Bus (higher delay -> better/lower overallRank than Parc Central)
    const l1Header = groupHeaders[0];
    assert.ok(l1Header.includes('Circular L1'), 'uses matched line name from availableLines');
    assert.ok(l1Header.includes('(2 '), 'shows plural stop count for 2-stop group');
    assert.ok(l1Header.includes('class="u-text-danger">+3,0 min</strong>'), 'calculates L1 mean delay (+3,0 min) with danger tone at >= 3');
    assert.ok(l1Header.includes('Rodalies Bus'), 'picks slowest stop by minimum overallRank for L1 header');
    assert.ok(!l1Header.includes('Parc Central'), 'does not pick faster stop as slowest in L1 header');

    // L2 group: fallback name (not in availableLines), 1 stop (singular), avg +3,8 min (u-text-danger)
    const l2Header = groupHeaders[1];
    assert.ok(l2Header.includes('(1 '), 'shows singular stop count for 1-stop group');
    assert.ok(l2Header.includes('class="u-text-danger">+3,8 min</strong>'), 'L2 mean delay uses danger tone');

    // R1 group: avg +2,0 min (< 3 => u-text-warning), matched title 'Maresme R1'
    const r1Header = groupHeaders[4];
    assert.ok(r1Header.includes('Maresme R1'), 'uses matched rodalies line name');
    assert.ok(r1Header.includes('class="u-text-warning">+2,0 min</strong>'), 'mean delay < 3 uses u-text-warning tone');

    ok('obs-report.js setWorstStopsLimit, all-stops notice, and groupByLine sorting/headers work');
  }

  // ── 5. obs-incidents.js: openDelayIncidentsTab, 2s retry callback, DQ banner, real error state (L8-L25, L70-L73, L104-L137, L143-L163) ──
  {
    const incidentsContainer = makeEl({ id: 'journalism-incidents-container', style: { display: 'none' } });
    const termometreContainer = makeEl({ id: 'journalism-termometre-container', style: { display: 'block' } });
    const contentContainer = makeEl({ id: 'journalism-content-container', style: { display: 'block' } });
    const monthlyContainer = makeEl({ id: 'journalism-monthly-container', style: { display: 'block' } });
    const searchBarWrap = makeEl({ id: 'journalism-search-bar-wrap', style: { display: 'block' } });
    const gpsSection = makeEl({ id: 'gps-gaps-section', style: { display: '' } });
    const operatorsContainer = makeEl({ id: 'journalism-operators-container', style: { display: '' } });
    const retryBtn = makeEl({ id: 'btn-retry-incidents-tab', tag: 'button' });

    const elements = new Map([
      ['journalism-incidents-container', incidentsContainer],
      ['journalism-termometre-container', termometreContainer],
      ['journalism-content-container', contentContainer],
      ['journalism-monthly-container', monthlyContainer],
      ['journalism-search-bar-wrap', searchBarWrap],
      ['gps-gaps-section', gpsSection],
      ['journalism-operators-container', operatorsContainer],
      ['btn-retry-incidents-tab', retryBtn]
    ]);

    const timers = makeFakeTimers();
    let fetchMode = 'fail-json';
    const env = createSandbox({
      elements,
      timers,
      fetchImpl: async () => {
        if (fetchMode === 'throw') throw new Error('offline');
        if (fetchMode === 'fail-json') return { ok: true, json: async () => ({ success: false }) };
        return { ok: true, json: async () => ({ success: true, summary: {}, topIncidents: [] }) };
      }
    });

    // 5a. openDelayIncidentsTab (L8-L25)
    let lineFilterCalls = 0;
    const viewCalls = [];
    const appTab = makeBaseApp(env.ObservatoriApp, {
      _currentIncidentHours: 48,
      _currentIncidentMode: 'trips',
      renderLineFilter() { lineFilterCalls++; },
      openDelayIncidentsView(...args) { viewCalls.push(args); }
    });
    appTab.openDelayIncidentsTab('L4', true);
    assert.equal(searchBarWrap.style.display, 'none', 'openDelayIncidentsTab hides search bar');
    assert.equal(contentContainer.style.display, 'none', 'openDelayIncidentsTab hides journalism content');
    assert.equal(termometreContainer.style.display, 'none', 'openDelayIncidentsTab hides termometre');
    assert.equal(monthlyContainer.style.display, 'none', 'openDelayIncidentsTab hides monthly container');
    assert.equal(incidentsContainer.style.display, 'block', 'openDelayIncidentsTab shows incidents container');
    assert.equal(gpsSection.style.display, 'none', 'openDelayIncidentsTab calls showGpsGaps(false) hiding #gps-gaps-section');
    assert.equal(operatorsContainer.style.display, 'none', 'showGpsGaps(false) hides #journalism-operators-container');
    assert.equal(lineFilterCalls, 1, 'openDelayIncidentsTab calls renderLineFilter');
    assert.deepEqual(viewCalls, [['L4', 48, 'trips', 0, true]], 'openDelayIncidentsTab delegates to openDelayIncidentsView');

    // 5b. 2-second retry timer callback with matching seq -> retry fails -> real renderIncidentErrorState (L70-L73, L143-L163)
    const appInc = makeBaseApp(env.ObservatoriApp);
    fetchMode = 'fail-json';
    await appInc.openDelayIncidentsView('L3', 48, 'investigation', 0, false);
    const retryTimerId = appInc._incidentRetryTimer;
    assert.ok(retryTimerId > 0, 'schedules 2s retry timer on first failure');
    assert.equal(timers.timeouts.get(retryTimerId)?.ms, 2000, 'retry delay is 2000ms');
    assert.equal(incidentsContainer.getAttribute('aria-busy'), 'true', 'keeps aria-busy=true while retry is pending');

    // Run 2s timer with matching seq: triggers retryCount=1, which fails again and renders real error card
    fetchMode = 'throw';
    timers.runById(retryTimerId);
    assert.equal(appInc._incidentRetryTimer, null, 'retry callback clears _incidentRetryTimer');
    await flushMicrotasks();
    await flushMicrotasks();
    assert.equal(incidentsContainer.getAttribute('aria-busy'), 'false', 'clears aria-busy after retry exhausts');
    assert.ok(incidentsContainer.innerHTML.includes('class="inc-error-card"'), 'renders real renderIncidentErrorState card after retry fails');
    assert.ok(incidentsContainer.innerHTML.includes('id="btn-retry-incidents-tab"'), 'error card renders #btn-retry-incidents-tab button');
    assert.ok(incidentsContainer.innerHTML.includes('48'), 'error card includes hours in title');

    // Clicking #btn-retry-incidents-tab clears cache key and forces reload
    appInc._incidentCache.set('L3:48', { data: { stale: true }, timestamp: Date.now() });
    const reloadCalls = [];
    const origOpenView = appInc.openDelayIncidentsView.bind(appInc);
    appInc.openDelayIncidentsView = (...args) => { reloadCalls.push(args); };
    let prevented = false;
    retryBtn.dispatchEvent({ type: 'click', preventDefault() { prevented = true; } });
    assert.equal(prevented, true, '#btn-retry-incidents-tab click calls preventDefault');
    assert.equal(appInc._incidentCache.has('L3:48'), false, '#btn-retry-incidents-tab deletes L3:48 from _incidentCache');
    assert.deepEqual(reloadCalls, [['L3', 48, 'investigation', 0, true]], '#btn-retry-incidents-tab reloads with retryCount=0, forceRefresh=true');

    // Stale seq guard on 2s retry timer callback (L72)
    appInc.openDelayIncidentsView = origOpenView;
    fetchMode = 'fail-json';
    await appInc.openDelayIncidentsView('L5', 24, 'top', 0, true);
    const staleTimerId = appInc._incidentRetryTimer;
    assert.equal(timers.timeouts.get(staleTimerId)?.ms, 2000);
    const staleCalls = [];
    appInc.openDelayIncidentsView = (...args) => { staleCalls.push(args); };
    appInc._incidentSeq += 1; // supersede seq
    timers.runById(staleTimerId);
    assert.equal(appInc._incidentRetryTimer, null, 'stale callback still clears _incidentRetryTimer');
    assert.equal(staleCalls.length, 0, 'stale seq prevents 2s retry callback from calling openDelayIncidentsView');

    // 5c. _renderIncidentDataQualityBanner (L104-L137)
    assert.equal(appInc._renderIncidentDataQualityBanner({}), '', 'empty dataQuality returns empty string');
    const dqHtml = appInc._renderIncidentDataQualityBanner({
      rawSamplesOverThreshold: 412,
      worstBasis: 'visits',
      listedCommercialEpisodes: 18,
      commercialEpisodeLimit: 30,
      nonRealtimeSampleCount: 24,
      nonRealtimeSamplePct: 5.8,
      dataQuality: {
        totalRawRows: 1250,
        rowsWithoutVehicleId: 14,
        rowsWithoutProvenance: 7,
        distinctEpisodes: 52,
        episodeGapMinutes: 5,
        episodesNote: '1 bus = 1 episodi'
      }
    });
    assert.ok(dqHtml.includes('class="inc-dq-banner"'), 'renders populated .inc-dq-banner');
    assert.ok(dqHtml.includes('412'), 'includes rawSamplesOverThreshold');
    assert.ok(dqHtml.includes('18') && dqHtml.includes('30'), 'includes listedCommercialEpisodes and limit');
    assert.ok(dqHtml.includes('1 bus = 1 episodi'), 'includes escaped episodesNote');
    assert.ok(dqHtml.includes('24') && dqHtml.includes('5.8'), 'renders nonRealtimeSampleCount note when > 0');
    assert.ok(dqHtml.includes('14') && dqHtml.includes('7') && dqHtml.includes('52'), 'renders no-vehicle, no-provenance, and distinctEpisodes counts');

    const dqMinimalHtml = appInc._renderIncidentDataQualityBanner({
      totalRecordedIncidents: 9,
      nonRealtimeSampleCount: 0,
      dataQuality: {
        totalRawRows: 0,
        rowsWithoutVehicleId: 3,
        rowsWithoutProvenance: 0,
        distinctEpisodes: 2
      }
    });
    assert.ok(dqMinimalHtml.includes('class="inc-dq-banner"'), 'renders banner when only rowsWithoutVehicleId > 0');
    assert.ok(!dqMinimalHtml.includes(appInc.t('dades.dqNonRt', { n: '0', pct: '' })), 'omits non-realtime note when nonRealtimeSampleCount is 0');

    ok('obs-incidents.js openDelayIncidentsTab, 2s retry seq guard, _renderIncidentDataQualityBanner, and renderIncidentErrorState work');
  }

  console.log('\n🎉 ALL OBSERVATORI GPS-GAPS & PANELS TESTS PASSED');
}

runTests().catch(err => {
  console.error(err);
  process.exit(1);
});
