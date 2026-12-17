/**
 * test/observatori_moventis_rail_scopes_test.js
 *
 * Standalone offline Node VM test suite for Moventis & Rail scope logic and
 * GPS gap cell focusing in public/js/observatori.js:
 *  1. moventisReportFor: 24h hourlyDelays normalization, bottleneck flags,
 *     dynamic Math.max(5, totalHourly * 0.02) peak-hour threshold,
 *     worstStopsDuringHour cross-indexing, rankingMostDelayed fallback names,
 *     and summary/agencyStats totals
 *  2. renderMoventisExtras: 6-bucket SVG segment widths, locale percentage
 *     spacing (en vs ca), 7-day trend tones (good/mid/bad), deterministic
 *     todayIso formatting under a fixed Date clock, and empty-data omission
 *  3. renderMoventisScope: warming fallback note, warming text, lines table
 *     HTML (populated and empty), and table scroll initialization
 *  4. railReportFor: synthetic Rodalies and FGC payloads, Math.max(20, total * 0.02)
 *     peak-hour threshold, sampleCount >= 2 worst-stop filtering, bottleneck
 *     extraction, and summary/agencyStats mapping
 *  5. renderRailHourly: empty-row early return, scheduledHours gap bars
 *     (op-fill-none with "—"), unscheduled range fallback, 04h-first service-day
 *     sorting, delay band tones (good/mid/bad), data-bar-h scaling, and
 *     inner vs standalone wrapper output
 *  6. updateScopeHeader: #mataro-bus-title and #mataro-bus-tier-header
 *     ([data-tier] and .op-method) across Mataró Bus (chip-live), Moventis
 *     (chip-estimated), timetable (chip-scheduled), measured rail (chip-live),
 *     and early return when header nodes are absent
 *  7. focusGpsGapCell: early return when marker or map is missing,
 *     scrollIntoView on #gps-gaps-map, setView at zoom 16, and delegation
 *     to selectGpsGapCell
 *  8. renderJournalismReport scope dispatch: est (warming + populated) and
 *     rail (Rodalies, FGC, and dades.railNoData when missing)
 */
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..');
const read = f => fs.readFileSync(path.join(root, f), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);
const plain = v => JSON.parse(JSON.stringify(v));

const utilsSrc = read('public/js/utils.js');
const obsSrc = read('public/js/observatori.js');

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
  const scrollCalls = [];
  const el = {
    id,
    innerHTML: '',
    textContent: '',
    value: '',
    hidden: false,
    style: {},
    dataset: {},
    isConnected: true,
    scrollCalls,
    ...et,
    scrollIntoView(opts) { scrollCalls.push(opts); },
    focus() {},
    appendChild: child => child,
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    removeAttribute(k) { attrs.delete(k); },
    querySelector: () => null,
    querySelectorAll: () => [],
    closest: () => null,
    contains: () => false,
    classList: {
      add(...cs) { for (const c of cs) classes.add(c); },
      remove(...cs) { for (const c of cs) classes.delete(c); },
      toggle(c, f) {
        if (f === undefined) {
          if (classes.has(c)) classes.delete(c); else classes.add(c);
        } else if (f) classes.add(c);
        else classes.delete(c);
      },
      contains(c) { return classes.has(c); },
      list() { return [...classes]; }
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
    static setNow(ms) { nowMs = ms; }
  }
  return FakeDate;
}

function makeMockLeaflet() {
  class LayerGroup {
    constructor() { this.layers = []; this.cleared = 0; }
    addTo(map) { this._map = map; return this; }
    addLayer(layer) { this.layers.push(layer); return this; }
    clearLayers() { this.layers = []; this.cleared++; return this; }
  }

  class Polyline {
    constructor(latlngs, opts = {}) {
      this.latlngs = latlngs;
      this.options = { ...opts };
      this.frontCalls = 0;
    }
    addTo(group) { group.addLayer(this); return this; }
    setStyle(st) { this.options = { ...this.options, ...st }; return this; }
    bringToFront() { this.frontCalls++; return this; }
  }

  class CircleMarker {
    constructor(latlng, opts = {}) {
      this.latlng = latlng;
      this.options = { ...opts };
      this.styles = [{ ...opts }];
      this.frontCalls = 0;
      this.handlers = new Map();
    }
    addTo(group) { group.addLayer(this); return this; }
    setStyle(st) { this.options = { ...this.options, ...st }; this.styles.push({ ...st }); return this; }
    bringToFront() { this.frontCalls++; return this; }
    getLatLng() { return this.latlng; }
    on(ev, fn) { this.handlers.set(ev, fn); return this; }
  }

  const maps = [];
  const L = {
    CircleMarker,
    Polyline,
    LayerGroup,
    DomEvent: { stopPropagation() {} },
    latLng(lat, lon) {
      return {
        lat: Number(lat),
        lng: Number(lon),
        distanceTo(other) {
          const dLat = (Number(lat) - other.lat) * 111000;
          const dLon = (Number(lon) - other.lng) * 85000;
          return Math.hypot(dLat, dLon);
        }
      };
    },
    latLngBounds(pts) { return { pts }; },
    map(_el, opts = {}) {
      const m = {
        opts,
        setViewCalls: [],
        center: null,
        zoom: null,
        invalidated: 0,
        fitBoundsCalls: [],
        handlers: new Map(),
        setView(center, zoom) {
          this.center = center;
          this.zoom = zoom;
          this.setViewCalls.push({ center, zoom });
          return this;
        },
        invalidateSize() { this.invalidated++; return this; },
        fitBounds(bounds, fitOpts) { this.fitBoundsCalls.push({ bounds, fitOpts }); return this; },
        getBounds() { return { pad: () => ({ contains: () => true }) }; },
        on(ev, fn) { this.handlers.set(ev, fn); return this; }
      };
      maps.push(m);
      return m;
    },
    tileLayer(url, opts) { return { url, opts, addTo() { return this; }, setUrl(u) { this.url = u; } }; },
    layerGroup() { return new LayerGroup(); },
    polyline(latlngs, opts) { return new Polyline(latlngs, opts); },
    circleMarker(latlng, opts) { return new CircleMarker(latlng, opts); }
  };
  return { L, maps };
}

