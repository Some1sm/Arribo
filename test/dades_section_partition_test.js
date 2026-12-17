/**
 * test/dades_section_partition_test.js
 *
 * Regression tests for /dades dashboard section partitioning, memoized data
 * derivation, O(1) line metadata index, targeted interaction updates, two-phase
 * scroll check batching, Moventis poll deduplication, and boot scope alignment.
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

function makeClassList() {
  const set = new Set();
  return {
    _s: set,
    add(...cls) { cls.forEach(c => set.add(c)); },
    remove(...cls) { cls.forEach(c => set.delete(c)); },
    contains(c) { return set.has(c); },
    toggle(c, v) {
      if (v === undefined) {
        if (set.has(c)) { set.delete(c); return false; }
        set.add(c); return true;
      }
      if (v) set.add(c); else set.delete(c);
      return !!v;
    }
  };
}

/**
 * Lightweight mock element that tracks innerHTML write counts and preserves
 * object identity for nested section slots extracted from rendered markup.
 */
function makeSlot(id, queryFn) {
  let html = '';
  return {
    id,
    writes: 0,
    focusCalls: [],
    dataset: {},
    style: {},
    classList: makeClassList(),
    get innerHTML() { return html; },
    set innerHTML(v) { html = String(v); this.writes++; },
    focus(opts) { this.focusCalls.push(opts || null); },
    addEventListener() {},
    querySelectorAll() { return []; },
    querySelector(sel) { return queryFn ? queryFn(sel) : null; }
  };
}

