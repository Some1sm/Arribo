const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { performance } = require('node:perf_hooks');

const ROOT = path.join(__dirname, '..');
const utilsSrc = fs.readFileSync(path.join(ROOT, 'public/js/utils.js'), 'utf8');
const stopFeaturesSrc = fs.readFileSync(path.join(ROOT, 'public/js/stopFeatures.js'), 'utf8');
const appSrc = fs.readFileSync(path.join(ROOT, 'public/js/app.js'), 'utf8');

function createHarness(opts = {}) {
  const elements = new Map();
  const writeCounts = {
    'stops-list-scroll': 0,
    'stops-schematic-scroll': 0,
    'target-stop-select': 0
  };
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
        } else if (force) {
          set.add(c);
        } else {
          set.delete(c);
        }
      },
      contains(c) { return set.has(c); }
    };
  }

  function makeEl(id) {
    const listeners = new Map();
    const attrs = new Map();
    let html = '';
    const el = {
      id,
      value: '',
      textContent: '',
      hidden: false,
      style: {},
      dataset: {},
      classList: makeClassList(),
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of listeners.get(ev.type) || []) fn(ev);
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      appendChild() {},
      insertBefore() {},
      focus() {},
      contains() { return false; }
    };
    Object.defineProperty(el, 'innerHTML', {
      get() { return html; },
      set(val) {
        html = String(val);
        if (Object.prototype.hasOwnProperty.call(writeCounts, id)) {
          writeCounts[id] += 1;
        }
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
      const suffix = vars ? `:${JSON.stringify(vars)}` : '';
      return `${currentLang}:${k}${suffix}`;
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
    localStorage: {
      getItem() { return null; },
      setItem() {}
    },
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
  vm.runInContext(utilsSrc, sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(stopFeaturesSrc, sandbox);
  vm.runInContext(`${appSrc}\nthis.__TransitApp = TransitApp;`, sandbox);

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.activeLineId = 'L1';
  app.activeDirection = 'both';
  app.stopsViewMode = 'schematic';
  app.targetStopsByLine = { L1: 'A1' };
  app.allStops = [];
  app.activeBuses = [
    {
      vehicleId: '2670',
      vehicleRef: '2670',
      latitude: 41.5405,
      longitude: 2.4455,
      direction: '0',
      delayMins: 2,
      isRealTime: true,
      speedKmh: 28
    },
    {
      vehicleId: '2671',
      vehicleRef: '2671',
      latitude: 41.5605,
      longitude: 2.4460,
      direction: '1',
      delayMins: 0,
      isRealTime: true,
      speedKmh: 22
    }
  ];
  app.loadLineSchedule = () => {};

  return {
    app,
    document: documentObj,
    writeCounts,
    i18n,
    getEl(id) { return documentObj.getElementById(id); }
  };
}

function makeTwoDirectionLineData(stopsPerDir = 50) {
  const buildDirStops = (prefix, baseLat) => Array.from({ length: stopsPerDir }, (_, i) => ({
    id: `${prefix}${i + 1}`,
    code: `${prefix}${i + 1}`,
    name: `Parada ${prefix} ${i + 1}`,
    zone: 'Mataró',
    latitude: baseLat + i * 0.0005,
    longitude: 2.445 + i * 0.0004,
    isCancelled: false,
    divertedBy: '',
    boardOnly: false,
    alightOnly: false
  }));
  const dir0Stops = buildDirStops('A', 41.54);
  const dir1Stops = buildDirStops('B', 41.56);
  return {
    id: 'L1',
    code: 'L1',
    direction: 'both',
    lineColor: '#009485',
    secondaryColor: '#38bdf8',
    stops: dir0Stops,
    allDirections: [
      { dirId: '0', name: 'Hospital -> Rodalies', stops: dir0Stops },
      { dirId: '1', name: 'Rodalies -> Hospital', stops: dir1Stops }
    ]
  };
}

// 1. Repeated unchanged refreshes in list mode (10 ticks, 100 stops)
{
  const h = createHarness();
  h.app.stopsViewMode = 'list';
  const lineData = makeTwoDirectionLineData(50);
  h.app.activeLineData = lineData;

  const t0 = performance.now();
  for (let i = 0; i < 10; i++) {
    h.app.renderStopsBrowser(lineData, 'L1');
  }
  const elapsedMs = (performance.now() - t0).toFixed(2);

  assert.equal(h.writeCounts['stops-list-scroll'], 1, 'list mode should write #stops-list-scroll once across 10 unchanged ticks');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 0, 'list mode should not write #stops-schematic-scroll');
  assert.equal(h.getEl('stops-total-count').textContent, '100 (50 + 50)');
  assert.ok(h.getEl('stops-list-scroll').innerHTML.includes('Parada A 1'));
  console.log(`PASS 1: list mode 10 ticks -> listWrites=1, schematicWrites=0 (${elapsedMs}ms)`);
}

// 2. Repeated unchanged refreshes in schematic mode (10 ticks, 100 stops)
{
  const h = createHarness();
  h.app.stopsViewMode = 'schematic';
  const lineData = makeTwoDirectionLineData(50);
  h.app.activeLineData = lineData;

  const t0 = performance.now();
  for (let i = 0; i < 10; i++) {
    h.app.renderStopsBrowser(lineData, 'L1');
  }
  const elapsedMs = (performance.now() - t0).toFixed(2);

  assert.equal(h.writeCounts['stops-list-scroll'], 0, 'schematic mode must not rebuild hidden #stops-list-scroll');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1, 'schematic mode should write #stops-schematic-scroll once across 10 unchanged ticks');
  assert.equal(h.getEl('stops-total-count').textContent, '100 (50 + 50)');
  assert.ok(h.getEl('stops-schematic-scroll').innerHTML.includes('Parada A 1'));
  console.log(`PASS 2: schematic mode 10 ticks -> listWrites=0, schematicWrites=1 (${elapsedMs}ms)`);
}

// 3. Schedule mode skips both list and schematic writes but updates #stops-total-count
{
  const h = createHarness();
  h.app.stopsViewMode = 'schedule';
  const lineData = makeTwoDirectionLineData(50);
  h.app.activeLineData = lineData;

  for (let i = 0; i < 5; i++) {
    h.app.renderStopsBrowser(lineData, 'L1');
  }

  assert.equal(h.writeCounts['stops-list-scroll'], 0, 'schedule mode must not write #stops-list-scroll');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 0, 'schedule mode must not write #stops-schematic-scroll');
  assert.equal(h.getEl('stops-total-count').textContent, '100 (50 + 50)');
  console.log('PASS 3: schedule mode skips DOM rebuilds while keeping #stops-total-count current');
}

