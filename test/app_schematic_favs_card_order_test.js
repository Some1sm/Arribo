'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function createClassList() {
  const classes = new Set();
  return {
    add(...items) {
      for (const c of items) if (c) classes.add(c);
    },
    remove(...items) {
      for (const c of items) classes.delete(c);
    },
    toggle(c, force) {
      if (force === undefined) {
        if (classes.has(c)) {
          classes.delete(c);
          return false;
        }
        classes.add(c);
        return true;
      }
      if (force) {
        classes.add(c);
        return true;
      }
      classes.delete(c);
      return false;
    },
    contains(c) {
      return classes.has(c);
    },
    toArray() {
      return Array.from(classes);
    }
  };
}

function createFakeTimers() {
  let nextId = 1;
  let nowMs = 0;
  const timers = new Map();

  function setTimeoutFake(fn, delay = 0) {
    const id = nextId++;
    timers.set(id, { fn, runAt: nowMs + Math.max(0, Number(delay) || 0), delay: Number(delay) || 0 });
    return id;
  }

  function clearTimeoutFake(id) {
    timers.delete(id);
  }

  function advanceBy(ms) {
    nowMs += ms;
    while (true) {
      let nextEntry = null;
      let nextKey = null;
      for (const [id, entry] of timers.entries()) {
        if (entry.runAt <= nowMs && (!nextEntry || entry.runAt < nextEntry.runAt)) {
          nextEntry = entry;
          nextKey = id;
        }
      }
      if (!nextEntry) break;
      timers.delete(nextKey);
      nextEntry.fn();
    }
  }

  return {
    setTimeout: setTimeoutFake,
    clearTimeout: clearTimeoutFake,
    advanceBy,
    pendingCount: () => timers.size,
    getPendingDelays: () => Array.from(timers.values()).map((t) => t.delay)
  };
}

function createElement(tagName, id = '', onFocus = null) {
  const listeners = new Map();
  const attrs = new Map();
  const children = [];
  let html = '';
  let text = '';
  const el = {
    tagName: String(tagName || 'DIV').toUpperCase(),
    id,
    value: '',
    hidden: false,
    disabled: false,
    className: '',
    style: {},
    dataset: {},
    children,
    parentNode: null,
    classList: createClassList(),
    scrollCalls: [],
    scrollIntoView(opts) {
      this.scrollCalls.push(opts ? { ...opts } : opts);
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      const eventObj = { target: this, preventDefault() {}, ...ev };
      for (const fn of listeners.get(eventObj.type) || []) fn(eventObj);
    },
    setAttribute(k, v) {
      attrs.set(k, String(v));
    },
    getAttribute(k) {
      return attrs.has(k) ? attrs.get(k) : null;
    },
    removeAttribute(k) {
      attrs.delete(k);
    },
    appendChild(child) {
      child.parentNode = this;
      children.push(child);
      return child;
    },
    prepend(child) {
      child.parentNode = this;
      children.unshift(child);
      return child;
    },
    insertBefore(child, ref) {
      if (child.parentNode && Array.isArray(child.parentNode.children)) {
        const prevIdx = child.parentNode.children.indexOf(child);
        if (prevIdx >= 0) child.parentNode.children.splice(prevIdx, 1);
      }
      child.parentNode = this;
      const idx = children.indexOf(ref);
      if (idx >= 0) children.splice(idx, 0, child);
      else children.push(child);
      return child;
    },
    matches(selector) {
      if (selector.startsWith('.')) {
        const cls = selector.slice(1);
        return this.classList.contains(cls) || this.className.split(/\s+/).includes(cls);
      }
      const attrValMatch = selector.match(/^\[([^=\]]+)="([^"]*)"\]$/);
      if (attrValMatch) {
        return this.getAttribute(attrValMatch[1]) === attrValMatch[2];
      }
      const attrOnlyMatch = selector.match(/^\[([^\]]+)\]$/);
      if (attrOnlyMatch) {
        return this.getAttribute(attrOnlyMatch[1]) !== null;
      }
      if (selector.includes(',')) {
        return selector.split(',').some((part) => this.matches(part.trim()));
      }
      return this.tagName === selector.toUpperCase();
    },
    closest(selector) {
      let cur = this;
      while (cur) {
        if (cur.matches(selector)) return cur;
        cur = cur.parentNode;
      }
      return null;
    },
    querySelectorAll(selector) {
      const out = [];
      const walk = (node) => {
        for (const child of node.children || []) {
          if (child.matches(selector)) out.push(child);
          walk(child);
        }
      };
      walk(this);
      return out;
    },
    querySelector(selector) {
      return this.querySelectorAll(selector)[0] || null;
    },
    contains(other) {
      let cur = other;
      while (cur) {
        if (cur === this) return true;
        cur = cur.parentNode;
      }
      return false;
    },
    focus() {
      if (typeof onFocus === 'function') onFocus(this);
    }
  };

  Object.defineProperty(el, 'textContent', {
    get() { return text; },
    set(val) { text = String(val ?? ''); },
    enumerable: true,
    configurable: true
  });

  Object.defineProperty(el, 'innerHTML', {
    get() { return html; },
    set(val) {
      html = String(val ?? '');
      // Populate minimal interactive subtree when card reorder bar HTML is assigned.
      if (el.className === 'card-reorder-bar') {
        children.length = 0;
        const lblMatch = html.match(/<span class="card-reorder-label">([\s\S]*?)<\/span>/);
        const lbl = createElement('span');
        lbl.className = 'card-reorder-label';
        lbl.textContent = lblMatch ? lblMatch[1] : '';
        el.appendChild(lbl);

        const btnsWrap = createElement('div', '', onFocus);
        btnsWrap.className = 'card-reorder-btns';
        for (const dir of ['up', 'down', 'reset']) {
          const btn = createElement('button', '', onFocus);
          btn.className = 'card-reorder-btn';
          btn.setAttribute('data-reorder-dir', dir);
          btnsWrap.appendChild(btn);
        }
        el.appendChild(btnsWrap);
      }
    },
    enumerable: true,
    configurable: true
  });

  return el;
}