function buildSampleData() {
  const report = {
    generatedAt: '2026-04-15T10:00:00Z',
    periodHours: 24,
    summary: {
      totalSamples: 1200,
      avgDelay: 125,
      onTimePct: 74,
      pctDelayed: 16,
      pctEarly: 10,
      activeLines: 3,
      activeVehicles: 14,
      totalStopsVisited: 40
    },
    hourly: Array.from({ length: 24 }, (_, h) => ({
      hour: h,
      avgDelay: 60 + (h % 6) * 20,
      sampleCount: 50
    })),
    rankingMostDelayed: [
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '1', name: 'Circular 1', avgDelay: 180, pctDelayed: 25, pctEarly: 5, sampleCount: 400, activeVehicles: 5 },
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '2', name: 'Circular 2', avgDelay: 95, pctDelayed: 12, pctEarly: 8, sampleCount: 350, activeVehicles: 4 },
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '3', name: 'Camí de la Serra', avgDelay: 45, pctDelayed: 6, pctEarly: 12, sampleCount: 200, activeVehicles: 3 }
    ],
    rankingWorstStops: [
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '1', stopId: '101', stopName: 'Plaça Tereses', avgDelay: 210, maxDelay: 480, severeLatePct: 30, arrivalCount: 45, isBottleneck: true, hourly: [{ hour: 8, avgDelay: 240, arrivalCount: 10 }] },
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '2', stopId: '102', stopName: 'Estació Renfe', avgDelay: 140, maxDelay: 320, severeLatePct: 18, arrivalCount: 30, isBottleneck: true, hourly: [{ hour: 9, avgDelay: 150, arrivalCount: 8 }] },
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '3', stopId: '103', stopName: 'Hospital', avgDelay: 65, maxDelay: 180, severeLatePct: 8, arrivalCount: 12, isBottleneck: true, hourly: [{ hour: 10, avgDelay: 70, arrivalCount: 4 }] }
    ],
    allStopDelays: [
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '1', stopId: '101', stopName: 'Plaça Tereses', avgDelay: 210, maxDelay: 480, severeLatePct: 30, arrivalCount: 45, isBottleneck: true, hourly: [{ hour: 8, avgDelay: 240, arrivalCount: 10 }] },
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '2', stopId: '102', stopName: 'Estació Renfe', avgDelay: 140, maxDelay: 320, severeLatePct: 18, arrivalCount: 30, isBottleneck: true, hourly: [{ hour: 9, avgDelay: 150, arrivalCount: 8 }] },
      { agencyId: 'mataro', agency: 'Mataró Bus', lineCode: '3', stopId: '103', stopName: 'Hospital', avgDelay: 65, maxDelay: 180, severeLatePct: 8, arrivalCount: 12, isBottleneck: true, hourly: [{ hour: 10, avgDelay: 70, arrivalCount: 4 }] }
    ],
    agencyPerformance: [
      { agencyId: 'mataro', agency: 'Mataró Bus', avgDelay: 125, onTimePct: 74, pctDelayed: 16, sampleCount: 1200, lines: 3, activeVehicles: 14 }
    ]
  };

  const networkReport = {
    operators: [
      {
        agencyId: 'renfe',
        agency: 'Rodalies',
        tier: 'measured',
        onTimeMaxMins: 3,
        agencyStats: { agency: 'Rodalies', totalVisits: 500, avgDelay: 210, onTimePct: 68, latePct: 24, earlyPct: 8, linesCount: 2 },
        summary: { totalSamples: 500, avgDelay: 210, onTimePct: 68, pctDelayed: 24, pctEarly: 8 },
        rankingMostDelayed: [
          { agencyId: 'renfe', agency: 'Rodalies', lineCode: 'R1', name: 'Molins - Maçanet', avgDelay: 220, pctDelayed: 28, sampleCount: 300 },
          { agencyId: 'renfe', agency: 'Rodalies', lineCode: 'R2', name: 'Castelldefels - Granollers', avgDelay: 180, pctDelayed: 20, sampleCount: 200 }
        ],
        allStopDelays: [
          { agencyId: 'renfe', agency: 'Rodalies', lineCode: 'R1', stopId: 'R1-MAT', stopName: 'Mataró Rodalies', avgDelay: 240, maxDelay: 600, severeLatePct: 35, arrivalCount: 60, isBottleneck: true, hourly: [{ hour: 8, avgDelay: 260, arrivalCount: 15 }] }
        ]
      }
    ]
  };

  const moventisData = {
    source: 'moventis-rt',
    updatedAt: '2026-04-15T10:00:00Z',
    activeBuses: 8,
    trackedLines: 2,
    lines: [
      { agencyId: 'moventis', code: 'C10', name: 'Mataró - Barcelona', color: '#00a651', avgDelay: 190, pctDelayed: 22, pctEarly: 4, samples: 220, activeVehicles: 5 },
      { agencyId: 'moventis', code: 'E11.1', name: 'Exprés Mataró', color: '#0072bc', avgDelay: 110, pctDelayed: 14, pctEarly: 6, samples: 180, activeVehicles: 3 }
    ],
    hourly: Array.from({ length: 24 }, (_, h) => ({
      hour: h,
      avgDelay: 80 + (h % 5) * 15,
      samples: 30
    }))
  };

  const availableLines = [
    { id: '1', code: '1', name: 'Circular 1', color: '#e63946' },
    { id: '2', code: '2', name: 'Circular 2', color: '#457b9d' },
    { id: '3', code: '3', name: 'Camí de la Serra', color: '#2a9d8f' }
  ];

  return { report, networkReport, moventisData, availableLines };
}

function loadObservatoriEnv(extra = {}) {
  const windowListeners = new Map();
  const docListeners = new Map();
  const intervals = [];

  const sandbox = {
    window: {
      location: { search: '', pathname: '/dades', hash: '' },
      history: { replaceState() {} },
      addEventListener(ev, fn) {
        if (!windowListeners.has(ev)) windowListeners.set(ev, []);
        windowListeners.get(ev).push(fn);
      },
      dispatchEvent(ev) {
        const list = windowListeners.get(ev.type) || [];
        list.forEach(fn => fn(ev));
      },
      CustomEvent: class CustomEvent {
        constructor(type, init) { this.type = type; this.detail = init ? init.detail : undefined; }
      }
    },
    CustomEvent: class CustomEvent {
      constructor(type, init) { this.type = type; this.detail = init ? init.detail : undefined; }
    },
    document: {
      activeElement: null,
      body: { dataset: {}, style: {}, classList: makeClassList() },
      getElementById: () => null,
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener(ev, fn) {
        if (!docListeners.has(ev)) docListeners.set(ev, []);
        docListeners.get(ev).push(fn);
      }
    },
    AbortController,
    URLSearchParams,
    console,
    requestAnimationFrame: fn => fn(),
    setTimeout: () => 1,
    clearTimeout() {},
    setInterval(fn, ms) { intervals.push({ fn, ms }); return intervals.length; },
    clearInterval() {},
    Intl, Date, Math, JSON, Object, Array, String, Number, Boolean, Promise, RegExp, Map, Set, Error, Proxy,
    isNaN, parseInt, parseFloat, encodeURIComponent,
    ...extra
  };
  sandbox.globalThis = sandbox;
  sandbox.window.document = sandbox.document;
  vm.createContext(sandbox);
  vm.runInContext(utilsSrc, sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'public/js/observatori.js' });
  return {
    ObservatoriApp: sandbox.__ObservatoriApp,
    sandbox,
    windowListeners,
    docListeners,
    intervals
  };
}