function createEnv({
  search = '',
  lang = 'ca',
  initialNow = Date.UTC(2026, 9, 15, 10, 0, 0),
  withLeaflet = false
} = {}) {
  const elements = new Map();
  const register = (id, extra) => {
    const el = makeEl(id, extra);
    elements.set(id, el);
    return el;
  };

  const docBody = makeEl('body');
  const docEl = makeEl('html');
  const locationObj = {
    pathname: '/dades',
    search,
    href: `http://localhost/dades${search}`
  };
  const FakeDate = makeFakeDate(initialNow);

  const documentObj = {
    activeElement: null,
    head: makeEl('head'),
    body: docBody,
    documentElement: docEl,
    getElementById: id => elements.get(id) || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    createElement: tag => makeEl(tag)
  };

  const i18n = {
    lang,
    t(key, vars) {
      if (!vars || !Object.keys(vars).length) return key;
      const pairs = Object.keys(vars).sort().map(k => `${k}=${vars[k]}`).join(',');
      return `${key}[${pairs}]`;
    }
  };

  const windowObj = {
    addEventListener() {},
    location: locationObj,
    document: documentObj,
    ArriboI18n: i18n,
    history: {
      replaceState(_s, _t, u) {
        const parsed = new URL(String(u), 'http://localhost');
        locationObj.pathname = parsed.pathname;
        locationObj.search = parsed.search;
        locationObj.href = parsed.href;
      }
    }
  };

  const leafletCtx = withLeaflet ? makeMockLeaflet() : null;
  const sandbox = {
    window: windowObj,
    document: documentObj,
    getComputedStyle: () => ({
      getPropertyValue(prop) {
        const vars = {
          '--text-primary': '#f8fafc',
          '--bg-surface': '#12131a',
          '--status-estimated': '#f59e0b'
        };
        return vars[prop] || '';
      }
    }),
    URL,
    URLSearchParams,
    AbortController,
    fetch: async () => { throw new Error('Unexpected network fetch in offline VM test'); },
    console,
    requestAnimationFrame: fn => fn(),
    setTimeout: () => 1,
    clearTimeout: () => {},
    setInterval: () => 1,
    clearInterval: () => {},
    Date: FakeDate,
    Intl, Math, JSON, Object, Array, String, Number, Boolean, Promise, RegExp, Map, Set, Error, isNaN, parseInt, parseFloat, encodeURIComponent
  };
  if (leafletCtx) {
    sandbox.L = leafletCtx.L;
    windowObj.L = leafletCtx.L;
  }
  sandbox.globalThis = sandbox;
  windowObj.globalThis = sandbox;

  vm.createContext(sandbox);
  vm.runInContext(utilsSrc, sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'public/js/observatori.js' });

  const app = Object.create(sandbox.__ObservatoriApp.prototype);
  app.currentHours = 24;
  app.currentTab = 'journalism';
  app.currentView = 'overview';
  app.filterText = '';
  app.lineCode = '';
  app.groupByLine = false;
  app.stopFilterMode = 'bottlenecks';
  app.linesLimit = 15;
  app.worstStopsLimit = 10;
  app.minVisitsOnly = true;
  app.hourlyOp = 'mataro';
  app.rankingTierFilter = 'measured';
  app.availableLines = [];
  app.sorts = {
    mostDelayed: { key: 'avgDelay', asc: false },
    worstStops: { key: 'avgDelay', asc: false },
    agencies: { key: 'totalSamples', asc: false }
  };
  app._termometreCache = new Map();
  app._monthlyCache = new Map();
  app._incidentCache = new Map();
  app._journalismCache = new Map();

  return { app, sandbox, windowObj, documentObj, elements, register, locationObj, i18n, FakeDate, leafletCtx };
}

function makeHourlyStopCells(entries) {
  const arr = Array.from({ length: 24 }, () => null);
  for (const [hr, cell] of Object.entries(entries)) {
    arr[Number(hr)] = cell;
  }
  return arr;
}

function makeSyntheticMoventisPayload({
  observations = 1000,
  hours = 48,
  onTimeMaxMins = 4,
  linesCount = undefined,
  byHour = null,
  byStop = null,
  byLine = null,
  buckets = null,
  daily = null
} = {}) {
  return {
    enabled: true,
    lines: [
      { code: 'M1', name: 'Corredor Nord', lineRef: 'M1', color: '#0284c7', routes: [{ dest: 'Estació Nord', stops: 12 }] },
      { code: 'M2', name: 'Ronda Oest', lineRef: 'M2', color: '#0d9488', routes: [{ dest: 'Parc Sud', stops: 8 }, { dest: 'Polígon Est', stops: 6 }] },
      { code: 'M3', name: '', lineRef: 'M3', routes: [] }
    ],
    vehicleCountsByLine: { M1: 3, M2: 2, M3: 0 },
    delays: {
      summary: {
        observations,
        hours,
        onTimeMaxMins,
        linesCount,
        avgDelayMins: 3.4,
        maxDelayMins: 14,
        onTimePct: 74.5,
        earlyPct: 4.5,
        latePct: 21.0,
        buckets: buckets ?? { early: 10, onTime: 60, late15: 15, late30: 10, late60: 5, lateOver60: 0 }
      },
      byHour: byHour ?? [
        // Total = 1000 -> minVisits = Math.max(5, 1000 * 0.02) = 20
        { hour: 7, observations: 19, avgDelayMins: 12.5, maxDelayMins: 22, onTimePct: 40, earlyPct: 0, latePct: 60, severeLatePct: 35 }, // below 20 threshold!
        { hour: 8, timeWindow: '08:00–09:00', observations: 260, avgDelayMins: 6.2, maxDelayMins: 14, onTimePct: 58, earlyPct: 2, latePct: 40, severeLatePct: 18 },
        { hour: 13, observations: 240, avgDelayMins: 4.8, maxDelayMins: 11, onTimePct: 68, earlyPct: 3, latePct: 29, severeLatePct: 10 },
        { hour: 18, observations: 250, avgDelayMins: 5.5, maxDelayMins: 13, onTimePct: 62, earlyPct: 2, latePct: 36, severeLatePct: 14 },
        { hour: 20, observations: 231, avgDelayMins: 2.1, maxDelayMins: 7, onTimePct: 84, earlyPct: 4, latePct: 12, severeLatePct: 2 }
      ],
      byStop: byStop ?? [
        {
          stopId: '101',
          stopName: 'Avinguda Central',
          lineCode: 'M1',
          observations: 120,
          avgDelayMins: 6.8,
          maxDelayMins: 14,
          onTimePct: 52,
          severeLatePct: 25,
          isBottleneck: true,
          criticalHour: '08',
          criticalHourAvgDelay: 7.4,
          hourly: makeHourlyStopCells({ 8: { sampleCount: 12, avgDelay: 7.4 }, 18: { sampleCount: 5, avgDelay: 4.2 } })
        },
        {
          stopId: '102',
          stopName: '', // triggers fallback "Parada 102"
          lineCode: 'M2',
          observations: 85,
          avgDelayMins: 5.1,
          maxDelayMins: 11,
          onTimePct: 61,
          severeLatePct: 16,
          isBottleneck: true,
          hourly: makeHourlyStopCells({ 8: { sampleCount: 4, avgDelay: 8.1 }, 18: { sampleCount: 2, avgDelay: 0 } })
        },
        {
          stopId: '103',
          stopName: 'Plaça del Mercat',
          lineCode: 'M1',
          observations: 60,
          avgDelayMins: 2.9,
          maxDelayMins: 8,
          onTimePct: 79,
          severeLatePct: 4,
          isBottleneck: false,
          hourly: makeHourlyStopCells({ 8: { sampleCount: 6, avgDelay: 5.2 } })
        },
        {
          stopId: '104',
          stopName: 'Rambla del Port',
          lineCode: 'M2',
          observations: 45,
          avgDelayMins: 3.2,
          maxDelayMins: 9,
          onTimePct: 75,
          severeLatePct: 6,
          isBottleneck: false,
          hourly: makeHourlyStopCells({ 8: { sampleCount: 3, avgDelay: 3.9 } })
        },
        {
          stopId: '105',
          stopName: 'Estació Baixador',
          lineCode: 'M3',
          observations: 20,
          avgDelayMins: 0.4,
          maxDelayMins: 2,
          onTimePct: 95,
          severeLatePct: 0,
          isBottleneck: false,
          hourly: makeHourlyStopCells({ 8: { sampleCount: 5, avgDelay: -0.5 } }) // excluded (avgDelay <= 0)
        }
      ],
      byLine: byLine ?? [
        { lineCode: 'M1', lineName: 'Express Nord', observations: 520, avgDelayMins: 4.2, maxDelayMins: 14, onTimePct: 70, earlyPct: 3, latePct: 27 },
        { lineCode: 'M2', observations: 340, avgDelayMins: 2.9, maxDelayMins: 11, onTimePct: 79, earlyPct: 5, latePct: 16 }, // falls back to lines[].name ("Ronda Oest")
        { lineCode: 'M3', observations: 140, avgDelayMins: 1.5, maxDelayMins: 6, onTimePct: 88, earlyPct: 6, latePct: 6 }   // falls back to "Moventis"
      ],
      daily: daily ?? [
        { date: '2026-10-13', onTimePct: 88.2, avgDelayMins: 1.4, observations: 210 },
        { date: '2026-10-14', onTimePct: 71.0, avgDelayMins: 3.1, observations: 195 },
        { date: '2026-10-15', onTimePct: 58.4, avgDelayMins: 5.2, observations: 180 },
        { date: '2026-10-12', onTimePct: 2.0, avgDelayMins: -0.3, observations: 50 }
      ]
    }
  };
}