// 4. Switching from schematic to list mode via setStopsViewMode populates #stops-list-scroll on demand
{
  const h = createHarness();
  h.app.stopsViewMode = 'schematic';
  const lineData = makeTwoDirectionLineData(50);
  h.app.activeLineData = lineData;

  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 0);
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1);

  h.app.setStopsViewMode('list');
  assert.equal(h.writeCounts['stops-list-scroll'], 1, 'switching to list mode should render #stops-list-scroll on demand');
  assert.ok(h.getEl('stops-list-scroll').innerHTML.includes('Parada B 50'));

  // Subsequent unchanged tick in list mode is skipped
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 1, 'subsequent unchanged tick in list mode should skip rebuild');

  // Switching back to schematic with unchanged data skips schematic rebuild
  h.app.setStopsViewMode('schematic');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1, 'switching back to schematic with unchanged data reuses existing DOM');
  console.log('PASS 4: setStopsViewMode("list") populates #stops-list-scroll on demand');
}

// 5. Invalidation triggers: target stop, stop flags, vehicle coords/delay, i18n language
{
  const h = createHarness();
  h.app.stopsViewMode = 'list';
  const lineData = makeTwoDirectionLineData(10);
  h.app.activeLineData = lineData;

  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 1);

  // Changing targetStopsByLine triggers fresh render
  h.app.targetStopsByLine.L1 = 'A2';
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 2, 'changing target stop should invalidate list fingerprint');

  // Changing stop isCancelled flag triggers fresh render
  lineData.allDirections[0].stops[2].isCancelled = true;
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 3, 'changing isCancelled should invalidate list fingerprint');

  // Changing stop boardOnly flag triggers fresh render
  lineData.allDirections[0].stops[3].boardOnly = true;
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 4, 'changing boardOnly should invalidate list fingerprint');

  // Changing stop alightOnly flag triggers fresh render
  lineData.allDirections[1].stops[0].alightOnly = true;
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 5, 'changing alightOnly should invalidate list fingerprint');

  // Changing i18n language triggers fresh render in list mode and updates localized labels
  assert.ok(h.getEl('stops-list-scroll').innerHTML.includes('ca:timeline.goTo'));
  h.i18n.setLang('es');
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 6, 'changing language should invalidate list fingerprint');
  assert.ok(h.getEl('stops-list-scroll').innerHTML.includes('es:timeline.goTo'), 'list view should render Spanish labels after language switch');
  assert.ok(h.getEl('stops-list-scroll').innerHTML.includes('es:stops.filterDir'), 'list view filter button should update after language switch');

  // Switch to schematic mode and test schematic invalidation triggers
  h.app.setStopsViewMode('schematic');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1);

  // Unchanged schematic tick is skipped
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1);

  // Moving vehicle coordinates triggers fresh schematic render
  h.app.activeBuses[0].latitude = 41.5425;
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 2, 'changing vehicle coordinates should invalidate schematic fingerprint');

  // Changing vehicle delay triggers fresh schematic render
  h.app.activeBuses[0].delayMins = 6;
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 3, 'changing vehicle delay should invalidate schematic fingerprint');

  // Changing target stop in schematic mode triggers fresh render
  h.app.targetStopsByLine.L1 = 'B1';
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 4, 'changing target stop should invalidate schematic fingerprint');

  // Changing i18n language in schematic mode triggers fresh render and updates localized labels
  assert.ok(h.getEl('stops-schematic-scroll').innerHTML.includes('es:timeline.goTo'));
  h.i18n.setLang('en');
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 5, 'changing language should invalidate schematic fingerprint');
  assert.ok(h.getEl('stops-schematic-scroll').innerHTML.includes('en:timeline.goTo'), 'schematic view should render English labels after language switch');
  assert.ok(h.getEl('stops-schematic-scroll').innerHTML.includes('en:timeline.bothSummary'), 'schematic header summary should update after language switch');

  console.log('PASS 5: all list and schematic invalidation triggers cause fresh renders');
}