console.log('🧪 Testing /dades dashboard section partitioning, memoization, and scroll batching...');

// 1. Section shell structure & untouched container identity across all 10 local interactions
{
  const slotIds = [
    'journalism-content-container',
    'journalism-operators-container',
    'dades-section-overview-header',
    'dades-section-contrast',
    'dades-section-hourly',
    'dades-section-rankings-bar',
    'dades-section-lines',
    'dades-section-worst-stops',
    'dades-worst-stops-tbody',
    'dades-section-heatmap',
    'stop-drilldown-modal-backdrop',
    'observatori-group-by-line'
  ];
  const focusLog = [];
  const queryTargetMap = new Map();
  const querySelector = sel => {
    if (!queryTargetMap.has(sel)) {
      queryTargetMap.set(sel, {
        selector: sel,
        focus(opts) { focusLog.push({ selector: sel, opts }); }
      });
    }
    return queryTargetMap.get(sel);
  };
  const slots = Object.fromEntries(slotIds.map(id => [id, makeSlot(id, querySelector)]));

  const { ObservatoriApp } = loadObservatoriEnv({
    document: {
      activeElement: null,
      body: { dataset: { dadesScope: 'all' }, style: {}, classList: makeClassList() },
      getElementById: id => slots[id] || null,
      querySelector,
      querySelectorAll: () => []
    }
  });

  const app = Object.create(ObservatoriApp.prototype);
  const { report, networkReport, moventisData, availableLines } = buildSampleData();
  app.currentReport = report;
  app.networkReport = networkReport;
  app.moventisData = moventisData;
  app.availableLines = availableLines;
  app.currentHours = 24;
  app.sorts = {
    mostDelayed: { key: 'avgDelay', asc: false },
    worstStops: { key: 'avgDelay', asc: false },
    agencies: { key: 'avgDelay', asc: false }
  };
  app.filters = { search: '', line: '', minVisits: false, tier: 'all', hourlyOp: 'all' };
  app.stopFilterMode = 'bottlenecks';
  app.groupByLine = false;
  app.linesLimit = 10;
  app.worstStopsLimit = 10;
  app._rebuildLineIndex();

  // Initial full render
  app.renderJournalismReport(report);
  const fullHtml = slots['journalism-content-container'].innerHTML;

  // Verify dedicated section mount IDs exist in shell
  for (const id of [
    'dades-section-overview-header',
    'dades-section-contrast',
    'dades-section-hourly',
    'dades-section-rankings-bar',
    'dades-section-lines',
    'dades-section-worst-stops',
    'dades-worst-stops-tbody',
    'dades-section-heatmap',
    'stop-drilldown-modal-backdrop'
  ]) {
    assert.ok(fullHtml.includes(`id="${id}"`), `shell contains #${id}`);
  }

  // Verify modal backdrop is outside both #dades-section-worst-stops and #dades-section-heatmap
  const worstIdx = fullHtml.indexOf('id="dades-section-worst-stops"');
  const heatmapIdx = fullHtml.indexOf('id="dades-section-heatmap"');
  const modalIdx = fullHtml.indexOf('id="stop-drilldown-modal-backdrop"');
  assert.ok(worstIdx < heatmapIdx && heatmapIdx < modalIdx, 'modal backdrop is placed after worst-stops and heatmap sections');
  assert.ok(!slots['dades-section-heatmap'].innerHTML.includes('stop-drilldown-modal-backdrop'), 'heatmap section does not contain modal backdrop');

  // Snapshot counts and guard renderJournalismReport from being called during local interactions
  let fullRenderCalls = 0;
  const origRender = app.renderJournalismReport.bind(app);
  app.renderJournalismReport = (...args) => { fullRenderCalls++; return origRender(...args); };

  const resetWrites = () => {
    for (const s of Object.values(slots)) s.writes = 0;
    focusLog.length = 0;
  };
  const writtenIds = () => Object.entries(slots).filter(([, s]) => s.writes > 0).map(([id]) => id).sort();

  // Interaction 1: hourly operator selector
  resetWrites();
  app.filters.hourlyOp = 'moventis';
  app._updateHourlySection();
  app._restoreFocus('#dades-hourly-op-select', slots['dades-section-hourly']);
  assert.deepEqual(writtenIds(), ['dades-section-hourly'], 'hourly op change updates only #dades-section-hourly');
  assert.equal(focusLog[0].selector, '#dades-hourly-op-select');
  assert.equal(focusLog[0].opts?.preventScroll, true);

  // Interaction 2: lines limit
  resetWrites();
  app.linesLimit = 20;
  app._updateLinesSection();
  app._restoreFocus('button[data-lines-limit="20"]', slots['dades-section-lines']);
  assert.deepEqual(writtenIds(), ['dades-section-lines'], 'lines limit updates only #dades-section-lines');
  assert.equal(focusLog[0].selector, 'button[data-lines-limit="20"]');

  // Interaction 3: mostDelayed sort
  resetWrites();
  app.handleJournalismSort('mostDelayed', 'lineCode');
  assert.deepEqual(writtenIds(), ['dades-section-lines'], 'mostDelayed sort updates only #dades-section-lines');
  assert.equal(focusLog[0].selector, 'button[data-sort-table="mostDelayed"][data-sort-key="lineCode"]');

  // Interaction 4: agencies sort
  resetWrites();
  app.handleJournalismSort('agencies', 'onTimePct');
  assert.deepEqual(writtenIds(), ['journalism-operators-container'], 'agencies sort updates only #journalism-operators-container');
  assert.equal(focusLog[0].selector, 'button[data-sort-table="agencies"][data-sort-key="onTimePct"]');

  // Interaction 5: groupByLine checkbox -> tbody only (checkbox & heatmap untouched!)
  resetWrites();
  app.groupByLine = true;
  app._updateWorstStopsBody();
  assert.deepEqual(writtenIds(), ['dades-worst-stops-tbody'], 'groupByLine updates only #dades-worst-stops-tbody, leaving checkbox and heatmap untouched');

  // Interaction 6: worstStops sort -> worst-stops + heatmap
  resetWrites();
  app.handleJournalismSort('worstStops', 'visits');
  assert.deepEqual(writtenIds(), ['dades-section-heatmap', 'dades-section-worst-stops'], 'worstStops sort updates worst-stops and heatmap only');
  assert.equal(focusLog[0].selector, 'button[data-sort-table="worstStops"][data-sort-key="visits"]');

  // Interaction 7: worstStopsLimit -> worst-stops + heatmap
  resetWrites();
  app.worstStopsLimit = 20;
  app._updateWorstStopsAndHeatmap();
  assert.deepEqual(writtenIds(), ['dades-section-heatmap', 'dades-section-worst-stops'], 'worst-stops limit updates worst-stops and heatmap only');

  // Interaction 8: stopFilterMode toggle -> worst-stops + heatmap
  resetWrites();
  app.stopFilterMode = 'all';
  app._updateWorstStopsAndHeatmap();
  assert.deepEqual(writtenIds(), ['dades-section-heatmap', 'dades-section-worst-stops'], 'stop mode toggle updates worst-stops and heatmap only');

  // Interaction 9: search input -> lines + worst-stops + heatmap + operators (overview, contrast, hourly, rankings bar stay intact!)
  resetWrites();
  app.filters.search = 'tereses';
  app._updateSearchSections();
  assert.deepEqual(
    writtenIds(),
    ['dades-section-heatmap', 'dades-section-lines', 'dades-section-worst-stops', 'journalism-operators-container'],
    'search updates lines, worst-stops, heatmap, and operators without touching overview, contrast, hourly, or rankings bar'
  );

  // Interaction 10: line pill / tier filter / min-visits -> rankings bar + lines + worst-stops + heatmap
  resetWrites();
  app.filters.tier = 'delayed';
  app._updateRankingFilterSections();
  app._restoreFocus('button[data-filter-tier="delayed"]', slots['dades-section-rankings-bar']);
  assert.deepEqual(
    writtenIds(),
    ['dades-section-heatmap', 'dades-section-lines', 'dades-section-rankings-bar', 'dades-section-worst-stops'],
    'tier/pill/minVisits filters update rankings bar, lines, worst-stops, and heatmap only'
  );
  assert.equal(focusLog[0].selector, 'button[data-filter-tier="delayed"]');

  assert.equal(fullRenderCalls, 0, 'none of the 10 local interactions triggered a full renderJournalismReport');
  ok('all 10 local interactions patch only their target section(s) with focus preservation and zero full re-renders');
}