function makeSyntheticRailOp({
  agencyId = 'rodalies',
  agency = 'Rodalies de Catalunya',
  shortName = 'Rodalies',
  tier = 'measured',
  method = 'gtfs_rt',
  onTimeMaxMins = 5,
  hourlyDelays = null,
  scheduledHours = null,
  allStopDelays = null,
  rankingMostDelayed = null,
  agencyStats = null
} = {}) {
  return {
    agencyId,
    agency,
    shortName,
    mode: 'rail',
    tier,
    method,
    onTimeMaxMins,
    scheduledHours,
    agencyStats: agencyStats ?? {
      agency,
      agencyId,
      totalVisits: 2000,
      linesCount: 3,
      onTimePct: 76.5,
      earlyPct: 2.5,
      latePct: 21.0,
      avgDelay: 4.2,
      maxDelay: 24,
      cancelled: 2
    },
    hourlyDelays: hourlyDelays ?? [
      // Total = 2000 -> minVisits = Math.max(20, 2000 * 0.02) = 40
      { hour: '06', timeWindow: '06:00 - 07:00', visitCount: 39, avgDelay: 15.0, latePercentage: 70 }, // below 40
      { hour: '08', timeWindow: '08:00 - 09:00', visitCount: 600, avgDelay: 7.4, latePercentage: 42 },
      { hour: '14', timeWindow: '14:00 - 15:00', visitCount: 461, avgDelay: 3.1, latePercentage: 18 },
      { hour: '18', timeWindow: '18:00 - 19:00', visitCount: 500, avgDelay: 6.1, latePercentage: 36 },
      { hour: '21', timeWindow: '21:00 - 22:00', visitCount: 400, avgDelay: 4.9, latePercentage: 25 }
    ],
    allStopDelays: allStopDelays ?? [
      {
        stopId: 'R101',
        stopName: 'Estació Costa Nord',
        lineCode: 'R1',
        agency,
        agencyId,
        avgDelay: 7.2,
        maxDelay: 24,
        severeLatePct: 30,
        isBottleneck: true,
        hourly: makeHourlyStopCells({ 8: { sampleCount: 15, avgDelay: 8.5 } })
      },
      {
        stopId: 'R102',
        stopName: 'Estació Badia',
        lineCode: 'R1',
        agency,
        agencyId,
        avgDelay: 5.0,
        maxDelay: 16,
        severeLatePct: 19,
        isBottleneck: true,
        hourly: makeHourlyStopCells({ 8: { sampleCount: 1, avgDelay: 19.0 } }) // excluded: sampleCount < 2
      },
      {
        stopId: 'R103',
        stopName: 'Estació Centre',
        lineCode: 'R2',
        agency,
        agencyId,
        avgDelay: 4.1,
        maxDelay: 12,
        severeLatePct: 12,
        isBottleneck: false,
        hourly: makeHourlyStopCells({ 8: { sampleCount: 8, avgDelay: 6.3 } })
      },
      {
        stopId: 'R104',
        stopName: 'Estació Delta',
        lineCode: 'R2',
        agency,
        agencyId,
        avgDelay: 3.5,
        maxDelay: 10,
        severeLatePct: 8,
        isBottleneck: false,
        hourly: makeHourlyStopCells({ 8: { sampleCount: 4, avgDelay: 5.1 } })
      },
      {
        stopId: 'R105',
        stopName: 'Estació Sud',
        lineCode: 'R4',
        agency,
        agencyId,
        avgDelay: 2.0,
        maxDelay: 6,
        severeLatePct: 2,
        isBottleneck: false,
        hourly: makeHourlyStopCells({ 8: { sampleCount: 3, avgDelay: 2.4 } })
      }
    ],
    rankingMostDelayed: rankingMostDelayed ?? [
      { lineCode: 'R1', name: 'Línia Costa', agency, agencyId, visitCount: 900, sampleCount: 900, avgDelay: 5.8, maxDelay: 24, onTimePercentage: 69, earlyPercentage: 2, latePercentage: 29 }
    ]
  };
}

