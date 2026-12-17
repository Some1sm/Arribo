'use strict';

/**
 * test/network_map_initial_fetch_test.js
 *
 * Regression tests for batched Mataró bus-route geometry (/api/network/bus-routes?enc=1),
 * encoded polyline decoding in NetworkMap.loadLineGeometry, and gating initial
 * viewport-scoped /api/trains and /api/moventis fetches until after initial
 * fitToNetwork() settles (5 requests instead of 13, no duplicate 400ms refetch).
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(ROOT, rel), 'utf8');
const ok = (msg) => console.log(`  ✓ ${msg}`);

function encodePolyline5(pts) {
  let out = '';
  let prevLat = 0;
  let prevLon = 0;
  const encodeDelta = (v) => {
    let n = v << 1;
    if (v < 0) n = ~n;
    while (n >= 0x20) {
      out += String.fromCharCode((0x20 | (n & 0x1f)) + 63);
      n >>= 5;
    }
    out += String.fromCharCode(n + 63);
  };
  for (const [latF, lonF] of pts) {
    const lat = Math.round(latF * 1e5);
    const lon = Math.round(lonF * 1e5);
    encodeDelta(lat - prevLat);
    encodeDelta(lon - prevLon);
    prevLat = lat;
    prevLon = lon;
  }
  return out;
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
    return Number.isFinite(this.south) && Number.isFinite(this.west) &&
      Number.isFinite(this.north) && Number.isFinite(this.east);
  }
  getSouth() { return this.south; }
  getNorth() { return this.north; }
  getWest() { return this.west; }
  getEast() { return this.east; }
  getSouthWest() { return { lat: this.south, lng: this.west }; }
  getNorthEast() { return { lat: this.north, lng: this.east }; }
  extend(other) {
    if (!other || !other.isValid()) return this;
    return new MockBounds(
      Math.min(this.south, other.south),
      Math.min(this.west, other.west),
      Math.max(this.north, other.north),
      Math.max(this.east, other.east)
    );
  }
  pad(ratio) {
    if (!this.isValid()) return this;
    const dLat = (this.north - this.south) * ratio;
    const dLon = (this.east - this.west) * ratio;
    return new MockBounds(this.south - dLat, this.west - dLon, this.north + dLat, this.east + dLon);
  }
  intersects(other) {
    if (!this.isValid() || !other || !other.isValid()) return false;
    return !(other.east < this.west || other.west > this.east || other.north < this.south || other.south > this.north);
  }
}

function createHarness() {
  class BaseCanvas {
    constructor(options = {}) { this.options = { ...options }; this._layers = new Set(); }
    _addLayer(l) { this._layers.add(l); }
    _removeLayer(l) { this._layers.delete(l); }
    _updatePath() {}
    _redraw() {}
  }
  BaseCanvas.extend = function extend(proto) {
    class SubCanvas extends BaseCanvas {}
    Object.assign(SubCanvas.prototype, proto);
    return SubCanvas;
  };

  class MockLayerGroup {
    constructor() { this._layers = new Set(); this._map = null; }
    addTo(map) { this._map = map; map.addLayer(this); return this; }
    addLayer(layer) { this._layers.add(layer); return this; }
    removeLayer(layer) { this._layers.delete(layer); return this; }
    hasLayer(layer) { return this._layers.has(layer); }
    clearLayers() { this._layers.clear(); return this; }
    getBounds() {
      let b = null;
      for (const layer of this._layers) {
        const lb = typeof layer.getBounds === 'function' ? layer.getBounds() : null;
        if (lb && lb.isValid()) b = b ? b.extend(lb) : new MockBounds(lb.south, lb.west, lb.north, lb.east);
      }
      return b || new MockBounds(NaN, NaN, NaN, NaN);
    }
  }

  class MockPolyline {
    constructor(latlngs, options = {}) {
      this._latlngs = latlngs.map(p => ({ lat: Number(p[0]), lng: Number(p[1]) }));
      this.options = { ...options };
      this._bounds = MockBounds.fromPoints(this._latlngs);
    }
    addTo(group) { group.addLayer(this); return this; }
    getBounds() { return this._bounds; }
    getLatLngs() { return this._latlngs; }
  }

  class MockCircleMarker {
    constructor(latlng, options = {}) {
      this._latlng = { lat: Number(latlng[0]), lng: Number(latlng[1]) };
      this.options = { ...options };
    }
    addTo(group) { group.addLayer(this); return this; }
    bindPopup() { return this; }
    getPopup() { return null; }
    isPopupOpen() { return false; }
    setPopupContent() { return this; }
    setLatLng(ll) { this._latlng = { lat: Number(ll[0]), lng: Number(ll[1]) }; return this; }
    getLatLng() { return this._latlng; }
    setStyle(s) { Object.assign(this.options, s); return this; }
    on() { return this; }
  }

  class MockMap {
    constructor() {
      this._handlers = new Map();
      this._layers = new Set();
      this._zoom = 13;
      // Initial hardcoded Mataró viewport before fitToNetwork()
      this._bounds = new MockBounds(41.52, 2.42, 41.56, 2.46);
      this.fitBoundsCalls = [];
    }
    setView(_center, zoom) { this._zoom = zoom; return this; }
    getZoom() { return this._zoom; }
    getBounds() { return this._bounds; }
    getContainer() { return elements.get('network-map-container'); }
    addLayer(l) { this._layers.add(l); return this; }
    removeLayer(l) { this._layers.delete(l); return this; }
    hasLayer(l) { return this._layers.has(l); }
    createPane() { return { style: {} }; }
    invalidateSize() {}
    on(ev, fn) {
      for (const name of String(ev).split(/\s+/)) {
        if (!name) continue;
        if (!this._handlers.has(name)) this._handlers.set(name, []);
        this._handlers.get(name).push(fn);
      }
      return this;
    }
    fire(ev) {
      for (const fn of this._handlers.get(ev) || []) fn();
    }
    fitBounds(bounds, opts) {
      this.fitBoundsCalls.push({ bounds, opts });
      this._bounds = new MockBounds(bounds.south, bounds.west, bounds.north, bounds.east);
      this.fire('moveend');
      return this;
    }
  }

  const L = {
    Canvas: BaseCanvas,
    canvas: (opts) => new BaseCanvas(opts),
    map: () => new MockMap(),
    tileLayer: () => ({ addTo() { return this; } }),
    featureGroup: () => new MockLayerGroup(),
    layerGroup: () => new MockLayerGroup(),
    polyline: (pts, opts) => new MockPolyline(pts, opts),
    circleMarker: (ll, opts) => new MockCircleMarker(ll, opts),
    latLngBounds: (sw, ne) => new MockBounds(sw.lat, sw.lng, ne.lat, ne.lng),
  };

  function makeEl(id) {
    return {
      id,
      innerHTML: '',
      textContent: '',
      hidden: false,
      style: {},
      dataset: {},
      children: [],
      classList: {
        _set: new Set(),
        add(c) { this._set.add(c); },
        remove(c) { this._set.delete(c); },
        toggle(c, f) { if (f) this._set.add(c); else this._set.delete(c); },
        contains(c) { return this._set.has(c); }
      },
      setAttribute() {},
      getAttribute() { return null; },
      appendChild(child) { this.children.push(child); return child; },
      addEventListener() {},
      closest() { return null; },
      querySelectorAll() { return []; },
      querySelector() { return null; },
    };
  }

  const elements = new Map([
    ['network-map-container', makeEl('network-map-container')],
    ['network-map-legend', makeEl('network-map-legend')],
    ['network-map-fleet-badge', makeEl('network-map-fleet-badge')],
    ['network-map-trains-toggle', makeEl('network-map-trains-toggle')],
  ]);

  const document = {
    hidden: false,
    documentElement: makeEl('html'),
    body: makeEl('body'),
    getElementById(id) { return elements.get(id) || null; },
    createElement(tag) { return makeEl(tag); },
    addEventListener() {},
    querySelectorAll() { return []; },
  };

  const sandbox = {
    console,
    Math,
    Date,
    Set,
    Map,
    Array,
    Object,
    Number,
    String,
    Boolean,
    RegExp,
    Error,
    JSON,
    Promise,
    URLSearchParams,
    encodeURIComponent,
    decodeURIComponent,
    setTimeout,
    clearTimeout,
    requestAnimationFrame: () => 0,
    cancelAnimationFrame: () => {},
    L,
    document,
    getComputedStyle: () => ({ getPropertyValue: () => '' }),
    navigator: {},
    localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
    ResizeObserver: undefined,
    fetch: async () => { throw new Error('fetch not stubbed'); },
    TransitMap: class TransitMap {
      constructor(containerId) {
        this.containerId = containerId;
        this.busMarkersMap = new Map();
        this.initMap();
      }
      updateTileLayer() {}
      setupResizeObserver() {}
      setTheme() {}
      setLineCatalog() {}
      snapToPolyline(lat, lon) { return { lat, lon, idx: 0 }; }
      getBusPinPopupHtml() { return ''; }
    },
    createVehicleCanvas: (opts) => new BaseCanvas(opts),
    busColorForLine: () => '#009485',
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  const transitUtilsOverrides = {
    serviceArea: () => ({ center: [41.54, 2.44], zoom: 13 }),
    isRailLineId: (id) => String(id).includes(':'),
    escapeHtml: (s) => String(s ?? ''),
    getLineColor: (code) => ({ L1: '#e11d48', L2: '#2563eb' }[code] || '#009485'),
  };

  vm.createContext(sandbox);
  vm.runInContext(read('public/js/utils.js'), sandbox, { filename: 'public/js/utils.js' });
  sandbox.TransitUtils = { ...sandbox.TransitUtils, ...transitUtilsOverrides };
  vm.runInContext(read('public/js/networkMap.js'), sandbox, { filename: 'networkMap.js' });
  const appSrc = read('public/js/app.js')
    .replace(/window\.addEventListener\('DOMContentLoaded'[\s\S]*$/, 'window.TransitApp = TransitApp;\n');
  vm.runInContext(appSrc, sandbox, { filename: 'app.js' });

  return { sandbox, elements };
}

function makeBusRoutesFixture() {
  const colors = ['#e11d48', '#2563eb', '#16a34a', '#d97706', '#7c3aed', '#0891b2', '#db2777', '#65a30d'];
  return Array.from({ length: 8 }, (_, i) => {
    const n = i + 1;
    const baseLat = 41.530 + i * 0.003;
    const baseLon = 2.430 + i * 0.004;
    const primary = [[baseLat, baseLon], [baseLat + 0.01, baseLon + 0.012]];
    const secondary = [[baseLat + 0.01, baseLon + 0.012], [baseLat + 0.002, baseLon + 0.001]];
    return {
      id: String(n),
      code: `L${n}`,
      name: `Línia ${n}`,
      color: colors[i],
      enc: encodePolyline5(primary),
      secondaryEnc: encodePolyline5(secondary),
    };
  });
}

function makeVehiclesFixture() {
  return Array.from({ length: 8 }, (_, i) => {
    const n = i + 1;
    return {
      id: String(n),
      code: `L${n}`,
      activeBuses: [{
        vehicleId: `260${n}`,
        lineId: String(n),
        lat: 41.535 + i * 0.002,
        lon: 2.435 + i * 0.002,
        isEstimated: n % 2 === 0,
      }],
    };
  });
}

async function testEncodedAndRawGeometryDecoding() {
  const { sandbox } = createHarness();
  const map = new sandbox.NetworkMap('network-map-container');
  const fixture = makeBusRoutesFixture();
  map.setLineCatalog(fixture.map(l => ({ id: l.id, code: l.code, name: l.name, color: l.color })));

  // Load 7 lines via enc/secondaryEnc and 1 line via raw coords/secondaryCoords
  for (let i = 0; i < 7; i++) {
    map.loadLineGeometry(fixture[i].code, fixture[i]);
  }
  map.loadLineGeometry('L8', {
    id: '8',
    code: 'L8',
    name: 'Línia 8',
    color: '#65a30d',
    coords: [[41.551, 2.458], [41.561, 2.470]],
    secondaryCoords: [[41.561, 2.470], [41.553, 2.459]],
  });

  assert.equal(map.lineGeometries.size, 8, 'all 8 Mataró lines should be stored');
  assert.equal(map.lineLayers.size, 8, 'all 8 Mataró line layers should be drawn');
  const g1 = map.lineGeometries.get('L1');
  assert.equal(g1.primary.length, 2, 'decoded primary polyline should have 2 points');
  assert.equal(g1.secondary.length, 2, 'decoded secondary polyline should have 2 points');
  assert.ok(Math.abs(g1.primary[0][0] - 41.530) < 1e-4, 'decoded lat matches within 1e-4');
  assert.ok(Math.abs(g1.primary[0][1] - 2.430) < 1e-4, 'decoded lon matches within 1e-4');

  // At city zoom (zoom >= 11), Mataró bus polylines attach to routeLayer with valid bounds.
  map.map.setView([41.54, 2.44], 13);
  map.applyLineVisibility();
  const routeBounds = map.routeLayer.getBounds();
  assert.ok(routeBounds.isValid(), 'routeLayer bounds must be valid across all 8 lines');
  assert.ok(routeBounds.getNorth() > 41.56, 'routeLayer bounds should include L8');
  assert.ok(routeBounds.getSouth() < 41.531, 'routeLayer bounds should include L1');
  ok('loadLineGeometry decodes enc/secondaryEnc via decodePolyline5 and keeps raw coords compatibility');
}

async function testInitialRevealRequestCountAndViewportGating() {
  const { sandbox, elements } = createHarness();
  const busRoutes = makeBusRoutesFixture();
  const vehicles = makeVehiclesFixture();
  const calls = [];

  sandbox.fetch = async (url) => {
    const u = String(url);
    calls.push({ url: u, at: Date.now() });
    if (u.startsWith('/api/network/rail-routes')) {
      return { ok: true, json: async () => ({ success: true, lines: [] }) };
    }
    if (u.startsWith('/api/network/bus-routes')) {
      return { ok: true, json: async () => ({ success: true, lines: busRoutes }) };
    }
    if (u === '/api/network/vehicles') {
      return { ok: true, json: async () => ({ success: true, lines: vehicles }) };
    }
    if (u.startsWith('/api/trains')) {
      return { ok: true, json: async () => ({ enabled: true, trains: [] }) };
    }
    if (u.startsWith('/api/moventis')) {
      return { ok: true, json: async () => ({ enabled: true, vehicles: [] }) };
    }
    throw new Error(`Unexpected fetch URL: ${u}`);
  };

  const app = Object.create(sandbox.TransitApp.prototype);
  app.isTabVisible = true;
  app.availableLines = busRoutes.map(l => ({ id: l.id, code: l.code, name: l.name, color: l.color }));
  app.catalogAllLines = [];
  app.landingFilter = 'all';
  app.networkMapSeq = 0;
  app.networkTrainsSeq = 0;
  app.catalogOperators = () => [];
  app.readNetworkMapFilter = () => null;
  app.setupNetworkMapFullscreen = () => {};
  app.renderNetworkTrainToggle = () => {};
  app.startNetworkMapTimer = () => {};
  app.startAnimationLoop = () => {};

  app.ensureNetworkMap();

  // Wait past the 400ms moveend debounce window to verify no duplicate refetch fires.
  await new Promise(r => setTimeout(r, 550));

  const urls = calls.map(c => c.url);
  assert.equal(calls.length, 5, `expected exactly 5 initial reveal requests, got ${calls.length}: ${JSON.stringify(urls)}`);
  assert.equal(urls.filter(u => u.startsWith('/api/line/')).length, 0, 'must not issue any /api/line/:id requests');
  assert.equal(urls.filter(u => u === '/api/network/rail-routes?enc=1').length, 1, 'expected 1 rail-routes request');
  assert.equal(urls.filter(u => u === '/api/network/bus-routes?enc=1').length, 1, 'expected 1 bus-routes request');
  assert.equal(urls.filter(u => u === '/api/network/vehicles').length, 1, 'expected 1 vehicles request');

  const trainCalls = urls.filter(u => u.startsWith('/api/trains'));
  const movCalls = urls.filter(u => u.startsWith('/api/moventis'));
  assert.equal(trainCalls.length, 1, `expected 1 /api/trains request on initial reveal, got ${trainCalls.length}`);
  assert.equal(movCalls.length, 1, `expected 1 /api/moventis request on initial reveal, got ${movCalls.length}`);

  // Verify the initial trains/moventis requests used the FITTED bounds, not the initial [41.52..41.56] bounds.
  const initialDefaultBbox = '41.5080,2.4080,41.5720,2.4720';
  assert.ok(!trainCalls[0].includes(initialDefaultBbox), 'trains bbox should reflect fitted bounds, not pre-fit default');
  assert.ok(!movCalls[0].includes(initialDefaultBbox), 'moventis bbox should reflect fitted bounds, not pre-fit default');
  assert.equal(app.networkMap.lineGeometries.size, 8, 'all 8 bus lines should be loaded');
  assert.equal(app.networkMap.busesByLine.size, 8, 'all 8 bus lines should have vehicles applied');
  ok('initial reveal issues 5 requests (0 /api/line/:id, 1 trains, 1 moventis against fitted bounds, no 400ms duplicate)');

  // Subsequent user pan/zoom MUST still trigger debounced refreshNetworkTrains after 400ms.
  const beforePan = calls.length;
  app.networkMap.map._bounds = new MockBounds(41.35, 2.10, 41.45, 2.25);
  app.networkMap.map.fire('moveend');
  await new Promise(r => setTimeout(r, 500));
  const afterPanUrls = calls.slice(beforePan).map(c => c.url);
  assert.equal(afterPanUrls.filter(u => u.startsWith('/api/trains')).length, 1, 'user pan should trigger 1 /api/trains refetch');
  assert.equal(afterPanUrls.filter(u => u.startsWith('/api/moventis')).length, 1, 'user pan should trigger 1 /api/moventis refetch');
  ok('subsequent user pan/zoom still triggers 400ms debounced refreshNetworkTrains');

  // Landing filter tab switch MUST call fitToNetwork, update badge, and trigger debounced viewport refetch.
  const beforeFilter = calls.length;
  const beforeFitCount = app.networkMap.map.fitBoundsCalls.length;
  app.landingFilter = '3';
  app.applyLandingFilterToNetworkMap();
  assert.equal(app.networkMap.map.fitBoundsCalls.length, beforeFitCount + 1, 'filter switch should call fitToNetwork');
  assert.ok(elements.get('network-map-fleet-badge').textContent.includes('L3'), 'badge should update to L3');
  await new Promise(r => setTimeout(r, 500));
  const afterFilterUrls = calls.slice(beforeFilter).map(c => c.url);
  assert.equal(afterFilterUrls.filter(u => u.startsWith('/api/trains')).length, 1, 'filter switch should trigger /api/trains refetch');
  assert.equal(afterFilterUrls.filter(u => u.startsWith('/api/moventis')).length, 1, 'filter switch should trigger /api/moventis refetch');
  ok('landing filter switch still re-frames, updates badge, and refreshes viewport trains/moventis');
}

async function testSlowOrFailingFeedsDoNotBlockMataroBuses() {
  const { sandbox } = createHarness();
  const busRoutes = makeBusRoutesFixture();
  const vehicles = makeVehiclesFixture();
  let resolveSlowTrains;
  const slowTrainsPromise = new Promise(r => { resolveSlowTrains = r; });

  sandbox.fetch = async (url) => {
    const u = String(url);
    if (u.startsWith('/api/network/rail-routes')) return { ok: true, json: async () => ({ success: true, lines: [] }) };
    if (u.startsWith('/api/network/bus-routes')) return { ok: true, json: async () => ({ success: true, lines: busRoutes }) };
    if (u === '/api/network/vehicles') return { ok: true, json: async () => ({ success: true, lines: vehicles }) };
    if (u.startsWith('/api/trains')) return slowTrainsPromise;
    if (u.startsWith('/api/moventis')) throw new Error('network down');
    throw new Error(`Unexpected fetch URL: ${u}`);
  };

  const app = Object.create(sandbox.TransitApp.prototype);
  app.isTabVisible = true;
  app.availableLines = busRoutes.map(l => ({ id: l.id, code: l.code, name: l.name, color: l.color }));
  app.catalogAllLines = [];
  app.landingFilter = 'all';
  app.networkMapSeq = 0;
  app.networkTrainsSeq = 0;
  app.catalogOperators = () => [];
  app.readNetworkMapFilter = () => null;
  app.setupNetworkMapFullscreen = () => {};
  app.renderNetworkTrainToggle = () => {};
  app.startNetworkMapTimer = () => {};
  app.startAnimationLoop = () => {};

  app.ensureNetworkMap();
  // Give bus-routes + vehicles microtasks time to resolve while /api/trains is still pending
  await new Promise(r => setTimeout(r, 50));

  assert.equal(app.networkMap.lineGeometries.size, 8, 'Mataró bus routes must render while /api/trains is still pending');
  assert.equal(app.networkMap.busesByLine.size, 8, 'Mataró bus pins must render while /api/trains is still pending');
  assert.ok(app.networkMap.hasFittedNetworkBounds, 'fitToNetwork must run before slow /api/trains resolves');

  resolveSlowTrains({ ok: false, status: 503 });
  await new Promise(r => setTimeout(r, 50));
  ok('slow or failing /api/trains and /api/moventis never block Mataró bus routes or pins');
}

(async () => {
  console.log('🧪 Testing batched bus-route geometry and initial viewport fetch gating...');
  await testEncodedAndRawGeometryDecoding();
  await testInitialRevealRequestCountAndViewportGating();
  await testSlowOrFailingFeedsDoNotBlockMataroBuses();
  console.log('🎉 ALL INITIAL NETWORK MAP FETCH TESTS PASSED!');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