// 2. Memoized merged operator collections cache & invalidation
{
  const { ObservatoriApp } = loadObservatoriEnv();
  const app = Object.create(ObservatoriApp.prototype);
  const { report, networkReport, moventisData, availableLines } = buildSampleData();
  app.currentReport = report;
  app.networkReport = networkReport;
  app.moventisData = moventisData;
  app.availableLines = availableLines;
  app.currentHours = 24;

  const first = app._getMergedReportData(report);
  const second = app._getMergedReportData(report);
  assert.strictEqual(first, second, 'identical inputs return the exact memoized object reference');
  assert.equal(first.mostDelayed.length, 5, 'merges Mataró Bus (3) + Rodalies (2) lines');

  // Changing moventisData invalidates memo
  app.moventisData = { ...moventisData, activeBuses: 9 };
  const third = app._getMergedReportData(report);
  assert.notStrictEqual(third, first, 'changing moventisData invalidates memoized merged data');

  // Changing hours invalidates memo
  app.currentHours = 168;
  const fourth = app._getMergedReportData(report);
  assert.notStrictEqual(fourth, third, 'changing currentHours invalidates memoized merged data');

  ok('_getMergedReportData caches merged operator collections and invalidates on payload/scope/hours change');
}

// 3. O(1) line color and grouped line metadata index
{
  const { ObservatoriApp } = loadObservatoriEnv();
  const app = Object.create(ObservatoriApp.prototype);
  const { moventisData, availableLines } = buildSampleData();

  let arrayElementReads = 0;
  let arrayFindCalls = 0;
  const trackedAvailable = new Proxy(availableLines, {
    get(target, prop, receiver) {
      if (prop === 'find') arrayFindCalls++;
      if (typeof prop === 'string' && /^\d+$/.test(prop)) arrayElementReads++;
      return Reflect.get(target, prop, receiver);
    }
  });

  app.availableLines = trackedAvailable;
  app.moventisData = moventisData;
  app._rebuildLineIndex();

  // Reset counters after index build
  arrayElementReads = 0;
  arrayFindCalls = 0;

  for (let i = 0; i < 200; i++) {
    assert.equal(app.getLineColor('1', 'mataro'), '#e63946');
    assert.equal(app.getLineColor('C10', 'moventis'), '#00a651');
    const meta = app._getLineMeta('2', 'mataro');
    assert.equal(meta.name, 'Circular 2');
  }
  assert.equal(arrayFindCalls, 0, 'zero Array.prototype.find calls during 600 lookups');
  assert.equal(arrayElementReads, 0, 'zero indexed array reads during 600 lookups');

  // Index updates when availableLines is replaced
  app.availableLines = [{ id: '1', code: '1', name: 'Updated 1', color: '#123456' }];
  assert.equal(app.getLineColor('1', 'mataro'), '#123456', 'auto-rebuilds index when availableLines reference changes');
  assert.equal(app._getLineMeta('1', 'mataro').name, 'Updated 1');

  ok('getLineColor and grouped line header lookups resolve in O(1) via Map index with automatic invalidation');
}