// 6. Empty stop array transitions clear stale rows and update #stops-total-count
{
  const h = createHarness();
  h.app.stopsViewMode = 'list';
  h.app.activeDirection = '1';
  const stops = [
    { id: 'S1', code: 'S1', name: 'Parada 1', zone: 'Mataró', latitude: 41.54, longitude: 2.44 },
    { id: 'S2', code: 'S2', name: 'Parada 2', zone: 'Mataró', latitude: 41.541, longitude: 2.441 }
  ];

  h.app.renderStopsBrowser(stops, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 1);
  assert.equal(h.getEl('stops-total-count').textContent, 2);
  assert.ok(h.getEl('stops-list-scroll').innerHTML.includes('Parada 1'));

  // Transition to empty array must clear stale rows
  h.app.renderStopsBrowser([], 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 2, 'empty stop array must clear stale rows');
  assert.equal(h.getEl('stops-list-scroll').innerHTML, '');
  assert.equal(h.getEl('stops-total-count').textContent, 0);

  // Transition back to populated stops renders again
  h.app.renderStopsBrowser(stops, 'L1');
  assert.equal(h.writeCounts['stops-list-scroll'], 3, 'returning from empty stop array must re-render rows');
  assert.ok(h.getEl('stops-list-scroll').innerHTML.includes('Parada 1'));
  assert.equal(h.getEl('stops-total-count').textContent, 2);

  console.log('PASS 6: empty stop array transitions clear stale rows and update #stops-total-count');
}

// 7. populateSelect deduplicates unchanged polling ticks and rebuilds localized optgroup labels on language switch
{
  const h = createHarness();
  assert.equal(typeof h.i18n.getLang, 'undefined', 'test mock must match ArriboI18n.lang getter without synthetic getLang()');
  const twoDir = makeTwoDirectionLineData(5);
  const secondaryStopsLineData = {
    id: 'L1',
    code: 'L1',
    direction: 'both',
    stops: twoDir.allDirections[0].stops,
    secondaryStops: twoDir.allDirections[1].stops
  };
  h.app.activeLineData = secondaryStopsLineData;

  h.app.populateSelect('target-stop-select', secondaryStopsLineData, 'A1');
  assert.equal(h.writeCounts['target-stop-select'], 1, 'initial populateSelect should populate #target-stop-select');
  assert.ok(h.getEl('target-stop-select').innerHTML.includes('ca:timeline.dir1'), 'initial optgroup should use Catalan dir1 label');
  assert.ok(h.getEl('target-stop-select').innerHTML.includes('ca:timeline.dir2'), 'initial optgroup should use Catalan dir2 label');

  // Unchanged polling ticks skip innerHTML rebuild and still sync selected value
  h.app.populateSelect('target-stop-select', secondaryStopsLineData, 'A1');
  h.app.populateSelect('target-stop-select', secondaryStopsLineData, 'A2');
  assert.equal(h.writeCounts['target-stop-select'], 1, 'unchanged polling ticks must not rebuild #target-stop-select');
  assert.equal(h.getEl('target-stop-select').value, 'A2', 'selectedId change without list change should update select.value in place');

  // Switching language invalidates fingerprint and updates localized optgroup labels
  h.i18n.setLang('es');
  h.app.populateSelect('target-stop-select', secondaryStopsLineData, 'A2');
  assert.equal(h.writeCounts['target-stop-select'], 2, 'switching to Spanish should invalidate #target-stop-select fingerprint');
  assert.ok(h.getEl('target-stop-select').innerHTML.includes('es:timeline.dir1'), 'Spanish optgroup should use es:timeline.dir1');
  assert.ok(h.getEl('target-stop-select').innerHTML.includes('es:timeline.dir2'), 'Spanish optgroup should use es:timeline.dir2');

  h.i18n.setLang('en');
  h.app.populateSelect('target-stop-select', secondaryStopsLineData, 'A2');
  assert.equal(h.writeCounts['target-stop-select'], 3, 'switching to English should invalidate #target-stop-select fingerprint');
  assert.ok(h.getEl('target-stop-select').innerHTML.includes('en:timeline.dir1'), 'English optgroup should use en:timeline.dir1');
  assert.ok(h.getEl('target-stop-select').innerHTML.includes('en:timeline.dir2'), 'English optgroup should use en:timeline.dir2');

  console.log('PASS 7: populateSelect deduplicates unchanged ticks and updates localized labels on language switch');
}

console.log('ALL STOPS BROWSER RENDER GUARD TESTS PASSED');
