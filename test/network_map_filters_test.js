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

  // 2. setUserFilter (hiddenModes, hiddenOps, onlyLines)
  {
    const nm = buildPopulatedNetworkMap(NetworkMap);
    const l1Bus = nm.busMarkersMap.get('L1|2680').marker;
    const l2Bus = nm.busMarkersMap.get('L2|2681').marker;
    const r1Route = nm.railRoutes.find(r => r.agencyId === 'renfe_rodalies' && r.code === 'R1').polyline;
    const tmbRoute = nm.railRoutes.find(r => r.agencyId === 'tmb' && r.code === 'L1').polyline;
    const movRoute = nm.railRoutes.find(r => r.agencyId === 'moventis' && r.code === 'C10').polyline;

    // setUserFilter with hiddenModes: ['rail'] hides rail mode while preserving metro and bus
    nm.setUserFilter({ hiddenModes: ['rail'], hiddenOps: [], onlyLines: [] });
    assert.equal(nm.userFilter.hiddenModes.has('rail'), true);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), false);
    assert.equal(nm.isRailLineVisible('tmb', 'L1', 'metro'), true);
    assert.equal(nm.isRailLineVisible('moventis', 'C10', 'bus'), true);
    assert.equal(nm.railRouteLayer.hasLayer(r1Route), false, 'R1 polyline hidden when rail hidden');
    assert.equal(nm.railRouteLayer.hasLayer(tmbRoute), true, 'TMB metro polyline stays visible when rail hidden');
    assert.equal(nm.railRouteLayer.hasLayer(movRoute), true, 'in-view Moventis bus polyline stays visible when rail hidden');
    assert.equal(nm.trainMarkers.has('TR_R1'), false);
    assert.equal(nm.trainMarkers.has('TR_M1'), true);

    // setUserFilter with hiddenModes: [] restores rail mode
    nm.setUserFilter({ hiddenModes: [], hiddenOps: [], onlyLines: [] });
    assert.equal(nm.userFilter.hiddenModes.has('rail'), false);
    assert.equal(nm.railRouteLayer.hasLayer(r1Route), true);
    assert.equal(nm.trainMarkers.has('TR_R1'), true);

    // setUserFilter with hiddenModes: ['bus'] detaches Mataró & regional buses
    nm.setUserFilter({ hiddenModes: ['bus'], hiddenOps: [], onlyLines: [] });
    assert.equal(nm.isLineVisible('L1'), false);
    assert.equal(nm.busLayer.hasLayer(l1Bus), false);
    assert.equal(nm.busLayer.hasLayer(l2Bus), false);
    assert.equal(nm.isRailLineVisible('moventis', 'C10', 'bus'), false);
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), true);

    // setUserFilter with hiddenOps: ['mataro', 'fgc'] and hiddenModes: ['rail']
    nm.setUserFilter({ hiddenModes: ['rail'], hiddenOps: ['mataro', 'fgc'], onlyLines: [] });
    assert.equal(nm.isLineVisible('L1'), false, 'mataro hidden via hiddenOps');
    assert.equal(nm.isRailLineVisible('fgc', 'S1', 'rail'), false);
    assert.equal(nm.isRailLineVisible('moventis', 'C10', 'bus'), true);

    // setUserFilter with onlyLines isolating one Mataró line + one rail line
    nm.setUserFilter({ hiddenModes: [], hiddenOps: [], onlyLines: ['mataro:L1', 'renfe_rodalies:R1'] });
    assert.equal(nm.isLineVisible('L1'), true);
    assert.equal(nm.isLineVisible('L2'), false);
    assert.equal(nm.busLayer.hasLayer(l1Bus), true, 'onlyLines keeps L1 bus attached');
    assert.equal(nm.busLayer.hasLayer(l2Bus), false, 'onlyLines detaches L2 bus');
    assert.equal(nm.isRailLineVisible('renfe_rodalies', 'R1', 'rail'), true);
    assert.equal(nm.isRailLineVisible('fgc', 'S1', 'rail'), false);
    assert.equal(nm.isRailLineVisible('moventis', 'C10', 'bus'), false);

    nm.destroy();
    ok('setUserFilter enforces multi-mode, operator, and onlyLines rules');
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

  // 4. TransitApp.readNetworkMapFilter & saveNetworkMapFilter: legacy migration, 30-line cap, empty cleanup
  {
    const app = Object.create(TransitApp.prototype);

    // Clean state -> empty sets
    cookies.clear();
    localStorageMock.clear();
    const emptyState = app.readNetworkMapFilter();
    assert.deepEqual(Array.from(emptyState.hiddenModes), []);
    assert.deepEqual(Array.from(emptyState.hiddenOps), []);
    assert.deepEqual(Array.from(emptyState.onlyLines), []);

    // Legacy localStorage('arribo_network_trains') === 'off' migrates to hiddenModes: {'rail'}
    localStorageMock.setItem('arribo_network_trains', 'off');
    const migrated = app.readNetworkMapFilter();
    assert.equal(migrated.hiddenModes.has('rail'), true, 'legacy arribo_network_trains=off migrates to hiddenModes rail');
    assert.equal(migrated.hiddenModes.size, 1);
    assert.equal(migrated.hiddenOps.size, 0);
    assert.equal(migrated.onlyLines.size, 0);

    // Explicit cookie with hm: [] takes precedence over legacy localStorage flag
    TransitCookies.setJSON('arribo_netmap_filter', { hm: [], ho: ['fgc'], ol: [] });
    const fromCookie = app.readNetworkMapFilter();
    assert.equal(fromCookie.hiddenModes.has('rail'), false, 'explicit cookie hm:[] does not trigger legacy migration');
    assert.deepEqual(Array.from(fromCookie.hiddenOps), ['fgc']);

    // Corrupt/throwing localStorage is handled safely
    cookies.clear();
    localStorageMock.throwOnRead = true;
    const safeFallback = app.readNetworkMapFilter();
    assert.equal(safeFallback.hiddenModes.size, 0, 'throwing localStorage falls back to empty hiddenModes');
    localStorageMock.throwOnRead = false;

    // saveNetworkMapFilter caps onlyLines at 30 entries
    const thirtyFiveLines = Array.from({ length: 35 }, (_, i) => `mataro:L${i + 1}`);
    app.saveNetworkMapFilter({
      hiddenModes: new Set(['tram']),
      hiddenOps: new Set(['fgc']),
      onlyLines: new Set(thirtyFiveLines)
    });
    const savedJson = TransitCookies.getJSON('arribo_netmap_filter', null);
    assert.ok(savedJson, 'filter cookie written');
    assert.deepEqual(Array.from(savedJson.hm), ['tram']);
    assert.deepEqual(Array.from(savedJson.ho), ['fgc']);
    assert.equal(savedJson.ol.length, 30, 'onlyLines capped at 30 entries');
    assert.equal(savedJson.ol[0], 'mataro:L1');
    assert.equal(savedJson.ol[29], 'mataro:L30');

    // Round-trip readNetworkMapFilter restores persisted cookie accurately
    const restored = app.readNetworkMapFilter();
    assert.deepEqual(Array.from(restored.hiddenModes), ['tram']);
    assert.deepEqual(Array.from(restored.hiddenOps), ['fgc']);
    assert.equal(restored.onlyLines.size, 30);

    // Empty filter state clears both arribo_netmap_filter cookie and legacy arribo_network_trains key
    localStorageMock.setItem('arribo_network_trains', 'off');
    app.saveNetworkMapFilter({
      hiddenModes: new Set(),
      hiddenOps: new Set(),
      onlyLines: new Set()
    });
    assert.equal(TransitCookies.getJSON('arribo_netmap_filter', null), null, 'empty filter removes arribo_netmap_filter cookie');
    assert.equal(localStorageMock.getItem('arribo_network_trains'), null, 'empty filter removes legacy arribo_network_trains key');

    ok('readNetworkMapFilter and saveNetworkMapFilter handle legacy migration, 30-line cap, round-trip, and empty cleanup');
  }

  // 5. TransitApp.renderNetworkTrainToggle & renderNetworkMapFilter UI state synchronization
  {
    cookies.clear();
    localStorageMock.clear();
    localStorageMock.setItem('arribo_network_trains', 'off');

    const nm = buildPopulatedNetworkMap(NetworkMap);
    const app = Object.create(TransitApp.prototype);
    app.networkMap = nm;
    app.networkMapUserFilter = null;
    app.renderNetworkMapFilterBody = () => {};

    const busBtn = domElements.get('network-map-bus-routes-toggle');
    const helpBtn = domElements.get('network-map-bus-routes-help');
    const helpTooltip = domElements.get('network-map-bus-routes-tooltip');
    const filterBtn = domElements.get('network-map-filter-btn');
    const countEl = domElements.get('network-map-filter-count');
    const resetBtn = domElements.get('network-map-filter-reset');

    app.renderNetworkTrainToggle();
    assert.equal(app.networkMapUserFilter.hiddenModes.has('rail'), true, 'initializes networkMapUserFilter via readNetworkMapFilter');
    assert.equal(filterBtn.classList.contains('active'), true, 'filter button active when 1 filter is set');
    assert.equal(countEl.textContent, '1');
    assert.equal(countEl.hidden, false);
    assert.equal(resetBtn.hidden, false);
    assert.equal(busBtn.getAttribute('aria-pressed'), 'false');
    assert.equal(busBtn.classList.contains('active'), false);
    assert.equal(helpBtn.getAttribute('aria-label'), 'netMap.busRoutesHelp');
    assert.equal(helpBtn.hasAttribute('data-tooltip'), false, 'removes legacy data-tooltip attribute');
    assert.equal(helpTooltip.textContent, 'netMap.busRoutesHelp', 'syncs DOM tooltip text');
    assert.equal(helpTooltip.hidden, true, 'DOM tooltip starts hidden');

    // Hover opens tooltip, moving pointer onto tooltip keeps it open, leaving both closes it
    helpBtn.dispatchEvent('mouseenter');
    assert.equal(helpTooltip.hidden, false, 'mouseenter on help button opens tooltip');
    assert.equal(TransitUtils.OverlayCoordinator.hasOpen(), true, 'open tooltip registers with OverlayCoordinator');

    // Repeated renderNetworkTrainToggle (e.g. 30s feed refresh) keeps open tooltip visible without rebinding
    app.renderNetworkTrainToggle();
    assert.equal(helpTooltip.hidden, false, 'refresh does not hide an open tooltip');
    assert.equal(helpBtn.dataset.bound, '1', 'help tooltip listeners are bound once');

    helpBtn.dispatchEvent('mouseleave', { relatedTarget: helpTooltip });
    helpTooltip.dispatchEvent('mouseenter');
    assert.equal(helpTooltip.hidden, false, 'moving pointer onto tooltip keeps it visible');

    helpTooltip.dispatchEvent('mouseleave', { relatedTarget: documentMock.body });
    assert.equal(helpTooltip.hidden, true, 'leaving both button and tooltip closes it');
    assert.equal(TransitUtils.OverlayCoordinator.hasOpen(), false, 'closed tooltip clears OverlayCoordinator state');

    // Focus opens tooltip; Escape dismisses it with defaultPrevented without blurring helpBtn
    helpBtn.focus();
    helpBtn.dispatchEvent('focus');
    assert.equal(helpTooltip.hidden, false, 'focus opens tooltip');
    assert.equal(documentMock.activeElement, helpBtn);

    const escEv = documentMock.dispatchKeydown({ key: 'Escape' });
    assert.equal(escEv.defaultPrevented, true, 'Escape calls preventDefault while tooltip is open');
    assert.equal(helpTooltip.hidden, true, 'Escape hides tooltip');
    assert.equal(documentMock.activeElement, helpBtn, 'Escape keeps keyboard focus on help button');

    // Hover reopen is suppressed after Escape while pointer remains on button until pointer leaves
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

    // Click opens tooltip; outside click closes it; blur closes it; OverlayCoordinator.dismissAll closes it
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

    // Clicking bus routes toggle flips allBusRoutesShown and updates button state
    busBtn.dispatchClick();
    assert.equal(nm.allBusRoutesShown, true);
    assert.equal(busBtn.getAttribute('aria-pressed'), 'true');
    assert.equal(busBtn.classList.contains('active'), true);

    // Clearing user filters hides badge & reset button
    app.networkMapUserFilter = { hiddenModes: new Set(), hiddenOps: new Set(), onlyLines: new Set() };
    app.renderNetworkMapFilter();
    assert.equal(filterBtn.classList.contains('active'), false);
    assert.equal(countEl.textContent, '0');
    assert.equal(countEl.hidden, true);
    assert.equal(resetBtn.hidden, true);

    nm.destroy();
    ok('renderNetworkTrainToggle and renderNetworkMapFilter sync badge counts, ARIA states, and bus-route toggle');
  }

  // 6. Unstubbed renderNetworkMapFilter modal lifecycle & renderNetworkMapFilterBody search, sorting, cap, and checkbox changes
  {
    const fresh = loadSandbox();
    const nm = buildPopulatedNetworkMap(fresh.NetworkMap);
    const app = Object.create(fresh.TransitApp.prototype);
    app.networkMap = nm;
    app.networkMapUserFilter = null;
    app.availableOperators = [
      { id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró' },
      { id: 'renfe_rodalies', name: 'Rodalies de Catalunya', shortName: 'Rodalies' },
      { id: 'fgc', name: 'FGC', shortName: 'FGC' }
    ];
    app.availableLines = [
      { id: '1', code: 'L1', name: 'Circular Mataró', agencyId: 'mataro', agency: 'Mataró Bus' },
      { id: '2', code: 'L2', name: 'Rocafonda', agencyId: 'mataro', agency: 'Mataró Bus' }
    ];
    // Include a duplicate of mataro:L1 to verify deduplication, plus 35 bus lines to verify 30-line cap
    const manyCatalogLines = [
      { id: 'dup1', lineRef: 'mataro:L1', code: 'L1', name: 'Duplicate L1', agencyId: 'mataro', agency: 'Mataró Bus' },
      { id: 'r1', lineRef: 'renfe_rodalies:R1', code: 'R1', name: 'Maresme Coast', agencyId: 'renfe_rodalies', agency: 'Rodalies' },
      { id: 's1', lineRef: 'fgc:S1', code: 'S1', name: 'Terrassa', agencyId: 'fgc', agency: 'FGC' },
      { id: 't1', lineRef: 'tram:T1', code: 'T1', name: 'Trambaix', agencyId: 'tram', agency: 'TRAM' }
    ];
    for (let i = 1; i <= 35; i++) {
      manyCatalogLines.push({
        id: `m${i}`,
        lineRef: `moventis:M${i}`,
        code: `M${i}`,
        name: `Moventis Line ${i}`,
        agencyId: 'moventis',
        agency: 'Moventis'
      });
    }
    app.catalogAllLines = manyCatalogLines;

    let badgeUpdates = 0;
    app.updateNetworkMapBadge = () => { badgeUpdates++; };

    const dom = fresh.domElements;
    const doc = fresh.documentMock;
    const btn = dom.get('network-map-filter-btn');
    const menu = dom.get('network-map-filter-menu');
    const backdrop = dom.get('network-map-filter-backdrop');
    const closeBtn = dom.get('network-map-filter-close');
    const resetBtn = dom.get('network-map-filter-reset');
    const searchInput = dom.get('network-map-filter-search');
    const modesEl = dom.get('network-map-filter-modes');
    const opsEl = dom.get('network-map-filter-ops');
    const linesEl = dom.get('network-map-filter-lines');
    const modesSec = dom.get('network-map-filter-modes-section');
    const opsSec = dom.get('network-map-filter-ops-section');
    const linesSec = dom.get('network-map-filter-lines-section');
    const emptyEl = dom.get('network-map-filter-empty');
    const countEl = dom.get('network-map-filter-count');

    // Initial closed state matches real HTML
    menu.hidden = true;
    backdrop.hidden = true;
    menu.addDescendant(searchInput);
    menu.addDescendant(closeBtn);
    menu.addDescendant(resetBtn);

    app.renderNetworkMapFilter();
    assert.equal(menu.hidden, true);
    assert.equal(backdrop.hidden, true);
    assert.equal(doc.body.classList.contains('network-map-filter-open'), false);
    assert.ok(modesEl.innerHTML.includes('data-filter-val="bus"'), 'initial render populates modes when empty');
    assert.ok(opsEl.innerHTML.includes('data-filter-val="moventis"'), 'operators include fallback agencies from lines');
    assert.equal(linesSec.hidden, true, 'lines section hidden when query is empty and onlyLines is empty');
    assert.equal(emptyEl.hidden, true, 'empty state hidden when modes/ops are visible');

    // Open menu via filter button
    btn.dispatchClick();
    assert.equal(menu.hidden, false, 'openMenu unhides menu');
    assert.equal(backdrop.hidden, false, 'openMenu unhides backdrop');
    assert.equal(doc.body.classList.contains('network-map-filter-open'), true, 'openMenu adds body lock class');
    assert.equal(btn.getAttribute('aria-expanded'), 'true');
    assert.equal(doc.activeElement, searchInput, 'openMenu focuses search input');

    // Inside-menu click does NOT close menu; backdrop click closes it
    menu.dispatchClick({ target: searchInput });
    assert.equal(menu.hidden, false, 'click inside menu keeps menu open');
    backdrop.dispatchClick();
    assert.equal(menu.hidden, true, 'backdrop click closes menu');
    assert.equal(backdrop.hidden, true, 'closeMenu hides backdrop');
    assert.equal(doc.body.classList.contains('network-map-filter-open'), false, 'closeMenu removes body lock class');
    assert.equal(btn.getAttribute('aria-expanded'), 'false');

    // Open again, close via close button
    btn.dispatchClick();
    assert.equal(menu.hidden, false);
    closeBtn.dispatchClick();
    assert.equal(menu.hidden, true, 'close button closes menu');
    assert.equal(backdrop.hidden, true);
    assert.equal(doc.body.classList.contains('network-map-filter-open'), false);

    // Open again, close via close button
    btn.dispatchClick();
    assert.equal(menu.hidden, false);
    closeBtn.dispatchClick();
    assert.equal(menu.hidden, true, 'close button closes menu');

    // Open again, non-Escape key does not close, Escape closes and returns focus to btn
    btn.dispatchClick();
    doc.dispatchKeydown({ key: 'Enter' });
    assert.equal(menu.hidden, false, 'non-Escape key leaves modal open');
    doc.dispatchKeydown({ key: 'Escape' });
    assert.equal(menu.hidden, true, 'Escape closes modal');
    assert.equal(backdrop.hidden, true);
    assert.equal(doc.body.classList.contains('network-map-filter-open'), false);
    assert.equal(doc.activeElement, btn, 'Escape returns focus to filter button');

    // Reopen and test search filtering: modes, operators, deduplicated lines, 30-line cap, empty state
    btn.dispatchClick();

    // Mode + operator search (debounced)
    searchInput.value = 'tram';
    searchInput.dispatchInput();
    fresh.flushTimers();
    assert.equal(modesSec.hidden, false);
    assert.ok(modesEl.innerHTML.includes('data-filter-val="tram"'));
    assert.ok(!modesEl.innerHTML.includes('data-filter-val="bus"'));
    assert.equal(opsSec.hidden, false);
    assert.ok(opsEl.innerHTML.includes('data-filter-val="tram"'));
    assert.equal(linesSec.hidden, false);
    assert.ok(linesEl.innerHTML.includes('data-filter-val="tram:T1"'));
    assert.equal(emptyEl.hidden, true);

    // Deduplicated line search: mataro:L1 appears only once despite being in availableLines & catalogAllLines
    searchInput.value = 'mataro:l1';
    searchInput.dispatchInput();
    fresh.flushTimers();
    const l1Matches = linesEl.innerHTML.match(/data-filter-val="mataro:L1"/g) || [];
    assert.equal(l1Matches.length, 1, 'duplicate mataro:L1 across availableLines and catalogAllLines is deduplicated');

    // 30-line cap and selected-first sorting
    app.networkMapUserFilter.onlyLines.add('moventis:M35');
    searchInput.value = 'moventis';
    searchInput.dispatchInput();
    fresh.flushTimers();
    const moventisVals = Array.from(linesEl.innerHTML.matchAll(/data-filter-val="([^"]+)"/g), m => m[1]);
    assert.equal(moventisVals.length, 30, 'visible lines capped at 30');
    assert.equal(moventisVals[0], 'moventis:M35', 'selected line sorted first ahead of M1..M29');
    assert.equal(moventisVals[1], 'moventis:M1', 'unselected lines sorted numerically by code');

    // Selected line remains visible even on an unmatched query, so emptyEl stays hidden
    searchInput.value = 'zzzz-unmatched-query';
    searchInput.dispatchInput();
    fresh.flushTimers();
    assert.equal(modesSec.hidden, true);
    assert.equal(opsSec.hidden, true);
    assert.equal(linesSec.hidden, false, 'selected onlyLines item stays visible during search');
    assert.equal(emptyEl.hidden, true, 'emptyEl stays hidden while lines section is visible');

    // Empty state visibility when nothing matches and no lines are pinned
    app.networkMapUserFilter.onlyLines.clear();
    searchInput.dispatchInput();
    fresh.flushTimers();
    assert.equal(modesSec.hidden, true);
    assert.equal(opsSec.hidden, true);
    assert.equal(linesSec.hidden, true);
    assert.equal(emptyEl.hidden, false, 'emptyEl shown when all three sections are hidden');

    // Change propagation for input[data-filter-kind] across mode, op, and line
    const makeCheckboxEvent = (kind, val, checked) => {
      const inputNode = {
        dataset: { filterKind: kind, filterVal: val },
        checked,
        closest(sel) { return sel === 'input[data-filter-kind]' ? inputNode : null; }
      };
      return { target: inputNode };
    };

    // Uncheck mode 'rail' -> added to hiddenModes; recheck -> removed
    modesEl.dispatchChange(makeCheckboxEvent('mode', 'rail', false));
    assert.equal(app.networkMapUserFilter.hiddenModes.has('rail'), true);
    assert.equal(nm.userFilter.hiddenModes.has('rail'), true, 'change propagates to networkMap.setUserFilter');
    assert.ok(fresh.TransitCookies.getJSON('arribo_netmap_filter', null).hm.includes('rail'), 'change persists cookie');
    assert.ok(badgeUpdates >= 1);

    modesEl.dispatchChange(makeCheckboxEvent('mode', 'rail', true));
    assert.equal(app.networkMapUserFilter.hiddenModes.has('rail'), false);

    // Uncheck op 'fgc' -> added to hiddenOps; check line 'renfe_rodalies:R1' -> added to onlyLines
    opsEl.dispatchChange(makeCheckboxEvent('op', 'fgc', false));
    assert.equal(app.networkMapUserFilter.hiddenOps.has('fgc'), true);

    linesEl.dispatchChange(makeCheckboxEvent('line', 'renfe_rodalies:R1', true));
    assert.equal(app.networkMapUserFilter.onlyLines.has('renfe_rodalies:R1'), true);
    assert.equal(countEl.textContent, '2', 'badge count reflects 1 hiddenOp + 1 onlyLine');
    assert.equal(resetBtn.hidden, false);

    // Uncheck line 'renfe_rodalies:R1' -> removed from onlyLines
    linesEl.dispatchChange(makeCheckboxEvent('line', 'renfe_rodalies:R1', false));
    assert.equal(app.networkMapUserFilter.onlyLines.has('renfe_rodalies:R1'), false);

    // Reset button clears all sets, clears search input, persists empty filter, and updates UI
    resetBtn.dispatchClick();
    assert.equal(app.networkMapUserFilter.hiddenModes.size, 0);
    assert.equal(app.networkMapUserFilter.hiddenOps.size, 0);
    assert.equal(app.networkMapUserFilter.onlyLines.size, 0);
    assert.equal(searchInput.value, '', 'reset clears search input');
    assert.equal(fresh.TransitCookies.getJSON('arribo_netmap_filter', null), null, 'reset clears persisted filter cookie');
    assert.equal(countEl.hidden, true);
    assert.equal(resetBtn.hidden, true);

    nm.destroy();
    ok('unstubbed renderNetworkMapFilter & renderNetworkMapFilterBody verify modal lifecycle, search, cap, sorting, and checkbox propagation');
  }

  // 7. Cached filter catalog index, zero per-keystroke localeCompare, debounce/cancellation, cache invalidation, and in-place checkbox updates
  {
    const fresh = loadSandbox();
    const nm = buildPopulatedNetworkMap(fresh.NetworkMap);
    const app = Object.create(fresh.TransitApp.prototype);
    app.networkMap = nm;
    app.networkMapUserFilter = null;
    app.updateNetworkMapBadge = () => {};
    app.renderLandingHeader = () => {};
    app.renderLandingFilterTabs = () => {};
    app.renderPickerFilterTabs = () => {};
    app.loadNetworkRailRoutes = () => {};

    app.availableOperators = [
      { id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró' },
      { id: 'moventis', name: 'Moventis', shortName: 'Moventis' },
      { id: 'fgc', name: 'FGC', shortName: 'FGC' }
    ];
    app.availableLines = [
      { id: '1', code: 'L1', name: 'Circular Mataró', agencyId: 'mataro', agency: 'Mataró Bus' },
      { id: '2', code: 'L2', name: 'Rocafonda', agencyId: 'mataro', agency: 'Mataró Bus' }
    ];
    const largeCatalog = [
      { id: 'dup1', lineRef: 'mataro:L1', code: 'L1', name: 'Duplicate L1', agencyId: 'mataro', agency: 'Mataró Bus' },
      { id: 'fgc1', lineRef: 'fgc:S1', code: 'S1', name: 'Terrassa', agencyId: 'fgc', agency: 'FGC' }
    ];
    for (let i = 1; i <= 250; i++) {
      largeCatalog.push({
        id: `m${i}`,
        lineRef: `moventis:M${i}`,
        code: `M${i}`,
        name: `Moventis Route ${i}`,
        agencyId: 'moventis',
        agency: 'Moventis'
      });
    }
    app.catalogAllLines = largeCatalog;

    const dom = fresh.domElements;
    const doc = fresh.documentMock;
    const btn = dom.get('network-map-filter-btn');
    const menu = dom.get('network-map-filter-menu');
    const backdrop = dom.get('network-map-filter-backdrop');
    const closeBtn = dom.get('network-map-filter-close');
    const resetBtn = dom.get('network-map-filter-reset');
    const searchInput = dom.get('network-map-filter-search');
    const modesEl = dom.get('network-map-filter-modes');
    const opsEl = dom.get('network-map-filter-ops');
    const linesEl = dom.get('network-map-filter-lines');
    const linesSec = dom.get('network-map-filter-lines-section');

    menu.hidden = true;
    backdrop.hidden = true;
    menu.addDescendant(searchInput);
    menu.addDescendant(closeBtn);
    menu.addDescendant(resetBtn);

    app.renderNetworkMapFilter();
    btn.dispatchClick();
    assert.equal(menu.hidden, false, 'modal opened');

    // 7a. Cached index reuse & zero localeCompare calls during search
    const firstCatalog = app.getNetworkMapFilterCatalog();
    assert.equal(app.getNetworkMapFilterCatalog(), firstCatalog, 'catalog index is cached across calls');

    let localeCompareCalls = 0;
    const origLocaleCompare = fresh.sandbox.String.prototype.localeCompare;
    fresh.sandbox.String.prototype.localeCompare = function trackedLocaleCompare(...args) {
      localeCompareCalls++;
      return origLocaleCompare.apply(this, args);
    };

    try {
      app.networkMapUserFilter.onlyLines.add('moventis:M200');
      app.networkMapUserFilter.onlyLines.add('moventis:M50');
      searchInput.value = 'm';
      searchInput.dispatchInput();
      assert.equal(fresh.pendingTimerCount(), 1, 'search input schedules a single debounce timer');
      const [scheduled] = Array.from(fresh.timers.values());
      assert.equal(scheduled.ms, 120, 'search input debounce delay is 120 ms');

      // Rapid typing coalesces into a single pending timer and does not rebuild yet
      const beforeDebounceSets = linesEl.innerHTMLSetCount;
      searchInput.value = 'mo';
      searchInput.dispatchInput();
      searchInput.value = 'moventis';
      searchInput.dispatchInput();
      assert.equal(fresh.pendingTimerCount(), 1, 'rapid keystrokes coalesce into one pending timer');
      assert.equal(linesEl.innerHTMLSetCount, beforeDebounceSets, 'body is not rebuilt before debounce fires');

      fresh.flushTimers();
      assert.equal(localeCompareCalls, 0, 'search performs zero localeCompare calls');
      const shownVals = Array.from(linesEl.innerHTML.matchAll(/data-filter-val="([^"]+)"/g), m => m[1]);
      assert.equal(shownVals.length, 30, 'cached search caps output at 30 lines');
      assert.equal(shownVals[0], 'moventis:M50', 'selected lines sorted numerically first (M50 before M200)');
      assert.equal(shownVals[1], 'moventis:M200', 'second selected line follows in numeric order');
      assert.equal(shownVals[2], 'moventis:M1', 'unselected matches follow in numeric collator order');
      assert.equal(shownVals[29], 'moventis:M28', '30th visible line is M28');
    } finally {
      fresh.sandbox.String.prototype.localeCompare = origLocaleCompare;
    }

    // 7b. Timer cancellation on reset and modal close
    searchInput.value = 'fgc';
    searchInput.dispatchInput();
    assert.equal(fresh.pendingTimerCount(), 1, 'pending timer scheduled before reset');
    resetBtn.dispatchClick();
    assert.equal(fresh.pendingTimerCount(), 0, 'reset cancels pending search timer');
    assert.equal(searchInput.value, '', 'reset clears search input');
    assert.equal(fresh.flushTimers(), 0, 'no stale timer fires after reset');

    searchInput.value = 'mataro';
    searchInput.dispatchInput();
    assert.equal(fresh.pendingTimerCount(), 1, 'pending timer scheduled before close');
    closeBtn.dispatchClick();
    assert.equal(menu.hidden, true, 'close button hides modal');
    assert.equal(fresh.pendingTimerCount(), 0, 'closing modal cancels pending search timer');
    assert.equal(fresh.flushTimers(), 0, 'no stale timer fires after close');

    // 7c. Cache invalidation on applyCatalog() and reference changes, plus live re-render while open
    btn.dispatchClick();
    searchInput.value = 'sagales';
    searchInput.dispatchInput();
    fresh.flushTimers();
    assert.equal(opsEl.innerHTML.includes('data-filter-val="sagales"'), false, 'new operator not present before catalog update');

    app.availableOperators = [
      ...app.availableOperators,
      { id: 'sagales', name: 'Sagalés', shortName: 'Sagalés' }
    ];
    app.catalogAllLines = [
      ...app.catalogAllLines,
      { id: 'sag1', lineRef: 'sagales:E1', code: 'E1', name: 'Sagalés Exprés', agencyId: 'sagales', agency: 'Sagalés' }
    ];
    app.applyCatalog();
    const updatedCatalog = app.getNetworkMapFilterCatalog();
    assert.notEqual(updatedCatalog, firstCatalog, 'applyCatalog invalidates cached index');
    assert.ok(updatedCatalog.version > firstCatalog.version, 'catalog version increments on rebuild');
    assert.equal(opsEl.innerHTML.includes('data-filter-val="sagales"'), true, 'open modal re-renders with new operator after applyCatalog');
    assert.equal(linesEl.innerHTML.includes('data-filter-val="sagales:E1"'), true, 'open modal re-renders with new line after applyCatalog');

    // Reference change without calling applyCatalog() also invalidates cache automatically
    app.catalogAllLines = [...app.catalogAllLines];
    const refUpdatedCatalog = app.getNetworkMapFilterCatalog();
    assert.notEqual(refUpdatedCatalog, updatedCatalog, 'changing catalogAllLines reference invalidates cache');

    // 7d. In-place checkbox updates keep DOM nodes & focus intact across clicks and background refreshes
    searchInput.value = 'm';
    searchInput.dispatchInput();
    fresh.flushTimers();

    const modeInputs = modesEl.querySelectorAll('input[data-filter-kind="mode"]');
    const opInputs = opsEl.querySelectorAll('input[data-filter-kind="op"]');
    const lineInputs = linesEl.querySelectorAll('input[data-filter-kind="line"]');
    const metroInput = modeInputs.find(i => i.dataset.filterVal === 'metro');
    const metroChip = metroInput.closest('.network-map-filter-chip');
    const movOpInput = opInputs.find(i => i.dataset.filterVal === 'moventis');
    const m1Input = lineInputs.find(i => i.dataset.filterVal === 'moventis:M1');
    const m2Input = lineInputs.find(i => i.dataset.filterVal === 'moventis:M2');
    assert.ok(metroInput && metroChip && movOpInput && m1Input && m2Input, 'parsed checkbox nodes exist');

    const modesSetsBefore = modesEl.innerHTMLSetCount;
    const opsSetsBefore = opsEl.innerHTMLSetCount;
    const linesSetsBefore = linesEl.innerHTMLSetCount;

    // Focus and toggle mode checkbox in place
    metroInput.focus();
    metroInput.checked = false;
    modesEl.dispatchChange({ target: metroInput });
    assert.equal(modesEl.innerHTMLSetCount, modesSetsBefore, 'mode click does not rewrite modesEl innerHTML');
    assert.equal(opsEl.innerHTMLSetCount, opsSetsBefore, 'mode click does not rewrite opsEl innerHTML');
    assert.equal(linesEl.innerHTMLSetCount, linesSetsBefore, 'mode click does not rewrite linesEl innerHTML');
    assert.equal(metroChip.classList.contains('is-checked'), false, 'mode chip .is-checked synced in place');
    assert.equal(doc.activeElement, metroInput, 'keyboard focus stays on mode checkbox');
    assert.equal(modesEl.querySelectorAll('input[data-filter-kind="mode"]').find(i => i.dataset.filterVal === 'metro'), metroInput, 'DOM node identity preserved');

    // Focus and toggle operator checkbox in place
    movOpInput.focus();
    movOpInput.checked = false;
    opsEl.dispatchChange({ target: movOpInput });
    assert.equal(opsEl.innerHTMLSetCount, opsSetsBefore, 'op click does not rewrite opsEl innerHTML');
    assert.equal(movOpInput.checked, false, 'op checkbox stays unchecked');
    assert.equal(doc.activeElement, movOpInput, 'keyboard focus stays on op checkbox');

    // Focus and check two line checkboxes in place
    m1Input.focus();
    m1Input.checked = true;
    linesEl.dispatchChange({ target: m1Input });
    assert.equal(linesEl.innerHTMLSetCount, linesSetsBefore, 'line click does not rewrite linesEl innerHTML');
    assert.equal(doc.activeElement, m1Input, 'keyboard focus stays on line checkbox');

    m2Input.checked = true;
    linesEl.dispatchChange({ target: m2Input });
    assert.equal(linesEl.innerHTMLSetCount, linesSetsBefore, 'second line click does not rewrite linesEl innerHTML');

    // Background renderNetworkMapFilter() while modal is open syncs in place without wiping DOM or focus
    app.renderNetworkMapFilter();
    assert.equal(modesEl.innerHTMLSetCount, modesSetsBefore, 'background refresh does not rewrite modesEl');
    assert.equal(opsEl.innerHTMLSetCount, opsSetsBefore, 'background refresh does not rewrite opsEl');
    assert.equal(linesEl.innerHTMLSetCount, linesSetsBefore, 'background refresh does not rewrite linesEl');
    assert.equal(doc.activeElement, m1Input, 'background refresh preserves keyboard focus');

    // Edge case: when search is empty, unchecking a selected line removes its row and hides linesSec when empty
    searchInput.value = '';
    searchInput.dispatchInput();
    fresh.flushTimers();
    assert.equal(linesSec.hidden, false, 'lines section visible with 2 selected lines when search is empty');
    const emptySearchLines = linesEl.querySelectorAll('input[data-filter-kind="line"]');
    assert.equal(emptySearchLines.length, 2, 'two selected line rows rendered');
    const emptyM1 = emptySearchLines.find(i => i.dataset.filterVal === 'moventis:M1');
    const emptyM2 = emptySearchLines.find(i => i.dataset.filterVal === 'moventis:M2');
    const linesSetsEmpty = linesEl.innerHTMLSetCount;

    emptyM1.focus();
    emptyM1.checked = false;
    linesEl.dispatchChange({ target: emptyM1 });
    assert.equal(linesEl.innerHTMLSetCount, linesSetsEmpty, 'unchecking selected line with empty search removes row in place without innerHTML rewrite');
    assert.equal(linesEl.querySelectorAll('input[data-filter-kind="line"]').length, 1, 'unchecked line row removed from linesEl');
    assert.equal(linesEl.querySelectorAll('input[data-filter-kind="line"]')[0], emptyM2, 'remaining selected line node kept intact');
    assert.equal(linesSec.hidden, false, 'linesSec remains visible while one selected line remains');
    assert.equal(doc.activeElement, emptyM2, 'unchecking focused first line moves focus to next remaining line checkbox');

    emptyM2.checked = false;
    linesEl.dispatchChange({ target: emptyM2 });
    assert.equal(app.networkMapUserFilter.onlyLines.size, 0, 'onlyLines is now empty');
    assert.equal(linesSec.hidden, true, 'linesSec hidden when last selected line is unchecked under empty search');
    assert.equal(doc.activeElement, searchInput, 'unchecking last focused line moves focus to #network-map-filter-search');

    // Unchecking the last of two selected lines moves focus to the previous remaining line checkbox
    app.networkMapUserFilter.onlyLines.add('moventis:M1');
    app.networkMapUserFilter.onlyLines.add('moventis:M2');
    app.renderNetworkMapFilterBody();
    const twoLines = linesEl.querySelectorAll('input[data-filter-kind="line"]');
    const prevLine = twoLines.find(i => i.dataset.filterVal === 'moventis:M1');
    const lastLine = twoLines.find(i => i.dataset.filterVal === 'moventis:M2');
    lastLine.focus();
    lastLine.checked = false;
    linesEl.dispatchChange({ target: lastLine });
    assert.equal(doc.activeElement, prevLine, 'unchecking focused last line moves focus to previous remaining line checkbox');

    // Programmatic sync when focus is outside #network-map-filter-lines does not steal focus
    closeBtn.focus();
    app.networkMapUserFilter.onlyLines.clear();
    app.syncNetworkMapFilterCheckboxes();
    assert.equal(doc.activeElement, closeBtn, 'programmatic line removal does not steal focus from outside control');

    nm.destroy();
    ok('cached filter catalog, debounce/cancellation, cache invalidation, and in-place checkbox updates verified');
  }

  // 8. HTML contract & behavioral tests for #network-map-filter-ops-toggle-all (full and search-filtered lists)
  {
    const indexHtml = fl.read('public/index.html');
    const opsSecIdx = indexHtml.indexOf('id="network-map-filter-ops-section"');
    const toggleBtnMatch = /<button\b[^>]*id="network-map-filter-ops-toggle-all"[^>]*>/.exec(indexHtml);
    assert.ok(opsSecIdx >= 0, 'public/index.html renders #network-map-filter-ops-section');
    assert.ok(toggleBtnMatch, 'public/index.html renders <button id="network-map-filter-ops-toggle-all">');
    assert.ok(toggleBtnMatch.index > opsSecIdx, 'public/index.html places #network-map-filter-ops-toggle-all inside #network-map-filter-ops-section');

    const fresh = loadSandbox();
    const nm = buildPopulatedNetworkMap(fresh.NetworkMap);
    const app = Object.create(fresh.TransitApp.prototype);
    app.networkMap = nm;
    app.networkMapUserFilter = null;
    let badgeUpdates = 0;
    app.updateNetworkMapBadge = () => { badgeUpdates++; };
    app.renderLandingHeader = () => {};
    app.renderLandingFilterTabs = () => {};
    app.renderPickerFilterTabs = () => {};
    app.loadNetworkRailRoutes = () => {};

    let saveCalls = 0;
    const origSave = app.saveNetworkMapFilter.bind(app);
    app.saveNetworkMapFilter = (st) => {
      saveCalls++;
      return origSave(st);
    };
    let setUserFilterCalls = 0;
    const origSetUserFilter = nm.setUserFilter.bind(nm);
    nm.setUserFilter = (st) => {
      setUserFilterCalls++;
      return origSetUserFilter(st);
    };

    app.availableOperators = [
      { id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró' },
      { id: 'moventis', name: 'Moventis', shortName: 'Moventis' },
      { id: 'fgc', name: 'FGC', shortName: 'FGC' },
      { id: 'renfe_rodalies', name: 'Rodalies', shortName: 'Rodalies' }
    ];
    app.availableLines = [
      { id: '1', code: 'L1', name: 'Circular Mataró', agencyId: 'mataro', agency: 'Mataró Bus' }
    ];
    app.catalogAllLines = [
      { id: 'mov1', lineRef: 'moventis:C10', code: 'C10', name: 'Mataró - Barcelona', agencyId: 'moventis', agency: 'Moventis' },
      { id: 'fgc1', lineRef: 'fgc:S1', code: 'S1', name: 'Terrassa', agencyId: 'fgc', agency: 'FGC' },
      { id: 'r1', lineRef: 'renfe_rodalies:R1', code: 'R1', name: 'Maresme', agencyId: 'renfe_rodalies', agency: 'Rodalies' }
    ];

    const dom = fresh.domElements;
    const btn = dom.get('network-map-filter-btn');
    const menu = dom.get('network-map-filter-menu');
    const backdrop = dom.get('network-map-filter-backdrop');
    const searchInput = dom.get('network-map-filter-search');
    const opsEl = dom.get('network-map-filter-ops');
    const opsToggleAllBtn = dom.get('network-map-filter-ops-toggle-all');
    const countEl = dom.get('network-map-filter-count');
    const resetBtn = dom.get('network-map-filter-reset');

    menu.hidden = true;
    backdrop.hidden = true;
    menu.addDescendant(searchInput);
    menu.addDescendant(opsToggleAllBtn);

    // 8a. Fallback Catalan labels without ArriboI18n on initial render (all selected -> deselect)
    app.renderNetworkMapFilter();
    btn.dispatchClick();
    assert.equal(opsToggleAllBtn.dataset.action, 'deselect', 'all operators selected sets dataset.action=deselect');
    assert.equal(opsToggleAllBtn.textContent, 'Desseleccionar-ho tot', 'fallback deselect-all label applied without ArriboI18n');

    // Click to deselect all operators (full list)
    const opsSetsBeforeToggle = opsEl.innerHTMLSetCount;
    opsToggleAllBtn.dispatchClick();
    assert.equal(app.networkMapUserFilter.hiddenOps.size, 4, 'deselect-all hides all 4 operators');
    for (const id of ['mataro', 'moventis', 'fgc', 'renfe_rodalies']) {
      assert.equal(app.networkMapUserFilter.hiddenOps.has(id), true, `hiddenOps contains ${id}`);
      assert.equal(nm.userFilter.hiddenOps.has(id), true, `networkMap.setUserFilter synced ${id}`);
    }
    assert.equal(saveCalls, 1, 'deselect-all calls saveNetworkMapFilter');
    assert.equal(setUserFilterCalls, 1, 'deselect-all calls networkMap.setUserFilter');
    assert.ok(badgeUpdates >= 1, 'deselect-all updates network map badge');
    assert.deepEqual(
      fresh.TransitCookies.getJSON('arribo_netmap_filter', null).ho.slice().sort(),
      ['fgc', 'mataro', 'moventis', 'renfe_rodalies'],
      'deselect-all persists all hidden operators in cookie'
    );
    assert.equal(opsEl.innerHTMLSetCount, opsSetsBeforeToggle, 'toggle-all syncs operator checkboxes in place');
    const opsAfterDeselect = opsEl.querySelectorAll('input[data-filter-kind="op"]');
    assert.equal(opsAfterDeselect.length, 4);
    assert.ok(opsAfterDeselect.every(i => i.checked === false), 'all operator checkboxes unchecked after deselect-all');
    assert.equal(opsToggleAllBtn.dataset.action, 'select', 'action flips to select after deselect-all');
    assert.equal(opsToggleAllBtn.textContent, 'Seleccionar-ho tot', 'fallback select-all label applied after deselect-all');
    assert.equal(countEl.textContent, '4', 'filter badge count reflects 4 hidden operators');
    assert.equal(resetBtn.hidden, false, 'reset button visible when operators are hidden');

    // Click again to restore all operators (full list)
    opsToggleAllBtn.dispatchClick();
    assert.equal(app.networkMapUserFilter.hiddenOps.size, 0, 'select-all restores all operators');
    assert.equal(nm.userFilter.hiddenOps.size, 0, 'networkMap.setUserFilter cleared hiddenOps');
    assert.equal(saveCalls, 2, 'select-all calls saveNetworkMapFilter');
    assert.equal(setUserFilterCalls, 2, 'select-all calls networkMap.setUserFilter');
    assert.equal(fresh.TransitCookies.getJSON('arribo_netmap_filter', null), null, 'select-all clears filter cookie when empty');
    assert.ok(opsEl.querySelectorAll('input[data-filter-kind="op"]').every(i => i.checked === true), 'all operator checkboxes checked after select-all');
    assert.equal(opsToggleAllBtn.dataset.action, 'deselect', 'action flips back to deselect');
    assert.equal(opsToggleAllBtn.textContent, 'Desseleccionar-ho tot');
    assert.equal(countEl.hidden, true);
    assert.equal(resetBtn.hidden, true);

    // 8b. Localized labels via window.ArriboI18n and partial selection state
    fresh.sandbox.ArriboI18n = {
      lang: 'en',
      t(key) {
        if (key === 'netMap.deselectAll') return 'Deselect all';
        if (key === 'netMap.selectAll') return 'Select all';
        return key;
      }
    };
    const fgcInput = opsEl.querySelectorAll('input[data-filter-kind="op"]').find(i => i.dataset.filterVal === 'fgc');
    fgcInput.checked = false;
    opsEl.dispatchChange({ target: fgcInput });
    assert.equal(app.networkMapUserFilter.hiddenOps.has('fgc'), true);
    assert.equal(opsToggleAllBtn.dataset.action, 'select', 'partial selection switches toggle-all to select');
    assert.equal(opsToggleAllBtn.textContent, 'Select all', 'localized select-all text rendered via ArriboI18n');

    opsToggleAllBtn.dispatchClick();
    assert.equal(app.networkMapUserFilter.hiddenOps.size, 0, 'clicking select-all on partial selection restores missing operator');
    assert.equal(opsToggleAllBtn.dataset.action, 'deselect');
    assert.equal(opsToggleAllBtn.textContent, 'Deselect all', 'localized deselect-all text rendered via ArriboI18n');

    // 8c. Search-filtered operator list mutates only matched operators and preserves unmatched state
    // Hide 'fgc' (unmatched by query 'm') while leaving 'renfe_rodalies' (also unmatched) visible
    app.networkMapUserFilter.hiddenOps.add('fgc');
    searchInput.value = 'm';
    searchInput.dispatchInput();
    fresh.flushTimers();
    const matchedInputs = opsEl.querySelectorAll('input[data-filter-kind="op"]');
    assert.deepEqual(
      matchedInputs.map(i => i.dataset.filterVal).sort(),
      ['mataro', 'moventis'],
      'search "m" matches only mataro and moventis'
    );
    assert.equal(opsToggleAllBtn.dataset.action, 'deselect', 'all matched operators are selected despite unmatched fgc being hidden');
    assert.equal(opsToggleAllBtn.textContent, 'Deselect all');

    const saveBeforeFiltered = saveCalls;
    const setFilterBeforeFiltered = setUserFilterCalls;
    opsToggleAllBtn.dispatchClick();
    assert.equal(app.networkMapUserFilter.hiddenOps.has('mataro'), true, 'filtered deselect hides mataro');
    assert.equal(app.networkMapUserFilter.hiddenOps.has('moventis'), true, 'filtered deselect hides moventis');
    assert.equal(app.networkMapUserFilter.hiddenOps.has('fgc'), true, 'filtered deselect preserves previously hidden unmatched fgc');
    assert.equal(app.networkMapUserFilter.hiddenOps.has('renfe_rodalies'), false, 'filtered deselect leaves unmatched visible renfe_rodalies visible');
    assert.equal(saveCalls, saveBeforeFiltered + 1, 'filtered deselect persists filter');
    assert.equal(setUserFilterCalls, setFilterBeforeFiltered + 1, 'filtered deselect updates networkMap.setUserFilter');
    assert.ok(opsEl.querySelectorAll('input[data-filter-kind="op"]').every(i => i.checked === false), 'filtered operator checkboxes unchecked');
    assert.equal(opsToggleAllBtn.dataset.action, 'select', 'filtered toggle flips to select');
    assert.equal(opsToggleAllBtn.textContent, 'Select all');

    // Click again to restore only matched operators while keeping unmatched fgc hidden
    opsToggleAllBtn.dispatchClick();
    assert.equal(app.networkMapUserFilter.hiddenOps.has('mataro'), false, 'filtered select restores mataro');
    assert.equal(app.networkMapUserFilter.hiddenOps.has('moventis'), false, 'filtered select restores moventis');
    assert.equal(app.networkMapUserFilter.hiddenOps.has('fgc'), true, 'filtered select keeps unmatched fgc hidden');
    assert.equal(app.networkMapUserFilter.hiddenOps.has('renfe_rodalies'), false, 'filtered select keeps unmatched renfe_rodalies visible');
    assert.ok(opsEl.querySelectorAll('input[data-filter-kind="op"]').every(i => i.checked === true), 'filtered operator checkboxes re-checked');
    assert.equal(opsToggleAllBtn.dataset.action, 'deselect');
    assert.equal(opsToggleAllBtn.textContent, 'Deselect all');

    // Unmatched search query -> opsList empty -> action='select', click leaves hiddenOps unchanged
    searchInput.value = 'no-such-operator';
    searchInput.dispatchInput();
    fresh.flushTimers();
    assert.equal(opsToggleAllBtn.dataset.action, 'select', 'empty matched operator list sets dataset.action=select');
    assert.equal(opsToggleAllBtn.textContent, 'Select all');
    const hiddenBeforeEmptyClick = Array.from(app.networkMapUserFilter.hiddenOps).sort();
    opsToggleAllBtn.dispatchClick();
    assert.deepEqual(Array.from(app.networkMapUserFilter.hiddenOps).sort(), hiddenBeforeEmptyClick, 'clicking toggle-all with zero matched operators leaves hiddenOps unchanged');

    nm.destroy();
    ok('index.html #network-map-filter-ops-toggle-all contract, syncNetworkMapFilterOpsToggleAll, and full/filtered click toggles verified');
  }

  console.log('🎉 ALL NETWORK MAP FILTER TESTS PASSED!');
}

runTests();
