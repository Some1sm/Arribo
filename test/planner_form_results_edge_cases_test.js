'use strict';

/**
 * test/planner_form_results_edge_cases_test.js
 *
 * Offline vm.runInContext tests for:
 *  - public/js/screens/planner/planner-form.js
 *    (selectItem street/stop/directionless-stop cleanup, combobox onOpen/onClose,
 *     focus peek-to-split expansion, handleViewportShift desktop/mobile bounds,
 *     clearPickMarkers)
 *  - public/js/screens/planner/planner-results.js
 *    (renderItineraries walk rows, transfer walk, service notices,
 *     selectItinerary active card highlight, aria-pressed, mobile sheet & polling)
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createMockElement(tag, id = '') {
  const attrs = new Map();
  const listeners = new Map();
  const classes = new Set();
  const el = {
    tagName: String(tag).toUpperCase(),
    id,
    className: '',
    textContent: '',
    innerHTML: '',
    value: '',
    hidden: false,
    style: {},
    dataset: {},
    _rect: { top: 100, bottom: 140, left: 0, right: 300, width: 300, height: 40 },
    _closestMap: new Map(),
    _queryMap: new Map(),
    classList: {
      add(...cs) { cs.forEach((c) => classes.add(c)); },
      remove(...cs) { cs.forEach((c) => classes.delete(c)); },
      toggle(c, force) {
        const next = force === undefined ? !classes.has(c) : Boolean(force);
        if (next) classes.add(c);
        else classes.delete(c);
        return next;
      },
      contains(c) { return classes.has(c); }
    },
    setAttribute(k, v) { attrs.set(String(k), String(v)); },
    getAttribute(k) { return attrs.has(String(k)) ? attrs.get(String(k)) : null; },
    addEventListener(ev, fn) {
      if (!listeners.has(ev)) listeners.set(ev, []);
      listeners.get(ev).push(fn);
    },
    dispatchEvent(ev) {
      const name = typeof ev === 'string' ? ev : ev.type;
      const payload = typeof ev === 'string' ? { type: name, target: el } : ev;
      for (const fn of listeners.get(name) || []) fn(payload);
    },
    getBoundingClientRect() { return this._rect; },
    closest(sel) { return this._closestMap.get(sel) || null; },
    querySelector(sel) { return this._queryMap.get(sel) || null; }
  };
  return el;
}

function createPlannerHarness({ innerWidth = 1280, offline = false } = {}) {
  const byId = new Map();
  const queryAllMap = new Map();
  const winListeners = new Map();
  const vvListeners = new Map();
  const comboboxCalls = [];
  let comboboxOpen = false;
  let comboboxClosedArgs = [];

  const searchBox = createMockElement('div', 'plan-search-box');
  searchBox._rect = { top: 50, bottom: 300, left: 0, right: 360, width: 360, height: 250 };
  byId.set('plan-search-box', searchBox);

  const originInput = createMockElement('input', 'page-planner-origin');
  const destInput = createMockElement('input', 'page-planner-dest');
  const resultsEl = createMockElement('div', 'page-planner-results');
  byId.set('page-planner-origin', originInput);
  byId.set('page-planner-dest', destInput);
  byId.set('page-planner-results', resultsEl);

  const documentObj = {
    hidden: false,
    getElementById(id) { return byId.get(id) || null; },
    querySelector() { return null; },
    querySelectorAll(sel) { return queryAllMap.get(sel) || []; },
    addEventListener() {}
  };

  const visualViewport = {
    addEventListener(ev, fn) {
      if (!vvListeners.has(ev)) vvListeners.set(ev, []);
      vvListeners.get(ev).push(fn);
    },
    dispatch(ev) {
      for (const fn of vvListeners.get(ev) || []) fn({ type: ev });
    }
  };

  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    Boolean,
    RegExp,
    Map,
    Set,
    JSON,
    Promise,
    setTimeout,
    clearTimeout,
    AbortController,
    DOMException,
    innerWidth,
    visualViewport,
    document: documentObj,
    navigator: { onLine: !offline },
    addEventListener(ev, fn) {
      if (!winListeners.has(ev)) winListeners.set(ev, []);
      winListeners.get(ev).push(fn);
    },
    dispatchWindow(ev) {
      for (const fn of winListeners.get(ev) || []) fn({ type: ev });
    },
    TransitUtils: {
      esc(s) {
        return String(s ?? '')
          .replace(/&/g, '&amp;')
          .replace(/</g, '&lt;')
          .replace(/>/g, '&gt;')
          .replace(/"/g, '&quot;');
      },
      escapeHtml(s) { return this.esc(s); },
      safeCssColor(c) { return c || '#009485'; },
      attachCombobox(opts) {
        comboboxCalls.push(opts);
        return {
          open() { comboboxOpen = true; opts.onOpen?.(); },
          close(arg) { comboboxOpen = false; comboboxClosedArgs.push(arg); opts.onClose?.(); },
          isOpen() { return comboboxOpen; },
          _opts: opts
        };
      }
    },
    ArriboI18n: {
      lang: 'ca',
      t(key, params) {
        if (!params) return `[${key}]`;
        const pairs = Object.entries(params).map(([k, v]) => `${k}=${v}`).join(',');
        return `[${key}:${pairs}]`;
      }
    }
  };

  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.loadPlanner(ctx);

  const app = Object.create(ctx.PlannerPageApp.prototype);
  app.currentSheetState = 'peek';
  app.sheetStateHistory = [];
  app.positionCalls = [];
  app.resetCalls = [];
  app.renderedItineraries = [];
  app.resetPollingCalls = 0;
  app.startPollingCalls = 0;
  app.activeItineraryIndex = 0;
  app.currentItineraries = [];
  app.lastSearchUrl = '/api/plan?from=1&to=2';
  app._pollInFlight = false;
  app.timeMode = 'now';
  app.mapPickMarkers = { origin: null, dest: null };
  app.mapController = {
    map: {
      removed: [],
      removeLayer(layer) { this.removed.push(layer); }
    },
    renderItinerary(it) { app.renderedItineraries.push(it); }
  };
  app.setSheetState = (state) => {
    app.currentSheetState = state;
    app.sheetStateHistory.push(state);
  };
  app.positionAutocompleteDropdown = (inp, dd) => {
    app.positionCalls.push({ inp, dd });
  };
  app.resetAutocompleteDropdown = (dd) => {
    app.resetCalls.push(dd);
  };
  app.resetPollingState = () => { app.resetPollingCalls += 1; };
  app.startPolling = () => { app.startPollingCalls += 1; };

  return {
    ctx,
    sandbox,
    app,
    byId,
    queryAllMap,
    searchBox,
    originInput,
    destInput,
    resultsEl,
    visualViewport,
    comboboxCalls,
    getComboboxClosedArgs: () => comboboxClosedArgs,
    setComboboxOpen(v) { comboboxOpen = Boolean(v); }
  };
}

function testSelectItemAndDirectionCleanup() {
  const h = createPlannerHarness();
  const input = createMockElement('input', 'page-planner-origin');
  const dropdown = createMockElement('div', 'origin-dropdown');
  h.app.setupAutocomplete(input, dropdown);

  assert.equal(h.comboboxCalls.length, 1);
  const { onSelect, onOpen, onClose } = h.comboboxCalls[0];

  // Guard: null or missing stopName is a no-op
  input.value = 'unchanged';
  onSelect(null);
  onSelect({ dataset: {} });
  assert.equal(input.value, 'unchanged');

  // Stop with direction and coordinates
  onSelect({
    dataset: {
      stopName: 'Plaça de les Tereses',
      stopId: '101',
      direction: 'Centre',
      lat: '41.5401',
      lon: '2.4442'
    }
  });
  assert.equal(input.value, 'Plaça de les Tereses (Centre)');
  assert.equal(input.dataset.stopId, '101');
  assert.equal(input.dataset.direction, 'Centre');
  assert.equal(input.dataset.lat, '41.5401');
  assert.equal(input.dataset.lon, '2.4442');

  // Stop WITHOUT direction and WITHOUT coords must clear stale direction, lat, and lon
  onSelect({
    dataset: {
      stopName: 'Estació Rodalies',
      stopId: '202'
    }
  });
  assert.equal(input.value, 'Estació Rodalies');
  assert.equal(input.dataset.stopId, '202');
  assert.equal('direction' in input.dataset, false, 'stale dataset.direction must be deleted');
  assert.equal('lat' in input.dataset, false, 'stale dataset.lat must be deleted');
  assert.equal('lon' in input.dataset, false, 'stale dataset.lon must be deleted');

  // Street item sets nearestId as stopId and clears direction
  input.dataset.direction = 'OldDir';
  onSelect({
    dataset: {
      type: 'street',
      stopName: 'Carrer Major, 12',
      nearestId: '303',
      lat: '41.5410',
      lon: '2.4450'
    }
  });
  assert.equal(input.value, 'Carrer Major, 12');
  assert.equal(input.dataset.stopId, '303');
  assert.equal(input.dataset.lat, '41.5410');
  assert.equal(input.dataset.lon, '2.4450');
  assert.equal('direction' in input.dataset, false);

  // Combobox onOpen / onClose hooks
  onOpen();
  onClose();
  assert.equal(h.app.positionCalls.length, 1);
  assert.equal(h.app.positionCalls[0].inp, input);
  assert.equal(h.app.positionCalls[0].dd, dropdown);
  assert.equal(h.app.resetCalls.length, 1);
  assert.equal(h.app.resetCalls[0], dropdown);

  ok('selectItem handles streets, stops, stale direction/coord cleanup, and combobox hooks');
}

function testFocusAndViewportShift() {
  const h = createPlannerHarness({ innerWidth: 375 });
  const input = createMockElement('input', 'page-planner-origin');
  const wrapper = createMockElement('div');
  wrapper._rect = { top: 100, bottom: 140, left: 0, right: 300, width: 300, height: 40 };
  input._closestMap.set('.planner-input-wrapper', wrapper);
  const dropdown = createMockElement('div', 'origin-dropdown');

  h.app.currentSheetState = 'peek';
  h.app.setupAutocomplete(input, dropdown);

  // Focus expands peek -> split on mobile and repositions when dropdown is open
  h.setComboboxOpen(true);
  input.dispatchEvent('focus');
  assert.equal(h.app.currentSheetState, 'split');
  assert.equal(h.app.positionCalls.length, 1);

  // Viewport shift when dropdown is closed -> no-op
  h.setComboboxOpen(false);
  h.searchBox.dispatchEvent('scroll');
  assert.equal(h.app.positionCalls.length, 1);
  assert.equal(h.app.resetCalls.length, 0);

  // Mobile in-bounds scroll -> repositions dropdown
  h.setComboboxOpen(true);
  h.searchBox.dispatchEvent('scroll');
  assert.equal(h.app.positionCalls.length, 2);

  // Mobile visualViewport resize while in-bounds -> repositions dropdown
  h.visualViewport.dispatch('resize');
  assert.equal(h.app.positionCalls.length, 3);

  // Mobile anchor scrolled above searchBox top -> closes dropdown
  wrapper._rect = { top: 0, bottom: 40, left: 0, right: 300, width: 300, height: 40 };
  h.searchBox.dispatchEvent('scroll');
  assert.equal(h.getComboboxClosedArgs().length, 1);
  assert.equal(h.getComboboxClosedArgs()[0].clearStatus, false);

  // Mobile anchor scrolled below searchBox bottom -> closes dropdown
  h.setComboboxOpen(true);
  wrapper._rect = { top: 320, bottom: 360, left: 0, right: 300, width: 300, height: 40 };
  h.visualViewport.dispatch('scroll');
  assert.equal(h.getComboboxClosedArgs().length, 2);

  // Desktop (> 768) resize -> resets dropdown positioning without closing
  h.sandbox.innerWidth = 1200;
  h.setComboboxOpen(true);
  const resetBefore = h.app.resetCalls.length;
  h.sandbox.dispatchWindow('resize');
  assert.equal(h.app.resetCalls.length, resetBefore + 1);

  ok('focus and handleViewportShift enforce desktop reset and mobile scroll bounds');
}

function testClearPickMarkers() {
  const h = createPlannerHarness();
  const originMarker = { id: 'm-origin' };
  const destMarker = { id: 'm-dest' };
  h.app.mapPickMarkers = { origin: originMarker, dest: destMarker };

  h.app.clearPickMarkers();
  assert.deepStrictEqual(h.app.mapController.map.removed, [originMarker, destMarker]);
  assert.equal(h.app.mapPickMarkers.origin, null);
  assert.equal(h.app.mapPickMarkers.dest, null);

  // Tolerates throwing removeLayer and missing map
  h.app.mapPickMarkers = { origin: { id: 'm-err' }, dest: null };
  h.app.mapController.map.removeLayer = () => { throw new Error('layer gone'); };
  h.app.clearPickMarkers();
  assert.equal(h.app.mapPickMarkers.origin, null);

  h.app.mapController = null;
  h.app.mapPickMarkers = { origin: { id: 'm-still' }, dest: null };
  h.app.clearPickMarkers();
  assert.ok(h.app.mapPickMarkers.origin, 'no-op when map is unavailable');

  ok('clearPickMarkers removes origin/dest markers safely and handles missing map');
}

function testRenderItinerariesWalksAndNotices() {
  const h = createPlannerHarness();
  h.originInput.value = 'Origen Fallback';
  h.destInput.value = 'Destí Fallback';

  const itinerary = {
    type: 'transfer',
    totalDurationMins: 28,
    walkingMinutes: 7,
    waitMinutes: 4,
    rideMinutes: 17,
    arrivalAt: '2026-12-21T09:30:00Z',
    timingSource: 'heuristic',
    transitDistanceKm: 4.2,
    walkToFirstStop: {
      fromName: '12345', // numeric name triggers fallback to originVal
      distanceMeters: 220,
      walkingMinutes: 3,
      approximate: true
    },
    transferWalk: {
      distanceMeters: 140,
      walkingMinutes: 2,
      approximate: false
    },
    walkFromLastStop: {
      toName: 'Hospital de Mataró',
      distanceMeters: 180,
      walkingMinutes: 2,
      approximate: false
    },
    legs: [
      {
        lineCode: 'L1',
        lineColor: '#e11d48',
        destination: 'Circular',
        departureTime: '09:05',
        isRealTime: true,
        nextDepartureMins: 4,
        stopsCount: 1,
        travelTimeMins: 6,
        fromStop: { name: 'Parada A' },
        toStop: { name: 'Intercanviador' }
      },
      {
        lineCode: 'L3',
        lineColor: '#2563eb',
        destination: 'Rocafonda',
        departureTime: '09:15',
        isRealTime: false,
        stopsCount: 5,
        travelTimeMins: 11,
        fromStop: { name: 'Intercanviador Nord' },
        toStop: { name: 'Parada Hospital' }
      }
    ],
    notices: [
      { title: 'Desviament obres <L1>', url: 'https://example.org/notice/1' },
      { title: 'Avís sense URL' }
    ]
  };

  h.app.renderItineraries([itinerary], null, null);
  const html = h.resultsEl.innerHTML;

  assert.ok(html.includes('planner-walk-row--start'), 'renders start walk row');
  assert.ok(html.includes('Origen Fallback'), 'uses origin fallback when walkToFirstStop.fromName is numeric');
  assert.ok(html.includes('plan.walkMetaApprox'), 'renders approximate walk meta');
  assert.ok(html.includes('planner-transfer-walk'), 'renders transfer walk between legs');
  assert.ok(html.includes('Intercanviador Nord'), 'renders transfer target stop name');
  assert.ok(html.includes('plan.alightAtOne'), 'uses singular stop wording for 1 stop');
  assert.ok(html.includes('plan.alightAtMany'), 'uses plural stop wording for >1 stops');
  assert.ok(html.includes('plan.legLive'), 'renders live badge for RT leg');
  assert.ok(html.includes('plan.legTimetable'), 'renders timetable badge for scheduled leg');
  assert.ok(html.includes('planner-walk-row--end'), 'renders end walk row');
  assert.ok(html.includes('Hospital de Mataró'), 'renders end walk destination');
  assert.ok(html.includes('planner-itinerary-notices'), 'renders service notices block');
  assert.ok(html.includes('https://example.org/notice/1'), 'renders safe notice URL');
  assert.ok(html.includes('https://mataro.avanzagrupo.com/ca/avisos'), 'falls back to default notices URL');
  assert.ok(html.includes('Desviament obres &lt;L1&gt;'), 'escapes notice title HTML');

  ok('renderItineraries renders start/transfer/end walks and service notices');
}

function testSelectItineraryCardAndSheetTransitions() {
  const h = createPlannerHarness({ innerWidth: 390 });
  const card0 = createMockElement('div');
  const btn0 = createMockElement('button');
  const hint0 = createMockElement('span');
  card0._queryMap.set('.planner-itinerary-select-btn', btn0);
  card0._queryMap.set('.planner-itinerary-status-hint', hint0);

  const card1 = createMockElement('div');
  const btn1 = createMockElement('button');
  const hint1 = createMockElement('span');
  card1._queryMap.set('.planner-itinerary-select-btn', btn1);
  card1._queryMap.set('.planner-itinerary-status-hint', hint1);

  h.queryAllMap.set('.planner-itinerary-card', [card0, card1]);
  h.app.currentItineraries = [{ id: 'it-0' }, { id: 'it-1' }];
  h.app.currentSheetState = 'expanded';

  // Out-of-range index is a no-op
  h.app.selectItinerary(5);
  assert.equal(h.app.activeItineraryIndex, 0);
  assert.equal(h.app.renderedItineraries.length, 0);

  // Select index 1 with repaintMap=true on mobile expanded sheet
  h.app.selectItinerary(1, true);
  assert.equal(h.app.activeItineraryIndex, 1);
  assert.equal(card0.classList.contains('plan-itinerary-active'), false);
  assert.equal(card1.classList.contains('plan-itinerary-active'), true);
  assert.equal(btn0.getAttribute('aria-pressed'), 'false');
  assert.equal(btn1.getAttribute('aria-pressed'), 'true');
  assert.equal(hint0.textContent, '[plan.clickToView]');
  assert.equal(hint1.textContent, '[plan.showingOnMap]');
  assert.equal(h.app.renderedItineraries.length, 1);
  assert.equal(h.app.renderedItineraries[0].id, 'it-1');
  assert.equal(h.app.currentSheetState, 'split', 'mobile expanded sheet collapses to split');
  assert.equal(h.app.resetPollingCalls, 1);
  assert.equal(h.app.startPollingCalls, 1);

  // Select index 0 with repaintMap=false does not repaint map or restart polling
  h.app.selectItinerary(0, false);
  assert.equal(h.app.activeItineraryIndex, 0);
  assert.equal(card0.classList.contains('plan-itinerary-active'), true);
  assert.equal(card1.classList.contains('plan-itinerary-active'), false);
  assert.equal(h.app.renderedItineraries.length, 1);
  assert.equal(h.app.resetPollingCalls, 1);
  assert.equal(h.app.startPollingCalls, 1);

  ok('selectItinerary syncs active card, aria-pressed, map repaint, mobile sheet, and polling');
}

console.log('Running planner-form & planner-results edge-case tests...');
testSelectItemAndDirectionCleanup();
testFocusAndViewportShift();
testClearPickMarkers();
testRenderItinerariesWalksAndNotices();
testSelectItineraryCardAndSheetTransitions();
console.log('All planner-form & planner-results edge-case tests passed.');