(() => {
  console.log('🧪 Testing Moventis & Rail scope logic and GPS gap focus in public/js/observatori.js...');

  // ── 1. moventisReportFor ──
  {
    const { app } = createEnv();
    app.currentHours = 72;
    const payload = makeSyntheticMoventisPayload();
    const report = app.moventisReportFor(payload);

    assert.equal(report.isRail, true);
    assert.equal(report.isMoventis, true);
    assert.equal(report.railOp.agencyId, 'moventis');
    assert.equal(report.railOp.tier, 'predicted');
    assert.equal(report.railOp.method, 'stop_predictions');
    assert.equal(report.railOp.onTimeMaxMins, 4);
    assert.deepEqual(plain(report.hourlyDelays), []);

    // 24-hour normalization
    assert.equal(report.railOp.hourlyDelays.length, 24);
    assert.equal(report.railOp.hourlyDelays[0].hour, '00');
    assert.equal(report.railOp.hourlyDelays[0].timeWindow, '00:00 - 01:00');
    assert.equal(report.railOp.hourlyDelays[0].visitCount, 0);
    assert.equal(report.railOp.hourlyDelays[0].avgDelay, null);
    assert.equal(report.railOp.hourlyDelays[0].maxDelay, null);
    assert.equal(report.railOp.hourlyDelays[23].timeWindow, '23:00 - 00:00');
    assert.equal(report.railOp.hourlyDelays[8].timeWindow, '08:00–09:00');
    assert.equal(report.railOp.hourlyDelays[8].visitCount, 260);
    assert.equal(report.railOp.hourlyDelays[8].avgDelay, 6.2);
    assert.equal(report.railOp.hourlyDelays[8].severeLatePercentage, 18);

    // Dynamic peakHours threshold: totalHourly = 1000 => minVisits = 20, so hour 07 (19 obs) is excluded
    assert.deepEqual(plain(report.peakHours.map(h => h.hour)), ['08', '18', '13']);
    assert.equal(report.peakHours[0].sampleCount, 260);
    assert.equal(report.peakHours[0].severeFrom, 4);

    // worstStopsDuringHour cross-indexing for hour 08:
    // excludes Estació Baixador (avgDelay -0.5 <= 0), sorts desc, caps at 3
    assert.deepEqual(plain(report.peakHours[0].worstStopsDuringHour), [
      { stopName: 'Parada 102', lineCode: 'M2', agencyId: 'moventis', avgDelay: 8.1, arrivalCount: 4 },
      { stopName: 'Avinguda Central', lineCode: 'M1', agencyId: 'moventis', avgDelay: 7.4, arrivalCount: 12 },
      { stopName: 'Plaça del Mercat', lineCode: 'M1', agencyId: 'moventis', avgDelay: 5.2, arrivalCount: 6 }
    ]);
    // For hour 18: stop 102 has avgDelay === 0 (excluded), only stop 101 remains
    assert.deepEqual(plain(report.peakHours[1].worstStopsDuringHour), [
      { stopName: 'Avinguda Central', lineCode: 'M1', agencyId: 'moventis', avgDelay: 4.2, arrivalCount: 5 }
    ]);

    // Bottleneck flags & stopName fallback
    assert.equal(report.allStopDelays.length, 5);
    assert.equal(report.allStopDelays[1].stopName, 'Parada 102');
    assert.equal(report.allStopDelays[1].criticalHour, '--');
    assert.deepEqual(plain(report.rankingWorstStops.map(s => s.stopId)), ['101', '102']);

    // rankingMostDelayed fallback names: lineName -> lines[].name -> 'Moventis'
    assert.deepEqual(plain(report.rankingMostDelayed.map(l => [l.lineCode, l.name])), [
      ['M1', 'Express Nord'],
      ['M2', 'Ronda Oest'],
      ['M3', 'Moventis']
    ]);

    // summary & agencyStats totals
    assert.deepEqual(plain(report.summary), {
      totalRecordedArrivals: 1000,
      totalStopVisits: 1000,
      monitoredLinesCount: 3,
      hoursAnalyzed: 48,
      networkPunctualityPct: 74.5,
      earlyPct: 4.5,
      latePct: 21.0,
      networkAvgDelay: 3.4,
      networkMaxDelay: 14
    });
    assert.equal(report.agencyStats.length, 1);
    assert.equal(report.agencyStats[0].totalVisits, 1000);
    assert.equal(report.agencyStats[0].totalSamples, 1000);
    assert.equal(report.agencyStats[0].linesCount, 3);
    assert.equal(report.agencyStats[0].onTimeMaxMins, 4);
    assert.equal(report.agencyStats[0].tier, 'predicted');

    // Small totalHourly exercises the floor of 5 in Math.max(5, totalHourly * 0.02)
    // and defaults (onTimeMaxMins -> 3, hoursAnalyzed -> app.currentHours)
    const smallPayload = makeSyntheticMoventisPayload({
      observations: 12,
      hours: 0,
      onTimeMaxMins: 0,
      byHour: [
        { hour: 9, observations: 4, avgDelayMins: 9.0 },  // below floor 5
        { hour: 10, observations: 5, avgDelayMins: 4.5 }, // meets floor 5
        { hour: 11, observations: 3, avgDelayMins: 8.0 }  // below floor 5
      ],
      byStop: [],
      byLine: []
    });
    const smallReport = app.moventisReportFor(smallPayload);
    assert.deepEqual(plain(smallReport.peakHours.map(h => h.hour)), ['10']);
    assert.equal(smallReport.peakHours[0].severeFrom, 3);
    assert.equal(smallReport.peakHours[0].latePercentage, 0);
    assert.equal(smallReport.summary.hoursAnalyzed, 72);
    ok('moventisReportFor normalizes 24h delays, dynamic peak thresholds, worst-stop cross-indexing, fallback names, and agencyStats');
  }

  // ── 2. renderMoventisExtras ──
  {
    const fixedNow = Date.UTC(2026, 9, 15, 10, 0, 0); // 2026-10-15
    const envCa = createEnv({ lang: 'ca', initialNow: fixedNow });
    const payload = makeSyntheticMoventisPayload();
    const htmlCa = envCa.app.renderMoventisExtras(payload);

    // SVG segment widths (total = 10 + 60 + 15 + 10 + 5 + 0 = 100)
    assert.match(htmlCa, /class="op-seg op-seg-early" x="0\.000%" y="0" width="10\.000%"/);
    assert.match(htmlCa, /class="op-seg op-seg-ontime" x="10\.000%" y="0" width="60\.000%"/);
    assert.match(htmlCa, /class="op-seg op-seg-late" x="70\.000%" y="0" width="15\.000%"/);
    assert.match(htmlCa, /class="op-seg op-seg-late30" x="85\.000%" y="0" width="10\.000%"/);
    assert.match(htmlCa, /class="op-seg op-seg-late60" x="95\.000%" y="0" width="5\.000%"/);
    // Zero-count severe bucket omitted from <rect> but present in legend
    assert.doesNotMatch(htmlCa, /<rect class="op-seg op-seg-severe"/);
    assert.match(htmlCa, /ops\.bucketOnTime\[max=4\] <strong>60 %<\/strong>/);
    assert.match(htmlCa, /ops\.bucketLate15\[from=5\] <strong>15 %<\/strong>/);
    assert.match(htmlCa, /ops\.bucketSevere <strong>0 %<\/strong>/);

    // 7-day trend tones & deterministic todayIso label under fixed clock (2026-10-15)
    assert.match(htmlCa, /op-fill-good" data-bar-h="88"><\/div><\/div><span class="hourly-bar-label">13\/10<\/span>/);
    assert.match(htmlCa, /op-fill-mid" data-bar-h="71"><\/div><\/div><span class="hourly-bar-label">14\/10<\/span>/);
    assert.match(htmlCa, /op-fill-bad" data-bar-h="58"><\/div><\/div><span class="hourly-bar-label">ops\.trendToday<\/span>/);
    // Low pct (2.0%) is clamped to min data-bar-h="6"
    assert.match(htmlCa, /op-fill-bad" data-bar-h="6"><\/div><\/div><span class="hourly-bar-label">12\/10<\/span>/);
    assert.match(htmlCa, /dades\.movDailyTitle\[max=4\]/);
    assert.match(htmlCa, /dades\.movDistTitle/);
    assert.match(htmlCa, /dades\.movLinesTitle/);

    // Locale percentage spacing: en omits space before '%'
    const envEn = createEnv({ lang: 'en', initialNow: fixedNow });
    const htmlEn = envEn.app.renderMoventisExtras(payload);
    assert.match(htmlEn, /ops\.bucketOnTime\[max=4\] <strong>60%<\/strong>/);
    assert.doesNotMatch(htmlEn, /<strong>60 %<\/strong>/);

    // Empty buckets & empty daily omit distCard completely while keeping lines table
    const emptyPayload = makeSyntheticMoventisPayload({
      buckets: { early: 0, onTime: 0, late15: 0, late30: 0, late60: 0, lateOver60: 0 },
      daily: []
    });
    const htmlEmpty = envCa.app.renderMoventisExtras(emptyPayload);
    assert.doesNotMatch(htmlEmpty, /dades-mov-dist-body/);
    assert.doesNotMatch(htmlEmpty, /dades\.movDistTitle/);
    assert.match(htmlEmpty, /dades\.movLinesTitle/);
    ok('renderMoventisExtras renders SVG bucket widths, locale % spacing, trend tones, fixed-clock today label, and empty-data omission');
  }

  // ── 3. renderMoventisScope ──
  {
    const { app, register } = createEnv();
    const container = register('journalism-content-container');
    let scrollInitCalls = 0;
    app.initObservatoriTableScrolls = () => { scrollInitCalls++; };

    app.renderMoventisScope(container, makeSyntheticMoventisPayload({ observations: 0 }));
    assert.match(container.innerHTML, /<p class="dades-rail-scope-note">dades\.movScopeNote<\/p>/);
    assert.match(container.innerHTML, /<p class="dades-mov-muted">dades\.movDelayWarming<\/p>/);
    assert.match(container.innerHTML, /dades\.movLinesTitle/);
    assert.match(container.innerHTML, /data-line="moventis:M1"/);
    assert.match(container.innerHTML, /Corredor Nord/);
    assert.equal(scrollInitCalls, 1);

    // Empty lines renders movNoLines fallback inside lines table section
    app.renderMoventisScope(container, { enabled: true, lines: [], delays: {} });
    assert.match(container.innerHTML, /dades\.movScopeNote/);
    assert.match(container.innerHTML, /dades\.movDelayWarming/);
    assert.match(container.innerHTML, /dades\.movNoLines/);
    assert.equal(scrollInitCalls, 2);
    ok('renderMoventisScope renders warming notes, Moventis lines table HTML, and initializes table scroll');
  }

  // ── 4. railReportFor ──
  {
    const { app } = createEnv();
    app.currentHours = 168;

    // Rodalies: total = 2000 => minVisits = Math.max(20, 40) = 40
    const rodaliesOp = makeSyntheticRailOp();
    const rodReport = app.railReportFor(rodaliesOp);
    assert.equal(rodReport.isRail, true);
    assert.equal(rodReport.railOp, rodaliesOp);
    assert.deepEqual(plain(rodReport.hourlyDelays), []);
    assert.deepEqual(plain(rodReport.summary), {
      totalRecordedArrivals: 2000,
      totalStopVisits: 2000,
      monitoredLinesCount: 3,
      hoursAnalyzed: 168,
      networkPunctualityPct: 76.5,
      earlyPct: 2.5,
      latePct: 21.0,
      networkAvgDelay: 4.2,
      networkMaxDelay: 24
    });

    // Hour 06 (39 visits) is excluded by the 40 threshold; top 3 by avgDelay desc
    assert.deepEqual(plain(rodReport.peakHours.map(h => h.hour)), ['08', '18', '21']);
    assert.equal(rodReport.peakHours[0].sampleCount, 600);
    assert.equal(rodReport.peakHours[0].severeFrom, 5);

    // worstStopsDuringHour excludes R102 (sampleCount 1 < 2), sorts desc, caps at 3
    assert.deepEqual(plain(rodReport.peakHours[0].worstStopsDuringHour), [
      { stopName: 'Estació Costa Nord', lineCode: 'R1', agencyId: 'rodalies', avgDelay: 8.5, arrivalCount: 15 },
      { stopName: 'Estació Centre', lineCode: 'R2', agencyId: 'rodalies', avgDelay: 6.3, arrivalCount: 8 },
      { stopName: 'Estació Delta', lineCode: 'R2', agencyId: 'rodalies', avgDelay: 5.1, arrivalCount: 4 }
    ]);

    // Bottleneck extraction, onTimeMaxMins propagation & agencyStats mapping
    assert.deepEqual(plain(rodReport.rankingWorstStops.map(s => s.stopId)), ['R101', 'R102']);
    assert.ok(rodReport.allStopDelays.every(s => s.onTimeMaxMins === 5), 'railReportFor attaches Rodalies onTimeMaxMins=5 to stops');
    assert.ok(rodReport.rankingWorstStops.every(s => s.onTimeMaxMins === 5), 'railReportFor preserves onTimeMaxMins=5 on bottlenecks');
    assert.equal(rodReport.rankingMostDelayed.length, 1);
    assert.equal(rodReport.agencyStats[0].onTimeMaxMins, 5);
    assert.equal(rodReport.agencyStats[0].tier, 'measured');

    // FGC: small total = 150 => minVisits = Math.max(20, 3) = 20
    const fgcOp = makeSyntheticRailOp({
      agencyId: 'fgc',
      agency: 'FGC',
      shortName: 'FGC',
      onTimeMaxMins: 3,
      agencyStats: { agency: 'FGC', agencyId: 'fgc', totalVisits: 150, linesCount: 2, onTimePct: 93.0, earlyPct: 1.0, latePct: 6.0, avgDelay: 1.1, maxDelay: 8 },
      hourlyDelays: [
        { hour: '07', timeWindow: '07:00 - 08:00', visitCount: 19, avgDelay: 9.0 }, // below floor 20
        { hour: '08', timeWindow: '08:00 - 09:00', visitCount: 55, avgDelay: 2.8, latePercentage: 11 },
        { hour: '09', timeWindow: '09:00 - 10:00', visitCount: 76, avgDelay: 1.4, latePercentage: 4 }
      ],
      allStopDelays: [
        {
          stopId: 'F01',
          stopName: 'Estació Vallès',
          lineCode: 'S2',
          agency: 'FGC',
          agencyId: 'fgc',
          avgDelay: 2.2,
          isBottleneck: false,
          hourly: makeHourlyStopCells({ 8: { sampleCount: 3, avgDelay: 2.6 } })
        }
      ],
      rankingMostDelayed: []
    });
    const fgcReport = app.railReportFor(fgcOp);
    assert.deepEqual(plain(fgcReport.peakHours.map(h => h.hour)), ['08', '09']);
    assert.equal(fgcReport.peakHours[0].severeFrom, 3);
    assert.deepEqual(plain(fgcReport.peakHours[0].worstStopsDuringHour), [
      { stopName: 'Estació Vallès', lineCode: 'S2', agencyId: 'fgc', avgDelay: 2.6, arrivalCount: 3 }
    ]);
    assert.deepEqual(plain(fgcReport.rankingWorstStops), []);
    assert.equal(fgcReport.allStopDelays[0].onTimeMaxMins, 3);
    assert.equal(fgcReport.agencyStats[0].onTimeMaxMins, 3);
    ok('railReportFor handles Rodalies/FGC peak thresholds, sampleCount >= 2 filtering, bottlenecks, and summary mapping');
  }

  // ── 5. renderRailHourly ──
  {
    const { app } = createEnv();

    // Empty / zero-visit early return
    assert.equal(app.renderRailHourly({ agency: 'Rodalies', hourlyDelays: [] }), '');
    assert.equal(app.renderRailHourly({ agency: 'Rodalies', hourlyDelays: [{ hour: '08', visitCount: 0, avgDelay: 5 }] }), '');

    // Scheduled hours with gaps + 04h-first service-day sorting + tones + data-bar-h scaling
    const opWithSchedule = {
      agency: 'Rodalies de Catalunya',
      shortName: 'Rodalies',
      onTimeMaxMins: 5,
      scheduledHours: [1, 4, 7, 8, 23],
      hourlyDelays: [
        { hour: '01', timeWindow: '01:00 - 02:00', visitCount: 10, avgDelay: 10, latePercentage: 60 },   // bad (> 5), height 100
        { hour: '04', timeWindow: '04:00 - 05:00', visitCount: 12, avgDelay: 0.2, latePercentage: 0 },   // good (<= 2), height floor 6
        { hour: '08', timeWindow: '08:00 - 09:00', visitCount: 50, avgDelay: 4, latePercentage: 20 },    // mid (> 2 && <= 5), height 40
        { hour: '23', timeWindow: '23:00 - 00:00', visitCount: 15, avgDelay: -1, latePercentage: 0 }     // good (<= 2), height 10
      ]
    };

    const standaloneHtml = app.renderRailHourly(opWithSchedule, false);
    assert.ok(standaloneHtml.startsWith('<div class="hourly-delays-section dades-rail-hourly">'));
    assert.match(standaloneHtml, /dades\.hourlyTitleOp\[op=Rodalies\]/);

    // Verify 04h-first order: 04h, 07h (gap), 08h, 23h, 01h
    const labels = [...standaloneHtml.matchAll(/<span class="hourly-bar-label">(\d{2}h)<\/span>/g)].map(m => m[1]);
    assert.deepEqual(labels, ['04h', '07h', '08h', '23h', '01h']);

    // Gap bar for 07h
    assert.match(standaloneHtml, /title="ops\.hourNoData\[hour=7\]".*?<span class="hourly-bar-val">—<\/span><div class="hourly-bar-fill op-fill-none" data-bar-h="4"><\/div>/);
    // Delay band tones, formatted tooltips & data-bar-h scaling (max = 10)
    assert.match(standaloneHtml, /title="dades\.railHourTip\[d=\+0\.2 min,n=12,pct=0,win=04:00 - 05:00\]"/);
    assert.match(standaloneHtml, /title="dades\.railHourTip\[d=\+4 min,n=50,pct=20,win=08:00 - 09:00\]"/);
    assert.match(standaloneHtml, /title="dades\.railHourTip\[d=-1 min,n=15,pct=0,win=23:00 - 00:00\]"/);
    assert.match(standaloneHtml, /title="dades\.railHourTip\[d=\+10 min,n=10,pct=60,win=01:00 - 02:00\]"/);
    assert.match(standaloneHtml, /<span class="hourly-bar-val">\+0\.2m<\/span><div class="hourly-bar-fill op-fill-good" data-bar-h="6"><\/div>/);
    assert.match(standaloneHtml, /<span class="hourly-bar-val">\+4m<\/span><div class="hourly-bar-fill op-fill-mid" data-bar-h="40"><\/div>/);
    assert.match(standaloneHtml, /<span class="hourly-bar-val">-1m<\/span><div class="hourly-bar-fill op-fill-good" data-bar-h="10"><\/div>/);
    assert.match(standaloneHtml, /<span class="hourly-bar-val">\+10m<\/span><div class="hourly-bar-fill op-fill-bad" data-bar-h="100"><\/div>/);

    // Zero-delay hour formats as 0 min in tooltip and 0m in bar label without a sign
    const zeroHtml = app.renderRailHourly({
      agency: 'FGC',
      shortName: 'FGC',
      onTimeMaxMins: 5,
      hourlyDelays: [{ hour: '09', timeWindow: '09:00 - 10:00', visitCount: 25, avgDelay: 0, latePercentage: 0 }]
    }, true);
    assert.match(zeroHtml, /title="dades\.railHourTip\[d=0 min,n=25,pct=0,win=09:00 - 10:00\]"/);
    assert.match(zeroHtml, /<span class="hourly-bar-val">0m<\/span>/);

    // inner = true omits standalone wrapper and uses dades.hourlyTitle
    const innerHtml = app.renderRailHourly(opWithSchedule, true);
    assert.ok(!innerHtml.includes('dades-rail-hourly'));
    assert.match(innerHtml, /dades\.hourlyTitle<\/span>/);
    assert.doesNotMatch(innerHtml, /dades\.hourlyTitleOp/);

    // Unscheduled range fallback: Math.min(6, ...hs) to Math.max(21, ...hs)
    const opNoSchedule = {
      agency: 'FGC',
      onTimeMaxMins: 3,
      hourlyDelays: [
        { hour: '05', timeWindow: '05:00 - 06:00', visitCount: 10, avgDelay: 1.0, latePercentage: 0 },
        { hour: '22', timeWindow: '22:00 - 23:00', visitCount: 10, avgDelay: 4.0, latePercentage: 30 }
      ]
    };
    const unschedHtml = app.renderRailHourly(opNoSchedule, true);
    const unschedLabels = [...unschedHtml.matchAll(/<span class="hourly-bar-label">(\d{2}h)<\/span>/g)].map(m => m[1]);
    assert.equal(unschedLabels[0], '05h');
    assert.equal(unschedLabels[unschedLabels.length - 1], '22h');
    assert.equal(unschedLabels.length, 18); // 05..22 inclusive
    ok('renderRailHourly handles empty rows, scheduled gaps, unscheduled range, 04h-first sort, tones, bar scaling, and inner/standalone output');
  }

  // ── 6. updateScopeHeader ──
  {
    // Early return when header nodes are absent
    const envMissing = createEnv();
    assert.doesNotThrow(() => envMissing.app.updateScopeHeader({ agency: 'Moventis', tier: 'predicted', method: 'stop_predictions' }));

    // Full header nodes
    const { app, register } = createEnv();
    const titleEl = register('mataro-bus-title');
    const chipEl = makeEl('tier-chip');
    const methodEl = makeEl('tier-method');
    register('mataro-bus-tier-header', {
      querySelector(sel) {
        if (sel === '[data-tier]') return chipEl;
        if (sel === '.op-method') return methodEl;
        return null;
      }
    });

    // Default Mataró Bus (null) -> chip-live
    app.updateScopeHeader(null);
    assert.equal(titleEl.textContent, 'Mataró Bus');
    assert.equal(chipEl.dataset.tier, 'measured');
    assert.equal(chipEl.classList.contains('chip-live'), true);
    assert.equal(chipEl.classList.contains('chip-estimated'), false);
    assert.equal(chipEl.classList.contains('chip-scheduled'), false);
    assert.equal(chipEl.getAttribute('data-i18n'), 'tier.measured');
    assert.equal(chipEl.textContent, 'tier.measured');
    assert.equal(methodEl.dataset.method, 'gps');
    assert.equal(methodEl.getAttribute('data-i18n'), 'tier.method.gps');
    assert.equal(methodEl.textContent, 'tier.method.gps');

    // Moventis (predicted) -> chip-estimated
    app.updateScopeHeader({ agency: 'Moventis', tier: 'predicted', method: 'stop_predictions' });
    assert.equal(titleEl.textContent, 'Moventis');
    assert.equal(chipEl.dataset.tier, 'predicted');
    assert.equal(chipEl.classList.contains('chip-estimated'), true);
    assert.equal(chipEl.classList.contains('chip-live'), false);
    assert.equal(chipEl.getAttribute('data-i18n'), 'tier.predicted');
    assert.equal(methodEl.dataset.method, 'stop_predictions');
    assert.equal(methodEl.getAttribute('data-i18n'), 'tier.method.stop_predictions');

    // Timetable -> chip-scheduled
    app.updateScopeHeader({ agency: 'Operador Horari', tier: 'timetable', method: 'gtfs_schedule' });
    assert.equal(titleEl.textContent, 'Operador Horari');
    assert.equal(chipEl.dataset.tier, 'timetable');
    assert.equal(chipEl.classList.contains('chip-scheduled'), true);
    assert.equal(chipEl.classList.contains('chip-estimated'), false);
    assert.equal(chipEl.getAttribute('data-i18n'), 'tier.timetable');
    assert.equal(methodEl.dataset.method, 'gtfs_schedule');
    assert.equal(methodEl.getAttribute('data-i18n'), 'tier.method.gtfs_schedule');

    // Rail operator with omitted tier defaults to measured / chip-live
    app.updateScopeHeader({ agency: 'Rodalies', method: 'gtfs_rt' });
    assert.equal(titleEl.textContent, 'Rodalies');
    assert.equal(chipEl.dataset.tier, 'measured');
    assert.equal(chipEl.classList.contains('chip-live'), true);
    assert.equal(chipEl.classList.contains('chip-scheduled'), false);
    assert.equal(methodEl.dataset.method, 'gtfs_rt');
    ok('updateScopeHeader updates title, tier chip classes/i18n, and method label across all tiers, and returns early when nodes are absent');
  }

  // ── 7. focusGpsGapCell ──
  {
    const env = createEnv({ withLeaflet: true });
    const { app, register, leafletCtx } = env;
    const mapEl = register('gps-gaps-map');
    const detailEl = register('gps-gaps-detail');
    detailEl.hidden = true;

    const map = leafletCtx.L.map(mapEl);
    const cell = {
      lat: 41.5401,
      lon: 2.4449,
      regainedLat: 41.5415,
      regainedLon: 2.4462,
      stopName: 'Parada Sintètica Nord',
      count: 4,
      vehicles: 2,
      recurrent: true,
      medianGapSec: 180,
      maxGapSec: 260,
      lastTs: Date.UTC(2026, 9, 15, 9, 30, 0),
      lines: ['L1'],
      gapIds: []
    };
    const marker = leafletCtx.L.circleMarker([cell.lat, cell.lon]);

    // Early return when gpsGapMap is missing
    app.gpsGapMarkers = [marker];
    app.gpsGapMap = null;
    app.gpsGapCells = [cell];
    const selectedCalls = [];
    const origSelect = app.selectGpsGapCell.bind(app);
    app.selectGpsGapCell = i => { selectedCalls.push(i); origSelect(i); };

    app.focusGpsGapCell(0);
    assert.equal(mapEl.scrollCalls.length, 0);
    assert.equal(map.setViewCalls.length, 0);
    assert.deepEqual(selectedCalls, []);

    // Early return when marker at index is missing
    app.gpsGapMap = map;
    app.focusGpsGapCell(9);
    assert.equal(mapEl.scrollCalls.length, 0);
    assert.equal(map.setViewCalls.length, 0);
    assert.deepEqual(selectedCalls, []);

    // Happy path: scrolls map, zooms to 16 at marker latLng, delegates to selectGpsGapCell
    app.gpsGapAgency = 'rodalies'; // avoids Mataró fetch in showGpsGapPaths/Passes while still running real selectGpsGapCell
    app.focusGpsGapCell(0);
    assert.deepEqual(plain(mapEl.scrollCalls), [{ block: 'nearest', behavior: 'smooth' }]);
    assert.equal(map.setViewCalls.length, 1);
    assert.deepEqual(map.setViewCalls[0].center, [cell.lat, cell.lon]);
    assert.equal(map.setViewCalls[0].zoom, 16);
    assert.deepEqual(selectedCalls, [0]);
    assert.equal(app.gpsGapSelected, 0);
    assert.equal(marker.frontCalls, 1);
    assert.equal(detailEl.hidden, false);
    assert.match(detailEl.innerHTML, /Parada Sintètica Nord/);
    ok('focusGpsGapCell guards missing map/marker, scrolls #gps-gaps-map, calls setView(latLng, 16), and delegates to selectGpsGapCell');
  }

  // ── 8. renderJournalismReport scope dispatch (est & rail) ──
  {
    const baseMataroReport = {
      summary: { totalRecordedArrivals: 50, totalStopVisits: 50, monitoredLinesCount: 1, hoursAnalyzed: 24, networkPunctualityPct: 90 },
      hourlyDelays: [],
      peakHours: [],
      rankingMostDelayed: [],
      allStopDelays: [],
      rankingWorstStops: [],
      agencyStats: []
    };

    const makeScopeEnv = (search = '') => {
      const env = createEnv({ search, initialNow: Date.UTC(2026, 9, 15, 10, 0, 0) });
      const container = env.register('journalism-content-container');
      const titleEl = env.register('mataro-bus-title');
      const chipEl = makeEl('tier-chip');
      const methodEl = makeEl('tier-method');
      env.register('mataro-bus-tier-header', {
        querySelector(sel) {
          if (sel === '[data-tier]') return chipEl;
          if (sel === '.op-method') return methodEl;
          return null;
        }
      });
      env.register('data-health-grid');
      env.register('data-health-timestamp');
      env.app.initObservatoriTableScrolls = () => {};
      return { ...env, container, titleEl, chipEl, methodEl };
    };

    // 8a. est scope warming (observations === 0) -> renderMoventisScope
    {
      const env = makeScopeEnv('?xarxa=moventis');
      env.documentObj.body.dataset.dadesScope = 'est';
      env.app.moventisData = makeSyntheticMoventisPayload({ observations: 0 });
      env.app.renderJournalismReport(baseMataroReport);
      assert.equal(env.titleEl.textContent, 'Moventis');
      assert.equal(env.chipEl.classList.contains('chip-estimated'), true);
      assert.match(env.container.innerHTML, /dades\.movScopeNote/);
      assert.match(env.container.innerHTML, /dades\.movDelayWarming/);
    }

    // 8b. est scope populated (observations > 0) -> moventisReportFor + renderRailHourly + renderMoventisExtras
    {
      const env = makeScopeEnv('?xarxa=moventis');
      env.documentObj.body.dataset.dadesScope = 'est';
      env.app.moventisData = makeSyntheticMoventisPayload({ observations: 1000 });
      env.app.renderJournalismReport(baseMataroReport);
      assert.equal(env.titleEl.textContent, 'Moventis');
      assert.equal(env.chipEl.classList.contains('chip-estimated'), true);
      assert.match(env.container.innerHTML, /dades\.hourlyTitle/);
      assert.match(env.container.innerHTML, /dades\.movDistTitle/);
      assert.match(env.container.innerHTML, /dades\.movDailyTitle\[max=4\]/);
      assert.match(env.container.innerHTML, /dades\.movLinesTitle/);
    }

    // 8c. rail scope (Rodalies & FGC) -> railReportFor + renderRailHourly
    for (const [xarxa, op] of [
      ['rodalies', makeSyntheticRailOp()],
      ['fgc', makeSyntheticRailOp({ agencyId: 'fgc', agency: 'FGC', shortName: 'FGC', onTimeMaxMins: 3 })]
    ]) {
      const env = makeScopeEnv(`?xarxa=${xarxa}`);
      env.documentObj.body.dataset.dadesScope = 'rail';
      env.app.networkReport = { operators: [op] };
      env.app.renderJournalismReport(baseMataroReport);
      assert.equal(env.titleEl.textContent, op.agency);
      assert.equal(env.chipEl.classList.contains('chip-live'), true);
      assert.match(env.container.innerHTML, /dades\.hourlyTitle/);
      assert.match(env.container.innerHTML, /hourly-chart-container op-chart/);
    }

    // 8d. rail scope with missing operator -> dades.railNoData
    {
      const env = makeScopeEnv('?xarxa=rodalies');
      env.documentObj.body.dataset.dadesScope = 'rail';
      env.app.networkReport = { operators: [] };
      env.app.renderJournalismReport(baseMataroReport);
      assert.match(env.container.innerHTML, /dades\.railNoData/);
      assert.doesNotMatch(env.container.innerHTML, /hourly-chart-container/);
    }
    ok('renderJournalismReport dispatches est (warming/populated) and rail (Rodalies/FGC/railNoData) scopes cleanly');
  }

  console.log('\n✅ All Moventis & Rail scope VM tests passed.');
})();