// 4. 60-second Moventis poll deduplication
{
  const { ObservatoriApp } = loadObservatoriEnv();
  const app = Object.create(ObservatoriApp.prototype);
  const { report, moventisData } = buildSampleData();
  app.currentReport = report;
  app.moventisData = moventisData;

  const sig1 = app._moventisSummarySignature(moventisData);
  const sigSame = app._moventisSummarySignature(JSON.parse(JSON.stringify(moventisData)));
  assert.equal(sig1, sigSame, 'identical Moventis payloads produce identical signatures');

  const changed = JSON.parse(JSON.stringify(moventisData));
  changed.activeBuses = 11;
  assert.notEqual(sig1, app._moventisSummarySignature(changed), 'changed Moventis payload produces a different signature');

  ok('Moventis summary signature accurately detects unchanged vs changed poll payloads');
}

// 5. Two-phase batched initObservatoriTableScrolls(root)
{
  const trace = [];
  function makeScrollWrapper(name, opts = {}) {
    const hint = {
      _display: '',
      style: {
        get display() { return hint._display; },
        set display(v) { trace.push(`W:${name}:hint`); hint._display = v; }
      }
    };
    const cl = {
      toggle(cls, val) { trace.push(`W:${name}:${cls}=${val}`); },
      remove(...cls) { trace.push(`W:${name}:rm:${cls.join(',')}`); }
    };
    const container = {
      querySelector: sel => sel === '.observatori-table-scroll-hint' ? hint : null
    };
    return {
      dataset: {},
      classList: cl,
      closest: sel => sel === '.observatori-table-container' ? container : null,
      addEventListener() {},
      removeEventListener() {},
      get scrollWidth() { trace.push(`R:${name}:sw`); return opts.sw ?? 800; },
      get clientWidth() { trace.push(`R:${name}:cw`); return opts.cw ?? 400; },
      get scrollLeft() { trace.push(`R:${name}:sl`); return opts.sl ?? 0; },
      get scrollHeight() { trace.push(`R:${name}:sh`); return opts.sh ?? 500; },
      get clientHeight() { trace.push(`R:${name}:ch`); return opts.ch ?? 300; },
      get scrollTop() { trace.push(`R:${name}:st`); return opts.st ?? 0; }
    };
  }

  const w1 = makeScrollWrapper('w1');
  const w2 = makeScrollWrapper('w2', { sw: 300, cw: 400 });
  const w3 = makeScrollWrapper('w3');
  const w4 = makeScrollWrapper('w4');
  const scopedRoot = {
    querySelectorAll: sel => sel === '.observatori-table-wrapper' ? [w1, w2] : []
  };

  const { ObservatoriApp } = loadObservatoriEnv({
    document: {
      body: { dataset: {}, style: {}, classList: makeClassList() },
      getElementById: () => null,
      querySelector: () => null,
      querySelectorAll: sel => sel === '.observatori-table-wrapper' ? [w1, w2, w3, w4] : []
    }
  });
  const app = Object.create(ObservatoriApp.prototype);

  // Full-document check: all reads must happen strictly before any write
  trace.length = 0;
  app.initObservatoriTableScrolls();
  const phases = trace.map(e => e[0]).join('');
  assert.match(phases, /^R+W+$/, `all geometry reads must precede all DOM writes (got ${phases})`);
  assert.ok(trace.some(e => e.startsWith('R:w4:')), 'measures all 4 document wrappers');

  // Scoped root check: only w1 and w2 measured/written, still strictly R+W+
  trace.length = 0;
  app.initObservatoriTableScrolls(scopedRoot);
  const scopedPhases = trace.map(e => e[0]).join('');
  assert.match(scopedPhases, /^R+W+$/, `scoped check reads must precede writes (got ${scopedPhases})`);
  assert.ok(trace.some(e => e.startsWith('R:w1:')) && trace.some(e => e.startsWith('R:w2:')), 'measures wrappers inside root');
  assert.ok(!trace.some(e => e.includes(':w3:') || e.includes(':w4:')), 'does not touch wrappers outside root');

  ok('initObservatoriTableScrolls batches all geometry reads before writes and respects scoped root');
}

