'use strict';

/**
 * test/network_map_filters_test.js
 *
 * Offline behavioral tests for NetworkMap filter rules, zoom-11 & viewport-bounds
 * bus route gating, train/bus visibility toggling, and TransitApp filter cookie
 * persistence / legacy localStorage migration.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

class MockBounds {
  constructor(south, west, north, east) {
    this.south = south;
    this.west = west;
    this.north = north;
    this.east = east;
  }

  static fromPoints(pts) {
    if (!Array.isArray(pts) || pts.length === 0) return new MockBounds(NaN, NaN, NaN, NaN);
    let south = Infinity;
    let north = -Infinity;
    let west = Infinity;
    let east = -Infinity;
    for (const p of pts) {
      const lat = Array.isArray(p) ? Number(p[0]) : Number(p?.lat);
      const lng = Array.isArray(p) ? Number(p[1]) : Number(p?.lng);
      if (!Number.isFinite(lat) || !Number.isFinite(lng)) continue;
      if (lat < south) south = lat;
      if (lat > north) north = lat;
      if (lng < west) west = lng;
      if (lng > east) east = lng;
    }
    return new MockBounds(south, west, north, east);
  }

  isValid() {
    return (
      Number.isFinite(this.south) &&
      Number.isFinite(this.west) &&
      Number.isFinite(this.north) &&
      Number.isFinite(this.east)
    );
  }

  pad(ratio) {
    if (!this.isValid()) return this;
    const dLat = (this.north - this.south) * ratio;
    const dLon = (this.east - this.west) * ratio;
    return new MockBounds(
      this.south - dLat,
      this.west - dLon,
      this.north + dLat,
      this.east + dLon
    );
  }

  intersects(other) {
    if (!this.isValid() || !other || !other.isValid()) return false;
    return !(
      other.east < this.west ||
      other.west > this.east ||
      other.north < this.south ||
      other.south > this.north
    );
  }
}

function createMockContext2D() {
  return {
    save() {},
    restore() {},
    beginPath() {},
    closePath() {},
    moveTo() {},
    arcTo() {},
    arc() {},
    fill() {},
    stroke() {},
    setLineDash() {},
    fillText() {},
    globalAlpha: 1,
    fillStyle: '',
    strokeStyle: '',
    lineWidth: 1,
    font: '',
    textAlign: 'center',
    textBaseline: 'middle'
  };
}

function createLeafletHarness() {
  class BaseCanvas {
    constructor(options = {}) {
      this.options = { ...options };
      this._layers = new Set();
      this._ctx = createMockContext2D();
      this._drawing = false;
      this._dirty = false;
    }

    _addLayer(layer) {
      this._layers.add(layer);
    }

    _removeLayer(layer) {
      this._layers.delete(layer);
    }

    _updatePath() {
      this._dirty = true;
    }

    _redraw() {}
  }

  BaseCanvas.extend = function extend(proto) {
    class SubCanvas extends BaseCanvas {}
    Object.assign(SubCanvas.prototype, proto);
    return SubCanvas;
  };

  class MockLayerGroup {
    constructor() {
      this._layers = new Set();
      this._map = null;
    }

    addTo(map) {
      this._map = map;
      map.addLayer(this);
      return this;
    }

    addLayer(layer) {
      this._layers.add(layer);
      if (this._map && typeof layer._onAddToMap === 'function') {
        layer._onAddToMap(this._map);
      }
      return this;
    }

    removeLayer(layer) {
      if (!this._layers.has(layer)) return this;
      this._layers.delete(layer);
      if (typeof layer._onRemoveFromMap === 'function') {
        layer._onRemoveFromMap();
      }
      return this;
    }

    hasLayer(layer) {
      return this._layers.has(layer);
    }

    clearLayers() {
      for (const layer of Array.from(this._layers)) {
        this.removeLayer(layer);
      }
      return this;
    }

    getBounds() {
      const pts = [];
      for (const layer of this._layers) {
        if (typeof layer.getLatLngs === 'function') {
          pts.push(...layer.getLatLngs());
        }
      }
      return MockBounds.fromPoints(pts);
    }
  }

  class MockCircleMarker {
    constructor(latlng, options = {}) {
      this._latlng = { lat: Number(latlng[0]), lng: Number(latlng[1]) };
      this.options = { fill: true, stroke: true, ...options };
      this._radius = options.radius || 9;
      this._renderer = options.renderer || null;
      this._map = null;
    }

    _onAddToMap(map) {
      this._map = map;
      if (this._renderer && typeof this._renderer._addLayer === 'function') {
        this._renderer._addLayer(this);
      }
    }

    _onRemoveFromMap() {
      if (this._renderer && typeof this._renderer._removeLayer === 'function') {
        this._renderer._removeLayer(this);
      }
      this._map = null;
    }

    addTo(target) {
      if (target && typeof target.addLayer === 'function') {
        target.addLayer(this);
      }
      return this;
    }

    getLatLng() {
      return this._latlng;
    }

    setLatLng(latlng) {
      this._latlng = Array.isArray(latlng)
        ? { lat: Number(latlng[0]), lng: Number(latlng[1]) }
        : { lat: Number(latlng.lat), lng: Number(latlng.lng) };
      return this;
    }

    setRadius(r) {
      this._radius = r;
      this.options.radius = r;
      return this;
    }

    setStyle(style) {
      Object.assign(this.options, style);
      return this;
    }

    bindPopup() {
      return this;
    }

    isPopupOpen() {
      return false;
    }

    setPopupContent() {
      return this;
    }
  }

  class MockMap {
    constructor() {
      this._zoom = 13;
      this._bounds = new MockBounds(41.50, 2.38, 41.58, 2.50);
      this._handlers = new Map();
      this._layers = new Set();
      this._panes = { overlayPane: { style: { zIndex: '400' } } };
    }

    setView() {
      return this;
    }

    createPane(name) {
      const pane = { name, style: {} };
      this._panes[name] = pane;
      return pane;
    }

    getPane(name) {
      return this._panes[name];
    }

    getZoom() {
      return this._zoom;
    }

    setZoomForTest(z) {
      this._zoom = z;
      this.fire('zoomend', {});
    }

    getBounds() {
      return this._bounds;
    }

    setBoundsForTest(south, west, north, east) {
      this._bounds = new MockBounds(south, west, north, east);
    }

    on(event, fn) {
      if (!this._handlers.has(event)) this._handlers.set(event, []);
      this._handlers.get(event).push(fn);
      return this;
    }

    fire(event, payload) {
      for (const fn of this._handlers.get(event) || []) {
        fn(payload);
      }
    }

    addLayer(layer) {
      this._layers.add(layer);
      return this;
    }

    removeLayer(layer) {
      this._layers.delete(layer);
      return this;
    }

    hasLayer(layer) {
      return this._layers.has(layer);
    }

    invalidateSize() {}

    remove() {}
  }

  const L = {
    Canvas: BaseCanvas,
    canvas: (opts) => new BaseCanvas(opts),
    map: () => new MockMap(),
    layerGroup: () => new MockLayerGroup(),
    featureGroup: () => new MockLayerGroup(),
    circleMarker: (latlng, opts) => new MockCircleMarker(latlng, opts),
    tileLayer: () => ({ addTo() { return this; }, remove() {} }),
    polyline: (pts, opts) => ({
      options: opts || {},
      _pts: pts || [],
      getLatLngs: () => pts || [],
      getBounds: () => MockBounds.fromPoints(pts || []),
      addTo(target) {
        if (target && typeof target.addLayer === 'function') target.addLayer(this);
        return this;
      }
    }),
    point: (x, y) => ({ x, y }),
    latLngBounds: (a, b) => {
      if (Array.isArray(a) && Array.isArray(b)) {
        return MockBounds.fromPoints([a, b]);
      }
      return MockBounds.fromPoints(Array.isArray(a) ? a : []);
    }
  };

  return { L };
}

function parseFilterCheckboxRows(html, container, onFocus, onRemoveInput) {
  const rows = [];
  const labelRe = /<label\s+class="([^"]+)">\s*<input\s+type="checkbox"\s+data-filter-kind="([^"]+)"\s+data-filter-val="([^"]+)"(\s+checked)?>/g;
  let m;
  while ((m = labelRe.exec(String(html || '')))) {
    const [, classAttr, kind, val, checkedAttr] = m;
    const labelClasses = new Set(classAttr.split(/\s+/).filter(Boolean));
    const row = {
      parentElement: container,
      isConnected: true,
      removed: false,
      classList: {
        add(c) { labelClasses.add(c); },
        remove(c) { labelClasses.delete(c); },
        toggle(c, force) {
          const next = force === undefined ? !labelClasses.has(c) : Boolean(force);
          if (next) labelClasses.add(c);
          else labelClasses.delete(c);
          return next;
        },
        contains(c) { return labelClasses.has(c); }
      },
      remove() {
        row.removed = true;
        row.isConnected = false;
        if (row.input) {
          row.input.isConnected = false;
          if (typeof onRemoveInput === 'function') onRemoveInput(row.input);
        }
        const idx = container._parsedRows.indexOf(row);
        if (idx >= 0) container._parsedRows.splice(idx, 1);
      }
    };
    const input = {
      dataset: { filterKind: kind, filterVal: val },
      checked: Boolean(checkedAttr),
      isConnected: true,
      parentElement: row,
      focus() {
        if (typeof onFocus === 'function') onFocus(input);
      },
      closest(sel) {
        if (sel === 'input[data-filter-kind]') return input;
        if (sel === '.network-map-filter-chip' && row.classList.contains('network-map-filter-chip')) return row;
        if (sel === '.network-map-filter-row' && row.classList.contains('network-map-filter-row')) return row;
        return null;
      }
    };
    row.input = input;
    rows.push(row);
  }
  return rows;
}

function makeEl(id = '', onFocus = null, onRemoveInput = null) {
  const attrs = new Map();
  const classes = new Set();
  const listeners = new Map();
  const descendants = new Set();
  let htmlValue = '';
  const el = {
    id,
    hidden: false,
    value: '',
    style: {},
    dataset: {},
    textContent: '',
    innerHTMLSetCount: 0,
    _parsedRows: [],
    get innerHTML() {
      return htmlValue;
    },
    set innerHTML(next) {
      if (typeof onRemoveInput === 'function') {
        for (const r of el._parsedRows) {
          r.isConnected = false;
          if (r.input) {
            r.input.isConnected = false;
            onRemoveInput(r.input);
          }
        }
      }
      htmlValue = String(next ?? '');
      el.innerHTMLSetCount++;
      el._parsedRows = parseFilterCheckboxRows(htmlValue, el, onFocus, onRemoveInput);
    },
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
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
    removeAttribute(k) { attrs.delete(String(k)); },
    hasAttribute(k) { return attrs.has(String(k)); },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(type, ev = {}) {
      const event = {
        stopPropagation() { this.propagationStopped = true; },
        preventDefault() { this.defaultPrevented = true; },
        propagationStopped: false,
        defaultPrevented: false,
        ...ev
      };
      for (const fn of listeners.get(type) || []) {
        fn(event);
      }
      return event;
    },
    dispatchClick(ev = {}) {
      return el.dispatchEvent('click', ev);
    },
    dispatchInput(ev = {}) {
      return el.dispatchEvent('input', ev);
    },
    dispatchChange(ev = {}) {
      return el.dispatchEvent('change', ev);
    },
    dispatchKeydown(ev = {}) {
      return el.dispatchEvent('keydown', ev);
    },
    addDescendant(node) {
      descendants.add(node);
    },
    contains(node) {
      return node === el || descendants.has(node) || el._parsedRows.some(r => r === node || r.input === node);
    },
    hasChildNodes() {
      return el._parsedRows.length > 0 || Boolean(htmlValue);
    },
    focus() {
      if (typeof onFocus === 'function') onFocus(el);
    },
    querySelector: () => null,
    querySelectorAll(sel) {
      const m = /^input\[data-filter-kind="([^"]+)"\]$/.exec(String(sel || ''));
      if (!m) return [];
      const kind = m[1];
      return el._parsedRows.filter(r => r.input.dataset.filterKind === kind).map(r => r.input);
    },
    appendChild(child) {
      if (child) descendants.add(child);
    }
  };
  return el;
}

function createCookieStore() {
  const jar = new Map();
  return {
    jar,
    get() {
      return Array.from(jar.entries()).map(([k, v]) => `${k}=${v}`).join('; ');
    },
    set(raw) {
      const parts = String(raw || '').split(';').map(s => s.trim());
      if (!parts[0]) return;
      const eq = parts[0].indexOf('=');
      if (eq < 0) return;
      const name = parts[0].slice(0, eq);
      const val = parts[0].slice(eq + 1);
      const isExpired = parts.some(p => /^max-age=0$/i.test(p));
      if (isExpired) {
        jar.delete(name);
      } else {
        jar.set(name, val);
      }
    },
    clear() {
      jar.clear();
    }
  };
}

function createStorageMock() {
  const store = new Map();
  return {
    store,
    throwOnRead: false,
    getItem(k) {
      if (this.throwOnRead) throw new Error('storage disabled');
      return store.has(k) ? store.get(k) : null;
    },
    setItem(k, v) {
      store.set(String(k), String(v));
    },
    removeItem(k) {
      store.delete(String(k));
    },
    clear() {
      store.clear();
    }
  };
}

function loadSandbox() {
  const { L } = createLeafletHarness();
  const domElements = new Map();
  const cookies = createCookieStore();
  const localStorageMock = createStorageMock();

  const docListeners = new Map();
  let activeElement = null;
  const setActive = (el) => { activeElement = el; };
  let bodyEl = null;
  const onRemoveInput = (input) => {
    if (activeElement === input) activeElement = bodyEl;
  };

  for (const id of [
    'network-map-container',
    'landing-network-map-section',
    'network-map-bus-routes-toggle',
    'network-map-bus-routes-help',
    'network-map-bus-routes-tooltip',
    'network-map-filter-wrap',
    'network-map-filter-btn',
    'network-map-filter-count',
    'network-map-filter-menu',
    'network-map-filter-backdrop',
    'network-map-filter-reset',
    'network-map-filter-close',
    'network-map-filter-search',
    'network-map-filter-modes',
    'network-map-filter-ops',
    'network-map-filter-lines',
    'network-map-filter-modes-section',
    'network-map-filter-ops-section',
    'network-map-filter-ops-toggle-all',
    'network-map-filter-lines-section',
    'network-map-filter-empty'
  ]) {
    domElements.set(id, makeEl(id, setActive, onRemoveInput));
  }

  domElements.get('network-map-bus-routes-tooltip').hidden = true;

  const wrapEl = domElements.get('network-map-filter-wrap');
  for (const childId of [
    'network-map-filter-btn',
    'network-map-filter-menu',
    'network-map-filter-reset',
    'network-map-filter-close',
    'network-map-filter-search',
    'network-map-filter-modes',
    'network-map-filter-ops',
    'network-map-filter-ops-toggle-all',
    'network-map-filter-lines'
  ]) {
    wrapEl.addDescendant(domElements.get(childId));
  }

  bodyEl = makeEl('body', setActive);
  const documentMock = {
    hidden: false,
    readyState: 'complete',
    head: makeEl('head', setActive),
    body: bodyEl,
    get activeElement() { return activeElement; },
    documentElement: {
      getAttribute: () => 'dark',
      setAttribute() {},
      removeAttribute() {}
    },
    getElementById: (id) => domElements.get(id) || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchClick(ev = {}) {
      const event = {
        stopPropagation() { this.propagationStopped = true; },
        preventDefault() { this.defaultPrevented = true; },
        propagationStopped: false,
        defaultPrevented: false,
        ...ev
      };
      for (const fn of docListeners.get('click') || []) {
        fn(event);
      }
      return event;
    },
    dispatchKeydown(ev = {}) {
      const event = {
        stopPropagation() { this.propagationStopped = true; },
        preventDefault() { this.defaultPrevented = true; },
        propagationStopped: false,
        defaultPrevented: false,
        ...ev
      };
      for (const fn of docListeners.get('keydown') || []) {
        fn(event);
      }
      return event;
    },
    createElement: (tag) => makeEl(tag, setActive)
  };
  Object.defineProperty(documentMock, 'cookie', {
    get: () => cookies.get(),
    set: (v) => cookies.set(v)
  });

  let nextTimerId = 1;
  const timers = new Map();
  const fakeSetTimeout = (fn, ms = 0) => {
    const id = nextTimerId++;
    timers.set(id, { fn, ms: Number(ms) || 0 });
    return id;
  };
  const fakeClearTimeout = (id) => {
    timers.delete(id);
  };
  const flushTimers = () => {
    const pending = Array.from(timers.entries());
    timers.clear();
    for (const [, entry] of pending) {
      if (typeof entry.fn === 'function') entry.fn();
    }
    return pending.length;
  };

  const sandbox = {
    console,
    Math,
    Date,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Map,
    Set,
    RegExp,
    Error,
    Promise,
    JSON,
    Intl,
    URLSearchParams,
    encodeURIComponent,
    decodeURIComponent,
    parseInt,
    parseFloat,
    isNaN,
    isFinite,
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    setInterval: () => 0,
    clearInterval: () => {},
    performance: { now: () => Date.now() },
    requestAnimationFrame: (fn) => { if (typeof fn === 'function') fn(); return 1; },
    cancelAnimationFrame: () => {},
    L,
    document: documentMock,
    localStorage: localStorageMock,
    sessionStorage: createStorageMock(),
    navigator: { languages: ['ca-ES'], language: 'ca-ES' },
    location: { hash: '', pathname: '/', search: '', protocol: 'http:' },
    history: { pushState() {}, replaceState() {} },
    getComputedStyle: () => ({ getPropertyValue: () => '' })
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.addEventListener = () => {};

  const ctx = vm.createContext(sandbox);
  fl.loadSharedUtils(ctx);
  fl.runFilesInContext([fl.STORAGE_FILE], ctx);
  fl.loadMap(ctx);
  fl.loadNetworkMap(ctx);
  fl.loadMainApp(ctx);

  const exports = vm.runInContext('({ NetworkMap, TransitApp, TransitCookies, TransitUtils })', ctx);
  return {
    ...exports,
    domElements,
    documentMock,
    cookies,
    localStorageMock,
    timers,
    flushTimers,
    pendingTimerCount: () => timers.size,
    sandbox
  };
}

function buildPopulatedNetworkMap(NetworkMap) {
  const nm = new NetworkMap('network-map-container');
  nm.setLineCatalog([
    { code: 'L1', name: 'Line 1', color: '#009485' },
    { code: 'L2', name: 'Line 2', color: '#ef4444' }
  ]);

  // Add synthetic Mataró route layers (L1 and L2)
  const addMataroLine = (code, color, pts) => {
    const routes = nm.map ? { _code: code } : null;
    const routesGroup = {
      _code: code,
      getBounds: () => MockBounds.fromPoints(pts)
    };
    nm.lineGeometries.set(code, { color, name: `Line ${code}`, primary: pts, secondary: [] });
    nm.lineLayers.set(code, {
      routes: routesGroup,
      stops: routes,
      arrows: null,
      paths: [pts],
      color,
      bounds: MockBounds.fromPoints(pts)
    });
  };
  addMataroLine('L1', '#009485', [[41.535, 2.440], [41.545, 2.448]]);
  addMataroLine('L2', '#ef4444', [[41.538, 2.435], [41.550, 2.445]]);

  // Add Mataró buses on L1 and L2
  nm.busesByLine.set('L1', [
    { vehicleId: '2680', lineCode: 'L1', lat: 41.540, lon: 2.442, bearing: 90 }
  ]);
  nm.busesByLine.set('L2', [
    { vehicleId: '2681', lineCode: 'L2', lat: 41.544, lon: 2.441, bearing: 180 }
  ]);
  nm.redrawLineBuses('L1');
  nm.redrawLineBuses('L2');

  // Add non-Mataró Catalonia rail, metro, tram, and bus routes:
  // - inViewBus is inside default viewport [41.50..41.58, 2.38..2.50]
  // - farBus is far outside padded viewport bounds (e.g. Girona area 41.98, 2.82)
  nm.setRailRoutes([
    { agencyId: 'renfe_rodalies', code: 'R1', mode: 'rail', color: '#7dbcec', path: [[41.52, 2.42], [41.56, 2.46]] },
    { agencyId: 'fgc', code: 'S1', mode: 'rail', color: '#f97316', path: [[41.51, 2.10], [41.56, 2.15]] },
    { agencyId: 'tmb', code: 'L1', mode: 'metro', color: '#e11d48', path: [[41.38, 2.16], [41.40, 2.19]] },
    { agencyId: 'tram', code: 'T1', mode: 'tram', color: '#10b981', path: [[41.38, 2.12], [41.39, 2.14]] },
    { agencyId: 'moventis', code: 'C10', mode: 'bus', color: '#2563eb', path: [[41.53, 2.43], [41.55, 2.45]] },
    { agencyId: 'girona', code: 'G1', mode: 'bus', color: '#8b5cf6', path: [[41.97, 2.81], [41.99, 2.83]] }
  ]);

  // Add live train and regional bus feeds
  nm.applyTrains({
    enabled: true,
    trains: [
      { id: 'TR_R1', agencyId: 'renfe_rodalies', lineCode: 'R1', mode: 'rail', lat: 41.535, lon: 2.444, ageSec: 5 },
      { id: 'TR_S1', agencyId: 'fgc', lineCode: 'S1', mode: 'rail', lat: 41.540, lon: 2.120, ageSec: 5 },
      { id: 'TR_M1', agencyId: 'tmb', lineCode: 'L1', mode: 'metro', lat: 41.390, lon: 2.170, ageSec: 5 }
    ]
  });
  nm.applyMoventis({
    enabled: true,
    vehicles: [
      { id: 'MOV_C10', agencyId: 'moventis', lineCode: 'C10', mode: 'bus', lat: 41.540, lon: 2.445, isRealTime: true }
    ]
  });

  nm.applyLineVisibility();
  return nm;
}

function runTests() {
  console.log('🧪 Testing NetworkMap filters, zoom/bounds route gating, and filter persistence...');

  const env = loadSandbox();
  const { NetworkMap, TransitApp, TransitCookies, TransitUtils, domElements, documentMock, cookies, localStorageMock } = env;

  // 1. setLineFilter, isLineVisible, isRailLineVisible, and applyLineVisibility across all filter kinds
  {
    const nm = buildPopulatedNetworkMap(NetworkMap);
    const l1Bus = nm.busMarkersMap.get('L1|2680').marker;
    const l2Bus = nm.busMarkersMap.get('L2|2681').marker;
    const l1Routes = nm.lineLayers.get('L1').routes;
    const l2Routes = nm.lineLayers.get('L2').routes;

    // Default 'all' filter
    assert.equal(nm.isLineVisible('L1'), true);
    assert.equal(nm.isLineVisible('2'), true);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), true);
    assert.equal(nm.isRailLineVisible('tmb', 'L1'), true, 'omitted mode defaults to metro for tmb');
    assert.equal(nm.isRailLineVisible('fgc', 'S1'), true, 'omitted mode defaults to rail for non-tmb');
    assert.equal(nm.busLayer.hasLayer(l1Bus), true);
    assert.equal(nm.busLayer.hasLayer(l2Bus), true);
    assert.equal(nm.routeLayer.hasLayer(l1Routes), true);
    assert.equal(nm.routeLayer.hasLayer(l2Routes), true);

    // mode:rail -> hides Mataró buses and regional buses; shows rail only
    nm.setLineFilter('mode:rail');
    assert.deepEqual({ ...nm.mapFilter }, { kind: 'mode', mode: 'rail' });
    assert.equal(nm.lineFilter, 'all');
    assert.equal(nm.isLineVisible('L1'), false);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), true);
    assert.equal(nm.isRailLineVisible('fgc', 'S1', 'rail'), true);
    assert.equal(nm.isRailLineVisible('tmb', 'L1', 'metro'), false);
    assert.equal(nm.isRailLineVisible('moventis', 'C10', 'bus'), false);
    assert.equal(nm.busLayer.hasLayer(l1Bus), false, 'L1 bus detached under mode:rail');
    assert.equal(nm.busLayer.hasLayer(l2Bus), false, 'L2 bus detached under mode:rail');
    assert.equal(nm.routeLayer.hasLayer(l1Routes), false);
    assert.equal(nm.movMarkers.has('MOV_C10'), false, 'regional bus removed under mode:rail');
    assert.equal(nm.trainMarkers.has('TR_R1'), true, 'R1 train stays under mode:rail');
    assert.equal(nm.trainMarkers.has('TR_M1'), false, 'TMB metro removed under mode:rail');

    // mode:metro -> matches default tmb mode even when mode argument omitted
    nm.setLineFilter('mode:metro');
    assert.equal(nm.isRailLineVisible('tmb', 'L1'), true);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1'), false);
    assert.equal(nm.isLineVisible('L1'), false);

    // mode:bus -> shows Mataró buses and regional buses, hides rail/metro/tram
    nm.setLineFilter('mode:bus');
    assert.equal(nm.isLineVisible('L1'), true);
    assert.equal(nm.isLineVisible('L2'), true);
    assert.equal(nm.isRailLineVisible('moventis', 'C10', 'bus'), true);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), false);
    assert.equal(nm.busLayer.hasLayer(l1Bus), true, 'L1 bus re-attached under mode:bus');
    assert.equal(nm.busLayer.hasLayer(l2Bus), true, 'L2 bus re-attached under mode:bus');
    assert.equal(nm.movMarkers.has('MOV_C10'), true);

    // op:mataro -> shows Mataró buses only, closes rail filter
    nm.setLineFilter('op:mataro');
    assert.deepEqual({ ...nm.mapFilter }, { kind: 'op', agencyId: 'mataro' });
    assert.equal(nm.railFilterOpen(), false);
    assert.equal(nm.isLineVisible('L1'), true);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), false);
    assert.equal(nm.isRailLineVisible('moventis', 'C10', 'bus'), false);
    assert.equal(nm.busLayer.hasLayer(l1Bus), true);
    assert.equal(nm.map.hasLayer(nm.trainLayer), false, 'trainLayer removed when op:mataro is active');

    // op:fgc -> shows FGC only, hides Mataró & Rodalies
    nm.setLineFilter('op:fgc');
    assert.equal(nm.railFilterOpen(), true);
    assert.equal(nm.isLineVisible('L1'), false);
    assert.equal(nm.isRailLineVisible('fgc', 'S1', 'rail'), true);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), false);
    assert.equal(nm.busLayer.hasLayer(l1Bus), false);
    assert.equal(nm.trainMarkers.has('TR_S1'), true);
    assert.equal(nm.trainMarkers.has('TR_R1'), false);

    // rail line ref ('renfe_rodalies:R1') -> shows only that exact line
    nm.setLineFilter('renfe_rodalies:R1');
    assert.deepEqual({ ...nm.mapFilter }, { kind: 'rail', agencyId: 'renfe_rodalies', code: 'R1' });
    assert.equal(nm.lineFilter, 'all');
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), true);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R2', 'rail'), false);
    assert.equal(nm.isRailLineVisible('fgc', 'S1', 'rail'), false);
    assert.equal(nm.isLineVisible('L1'), false);
    assert.equal(nm.trainMarkers.has('TR_R1'), true);
    assert.equal(nm.trainMarkers.has('TR_S1'), false);

    // Mataró bare line number ('1') -> canonicalizes to L1, hides L2 and rail
    nm.setLineFilter('1');
    assert.deepEqual({ ...nm.mapFilter }, { kind: 'bus', code: 'L1' });
    assert.equal(nm.lineFilter, 'L1');
    assert.equal(nm.isLineVisible('L1'), true);
    assert.equal(nm.isLineVisible('1'), true);
    assert.equal(nm.isLineVisible('L2'), false);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), false);
    assert.equal(nm.busLayer.hasLayer(l1Bus), true);
    assert.equal(nm.busLayer.hasLayer(l2Bus), false);
    assert.equal(nm.routeLayer.hasLayer(l1Routes), true);
    assert.equal(nm.routeLayer.hasLayer(l2Routes), false);

    // Back to 'all'
    nm.setLineFilter('all');
    assert.deepEqual({ ...nm.mapFilter }, { kind: 'all' });
    assert.equal(nm.busLayer.hasLayer(l1Bus), true);
    assert.equal(nm.busLayer.hasLayer(l2Bus), true);

    nm.destroy();
    ok('setLineFilter, isLineVisible, isRailLineVisible, and applyLineVisibility cover all/mode/op/rail/bus');
  }

  // 2. Single unified filter source: setUserFilter retired from NetworkMap
  {
    const nm = buildPopulatedNetworkMap(NetworkMap);
    assert.equal(typeof nm.setUserFilter, 'undefined', 'NetworkMap.setUserFilter is retired in favor of unified setLineFilter');
    nm.destroy();
    ok('NetworkMap relies solely on unified setLineFilter without parallel userFilter state');
  }

  // 3. renderRailRoutes & setAllBusRoutesShown: zoom-11 gating and padded viewport bounds clipping
  {
    const nm = buildPopulatedNetworkMap(NetworkMap);
    const r1Poly = nm.railRoutes.find(r => r.code === 'R1').polyline;
    const tramPoly = nm.railRoutes.find(r => r.code === 'T1').polyline;
    const inViewBusPoly = nm.railRoutes.find(r => r.code === 'C10').polyline;
    const farBusPoly = nm.railRoutes.find(r => r.code === 'G1').polyline;
    const l1MataroRoutes = nm.lineLayers.get('L1').routes;

    // At zoom 13 (default), viewport [41.50..41.58, 2.38..2.50]:
    // rail/tram visible, in-view bus C10 visible, far bus G1 clipped out
    assert.equal(nm.railRouteLayer.hasLayer(r1Poly), true, 'rail visible at zoom 13');
    assert.equal(nm.railRouteLayer.hasLayer(tramPoly), true, 'tram visible at zoom 13');
    assert.equal(nm.railRouteLayer.hasLayer(inViewBusPoly), true, 'in-view bus C10 visible at zoom 13');
    assert.equal(nm.railRouteLayer.hasLayer(farBusPoly), false, 'out-of-bounds bus G1 clipped at zoom 13');
    assert.equal(nm.routeLayer.hasLayer(l1MataroRoutes), true, 'Mataró route visible at zoom 13');

    // Drop zoom below 11 -> non-Mataró bus polylines AND Mataró route polylines hidden under 'all'
    nm.map.setZoomForTest(10);
    nm.applyLineVisibility();
    nm.renderRailRoutes();
    assert.equal(nm.railRouteLayer.hasLayer(r1Poly), true, 'rail stays visible below zoom 11');
    assert.equal(nm.railRouteLayer.hasLayer(tramPoly), true, 'tram stays visible below zoom 11');
    assert.equal(nm.railRouteLayer.hasLayer(inViewBusPoly), false, 'in-view bus C10 hidden below zoom 11');
    assert.equal(nm.railRouteLayer.hasLayer(farBusPoly), false, 'far bus G1 hidden below zoom 11');
    assert.equal(nm.routeLayer.hasLayer(l1MataroRoutes), false, 'Mataró route hidden below zoom 11 without specific filter');

    // setAllBusRoutesShown(true) overrides both zoom-11 and bounds clipping
    nm.setAllBusRoutesShown(true);
    assert.equal(nm.allBusRoutesShown, true);
    assert.equal(nm.railRouteLayer.hasLayer(inViewBusPoly), true, 'C10 visible at zoom 10 when allBusRoutesShown=true');
    assert.equal(nm.railRouteLayer.hasLayer(farBusPoly), true, 'G1 visible outside viewport when allBusRoutesShown=true');
    assert.equal(nm.routeLayer.hasLayer(l1MataroRoutes), true, 'Mataró route visible at zoom 10 when allBusRoutesShown=true');

    // setAllBusRoutesShown(false) re-enables zoom-11 gating
    nm.setAllBusRoutesShown(false);
    assert.equal(nm.allBusRoutesShown, false);
    assert.equal(nm.railRouteLayer.hasLayer(inViewBusPoly), false);
    assert.equal(nm.railRouteLayer.hasLayer(farBusPoly), false);
    assert.equal(nm.routeLayer.hasLayer(l1MataroRoutes), false);

    // Specific operator filter ('op:girona') shows far bus even at zoom 10 and outside bounds
    nm.setLineFilter('op:girona');
    assert.equal(nm.railRouteLayer.hasLayer(farBusPoly), true, 'op:girona shows G1 below zoom 11 and outside viewport');
    assert.equal(nm.railRouteLayer.hasLayer(inViewBusPoly), false);

    // Specific rail/catalog line filter ('girona:G1') also overrides zoom-11 & bounds clipping
    nm.setLineFilter('girona:G1');
    assert.equal(nm.railRouteLayer.hasLayer(farBusPoly), true, 'girona:G1 shows G1 below zoom 11 and outside viewport');

    // Pan viewport to Girona at zoom 11 under 'all' -> G1 becomes visible, C10 is clipped
    nm.setLineFilter('all');
    nm.map.setZoomForTest(11);
    nm.map.setBoundsForTest(41.94, 2.78, 42.02, 2.86);
    nm.renderRailRoutes();
    assert.equal(nm.railRouteLayer.hasLayer(farBusPoly), true, 'G1 visible when viewport pans to Girona at zoom 11');
    assert.equal(nm.railRouteLayer.hasLayer(inViewBusPoly), false, 'C10 clipped when viewport is over Girona');

    nm.destroy();
    ok('renderRailRoutes and setAllBusRoutesShown enforce zoom-11 gating, padded bounds clipping, and filter overrides');
  }

  // 4. TransitApp.readNetworkMapFilter & saveNetworkMapFilter: unified persistence & legacy migration
  {
    const app = Object.create(TransitApp.prototype);

    // Clean state -> 'all'
    cookies.clear();
    localStorageMock.clear();
    assert.equal(app.readNetworkMapFilter(), 'all', 'clean state defaults to all');

    // Legacy localStorage('arribo_network_trains') === 'off' migrates to 'mode:bus'
    localStorageMock.setItem('arribo_network_trains', 'off');
    assert.equal(app.readNetworkMapFilter(), 'mode:bus', 'legacy arribo_network_trains=off migrates to mode:bus');

    // Legacy v1 cookie with onlyLines[0] migrates cleanly to single line filter
    TransitCookies.setJSON('arribo_netmap_filter', { hm: [], ho: [], ol: ['mataro:L1'] });
    assert.equal(app.readNetworkMapFilter(), '1', 'legacy Mataró onlyLines migrates to Mataró line ID');
    TransitCookies.setJSON('arribo_netmap_filter', { hm: [], ho: [], ol: ['renfe_rodalies:R1'] });
    assert.equal(app.readNetworkMapFilter(), 'renfe_rodalies:R1', 'legacy rail onlyLines preserves lineRef');

    // Legacy v1 cookie hiding 3 modes migrates to the single remaining mode
    TransitCookies.setJSON('arribo_netmap_filter', { hm: ['rail', 'metro', 'tram'], ho: [], ol: [] });
    assert.equal(app.readNetworkMapFilter(), 'mode:bus', 'legacy hiddenModes leaving one mode migrates to that mode');

    // Legacy v1 cookie with ambiguous/multi-op exclusions safely falls back to 'all'
    TransitCookies.setJSON('arribo_netmap_filter', { hm: [], ho: ['fgc'], ol: [] });
    assert.equal(app.readNetworkMapFilter(), 'all', 'ambiguous legacy cookie falls back to all');

    // Corrupt/throwing localStorage is handled safely
    cookies.clear();
    localStorageMock.throwOnRead = true;
    assert.equal(app.readNetworkMapFilter(), 'all', 'throwing localStorage falls back to all');
    localStorageMock.throwOnRead = false;

    // saveNetworkMapFilter persists unified v2 cookie and round-trips accurately
    app.saveNetworkMapFilter('op:tmb');
    const savedJson = TransitCookies.getJSON('arribo_netmap_filter', null);
    assert.deepEqual(savedJson, { v: 2, f: 'op:tmb' }, 'unified v2 cookie written');
    assert.equal(app.readNetworkMapFilter(), 'op:tmb', 'round-trip read restores op:tmb');

    // Resetting to 'all' clears both arribo_netmap_filter cookie and legacy arribo_network_trains key
    localStorageMock.setItem('arribo_network_trains', 'off');
    app.saveNetworkMapFilter('all');
    assert.equal(TransitCookies.getJSON('arribo_netmap_filter', null), null, 'all filter removes arribo_netmap_filter cookie');
    assert.equal(localStorageMock.getItem('arribo_network_trains'), null, 'all filter removes legacy arribo_network_trains key');

    ok('readNetworkMapFilter and saveNetworkMapFilter handle v2 persistence, legacy migration, and cleanup');
  }

  // 5. TransitApp.renderNetworkTrainToggle: bus-route toggle & accessible help tooltip
  {
    cookies.clear();
    localStorageMock.clear();

    const nm = buildPopulatedNetworkMap(NetworkMap);
    const app = Object.create(TransitApp.prototype);
    app.networkMap = nm;

    const busBtn = domElements.get('network-map-bus-routes-toggle');
    const helpBtn = domElements.get('network-map-bus-routes-help');
    const helpTooltip = domElements.get('network-map-bus-routes-tooltip');

    app.renderNetworkTrainToggle();
    assert.equal(busBtn.getAttribute('aria-pressed'), 'false');
    assert.equal(busBtn.classList.contains('active'), false);
    assert.equal(helpBtn.getAttribute('aria-label'), 'netMap.busRoutesHelp');
    assert.equal(helpBtn.hasAttribute('data-tooltip'), false, 'removes legacy data-tooltip attribute');
    assert.equal(helpTooltip.textContent, 'netMap.busRoutesHelp', 'syncs DOM tooltip text');
    assert.equal(helpTooltip.hidden, true, 'DOM tooltip starts hidden');

    helpBtn.dispatchEvent('mouseenter');
    assert.equal(helpTooltip.hidden, false, 'mouseenter on help button opens tooltip');
    assert.equal(TransitUtils.OverlayCoordinator.hasOpen(), true, 'open tooltip registers with OverlayCoordinator');

    app.renderNetworkTrainToggle();
    assert.equal(helpTooltip.hidden, false, 'refresh does not hide an open tooltip');
    assert.equal(helpBtn.dataset.bound, '1', 'help tooltip listeners are bound once');

    helpBtn.dispatchEvent('mouseleave', { relatedTarget: helpTooltip });
    helpTooltip.dispatchEvent('mouseenter');
    assert.equal(helpTooltip.hidden, false, 'moving pointer onto tooltip keeps it visible');

    helpTooltip.dispatchEvent('mouseleave', { relatedTarget: documentMock.body });
    assert.equal(helpTooltip.hidden, true, 'leaving both button and tooltip closes it');
    assert.equal(TransitUtils.OverlayCoordinator.hasOpen(), false, 'closed tooltip clears OverlayCoordinator state');

    helpBtn.focus();
    helpBtn.dispatchEvent('focus');
    assert.equal(helpTooltip.hidden, false, 'focus opens tooltip');
    assert.equal(documentMock.activeElement, helpBtn);

    const escEv = documentMock.dispatchKeydown({ key: 'Escape' });
    assert.equal(escEv.defaultPrevented, true, 'Escape calls preventDefault while tooltip is open');
    assert.equal(helpTooltip.hidden, true, 'Escape hides tooltip');
    assert.equal(documentMock.activeElement, helpBtn, 'Escape keeps keyboard focus on help button');

    documentMock.body.focus();
    helpBtn.dispatchEvent('mouseenter');
    assert.equal(helpTooltip.hidden, false, 'mouseenter opens tooltip');
    const escHoverEv = documentMock.dispatchKeydown({ key: 'Escape' });
    assert.equal(escHoverEv.defaultPrevented, true, 'Escape prevents default when hovered');
    assert.equal(helpTooltip.hidden, true, 'Escape hides hovered tooltip');
    helpBtn.dispatchEvent('mouseenter');
    assert.equal(helpTooltip.hidden, true, 'hover reopen is suppressed until pointer leaves button');
    helpBtn.dispatchEvent('mouseleave', { relatedTarget: documentMock.body });
    helpBtn.dispatchEvent('mouseenter');
    assert.equal(helpTooltip.hidden, false, 'hover reopens tooltip after pointer leaves and re-enters');
    helpBtn.dispatchEvent('mouseleave', { relatedTarget: documentMock.body });
    assert.equal(helpTooltip.hidden, true);

    const btnClickEv = helpBtn.dispatchClick();
    assert.equal(btnClickEv.propagationStopped, true, 'help button click stops propagation');
    assert.equal(helpTooltip.hidden, false, 'click opens tooltip');
    documentMock.dispatchClick({ target: documentMock.body });
    assert.equal(helpTooltip.hidden, true, 'outside click closes tooltip');

    helpBtn.dispatchEvent('focus');
    assert.equal(helpTooltip.hidden, false);
    helpBtn.dispatchEvent('blur', { relatedTarget: documentMock.body });
    assert.equal(helpTooltip.hidden, true, 'blur closes tooltip');

    helpBtn.dispatchEvent('focus');
    assert.equal(helpTooltip.hidden, false);
    TransitUtils.OverlayCoordinator.dismissAll('other-overlay');
    assert.equal(helpTooltip.hidden, true, 'OverlayCoordinator.dismissAll hides open tooltip');

    busBtn.dispatchClick();
    assert.equal(nm.allBusRoutesShown, true);
    assert.equal(busBtn.getAttribute('aria-pressed'), 'true');
    assert.equal(busBtn.classList.contains('active'), true);

    nm.destroy();
    ok('renderNetworkTrainToggle syncs bus-route toggle and accessible help tooltip');
  }

  console.log('🎉 ALL NETWORK MAP FILTER TESTS PASSED!');
}

runTests();
