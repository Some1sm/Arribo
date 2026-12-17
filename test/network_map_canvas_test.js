'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');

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
      this.redrawCount = 0;
      this.updateCircleCalls = 0;
    }

    _addLayer(layer) {
      this._layers.add(layer);
    }

    _removeLayer(layer) {
      this._layers.delete(layer);
    }

    _updatePath(_layer) {
      this._dirty = true;
    }

    _redraw() {
      this.redrawCount++;
      this._drawing = true;
      for (const layer of this._layers) {
        if (typeof this._updateCircle === 'function') {
          this.updateCircleCalls++;
          this._updateCircle(layer);
        }
      }
      this._drawing = false;
    }

    flushFrame() {
      if (!this._dirty) return;
      this._dirty = false;
      this._redraw();
    }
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
      if (this._map) {
        layer._onAddToMap(this._map);
      }
      return this;
    }

    removeLayer(layer) {
      if (!this._layers.has(layer)) return this;
      this._layers.delete(layer);
      layer._onRemoveFromMap();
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
      return { isValid: () => false };
    }
  }

  class MockCircleMarker {
    constructor(latlng, options = {}) {
      this._latlng = { lat: Number(latlng[0]), lng: Number(latlng[1]) };
      this.options = { fill: true, stroke: true, ...options };
      this._radius = options.radius || 9;
      this._point = { x: 100, y: 100 };
      this._renderer = options.renderer || null;
      this._map = null;
      this._popupOpen = false;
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

    _empty() {
      return false;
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
      if (this._map && this._renderer && typeof this._renderer._updatePath === 'function') {
        this._renderer._updatePath(this);
      }
      return this;
    }

    setRadius(r) {
      this._radius = r;
      this.options.radius = r;
      if (this._map && this._renderer && typeof this._renderer._updatePath === 'function') {
        this._renderer._updatePath(this);
      }
      return this;
    }

    setStyle(style) {
      Object.assign(this.options, style);
      if (this._map && this._renderer && typeof this._renderer._updatePath === 'function') {
        this._renderer._updatePath(this);
      }
      return this;
    }

    bindPopup(fn, opts) {
      this._popupFn = fn;
      this._popupOpts = opts;
      return this;
    }

    isPopupOpen() {
      return this._popupOpen;
    }

    setPopupContent(html) {
      this._popupHtml = html;
      return this;
    }
  }

  class MockMap {
    constructor() {
      this._zoom = 13;
      this._handlers = new Map();
      this._layers = new Set();
      this._panes = { overlayPane: { style: { zIndex: '400' } } };
      this.removed = false;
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

    getBounds() {
      return {
        pad() { return this; },
        isValid: () => true,
        intersects: () => true
      };
    }

    setZoomForTest(z) {
      this._zoom = z;
      this.fire('zoomend', {});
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

    remove() {
      this.removed = true;
    }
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
      getLatLngs: () => pts,
      getBounds: () => ({ isValid: () => false })
    }),
    point: (x, y) => ({ x, y }),
    latLngBounds: () => ({ isValid: () => false, intersects: () => false })
  };

  return { L };
}