// 6. Boot scope alignment between observatori.js and operators.js (zero duplicate initial render)
(async () => {
  const opsSection = makeSlot('operators-section');
  opsSection.hidden = true;
  const opsBody = makeSlot('operators-body');
  const opsUpdated = makeSlot('operators-updated');

  const fetchMock = async (url) => ({
    ok: true,
    json: async () => {
      if (String(url).includes('/api/analytics/operators')) {
        return {
          generatedAt: '2026-04-15T10:00:00Z',
          operators: [{ id: 'renfe', name: 'Rodalies', shortName: 'Rodalies', tier: 'measured', visits: 500 }]
        };
      }
      if (String(url).includes('/api/moventis')) return { enabled: true };
      return { lines: [], operators: [] };
    }
  });

  const scopeDocListeners = new Map();
  const { ObservatoriApp, sandbox } = loadObservatoriEnv({
    fetch: fetchMock,
    document: {
      activeElement: null,
      hidden: false,
      body: { dataset: {}, style: {}, classList: makeClassList() },
      getElementById: id => ({
        'operators-section': opsSection,
        'operators-body': opsBody,
        'operators-updated': opsUpdated
      }[id] || null),
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener(ev, fn) {
        if (!scopeDocListeners.has(ev)) scopeDocListeners.set(ev, []);
        scopeDocListeners.get(ev).push(fn);
      },
      dispatchEvent(ev) {
        (scopeDocListeners.get(ev.type) || []).forEach(fn => fn(ev));
      }
    }
  });
  const { report } = buildSampleData();

  // Construct ObservatoriApp instance with minimal state before operators.js sets dataset.dadesScope
  const app = Object.create(ObservatoriApp.prototype);
  app.currentReport = report;
  app.networkReport = null;
  app.moventisData = null;
  app.availableLines = [];
  app.currentHours = 24;
  app.sorts = {
    mostDelayed: { key: 'avgDelay', asc: false },
    worstStops: { key: 'avgDelay', asc: false },
    agencies: { key: 'avgDelay', asc: false }
  };
  app.filters = { search: '', line: '', minVisits: false, tier: 'all', hourlyOp: 'all' };
  app.stopFilterMode = 'bottlenecks';
  app.groupByLine = false;
  app.linesLimit = 10;
  app.worstStopsLimit = 10;

  let renderCount = 0;
  app.renderJournalismReport = function (r) {
    renderCount++;
    this._lastRenderedScope = this._activeScopeKey();
    void r;
  };
  app._updateOperatorsBadge = () => {};
  app.loadPeriodData = () => {};

  // Wire up the same arribo:scope listener that init() registers on document
  sandbox.document.addEventListener('arribo:scope', ev => app.onScopeChange(ev.detail));

  // Initial render happens BEFORE operators.js sets document.body.dataset.dadesScope
  assert.equal(sandbox.document.body.dataset.dadesScope, undefined, 'dadesScope is unset before operators.js boots');
  assert.equal(app._activeScopeKey(), 'all|all', '_activeScopeKey defaults to all|all matching operators.js');
  app.renderJournalismReport(report);
  assert.equal(renderCount, 1, 'initial render runs once');

  // Now operators.js boots, fetches /api/analytics/operators, sets dadesScope="all", and dispatches arribo:scope
  vm.runInContext(opsSrc, sandbox, { filename: 'public/js/operators.js' });
  await new Promise(resolve => setImmediate(resolve));
  await new Promise(resolve => setImmediate(resolve));

  assert.equal(sandbox.document.body.dataset.dadesScope, 'all', 'operators.js sets dadesScope="all" on boot');
  assert.equal(renderCount, 1, 'boot arribo:scope does NOT trigger a duplicate full render');

  // Explicit user scope change MUST still trigger a re-render
  sandbox.document.body.dataset.dadesScope = 'moventis';
  sandbox.document.body.dataset.scope = 'moventis';
  sandbox.document.dispatchEvent(new sandbox.CustomEvent('arribo:scope', {
    detail: { scope: 'moventis', dadesScope: 'moventis', busOps: ['moventis'], railOps: [] }
  }));
  assert.equal(renderCount, 2, 'explicit scope switch to moventis triggers a full render');

  ok('boot scope alignment prevents duplicate initial render when operators.js dispatches arribo:scope');
  console.log('🎉 ALL /DADES SECTION PARTITION ASSERTIONS PASSED!');
})().catch(err => {
  console.error(err);
  process.exit(1);
});
