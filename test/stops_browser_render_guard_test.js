const assert = require('node:assert/strict');
const vm = require('node:vm');
const { performance } = require('node:perf_hooks');
const fl = require('./helpers/frontendLoader.cjs');

function createHarness(opts = {}) {
  const elements = new Map();
  const writeCounts = {
    'stops-list-scroll': 0,
    'stops-schematic-scroll': 0,
    'target-stop-select': 0
  };
  const slotWriteCounts = {
    count: 0,
    docked: 0,
    segment: 0,
    bytes: 0
  };
  let currentLang = opts.lang || 'ca';

  function extractSlotElements(html, tagName, className, kind) {
    const results = [];
    const openRe = new RegExp(`<${tagName}\\b[^>]*class="[^"]*\\b${className}\\b[^"]*"[^>]*>`, 'g');
    const tagTokenRe = new RegExp(`<(\\/?)${tagName}\\b[^>]*>`, 'g');
    let match;
    while ((match = openRe.exec(html)) !== null) {
      const openTag = match[0];
      const contentStart = match.index + openTag.length;
      let depth = 1;
      tagTokenRe.lastIndex = contentStart;
      let endIdx = contentStart;
      let token;
      while ((token = tagTokenRe.exec(html)) !== null) {
        if (token[1] === '/') {
          depth -= 1;
          if (depth === 0) {
            endIdx = token.index;
            break;
          }
        } else {
          depth += 1;
        }
      }
      const attrs = new Map();
      const attrRe = /([a-zA-Z0-9_-]+)="([^"]*)"/g;
      let aMatch;
      while ((aMatch = attrRe.exec(openTag)) !== null) {
        attrs.set(aMatch[1], aMatch[2]);
      }
      let slotHtml = html.slice(contentStart, endIdx);
      const classList = makeClassList();
      for (const cls of String(attrs.get('class') || '').split(/\s+/)) {
        if (cls) classList.add(cls);
      }
      const node = {
        isConnected: true,
        classList,
        getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
        setAttribute(k, v) { attrs.set(k, String(v)); }
      };
      Object.defineProperty(node, 'innerHTML', {
        get() { return slotHtml; },
        set(val) {
          slotHtml = String(val);
          slotWriteCounts[kind] += 1;
          slotWriteCounts.bytes += slotHtml.length;
        },
        enumerable: true,
        configurable: true
      });
      results.push(node);
    }
    return results;
  }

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
    let schematicSlots = {
      counts: [],
      docked: [],
      segments: [],
      allNodes: new Set()
    };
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
      querySelector(sel) {
        const list = el.querySelectorAll(sel);
        return list.length > 0 ? list[0] : null;
      },
      querySelectorAll(sel) {
        if (id !== 'stops-schematic-scroll') return [];
        if (sel === '.schematic-bus-active-count[data-dir-id]') return schematicSlots.counts;
        if (sel === '.schematic-docked-buses-container[data-dir-id][data-stop-idx]') return schematicSlots.docked;
        if (sel === '.schematic-segment-buses[data-dir-id][data-stop-idx]') return schematicSlots.segments;
        return [];
      },
      appendChild() {},
      insertBefore() {},
      focus() {},
      contains(node) {
        return Boolean(node && node.isConnected && schematicSlots.allNodes.has(node));
      }
    };
    Object.defineProperty(el, 'innerHTML', {
      get() { return html; },
      set(val) {
        html = String(val);
        if (Object.prototype.hasOwnProperty.call(writeCounts, id)) {
          writeCounts[id] += 1;
        }
        if (id === 'stops-schematic-scroll') {
          for (const oldNode of schematicSlots.allNodes) {
            oldNode.isConnected = false;
          }
          const counts = extractSlotElements(html, 'span', 'schematic-bus-active-count', 'count');
          const docked = extractSlotElements(html, 'div', 'schematic-docked-buses-container', 'docked');
          const segments = extractSlotElements(html, 'div', 'schematic-segment-buses', 'segment');
          schematicSlots = {
            counts,
            docked,
            segments,
            allNodes: new Set([...counts, ...docked, ...segments])
          };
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
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext([fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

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
    sandbox,
    writeCounts,
    slotWriteCounts,
    i18n,
    getEl(id) { return documentObj.getElementById(id); },
    getSchematicCountEl(dirId) {
      return documentObj.getElementById('stops-schematic-scroll')
        .querySelectorAll('.schematic-bus-active-count[data-dir-id]')
        .find(n => n.getAttribute('data-dir-id') === String(dirId)) || null;
    },
    getSchematicDockedSlot(dirId, stopIdx) {
      return documentObj.getElementById('stops-schematic-scroll')
        .querySelectorAll('.schematic-docked-buses-container[data-dir-id][data-stop-idx]')
        .find(n => n.getAttribute('data-dir-id') === String(dirId) && n.getAttribute('data-stop-idx') === String(stopIdx)) || null;
    },
    getSchematicSegmentSlot(dirId, stopIdx) {
      return documentObj.getElementById('stops-schematic-scroll')
        .querySelectorAll('.schematic-segment-buses[data-dir-id][data-stop-idx]')
        .find(n => n.getAttribute('data-dir-id') === String(dirId) && n.getAttribute('data-stop-idx') === String(stopIdx)) || null;
    }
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

  // Moving vehicle coordinates patches vehicle slots in place (zero #stops-schematic-scroll.innerHTML writes)
  const dockedWritesBeforeMove = h.slotWriteCounts.docked;
  const segWritesBeforeMove = h.slotWriteCounts.segment;
  h.app.activeBuses[0].latitude = 41.5425;
  h.app.activeBuses[0].longitude = 2.4470;
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1, 'moving vehicle coordinates must patch in place without rewriting #stops-schematic-scroll');
  assert.ok(
    (h.slotWriteCounts.docked - dockedWritesBeforeMove) + (h.slotWriteCounts.segment - segWritesBeforeMove) > 0,
    'moving vehicle coordinates must update affected bus slots in place'
  );
  assert.equal(h.getSchematicDockedSlot('0', 1).innerHTML, '', 'vacated docked slot must be cleared');
  assert.ok(h.getSchematicDockedSlot('0', 5).innerHTML.includes('data-vehicle-id="2670"'), 'moved bus must appear in new docked slot');

  // Changing vehicle speed (in-transit, ~120m perpendicular from stop 6) patches slot in place with zero container rebuilds
  h.app.activeBuses[0].latitude = 41.5424;
  h.app.activeBuses[0].longitude = 2.4486;
  h.app.activeBuses[0].speedKmh = 34;
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1, 'changing vehicle speed must patch in place without rewriting #stops-schematic-scroll');
  assert.equal(h.getSchematicDockedSlot('0', 5).innerHTML, '', 'bus moving into segment must clear previous docked slot');
  assert.ok(h.getSchematicSegmentSlot('0', 6).innerHTML.includes('34 km/h'), 'in-transit slot must reflect updated speed');

  // Changing vehicle delay patches slot in place with zero container rebuilds
  h.app.activeBuses[0].delayMins = 6;
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1, 'changing vehicle delay must patch in place without rewriting #stops-schematic-scroll');
  assert.ok(h.getSchematicSegmentSlot('0', 6).innerHTML.includes('+6 min'), 'bus chip must reflect updated delay');
  assert.ok(h.getSchematicSegmentSlot('0', 6).innerHTML.includes('delay-late'), 'bus chip must reflect updated delay class');

  // Changing active bus count updates header and direction active counts in place
  h.app.activeBuses.push({
    vehicleId: '2672',
    vehicleRef: '2672',
    latitude: 41.5400,
    longitude: 2.4450,
    direction: '0',
    delayMins: 0,
    isRealTime: true,
    speedKmh: 0
  });
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 1, 'adding a bus must patch counts and slots in place');
  assert.ok(h.getSchematicCountEl('__header__').innerHTML.includes('&quot;n&quot;:3'), 'header active count must update in place to 3');
  assert.ok(h.getSchematicCountEl('0').innerHTML.includes('&quot;n&quot;:2'), 'dir 0 active count must update in place to 2');

  // Changing target stop in schematic mode triggers full topology rebuild
  h.app.targetStopsByLine.L1 = 'B1';
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 2, 'changing target stop should invalidate schematic topology fingerprint');

  // Changing i18n language in schematic mode triggers full topology rebuild and updates localized labels
  assert.ok(h.getEl('stops-schematic-scroll').innerHTML.includes('es:timeline.goTo'));
  h.i18n.setLang('en');
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], 3, 'changing language should invalidate schematic topology fingerprint');
  assert.ok(h.getEl('stops-schematic-scroll').innerHTML.includes('en:timeline.goTo'), 'schematic view should render English labels after language switch');
  assert.ok(h.getEl('stops-schematic-scroll').innerHTML.includes('en:timeline.bothSummary'), 'schematic header summary should update after language switch');

  console.log('PASS 5: list invalidation, schematic in-place vehicle patching, and topology rebuild triggers verified');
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