function createHarness(opts = {}) {
  const timers = createFakeTimers();
  const elements = new Map();
  const storageMap = new Map(Object.entries(opts.initialStorage || {}));
  const windowListeners = new Map();
  const documentListeners = new Map();
  const querySelectorAllStubs = new Map();
  let currentLang = opts.lang || 'ca';
  let singleColumn = Boolean(opts.singleColumn);

  let activeElement = null;
  const setActive = (el) => { activeElement = el; };
  const bodyEl = createElement('body', '', setActive);
  activeElement = bodyEl;

  const documentObj = {
    title: '',
    hidden: false,
    body: bodyEl,
    get activeElement() { return activeElement; },
    set activeElement(el) { activeElement = el; },
    documentElement: { setAttribute() {} },
    getElementById(id) {
      return elements.get(id) || null;
    },
    querySelector(sel) {
      const list = this.querySelectorAll(sel);
      return list[0] || null;
    },
    querySelectorAll(sel) {
      if (querySelectorAllStubs.has(sel)) {
        return querySelectorAllStubs.get(sel);
      }
      return [];
    },
    addEventListener(type, fn) {
      if (!documentListeners.has(type)) documentListeners.set(type, []);
      documentListeners.get(type).push(fn);
    },
    createElement(tag) {
      return createElement(tag, '', setActive);
    }
  };

  const localStorageStub = {
    getItem(k) {
      return storageMap.has(k) ? storageMap.get(k) : null;
    },
    setItem(k, v) {
      storageMap.set(k, String(v));
    },
    removeItem(k) {
      storageMap.delete(k);
    }
  };

  const i18n = {
    get lang() { return currentLang; },
    setLang(next) { currentLang = next; },
    t(k, vars) {
      return vars ? `${currentLang}:${k}:${JSON.stringify(vars)}` : `${currentLang}:${k}`;
    }
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    setInterval: () => 0,
    clearInterval: () => {},
    Map,
    Set,
    Date,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    Boolean,
    RegExp,
    Promise,
    Error,
    parseFloat,
    parseInt,
    isNaN,
    isFinite,
    encodeURIComponent,
    localStorage: localStorageStub,
    navigator: { language: currentLang },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/', origin: 'http://localhost' },
    document: documentObj,
    ArriboI18n: i18n,
    getComputedStyle(el) {
      return el._computedStyle || { display: 'block', visibility: 'visible' };
    },
    matchMedia(query) {
      return {
        matches: query.includes('1080px') ? singleColumn : false,
        addEventListener() {}
      };
    },
    addEventListener(type, fn) {
      if (!windowListeners.has(type)) windowListeners.set(type, []);
      windowListeners.get(type).push(fn);
    }
  };
  sandbox.window = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext([fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.activeLineId = 'L1';
  app.activeDirection = 'both';
  app.stopsViewMode = 'schematic';
  app.targetStopsByLine = {};
  app.allStops = [];
  app.activeBuses = [];
  app.availableLines = [];
  app.favoriteStops = [];
  app._favArrivalsCache = new Map();
  app._favArrivalBatchReqs = new Map();
  app._favArrivalBatchSeq = 0;

  return {
    app,
    sandbox,
    timers,
    elements,
    storageMap,
    i18n,
    registerEl(id, tag = 'div') {
      const el = createElement(tag, id, setActive);
      elements.set(id, el);
      return el;
    },
    setQuerySelectorAll(selector, nodes) {
      querySelectorAllStubs.set(selector, nodes);
    },
    setSingleColumn(val) {
      singleColumn = Boolean(val);
    },
    dispatchWindowEvent(type) {
      for (const fn of windowListeners.get(type) || []) fn({ type });
    },
    dispatchDocumentEvent(ev) {
      const eventObj = {
        defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        ...ev
      };
      for (const fn of documentListeners.get(eventObj.type) || []) fn(eventObj);
      return eventObj;
    }
  };
}

function testHighlightSchematicBus() {
  const env = createHarness();
  const { app, timers, setQuerySelectorAll } = env;

  const chipA = createElement('div');
  const chipB = createElement('div');
  setQuerySelectorAll('.schematic-bus-chip[data-vehicle-id="2670"]', [chipA, chipB]);

  // Empty/falsy IDs are ignored and schedule no timers
  app.highlightSchematicBus('');
  app.highlightSchematicBus(null);
  app.highlightSchematicBus(undefined);
  assert.equal(timers.pendingCount(), 0, 'empty bus IDs must not schedule spotlight timers');
  assert.equal(chipA.classList.contains('spotlight-active'), false);

  // Unknown bus ID with zero matching chips schedules no timers
  app.highlightSchematicBus('9999');
  assert.equal(timers.pendingCount(), 0, 'non-matching bus ID must not schedule spotlight timer');

  // Matching bus chips get spotlight-active, scrollIntoView, and clear after 6000 ms
  app.highlightSchematicBus('2670');
  assert.equal(chipA.classList.contains('spotlight-active'), true);
  assert.equal(chipB.classList.contains('spotlight-active'), true);
  assert.deepEqual(chipA.scrollCalls, [{ behavior: 'smooth', block: 'nearest' }]);
  assert.deepEqual(chipB.scrollCalls, [{ behavior: 'smooth', block: 'nearest' }]);
  assert.deepEqual(timers.getPendingDelays(), [6000]);

  timers.advanceBy(5999);
  assert.equal(chipA.classList.contains('spotlight-active'), true, 'spotlight must stay active before 6000 ms');
  assert.equal(chipB.classList.contains('spotlight-active'), true);

  timers.advanceBy(1);
  assert.equal(chipA.classList.contains('spotlight-active'), false, 'spotlight must clear at 6000 ms');
  assert.equal(chipB.classList.contains('spotlight-active'), false);
}

function testRenderSingleSchematicTrack() {
  const env = createHarness();
  const { app } = env;

  const isHubStop = (s) => {
    const name = (s.name || '').toLowerCase();
    if (name.includes('rodalies')) return { type: 'train', icon: '🚆', label: 'Rodalies Renfe R1/RG1' };
    return null;
  };

  // 1. Empty stops fallback
  const emptyHtml = app.renderSingleSchematicTrack({
    stops: [],
    dirName: 'Nord -> Sud',
    dirId: '0',
    lineColor: '#009485',
    lineCode: 'L1',
    activeVehicles: [],
    currentTargetId: '',
    isHubStop,
    isBoth: false,
    dirIndex: 0
  });
  assert.match(emptyHtml, /schematic-group-0/);
  assert.match(emptyHtml, /Nord -&gt; Sud/);
  assert.match(emptyHtml, /ca:timeline\.noStopsDir/);

  // 2. Full track with docked (<=70m), in-transit (>70m), last-stop clamping,
  //    delay classes, hybrid badges, hub icon, target marker, cancelled & diverted badges
  // Synthetic coordinates spaced ~500m apart along latitude 41.50xx
  const stops = [
    { id: 'S1', code: '1016', name: 'Rodalies Central', zone: 'Centre', latitude: 41.5000, longitude: 2.4000 },
    { id: 'S2', code: '1020', name: 'Plaça Nord', latitude: 41.5045, longitude: 2.4000, isCancelled: true },
    { id: 'S3', code: '1030', name: 'Parc Est', latitude: 41.5090, longitude: 2.4000, isCancelled: true, divertedBy: 'Obres' },
    { id: 'S4', code: '1040', name: 'Terminal Sud', latitude: 41.5135, longitude: 2.4000 }
  ];

  const activeVehicles = [
    // Docked at S1 (~11m away <= 70m), on time, hybrid
    { vehicleId: 'V1', vehicleRef: '2670', latitude: 41.5001, longitude: 2.4000, delayMins: 0, isRealTime: true, isHybrid: true },
    // In transit after S1 (~220m away > 70m), warning delay (2 min), propulsion === 'hybrid'
    { vehicleId: 'V2', vehicleRef: '2671', latitude: 41.5020, longitude: 2.4000, delayMins: 2, isRealTime: true, speedKmh: 24.6, propulsion: 'hybrid' },
    // Docked at S2 (0m), late (>3 min), custom propulsionBadge
    { vehicleId: 'V3', vehicleRef: '2672', latitude: 41.5045, longitude: 2.4000, delayMins: 6, isRealTime: true, propulsionBadge: 'Hybrid VI' },
    // In transit closest to last stop S4 (~220m past S4) -> must clamp to segment index 2 (between S3 and S4), neutral delay (estimated)
    { vehicleId: 'V4', vehicleRef: '2673', latitude: 41.5155, longitude: 2.4000, delayMins: null, isRealTime: false },
    // Non-finite coords -> skipped from placement
    { vehicleId: 'V5', vehicleRef: '2674', latitude: 'bad', longitude: null, delayMins: 1, isRealTime: true }
  ];

  const html = app.renderSingleSchematicTrack({
    stops,
    dirName: 'Rodalies -> Terminal Sud',
    dirId: '1',
    lineColor: '#e11d48',
    lineCode: 'L1',
    activeVehicles,
    currentTargetId: 'S2',
    isHubStop,
    isBoth: true,
    dirIndex: 1
  });

  // Direction icon for dirIndex === 1 and filter button when isBoth === true
  assert.match(html, /<span class="stops-dir-icon">⬅<\/span>/);
  assert.match(html, /class="btn-select-dir-view" data-dir-id="1"/);

  // Hub icon & badge on S1
  assert.match(html, /class="schematic-node-circle hub-circle\s*"/);
  assert.match(html, /<span class="schematic-node-hub-icon">🚆<\/span>/);
  assert.match(html, /Rodalies Renfe R1\/RG1/);

  // Target marker on S2
  assert.match(html, /schematic-station-item is-target[\s\S]*?data-stop-id="S2"/);
  assert.match(html, /target-circle/);
  assert.match(html, /ca:stop\.selected/);

  // Cancelled badge on S2 vs diverted badge on S3
  assert.match(html, /ca:timeline\.cancelledBadge/);
  assert.match(html, /ca:timeline\.divertedBadge/);

  // Docked vs in-transit placement & delay classes
  assert.match(html, /schematic-bus-chip docked delay-on-time" data-vehicle-id="V1"/);
  assert.match(html, /ca:timeline\.hybridEco/);
  assert.match(html, /schematic-bus-chip in-transit delay-warning" data-vehicle-id="V2"/);
  assert.match(html, /25 km\/h/);
  assert.match(html, /\+2 min/);
  assert.match(html, /schematic-bus-chip docked delay-late" data-vehicle-id="V3"/);
  assert.match(html, /Hybrid VI/);
  assert.match(html, /\+6 min/);

  // V4 is closest to last stop S4 (>70m) so it must clamp into segment row (between S3 and S4)
  assert.match(html, /schematic-bus-chip in-transit delay-neutral" data-vehicle-id="V4"/);
  assert.match(html, /ca:map\.popup\.statusEstimated/);
  assert.match(html, /ca:timeline\.inTransit/);

  // V5 had invalid coordinates and must not be rendered as a chip
  assert.doesNotMatch(html, /data-vehicle-id="V5"/);
}

function testSchematicFingerprintAndThermometer() {
  const env = createHarness({ lang: 'ca' });
  const { app, registerEl, i18n } = env;

  const container = registerEl('stops-schematic-scroll');
  const searchInput = registerEl('stop-search-input', 'input');

  let writeCount = 0;
  let storedHtml = '';
  Object.defineProperty(container, 'innerHTML', {
    get() { return storedHtml; },
    set(val) {
      storedHtml = String(val);
      writeCount += 1;
    },
    enumerable: true,
    configurable: true
  });

  const filterCalls = [];
  app.filterSchematicStops = (q) => { filterCalls.push(q); };

  const dir0Stops = [
    { id: 'D0_1', code: '1001', name: 'Hospital Comarcal', latitude: 41.5000, longitude: 2.4000 },
    { id: 'D0_2', code: '1002', name: 'Centre Nord', latitude: 41.5050, longitude: 2.4000 }
  ];
  const dir1Stops = [
    { id: 'D1_1', code: '1060', name: 'Plaça Tereses', latitude: 41.5200, longitude: 2.4200 },
    { id: 'D1_2', code: '1061', name: 'Mataró Parc', latitude: 41.5250, longitude: 2.4200 }
  ];

  // 3-tier bus assignment in dual-direction mode:
  // - B1: direct direction ID ('1') -> dir1
  // - B2: destination match ('Centre Nord' -> matches dir0 name 'Cap a Centre Nord') -> dir0
  // - B3: proximity fallback (near D1_1) -> dir1
  // - B4: non-finite coords fallback -> dir0 (first direction)
  app.activeBuses = [
    { vehicleId: 'B1', vehicleRef: 'B1', direction: '1', latitude: 41.5200, longitude: 2.4200, isRealTime: true },
    { vehicleId: 'B2', vehicleRef: 'B2', destination: 'Centre Nord', latitude: 41.5000, longitude: 2.4000, isRealTime: true },
    { vehicleId: 'B3', vehicleRef: 'B3', latitude: 41.5201, longitude: 2.4200, isRealTime: true },
    { vehicleId: 'B4', vehicleRef: 'B4', latitude: null, longitude: null, isRealTime: false }
  ];
  app.activeDirection = 'both';
  app.targetStopsByLine = { L1: 'D0_2' };

  const lineData = {
    code: 'L1',
    color: '#009485',
    secondaryColor: '#38bdf8',
    direction: 'both',
    allDirections: [
      { dirId: '0', name: 'Cap a Centre Nord', stops: dir0Stops },
      { dirId: '1', name: 'Cap a Mataró Parc', stops: dir1Stops }
    ]
  };

  // Direct fingerprint determinism & sensitivity
  const fp1 = app._buildSchematicFingerprint({
    lang: 'ca',
    lineKey: 'L1',
    lineData,
    isBoth: true,
    currentTargetId: 'D0_2',
    lineColor: '#009485',
    secondaryColor: '#38bdf8',
    allDirs: lineData.allDirections,
    stops: [],
    allActiveVehicles: app.activeBuses
  });
  const fp2 = app._buildSchematicFingerprint({
    lang: 'es',
    lineKey: 'L1',
    lineData,
    isBoth: true,
    currentTargetId: 'D0_2',
    lineColor: '#009485',
    secondaryColor: '#38bdf8',
    allDirs: lineData.allDirections,
    stops: [],
    allActiveVehicles: app.activeBuses
  });
  assert.notEqual(fp1, fp2, 'fingerprint must change when language changes');

  // Render with active search query
  searchInput.value = '  Tereses ';
  app.renderSchematicThermometer(lineData, 'L1');
  assert.equal(writeCount, 1);
  assert.deepEqual(filterCalls, ['Tereses'], 'active search query must trigger filterSchematicStops in dual mode');

  // Verify 3-tier bus placement into respective direction groups
  const [group0Part, group1Part] = storedHtml.split('id="schematic-group-1"');
  assert.ok(group0Part && group1Part, 'both direction sections must render');
  assert.match(group0Part, /data-vehicle-id="B2"/, 'destination-matched bus must land in dir 0');
  assert.match(group0Part, /ca:timeline\.activeMany:\{&quot;n&quot;:2\}/, 'dir 0 must count B2 + B4 (2 buses)');
  assert.match(group1Part, /data-vehicle-id="B1"/, 'direction-ID-matched bus must land in dir 1');
  assert.match(group1Part, /data-vehicle-id="B3"/, 'proximity-fallback bus must land in dir 1');
  assert.match(group1Part, /ca:timeline\.activeMany:\{&quot;n&quot;:2\}/, 'dir 1 must count B1 + B3 (2 buses)');

  // Cache hit: identical call must not rewrite innerHTML
  app.renderSchematicThermometer(lineData, 'L1');
  assert.equal(writeCount, 1, 'cache hit must skip innerHTML write');

  // Cache invalidation via language change
  i18n.setLang('en');
  app.renderSchematicThermometer(lineData, 'L1');
  assert.equal(writeCount, 2, 'language change must invalidate schematic cache');
  assert.match(storedHtml, /en:timeline\.bothSummary/);

  // secondaryStops fallback when allDirections is absent
  searchInput.value = '';
  const secondaryLineData = {
    code: 'L2',
    color: '#2563eb',
    direction: 'both',
    directionName: 'Anada',
    stops: dir0Stops,
    secondaryStops: dir1Stops
  };
  app.renderSchematicThermometer(secondaryLineData, 'L2');
  assert.equal(writeCount, 3);
  assert.match(storedHtml, /id="schematic-group-0"/);
  assert.match(storedHtml, /id="schematic-group-1"/);
  assert.match(storedHtml, /en:timeline\.dir2/);

  // Single direction mode with active search filter
  app.activeDirection = '0';
  app.activeBuses = [{ vehicleId: 'S_BUS', latitude: 41.5000, longitude: 2.4000, isRealTime: true }];
  searchInput.value = 'Hospital ';
  app.renderSchematicThermometer({ code: 'L3', color: '#16a34a', direction: '0', directionName: 'Única', stops: dir0Stops }, 'L3');
  assert.equal(writeCount, 4);
  assert.match(storedHtml, /Única/);
  assert.match(storedHtml, /data-vehicle-id="S_BUS"/);
  assert.equal(filterCalls[filterCalls.length - 1], 'hospital', 'single-direction mode must lowercase-trim active search query');

  // Single direction empty stops fallback
  searchInput.value = '';
  app.renderSchematicThermometer([], 'L4');
  assert.equal(writeCount, 5);
  assert.match(storedHtml, /en:timeline\.noStops/);
}

async function testFavArrivalsWorkflow() {
  const env = createHarness({ lang: 'ca' });
  const { app, registerEl } = env;

  app.availableLines = [{ id: '1', code: 'L1', color: '#d97706' }];
  const favEl = registerEl('fav-arrivals-101');

  // 1. renderFavArrivals: missing element or missing cached object is a no-op
  app.renderFavArrivals('999', { status: 'ok', departures: [] });
  app.renderFavArrivals('101', null);
  assert.equal(favEl.innerHTML, '');

  // 2. Error state
  app.renderFavArrivals('101', { status: 'error', departures: [] });
  assert.match(favEl.innerHTML, /ca:fav\.fallback/);

  // 3. Empty departures state
  app.renderFavArrivals('101', { status: 'ok', departures: [] });
  assert.match(favEl.innerHTML, /ca:fav\.none/);

  // 4. Top-4 truncation, "Cap a " stripping, status badges (including delayMins & isEstimated), and countdown text
  app.renderFavArrivals('101', {
    status: 'ok',
    departures: [
      {
        lineId: '1',
        destination: 'Cap a  Hospital Comarcal',
        minutesAway: 0,
        isRealTime: true,
        delayBadgeText: '⏱️ En regulació'
      },
      {
        lineId: 'L2',
        lineColor: '#2563eb',
        destination: 'cap a Plaça Nord',
        minutesAway: 1,
        isRealTime: true,
        delayMins: 5
      },
      {
        lineId: '3',
        destination: 'Estació Renfe',
        minutesAway: 6,
        isRealTime: false,
        isEstimated: true
      },
      {
        lineId: '4',
        destination: 'Cirera',
        minutesAway: 9,
        isRealTime: false
      },
      {
        lineId: '5',
        destination: 'Should Be Truncated',
        minutesAway: 14,
        isRealTime: false
      }
    ]
  });

  const pillMatches = favEl.innerHTML.match(/class="landing-fav-arrival-pill"/g) || [];
  assert.equal(pillMatches.length, 4, 'must truncate to top 4 departures');
  assert.doesNotMatch(favEl.innerHTML, /Should Be Truncated/);
  assert.doesNotMatch(favEl.innerHTML, /Cap a/i, 'leading "Cap a " prefix must be stripped');
  assert.match(favEl.innerHTML, /Hospital Comarcal/);
  assert.match(favEl.innerHTML, /Plaça Nord/);
  assert.match(favEl.innerHTML, /status-regulation">ca:fav\.regulation/);
  assert.match(favEl.innerHTML, /status-delay">\+5m/);
  assert.match(favEl.innerHTML, /status-estimated">ca:dep\.estUpstreamTag/);
  assert.match(favEl.innerHTML, /countdown-now">ca:common\.now/);
  assert.match(favEl.innerHTML, /countdown-now">1 min/);

  // 5. Remaining badge/countdown variants: minor delay (+2m), onTime, scheduled, >1 min, null minutesAway
  app.renderFavArrivals('101', {
    status: 'ok',
    departures: [
      { lineId: '1', destination: '', minutesAway: 4, isRealTime: true, delayMinutes: 2 },
      { lineId: '2', destination: 'Centre', minutesAway: null, departureTime: '14:35', isRealTime: false }
    ]
  });
  assert.match(favEl.innerHTML, /status-ontime">\+2m/);
  assert.match(favEl.innerHTML, /ca:common\.destination/);
  assert.match(favEl.innerHTML, /4 min/);
  assert.match(favEl.innerHTML, /status-scheduled">ca:fav\.scheduled/);
  assert.match(favEl.innerHTML, /14:35/);

  app.renderFavArrivals('101', {
    status: 'ok',
    departures: [
      { lineId: '', destination: 'Estació', minutesAway: undefined, isRealTime: true, delayMinutes: 0 }
    ]
  });
  assert.match(favEl.innerHTML, />Bus</);
  assert.match(favEl.innerHTML, /status-ontime">ca:dep\.onTime/);
  assert.match(favEl.innerHTML, /--:--/);

  // 6. cancelFavArrivalBatchRequests: increments sequence, cancels every request, clears map
  let cancelCount = 0;
  app._favArrivalBatchSeq = 4;
  app._favArrivalBatchReqs = new Map([
    ['4:0', { cancel() { cancelCount += 1; } }],
    ['4:1', { cancel() { cancelCount += 1; } }]
  ]);
  app.cancelFavArrivalBatchRequests();
  assert.equal(app._favArrivalBatchSeq, 5);
  assert.equal(cancelCount, 2);
  assert.equal(app._favArrivalBatchReqs.size, 0);

  // 7. fetchAndRenderFavArrivalsBatch: missing DOM element returns early without creating request
  app.favoriteStops = [{ id: '101', code: '101', name: 'Stop 101', lines: ['1'] }];
  let createdReqs = 0;
  const deferreds = [];
  app._createRequest = () => {
    createdReqs += 1;
    return {
      cancel() {},
      json(url) {
        return new Promise((resolve, reject) => {
          deferreds.push({ url, resolve, reject });
        });
      }
    };
  };

  await app.fetchAndRenderFavArrivalsBatch(['missing-stop']);
  assert.equal(createdReqs, 0);

  // 8. Stale sequence drop: req1 starts, req2 starts & finishes first, req1 resolves later and is ignored
  const p1 = app.fetchAndRenderFavArrivalsBatch(['101']);
  const p2 = app.fetchAndRenderFavArrivalsBatch(['101']);
  assert.equal(deferreds.length, 2);
  assert.equal(deferreds[0].url, '/api/mataro/stops/departures?stopIds=101');

  deferreds[1].resolve({
    data: { '101': { departures: [{ lineId: '1', destination: 'Fresh Result', minutesAway: 3, isRealTime: true }] } }
  });
  await p2;
  assert.match(favEl.innerHTML, /Fresh Result/);

  deferreds[0].resolve({
    data: { '101': { departures: [{ lineId: '1', destination: 'Stale Result', minutesAway: 9, isRealTime: true }] } }
  });
  await p1;
  assert.match(favEl.innerHTML, /Fresh Result/, 'stale response must not overwrite newer cache/DOM');
  assert.doesNotMatch(favEl.innerHTML, /Stale Result/);

  // 9. AbortError is suppressed without overwriting cache or DOM
  const pAbort = app.fetchAndRenderFavArrivalsBatch(['101']);
  const abortErr = new Error('aborted');
  abortErr.name = 'AbortError';
  deferreds[2].reject(abortErr);
  await pAbort;
  assert.equal(app._favArrivalsCache.get('101').status, 'ok', 'AbortError must not replace cached ok state');
  assert.match(favEl.innerHTML, /Fresh Result/);

  // 10. Real network error caches error state and renders fallback
  const pErr = app.fetchAndRenderFavArrivalsBatch(['101']);
  deferreds[3].reject(new Error('network down'));
  await pErr;
  assert.equal(app._favArrivalsCache.get('101').status, 'error');
  assert.match(favEl.innerHTML, /ca:fav\.fallback/);
}

function testSetupWorkspaceCardOrder() {
  const DEFAULT_ORDER = ['target', 'departures', 'map', 'schedule', 'telemetry', 'stops'];

  function setupGridHarness(opts = {}) {
    const env = createHarness(opts);
    const { app, registerEl } = env;
    const grid = registerEl('view-explorer-grid');
    const toggleBtn = registerEl('btn-reorder-cards', 'button');
    const toggleLabel = createElement('span');
    toggleLabel.textContent = 'Reordena';
    toggleBtn.appendChild(toggleLabel);

    const banner = registerEl('reorder-mode-banner', 'div');
    banner.hidden = true;
    const doneBtn = registerEl('btn-reorder-done', 'button');
    const resetBtn = registerEl('btn-reorder-reset', 'button');
    banner.appendChild(resetBtn);
    banner.appendChild(doneBtn);

    const settingsMenu = registerEl('header-settings-menu', 'div');
    settingsMenu.hidden = true;
    const settingsBtn = registerEl('btn-header-settings', 'button');
    settingsBtn.setAttribute('aria-expanded', 'false');

    const cardsById = new Map();
    for (const id of DEFAULT_ORDER) {
      const card = createElement('section', `card-${id}`);
      card.setAttribute('data-workspace-card', id);
      const heading = createElement('h2');
      heading.textContent = `Card ${id}`;
      card.appendChild(heading);
      grid.appendChild(card);
      cardsById.set(id, card);
    }

    let invalidateCalls = 0;
    app.mapController = {
      invalidateSize() { invalidateCalls += 1; }
    };

    return {
      ...env,
      grid,
      toggleBtn,
      toggleLabel,
      banner,
      doneBtn,
      resetBtn,
      settingsMenu,
      settingsBtn,
      cardsById,
      getInvalidateCalls: () => invalidateCalls
    };
  }

  // 1. Corrupt localStorage JSON recovers to DEFAULT_ORDER
  {
    const h = setupGridHarness({ initialStorage: { arribo_line_card_order_v2: '{not-valid-json' } });
    h.app.setupWorkspaceCardOrder();
    DEFAULT_ORDER.forEach((id) => {
      assert.equal(h.cardsById.get(id).style.order, '');
    });
    assert.deepEqual(
      h.grid.children.map((c) => c.getAttribute('data-workspace-card')),
      DEFAULT_ORDER
    );
    assert.equal(h.getInvalidateCalls(), 1, 'initial applyOrder must call mapController.invalidateSize()');

    // Desktop 2-column grouping: LEFT = [target, departures, stops], RIGHT = [map, schedule, telemetry]
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="up"]').disabled, true);
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="down"]').disabled, false);
    assert.equal(h.cardsById.get('stops').querySelector('[data-reorder-dir="down"]').disabled, true);
    assert.equal(h.cardsById.get('map').querySelector('[data-reorder-dir="up"]').disabled, true);
    assert.equal(h.cardsById.get('telemetry').querySelector('[data-reorder-dir="down"]').disabled, true);

    // Swap 'target' down within LEFT column -> swaps with 'departures' and persists to localStorage
    const targetBar = h.cardsById.get('target').querySelector('.card-reorder-bar');
    const targetDownBtn = h.cardsById.get('target').querySelector('[data-reorder-dir="down"]');
    targetBar.dispatchEvent({ type: 'click', target: targetDownBtn });

    const persistedAfterSwap = JSON.parse(h.storageMap.get('arribo_line_card_order_v2'));
    assert.deepEqual(persistedAfterSwap, ['departures', 'target', 'map', 'schedule', 'telemetry', 'stops']);
    assert.deepEqual(
      h.grid.children.map((c) => c.getAttribute('data-workspace-card')),
      ['departures', 'target', 'map', 'schedule', 'telemetry', 'stops']
    );
    assert.equal(h.cardsById.get('departures').style.order, '');
    assert.equal(h.cardsById.get('target').style.order, '');
    assert.equal(h.getInvalidateCalls(), 2);

    // Reset button restores DEFAULT_ORDER and persists
    const targetResetBtn = h.cardsById.get('target').querySelector('[data-reorder-dir="reset"]');
    targetBar.dispatchEvent({ type: 'click', target: targetResetBtn });
    const persistedAfterReset = JSON.parse(h.storageMap.get('arribo_line_card_order_v2'));
    assert.deepEqual(persistedAfterReset, DEFAULT_ORDER);
    assert.deepEqual(
      h.grid.children.map((c) => c.getAttribute('data-workspace-card')),
      DEFAULT_ORDER
    );
    assert.equal(h.cardsById.get('target').style.order, '');
    assert.equal(h.getInvalidateCalls(), 3);
  }

  // 2. Hidden card skipping, reorder mode toggle, mobile 1-column grouping, and resize refresh
  {
    const h = setupGridHarness({
      initialStorage: { arribo_line_card_order_v2: JSON.stringify(['target', 'departures', 'map', 'schedule', 'telemetry', 'stops']) },
      singleColumn: false
    });
    // Hide 'departures' via hidden flag and 'schedule' via computed display:none
    h.cardsById.get('departures').hidden = true;
    h.cardsById.get('schedule')._computedStyle = { display: 'none', visibility: 'visible' };

    h.app.setupWorkspaceCardOrder();
    assert.equal(h.getInvalidateCalls(), 1);

    // Desktop LEFT visible group is [target, stops] -> moving 'target' down skips hidden 'departures' and swaps with 'stops'
    const targetBar = h.cardsById.get('target').querySelector('.card-reorder-bar');
    const targetDownBtn = h.cardsById.get('target').querySelector('[data-reorder-dir="down"]');
    targetBar.dispatchEvent({ type: 'click', target: targetDownBtn });
    const afterSkip = JSON.parse(h.storageMap.get('arribo_line_card_order_v2'));
    assert.deepEqual(afterSkip, ['stops', 'departures', 'map', 'schedule', 'telemetry', 'target']);

    // Resize while NOT reordering must not invoke applyOrder/invalidateSize
    const callsBeforeResize = h.getInvalidateCalls();
    h.dispatchWindowEvent('resize');
    assert.equal(h.getInvalidateCalls(), callsBeforeResize, 'resize outside reorder mode must be a no-op');

    // Toggle reorder mode ON
    h.toggleBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.grid.classList.contains('is-reordering'), true);
    assert.equal(h.toggleBtn.classList.contains('active'), true);
    assert.equal(h.toggleBtn.getAttribute('aria-pressed'), 'true');
    assert.equal(h.toggleLabel.textContent, 'ca:line.reorderDone');
    assert.equal(h.getInvalidateCalls(), callsBeforeResize + 1);

    // Switch to mobile 1-column mode and fire resize -> visible group is [stops, map, telemetry, target]
    h.setSingleColumn(true);
    h.dispatchWindowEvent('resize');
    assert.equal(h.getInvalidateCalls(), callsBeforeResize + 2, 'resize during reorder mode must refresh order');

    // In 1-column mode, 'map' is no longer first (stops is ahead of it), so its up button is enabled
    assert.equal(h.cardsById.get('map').querySelector('[data-reorder-dir="up"]').disabled, false);
    assert.equal(h.cardsById.get('stops').querySelector('[data-reorder-dir="up"]').disabled, true);
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="down"]').disabled, true);

    // Moving 'map' up in 1-column mode swaps with 'stops'
    const mapBar = h.cardsById.get('map').querySelector('.card-reorder-bar');
    const mapUpBtn = h.cardsById.get('map').querySelector('[data-reorder-dir="up"]');
    mapBar.dispatchEvent({ type: 'click', target: mapUpBtn });
    const afterMobileSwap = JSON.parse(h.storageMap.get('arribo_line_card_order_v2'));
    assert.deepEqual(afterMobileSwap, ['map', 'departures', 'stops', 'schedule', 'telemetry', 'target']);

    // Toggle reorder mode OFF
    h.toggleBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.grid.classList.contains('is-reordering'), false);
    assert.equal(h.toggleBtn.classList.contains('active'), false);
    assert.equal(h.toggleBtn.getAttribute('aria-pressed'), 'false');
    assert.equal(h.toggleLabel.textContent, 'ca:line.reorderBtn');
    assert.equal(h.banner.hidden, true);
  }

  // 3. Inline Done/Reset banner, Escape shortcut (respecting open menu & modals), showLandingView() reset, and language switch sync
  {
    const h = setupGridHarness({
      initialStorage: { arribo_line_card_order_v2: JSON.stringify(['departures', 'target', 'map', 'schedule', 'telemetry', 'stops']) }
    });
    h.app.setupWorkspaceCardOrder();
    assert.equal(h.banner.hidden, true, 'banner starts hidden outside reorder mode');

    // Open settings menu and enter reorder mode -> banner appears and settings menu closes
    h.settingsMenu.hidden = false;
    h.settingsBtn.setAttribute('aria-expanded', 'true');
    h.toggleBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.grid.classList.contains('is-reordering'), true);
    assert.equal(h.banner.hidden, false, 'inline banner must become visible in reorder mode');
    assert.equal(h.settingsMenu.hidden, true, 'settings menu must close when reorder mode starts');
    assert.equal(h.settingsBtn.getAttribute('aria-expanded'), 'false');

    // Banner reset button restores DEFAULT_ORDER without leaving reorder mode
    h.resetBtn.dispatchEvent({ type: 'click' });
    assert.deepEqual(JSON.parse(h.storageMap.get('arribo_line_card_order_v2')), DEFAULT_ORDER);
    assert.equal(h.grid.classList.contains('is-reordering'), true, 'reset keeps reorder mode active');
    assert.equal(h.banner.hidden, false);

    // Inline Done button exits reorder mode and hides banner
    h.doneBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.grid.classList.contains('is-reordering'), false);
    assert.equal(h.banner.hidden, true, 'inline Done must hide banner');
    assert.equal(h.toggleBtn.classList.contains('active'), false);
    assert.equal(h.toggleBtn.getAttribute('aria-pressed'), 'false');
    assert.equal(h.toggleLabel.textContent, 'ca:line.reorderBtn');

    // Re-enter reorder mode and test Escape guards
    h.toggleBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.grid.classList.contains('is-reordering'), true);

    // Escape while settings menu is open must leave reorder mode intact
    h.settingsMenu.hidden = false;
    h.dispatchDocumentEvent({ type: 'keydown', key: 'Escape' });
    assert.equal(h.grid.classList.contains('is-reordering'), true, 'Escape with open settings menu must not exit reorder mode');
    h.settingsMenu.hidden = true;

    // Escape already consumed (defaultPrevented) must leave reorder mode intact
    h.dispatchDocumentEvent({ type: 'keydown', key: 'Escape', defaultPrevented: true });
    assert.equal(h.grid.classList.contains('is-reordering'), true, 'defaultPrevented Escape must not exit reorder mode');

    // Escape while a modal backdrop is active must leave reorder mode intact
    const activeModal = createElement('div', 'stop-modal-backdrop');
    activeModal.classList.add('modal-backdrop', 'active');
    h.setQuerySelectorAll('.modal-backdrop.active', [activeModal]);
    h.dispatchDocumentEvent({ type: 'keydown', key: 'Escape' });
    assert.equal(h.grid.classList.contains('is-reordering'), true, 'Escape with active modal must not exit reorder mode');
    h.setQuerySelectorAll('.modal-backdrop.active', []);

    // Escape with no open menu or modal exits reorder mode
    const escEvent = h.dispatchDocumentEvent({ type: 'keydown', key: 'Escape' });
    assert.equal(escEvent.defaultPrevented, true);
    assert.equal(h.grid.classList.contains('is-reordering'), false, 'Escape must exit reorder mode');
    assert.equal(h.banner.hidden, true);
    assert.equal(h.toggleLabel.textContent, 'ca:line.reorderBtn');

    // Language switch while reorder mode is active preserves line.reorderDone and refreshes card reorder bar labels
    h.toggleBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.grid.classList.contains('is-reordering'), true);
    h.i18n.setLang('es');
    // Simulate ArriboI18n.apply() overwriting static data-i18n="line.reorderBtn" and card headings
    h.toggleLabel.textContent = 'Ordenar';
    h.cardsById.get('target').querySelector('h2').textContent = 'Parada principal ES';
    h.app._syncWorkspaceReorderI18n();
    assert.equal(h.toggleLabel.textContent, 'es:line.reorderDone', 'active reorder label must stay reorderDone after language switch');
    assert.equal(h.cardsById.get('target').querySelector('.card-reorder-label').textContent, 'Parada principal ES');
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="up"]').getAttribute('title'), 'es:line.moveUpCard:{"card":"Parada principal ES"}');
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="up"]').getAttribute('aria-label'), 'es:line.moveUpCard:{"card":"Parada principal ES"}');
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="down"]').getAttribute('title'), 'es:line.moveDownCard:{"card":"Parada principal ES"}');
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="down"]').getAttribute('aria-label'), 'es:line.moveDownCard:{"card":"Parada principal ES"}');
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="reset"]').getAttribute('title'), 'es:line.reorderResetCard:{"card":"Parada principal ES"}');
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="reset"]').getAttribute('aria-label'), 'es:line.reorderResetCard:{"card":"Parada principal ES"}');

    // Switching back to Catalan (where ArriboI18n.apply() restores data-i18n-ca="Ordenar") must still keep line.reorderDone
    h.i18n.setLang('ca');
    h.toggleLabel.textContent = 'Ordenar';
    h.cardsById.get('target').querySelector('h2').textContent = 'Parada principal CA';
    h.app._syncWorkspaceReorderI18n();
    assert.equal(h.toggleLabel.textContent, 'ca:line.reorderDone');
    assert.equal(h.cardsById.get('target').querySelector('.card-reorder-label').textContent, 'Parada principal CA');
    assert.equal(h.cardsById.get('target').querySelector('[data-reorder-dir="up"]').getAttribute('aria-label'), 'ca:line.moveUpCard:{"card":"Parada principal CA"}');

    // showLandingView() resets reorder mode, button state, and hides banner
    h.app._cancelRailStationRequest = () => {};
    h.app.renderLandingHeader = () => {};
    h.app.renderLandingFavoriteLines = () => {};
    h.app.renderLandingFavorites = () => {};
    h.app.updateHeaderFavoritesBadge = () => {};
    h.app.resumeNetworkMap = () => {};
    h.app.showLandingView();
    assert.equal(h.grid.classList.contains('is-reordering'), false, 'showLandingView must clear is-reordering');
    assert.equal(h.banner.hidden, true, 'showLandingView must hide reorder banner');
    assert.equal(h.toggleBtn.classList.contains('active'), false);
    assert.equal(h.toggleBtn.getAttribute('aria-pressed'), 'false');
    assert.equal(h.toggleLabel.textContent, 'ca:line.reorderBtn');
  }

  // 4. Keyboard focus transfer when entering and exiting section reorder mode
  {
    const h = setupGridHarness();
    // Mount #btn-reorder-cards inside #header-settings-menu as in public/index.html
    h.settingsMenu.appendChild(h.toggleBtn);
    const unrelatedBtn = h.registerEl('unrelated-control', 'button');
    h.app.setupWorkspaceCardOrder();

    // Entering reorder mode from focused #btn-reorder-cards moves focus to #btn-reorder-done
    h.settingsMenu.hidden = false;
    h.toggleBtn.focus();
    assert.equal(h.sandbox.document.activeElement, h.toggleBtn);
    h.toggleBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.settingsMenu.hidden, true, 'settings menu hides on enter');
    assert.equal(h.banner.hidden, false, 'reorder banner shows on enter');
    assert.equal(h.sandbox.document.activeElement, h.doneBtn, 'entering reorder mode moves focus to #btn-reorder-done');

    // Exiting via #btn-reorder-done restores focus to #btn-header-settings
    h.doneBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.banner.hidden, true, 'reorder banner hides on Done');
    assert.equal(h.sandbox.document.activeElement, h.settingsBtn, 'exiting via #btn-reorder-done restores focus to #btn-header-settings');

    // Re-enter and exit via Escape while focused on a .card-reorder-btn inside .card-reorder-bar
    h.settingsMenu.hidden = false;
    h.toggleBtn.focus();
    h.toggleBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.sandbox.document.activeElement, h.doneBtn);
    const targetDownBtn = h.cardsById.get('target').querySelector('[data-reorder-dir="down"]');
    targetDownBtn.focus();
    assert.equal(h.sandbox.document.activeElement, targetDownBtn);
    const escEv = h.dispatchDocumentEvent({ type: 'keydown', key: 'Escape' });
    assert.equal(escEv.defaultPrevented, true);
    assert.equal(h.grid.classList.contains('is-reordering'), false);
    assert.equal(h.sandbox.document.activeElement, h.settingsBtn, 'exiting via Escape from .card-reorder-bar restores focus to #btn-header-settings');

    // Re-enter and exit programmatically via showLandingView() while focus is on an unrelated control -> does not steal focus
    h.settingsMenu.hidden = false;
    h.toggleBtn.focus();
    h.toggleBtn.dispatchEvent({ type: 'click' });
    unrelatedBtn.focus();
    h.app._cancelRailStationRequest = () => {};
    h.app.renderLandingHeader = () => {};
    h.app.renderLandingFavoriteLines = () => {};
    h.app.renderLandingFavorites = () => {};
    h.app.updateHeaderFavoritesBadge = () => {};
    h.app.resumeNetworkMap = () => {};
    h.app.showLandingView();
    assert.equal(h.sandbox.document.activeElement, unrelatedBtn, 'programmatic exit does not steal focus from unrelated control');
  }
}

