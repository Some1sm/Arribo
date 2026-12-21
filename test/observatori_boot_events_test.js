/**
 * test/observatori_boot_events_test.js
 *
 * Offline Node VM test suite for public/js/screens/observatori/obs-boot.js:
 *  1. DOMContentLoaded bootstrap + arribo:lang / arribo:scope listeners.
 *  2. Moventis 60s interval guards (in-flight, hidden, non-est scope), fetch
 *     refresh paths (journalism w/ report, journalism w/o report, non-journalism
 *     cache invalidation), and error/scope-change recovery.
 *  3. pagehide timer & abort cleanup (_moventisAbort, _moventisTimer, _incidentRetryTimer).
 *  4. Toolbar controls: refresh button, view tabs, timeframe pills, line filter
 *     pills, and 200ms debounced search input.
 *  5. Delegated mainContainer click handlers: scope jump, lines/worst pagination,
 *     ranking tier, min-visits toggle, table sort, stop-mode toggle, incident
 *     hours/line/tab controls, map locate, forensic investigate, clipboard copy
 *     buttons, heatmap column expand + cell/row/column drilldown buttons, and
 *     #btn-close-incident-drilldown.
 *  6. Delegated drilldown modal backdrop click handlers (backdrop, close button,
 *     hour selection, stop switch).
 *  7. Delegated change handlers (#observatori-group-by-line, #dades-hourly-op-select).
 *  8. Keyboard handlers: document Escape dismissal and mainContainer tablist
 *     ArrowLeft/ArrowRight/Home/End delegation.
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

function makeNode({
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
  const node = {
    id,
    tagName: tag.toUpperCase(),
    parentElement: parent,
    innerHTML: '',
    textContent: '',
    value: '',
    checked: false,
    hidden: false,
    style: { display: 'none' },
    dataset: { ...dataset },
    ...et,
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
    matches(selector) {
      return matchesSimpleSelector(node, selector);
    },
    closest(selector) {
      let cur = node;
      while (cur) {
        if (matchesCompoundSelector(cur, selector)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    ...extra
  };
  return node;
}

function matchesSimpleSelector(el, sel) {
  let rest = sel.trim();
  const tagMatch = rest.match(/^[a-zA-Z0-9-]+/);
  if (tagMatch) {
    if (el.tagName !== tagMatch[0].toUpperCase()) return false;
    rest = rest.slice(tagMatch[0].length);
  }
  const idMatch = rest.match(/#([a-zA-Z0-9_-]+)/g);
  if (idMatch) {
    for (const token of idMatch) {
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

function dataKey(attrName) {
  return attrName.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
}

function matchesCompoundSelector(el, selector) {
  const parts = selector.trim().split(/\s+/);
  if (!matchesSimpleSelector(el, parts[parts.length - 1])) return false;
  let anc = el.parentElement;
  for (let i = parts.length - 2; i >= 0; i--) {
    let found = false;
    while (anc) {
      if (matchesSimpleSelector(anc, parts[i])) {
        found = true;
        anc = anc.parentElement;
        break;
      }
      anc = anc.parentElement;
    }
    if (!found) return false;
  }
  return true;
}

function makeFakeTimers() {
  let nextId = 1;
  const timeouts = new Map();
  const intervals = new Map();
  const clearedTimeouts = [];
  const clearedIntervals = [];

  return {
    timeouts,
    intervals,
    clearedTimeouts,
    clearedIntervals,
    setTimeout(fn, ms = 0) {
      const id = nextId++;
      timeouts.set(id, { id, fn, ms });
      return id;
    },
    clearTimeout(id) {
      if (id !== undefined && id !== null) clearedTimeouts.push(id);
      timeouts.delete(id);
    },
    setInterval(fn, ms = 0) {
      const id = nextId++;
      intervals.set(id, { id, fn, ms });
      return id;
    },
    clearInterval(id) {
      if (id !== undefined && id !== null) clearedIntervals.push(id);
      intervals.delete(id);
    },
    runAllTimeouts() {
      for (const [id, t] of [...timeouts.entries()]) {
        timeouts.delete(id);
        t.fn();
      }
    }
  };
}

function createBootEnv({ fetchImpl = async () => ({ ok: true, json: async () => ({ ok: true }) }) } = {}) {
  const timers = makeFakeTimers();
  const elements = new Map();
  const register = (id, opts = {}) => {
    const el = makeNode({ id, ...opts });
    elements.set(id, el);
    return el;
  };

  const refreshBtn = register('btn-observatori-refresh', { tag: 'button' });
  const lineFilterDock = register('journalism-line-filter');
  const searchInput = register('journalism-search-input', { tag: 'input' });
  const journalismContainer = register('journalism-content-container');
  const incPanel = register('incident-drilldown-panel');
  const drilldownBackdrop = register('stop-drilldown-modal-backdrop');
  const mainContainer = makeNode({ classes: ['observatori-page-container'] });

  const viewTabOverview = makeNode({ tag: 'button', attrs: { 'data-view': 'overview' } });
  const viewTabIncidents = makeNode({ tag: 'button', attrs: { 'data-tab': 'incidents' } });
  const viewTabFallback = makeNode({ tag: 'button' });

  const tf24 = makeNode({ tag: 'button', attrs: { 'data-hours': '24' } });
  const tf168 = makeNode({ tag: 'button', attrs: { 'data-hours': '168' } });

  const docTarget = makeEventTarget();
  const winTarget = makeEventTarget();
  const docBody = makeNode({ id: 'body', dataset: { dadesScope: 'bus' } });
  const docEl = makeNode({ id: 'html' });

  class FakeCustomEvent {
    constructor(type, init = {}) {
      this.type = type;
      this.detail = init.detail;
    }
  }

  const scrollCalls = [];
  const dispatchedDocEvents = [];
  const origDocDispatch = docTarget.dispatchEvent;
  docTarget.dispatchEvent = (ev) => {
    dispatchedDocEvents.push(ev);
    return origDocDispatch(ev);
  };

  const documentObj = {
    ...docTarget,
    readyState: 'complete',
    hidden: false,
    body: docBody,
    documentElement: docEl,
    head: makeNode({ id: 'head' }),
    getElementById: id => elements.get(id) || null,
    querySelector: sel => (sel === '.observatori-page-container' ? mainContainer : null),
    querySelectorAll: sel => {
      if (sel === '#dades-view-tabs button') return [viewTabOverview, viewTabIncidents, viewTabFallback];
      if (sel === '#journalism-timeframe-tabs button') return [tf24, tf168];
      return [];
    }
  };

  const locationObj = { pathname: '/dades', search: '', href: 'http://localhost/dades' };

  const windowObj = {
    ...winTarget,
    document: documentObj,
    location: locationObj,
    history: { replaceState() {} },
    localStorage: { getItem: () => null, setItem() {} },
    navigator: { language: 'ca', languages: ['ca'] },
    scrollTo(opts) { scrollCalls.push(opts); },
    CustomEvent: FakeCustomEvent
  };

  const sandbox = {
    window: windowObj,
    document: documentObj,
    localStorage: windowObj.localStorage,
    navigator: windowObj.navigator,
    fetch: fetchImpl,
    AbortController,
    URLSearchParams,
    CustomEvent: FakeCustomEvent,
    console,
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    setInterval: timers.setInterval,
    clearInterval: timers.clearInterval,
    requestAnimationFrame: fn => fn(),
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
    parseFloat
  };
  sandbox.globalThis = sandbox;
  windowObj.globalThis = sandbox;

  fl.runFilesInContext([
    fl.I18N_ENGINE_FILE,
    fl.I18N_NAMESPACE_FILE('dades', 'ca')
  ], sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadObservatori(sandbox, { includeBoot: true });

  const calls = [];
  const record = (name) => (...args) => { calls.push({ name, args }); };

  const app = Object.create(sandbox.ObservatoriApp.prototype);
  app.currentHours = 24;
  app.currentTab = 'journalism';
  app.currentView = 'overview';
  app.filterText = '';
  app.lineCode = '';
  app.linesLimit = 15;
  app.rankingTierFilter = 'measured';
  app.minVisitsOnly = true;
  app.hourlyOp = 'mataro';
  app.worstStopsLimit = 10;
  app.groupByLine = false;
  app.stopFilterMode = 'bottlenecks';
  app.currentReport = { ok: true };
  app.lastIncidentData = null;
  app._journalismCache = new Map();
  app._renderedJournalism = null;
  app._currentIncidentLine = 'all';
  app._currentIncidentHours = 168;
  app._currentIncidentMode = 'top';

  for (const method of [
    'onLangChange', 'onScopeChange', '_clearReportCaches', 'loadActiveTab',
    'fetchDataHealth', 'setView', 'syncToolbarUi', 'updateUrl',
    'loadJournalismReport', 'renderLineFilter', 'renderJournalismReport',
    'renderMovHealth', 'renderMoventisScope', 'handleJournalismSort',
    'setWorstStopsLimit', 'openDelayIncidentsView', 'renderDelayIncidentsView',
    'openIncidentDrilldown', 'copyAnomaliesReport', 'copyEdgeCases',
    'copyInvestigationReport', 'openStopHourlyDrilldown', 'openHourSummaryDrilldown',
    'closeIncidentDrilldown', 'closeStopHourlyDrilldown', '_handleTablistKeydown'
  ]) {
    app[method] = record(method);
  }

  app.bindEvents();

  return {
    sandbox,
    windowObj,
    documentObj,
    locationObj,
    timers,
    app,
    calls,
    scrollCalls,
    dispatchedDocEvents,
    refreshBtn,
    lineFilterDock,
    searchInput,
    journalismContainer,
    incPanel,
    drilldownBackdrop,
    mainContainer,
    viewTabOverview,
    viewTabIncidents,
    viewTabFallback,
    tf24,
    tf168
  };
}

function clickEvent(target) {
  let prevented = false;
  return {
    type: 'click',
    target,
    preventDefault() { prevented = true; },
    get prevented() { return prevented; }
  };
}

async function runTests() {
  console.log('=== Observatori Boot & Delegated Events VM Suite ===');

  // ── 1. DOMContentLoaded bootstrap + arribo:lang / arribo:scope ────────
  {
    const env = createBootEnv();
    const { sandbox, windowObj, documentObj, calls } = env;

    // Spy on TransitUtils.showSeasonPill and ObservatoriApp.prototype.init
    let seasonPillCalls = 0;
    let initCalls = 0;
    const origTransitUtils = windowObj.TransitUtils;
    windowObj.TransitUtils = { ...origTransitUtils, showSeasonPill() { seasonPillCalls++; } };
    const origInit = sandbox.ObservatoriApp.prototype.init;
    sandbox.ObservatoriApp.prototype.init = () => { initCalls++; };
    windowObj.dispatchEvent({ type: 'DOMContentLoaded' });
    sandbox.ObservatoriApp.prototype.init = origInit;
    windowObj.TransitUtils = origTransitUtils;

    assert.ok(windowObj.observatoriApp instanceof sandbox.ObservatoriApp, 'DOMContentLoaded instantiates ObservatoriApp');
    assert.equal(initCalls, 1, 'ObservatoriApp.init runs on DOMContentLoaded');
    assert.equal(seasonPillCalls, 1, 'calls TransitUtils.showSeasonPill on DOMContentLoaded');

    documentObj.dispatchEvent({ type: 'arribo:lang' });
    documentObj.dispatchEvent({ type: 'arribo:scope', detail: { scope: 'est' } });
    assert.equal(calls.filter(c => c.name === 'onLangChange').length, 1, 'arribo:lang calls onLangChange');
    assert.equal(calls.filter(c => c.name === 'onScopeChange').length, 1, 'arribo:scope calls onScopeChange');

    ok('DOMContentLoaded bootstrap and arribo:lang / arribo:scope listeners work');
  }

  // ── 2. Moventis 60s interval guards & refresh branches + pagehide ─────
  {
    const fetchUrls = [];
    let fetchMode = 'ok';
    const env = createBootEnv({
      fetchImpl: async (url) => {
        fetchUrls.push(url);
        if (fetchMode === 'throw') throw new Error('network down');
        if (fetchMode === 'not-ok') return { ok: false, json: async () => null };
        return { ok: true, json: async () => ({ scraperOk: true, seq: fetchUrls.length }) };
      }
    });
    const { app, timers, documentObj, windowObj, calls, journalismContainer } = env;

    // Re-binding clears the previous interval
    {
      const rebindEnv = createBootEnv();
      const firstTimerId = rebindEnv.app._moventisTimer;
      rebindEnv.app.bindEvents();
      assert.ok(rebindEnv.timers.clearedIntervals.includes(firstTimerId), 're-binding clears previous Moventis interval');
    }
    const activeInterval = timers.intervals.get(app._moventisTimer);
    assert.equal(activeInterval.ms, 60000, 'Moventis interval uses 60000ms cadence');

    // Guard 1: non-est scope skips fetch
    documentObj.body.dataset.dadesScope = 'bus';
    await activeInterval.fn();
    assert.equal(fetchUrls.length, 0, 'skips Moventis fetch when scope is not est');

    // Guard 2: document.hidden skips fetch
    documentObj.body.dataset.dadesScope = 'est';
    documentObj.hidden = true;
    await activeInterval.fn();
    assert.equal(fetchUrls.length, 0, 'skips Moventis fetch when document.hidden is true');
    documentObj.hidden = false;

    // Guard 3: _moventisInFlight skips fetch
    app._moventisInFlight = true;
    await activeInterval.fn();
    assert.equal(fetchUrls.length, 0, 'skips Moventis fetch when already in-flight');
    app._moventisInFlight = false;

    // Happy path 1: journalism tab with currentReport + cachedEntry
    const cachedEntry = { moventisData: null };
    app._journalismCache.set('24', cachedEntry);
    app.currentTab = 'journalism';
    app.currentReport = { lines: [] };
    await activeInterval.fn();
    assert.equal(fetchUrls.length, 1, 'fetches Moventis when visible in est scope');
    assert.match(fetchUrls[0], /^\/api\/moventis\?hours=24&includeVehicles=false$/);
    assert.deepEqual(cachedEntry.moventisData, { scraperOk: true, seq: 1 }, 'updates cached moventisData');
    assert.equal(calls.filter(c => c.name === 'renderMovHealth').length, 1, 'calls renderMovHealth');
    assert.equal(calls.filter(c => c.name === 'renderJournalismReport').length, 1, 're-renders journalism report');
    assert.equal(app._moventisInFlight, false, 'resets _moventisInFlight after completion');

    // Happy path 2: journalism tab without currentReport -> renderMoventisScope
    app.currentReport = null;
    await activeInterval.fn();
    const movScopeCalls = calls.filter(c => c.name === 'renderMoventisScope');
    assert.equal(movScopeCalls.length, 1, 'calls renderMoventisScope when currentReport is null');
    assert.equal(movScopeCalls[0].args[0], journalismContainer, 'passes journalism-content-container');

    // Happy path 3: non-journalism tab clears _renderedJournalism if key matches
    app.currentTab = 'incidents';
    app._renderedJournalism = { key: '24' };
    await activeInterval.fn();
    assert.equal(app._renderedJournalism, null, 'invalidates matching _renderedJournalism on non-journalism tab');

    // Error / non-ok response resets _moventisInFlight cleanly
    fetchMode = 'not-ok';
    await activeInterval.fn();
    assert.equal(app._moventisInFlight, false, 'resets _moventisInFlight on non-ok response');
    fetchMode = 'throw';
    await activeInterval.fn();
    assert.equal(app._moventisInFlight, false, 'resets _moventisInFlight on rejected fetch');

    // pagehide cleanup aborts request and clears both timers
    let aborted = 0;
    app._moventisReq = { cancel() { aborted++; } };
    const timerBeforeHide = app._moventisTimer;
    app._incidentRetryTimer = timers.setTimeout(() => {}, 5000);
    const retryBeforeHide = app._incidentRetryTimer;
    windowObj.dispatchEvent({ type: 'pagehide' });
    assert.equal(aborted, 1, 'pagehide aborts _moventisReq');
    assert.equal(app._moventisTimer, null, 'pagehide nulls _moventisTimer');
    assert.ok(timers.clearedIntervals.includes(timerBeforeHide), 'pagehide clears Moventis interval');
    assert.equal(app._incidentRetryTimer, null, 'pagehide nulls _incidentRetryTimer');
    assert.ok(timers.clearedTimeouts.includes(retryBeforeHide), 'pagehide clears incident retry timeout');

    ok('Moventis interval guards, refresh branches, and pagehide cleanup work');
  }

  // ── 3. Toolbar controls: refresh, view tabs, timeframe, line pills, search
  {
    const env = createBootEnv();
    const {
      app, calls, timers, refreshBtn, lineFilterDock, searchInput,
      viewTabOverview, viewTabIncidents, viewTabFallback, tf168
    } = env;

    // Refresh button
    const refEv = clickEvent(refreshBtn);
    refreshBtn.dispatchEvent(refEv);
    assert.equal(refEv.prevented, true);
    assert.ok(calls.some(c => c.name === '_clearReportCaches'), 'refresh clears caches');
    assert.ok(calls.some(c => c.name === 'loadActiveTab' && c.args[0] === true), 'refresh reloads active tab with force=true');
    assert.ok(calls.some(c => c.name === 'fetchDataHealth'), 'refresh fetches data health');

    // View tabs (data-view, data-tab, fallback 'overview')
    calls.length = 0;
    viewTabOverview.dispatchEvent(clickEvent(viewTabOverview));
    viewTabIncidents.dispatchEvent(clickEvent(viewTabIncidents));
    viewTabFallback.dispatchEvent(clickEvent(viewTabFallback));
    assert.deepEqual(
      calls.filter(c => c.name === 'setView').map(c => c.args[0]),
      ['overview', 'incidents', 'overview'],
      'view tabs resolve data-view, data-tab, and default overview'
    );

    // Timeframe pills (switches back from non-journalism tab)
    calls.length = 0;
    app.currentTab = 'incidents';
    app.currentView = 'incidents';
    tf168.dispatchEvent(clickEvent(tf168));
    assert.equal(app.currentHours, 168, 'timeframe pill updates currentHours');
    assert.equal(app.currentTab, 'journalism', 'timeframe pill restores journalism tab');
    assert.equal(app.currentView, 'overview', 'timeframe pill restores overview view');
    assert.ok(calls.some(c => c.name === 'syncToolbarUi'), 'syncs toolbar UI');
    assert.ok(calls.some(c => c.name === 'updateUrl'), 'updates URL');
    assert.ok(calls.some(c => c.name === 'loadJournalismReport' && c.args[0] === 168), 'loads journalism report');

    // Line filter pills (ignores click outside [data-line-code], handles pill click)
    calls.length = 0;
    const unrelated = makeNode({ parent: lineFilterDock });
    lineFilterDock.dispatchEvent(clickEvent(unrelated));
    assert.equal(calls.length, 0, 'ignores click without [data-line-code]');

    const pillL3 = makeNode({ tag: 'button', attrs: { 'data-line-code': 'L3' }, parent: lineFilterDock });
    lineFilterDock.dispatchEvent(clickEvent(pillL3));
    assert.equal(app.lineCode, 'L3', 'sets lineCode from pill');
    assert.ok(calls.some(c => c.name === 'updateUrl'));
    assert.ok(calls.some(c => c.name === 'renderLineFilter'));
    assert.ok(calls.some(c => c.name === 'renderJournalismReport'));

    // 200ms debounced search input
    calls.length = 0;
    searchInput.dispatchEvent({ type: 'input', target: { value: 'Pla' } });
    const firstDebounceId = app._searchDebounce;
    assert.equal(timers.timeouts.get(firstDebounceId).ms, 200, 'schedules 200ms debounce timer');
    searchInput.dispatchEvent({ type: 'input', target: { value: 'Plaça' } });
    assert.ok(timers.clearedTimeouts.includes(firstDebounceId), 'cancels previous debounce timer on rapid typing');
    assert.equal(app.filterText, 'Plaça', 'updates filterText immediately');
    assert.equal(calls.length, 0, 'does not re-render before debounce fires');

    timers.runAllTimeouts();
    assert.ok(calls.some(c => c.name === 'updateUrl'), 'debounce callback calls updateUrl');
    assert.ok(calls.some(c => c.name === 'renderJournalismReport'), 'debounce callback re-renders journalism report');

    ok('toolbar refresh, view tabs, timeframe pills, line filter pills, and 200ms debounced search work');
  }

  // ── 4. Delegated mainContainer click handlers ─────────────────────────
  {
    const env = createBootEnv();
    const { app, calls, mainContainer, scrollCalls, dispatchedDocEvents, locationObj, windowObj } = env;

    // 4a. data-jump-scope (from signal view -> switches to overview, dispatches arribo:set-scope, scrolls)
    app.currentView = 'signal';
    const jumpEl = makeNode({ tag: 'button', attrs: { 'data-jump-scope': 'rodalies' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(jumpEl));
    assert.ok(calls.some(c => c.name === 'setView' && c.args[0] === 'overview'), 'leaves signal view before scope jump');
    assert.ok(dispatchedDocEvents.some(e => e.type === 'arribo:set-scope' && e.detail?.scope === 'rodalies'), 'dispatches arribo:set-scope');
    assert.equal(scrollCalls[0]?.top, 0, 'scrolls to top on scope jump');
    assert.equal(scrollCalls[0]?.behavior, 'smooth', 'scrolls smoothly on scope jump');

    // 4b. data-lines-limit
    calls.length = 0;
    const linesBtn = makeNode({ tag: 'button', attrs: { 'data-lines-limit': '40' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(linesBtn));
    assert.equal(app.linesLimit, 40);
    assert.ok(calls.some(c => c.name === 'renderJournalismReport'));

    // 4c. data-ranking-tier (valid & invalid)
    calls.length = 0;
    const tierAll = makeNode({ tag: 'button', attrs: { 'data-ranking-tier': 'all' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(tierAll));
    assert.equal(app.rankingTierFilter, 'all');
    assert.equal(calls.filter(c => c.name === 'renderJournalismReport').length, 1);

    const tierInvalid = makeNode({ tag: 'button', attrs: { 'data-ranking-tier': 'bogus' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(tierInvalid));
    assert.equal(app.rankingTierFilter, 'all', 'ignores invalid ranking tier');

    // 4d. data-toggle-min-visits
    calls.length = 0;
    const minVisOff = makeNode({ tag: 'button', attrs: { 'data-toggle-min-visits': '0' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(minVisOff));
    assert.equal(app.minVisitsOnly, false);
    assert.equal(calls.filter(c => c.name === 'renderJournalismReport').length, 1);

    // 4e. button[data-sort-table][data-sort-key]
    calls.length = 0;
    const sortBtn = makeNode({
      tag: 'button',
      attrs: { 'data-sort-table': 'worstStops', 'data-sort-key': 'maxDelay' },
      parent: mainContainer
    });
    mainContainer.dispatchEvent(clickEvent(sortBtn));
    assert.deepEqual(calls.find(c => c.name === 'handleJournalismSort')?.args, ['worstStops', 'maxDelay']);

    // 4f. data-worst-limit
    calls.length = 0;
    const worstBtn = makeNode({ tag: 'button', attrs: { 'data-worst-limit': '25' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(worstBtn));
    assert.deepEqual(calls.find(c => c.name === 'setWorstStopsLimit')?.args, [25]);

    // 4g. data-toggle-stop-mode
    calls.length = 0;
    const stopModeAll = makeNode({ tag: 'button', attrs: { 'data-toggle-stop-mode': 'all' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(stopModeAll));
    assert.equal(app.stopFilterMode, 'all');
    assert.ok(calls.some(c => c.name === 'updateUrl'));
    assert.ok(calls.some(c => c.name === 'renderJournalismReport'));

    // 4h. Incident pills & tabs
    calls.length = 0;
    const incHours = makeNode({ tag: 'button', dataset: { incidentHours: '48' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(incHours));
    assert.deepEqual(calls.find(c => c.name === 'openDelayIncidentsView')?.args, ['all', 48, 'top']);

    calls.length = 0;
    const incLine = makeNode({ tag: 'button', dataset: { incidentLine: 'L2' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(incLine));
    assert.deepEqual(calls.find(c => c.name === 'openDelayIncidentsView')?.args, ['L2', 168, 'top']);

    // Incident tab without lastIncidentData -> openDelayIncidentsView
    calls.length = 0;
    app.lastIncidentData = null;
    const incTabTrips = makeNode({ tag: 'button', dataset: { incidentTab: 'trips' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(incTabTrips));
    assert.equal(app._currentIncidentMode, 'trips');
    assert.deepEqual(calls.find(c => c.name === 'openDelayIncidentsView')?.args, ['all', 168, 'trips']);

    // Incident tab with lastIncidentData -> renderDelayIncidentsView
    calls.length = 0;
    app.lastIncidentData = { rows: [] };
    const incTabInv = makeNode({ tag: 'button', dataset: { incidentTab: 'investigation' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(incTabInv));
    assert.equal(app._currentIncidentMode, 'investigation');
    assert.equal(calls.filter(c => c.name === 'renderDelayIncidentsView').length, 1);

    // 4i. data-locate-stop (Mataró bus lines get #l<digits>, rail/interurban lines omit #l)
    const locateWithId = makeNode({
      tag: 'button',
      dataset: { locateStop: 'Plaça Sud', locateStopId: 'S-42', locateLine: 'L3' },
      parent: mainContainer
    });
    mainContainer.dispatchEvent(clickEvent(locateWithId));
    assert.equal(locationObj.href, '/?line=L3&stop=S-42#l3');

    const locateFallback = makeNode({
      tag: 'button',
      dataset: { locateStop: 'Estació Nord', locateLine: 'L1' },
      parent: mainContainer
    });
    mainContainer.dispatchEvent(clickEvent(locateFallback));
    assert.equal(locationObj.href, '/?line=L1&stop=Estaci%C3%B3%20Nord#l1');

    for (const [lineCode, stopVal, expectedHref] of [
      ['R1', 'Mataró', '/?line=R1&stop=Matar%C3%B3'],
      ['renfe_rodalies:R1', '79600', '/?line=renfe_rodalies%3AR1&stop=79600'],
      ['C10', 'Estació', '/?line=C10&stop=Estaci%C3%B3'],
      ['S1', 'Pl. Catalunya', '/?line=S1&stop=Pl.%20Catalunya']
    ]) {
      const btn = makeNode({
        tag: 'button',
        dataset: { locateStop: stopVal, locateLine: lineCode },
        parent: mainContainer
      });
      mainContainer.dispatchEvent(clickEvent(btn));
      assert.equal(locationObj.href, expectedHref, `non-Mataró line ${lineCode} omits #l hash`);
    }

    // 4i2. Scope notice buttons ([data-scope-return-bus] and [data-scope-notice-dismiss])
    const prevDispatched = dispatchedDocEvents.length;
    const returnBusBtn = makeNode({ tag: 'button', attrs: { 'data-scope-return-bus': '' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(returnBusBtn));
    assert.equal(dispatchedDocEvents.length, prevDispatched + 1, 'return-to-bus dispatches arribo:set-scope');
    assert.equal(dispatchedDocEvents[prevDispatched].type, 'arribo:set-scope');
    assert.equal(dispatchedDocEvents[prevDispatched].detail?.scope, 'mataro');

    let clearedNotice = 0;
    app._clearScopeNotice = () => { clearedNotice++; };
    const dismissNoticeBtn = makeNode({ tag: 'button', attrs: { 'data-scope-notice-dismiss': '' }, parent: mainContainer });
    mainContainer.dispatchEvent(clickEvent(dismissNoticeBtn));
    assert.equal(clearedNotice, 1, 'dismiss button calls _clearScopeNotice');

    // 4j. data-investigate-stop
    calls.length = 0;
    const invBtn = makeNode({
      tag: 'button',
      dataset: { investigateLine: 'L8', investigateStop: 'Carrer Est', investigateAt: '1760530000000', investigateVehicle: 'BUS-77' },
      parent: mainContainer
    });
    mainContainer.dispatchEvent(clickEvent(invBtn));
    assert.deepEqual(calls.find(c => c.name === 'openIncidentDrilldown')?.args, ['L8', 'Carrer Est', 1760530000000, 'BUS-77']);

    calls.length = 0;
    const invNoAt = makeNode({
      tag: 'button',
      dataset: { investigateLine: 'L1', investigateStop: 'Plaça Sud' },
      parent: mainContainer
    });
    mainContainer.dispatchEvent(clickEvent(invNoAt));
    assert.deepEqual(calls.find(c => c.name === 'openIncidentDrilldown')?.args, ['L1', 'Plaça Sud', undefined, '']);

    // 4k. Clipboard copy buttons
    calls.length = 0;
    mainContainer.dispatchEvent(clickEvent(makeNode({ id: 'btn-copy-anomalies-report', tag: 'button', parent: mainContainer })));
    mainContainer.dispatchEvent(clickEvent(makeNode({ id: 'btn-copy-edge-cases', tag: 'button', parent: mainContainer })));
    mainContainer.dispatchEvent(clickEvent(makeNode({ id: 'btn-copy-investigation-report', tag: 'button', parent: mainContainer })));
    assert.deepEqual(
      calls.map(c => c.name),
      ['copyAnomaliesReport', 'copyEdgeCases', 'copyInvestigationReport']
    );

    // 4l. Heatmap controls: expand column (shared helper + fallback), cell, row, col
    const heatmapTable = makeNode({ id: 'heatmap-1', tag: 'table', classes: ['stop-heatmap'], parent: mainContainer });
    const expandBtn = makeNode({ tag: 'button', classes: ['stop-heat-col-expand'], parent: heatmapTable });
    // With __ArriboShared.syncDisclosureButton
    mainContainer.dispatchEvent(clickEvent(expandBtn));
    assert.equal(heatmapTable.classList.contains('is-col-expanded'), true, 'toggles is-col-expanded');
    assert.equal(expandBtn.getAttribute('aria-expanded'), 'true', 'syncDisclosureButton sets aria-expanded');
    assert.equal(expandBtn.getAttribute('aria-controls'), 'heatmap-1', 'syncDisclosureButton sets aria-controls');

    // Fallback when __ArriboShared.syncDisclosureButton is absent
    const savedShared = windowObj.__ArriboShared;
    windowObj.__ArriboShared = null;
    mainContainer.dispatchEvent(clickEvent(expandBtn));
    assert.equal(heatmapTable.classList.contains('is-col-expanded'), false, 'collapses is-col-expanded');
    assert.equal(expandBtn.getAttribute('aria-expanded'), 'false', 'fallback sets aria-expanded=false');
    assert.equal(expandBtn.getAttribute('aria-label'), app.t('dades.heatColExpand'), 'fallback sets expand aria-label');
    windowObj.__ArriboShared = savedShared;

    calls.length = 0;
    const cellBtn = makeNode({ tag: 'button', classes: ['stop-heat-cell-btn'], dataset: { stopIdx: '4', hour: '17' }, parent: heatmapTable });
    const rowBtn = makeNode({ tag: 'button', classes: ['stop-heat-row-btn'], dataset: { stopIdx: '2' }, parent: heatmapTable });
    const colBtn = makeNode({ tag: 'button', classes: ['stop-heat-col-btn'], dataset: { hour: '8' }, parent: heatmapTable });
    mainContainer.dispatchEvent(clickEvent(cellBtn));
    mainContainer.dispatchEvent(clickEvent(rowBtn));
    mainContainer.dispatchEvent(clickEvent(colBtn));
    assert.deepEqual(calls[0], { name: 'openStopHourlyDrilldown', args: [4, 17] });
    assert.deepEqual(calls[1], { name: 'openStopHourlyDrilldown', args: [2, null] });
    assert.deepEqual(calls[2], { name: 'openHourSummaryDrilldown', args: [8] });

    // 4m. #btn-close-incident-drilldown
    calls.length = 0;
    mainContainer.dispatchEvent(clickEvent(makeNode({ id: 'btn-close-incident-drilldown', tag: 'button', parent: mainContainer })));
    assert.equal(calls.filter(c => c.name === 'closeIncidentDrilldown').length, 1);

    ok('all delegated mainContainer click handlers dispatch expected state transitions');
  }

  // ── 5. Drilldown modal backdrop delegated clicks ──────────────────────
  {
    const env = createBootEnv();
    const { app, calls, drilldownBackdrop } = env;

    // Backdrop self-click closes modal
    drilldownBackdrop.dispatchEvent(clickEvent(drilldownBackdrop));
    assert.equal(calls.filter(c => c.name === 'closeStopHourlyDrilldown').length, 1);

    // Close button closes modal
    calls.length = 0;
    const closeBtn = makeNode({ id: 'stop-drilldown-close-btn', tag: 'button', parent: drilldownBackdrop });
    drilldownBackdrop.dispatchEvent(clickEvent(closeBtn));
    assert.equal(calls.filter(c => c.name === 'closeStopHourlyDrilldown').length, 1);

    // Select hour button when _activeDrilldownStopIdx is set vs unset
    calls.length = 0;
    const hourBtn = makeNode({ tag: 'button', dataset: { selectDrilldownHour: '19' }, parent: drilldownBackdrop });
    app._activeDrilldownStopIdx = null;
    drilldownBackdrop.dispatchEvent(clickEvent(hourBtn));
    assert.equal(calls.length, 0, 'skips hour switch when _activeDrilldownStopIdx is null');

    app._activeDrilldownStopIdx = 3;
    drilldownBackdrop.dispatchEvent(clickEvent(hourBtn));
    assert.deepEqual(calls[0], { name: 'openStopHourlyDrilldown', args: [3, 19] });

    // Switch stop button
    calls.length = 0;
    const switchBtn = makeNode({ tag: 'button', dataset: { switchStopIdx: '6', switchHour: '14' }, parent: drilldownBackdrop });
    drilldownBackdrop.dispatchEvent(clickEvent(switchBtn));
    assert.deepEqual(calls[0], { name: 'openStopHourlyDrilldown', args: [6, 14] });

    ok('drilldown modal backdrop delegated clicks work');
  }

  // ── 6. Delegated change handlers & keyboard handlers ──────────────────
  {
    const env = createBootEnv();
    const { app, calls, mainContainer, documentObj, incPanel } = env;

    // #observatori-group-by-line
    mainContainer.dispatchEvent({ type: 'change', target: { id: 'observatori-group-by-line', checked: true } });
    assert.equal(app.groupByLine, true);
    assert.ok(calls.some(c => c.name === 'updateUrl'));
    assert.ok(calls.some(c => c.name === 'renderJournalismReport'));

    // #dades-hourly-op-select (explicit value + empty fallback to 'mataro')
    calls.length = 0;
    mainContainer.dispatchEvent({ type: 'change', target: { id: 'dades-hourly-op-select', value: 'rodalies' } });
    assert.equal(app.hourlyOp, 'rodalies');
    assert.equal(calls.filter(c => c.name === 'renderJournalismReport').length, 1);

    mainContainer.dispatchEvent({ type: 'change', target: { id: 'dades-hourly-op-select', value: '' } });
    assert.equal(app.hourlyOp, 'mataro', 'empty hourly operator falls back to mataro');

    // document Escape keydown: ignored when panel hidden, closes when visible
    calls.length = 0;
    incPanel.style.display = 'none';
    documentObj.dispatchEvent({ type: 'keydown', key: 'Escape' });
    assert.equal(calls.length, 0, 'Escape does not close when incident panel is hidden');

    incPanel.style.display = 'block';
    documentObj.dispatchEvent({ type: 'keydown', key: 'Enter' });
    assert.equal(calls.length, 0, 'non-Escape key does not close incident panel');

    documentObj.dispatchEvent({ type: 'keydown', key: 'Escape' });
    assert.equal(calls.filter(c => c.name === 'closeIncidentDrilldown').length, 1, 'Escape closes visible incident panel');

    // mainContainer tablist keydown delegation
    calls.length = 0;
    for (const key of ['ArrowLeft', 'ArrowRight', 'Home', 'End', 'Enter', 'Tab']) {
      mainContainer.dispatchEvent({ type: 'keydown', key });
    }
    assert.deepEqual(
      calls.filter(c => c.name === '_handleTablistKeydown').map(c => c.args[0].key),
      ['ArrowLeft', 'ArrowRight', 'Home', 'End'],
      'delegates only ArrowLeft, ArrowRight, Home, and End to _handleTablistKeydown'
    );

    ok('delegated change handlers, Escape dismissal, and tablist keydown delegation work');
  }

  console.log('\n🎉 ALL OBSERVATORI BOOT EVENTS TESTS PASSED');
}

runTests().catch(err => {
  console.error('\n❌ OBSERVATORI BOOT EVENTS TESTS FAILED:', err);
  process.exit(1);
});