// 8. 30-tick moving-bus schematic regression test & poll benchmark (80 stops, 10 buses, active search)
{
  const h = createHarness();
  h.app.stopsViewMode = 'schematic';
  h.app.activeDirection = 'both';
  const lineData = makeTwoDirectionLineData(40); // 80 stops total (40 + 40)
  h.app.activeLineData = lineData;
  h.getEl('stop-search-input').value = 'Parada A 10';

  const filterCalls = [];
  h.app.filterSchematicStops = (q) => { filterCalls.push(q); };

  // Build 10 buses: 5 in dir 0 (explicit dir), 3 in dir 1 (explicit dir), 2 using proximity fallback (no direction)
  const buildTickBuses = (tick) => {
    const buses = [];
    for (let i = 0; i < 10; i++) {
      const isDir0 = i < 5 || i === 8;
      const dirStops = lineData.allDirections[isDir0 ? 0 : 1].stops;
      const stopIdx = (i * 3 + Math.floor(tick / 2)) % (dirStops.length - 1);
      const docked = (tick % 2) === 0;
      const baseStop = dirStops[stopIdx];
      // Offset ~6m when docked, ~120m perpendicular (-0.0006 lat, +0.0012 lon) when in-transit (>70m from all stops)
      const lat = baseStop.latitude + (docked ? 0.00005 : -0.0006);
      const lon = baseStop.longitude + (docked ? 0.00005 : 0.0012);
      const bus = {
        vehicleId: `V${i + 1}`,
        vehicleRef: `26${70 + i}`,
        latitude: lat,
        longitude: lon,
        delayMins: (tick + i) % 6,
        isRealTime: true,
        speedKmh: docked ? 0 : 18 + ((tick + i) % 15)
      };
      if (i < 8) {
        bus.direction = isDir0 ? '0' : '1';
      }
      buses.push(bus);
    }
    return buses;
  };

  // Track Math.sqrt calls inside sandbox during patch ticks
  let sqrtCalls = 0;
  const origSqrt = h.sandbox.Math.sqrt;
  h.sandbox.Math.sqrt = (...args) => {
    sqrtCalls += 1;
    return origSqrt(...args);
  };

  // Tick 0: initial topology build
  h.app.activeBuses = buildTickBuses(0);
  const t0 = performance.now();
  h.app.renderStopsBrowser(lineData, 'L1');
  const fullBuildHtmlBytes = h.getEl('stops-schematic-scroll').innerHTML.length;

  assert.equal(h.writeCounts['stops-schematic-scroll'], 1, 'initial tick should perform 1 full schematic build');
  assert.equal(filterCalls.length, 1, 'initial build should run filterSchematicStops once');
  sqrtCalls = 0;
  const slotBytesBeforePatches = h.slotWriteCounts.bytes;

  // Ticks 1..29: 29 live poll updates with moving buses
  for (let tick = 1; tick < 30; tick++) {
    h.app.activeBuses = buildTickBuses(tick);
    h.app.renderStopsBrowser(lineData, 'L1');
  }
  const elapsedMs = (performance.now() - t0).toFixed(2);
  const patchBytesTotal = h.slotWriteCounts.bytes - slotBytesBeforePatches;
  const fullRebuildBaselineBytes = fullBuildHtmlBytes * 29;
  h.sandbox.Math.sqrt = origSqrt;

  assert.equal(h.writeCounts['stops-schematic-scroll'], 1, '29 moving-bus poll ticks must perform 0 full #stops-schematic-scroll.innerHTML writes');
  assert.equal(filterCalls.length, 1, '29 moving-bus poll ticks must not re-run filterSchematicStops/scrollIntoView');
  assert.equal(sqrtCalls, 0, 'squared-distance snapping must perform 0 Math.sqrt calls on patch ticks');
  assert.ok(patchBytesTotal > 0, 'moving buses must patch slot innerHTML');
  assert.ok(patchBytesTotal < fullRebuildBaselineBytes * 0.25, 'in-place slot patching must write a small fraction of full-rebuild HTML bytes');

  // Verify final tick bus V1 is placed in-transit (tick 29 is odd) and previous docked slot is empty
  const finalStopIdx = Math.floor(29 / 2) % 39;
  assert.equal(h.getSchematicDockedSlot('0', finalStopIdx).innerHTML, '', 'V1 previous docked slot must be cleared on in-transit tick');
  assert.ok(
    h.getSchematicSegmentSlot('0', finalStopIdx).innerHTML.includes('data-vehicle-id="V1"') ||
    h.getSchematicSegmentSlot('0', Math.min(38, finalStopIdx + 1)).innerHTML.includes('data-vehicle-id="V1"'),
    'V1 must be rendered in its updated in-transit segment slot'
  );

  // Edge case: external DOM clear falls back cleanly to a full rebuild
  h.getEl('stops-schematic-scroll').innerHTML = '';
  const writesAfterClear = h.writeCounts['stops-schematic-scroll'];
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], writesAfterClear + 1, 'external DOM clear must fall back to full rebuild');
  assert.ok(h.getEl('stops-schematic-scroll').innerHTML.includes('Parada A 1'), 'fallback rebuild must restore full schematic DOM');

  // Edge case: secondaryStops fallback + zero-coordinate bus patching
  const secondaryLineData = {
    id: 'L2',
    code: 'L2',
    direction: 'both',
    lineColor: '#009485',
    secondaryColor: '#38bdf8',
    directionName: 'Anada',
    stops: [
      { id: 'Z1', code: 'Z1', name: 'Zero Origin', latitude: 0, longitude: 0 },
      { id: 'Z2', code: 'Z2', name: 'Stop Two', latitude: 0.005, longitude: 0 }
    ],
    secondaryStops: [
      { id: 'Z3', code: 'Z3', name: 'Return One', latitude: 0.01, longitude: 0 },
      { id: 'Z4', code: 'Z4', name: 'Return Two', latitude: 0.015, longitude: 0 }
    ]
  };
  h.app.activeLineData = secondaryLineData;
  h.app.activeBuses = [{ vehicleId: 'ZERO_BUS', latitude: 0, longitude: 0, direction: '0', delayMins: 0, isRealTime: true }];
  const writesBeforeSecondary = h.writeCounts['stops-schematic-scroll'];
  h.app.renderStopsBrowser(secondaryLineData, 'L2');
  assert.equal(h.writeCounts['stops-schematic-scroll'], writesBeforeSecondary + 1, 'switching to secondaryStops line triggers 1 full build');
  assert.ok(h.getSchematicDockedSlot('0', 0).innerHTML.includes('data-lat="0" data-lon="0"'), 'zero-coordinate bus must preserve 0,0 attrs');

  h.app.activeBuses = [{ vehicleId: 'ZERO_BUS', latitude: 0.0025, longitude: 0, direction: '0', delayMins: 4, speedKmh: 25, isRealTime: true }];
  h.app.renderStopsBrowser(secondaryLineData, 'L2');
  assert.equal(h.writeCounts['stops-schematic-scroll'], writesBeforeSecondary + 1, 'secondaryStops vehicle move must patch in place');
  assert.equal(h.getSchematicDockedSlot('0', 0).innerHTML, '', 'zero-coordinate bus must vacate docked slot when moving');
  assert.ok(h.getSchematicSegmentSlot('0', 0).innerHTML.includes('+4 min'), 'secondaryStops segment slot must update in place');

  console.log(
    `PASS 8: 30-tick moving-bus benchmark (80 stops, 10 buses) -> fullWrites=1, filterCalls=1, sqrtCalls=0, ` +
    `patchKB=${(patchBytesTotal / 1024).toFixed(1)}KB vs fullBaselineKB=${(fullRebuildBaselineBytes / 1024).toFixed(1)}KB (${elapsedMs}ms)`
  );
}

