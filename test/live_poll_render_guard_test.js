'use strict';

/**
 * test/live_poll_render_guard_test.js
 *
 * Verifies live-poll performance & DOM write guards across:
 *  - public/js/screens/main/departures.js (cached Intl.DateTimeFormat, guarded
 *    #departures-list-container and #eta-clock-display writes, loading-state
 *    invalidation, rail compatibility)
 *  - public/js/screens/main/telemetry-timeline.js (guarded #telemetry-vehicles-chips writes)
 *  - public/js/screens/main/line-status.js (guarded direction button writes,
 *    deduplicated renderTelemetryCockpit in refreshAllData)
 *  - public/js/screens/main/fleet-realtime.js (guarded bus counter writes)
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing live poll cached time formatter and DOM write guards...');

function createHarness(opts = {}) {
  const elements = new Map();
  const writeCounts = new Map();
  let currentLang = opts.lang || 'ca';

  function makeClassList() {
    const set = new Set();
    return {
      add(c) { set.add(c); },
      remove(c) { set.delete(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (set.has(c)) set.delete(c);
          else set.add(c);
        } else if (force) set.add(c);
        else set.delete(c);
      },
      contains(c) { return set.has(c); }
    };
  }

  function makeEl(id) {
    let html = '';
    const el = {
      id,
      value: '',
      textContent: '',
      href: '',
      title: '',
      hidden: false,
      style: {},
      dataset: {},
      options: [],
      className: '',
      classList: makeClassList(),
      addEventListener() {},
      setAttribute() {},
      getAttribute() { return null; },
      removeAttribute() {},
      querySelector() { return null; },
      querySelectorAll() { return []; }
    };
    Object.defineProperty(el, 'innerHTML', {
      get() { return html; },
      set(val) {
        html = String(val);
        writeCounts.set(id, (writeCounts.get(id) || 0) + 1);
      },
      enumerable: true,
      configurable: true
    });
    return el;
  }

  const documentObj = {
    title: '',
    hidden: false,
    documentElement: { setAttribute() {} },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener() {},
    createElement(tag) { return makeEl(`el-${tag}`); }
  };

  const i18n = {
    get lang() { return currentLang; },
    setLang(next) { currentLang = next; },
    t(k, vars) {
      if (!vars) return `${currentLang}:${k}`;
      const serialized = Object.keys(vars).sort().map((key) => `${key}=${vars[key]}`).join(',');
      return `${currentLang}:${k}[${serialized}]`;
    }
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    Map,
    Set,
    Date,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    RegExp,
    Promise,
    encodeURIComponent,
    localStorage: { getItem() { return null; }, setItem() {} },
    navigator: { language: currentLang },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/', origin: 'http://localhost' },
    document: documentObj,
    window: null,
    ArriboI18n: i18n
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = () => {};
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  function makeApp(overrides = {}) {
    const app = Object.create(sandbox.__TransitApp.prototype);
    app.activeLineId = 'L1';
    app.activeDirection = '0';
    app.targetStopId = 'S1';
    app.targetStopsByLine = { L1_0: 'S1' };
    app.availableLines = [];
    app.lineCache = new Map();
    app.targetEtaCache = new Map();
    app.favoriteStops = [];
    app.activeBuses = [];
    app.isFavoriteStop = () => false;
    app.catalogOperators = () => [];
    app.renderRailPanel = () => {};
    app.renderLineBanner = () => {};
    app.renderDisruptionsBanner = () => {};
    app.populateSelect = () => {};
    app.renderRouteTimeline = () => {};
    app.renderStopsBrowser = () => {};
    app.renderMapDirectionLegend = () => {};
    app.wakeAnimationLoop = () => {};
    app.processPendingSharedFocus = () => {};
    app.checkArrivalAlerts = () => {};
    app.updateHeaderBrand = () => {};
    app.updateCountdownLabel = () => {};
    app.setLineCache = () => {};
    app.setTargetEtaCache = () => {};
    app.mapController = {
      renderStops() {},
      updateBusMarkers() {},
      isBusSelected(b, id) { return String(b.vehicleId || b.tripId) === String(id); },
      highlightBus() {}
    };
    return Object.assign(app, overrides);
  }

  return {
    sandbox,
    i18n,
    makeApp,
    getEl(id) { return documentObj.getElementById(id); },
    writes(id) { return writeCounts.get(id) || 0; },
    resetWrites() { writeCounts.clear(); }
  };
}

// 1. Cached Intl.DateTimeFormat: zero toLocaleTimeString calls & identical HH:MM formatting
{
  const h = createHarness();
  const app = h.makeApp();

  const expectedIso = '2026-12-21T10:05:00.000Z';
  const aimedIso = '2026-12-21T10:00:00.000Z';
  const expectedHHMM = app.formatTimeHHMM(
    new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', hour12: false }).format(new Date(expectedIso))
  );
  const aimedHHMM = app.formatTimeHHMM(
    new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', hour12: false }).format(new Date(aimedIso))
  );

  let toLocaleTimeStringCalls = 0;
  const origToLocaleTimeString = h.sandbox.Date.prototype.toLocaleTimeString;
  h.sandbox.Date.prototype.toLocaleTimeString = function (...args) {
    toLocaleTimeStringCalls += 1;
    return origToLocaleTimeString.apply(this, args);
  };

  try {
    const next = {
      expectedIso,
      aimedIso,
      minutesAway: 5,
      isRealTime: true,
      delayMins: 5,
      delayStatus: 'delayed',
      destination: 'Hospital'
    };

    app.renderEtaDisplay(
      next,
      h.getEl('eta-big-display'),
      h.getEl('eta-clock-display'),
      h.getEl('eta-status-pill'),
      h.getEl('eta-status-text')
    );

    const rowsHtml = app.buildDepartureRowsHtml([next]);
    assert.equal(toLocaleTimeStringCalls, 0, 'renderEtaDisplay and buildDepartureRowsHtml must not call Date.prototype.toLocaleTimeString');
    assert.ok(h.getEl('eta-clock-display').innerHTML.includes(expectedHHMM), 'renderEtaDisplay formats expectedIso to HH:MM');
    assert.ok(h.getEl('eta-clock-display').innerHTML.includes(aimedHHMM), 'renderEtaDisplay formats aimedIso to HH:MM');
    assert.ok(rowsHtml.includes(`<span class="dep-clock">${expectedHHMM}</span>`), 'buildDepartureRowsHtml formats expectedIso to HH:MM');
    assert.ok(rowsHtml.includes(aimedHHMM), 'buildDepartureRowsHtml formats aimedIso to HH:MM');
  } finally {
    h.sandbox.Date.prototype.toLocaleTimeString = origToLocaleTimeString;
  }
  ok('cached Intl.DateTimeFormat formats HH:MM without uncached toLocaleTimeString calls');
}

// 2. Departures & ETA clock guards: unchanged ticks, regulating+isDiff, loading reset, rail bypass, language switch
{
  const h = createHarness();
  const app = h.makeApp();
  const deps = [
    {
      lineId: 'L1',
      expectedIso: '2026-12-21T10:05:00.000Z',
      aimedIso: '2026-12-21T10:00:00.000Z',
      minutesAway: 5,
      delayMins: 5,
      delayStatus: 'delayed',
      isRealTime: true,
      destination: 'Hospital'
    }
  ];

  // Unchanged poll ticks skip #departures-list-container and #eta-clock-display innerHTML writes
  for (let i = 0; i < 5; i++) {
    app.renderEtaDisplay(
      deps[0],
      h.getEl('eta-big-display'),
      h.getEl('eta-clock-display'),
      h.getEl('eta-status-pill'),
      h.getEl('eta-status-text')
    );
    app.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps);
  }
  assert.equal(h.writes('eta-clock-display'), 1, '#eta-clock-display written once across 5 unchanged ticks');
  assert.equal(h.writes('departures-list-container'), 1, '#departures-list-container written once across 5 unchanged ticks');

  // Regulating bus with isDiff writes #eta-clock-display once per change (no double-write thrash)
  const regulatingDep = {
    expectedIso: '2026-12-21T10:12:00.000Z',
    aimedIso: '2026-12-21T10:10:00.000Z',
    departureTime: '10:12',
    minutesAway: 8,
    isRealTime: true,
    delayStatus: 'regulating',
    originTerminalName: 'Rodalies',
    originDepartureTime: '10:08'
  };
  h.resetWrites();
  for (let i = 0; i < 4; i++) {
    app.renderEtaDisplay(
      regulatingDep,
      h.getEl('eta-big-display'),
      h.getEl('eta-clock-display'),
      h.getEl('eta-status-pill'),
      h.getEl('eta-status-text')
    );
  }
  assert.equal(h.writes('eta-clock-display'), 1, 'regulating + isDiff writes #eta-clock-display once across 4 unchanged ticks');

  // Loading-state transition clears cached markers so identical subsequent payload replaces spinner
  h.resetWrites();
  app.renderTargetCardLoading({ id: 'L1', code: 'L1', directions: [{ name: 'Hospital' }] }, 'Pl. Tereses', 'S1');
  assert.equal(h.writes('eta-clock-display'), 1, 'renderTargetCardLoading writes #eta-clock-display spinner');
  assert.equal(h.writes('departures-list-container'), 1, 'renderTargetCardLoading writes #departures-list-container spinner');

  app.renderEtaDisplay(
    regulatingDep,
    h.getEl('eta-big-display'),
    h.getEl('eta-clock-display'),
    h.getEl('eta-status-pill'),
    h.getEl('eta-status-text')
  );
  app.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps);
  assert.equal(h.writes('eta-clock-display'), 2, 'identical ETA payload after loading replaces spinner');
  assert.equal(h.writes('departures-list-container'), 2, 'identical departures payload after loading replaces spinner');
  assert.ok(!h.getEl('departures-list-container').innerHTML.includes('departures-loading-placeholder'));

  // Language switch repaints both elements with new language strings
  h.i18n.setLang('es');
  app.renderEtaDisplay(
    deps[0],
    h.getEl('eta-big-display'),
    h.getEl('eta-clock-display'),
    h.getEl('eta-status-pill'),
    h.getEl('eta-status-text')
  );
  app.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps);
  assert.equal(h.writes('eta-clock-display'), 3, 'language switch repaints #eta-clock-display');
  assert.equal(h.writes('departures-list-container'), 3, 'language switch repaints #departures-list-container');
  assert.ok(h.getEl('eta-clock-display').innerHTML.includes('es:stop.estTime'));
  assert.ok(h.getEl('departures-list-container').innerHTML.includes('es:dep.realtime'));

  // Rail lines do not skip renderDeparturesInto (renderRailPanel appends trainsHtml() after it)
  const railApp = h.makeApp({ activeLineId: 'rodalies:R1' });
  h.resetWrites();
  railApp.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps);
  railApp.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps);
  assert.equal(h.writes('departures-list-container'), 2, 'rail line renderDeparturesInto writes fresh markup every call');

  ok('departures and ETA clock guards handle unchanged ticks, regulating overrides, loading resets, language switches, and rail lines');
}

// 3. Telemetry chips, direction buttons, and bus counter guards + language switches
{
  const h = createHarness();
  const app = h.makeApp();
  const dirs = [
    { dirId: '0', name: 'Cap a Hospital' },
    { dirId: '1', name: 'Cap a Rodalies' }
  ];
  const lineData = {
    id: 'L1',
    code: 'L1',
    directions: dirs,
    activeBuses: [
      { vehicleId: '2670', tripId: 'T1', lat: 41.54, lon: 2.44, toStop: 'Hospital', speedKmh: 25, bearing: 90, totalProgress: 40 },
      { vehicleId: '2671', tripId: 'T2', lat: 41.55, lon: 2.45, toStop: 'Rodalies', speedKmh: 20, bearing: 180, totalProgress: 60 }
    ]
  };

  for (let i = 0; i < 5; i++) {
    app.renderTelemetryCockpit(lineData);
    app.renderDirectionButtons(dirs, '0');
    app.updateActiveBusesCount(2, lineData);
  }
  assert.equal(h.writes('telemetry-vehicles-chips'), 1, '#telemetry-vehicles-chips written once across 5 unchanged ticks');
  assert.equal(h.writes('direction-toggle-group'), 1, '#direction-toggle-group written once across 5 unchanged ticks');
  assert.equal(h.writes('stops-card-dir-toolbar'), 1, '#stops-card-dir-toolbar written once across 5 unchanged ticks');
  assert.equal(h.writes('stops-card-dir-pills'), 1, '#stops-card-dir-pills written once across 5 unchanged ticks');
  assert.equal(h.writes('header-active-buses-text'), 1, '#header-active-buses-text written once across 5 unchanged SSE snapshots');
  assert.equal(h.writes('map-bus-counter-tag'), 1, '#map-bus-counter-tag written once across 5 unchanged SSE snapshots');

  // Changing selected vehicle repaints #telemetry-vehicles-chips
  app.selectedVehicleId = 'T2';
  app.renderTelemetryCockpit(lineData);
  assert.equal(h.writes('telemetry-vehicles-chips'), 2, 'changing selectedVehicleId repaints #telemetry-vehicles-chips');

  // Changing activeDirection repaints direction controls
  app.renderDirectionButtons(dirs, '1');
  assert.equal(h.writes('direction-toggle-group'), 2, 'changing direction repaints #direction-toggle-group');
  assert.equal(h.writes('stops-card-dir-toolbar'), 2, 'changing direction repaints #stops-card-dir-toolbar');

  // Language switch repaints direction buttons and bus counters (and ghost chips)
  h.i18n.setLang('en');
  app.renderDirectionButtons(dirs, '1');
  app.updateActiveBusesCount(2, lineData);
  assert.equal(h.writes('direction-toggle-group'), 3, 'language switch repaints #direction-toggle-group');
  assert.equal(h.writes('stops-card-dir-toolbar'), 3, 'language switch repaints #stops-card-dir-toolbar');
  assert.equal(h.writes('header-active-buses-text'), 2, 'language switch repaints #header-active-buses-text');
  assert.equal(h.writes('map-bus-counter-tag'), 2, 'language switch repaints #map-bus-counter-tag');
  assert.ok(h.getEl('direction-toggle-group').innerHTML.includes('en:line.both'));
  assert.ok(h.getEl('header-active-buses-text').innerHTML.includes('en:map.hdrLive'));

  // Operator with positions === 'none' clears cached HTML marker so returning to HTML repaints
  app.catalogOperators = () => [{ id: 'amb', name: 'AMB', positions: 'none' }];
  app.updateActiveBusesCount(0, { agencyId: 'amb', activeBuses: [] });
  assert.equal(h.getEl('header-active-buses-text').textContent, 'en:map.noPositions[op=AMB]');
  app.updateActiveBusesCount(2, lineData);
  assert.equal(h.writes('header-active-buses-text'), 3, 'returning from textContent positions=none repaints #header-active-buses-text');
  assert.equal(h.writes('map-bus-counter-tag'), 3, 'returning from textContent positions=none repaints #map-bus-counter-tag');

  ok('telemetry chips, direction buttons, and bus counter guards skip unchanged ticks and repaint on state/language changes');
}

// 4. refreshAllData calls renderTelemetryCockpit once when buses are active, twice when zero buses
(async () => {
  const h = createHarness();
  const app = h.makeApp();

  const stops = [{ id: 'S1', code: 'S1', seq: 1, name: 'Pl. Tereses', lat: 41.54, lon: 2.44 }];
  const activeLine = {
    id: 'L1',
    code: 'L1',
    directions: [{ dirId: '0', name: 'Cap a Hospital' }],
    stops,
    targetStop: stops[0],
    activeBuses: [
      { vehicleId: '2670', tripId: 'T1', lat: 41.54, lon: 2.44, toStop: 'Hospital', speedKmh: 22, bearing: 90, totalProgress: 30 }
    ]
  };
  const etaPayload = {
    targetStop: stops[0],
    nextBus: { departureTime: '06:45', minutesAway: 10 },
    upcomingDepartures: [{ departureTime: '06:45', minutesAway: 10, destination: 'Hospital' }]
  };

  let cockpitCalls = 0;
  const origCockpit = app.renderTelemetryCockpit.bind(app);
  app.renderTelemetryCockpit = (...args) => {
    cockpitCalls += 1;
    return origCockpit(...args);
  };

  app._lineDetailsReq = { controller: null, json: () => Promise.resolve({ success: true, data: activeLine }) };
  app._targetEtaReq = { controller: null, json: () => Promise.resolve({ success: true, data: etaPayload }) };

  await app.refreshAllData(false, { background: true });
  await new Promise((r) => setImmediate(r));

  assert.equal(cockpitCalls, 1, 'refreshAllData must call renderTelemetryCockpit once when activeBuses is non-empty');
  assert.equal(app._lastCockpitTargetData, etaPayload, 'refreshAllData still updates _lastCockpitTargetData when activeBuses is non-empty');

  // Zero-bus case must still call renderTelemetryCockpit with etaPayload so next service time is populated
  const emptyLine = { ...activeLine, activeBuses: [] };
  cockpitCalls = 0;
  app._lineDetailsReq = { controller: null, json: () => Promise.resolve({ success: true, data: emptyLine }) };

  await app.refreshAllData(false, { background: true });
  await new Promise((r) => setImmediate(r));

  assert.equal(cockpitCalls, 2, 'refreshAllData calls renderTelemetryCockpit with targetData when activeBuses is empty');
  assert.ok(h.getEl('telemetry-eta-next').textContent.includes('06:45'), 'zero-bus cockpit displays targetData next departure time');
  ok('refreshAllData deduplicates renderTelemetryCockpit when activeBuses is non-empty and preserves zero-bus targetData update');

  console.log('🎉 ALL LIVE POLL RENDER GUARD TESTS PASSED!');
})();