function loadFrontendSandbox() {
  const { L } = createLeafletHarness();
  let nextRafId = 1;
  const rafCallbacks = new Map();
  const cancelledRafIds = [];
  const observerInstances = [];
  const domElements = new Map();

  const makeEl = (id) => ({
    id,
    style: {},
    classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } },
    addEventListener() {},
    removeAttribute() {},
    setAttribute() {},
    querySelector: () => null,
    querySelectorAll: () => [],
    innerHTML: '',
    textContent: ''
  });

  domElements.set('network-map-container', makeEl('network-map-container'));
  domElements.set('landing-network-map-section', makeEl('landing-network-map-section'));

  class MockIntersectionObserver {
    constructor(cb, options) {
      this.cb = cb;
      this.options = options;
      this.observed = [];
      observerInstances.push(this);
    }
    observe(el) {
      this.observed.push(el);
    }
    disconnect() {}
    trigger(isIntersecting) {
      this.cb([{ isIntersecting }]);
    }
  }

  const documentMock = {
    hidden: false,
    documentElement: { getAttribute: () => 'dark' },
    getElementById: (id) => domElements.get(id) || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
    createElement: () => makeEl('')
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
    parseInt,
    parseFloat,
    isNaN,
    isFinite,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    performance: { now: () => Date.now() },
    requestAnimationFrame: (cb) => {
      const id = nextRafId++;
      rafCallbacks.set(id, cb);
      return id;
    },
    cancelAnimationFrame: (id) => {
      cancelledRafIds.push(id);
      rafCallbacks.delete(id);
    },
    IntersectionObserver: MockIntersectionObserver,
    ResizeObserver: undefined,
    L,
    document: documentMock,
    navigator: {},
    location: { hash: '', pathname: '/', search: '' },
    history: { pushState() {}, replaceState() {} },
    getComputedStyle: () => ({ getPropertyValue: () => '' })
  };
  const transitUtilsOverrides = {
    serviceArea: () => ({ center: [41.54, 2.44], zoom: 13 }),
    getTileLayerUrl: () => 'https://tiles.example/{z}/{x}/{y}.png',
    contrastInk: () => '#ffffff',
    escapeHtml: (s) => String(s ?? '')
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.addEventListener = () => {};

  const ctx = vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(ROOT, 'public/js/utils.js'), 'utf8'), ctx, { filename: 'public/js/utils.js' });
  sandbox.TransitUtils = { ...sandbox.TransitUtils, ...transitUtilsOverrides };
  for (const rel of ['public/js/map.js', 'public/js/networkMap.js', 'public/js/app.js']) {
    const code = fs.readFileSync(path.join(ROOT, rel), 'utf8');
    vm.runInContext(code, ctx, { filename: rel });
  }

  const exports = vm.runInContext('({ TransitMap, NetworkMap, TransitApp })', ctx);
  return {
    ...exports,
    sandbox,
    rafCallbacks,
    cancelledRafIds,
    observerInstances,
    flushOneRaf() {
      const first = rafCallbacks.entries().next();
      if (first.done) return false;
      const [id, cb] = first.value;
      rafCallbacks.delete(id);
      cb();
      return true;
    }
  };
}