// 9. Estimated-fleet counts, .is-estimated classes, synthetic chips, single-dir badge hiding, hub dedup, fingerprint, and in-place .is-estimated patching
{
  const h = createHarness();
  h.app.stopsViewMode = 'schematic';
  h.app.activeDirection = 'both';

  // Custom two-direction line with hub stops (one matching hub.label verbatim, one distinct)
  const dir0Stops = [
    { id: 'H1', code: '1016', name: 'Rodalies Renfe R1/RG1', zone: 'Mataró', latitude: 41.5400, longitude: 2.4450 },
    { id: 'H2', code: '1015', name: 'Estació Rodalies', zone: 'Mataró', latitude: 41.5410, longitude: 2.4458 },
    { id: 'H3', code: 'S3', name: 'Parada Centre', zone: 'Mataró', latitude: 41.5420, longitude: 2.4466 }
  ];
  const dir1Stops = [
    { id: 'R1', code: 'R1', name: 'Parada Nord', zone: 'Mataró', latitude: 41.5600, longitude: 2.4460 },
    { id: 'R2', code: 'R2', name: 'Parada Sud', zone: 'Mataró', latitude: 41.5610, longitude: 2.4468 }
  ];
  const lineData = {
    id: 'L1',
    code: 'L1',
    direction: 'both',
    lineColor: '#009485',
    secondaryColor: '#38bdf8',
    stops: dir0Stops,
    allDirections: [
      { dirId: '0', name: 'Anada', stops: dir0Stops },
      { dirId: '1', name: 'Tornada', stops: dir1Stops }
    ]
  };
  h.app.activeLineData = lineData;

  // All-estimated fleet: 1 docked synthetic bus in dir 0, 1 in-transit synthetic bus with speed in dir 1
  const synthDir0 = {
    vehicleId: 'EST_L1_0_0815',
    vehicleRef: 'EST_L1_0_0815',
    latitude: 41.5400,
    longitude: 2.4450,
    direction: '0',
    isRealTime: false,
    isEstimated: true,
    tripStartTime: '08:15:00',
    speedKmh: 0
  };
  const synthDir1 = {
    vehicleId: 'EST_L1_1_0930',
    vehicleRef: 'EST_L1_1_0930',
    latitude: 41.5594,
    longitude: 2.4472,
    direction: '1',
    isRealTime: false,
    isGhostVehicle: true,
    speedKmh: 24.4
  };
  h.app.activeBuses = [synthDir0, synthDir1];
  h.app.renderStopsBrowser(lineData, 'L1');

  const html = h.getEl('stops-schematic-scroll').innerHTML;

  // Header & track count badges: timeline.estMany (2 total), timeline.estOne (1 per dir), and .is-estimated classes
  const headerCount = h.getSchematicCountEl('__header__');
  const dir0Count = h.getSchematicCountEl('0');
  const dir1Count = h.getSchematicCountEl('1');
  assert.ok(headerCount && headerCount.classList.contains('is-estimated'), 'header badge must carry .is-estimated when all vehicles are estimated');
  assert.ok(headerCount.innerHTML.includes('ca:timeline.estMany:{&quot;n&quot;:2}'), 'header must use timeline.estMany for 2 estimated buses');
  assert.ok(dir0Count && dir0Count.classList.contains('is-estimated'), 'dir 0 badge must carry .is-estimated');
  assert.ok(dir0Count.innerHTML.includes('ca:timeline.estOne:{&quot;n&quot;:1}'), 'dir 0 must use timeline.estOne for 1 estimated bus');
  assert.ok(dir1Count && dir1Count.classList.contains('is-estimated'), 'dir 1 badge must carry .is-estimated');
  assert.ok(dir1Count.innerHTML.includes('ca:timeline.estOne:{&quot;n&quot;:1}'), 'dir 1 must use timeline.estOne for 1 estimated bus');

  // Synthetic bus chip markup: .schematic-friendly-id, .nerd-only ID, .nerd-only ~speed, timeline.sharePlannedTitle
  const dockedHtml = h.getSchematicDockedSlot('0', 0).innerHTML;
  assert.ok(dockedHtml.includes('schematic-friendly-id'), 'synthetic docked chip must render .schematic-friendly-id');
  assert.ok(dockedHtml.includes('ca:timeline.plannedDep:{&quot;time&quot;:&quot;08:15&quot;}'), 'synthetic chip must render friendly planned departure');
  assert.ok(dockedHtml.includes('<strong class="schematic-bus-id nerd-only">#EST_L1_0_0815</strong>'), 'synthetic chip must mark raw ID as .nerd-only');
  assert.ok(dockedHtml.includes('title="ca:timeline.sharePlannedTitle"'), 'synthetic chip share button must use timeline.sharePlannedTitle');
  assert.ok(!dockedHtml.includes('schematic-bus-speed'), 'docked synthetic chip must omit speed span');

  const segHtml = h.getSchematicSegmentSlot('1', 0).innerHTML;
  assert.ok(segHtml.includes('schematic-friendly-id'), 'in-transit synthetic chip must render .schematic-friendly-id');
  assert.ok(segHtml.includes('ca:timeline.plannedDep:{&quot;time&quot;:&quot;09:30&quot;}'), 'in-transit synthetic chip must extract time from EST_ ID');
  assert.ok(segHtml.includes('<span class="schematic-bus-speed nerd-only">~24 km/h</span>'), 'in-transit synthetic chip must mark approximate speed as .nerd-only');
  assert.ok(segHtml.includes('aria-label="ca:timeline.sharePlannedTitle"'), 'in-transit synthetic chip share aria-label must use timeline.sharePlannedTitle');

  // Duplicate hub badge suppression: H1 ("Rodalies Renfe R1/RG1") suppressed; H2 ("Estació Rodalies") rendered
  const hubMatches = html.match(/class="schematic-hub-badge"/g) || [];
  assert.equal(hubMatches.length, 1, 'duplicate hub badge matching stop name must be suppressed while distinct hub renders');
  const h1BlockStart = html.indexOf('data-stop-id="H1"');
  const h2BlockStart = html.indexOf('data-stop-id="H2"');
  assert.ok(h1BlockStart !== -1 && h2BlockStart > h1BlockStart);
  assert.ok(!html.slice(h1BlockStart, h2BlockStart).includes('schematic-hub-badge'), 'stop whose name equals hub.label must omit .schematic-hub-badge');
  assert.ok(html.slice(h2BlockStart).includes('schematic-hub-badge'), 'stop whose name differs from hub.label must render .schematic-hub-badge');

  // _buildSchematicVehiclesFingerprint sensitivity to isEstimated, isGhostVehicle, and isTheoretical
  const baseBus = { vehicleId: '2680', vehicleRef: '2680', latitude: 41.54, longitude: 2.445, direction: '0', isRealTime: false };
  const fpBase = h.app._buildSchematicVehiclesFingerprint([baseBus]);
  const fpEst = h.app._buildSchematicVehiclesFingerprint([{ ...baseBus, isEstimated: true }]);
  const fpGhost = h.app._buildSchematicVehiclesFingerprint([{ ...baseBus, isGhostVehicle: true }]);
  const fpTheo = h.app._buildSchematicVehiclesFingerprint([{ ...baseBus, isTheoretical: true }]);
  assert.notEqual(fpEst, fpBase, 'fingerprint must change when isEstimated toggles');
  assert.notEqual(fpGhost, fpBase, 'fingerprint must change when isGhostVehicle toggles');
  assert.notEqual(fpTheo, fpBase, 'fingerprint must change when isTheoretical toggles');

  // In-place patching: dir 0 becomes live (fleet becomes mixed -> header loses .is-estimated, dir 0 loses .is-estimated, dir 1 keeps .is-estimated)
  const writesBeforePatch = h.writeCounts['stops-schematic-scroll'];
  h.app.activeBuses = [
    {
      vehicleId: '2670',
      vehicleRef: '2670',
      latitude: 41.5400,
      longitude: 2.4450,
      direction: '0',
      isRealTime: true,
      delayMins: 0,
      speedKmh: 0
    },
    synthDir1
  ];
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], writesBeforePatch, 'mixed-fleet transition must patch in place');
  assert.equal(headerCount.classList.contains('is-estimated'), false, 'header must drop .is-estimated for mixed fleet');
  assert.ok(headerCount.innerHTML.includes('ca:timeline.activeMany:{&quot;n&quot;:2}'), 'header must switch to timeline.activeMany');
  assert.equal(dir0Count.classList.contains('is-estimated'), false, 'dir 0 must drop .is-estimated for live bus');
  assert.ok(dir0Count.innerHTML.includes('ca:timeline.activeOne:{&quot;n&quot;:1}'), 'dir 0 must switch to timeline.activeOne');
  assert.equal(dir1Count.classList.contains('is-estimated'), true, 'dir 1 must retain .is-estimated while all its buses remain estimated');
  assert.ok(h.getSchematicDockedSlot('0', 0).innerHTML.includes('title="ca:timeline.shareTitle:{&quot;id&quot;:&quot;2670&quot;}"'), 'live bus chip must use timeline.shareTitle');

  // In-place patching back to all-estimated restores .is-estimated on header and dir 0
  h.app.activeBuses = [synthDir0, synthDir1];
  h.app.renderStopsBrowser(lineData, 'L1');
  assert.equal(h.writeCounts['stops-schematic-scroll'], writesBeforePatch, 'returning to all-estimated must patch in place');
  assert.equal(headerCount.classList.contains('is-estimated'), true, 'header must re-add .is-estimated in place');
  assert.equal(dir0Count.classList.contains('is-estimated'), true, 'dir 0 must re-add .is-estimated in place');

  // Single-direction mode (isBoth === false): per-direction count badge is hidden, only __header__ exists, and in-place patching still works
  const singleH = createHarness();
  singleH.app.stopsViewMode = 'schematic';
  singleH.app.activeDirection = '0';
  const singleLine = {
    id: 'L1',
    code: 'L1',
    direction: '0',
    directionName: 'Anada',
    lineColor: '#009485',
    stops: dir0Stops
  };
  singleH.app.activeLineData = singleLine;
  singleH.app.activeBuses = [synthDir0];
  singleH.app.renderStopsBrowser(singleLine, 'L1');
  assert.equal(singleH.writeCounts['stops-schematic-scroll'], 1);
  assert.ok(singleH.getSchematicCountEl('__header__'), 'single-direction schematic must render __header__ count badge');
  assert.equal(singleH.getSchematicCountEl('0'), null, 'single-direction schematic must omit per-direction count badge when isBoth is false');
  assert.equal(singleH.getSchematicCountEl('__header__').classList.contains('is-estimated'), true);

  // In-place patch in single-direction mode toggles .is-estimated without rebuilding container
  singleH.app.activeBuses = [
    { vehicleId: '2670', vehicleRef: '2670', latitude: 41.5400, longitude: 2.4450, direction: '0', isRealTime: true, delayMins: 1 }
  ];
  singleH.app.renderStopsBrowser(singleLine, 'L1');
  assert.equal(singleH.writeCounts['stops-schematic-scroll'], 1, 'single-direction vehicle update must patch in place');
  assert.equal(singleH.getSchematicCountEl('__header__').classList.contains('is-estimated'), false);
  assert.ok(singleH.getSchematicCountEl('__header__').innerHTML.includes('ca:timeline.activeOne:{&quot;n&quot;:1}'));

  console.log('PASS 9: estimated-fleet counts, .is-estimated patching, synthetic chips, single-dir badge hiding, hub dedup, and fingerprint verified');
}

console.log('ALL STOPS BROWSER RENDER GUARD TESTS PASSED');
