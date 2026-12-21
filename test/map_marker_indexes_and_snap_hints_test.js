'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ROOT = path.join(__dirname, '..');
const MATARO_ROUTES = JSON.parse(
  fs.readFileSync(path.join(ROOT, 'data/cities/mataro/mataro_routes_full.json'), 'utf8')
);

function toPolyline(dirObj) {
  return (dirObj?.coords || []).map((p) => [Number(p.Latitude), Number(p.Longitude)]);
}

function loadMapSandbox() {
  let simNowMs = 1_700_000_000_000;
  const MockDate = class extends Date {
    constructor(...args) {
      if (args.length === 0) super(simNowMs);
      else super(...args);
    }
    static now() {
      return simNowMs;
    }
  };

  class BaseCanvas {
    constructor(options = {}) {
      this.options = { ...options };
      this._layers = new Set();
    }
    _addLayer(layer) { this._layers.add(layer); }
    _removeLayer(layer) { this._layers.delete(layer); }
    _updatePath() {}
  }
  BaseCanvas.extend = (proto) => {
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
      return this;
    }
    removeLayer(layer) {
      this._layers.delete(layer);
      return this;
    }
    hasLayer(layer) {
      return this._layers.has(layer);
    }
    clearLayers() {
      this._layers.clear();
      return this;
    }
    getBounds() {
      return { isValid: () => false };
    }
  }

  class MockMarker {
    constructor(latlng, options = {}) {
      this._latlng = { lat: Number(latlng[0]), lng: Number(latlng[1]) };
      this.options = { ...options };
      this._removed = false;
      this._popupOpen = false;
    }
    addTo(target) {
      if (target && typeof target.addLayer === 'function') {
        target.addLayer(this);
      }
      return this;
    }
    getLatLng() { return { ...this._latlng }; }
    setLatLng(latlng) {
      this._latlng = Array.isArray(latlng)
        ? { lat: Number(latlng[0]), lng: Number(latlng[1]) }
        : { lat: Number(latlng.lat), lng: Number(latlng.lng) };
      return this;
    }
    setStyle(style) {
      Object.assign(this.options, style);
      return this;
    }
    setRadius(r) {
      this.options.radius = r;
      return this;
    }
    setZIndexOffset() { return this; }
    bindPopup(fn, opts) {
      this._popupFn = fn;
      this._popupOpts = opts;
      return this;
    }
    isPopupOpen() { return this._popupOpen; }
    setPopupContent(html) { this._popupHtml = html; return this; }
    getElement() { return null; }
    on() { return this; }
  }

  class MockMap {
    constructor() {
      this._zoom = 13;
      this._layers = new Set();
      this._handlers = new Map();
      this._panes = { overlayPane: { style: { zIndex: '400' } } };
      this.removedLayers = [];
    }
    setView() { return this; }
    createPane(name) {
      const pane = { name, style: {} };
      this._panes[name] = pane;
      return pane;
    }
    getPane(name) { return this._panes[name]; }
    getZoom() { return this._zoom; }
    getBounds() {
      return {
        pad() { return this; },
        isValid: () => true,
        intersects: () => true
      };
    }
    getContainer() { return null; }
    on(ev, fn) {
      if (!this._handlers.has(ev)) this._handlers.set(ev, []);
      this._handlers.get(ev).push(fn);
      return this;
    }
    addLayer(layer) {
      this._layers.add(layer);
      return this;
    }
    removeLayer(layer) {
      this._layers.delete(layer);
      this.removedLayers.push(layer);
      return this;
    }
    hasLayer(layer) { return this._layers.has(layer); }
    remove() {}
  }

  const L = {
    Canvas: BaseCanvas,
    canvas: (opts) => new BaseCanvas(opts),
    map: () => new MockMap(),
    layerGroup: () => new MockLayerGroup(),
    featureGroup: () => new MockLayerGroup(),
    circleMarker: (latlng, opts) => new MockMarker(latlng, opts),
    marker: (latlng, opts) => new MockMarker(latlng, opts),
    divIcon: (opts) => opts,
    tileLayer: () => ({ addTo() { return this; }, remove() {} }),
    polyline: (pts, opts) => ({
      options: opts || {},
      getLatLngs: () => pts.map(([lat, lng]) => ({ lat, lng })),
      getBounds: () => ({ isValid: () => false })
    }),
    point: (x, y) => ({ x, y }),
    latLngBounds: () => ({ isValid: () => false, intersects: () => false })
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
    JSON,
    parseInt,
    parseFloat,
    isNaN,
    isFinite,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    performance: { now: () => simNowMs },
    L,
    navigator: {},
    document: {
      hidden: false,
      documentElement: { getAttribute: () => 'dark' },
      getElementById: () => null,
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener() {}
    },
    getComputedStyle: () => ({ getPropertyValue: () => '' })
  };
  const transitUtilsOverrides = {
    serviceArea: () => ({ center: [41.54, 2.44], zoom: 13 }),
    getTileLayerUrl: () => 'https://tiles.example/{z}/{x}/{y}.png',
    contrastInk: () => '#ffffff',
    esc: (s) => String(s ?? ''),
    escapeHtml: (s) => String(s ?? '')
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.loadSharedUtils(ctx);
  sandbox.TransitUtils = { ...sandbox.TransitUtils, ...transitUtilsOverrides };
  fl.loadMap(ctx);
  fl.loadNetworkMap(ctx);
  const { TransitMap, NetworkMap } = vm.runInContext('({ TransitMap, NetworkMap })', ctx);
  return {
    TransitMap,
    NetworkMap,
    L,
    advanceMs(ms) { simNowMs += ms; },
    getNowMs() { return simNowMs; }
  };
}