function runTests() {
  console.log('🧪 Testing NetworkMap dedicated busCanvas renderer & animation guards...');

  const env = loadFrontendSandbox();
  const { NetworkMap, TransitApp, rafCallbacks, cancelledRafIds, observerInstances, flushOneRaf } = env;

  // 1. Separate vehicleCanvas and busCanvas assignments + custom busPane
  {
    const nm = new NetworkMap('network-map-container');
    assert.ok(nm.routeCanvas, 'routeCanvas should be initialized');
    assert.ok(nm.vehicleCanvas, 'vehicleCanvas should be initialized');
    assert.ok(nm.busCanvas, 'busCanvas should be initialized');
    assert.notEqual(nm.busCanvas, nm.vehicleCanvas, 'busCanvas must be distinct from vehicleCanvas');
    assert.notEqual(nm.busCanvas, nm.routeCanvas, 'busCanvas must be distinct from routeCanvas');

    const busPane = nm.map.getPane('busPane');
    assert.ok(busPane, 'dedicated busPane should be created on the map');
    assert.equal(String(busPane.style.zIndex), '410', 'busPane zIndex must be 410 (above overlayPane 400)');
    assert.equal(busPane.style.pointerEvents, 'none', 'busPane must keep pointer-events: none for click dispatch');
    assert.equal(nm.busCanvas.options.pane, 'busPane', 'busCanvas must render into busPane');

    nm.applyTrains({
      enabled: true,
      trains: [
        { id: 'T1', agencyId: 'renfe_rodalies', lineCode: 'R1', mode: 'rail', lat: 41.53, lon: 2.44, ageSec: 5 }
      ]
    });
    nm.applyMoventis({
      enabled: true,
      vehicles: [
        { id: 'M1', agencyId: 'moventis', lineCode: 'C10', mode: 'bus', lat: 41.54, lon: 2.45, isRealTime: true }
      ]
    });
    nm.setLineCatalog([{ code: 'L1', name: 'Line 1', color: '#009485' }]);
    nm.lineGeometries.set('L1', {
      color: '#009485',
      name: 'Line 1',
      primary: [[41.54, 2.44], [41.55, 2.45]],
      secondary: []
    });
    nm.busesByLine.set('L1', [
      { vehicleId: '2680', lineCode: 'L1', lat: 41.541, lon: 2.441, bearing: 90 }
    ]);
    nm.redrawLineBuses('L1');

    const trainEntry = nm.trainMarkers.get('T1');
    const movEntry = nm.movMarkers.get('M1');
    const busEntry = nm.busMarkersMap.get('L1|2680');

    assert.ok(trainEntry && movEntry && busEntry, 'all three marker types should be created');
    assert.equal(trainEntry.marker.options.renderer, nm.vehicleCanvas, 'train markers must use vehicleCanvas');
    assert.equal(movEntry.marker.options.renderer, nm.vehicleCanvas, 'Moventis markers must use vehicleCanvas');
    assert.equal(busEntry.marker.options.renderer, nm.busCanvas, 'Mataró bus markers must use busCanvas');

    // 2. Zoom redraws update both vehicleCanvas and busCanvas
    const vehRedrawsBefore = nm.vehicleCanvas.redrawCount;
    const busRedrawsBefore = nm.busCanvas.redrawCount;
    nm.map.setZoomForTest(10); // radius changes 9 -> 5
    assert.equal(trainEntry.marker._radius, 5, 'train radius updated on zoom');
    assert.equal(movEntry.marker._radius, 5, 'Moventis radius updated on zoom');
    assert.equal(busEntry.marker._radius, 5, 'Mataró bus radius updated on zoom');
    assert.equal(nm.vehicleCanvas.redrawCount, vehRedrawsBefore + 1, 'vehicleCanvas must redraw on zoom radius change');
    assert.equal(nm.busCanvas.redrawCount, busRedrawsBefore + 1, 'busCanvas must redraw on zoom radius change');

    // 3. Filtered-out Mataró lines stay in busMarkersMap, do not dirty busCanvas, and re-attach cleanly
    nm.busCanvas._dirty = false;
    nm.busCanvas.redrawCount = 0;
    nm.busCanvas.updateCircleCalls = 0;
    nm.setLineFilter('L2');
    assert.ok(nm.busMarkersMap.has('L1|2680'), 'filtered-out bus stays in busMarkersMap');
    assert.equal(nm.busLayer.hasLayer(busEntry.marker), false, 'filtered-out bus is detached from busLayer');
    busEntry.targetLat = 41.542;
    busEntry.targetLon = 2.442;
    nm.stepBusAnimation(100.0);
    nm.stepBusAnimation(100.016);
    nm.busCanvas.flushFrame();
    assert.equal(nm.busCanvas.redrawCount, 0, 'detached Mataró bus must not dirty busCanvas');
    assert.equal(nm.busCanvas.updateCircleCalls, 0, 'detached Mataró bus must not trigger _updateCircle');

    nm.setLineFilter('all');
    assert.equal(nm.busLayer.hasLayer(busEntry.marker), true, 'Mataró bus re-attaches cleanly when filter clears');

    // 4. destroy() clears canvas references
    nm.destroy();
    assert.equal(nm.map, null, 'map cleared on destroy');
    assert.equal(nm.busCanvas, null, 'busCanvas cleared on destroy');
    assert.equal(nm.vehicleCanvas, null, 'vehicleCanvas cleared on destroy');
    assert.equal(nm.routeCanvas, null, 'routeCanvas cleared on destroy');

    console.log('  ✓ separate busCanvas/vehicleCanvas assignments, busPane, zoom redraws, filter detach/re-attach, and destroy()');
  }

  // 5. Simulated 60-frame glide window with 3,500 stationary markers + 30 gliding Mataró buses
  {
    const nm = new NetworkMap('network-map-container');
    nm.setLineCatalog([{ code: 'L1', name: 'Line 1', color: '#009485' }]);

    const trains = [];
    for (let i = 0; i < 1500; i++) {
      trains.push({
        id: `T${i}`,
        agencyId: 'renfe_rodalies',
        lineCode: 'R1',
        mode: 'rail',
        lat: 41.4 + (i % 50) * 0.005,
        lon: 2.1 + Math.floor(i / 50) * 0.005,
        ageSec: 10
      });
    }
    const movs = [];
    for (let i = 0; i < 2000; i++) {
      movs.push({
        id: `M${i}`,
        agencyId: 'moventis',
        lineCode: 'C10',
        mode: 'bus',
        lat: 41.4 + (i % 50) * 0.005,
        lon: 2.1 + Math.floor(i / 50) * 0.005,
        isRealTime: true
      });
    }
    const mataroBuses = [];
    for (let i = 0; i < 30; i++) {
      mataroBuses.push({
        vehicleId: `26${String(i).padStart(2, '0')}`,
        lineCode: 'L1',
        lat: 41.54 + i * 0.0005,
        lon: 2.44 + i * 0.0005,
        bearing: 45
      });
    }

    nm.applyTrains({ enabled: true, trains });
    nm.applyMoventis({ enabled: true, vehicles: movs });
    nm.lineGeometries.set('L1', {
      color: '#009485',
      name: 'Line 1',
      primary: [[41.54, 2.44], [41.56, 2.46]],
      secondary: []
    });
    nm.busesByLine.set('L1', mataroBuses);
    nm.redrawLineBuses('L1');

    assert.equal(nm.trainMarkers.size, 1500, '1,500 train markers loaded');
    assert.equal(nm.movMarkers.size, 2000, '2,000 Moventis markers loaded');
    assert.equal(nm.busMarkersMap.size, 30, '30 Mataró bus markers loaded');

    // Reset counters after initial render and give each Mataró bus a glide target
    nm.vehicleCanvas._dirty = false;
    nm.vehicleCanvas.redrawCount = 0;
    nm.vehicleCanvas.updateCircleCalls = 0;
    nm.busCanvas._dirty = false;
    nm.busCanvas.redrawCount = 0;
    nm.busCanvas.updateCircleCalls = 0;

    for (const entry of nm.busMarkersMap.values()) {
      entry.targetLat = entry.marker.getLatLng().lat + 0.001;
      entry.targetLon = entry.marker.getLatLng().lng + 0.001;
    }

    const FRAMES = 60;
    for (let f = 0; f < FRAMES; f++) {
      nm.stepBusAnimation(1000 + f * (1 / 60));
      nm.vehicleCanvas.flushFrame();
      nm.busCanvas.flushFrame();
    }

    assert.equal(nm.vehicleCanvas.redrawCount, 0, 'stationary vehicleCanvas must incur 0 redraws during glide');
    assert.equal(nm.vehicleCanvas.updateCircleCalls, 0, 'stationary markers must incur 0 _updateCircle calls during glide');
    assert.equal(nm.busCanvas.redrawCount, FRAMES, 'busCanvas redraws once per glide frame');
    assert.equal(nm.busCanvas.updateCircleCalls, FRAMES * 30, 'busCanvas only redraws the 30 gliding Mataró buses');

    nm.destroy();
    console.log(`  ✓ 60-frame glide (3,500 stationary + 30 gliding): vehicleCanvas _updateCircle = 0 (vs ${FRAMES * 3530} shared), busCanvas _updateCircle = ${FRAMES * 30}`);
  }

  // 6. Animation visibility guards in TransitApp (startAnimationLoop, setupNetworkMapObserver, resumeNetworkMap)
  {
    const app = Object.create(TransitApp.prototype);
    app.isTabVisible = true;
    app.activeLineId = null;
    app.animFrameId = null;
    app.networkMapInView = true;
    let singleLineSteps = 0;
    let networkSteps = 0;
    app.mapController = { stepBusAnimation() { singleLineSteps++; return true; } };
    app.networkMap = { stepBusAnimation() { networkSteps++; return true; } };
    app.networkMapTimer = null;
    app.stopNetworkMapTimer = () => {};
    app.startNetworkMapTimer = () => {};
    app.refreshNetworkMap = () => {};
    app.ensureNetworkMap = () => {
      app.startNetworkMapTimer();
      app.startAnimationLoop();
      return app.networkMap;
    };

    // Landing page visible + in view -> networkMap steps
    app.startAnimationLoop();
    assert.ok(app.animFrameId !== null, 'rAF scheduled when landing network map is in view');
    assert.equal(flushOneRaf(), true, 'one rAF frame executes');
    assert.equal(networkSteps, 1, 'networkMap.stepBusAnimation runs when !activeLineId && networkMapInView');

    // Single-line view active -> networkMap must NOT step even if networkMapInView is still true
    app.activeLineId = 'L1';
    singleLineSteps = 0;
    networkSteps = 0;
    assert.equal(flushOneRaf(), true, 'rAF continues for active single-line view');
    assert.equal(singleLineSteps, 1, 'mapController.stepBusAnimation runs for active single-line view');
    assert.equal(networkSteps, 0, 'networkMap.stepBusAnimation is skipped while activeLineId is set');

    // IntersectionObserver firing inView=false while activeLineId is set must NOT cancel single-line rAF
    app.setupNetworkMapObserver();
    const obs = observerInstances[observerInstances.length - 1];
    assert.ok(obs, 'IntersectionObserver created');
    const activeRafId = app.animFrameId;
    obs.trigger(false);
    assert.equal(app.networkMapInView, false, 'networkMapInView updated to false');
    assert.equal(app.animFrameId, activeRafId, 'active single-line rAF must not be cancelled when landing section leaves view');

    // Return to landing page with networkMapInView=true -> resumeNetworkMap restarts animation loop
    app.activeLineId = null;
    app.networkMapInView = true;
    app.animFrameId = null;
    rafCallbacks.clear();
    app.resumeNetworkMap();
    assert.ok(app.animFrameId !== null, 'resumeNetworkMap restarts startAnimationLoop when networkMapInView is true');
    networkSteps = 0;
    assert.equal(flushOneRaf(), true, 'resumed rAF executes');
    assert.equal(networkSteps, 1, 'networkMap.stepBusAnimation resumes on landing page');

    // IntersectionObserver firing inView=false while !activeLineId cancels animFrameId immediately
    const landingRafId = app.animFrameId;
    const cancelCountBefore = cancelledRafIds.length;
    obs.trigger(false);
    assert.equal(app.animFrameId, null, 'animFrameId cleared immediately when landing map scrolls out of view');
    assert.equal(cancelledRafIds.length, cancelCountBefore + 1, 'cancelAnimationFrame called immediately');
    assert.equal(cancelledRafIds[cancelledRafIds.length - 1], landingRafId, 'cancelled the pending landing rAF id');

    console.log('  ✓ startAnimationLoop !activeLineId guard, immediate off-screen rAF cancellation, and resumeNetworkMap restart');
  }

  console.log('🎉 ALL NETWORK MAP CANVAS TESTS PASSED!');
}

runTests();
