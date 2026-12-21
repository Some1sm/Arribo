'use strict';

/**
 * test/network_map_vehicles_popups_test.js
 *
 * Offline Node VM test suite for public/js/features/map/network-vehicles.js covering:
 *   1. Live vehicle updates & themeTokens caching/invalidation (renderTrains, renderMoventis, trainsVisible, themeTokens)
 *   2. Route polyline click hit-testing (handleRouteClick, minDistToPath)
 *   3. Popup HTML builders & age formatting (formatAge, buildTrainPopupHtml, buildMoventisPopupHtml)
 *   4. Viewport clipping, counts, and legend grouping (pathCrossesBounds, trainCounts, fleetCounts, setOperatorNames, renderLegendNow)
 *   5. Carried-bus staleness & coordinate helpers (isGhostBus, isStreamBlindBus, carriedEntryAgeMs, isCarriedEntryValid, normalizeCoords)
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

// Deterministic linear projection scale: 1000 px per degree (0.001 deg = 1 px).
const PX_PER_DEG = 1000;

function toLatLngObj(p) {
  if (Array.isArray(p)) return { lat: Number(p[0]), lng: Number(p[1]) };
  return { lat: Number(p?.lat), lng: Number(p?.lng ?? p?.lon) };
}

class MockBounds {
  constructor(south, west, north, east) {
    this.south = south;
    this.west = west;
    this.north = north;
    this.east = east;
  }

  static fromPoints(pts) {
    if (!Array.isArray(pts) || pts.length === 0) return new MockBounds(NaN, NaN, NaN, NaN);
    const flat = [];
    const collect = (arr) => {
      for (const item of arr) {
        if (Array.isArray(item) && (Array.isArray(item[0]) || (item[0] && typeof item[0] === 'object'))) {
          collect(item);
        } else {
          flat.push(item);
        }
      }
    };
    collect(pts);
    let south = Infinity;
    let north = -Infinity;
    let west = Infinity;
    let east = -Infinity;
    for (const p of flat) {
      const { lat, lng } = toLatLngObj(p);
      if (!Number.isFinite(lat) || !Number.isFinite(lng)) continue;
      if (lat < south) south = lat;
      if (lat > north) north = lat;
      if (lng < west) west = lng;
      if (lng > east) east = lng;
    }
    return new MockBounds(south, west, north, east);
  }

  getSouth() { return this.south; }
  getNorth() { return this.north; }
  getWest() { return this.west; }
  getEast() { return this.east; }
  getSouthWest() { return { lat: this.south, lng: this.west }; }
  getNorthEast() { return { lat: this.north, lng: this.east }; }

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

  extend(other) {
    if (!other) return this;
    if (typeof other.isValid === 'function' && other.isValid()) {
      if (!this.isValid()) {
        this.south = other.south;
        this.west = other.west;
        this.north = other.north;
        this.east = other.east;
      } else {
        this.south = Math.min(this.south, other.south);
        this.west = Math.min(this.west, other.west);
        this.north = Math.max(this.north, other.north);
        this.east = Math.max(this.east, other.east);
      }
    }
    return this;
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

function pointToSegmentDistance(p, p1, p2) {
  let x = p1.x;
  let y = p1.y;
  let dx = p2.x - x;
  let dy = p2.y - y;
  const dot = dx * dx + dy * dy;
  if (dot > 0) {
    const t = ((p.x - x) * dx + (p.y - y) * dy) / dot;
    if (t > 1) {
      x = p2.x;
      y = p2.y;
    } else if (t > 0) {
      x += dx * t;
      y += dy * t;
    }
  }
  dx = p.x - x;
  dy = p.y - y;
  return Math.sqrt(dx * dx + dy * dy);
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

    _addLayer(layer) { this._layers.add(layer); }
    _removeLayer(layer) { this._layers.delete(layer); }
    _updatePath() { this._dirty = true; }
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

    eachLayer(fn) {
      for (const layer of this._layers) fn(layer);
    }

    getBounds() {
      let acc = new MockBounds(NaN, NaN, NaN, NaN);
      for (const layer of this._layers) {
        if (typeof layer.getBounds === 'function') {
          acc.extend(layer.getBounds());
        } else if (typeof layer.getLatLngs === 'function') {
          acc.extend(MockBounds.fromPoints(layer.getLatLngs()));
        }
      }
      return acc;
    }
  }

  class MockPolyline {
    constructor(pts, options = {}) {
      this.options = { ...options };
      this._rawPts = pts || [];
      this._latlngs = (pts || []).map(item =>
        Array.isArray(item) && (Array.isArray(item[0]) || (item[0] && typeof item[0] === 'object'))
          ? item.map(toLatLngObj)
          : toLatLngObj(item)
      );
      this._bounds = MockBounds.fromPoints(this._latlngs);
    }

    getLatLngs() {
      return this._latlngs;
    }

    getBounds() {
      return this._bounds;
    }

    addTo(target) {
      if (target && typeof target.addLayer === 'function') target.addLayer(this);
      return this;
    }
  }

  class MockCircleMarker {
    constructor(latlng, options = {}) {
      this._latlng = toLatLngObj(latlng);
      this.options = { fill: true, stroke: true, ...options };
      this._radius = options.radius || 9;
      this._renderer = options.renderer || null;
      this._map = null;
      this._popupOpen = false;
      this._popupFactory = null;
      this._popupContent = null;
      this.setLatLngCalls = [];
      this.setStyleCalls = [];
      this.setPopupContentCalls = [];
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
      if (target && typeof target.addLayer === 'function') target.addLayer(this);
      return this;
    }

    getLatLng() {
      return this._latlng;
    }

    setLatLng(latlng) {
      const next = toLatLngObj(latlng);
      this._latlng = next;
      this.setLatLngCalls.push([next.lat, next.lng]);
      return this;
    }

    setRadius(r) {
      this._radius = r;
      this.options.radius = r;
      return this;
    }

    setStyle(style) {
      Object.assign(this.options, style);
      this.setStyleCalls.push({ ...style });
      return this;
    }

    bindPopup(contentOrFn, opts) {
      this._popupFactory = contentOrFn;
      this._popupOptions = opts || {};
      return this;
    }

    openPopupForTest() {
      this._popupOpen = true;
      if (typeof this._popupFactory === 'function') {
        this._popupContent = this._popupFactory();
      }
      return this._popupContent;
    }

    closePopupForTest() {
      this._popupOpen = false;
    }

    isPopupOpen() {
      return this._popupOpen;
    }

    setPopupContent(html) {
      this._popupContent = html;
      this.setPopupContentCalls.push(html);
      return this;
    }
  }

  class MockPopup {
    constructor(options = {}) {
      this.options = { ...options };
      this._latlng = null;
      this._content = '';
    }

    setLatLng(latlng) {
      this._latlng = toLatLngObj(latlng);
      return this;
    }

    setContent(html) {
      this._content = String(html);
      return this;
    }

    openOn(map) {
      map._openedPopups.push({
        options: this.options,
        latlng: this._latlng,
        content: this._content
      });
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
      this._openedPopups = [];
    }

    setView() { return this; }

    createPane(name) {
      const pane = { name, style: {} };
      this._panes[name] = pane;
      return pane;
    }

    getPane(name) { return this._panes[name]; }
    getZoom() { return this._zoom; }

    setZoomForTest(z) {
      this._zoom = z;
      this.fire('zoomend', {});
    }

    getBounds() { return this._bounds; }

    setBoundsForTest(south, west, north, east) {
      this._bounds = new MockBounds(south, west, north, east);
    }

    latLngToLayerPoint(ll) {
      const { lat, lng } = toLatLngObj(ll);
      return { x: lng * PX_PER_DEG, y: -lat * PX_PER_DEG };
    }

    layerPointToLatLng(pt) {
      return { lat: -pt.y / PX_PER_DEG, lng: pt.x / PX_PER_DEG };
    }

    on(event, fn) {
      if (!this._handlers.has(event)) this._handlers.set(event, []);
      this._handlers.get(event).push(fn);
      return this;
    }

    fire(event, payload) {
      for (const fn of this._handlers.get(event) || []) fn(payload);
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

    fitBounds() {}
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
    polyline: (pts, opts) => new MockPolyline(pts, opts),
    popup: (opts) => new MockPopup(opts),
    point: (x, y) => ({ x, y }),
    LineUtil: { pointToSegmentDistance },
    latLngBounds: (a, b) => {
      if (b !== undefined) return MockBounds.fromPoints([a, b]);
      return MockBounds.fromPoints(Array.isArray(a) ? a : []);
    }
  };

  return { L };
}

function makeEl(tagOrId = '') {
  const attrs = new Map();
  const classes = new Set();
  const children = [];
  let rawText = '';

  const el = {
    id: tagOrId,
    tagName: String(tagOrId).toUpperCase(),
    className: '',
    hidden: false,
    style: {},
    dataset: {},
    children,
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      contains(c) { return classes.has(c); }
    },
    setAttribute(k, v) { attrs.set(String(k), String(v)); },
    getAttribute(k) { return attrs.has(String(k)) ? attrs.get(String(k)) : null; },
    removeAttribute(k) { attrs.delete(String(k)); },
    hasAttribute(k) { return attrs.has(String(k)); },
    addEventListener() {},
    appendChild(child) {
      children.push(child);
      return child;
    },
    querySelector: () => null,
    querySelectorAll: () => []
  };

  Object.defineProperty(el, 'textContent', {
    get() {
      if (children.length === 0) return rawText;
      return children.map(c => c.textContent || '').join('');
    },
    set(val) {
      children.length = 0;
      rawText = String(val ?? '');
    }
  });

  return el;
}

function loadSandbox(initialNow = 1_765_000_000_000) {
  const { L } = createLeafletHarness();
  const clock = { now: initialNow };

  class MockDate extends Date {
    static now() {
      return clock.now;
    }
  }

  const themePalettes = {
    dark: {
      '--text-muted': '#94a3b8',
      '--bg-surface': '#0f172a',
      '--accent-live': '#22c55e',
      '--accent-warning': '#f59e0b'
    },
    light: {
      '--text-muted': '#475569',
      '--bg-surface': '#ffffff',
      '--accent-live': '#16a34a',
      '--accent-warning': '#d97706'
    }
  };

  let currentTheme = 'dark';
  let getComputedStyleCalls = 0;

  const domElements = new Map([
    ['network-map-container', makeEl('network-map-container')],
    ['network-map-legend', makeEl('network-map-legend')]
  ]);

  const documentMock = {
    hidden: false,
    readyState: 'complete',
    body: makeEl('body'),
    documentElement: {
      getAttribute: (name) => (name === 'data-theme' ? currentTheme : null),
      setAttribute: (name, value) => {
        if (name === 'data-theme') currentTheme = String(value);
      },
      removeAttribute: (name) => {
        if (name === 'data-theme') currentTheme = '';
      }
    },
    getElementById: (id) => domElements.get(id) || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
    createElement: (tag) => makeEl(tag),
    createTextNode: (text) => ({ nodeType: 3, textContent: String(text) })
  };

  const sandbox = {
    console,
    Math,
    Date: MockDate,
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
    setTimeout: () => 0,
    clearTimeout: () => {},
    setInterval: () => 0,
    clearInterval: () => {},
    performance: { now: () => clock.now },
    requestAnimationFrame: (cb) => { cb(); return 1; },
    cancelAnimationFrame: () => {},
    L,
    document: documentMock,
    navigator: { languages: ['ca-ES'], language: 'ca-ES' },
    location: { hash: '', pathname: '/', search: '', protocol: 'http:' },
    getComputedStyle: () => {
      getComputedStyleCalls++;
      const palette = themePalettes[currentTheme] || themePalettes.dark;
      return {
        getPropertyValue: (prop) => palette[prop] || ''
      };
    }
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.addEventListener = () => {};

  const ctx = vm.createContext(sandbox);
  fl.loadSharedUtils(ctx);
  fl.loadMap(ctx);
  fl.loadNetworkMap(ctx);

  const exports = vm.runInContext(`({
    NetworkMap,
    NETWORK_LEGEND_MAX,
    CARRIED_ENTRY_TTL_MS,
    pathCrossesBounds,
    formatAge,
    buildTrainPopupHtml,
    buildMoventisPopupHtml,
    isGhostBus,
    isStreamBlindBus,
    carriedEntryAgeMs,
    isCarriedEntryValid,
    normalizeCoords
  })`, ctx);

  return {
    ...exports,
    L,
    clock,
    domElements,
    documentMock,
    setTheme(theme) { currentTheme = theme; },
    getComputedStyleCallCount() { return getComputedStyleCalls; }
  };
}

// ---------------------------------------------------------------------------
// 1. Live vehicle updates & themeTokens caching/invalidation
// ---------------------------------------------------------------------------
function testLiveVehicleUpdatesAndThemeTokens() {
  console.log('\n1. Live vehicle updates & themeTokens');
  const env = loadSandbox();
  const nm = new env.NetworkMap('network-map-container');

  // themeTokens cache & invalidation
  const darkTokens1 = nm.themeTokens();
  assert.equal(darkTokens1.key, 'dark');
  assert.equal(darkTokens1.neutral, '#94a3b8');
  assert.equal(darkTokens1.ring, '#0f172a');
  assert.equal(darkTokens1.liveDot, '#22c55e');
  assert.equal(darkTokens1.estDot, '#f59e0b');
  const callsAfterFirst = env.getComputedStyleCallCount();
  assert.equal(callsAfterFirst, 1, 'themeTokens should call getComputedStyle once per theme');

  const darkTokens2 = nm.themeTokens();
  assert.strictEqual(darkTokens2, darkTokens1, 'themeTokens should return cached object when theme is unchanged');
  assert.equal(env.getComputedStyleCallCount(), callsAfterFirst, 'cache hit must not re-run getComputedStyle');

  env.setTheme('light');
  const lightTokens = nm.themeTokens();
  assert.equal(lightTokens.key, 'light');
  assert.equal(lightTokens.ring, '#ffffff');
  assert.equal(lightTokens.liveDot, '#16a34a');
  assert.equal(env.getComputedStyleCallCount(), callsAfterFirst + 1, 'changing data-theme must invalidate cache');
  ok('themeTokens caches per data-theme and invalidates on theme switch');

  env.setTheme('dark');
  nm.setTrainCatalog([
    { agencyId: 'renfe_rodalies', id: 'R1', code: 'R1', name: 'Molins - Maçanet', color: '#38bdf8', lineRef: 'renfe_rodalies:R1', openable: true }
  ]);

  // Initial renderTrains
  assert.equal(nm.trainsVisible(), false, 'trainsVisible is false before feed arrives');
  nm.applyTrains({
    enabled: true,
    operators: [{ id: 'renfe_rodalies', name: 'Rodalies de Catalunya', attribution: 'Renfe' }],
    trains: [
      { id: 'T1', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.53, lon: 2.44, stale: true, ageSec: 400, delayMins: 4 },
      { id: 'T2', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.54, lon: 2.45, stale: false, ageSec: 12, delayMins: 0 },
      { id: 'BAD_NULL', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: null, lon: 2.45 },
      { id: '', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.54, lon: 2.45 }
    ]
  });

  assert.equal(nm.trainsVisible(), true, 'trainsVisible is true with enabled feed');
  assert.equal(nm.map.hasLayer(nm.trainLayer), true, 'trainLayer should be attached to map');
  assert.equal(nm.trainMarkers.size, 2, 'only valid trains with id and finite coords are rendered');

  const t1Entry = nm.trainMarkers.get('T1');
  const t2Entry = nm.trainMarkers.get('T2');
  assert.equal(t1Entry.marker.options.fillOpacity, 0.55);
  assert.equal(t1Entry.marker.options.dashArray, '3 3');
  assert.equal(t1Entry.marker.options.fillColor, '#0f172a', 'stale train uses ring as fillColor');

  // Open popup on T1, keep T2 closed
  t1Entry.marker.openPopupForTest();

  // In-place update: T1 moves and stays stale (no style change), T2 moves and stays live (no style change)
  nm.applyTrains({
    enabled: true,
    operators: [{ id: 'renfe_rodalies', name: 'Rodalies de Catalunya', attribution: 'Renfe' }],
    trains: [
      { id: 'T1', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.531, lon: 2.441, stale: true, ageSec: 420, delayMins: 6 },
      { id: 'T2', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.541, lon: 2.451, stale: false, ageSec: 15, delayMins: 1 }
    ]
  });

  assert.strictEqual(nm.trainMarkers.get('T1').marker, t1Entry.marker, 'T1 marker reused in place');
  assert.deepEqual(t1Entry.marker.setLatLngCalls.at(-1), [41.531, 2.441], 'T1 updated via setLatLng');
  assert.equal(t1Entry.marker.setStyleCalls.length, 0, 'unchanged style must not trigger setStyle');
  assert.equal(t1Entry.marker.setPopupContentCalls.length, 1, 'open popup refreshes via setPopupContent');
  assert.match(t1Entry.marker.setPopupContentCalls[0], /\+6 min/, 'refreshed popup reflects new delay');
  assert.equal(t2Entry.marker.setPopupContentCalls.length, 0, 'closed popup must not call setPopupContent');
  ok('renderTrains updates markers in place and refreshes only open popups');

  // Stale -> live transition on T1, and T2 removed from feed
  nm.applyTrains({
    enabled: true,
    operators: [{ id: 'renfe_rodalies', name: 'Rodalies de Catalunya', attribution: 'Renfe' }],
    trains: [
      { id: 'T1', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.532, lon: 2.442, stale: false, ageSec: 8, delayMins: 0 }
    ]
  });

  assert.equal(t1Entry.marker.setStyleCalls.length, 1, 'stale->live transition must call setStyle');
  assert.equal(t1Entry.marker.options.fillColor, '#38bdf8');
  assert.equal(t1Entry.marker.options.fillOpacity, 0.96);
  assert.equal(t1Entry.marker.options.dashArray, null);
  assert.equal(t1Entry.marker.options._stale, false);
  assert.equal(t1Entry.marker.options._dotColor, '#22c55e');
  assert.equal(nm.trainMarkers.has('T2'), false, 'vanished train removed from trainMarkers');
  assert.equal(nm.trainLayer.hasLayer(t2Entry.marker), false, 'vanished train removed from trainLayer');
  ok('renderTrains handles stale-to-live style transition and stale marker removal');

  // Theme change invalidates themeTokens and updates existing train marker style
  env.setTheme('light');
  nm.renderTrains();
  assert.equal(t1Entry.marker.setStyleCalls.length, 2, 'theme change updates existing train marker dotColor/ring');
  assert.equal(t1Entry.marker.options._dotColor, '#16a34a');
  assert.equal(t1Entry.marker.options._ringColor, '#ffffff');
  ok('renderTrains re-styles existing markers when themeTokens invalidates');

  // Disabled and null feed clearing
  nm.applyTrains({ enabled: false, trains: [{ id: 'T1', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.53, lon: 2.44 }] });
  assert.equal(nm.trainsVisible(), false);
  assert.equal(nm.trainMarkers.size, 0, 'enabled:false feed clears all train markers');
  assert.equal(nm.map.hasLayer(nm.trainLayer), false, 'trainLayer detached when feed disabled');

  nm.applyTrains(null);
  assert.equal(nm.trainMarkers.size, 0, 'null feed keeps train markers empty');
  ok('applyTrains clears markers and detaches layer on null or disabled feed');

  // renderMoventis lifecycle
  env.setTheme('dark');
  nm.applyMoventis({
    enabled: true,
    attribution: 'Moventis',
    vehicles: [
      { id: 'M1', agencyId: 'moventis', lineCode: 'C10', lat: 41.54, lon: 2.44, isRealTime: false, isEstimated: true, color: '#0284c7', nextStopEtaSec: 120 },
      { id: 'M2', agencyId: 'moventis', lineCode: 'C30', lat: 41.55, lon: 2.45, isRealTime: true, isEstimated: false, color: 'not-a-hex' },
      { id: 'BAD', agencyId: 'moventis', lineCode: 'C10', lat: NaN, lon: 2.44 }
    ]
  });

  assert.equal(nm.movMarkers.size, 2, 'renderMoventis skips invalid coordinates');
  const m1Entry = nm.movMarkers.get('M1');
  const m2Entry = nm.movMarkers.get('M2');
  assert.equal(m1Entry.marker.options._dotColor, '#f59e0b', 'estimated bus uses estDot');
  assert.equal(m2Entry.marker.options.fillColor, '#94a3b8', 'invalid hex color falls back to neutral token');
  assert.equal(m2Entry.marker.options._dotColor, '#22c55e', 'live GPS bus uses liveDot');

  m1Entry.marker.openPopupForTest();

  // In-place update without style change
  nm.applyMoventis({
    enabled: true,
    attribution: 'Moventis',
    vehicles: [
      { id: 'M1', agencyId: 'moventis', lineCode: 'C10', lat: 41.541, lon: 2.441, isRealTime: false, isEstimated: true, color: '#0284c7', nextStopEtaSec: 180 },
      { id: 'M2', agencyId: 'moventis', lineCode: 'C30', lat: 41.551, lon: 2.451, isRealTime: true, isEstimated: false, color: 'not-a-hex' }
    ]
  });
  assert.strictEqual(nm.movMarkers.get('M1').marker, m1Entry.marker);
  assert.deepEqual(m1Entry.marker.setLatLngCalls.at(-1), [41.541, 2.441]);
  assert.equal(m1Entry.marker.setStyleCalls.length, 0, 'unchanged Moventis style skips setStyle');
  assert.equal(m1Entry.marker.setPopupContentCalls.length, 1, 'open Moventis popup refreshes via setPopupContent');
  assert.match(m1Entry.marker.setPopupContentCalls[0], /3 min/, 'refreshed Moventis popup reflects updated ETA');
  assert.equal(m2Entry.marker.setPopupContentCalls.length, 0, 'closed Moventis popup is not refreshed');

  // Estimated -> live GPS + color change on M1, and theme change affecting M2's neutral fallback
  env.setTheme('light');
  nm.applyMoventis({
    enabled: true,
    attribution: 'Moventis',
    vehicles: [
      { id: 'M1', agencyId: 'moventis', lineCode: 'C10', lat: 41.542, lon: 2.442, isRealTime: true, isEstimated: false, color: '#10b981', nextStopEtaSec: 45 },
      { id: 'M2', agencyId: 'moventis', lineCode: 'C30', lat: 41.552, lon: 2.452, isRealTime: true, isEstimated: false, color: 'not-a-hex' }
    ]
  });
  assert.equal(m1Entry.marker.setStyleCalls.length, 1, 'live GPS / color transition calls setStyle');
  assert.equal(m1Entry.marker.options.fillColor, '#10b981');
  assert.equal(m1Entry.marker.options._dotColor, '#16a34a');
  assert.equal(m2Entry.marker.setStyleCalls.length, 1, 'theme invalidation updates neutral-colored Moventis marker');
  assert.equal(m2Entry.marker.options.fillColor, '#475569');

  // Null / disabled clearing
  nm.applyMoventis({ enabled: false, vehicles: [{ id: 'M1', agencyId: 'moventis', lineCode: 'C10', lat: 41.54, lon: 2.44 }] });
  assert.equal(nm.movMarkers.size, 0);
  assert.equal(nm.movLayer.hasLayer(m1Entry.marker), false);
  nm.applyMoventis(null);
  assert.equal(nm.movMarkers.size, 0);
  ok('renderMoventis handles in-place updates, live/estimated transitions, popup refresh, theme invalidation, and feed clearing');
}

// ---------------------------------------------------------------------------
// 2. Route click hit-testing (handleRouteClick & minDistToPath)
// ---------------------------------------------------------------------------
function testHandleRouteClick() {
  console.log('\n2. Route click hit-testing (handleRouteClick & minDistToPath)');
  const env = loadSandbox(1_765_000_000_000);
  const nm = new env.NetworkMap('network-map-container');
  nm.map.setZoomForTest(13);

  // Horizontal Mataró line L1 at lat = 41.540, lon = 2.400..2.480
  nm.setLineCatalog([
    { code: 'L1', name: 'Circular <script>alert(1)</script>', color: '#009485' }
  ]);
  nm.loadLineGeometry('L1', {
    color: '#009485',
    coords: [[41.540, 2.400], [41.540, 2.480]]
  });

  // 11 px hit tolerance: 1 px = 0.001 deg
  // 12 px away (lat = 41.552) -> miss
  nm.handleRouteClick({ latlng: { lat: 41.552, lng: 2.440 } });
  assert.equal(nm.map._openedPopups.length, 0, 'click 12 px away must not open route popup');

  // Exactly 11 px away (lat = 41.551) -> hit
  nm.handleRouteClick({ latlng: { lat: 41.551, lng: 2.440 } });
  assert.equal(nm.map._openedPopups.length, 1, 'click exactly 11 px away must open route popup');

  // 10 px away (lat = 41.550) -> hit
  nm.handleRouteClick({ latlng: { lat: 41.550, lng: 2.440 } });
  assert.equal(nm.map._openedPopups.length, 2, 'click 10 px away must open route popup');
  ok('handleRouteClick enforces exact 11 px hit tolerance');

  // 140 ms popup debounce
  nm.map._openedPopups.length = 0;
  nm._lastPopupAt = env.clock.now;
  env.clock.now += 139;
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.440 } });
  assert.equal(nm.map._openedPopups.length, 0, 'click 139 ms after popupopen must be debounced');

  env.clock.now += 1; // total +140 ms
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.440 } });
  assert.equal(nm.map._openedPopups.length, 1, 'click at 140 ms after popupopen must be allowed');
  ok('handleRouteClick enforces 140 ms popup debounce');

  // Distance sorting across Mataró & regional lines, 6-result cap, non-openable, and HTML escaping
  nm.map._openedPopups.length = 0;
  nm.setTrainCatalog([
    { agencyId: 'renfe_rodalies', id: 'R1', code: 'R1', name: 'R1 "Coastal" & <Bay>', agency: 'Rodalies <op>', color: '#38bdf8', lineRef: 'renfe_rodalies:R1"x', openable: true },
    { agencyId: 'fgc', id: 'S1', code: 'S1', name: 'Terrassa', agency: 'FGC', color: '#f97316', lineRef: 'fgc:S1', openable: false },
    { agencyId: 'fgc', id: 'S2', code: 'S2', name: 'Sabadell', agency: 'FGC', color: '#84cc16', lineRef: 'fgc:S2', openable: true },
    { agencyId: 'tmb', id: 'L3', code: 'L3', name: 'Zona Univ', agency: 'TMB', color: '#16a34a', lineRef: 'tmb:L3', openable: true },
    { agencyId: 'tmb', id: 'L4', code: 'L4', name: 'La Pau', agency: 'TMB', color: '#eab308', lineRef: 'tmb:L4', openable: true },
    { agencyId: 'tram', id: 'T1', code: 'T1', name: 'Trambaix', agency: 'TRAM', color: '#06b6d4', lineRef: 'tram:T1', openable: true },
    { agencyId: 'tram', id: 'T2', code: 'T2', name: 'Trambesos', agency: 'TRAM', color: '#0ea5e9', lineRef: 'tram:T2', openable: true }
  ]);

  // Click point will be lat = 41.540, lng = 2.440.
  // Distances:
  //   R1: 1 px (lat 41.541)
  //   L1 (Mataró): 0 px (lat 41.540)  <-- closest!
  //   S1: 2 px (lat 41.542)
  //   S2: 3 px (lat 41.543)
  //   L3: 4 px (lat 41.544)
  //   L4: 5 px (lat 41.545)
  //   T1: 6 px (lat 41.546)  <-- 7th, must be capped out
  //   T2: 7 px (lat 41.547)  <-- 8th, must be capped out
  nm.setRailRoutes([
    { agencyId: 'tram', code: 'T2', mode: 'tram', color: '#0ea5e9', lineRef: 'tram:T2', path: [[41.547, 2.400], [41.547, 2.480]] },
    { agencyId: 'tram', code: 'T1', mode: 'tram', color: '#06b6d4', lineRef: 'tram:T1', path: [[41.546, 2.400], [41.546, 2.480]] },
    { agencyId: 'tmb', code: 'L4', mode: 'metro', color: '#eab308', lineRef: 'tmb:L4', path: [[41.545, 2.400], [41.545, 2.480]] },
    { agencyId: 'tmb', code: 'L3', mode: 'metro', color: '#16a34a', lineRef: 'tmb:L3', path: [[41.544, 2.400], [41.544, 2.480]] },
    { agencyId: 'fgc', code: 'S2', mode: 'rail', color: '#84cc16', lineRef: 'fgc:S2', path: [[41.543, 2.400], [41.543, 2.480]] },
    { agencyId: 'fgc', code: 'S1', mode: 'rail', color: '#f97316', lineRef: 'fgc:S1', path: [[41.542, 2.400], [41.542, 2.480]] },
    { agencyId: 'renfe_rodalies', code: 'R1', mode: 'rail', color: '#38bdf8', lineRef: 'renfe_rodalies:R1"x', path: [[41.541, 2.400], [41.541, 2.480]] }
  ]);

  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.440 } });
  assert.equal(nm.map._openedPopups.length, 1);
  const html = nm.map._openedPopups[0].content;

  // Verify 6-result cap
  const rowMatches = html.match(/class="netmap-route-popup-row"/g) || [];
  assert.equal(rowMatches.length, 6, 'route popup must be capped at 6 results');
  assert.ok(html.includes('netmap-route-popup-head'), 'multi-route popup includes header');
  assert.equal(html.includes('>T1<'), false, '7th closest route T1 must be omitted');
  assert.equal(html.includes('>T2<'), false, '8th closest route T2 must be omitted');

  // Verify ascending distance order: L1 (0px) < R1 (1px) < S1 (2px) < S2 (3px) < L3 (4px) < L4 (5px)
  const badges = Array.from(html.matchAll(/class="[^"]*\bnetmap-route-popup-badge\b[^"]*"[^>]*>([^<]+)</g), m => m[1]);
  assert.deepEqual(badges, ['L1', 'R1', 'S1', 'S2', 'L3', 'L4'], 'routes must be sorted by ascending pixel distance');

  // Verify openable vs non-openable action buttons
  assert.ok(html.includes('data-open-line="L1"'), 'Mataró line uses data-open-line');
  assert.ok(html.includes('data-open-rail-line="renfe_rodalies:R1&quot;x"'), 'openable rail line uses escaped data-open-rail-line');
  assert.equal(html.includes('data-open-rail-line="fgc:S1"'), false, 'non-openable rail line must not render open button');

  // Verify HTML escaping of hostile strings
  assert.equal(html.includes('<script>'), false, 'raw <script> must never appear in route popup HTML');
  assert.ok(html.includes('&lt;script&gt;alert(1)&lt;/script&gt;'), 'Mataró line name must be HTML-escaped');
  assert.ok(html.includes('R1 &quot;Coastal&quot; &amp; &lt;Bay&gt;'), 'regional line name must be HTML-escaped');
  assert.ok(html.includes('Rodalies &lt;op&gt;'), 'agency name must be HTML-escaped');
  ok('handleRouteClick sorts Mataró and regional lines by distance, caps at 6, and escapes HTML');
}

// ---------------------------------------------------------------------------
// 3. Popup HTML builders & formatAge
// ---------------------------------------------------------------------------
function testPopupBuildersAndFormatAge() {
  console.log('\n3. formatAge, buildTrainPopupHtml, and buildMoventisPopupHtml');
  const env = loadSandbox();
  const { formatAge, buildTrainPopupHtml, buildMoventisPopupHtml } = env;

  // formatAge
  assert.equal(formatAge(NaN), null);
  assert.equal(formatAge(Infinity), null);
  assert.equal(formatAge(undefined), null);
  assert.equal(formatAge(0), 'fa 0 s');
  assert.equal(formatAge(42.4), 'fa 42 s');
  assert.equal(formatAge(60), 'fa 1 min');
  assert.equal(formatAge(125), 'fa 2 min');
  assert.equal(formatAge(3660), 'fa 1 h 1 min');
  assert.equal(formatAge(7320), 'fa 2 h 2 min');
  ok('formatAge covers non-finite, seconds, minutes, and hours+minutes');

  // buildTrainPopupHtml: delay classes, discarded delay, stale/unknown badges, modes, unit/PMR chips
  const onTimeHtml = buildTrainPopupHtml(
    {
      agencyId: 'renfe_rodalies',
      lineCode: 'R1',
      label: '25410',
      ageSec: 25,
      stale: false,
      delayMins: 0,
      delaySource: 'operator',
      currentStatus: 'STOPPED_AT',
      stopName: 'Mataró',
      platform: '2',
      unit: { series: '465', coupledCount: 2, manufacturer: 'Alstom', occupancyPercent: 64, unofficial: true },
      wheelchairAccessible: true,
      wheelchairSource: 'renfe_visor_unofficial'
    },
    { name: 'Rodalies', attribution: 'Renfe GTFS-RT' },
    'renfe_rodalies:R1'
  );
  assert.ok(onTimeHtml.includes('map-popup-status-badge live'));
  assert.ok(onTimeHtml.includes('En directe'));
  assert.ok(onTimeHtml.includes('map-popup-metric-val on-time'));
  assert.ok(onTimeHtml.includes("A l'hora") || onTimeHtml.includes('A l&#39;hora'));
  assert.ok(onTimeHtml.includes('fa 25 s'));
  assert.ok(onTimeHtml.includes('A Mataró · Via 2'));
  assert.ok(onTimeHtml.includes('2 × sèrie 465 · Alstom · Ocupació segons FGC: 64%'));
  assert.ok(onTimeHtml.includes('font no oficial'));
  assert.ok(onTimeHtml.includes('♿ PMR'));
  assert.ok(onTimeHtml.includes('data-open-rail-line="renfe_rodalies:R1"'));
  assert.ok(onTimeHtml.includes('Renfe GTFS-RT'));

  // Early, delayed, critical, discarded, no-delay
  const earlyHtml = buildTrainPopupHtml({ agencyId: 'fgc', lineCode: 'S1', ageSec: 120, delayMins: -3, delaySource: 'timetable' }, null, null);
  assert.ok(earlyHtml.includes('map-popup-metric-val early'));
  assert.ok(earlyHtml.includes('−3 min'));
  assert.ok(earlyHtml.includes('horari oficial'));
  assert.equal(earlyHtml.includes('data-open-rail-line='), false, 'omits open button when lineRef is null');

  const delayedHtml = buildTrainPopupHtml({ agencyId: 'fgc', lineCode: 'S2', mode: 'metro', ageSec: 90, delayMins: 8 }, null, null);
  assert.ok(delayedHtml.includes('map-popup-metric-val delayed'));
  assert.ok(delayedHtml.includes('+8 min'));
  assert.ok(delayedHtml.includes('>Metro<'));

  const criticalHtml = buildTrainPopupHtml(
    {
      agencyId: 'tram',
      lineCode: 'T1',
      mode: 'tram',
      ageSec: 500,
      stale: true,
      delayMins: 18,
      usualSeries: ['447', '463'],
      wheelchairAccessible: false
    },
    null,
    null
  );
  assert.ok(criticalHtml.includes('map-popup-status-badge ghost'));
  assert.ok(criticalHtml.includes('Posició antiga'));
  assert.ok(criticalHtml.includes('map-popup-metric-val critical'));
  assert.ok(criticalHtml.includes('+18 min'));
  assert.ok(criticalHtml.includes('>Tramvia<'));
  assert.ok(criticalHtml.includes('🚆 447, 463'));
  assert.ok(criticalHtml.includes('♿ No PMR'));

  const discardedHtml = buildTrainPopupHtml(
    { agencyId: 'renfe_rodalies', lineCode: 'R2', ageSec: null, delayDiscarded: true, delayMins: 999 },
    null,
    null
  );
  assert.ok(discardedHtml.includes('Hora de la posició desconeguda'));
  assert.ok(discardedHtml.includes('Retard descartat'));
  assert.ok(discardedHtml.includes('class="train-popup-note"'), 'discarded delay renders explanatory note');
  assert.ok(discardedHtml.includes('>--<'), 'unknown age renders --');

  const noDelayHtml = buildTrainPopupHtml({ agencyId: 'renfe_rodalies', lineCode: 'R3', ageSec: 10 }, null, null);
  assert.ok(noDelayHtml.includes('Sense dada de retard'));
  ok('buildTrainPopupHtml renders all delay classes, discarded delays, badges, modes, unit & PMR chips');

  // Hostile upstream string escaping in buildTrainPopupHtml
  const hostileTrainHtml = buildTrainPopupHtml(
    {
      agencyId: 'renfe"><img src=x onerror=alert(1)>',
      lineCode: 'R1<script>',
      label: '"bad"',
      ageSec: 10,
      stopName: '<b>Stop</b>',
      platform: '1" onmouseover="x()',
      unit: { series: '<svg>', manufacturer: 'A&B' }
    },
    { name: '<script>op()</script>', attribution: 'Attr "1" & <2>' },
    'ref" onclick="evil()'
  );
  assert.equal(hostileTrainHtml.includes('<script>'), false);
  assert.equal(hostileTrainHtml.includes('<img src=x'), false);
  assert.equal(hostileTrainHtml.includes('onmouseover="x()'), false);
  assert.equal(hostileTrainHtml.includes('onclick="evil()'), false);
  assert.ok(hostileTrainHtml.includes('&lt;script&gt;op()&lt;/script&gt;'));
  assert.ok(hostileTrainHtml.includes('&lt;b&gt;Stop&lt;/b&gt;'));
  assert.ok(hostileTrainHtml.includes('Attr &quot;1&quot; &amp; &lt;2&gt;'));
  ok('buildTrainPopupHtml escapes hostile upstream HTML strings');

  // buildMoventisPopupHtml: live GPS, gps_extrapolated, estimated, fallback colors, escaping
  const liveMovHtml = buildMoventisPopupHtml(
    {
      agencyId: 'sagales',
      lineCode: 'e11.1',
      lineName: 'Mataró - Barcelona',
      agency: 'Sagalés',
      color: '#1d4ed8',
      isRealTime: true,
      isEstimated: false,
      stopName: 'Ronda Universitat',
      destination: 'Barcelona',
      nextStopEtaSec: 45,
      predictionAgeSec: 20,
      attribution: 'Sagalés live'
    },
    { attribution: 'Feed fallback' }
  );
  assert.ok(liveMovHtml.includes('map-popup-status-badge live'));
  assert.ok(liveMovHtml.includes('GPS en temps real'));
  assert.ok(liveMovHtml.includes('Últim GPS fa'));
  assert.ok(liveMovHtml.includes('menys d’1 min'));
  assert.ok(liveMovHtml.includes('--line-color:#1d4ed8;'));
  assert.ok(liveMovHtml.includes('Cap a Ronda Universitat'));
  assert.ok(liveMovHtml.includes('Sagalés live'));
  assert.ok(liveMovHtml.includes('data-open-rail-line="sagales:e11.1"'));

  const extrapMovHtml = buildMoventisPopupHtml(
    {
      agencyId: 'sagales',
      lineCode: 'e11.2',
      isRealTime: false,
      isEstimated: true,
      positionSource: 'gps_extrapolated',
      color: 'javascript:alert(1)',
      nextStopEtaSec: 185,
      predictionAgeSec: 120
    },
    { attribution: 'Feed attribution' }
  );
  assert.ok(extrapMovHtml.includes('map-popup-status-badge ghost'));
  assert.ok(extrapMovHtml.includes('Posició estimada'));
  assert.ok(extrapMovHtml.includes('Últim GPS fa'));
  assert.ok(extrapMovHtml.includes('últim GPS real rebut'));
  assert.ok(extrapMovHtml.includes('--line-color:#007a5a;'), 'invalid color falls back to #007a5a');
  assert.ok(extrapMovHtml.includes('3 min'));
  assert.ok(extrapMovHtml.includes('2 min'));
  assert.ok(extrapMovHtml.includes('Feed attribution'));

  const estMovHtml = buildMoventisPopupHtml(
    {
      agencyId: 'moventis',
      lineCode: 'C10',
      isRealTime: false,
      isEstimated: true,
      nextStopEtaSec: NaN,
      predictionAgeSec: NaN
    },
    null
  );
  assert.ok(estMovHtml.includes('Previsió de fa'));
  assert.ok(estMovHtml.includes('no és una posició GPS'));
  assert.ok(estMovHtml.includes('>--<'));

  // Hostile escaping in buildMoventisPopupHtml
  const hostileMovHtml = buildMoventisPopupHtml(
    {
      agencyId: 'moventis',
      lineCode: 'C10<script>',
      lineName: '<img src=x onerror=1>',
      agency: 'Op & "Co"',
      stopName: '<b>Next</b>',
      destination: 'Dest "A" <B>',
      attribution: '<svg onload=1>',
      lineRef: 'mov:C10" onclick="x()'
    },
    null
  );
  assert.equal(hostileMovHtml.includes('<script>'), false);
  assert.equal(hostileMovHtml.includes('<img src=x'), false);
  assert.equal(hostileMovHtml.includes('<svg onload=1>'), false);
  assert.equal(hostileMovHtml.includes('onclick="x()'), false);
  assert.ok(hostileMovHtml.includes('Op &amp; &quot;Co&quot;'));
  assert.ok(hostileMovHtml.includes('Dest &quot;A&quot; &lt;B&gt;'));
  ok('buildMoventisPopupHtml covers live GPS, extrapolated, estimated, fallbacks, and HTML escaping');
}

// ---------------------------------------------------------------------------
// 4. pathCrossesBounds, trainCounts, fleetCounts, setOperatorNames, renderLegendNow
// ---------------------------------------------------------------------------
function testBoundsCountsAndLegend() {
  console.log('\n4. pathCrossesBounds, trainCounts, fleetCounts, setOperatorNames, and renderLegendNow');
  const env = loadSandbox();
  const { L, pathCrossesBounds, NETWORK_LEGEND_MAX } = env;

  const view = L.latLngBounds([41.50, 2.40], [41.56, 2.46]);

  // Invalid inputs
  assert.equal(pathCrossesBounds(null, view), false);
  assert.equal(pathCrossesBounds({}, view), false);
  assert.equal(pathCrossesBounds(L.polyline([]), view), false);

  // Completely outside
  assert.equal(pathCrossesBounds(L.polyline([[41.00, 1.00], [41.10, 1.10]]), view), false);

  // Bounding box overlaps viewport, but L-shaped path stays strictly outside viewport!
  const lShapedOutside = L.polyline([
    [41.48, 2.38],
    [41.58, 2.38], // goes north strictly west of view (2.38 < 2.40)
    [41.58, 2.48]  // goes east strictly north of view (41.58 > 41.56)
  ]);
  assert.equal(view.intersects(lShapedOutside.getBounds()), true, 'sanity: bbox intersects view');
  assert.equal(pathCrossesBounds(lShapedOutside, view), false, 'Liang-Barsky rejects path whose bbox overlaps but segments miss');

  // Vertex inside bounds
  assert.equal(pathCrossesBounds(L.polyline([[41.45, 2.35], [41.53, 2.43]]), view), true);

  // Both endpoints outside, segment cuts straight across viewport
  assert.equal(pathCrossesBounds(L.polyline([[41.53, 2.35], [41.53, 2.50]]), view), true);

  // Multi-part polyline where only second part crosses bounds
  const multiPart = L.polyline([
    [[41.00, 1.00], [41.10, 1.10]],
    [[41.52, 2.35], [41.52, 2.50]]
  ]);
  assert.equal(pathCrossesBounds(multiPart, view), true);
  ok('pathCrossesBounds handles invalid inputs, bbox-only false positives, inside vertices, crossing segments, and multi-part paths');

  // trainCounts
  const nm = new env.NetworkMap('network-map-container');
  assert.deepEqual(JSON.parse(JSON.stringify(nm.trainCounts())), { total: 0, stale: 0, available: false });

  nm.applyTrains({
    enabled: true,
    bbox: [41.0, 2.0, 42.0, 3.0],
    trains: [
      { id: 'T1', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.53, lon: 2.44, stale: false },
      { id: 'T2', agencyId: 'renfe_rodalies', lineCode: 'R1', lat: 41.54, lon: 2.45, stale: true },
      { id: 'T3', agencyId: 'fgc', lineCode: 'S1', lat: 41.55, lon: 2.46, stale: true },
      { id: 'BAD', agencyId: 'fgc', lineCode: 'S1', lat: NaN, lon: 2.46, stale: false }
    ]
  });
  assert.deepEqual(
    JSON.parse(JSON.stringify(nm.trainCounts())),
    { total: 3, stale: 2, available: true, inView: true },
    'trainCounts reports visible total, stale count, and inView flag'
  );

  nm.setLineFilter('op:renfe_rodalies');
  assert.deepEqual(
    JSON.parse(JSON.stringify(nm.trainCounts())),
    { total: 2, stale: 1, available: true, inView: true },
    'trainCounts respects operator filter'
  );

  nm.setLineFilter('op:mataro');
  assert.deepEqual(
    JSON.parse(JSON.stringify(nm.trainCounts())),
    { total: 0, stale: 0, available: true },
    'trainCounts returns zero when trains are hidden by Mataró-only filter'
  );
  nm.setLineFilter('all');
  ok('trainCounts accurately tracks total, stale, available, inView, and filter gating');

  // fleetCounts
  nm.setLineCatalog([
    { code: 'L1', name: 'Line 1', color: '#009485' },
    { code: 'L2', name: 'Line 2', color: '#ef4444' }
  ]);
  nm.loadLineGeometry('L1', { color: '#009485', coords: [[41.52, 2.42], [41.54, 2.44]] });
  nm.loadLineGeometry('L2', { color: '#ef4444', coords: [[41.52, 2.43], [41.55, 2.45]] });

  nm.applyLineVehicles('L1', [
    { vehicleId: '2681', lineCode: 'L1', lat: 41.53, lon: 2.43 },
    { vehicleId: '2682', lineCode: 'L1', lat: 41.531, lon: 2.431, isEstimated: true },
    { vehicleId: 'EST_1', lineCode: 'L1', lat: 41.532, lon: 2.432 }
  ]);
  nm.applyLineVehicles('L2', [
    { vehicleId: '2683', lineCode: 'L2', lat: 41.54, lon: 2.44 },
    { vehicleId: '2684', lineCode: 'L2', lat: 41.541, lon: 2.441, isGhostVehicle: true }
  ]);
  nm.applyMoventis({
    enabled: true,
    vehicles: [
      { id: 'M1', agencyId: 'moventis', lineCode: 'C10', lat: 41.53, lon: 2.43, isRealTime: true, isEstimated: false },
      { id: 'M2', agencyId: 'moventis', lineCode: 'C30', lat: 41.54, lon: 2.44, isRealTime: false, isEstimated: true }
    ]
  });

  // Visible: L1 (1 live, 2 est) + L2 (1 live, 1 est) + Moventis (1 live, 1 est) = 3 live, 4 est, 7 total
  assert.deepEqual(
    JSON.parse(JSON.stringify(nm.fleetCounts())),
    { live: 3, estimated: 4, total: 7 },
    'fleetCounts combines visible Mataró live/estimated/ghost buses with Moventis markers'
  );

  // Filter to L1 only: L2 excluded, Moventis cleared by filter
  nm.setLineFilter('L1');
  assert.deepEqual(
    JSON.parse(JSON.stringify(nm.fleetCounts())),
    { live: 1, estimated: 2, total: 3 },
    'fleetCounts excludes filtered-out Mataró lines and filtered-out Moventis markers'
  );
  nm.setLineFilter('all');
  ok('fleetCounts splits live vs estimated accurately across Mataró and Moventis with filters');

  // setOperatorNames & renderLegendNow: empty view, per-line mode, operator-grouped mode
  // Clear vehicle markers carried over from trainCounts/fleetCounts so these checks isolate route legends.
  nm.applyTrains(null);
  nm.applyMoventis(null);
  const legendHost = env.domElements.get('network-map-legend');
  nm.map.setZoomForTest(13);

  // Empty view (move viewport far away)
  nm.map.setBoundsForTest(40.00, 0.00, 40.10, 0.10);
  nm.renderLegendNow();
  assert.equal(legendHost.hidden, true, 'legend is hidden when no lines are in view');
  assert.equal(legendHost.children.length, 0);

  // Individual-line mode (<= NETWORK_LEGEND_MAX)
  nm.map.setBoundsForTest(41.50, 2.40, 41.56, 2.46);
  nm.setRailRoutes([
    { agencyId: 'renfe_rodalies', code: 'R1', mode: 'rail', color: '#38bdf8', path: [[41.53, 2.38], [41.53, 2.48]] },
    { agencyId: 'fgc', code: 'S1', mode: 'rail', color: '#f97316', path: [[41.00, 1.00], [41.05, 1.05]] } // out of view
  ]);
  nm.renderLegendNow();
  assert.equal(legendHost.hidden, false, 'legend is visible when lines are in view');
  assert.deepEqual(
    legendHost.children.map(c => c.textContent),
    ['L1', 'L2', 'R1'],
    'individual-line legend lists only visible in-view lines'
  );
  assert.equal(legendHost.children[0].children[0].style.background, '#009485');
  assert.equal(legendHost.children[2].children[0].style.background, '#38bdf8');

  // Operator-grouped mode (> NETWORK_LEGEND_MAX = 16)
  nm.setOperatorNames([
    { id: 'mataro', shortName: 'Mataró Bus', name: 'Mataró Bus Urbà' },
    { id: 'renfe_rodalies', name: 'Rodalies' }
    // 'fgc' intentionally omitted to verify raw id fallback
  ]);

  const manyRailRoutes = [];
  for (let i = 1; i <= 10; i++) {
    manyRailRoutes.push({
      agencyId: 'renfe_rodalies',
      code: `R${i}`,
      mode: 'rail',
      color: '#38bdf8',
      path: [[41.51 + i * 0.002, 2.41], [41.51 + i * 0.002, 2.45]]
    });
  }
  for (let i = 1; i <= 6; i++) {
    manyRailRoutes.push({
      agencyId: 'fgc',
      code: `S${i}`,
      mode: 'rail',
      color: '#f97316',
      path: [[41.51 + i * 0.003, 2.41], [41.51 + i * 0.003, 2.45]]
    });
  }
  // Total in view: 2 Mataró + 10 renfe_rodalies + 6 fgc = 18 > NETWORK_LEGEND_MAX (16)
  assert.ok(2 + manyRailRoutes.length > NETWORK_LEGEND_MAX);
  nm.setRailRoutes(manyRailRoutes);
  nm.renderLegendNow();

  assert.equal(legendHost.hidden, false);
  assert.deepEqual(
    legendHost.children.map(c => c.textContent),
    ['Mataró Bus · 2', 'Rodalies · 10', 'fgc · 6'],
    'operator-grouped legend uses shortName, name, and raw id fallback with counts'
  );

  // Zoomed-out (< 11): bus route polylines are hidden, but visible bus markers still populate the legend.
  nm.map.setZoomForTest(9);
  nm.applyLineVisibility();
  nm.setRailRoutes([
    { agencyId: 'renfe_rodalies', code: 'R1', mode: 'rail', color: '#38bdf8', path: [[41.53, 2.38], [41.53, 2.48]] },
    { agencyId: 'amb', code: 'B20', mode: 'bus', color: '#f59e0b', path: [[41.52, 2.41], [41.54, 2.45]] }
  ]);
  nm.applyMoventis({
    enabled: true,
    vehicles: [
      { id: 'AMB1', agencyId: 'amb', lineCode: 'B20', mode: 'bus', color: '#f59e0b', lat: 41.53, lon: 2.43, isRealTime: true, isEstimated: false },
      { id: 'OUT1', agencyId: 'sagales', lineCode: '302', mode: 'bus', color: '#0f172a', lat: 42.50, lon: 3.50, isRealTime: true, isEstimated: false }
    ]
  });
  nm.renderLegendNow();
  assert.deepEqual(
    legendHost.children.map(c => c.textContent),
    ['L1', 'L2', 'R1', 'B20'],
    'zoomed-out legend includes visible Mataró and regional bus markers even when bus polylines are hidden, and excludes out-of-view markers'
  );
  ok('setOperatorNames and renderLegendNow handle empty view, individual-line mode, operator-grouped mode, and zoomed-out bus markers');
}

// ---------------------------------------------------------------------------
// 5. Carried-bus staleness & coordinate helpers
// ---------------------------------------------------------------------------
function testCarriedBusAndCoordHelpers() {
  console.log('\n5. Carried-bus staleness & coordinate helpers');
  const env = loadSandbox(1_765_000_000_000);
  const {
    CARRIED_ENTRY_TTL_MS,
    isGhostBus,
    isStreamBlindBus,
    carriedEntryAgeMs,
    isCarriedEntryValid,
    normalizeCoords
  } = env;

  // isGhostBus
  assert.equal(isGhostBus(null), false);
  assert.equal(isGhostBus(undefined), false);
  assert.equal(isGhostBus({ vehicleId: '2686' }), false);
  assert.equal(isGhostBus({ isGhostVehicle: true }), true);
  assert.equal(isGhostBus({ isTheoretical: true }), true);
  assert.equal(isGhostBus({ vehicleId: 'EST_42' }), true);
  ok('isGhostBus identifies ghost, theoretical, and EST_ vehicles');

  // isStreamBlindBus
  assert.equal(isStreamBlindBus(null), false);
  assert.equal(isStreamBlindBus({ vehicleId: '2686', isEstimated: false }), false);
  assert.equal(isStreamBlindBus({ vehicleId: '2686', isEstimated: true }), true);
  assert.equal(isStreamBlindBus({ isGhostVehicle: true, isEstimated: false }), true);
  assert.equal(isStreamBlindBus({ vehicleId: 'EST_1' }), true);
  ok('isStreamBlindBus identifies ghosts and dead-reckoned estimated buses');

  // carriedEntryAgeMs
  assert.equal(carriedEntryAgeMs({ lastUpdate: 1700000000000 }), 1700000000000);
  assert.equal(carriedEntryAgeMs({ lastSeen: 1700000001000 }), 1700000001000);
  assert.equal(carriedEntryAgeMs({ observedAt: '2026-12-17T10:00:00Z' }), Date.parse('2026-12-17T10:00:00Z'));
  assert.equal(carriedEntryAgeMs({ recordedAt: '2026-12-17T10:05:00Z' }), Date.parse('2026-12-17T10:05:00Z'));
  assert.equal(carriedEntryAgeMs({ timestamp: 1700000002000 }), 1700000002000);
  assert.equal(Number.isNaN(carriedEntryAgeMs({})), true);
  assert.equal(Number.isNaN(carriedEntryAgeMs({ lastUpdate: '' })), true);
  assert.equal(Number.isNaN(carriedEntryAgeMs({ lastUpdate: null })), true);
  assert.equal(Number.isNaN(carriedEntryAgeMs({ lastUpdate: 'not-a-timestamp' })), true);
  assert.equal(Number.isNaN(carriedEntryAgeMs({ lastUpdate: Infinity })), true);
  ok('carriedEntryAgeMs parses numeric and ISO timestamps and returns NaN on malformed inputs');

  // isCarriedEntryValid (TTL boundary: 150,000 ms)
  assert.equal(CARRIED_ENTRY_TTL_MS, 150000);
  assert.equal(isCarriedEntryValid({ lastUpdate: env.clock.now - CARRIED_ENTRY_TTL_MS }), true, 'exact TTL boundary is still valid');
  assert.equal(isCarriedEntryValid({ lastUpdate: env.clock.now - CARRIED_ENTRY_TTL_MS - 1 }), false, '1 ms past TTL is expired');

  const validIso = new Date(env.clock.now - 60_000).toISOString();
  const expiredIso = new Date(env.clock.now - CARRIED_ENTRY_TTL_MS - 5000).toISOString();
  assert.equal(isCarriedEntryValid({ observedAt: validIso }), true, 'fresh ISO timestamp is valid');
  assert.equal(isCarriedEntryValid({ observedAt: expiredIso }), false, 'expired ISO timestamp is rejected');

  assert.equal(isCarriedEntryValid({ lastUpdate: 'garbage-date' }), true, 'malformed timestamp is kept rather than dropped');
  assert.equal(isCarriedEntryValid({}), true, 'missing timestamp is kept rather than dropped');
  ok('isCarriedEntryValid enforces CARRIED_ENTRY_TTL_MS and preserves malformed/missing timestamps');

  // normalizeCoords
  assert.deepEqual(JSON.parse(JSON.stringify(normalizeCoords(null))), []);
  assert.deepEqual(JSON.parse(JSON.stringify(normalizeCoords('invalid'))), []);
  assert.deepEqual(
    JSON.parse(JSON.stringify(normalizeCoords([
      [0, 0],
      [41.54, 2.44],
      { lat: 0, lon: 0 },
      { lat: 41.55, lon: 2.45 },
      null,
      undefined,
      [NaN, 2.4],
      { lat: 41.5, lon: Infinity },
      ['bad', 'coords']
    ]))),
    [
      [0, 0],
      [41.54, 2.44],
      [0, 0],
      [41.55, 2.45]
    ],
    'normalizeCoords preserves [0, 0] and object {lat, lon} while dropping invalid entries'
  );
  ok('normalizeCoords preserves zero coordinates and drops invalid points');
}

// ---------------------------------------------------------------------------
// Runner
// ---------------------------------------------------------------------------
console.log('Running network_map_vehicles_popups_test.js...');
testLiveVehicleUpdatesAndThemeTokens();
testHandleRouteClick();
testPopupBuildersAndFormatAge();
testBoundsCountsAndLegend();
testCarriedBusAndCoordHelpers();
console.log('\nAll network_map_vehicles_popups_test assertions passed.');