function runTests() {
  console.log('🧪 Testing TransitMap marker indexing and NetworkMap snap hints & per-line key index...');

  const env = loadMapSandbox();
  const { TransitMap, NetworkMap, L } = env;

  // 1. TransitMap.updateBusMarkers: O(B) physical-ID indexing (no nested entries() scan per bus)
  {
    const tm = new TransitMap('map');
    const poly = toPolyline(MATARO_ROUTES['1']['0']);
    tm.activePolylineCoords = poly;

    const buses = [];
    for (let i = 0; i < 20; i++) {
      const [lat, lon] = poly[Math.min(poly.length - 1, i * 10)];
      buses.push({
        vehicleId: `26${String(i).padStart(2, '0')}`,
        vehicleRef: `26${String(i).padStart(2, '0')}`,
        direction: 0,
        lat,
        lon,
        bearing: 90,
        isEstimated: false
      });
    }
    tm.updateBusMarkers(buses, '#009485', '#38bdf8', null, null, '1');
    assert.equal(tm.busMarkersMap.size, 20, '20 markers created');

    let entriesCalls = 0;
    const origEntries = tm.busMarkersMap.entries.bind(tm.busMarkersMap);
    tm.busMarkersMap.entries = function () {
      entriesCalls++;
      return origEntries();
    };

    tm.updateBusMarkers(buses, '#009485', '#38bdf8', null, null, '1');
    // Exactly 2 linear passes: 1 stale-check pass + 1 index-build pass (vs 1 + 20 = 21 with nested O(B^2) loop)
    assert.equal(entriesCalls, 2, `expected 2 linear busMarkersMap.entries() calls, got ${entriesCalls}`);
    console.log('  ✓ TransitMap.updateBusMarkers uses O(B) index passes instead of O(B^2) nested scans');
  }

  // 2. TransitMap.updateBusMarkers: physical deduplication (vehicleId & non-EST vehicleRef) and ghost purging
  {
    const tm = new TransitMap('map');
    const poly = toPolyline(MATARO_ROUTES['1']['0']);
    tm.activePolylineCoords = poly;

    // Seed:
    // - legacy key 'legacy-2680' with vehicleId '2680'
    // - legacy key 'ref-2681' with vehicleRef '2681' (and EST_ vehicleId)
    // - legacy key 'est-id-match' with vehicleId 'EST_SPECIAL'
    // - same-direction ghost (far away, dir 0) -> MUST be purged by live GPS bus on dir 0
    // - opposite-direction ghost within 1,200m (dir 1) -> MUST be purged by proximity
    // - opposite-direction ghost > 1,200m away (dir 1) -> MUST survive
    const [baseLat, baseLon] = poly[10];
    const seedMarker = (key, busData) => {
      const marker = L.marker([busData.lat, busData.lon]).addTo(tm.map);
      tm.busMarkersMap.set(key, {
        marker,
        busData,
        lastUpdated: env.getNowMs()
      });
    };

    seedMarker('legacy-2680', { vehicleId: '2680', vehicleRef: '2680', direction: 0, lat: baseLat, lon: baseLon });
    seedMarker('ref-2681', { vehicleId: 'EST_OLD_81', vehicleRef: '2681', direction: 0, lat: baseLat, lon: baseLon });
    seedMarker('est-id-match', { vehicleId: 'EST_SPECIAL', vehicleRef: 'EST_SPECIAL', direction: 0, lat: baseLat, lon: baseLon });
    seedMarker('EST_GHOST_SAME_DIR', {
      vehicleId: 'EST_GHOST_SAME_DIR',
      isGhostVehicle: true,
      direction: 0,
      lat: baseLat + 0.05, // ~5.5 km away, but same direction 0
      lon: baseLon + 0.05
    });
    seedMarker('EST_GHOST_NEAR_OPP_DIR', {
      vehicleId: 'EST_GHOST_NEAR_OPP_DIR',
      isGhostVehicle: true,
      direction: 1,
      lat: baseLat + 0.004, // ~445 m away (< 1,200 m), opposite direction
      lon: baseLon
    });
    seedMarker('EST_GHOST_FAR_OPP_DIR', {
      vehicleId: 'EST_GHOST_FAR_OPP_DIR',
      isGhostVehicle: true,
      direction: 1,
      lat: baseLat + 0.03, // ~3.3 km away (> 1,200 m), opposite direction
      lon: baseLon + 0.03
    });

    // Include EST_GHOST_FAR_OPP_DIR in activeBuses (as applyFleetSnapshot merges carried ghosts)
    // plus live GPS buses 2680, 2681, and a bus with vehicleRef='2682' + vehicleId='EST_SPECIAL'
    // (which exercises the physId !== matchPhys branch).
    tm.updateBusMarkers([
      { vehicleId: '2680', vehicleRef: '2680', direction: 0, lat: baseLat, lon: baseLon, isEstimated: false },
      { vehicleId: '2681', vehicleRef: '2681', direction: 0, lat: baseLat + 0.0005, lon: baseLon, isEstimated: false },
      { vehicleId: 'EST_SPECIAL', tripId: 'trip-2682', vehicleRef: '2682', direction: 0, lat: baseLat + 0.001, lon: baseLon, isEstimated: false },
      {
        vehicleId: 'EST_GHOST_FAR_OPP_DIR',
        isGhostVehicle: true,
        direction: 1,
        lat: baseLat + 0.03,
        lon: baseLon + 0.03
      }
    ], '#009485', '#38bdf8', null, null, '1');

    assert.equal(tm.busMarkersMap.has('legacy-2680'), false, 'duplicate vehicleId marker removed');
    assert.equal(tm.busMarkersMap.has('ref-2681'), false, 'duplicate non-EST vehicleRef marker removed');
    assert.equal(tm.busMarkersMap.has('est-id-match'), false, 'duplicate physId marker removed when physId !== matchPhys');
    assert.equal(tm.busMarkersMap.has('EST_GHOST_SAME_DIR'), false, 'same-direction ghost purged on live GPS recovery');
    assert.equal(tm.busMarkersMap.has('EST_GHOST_NEAR_OPP_DIR'), false, 'opposite-direction ghost within 1,200m purged on live GPS recovery');
    assert.equal(tm.busMarkersMap.has('EST_GHOST_FAR_OPP_DIR'), true, 'opposite-direction ghost > 1,200m away preserved');
    assert.equal(tm.busMarkersMap.has('2680'), true, 'live bus 2680 present');
    assert.equal(tm.busMarkersMap.has('2681'), true, 'live bus 2681 present');
    assert.equal(tm.busMarkersMap.has('trip-2682'), true, 'live bus trip-2682 present');
    console.log('  ✓ TransitMap.updateBusMarkers preserves physical dedup and 1,200m/same-dir ghost purge semantics');
  }

  // 3. NetworkMap.redrawLineBuses: _segIdx persistence, hintIndex propagation, direction-switch reset, and gliding
  {
    const nm = new NetworkMap('network-map-container');
    const primary = toPolyline(MATARO_ROUTES['1']['0']);
    const secondary = toPolyline(MATARO_ROUTES['1']['1']);
    assert.ok(primary.length > 60 && secondary.length > 60, 'Mataró L1 polylines exceed 60-vertex local-window threshold');

    nm.setLineCatalog([{ code: 'L1', name: 'Line 1', color: '#009485' }]);
    nm.lineGeometries.set('L1', { color: '#009485', name: 'Line 1', primary, secondary });

    const observedHints = [];
    const origSnap = nm.snapToPolyline.bind(nm);
    nm.snapToPolyline = function (lat, lon, polyline, hintIndex = -1) {
      observedHints.push({ len: polyline.length, hintIndex });
      return origSnap(lat, lon, polyline, hintIndex);
    };

    // Initial insert on primary at vertex 30 -> hintIndex must be -1, _segIdx stored
    const [lat0, lon0] = primary[30];
    nm.applyLineVehicles('L1', [
      { vehicleId: '2680', lineCode: 'L1', direction: 0, lat: lat0, lon: lon0, bearing: 90 }
    ]);
    const entry = nm.busMarkersMap.get('L1|2680');
    assert.ok(entry, 'marker created');
    assert.equal(observedHints[0].hintIndex, -1, 'initial snap uses hintIndex = -1');
    assert.ok(Number.isInteger(entry._segIdx) && entry._segIdx >= 0, `new entry persists _segIdx (got ${entry._segIdx})`);
    const firstSegIdx = entry._segIdx;

    // Second update on same primary polyline (vertex 33) -> passes prior _segIdx as hintIndex
    const [lat1, lon1] = primary[33];
    nm.applyLineVehicles('L1', [
      { vehicleId: '2680', lineCode: 'L1', direction: 0, lat: lat1, lon: lon1, bearing: 90 }
    ]);
    assert.equal(observedHints[1].hintIndex, firstSegIdx, 'same-direction update passes prior _segIdx as hintIndex');
    assert.ok(entry._segIdx >= firstSegIdx, 'updated entry persists advanced _segIdx');

    // Direction switch to secondary (direction: 1) -> hintIndex MUST reset to -1
    const [lat2, lon2] = secondary[40];
    nm.applyLineVehicles('L1', [
      { vehicleId: '2680', lineCode: 'L1', direction: 1, lat: lat2, lon: lon2, bearing: 270 }
    ]);
    assert.equal(observedHints[2].hintIndex, -1, 'direction switch (primary -> secondary) resets hintIndex to -1');
    assert.equal(entry.targetPolyline, secondary, 'targetPolyline switched to secondary');
    assert.ok(Number.isInteger(entry._segIdx) && entry._segIdx >= 0, 'new _segIdx stored after direction switch');
    const secSegIdx = entry._segIdx;

    // Follow-up update on secondary (vertex 42) -> reuses secondary _segIdx
    const [lat3, lon3] = secondary[42];
    nm.applyLineVehicles('L1', [
      { vehicleId: '2680', lineCode: 'L1', direction: 1, lat: lat3, lon: lon3, bearing: 270 }
    ]);
    assert.equal(observedHints[3].hintIndex, secSegIdx, 'subsequent secondary update reuses secondary _segIdx');

    // Off-route bus resets targetPolyline to null and _segIdx to -1, then returning on-route uses hintIndex = -1
    nm.applyLineVehicles('L1', [
      { vehicleId: '2680', lineCode: 'L1', direction: 1, lat: lat3 + 0.002, lon: lon3 + 0.002, offRoute: true }
    ]);
    assert.equal(entry.targetPolyline, null, 'off-route bus clears targetPolyline');
    assert.equal(entry._segIdx, -1, 'off-route bus resets _segIdx to -1');

    nm.applyLineVehicles('L1', [
      { vehicleId: '2680', lineCode: 'L1', direction: 1, lat: lat3, lon: lon3, offRoute: false }
    ]);
    assert.equal(observedHints[4].hintIndex, -1, 'returning from off-route runs full scan with hintIndex = -1');

    // Inherited stepBusAnimation still glides smoothly with persisted _segIdx
    const [lat4, lon4] = secondary[44];
    nm.applyLineVehicles('L1', [
      { vehicleId: '2680', lineCode: 'L1', direction: 1, lat: lat4, lon: lon4 }
    ]);
    const active = nm.stepBusAnimation(100.0);
    assert.equal(typeof active, 'boolean', 'inherited stepBusAnimation executes cleanly');

    nm.destroy();
    console.log('  ✓ NetworkMap persists _segIdx, propagates hintIndex, resets on direction/off-route switch, and glides cleanly');
  }

  // 4. NetworkMap per-line key index (busKeysByLine): O(M) stale cleanup, 90s hold, applyLineVisibility, destroy()
  {
    const nm = new NetworkMap('network-map-container');
    const lines = ['1', '2', '3', '4'];
    nm.setLineCatalog(lines.map((id) => ({ code: `L${id}`, name: `Line ${id}`, color: '#009485' })));
    for (const id of lines) {
      const code = `L${id}`;
      nm.lineGeometries.set(code, {
        color: '#009485',
        name: `Line ${id}`,
        primary: toPolyline(MATARO_ROUTES[id]['0']),
        secondary: toPolyline(MATARO_ROUTES[id]['1'])
      });
      const [lat, lon] = nm.lineGeometries.get(code).primary[15];
      nm.applyLineVehicles(code, [
        { vehicleId: `${id}01`, lineCode: code, direction: 0, lat, lon },
        { vehicleId: `${id}02`, lineCode: code, direction: 0, lat: lat + 0.0002, lon }
      ]);
    }

    assert.equal(nm.busMarkersMap.size, 8, '8 markers across 4 lines');
    assert.equal(nm.busKeysByLine.size, 4, 'busKeysByLine tracks all 4 lines');
    assert.deepEqual(Array.from(nm.busKeysByLine.get('L1')).sort(), ['L1|101', 'L1|102']);

    // Instrument busMarkersMap.entries() to verify redrawLineBuses NEVER scans the full map
    let fullMapEntriesCalls = 0;
    const origEntries = nm.busMarkersMap.entries.bind(nm.busMarkersMap);
    nm.busMarkersMap.entries = function () {
      fullMapEntriesCalls++;
      return origEntries();
    };

    // Drop bus 102 from L1 before 90s elapse -> held in both busMarkersMap and busKeysByLine
    const [l1Lat, l1Lon] = nm.lineGeometries.get('L1').primary[16];
    env.advanceMs(30_000);
    nm.applyLineVehicles('L1', [
      { vehicleId: '101', lineCode: 'L1', direction: 0, lat: l1Lat, lon: l1Lon }
    ]);
    assert.equal(fullMapEntriesCalls, 0, 'redrawLineBuses must not call busMarkersMap.entries()');
    assert.equal(nm.busMarkersMap.has('L1|102'), true, 'stale bus held within 90s buffer');
    assert.equal(nm.busKeysByLine.get('L1').has('L1|102'), true, 'held bus stays indexed in busKeysByLine');

    // Advance past 90s -> L1|102 purged, other lines untouched
    env.advanceMs(65_000);
    nm.applyLineVehicles('L1', [
      { vehicleId: '101', lineCode: 'L1', direction: 0, lat: l1Lat, lon: l1Lon }
    ]);
    assert.equal(fullMapEntriesCalls, 0, 'stale purge must not call busMarkersMap.entries()');
    assert.equal(nm.busMarkersMap.has('L1|102'), false, 'expired bus purged from busMarkersMap');
    assert.equal(nm.busKeysByLine.get('L1').has('L1|102'), false, 'expired bus purged from busKeysByLine');
    assert.equal(nm.busMarkersMap.size, 7, 'other lines remain intact');

    // Drop remaining bus from L1 past 90s -> empty line key set pruned from busKeysByLine
    env.advanceMs(95_000);
    nm.applyLineVehicles('L1', []);
    assert.equal(nm.busMarkersMap.has('L1|101'), false, 'last L1 bus purged');
    assert.equal(nm.busKeysByLine.has('L1'), false, 'empty line key set deleted from busKeysByLine');

    // applyLineVisibility still filters markers cleanly using entry.lineCode
    nm.busMarkersMap.entries = origEntries;
    nm.setLineFilter('L2');
    assert.equal(nm.busLayer.hasLayer(nm.busMarkersMap.get('L2|201').marker), true, 'L2 marker visible when filtered to L2');
    assert.equal(nm.busLayer.hasLayer(nm.busMarkersMap.get('L3|301').marker), false, 'L3 marker hidden when filtered to L2');
    nm.setLineFilter('all');
    assert.equal(nm.busLayer.hasLayer(nm.busMarkersMap.get('L3|301').marker), true, 'L3 marker restored when filter cleared');

    // destroy() clears both busMarkersMap and busKeysByLine
    nm.destroy();
    assert.equal(nm.busMarkersMap.size, 0, 'destroy() clears busMarkersMap');
    assert.equal(nm.busKeysByLine.size, 0, 'destroy() clears busKeysByLine');
    console.log('  ✓ NetworkMap busKeysByLine tracks inserts/deletes/destroy, honors 90s hold, and avoids full-map scans');
  }

  // 5. A hinted snap follows the bus out of its window instead of clamping to the edge
  {
    const tm = new TransitMap('map');
    let updates = 0;
    let worst = 0;
    for (const dirs of Object.values(MATARO_ROUTES)) {
      for (const dir of Object.values(dirs)) {
        const poly = toPolyline(dir);
        if (poly.length <= 60) continue;
        let hint = -1;
        let travelled = 0;
        for (let i = 1; i < poly.length; i++) {
          travelled += tm.calculateDistanceMeters(...poly[i - 1], ...poly[i]);
          if (travelled < 180) continue; // about one 20 s poll at 32 km/h
          travelled = 0;
          const snap = tm.snapToPolyline(poly[i][0], poly[i][1], poly, hint);
          worst = Math.max(worst, tm.calculateDistanceMeters(...poly[i], snap.lat, snap.lon));
          hint = snap.index;
          updates++;
        }
      }
    }
    assert.ok(updates > 300, `routes exercised (${updates} updates)`);
    assert.ok(worst <= 15, `an on-route bus must not be drawn ${worst.toFixed(0)} m away`);
    console.log('  ✓ snapToPolyline follows a bus that outran its hint window');
  }

  // 6. Older fixes, still-present ghosts and far operator GPS
  {
    const tm = new TransitMap('map');
    const poly = toPolyline(MATARO_ROUTES['1']['0']);
    tm.activePolylineCoords = poly;
    const at = (i, extra) => ({ vehicleId: '2680', direction: 0, lat: poly[i][0], lon: poly[i][1], isEstimated: false, offRoute: false, ...extra });
    const ghost = () => ({ vehicleId: 'EST_1_0_0930', isGhostVehicle: true, isEstimated: true, direction: 0, lat: poly[90][0], lon: poly[90][1] });
    const update = (...buses) => tm.updateBusMarkers(buses, '#009485', '#38bdf8', null, null, '1');
    const T = env.getNowMs();

    update(at(40, { observedAt: T }), ghost());
    const live = tm.busMarkersMap.get('2680');
    const ghostEntry = tm.busMarkersMap.get('EST_1_0_0930');
    const [lat40, lon40] = [live.targetLat, live.targetLon];

    update(at(20, { observedAt: T - 20000 }), ghost());
    assert.deepEqual([live.targetLat, live.targetLon], [lat40, lon40], 'a fix one poll older does not move the bus back');
    assert.equal(tm.busMarkersMap.get('EST_1_0_0930'), ghostEntry, 'a ghost still in the update keeps its marker');

    update(at(50, { observedAt: T + 20000 }), ghost());
    assert.notEqual(live.targetLat, lat40, 'a newer fix moves it');
    update(at(20, { observedAt: null, isEstimated: true }), ghost());
    assert.equal(live.busData.isEstimated, true, 'a report without a fix time is taken as is');

    const far = { vehicleId: 'amb-1', direction: 0, lat: poly[40][0] + 0.01, lon: poly[40][1] + 0.01, isEstimated: false };
    update({ ...far });
    const farEntry = tm.busMarkersMap.get('amb-1');
    assert.deepEqual([farEntry.targetLat, farEntry.targetLon], [far.lat, far.lon], 'operator GPS far from the line is not pulled onto it');
    assert.equal(farEntry.targetPolyline, null, 'nor glided along it');
    console.log('  ✓ older fixes, present ghosts and far operator GPS keep their honest position');
  }

  console.log('🎉 ALL MARKER INDEX AND SNAP HINT REGRESSION TESTS PASSED!');
}

runTests();