async function testCommuterFavoritesHub() {
  const { app, registerEl, sandbox } = createHarness({ lang: 'ca' });
  const favSection = registerEl('landing-favorites-section');
  const favGrid = registerEl('landing-favorites-grid');
  registerEl('fav-stops-count-badge');
  registerEl('landing-favorite-lines-section');
  const favLinesGrid = registerEl('landing-favorite-lines-grid');
  registerEl('fav-lines-count-badge');

  app.favoriteStops = [];
  app.favoriteLines = [];
  app.availableLines = [
    { id: '1', code: 'L1', name: 'Circular 1', agencyId: 'mataro', color: '#E1001A', stops: [{ id: '101', code: '101' }, { id: '202', code: '202' }] },
    { id: '2', code: 'L2', name: 'Circular 2', agencyId: 'mataro', color: '#0066CC', stops: [{ id: '101', code: '101' }] },
    { id: '3', code: 'L3', name: 'Rocafonda', agencyId: 'mataro', color: '#008A3E', stops: [{ id: '101', code: '101' }] }
  ];
  app.saveFavoriteStops = () => {};
  app.saveFavoriteLines = () => {};

  // 1. Empty state keeps section visible and renders onboarding card
  app.renderLandingFavorites({ reuseCache: true });
  assert.equal(favSection.style.display, 'block');
  assert.match(favGrid.innerHTML, /landing-favorites-empty/);
  assert.match(favGrid.innerHTML, /data-fav-onboard="home"/);
  assert.match(favGrid.innerHTML, /data-fav-onboard="work"/);
  assert.match(favGrid.innerHTML, /data-fav-onboard="search"/);
  assert.match(favGrid.innerHTML, /data-fav-onboard="nearby"/);

  // 2. Legacy record normalization + multi-line backfill
  const normalized = app.sortNormalizedFavoriteStops([
    app.normalizeFavoriteStopRecord({ id: '202', name: 'Second', lines: ['1'], order: 1 }, 0),
    app.normalizeFavoriteStopRecord({ id: '101', name: 'Legacy Stop', lines: ['1'], aliasType: 'home', order: 0 }, 1)
  ]);
  assert.equal(normalized[0].id, '101', 'must sort by explicit order');
  assert.equal(normalized[0].aliasType, 'home');
  app.favoriteStops = normalized;
  const backfilled = app.backfillFavoriteStopLines();
  assert.equal(backfilled, true, 'must backfill missing lines from catalog');
  assert.deepEqual(Array.from(app.favoriteStops[0].lines), ['1', '2', '3']);

  // 3. Alias editing and reorder controls
  app.setFavoriteStopAlias('202', { aliasType: 'work' });
  assert.equal(app.favoriteStops[1].aliasType, 'work');
  app.setFavoriteStopAlias('202', { alias: 'Gimnàs', aliasType: 'custom' });
  assert.equal(app.favoriteStops[1].alias, 'Gimnàs');
  assert.equal(app.favoriteStops[1].aliasType, 'custom');
  app.moveFavoriteStop('202', -1);
  assert.equal(app.favoriteStops[0].id, '202', 'moveFavoriteStop up must swap card order');
  assert.equal(app.favoriteStops[0].order, 0);
  assert.equal(app.favoriteStops[1].order, 1);

  // 4. Bounded concurrency (<= 4 in-flight) for external stop departure fetches
  let inflight = 0;
  let maxInflight = 0;
  const pendingResolvers = [];
  const extStops = Array.from({ length: 7 }, (_, i) => ({ id: `ext:${i}`, code: `ext:${i}`, name: `Ext ${i}`, lines: [`rodalies:R${i + 1}`] }));
  for (const s of extStops) registerEl(`fav-arrivals-${s.id}`);
  app.favoriteStops = extStops;
  app._favArrivalsCache = new Map();
  app._createRequest = () => ({
    cancel() {},
    json() {
      return new Promise((resolve) => {
        inflight++;
        if (inflight > maxInflight) maxInflight = inflight;
        pendingResolvers.push(() => { inflight--; resolve({ success: true, data: { departures: [] } }); });
      });
    }
  });
  const batchPromise = app.fetchAndRenderFavArrivalsBatch(extStops.map(s => s.id));
  assert.equal(inflight, 4, 'bounded pool should start exactly 4 concurrent external requests synchronously');
  while (pendingResolvers.length > 0) {
    pendingResolvers.shift()();
    await Promise.resolve();
    await Promise.resolve();
  }
  await batchPromise;
  assert.equal(maxInflight, 4, 'bounded pool must never exceed 4 concurrent external requests');

  // 5. Favorite line live count & disruption pills without per-line polling
  app.favoriteLines = [{ id: '1', code: 'L1', name: 'Circular 1', agencyId: 'mataro', color: '#E1001A' }];
  app._lastFleetVehicles = [{ lineId: '1', lineCode: 'L1' }, { lineId: '1', lineCode: 'L1' }];
  app._lastDisruptions = [{ linesAffected: ['1'], title: 'Obres', active: true }];
  app._landingDisruptionsLoadedAt = Date.now();
  app.renderLandingFavoriteLines();
  assert.match(favLinesGrid.innerHTML, /fav-line-live-pill/);
  assert.match(favLinesGrid.innerHTML, /ca:fav\.liveMany/);
  assert.match(favLinesGrid.innerHTML, /fav-line-alert-pill/);
  assert.match(favLinesGrid.innerHTML, /ca:fav\.alertOne/);

  // 6. Inline search favorite toggle without navigation
  const btnHtml = app.renderSearchFavButton('stop', { stopId: '303', stopName: 'Plaça Espanya', lines: ['1', '2'] });
  assert.match(btnHtml, /data-combobox-ignore="true"/);
  assert.match(btnHtml, /aria-pressed="false"/);
  let navigated = false;
  app.openStopModal = () => { navigated = true; };
  app.toggleFavoriteStop = (id) => { app.favoriteStops.push({ id, code: id, name: 'Plaça Espanya', lines: ['1', '2'] }); };
  app.isFavoriteStop = (id) => app.favoriteStops.some(s => String(s.id) === String(id));
  const attrs = new Map([
    ['data-fav-stop-id', '303'],
    ['data-fav-stop-name', 'Plaça Espanya'],
    ['data-fav-stop-lines', '1,2']
  ]);
  const fakeBtn = {
    classList: createClassList(),
    textContent: '☆',
    getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
    setAttribute: (k, v) => attrs.set(k, String(v))
  };
  sandbox.document.querySelectorAll = () => [fakeBtn];
  app.handleSearchFavToggle(fakeBtn);
  assert.equal(navigated, false, 'inline search star toggle must not navigate');
  assert.equal(fakeBtn.getAttribute('aria-pressed'), 'true');
}

async function main() {
  testHighlightSchematicBus();
  testRenderSingleSchematicTrack();
  testSchematicFingerprintAndThermometer();
  await testFavArrivalsWorkflow();
  await testCommuterFavoritesHub();
  testSetupWorkspaceCardOrder();
  console.log('PASS app_schematic_favs_card_order_test (all 9 audited public/js/screens/main/ methods verified)');
}

main().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
