/**
 * test/zero_coordinate_test.js
 *
 * Regression tests for shared JS coordinate helpers (window.TransitUtils)
 * and zero-coordinate preservation across public/js/map.js, public/js/app.js,
 * public/sw.js, and the four HTML shells.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const read = rel => fs.readFileSync(path.join(ROOT, rel), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing shared JS coordinate helpers and zero-coordinate preservation...');

// 1. Unit tests for TransitUtils coordinate helpers
{
  const sandbox = { console, window: null, document: null };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(read('public/js/utils.js'), sandbox, { filename: 'public/js/utils.js' });

  const U = sandbox.window.TransitUtils;
  assert.equal(typeof U.parseCoord, 'function', 'TransitUtils.parseCoord exists');
  assert.equal(typeof U.pickCoord, 'function', 'TransitUtils.pickCoord exists');
  assert.equal(typeof U.parseCoordPair, 'function', 'TransitUtils.parseCoordPair exists');
  assert.equal(typeof U.formatCoordAttr, 'function', 'TransitUtils.formatCoordAttr exists');

  // Valid values including zero and numeric strings
  assert.equal(U.parseCoord(0), 0);
  assert.equal(Object.is(U.parseCoord(-0), -0), false, '-0 normalizes to 0');
  assert.equal(U.parseCoord('0'), 0);
  assert.equal(U.parseCoord(' 0.0 '), 0);
  assert.equal(U.parseCoord(41.2), 41.2);
  assert.equal(U.parseCoord('2.4'), 2.4);

  // Invalid values must return null (never 0)
  for (const bad of [null, undefined, '', '   ', 'NaN', 'abc', NaN, Infinity, -Infinity, false, true, {}, []]) {
    assert.equal(U.parseCoord(bad), null, `parseCoord(${String(bad)}) === null`);
  }

  // pickCoord keeps 0 over later fallback keys
  assert.equal(U.pickCoord({ lat: 0, latitude: 41.2 }, 'lat', 'latitude'), 0);
  assert.equal(U.pickCoord({ lat: '', latitude: 0 }, 'lat', 'latitude'), 0);
  assert.equal(U.pickCoord({ lon: null, longitude: 0 }, 'lon', 'longitude'), 0);
  assert.equal(U.pickCoord({ lat: undefined, latitude: NaN }, 'lat', 'latitude'), null);

  // parseCoordPair
  assert.deepEqual({ ...U.parseCoordPair(41.2, 0) }, { lat: 41.2, lon: 0 });
  assert.deepEqual({ ...U.parseCoordPair(0, 2.4) }, { lat: 0, lon: 2.4 });
  assert.equal(U.parseCoordPair(41.2, null), null);
  assert.equal(U.parseCoordPair('', 2.4), null);
  assert.equal(U.parseCoordPair(NaN, 0), null);

  // formatCoordAttr
  assert.equal(U.formatCoordAttr(0), '0');
  assert.equal(U.formatCoordAttr(-0), '0');
  assert.equal(U.formatCoordAttr(41.2), '41.2');
  assert.equal(U.formatCoordAttr(null), '');
  assert.equal(U.formatCoordAttr(undefined), '');
  assert.equal(U.formatCoordAttr(''), '');
  assert.equal(U.formatCoordAttr(NaN), '');

  ok('TransitUtils coordinate helpers preserve 0 and reject null/undefined/empty/NaN');
}

// 2. map.js rendering & focusing at (41.2, 0.0) and (0.0, 2.4)
{
  const createdMarkers = [];
  const createdCircles = [];
  const mapViews = [];
  const mapFlyTos = [];

  const mockEl = () => ({
    style: {},
    setAttribute() {},
    getAttribute() { return null; },
    querySelector() { return null; }
  });

  const L = {
    canvas: () => ({}),
    tileLayer: () => ({ addTo() { return this; } }),
    control: { zoom: () => ({ addTo() { return this; } }) },
    latLng: (lat, lon) => ({ lat, lng: lon }),
    latLngBounds: (pts) => ({ pts, isValid: () => Array.isArray(pts) && pts.length > 0 }),
    layerGroup: () => ({
      layers: [],
      addTo() { return this; },
      addLayer(l) { this.layers.push(l); return this; },
      clearLayers() { this.layers = []; }
    }),
    featureGroup: class {
      getBounds() { return { isValid: () => false }; }
    },
    polyline: (coords) => ({
      _coords: coords,
      addTo() { return this; },
      bindTooltip() { return this; },
      getLatLngs() { return (coords || []).map(([lat, lng]) => ({ lat, lng })); }
    }),
    divIcon: (opts) => ({ ...opts }),
    circleMarker: (latLng, options = {}) => {
      const m = {
        _latLng: { lat: latLng[0], lng: latLng[1] },
        options,
        bindTooltip() { return this; },
        on() { return this; }
      };
      createdCircles.push(m);
      return m;
    },
    marker: (latLng, options = {}) => {
      const m = {
        _latLng: Array.isArray(latLng) ? { lat: latLng[0], lng: latLng[1] } : latLng,
        options,
        _el: mockEl(),
        addTo() { return this; },
        getElement() { return this._el; },
        getLatLng() { return this._latLng; },
        setZIndexOffset() { return this; },
        bindTooltip() { return this; },
        bindPopup() { return this; },
        on() { return this; },
        openTooltip() { return this; }
      };
      createdMarkers.push(m);
      return m;
    },
    map: () => ({
      _loaded: true,
      on() { return this; },
      removeLayer() {},
      invalidateSize() {},
      getContainer() { return null; },
      getZoom() { return 14; },
      getSize() { return { x: 1280, y: 800 }; },
      setView(center, zoom, opts) { mapViews.push({ center, zoom, opts }); return this; },
      flyTo(center, zoom, opts) { mapFlyTos.push({ center, zoom, opts }); return this; },
      fitBounds() { return this; }
    })
  };

  const sandbox = {
    console,
    L,
    navigator: {},
    requestAnimationFrame: () => 1,
    setTimeout: () => 1,
    clearTimeout() {},
    document: {
      documentElement: { getAttribute: () => null },
      getElementById: () => ({ style: {} }),
      addEventListener() {}
    },
    window: null
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(read('public/js/utils.js'), sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(`${read('public/js/map.js')}\nthis.__TransitMap = TransitMap;`, sandbox, { filename: 'public/js/map.js' });

  const ctrl = new sandbox.__TransitMap('map');

  // Primary & secondary stops at (41.2, 0.0) and (0.0, 2.4), plus invalid stops.
  ctrl.renderStops(
    [
      { id: 'P1', name: 'Meridian Primary', lat: 41.2, lon: 0.0, seq: 1 },
      { id: 'P2', name: 'Equator Primary', lat: 0.0, lon: 2.4, seq: 2 },
      { id: 'PBAD1', name: 'Null Lon', lat: 41.2, lon: null, seq: 3 },
      { id: 'PBAD2', name: 'Empty Lat', lat: '', lon: 2.4, seq: 4 }
    ],
    '',
    null,
    false,
    '#009485',
    null,
    null,
    [
      { id: 'S1', name: 'Meridian Secondary', lat: 41.201, lon: 0.0, seq: 1 },
      { id: 'S2', name: 'Equator Secondary', lat: 0.0, lon: 2.401, seq: 2 },
      { id: 'SBAD', name: 'NaN Secondary', lat: NaN, lon: 2.4, seq: 3 }
    ],
    '#38bdf8',
    '1',
    'both'
  );

  assert.equal(ctrl.stopMarkers.length, 2, 'renders 2 primary zero-coordinate stops and skips invalid stops');
  assert.equal(ctrl.secondaryStopMarkers.length, 2, 'renders 2 secondary zero-coordinate stops and skips invalid stops');
  const stopCoords = [...ctrl.stopMarkers, ...ctrl.secondaryStopMarkers].map(m => [m.getLatLng().lat, m.getLatLng().lng]);
  assert.deepEqual(stopCoords, [
    [41.2, 0],
    [0, 2.4],
    [41.201, 0],
    [0, 2.401]
  ]);

  // Itinerary waypoints + origin, transfer, destination badges with zero coords
  const markersBeforeItin = createdMarkers.length;
  ctrl.renderItinerary({
    legs: [
      {
        lineCode: 'L1',
        lineColor: '#009485',
        fromStop: { name: 'Origin Meridian', lat: 41.2, lon: 0 },
        toStop: { name: 'Transfer Equator', latitude: 0, longitude: 2.4 },
        intermediateStops: [
          { name: 'Origin Meridian', lat: 41.2, lon: 0 },
          { name: 'Mid Meridian', lat: 41.205, lon: 0 },
          { name: 'Mid Invalid', lat: '', lon: 2.4 },
          { name: 'Transfer Equator', latitude: 0, longitude: 2.4 }
        ]
      },
      {
        lineCode: 'L2',
        lineColor: '#3b82f6',
        fromStop: { name: 'Transfer Equator', latitude: 0, longitude: 2.4 },
        toStop: { name: 'Dest Meridian', lat: 41.21, lon: 0 },
        intermediateStops: []
      }
    ]
  });

  assert.equal(createdCircles.length, 1, 'renders zero-lon intermediate waypoint and skips empty-lat waypoint');
  assert.deepEqual(createdCircles[0]._latLng, { lat: 41.205, lng: 0 });
  const itinMarkers = createdMarkers.slice(markersBeforeItin);
  assert.equal(itinMarkers.length, 3, 'renders origin, transfer, and destination badges at zero coords');
  assert.deepEqual(
    itinMarkers.map(m => [m.getLatLng().lat, m.getLatLng().lng]),
    [[41.2, 0], [0, 2.4], [41.21, 0]]
  );

  // highlightBus fallback coordinates at (41.2, 0.0) and (0.0, 2.4)
  mapViews.length = 0;
  ctrl.highlightBus('V-ZERO-LON', true, { lat: 41.2, lon: 0 });
  ctrl.highlightBus('V-ZERO-LAT', true, { lat: 0, lon: 2.4 });
  ctrl.highlightBus('V-INVALID', true, { lat: '', lon: 2.4 });
  assert.equal(mapViews.length, 2, 'highlightBus pans for zero-coord fallbacks and ignores invalid fallback');
  assert.deepEqual({ ...mapViews[0].center }, { lat: 41.2, lng: 0 });
  assert.deepEqual({ ...mapViews[1].center }, { lat: 0, lng: 2.4 });

  // focusTargetStop at (41.2, 0.0) and (0.0, 2.4), rejecting invalid inputs
  mapFlyTos.length = 0;
  ctrl.focusTargetStop(41.2, 0);
  ctrl.focusTargetStop(0, 2.4);
  ctrl.focusTargetStop(null, 2.4);
  ctrl.focusTargetStop('', 0);
  ctrl.focusTargetStop(NaN, 0);
  assert.equal(mapFlyTos.length, 2, 'focusTargetStop flies to zero-coord stops and rejects invalid coords');
  assert.deepEqual([...mapFlyTos[0].center], [41.2, 0]);
  assert.deepEqual([...mapFlyTos[1].center], [0, 2.4]);

  ok('map.js renders stops, itinerary waypoints/badges, selected vehicle fallbacks, and focusTargetStop at zero coords');
}

// 3. app.js HTML attribute serialization and click-focusing at zero coordinates
{
  const sandbox = {
    console,
    AbortController,
    setTimeout: (fn, ms = 0) => { if (ms <= 1000) fn(); return 1; },
    clearTimeout() {},
    addEventListener() {},
    removeEventListener() {},
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    document: {
      documentElement: { getAttribute: () => null },
      getElementById: () => null,
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener() {}
    },
    window: null
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(read('public/js/utils.js'), sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(`${read('public/js/app.js')}\nthis.__TransitApp = TransitApp;`, sandbox, { filename: 'public/js/app.js' });

  const TransitApp = sandbox.__TransitApp;
  const app = Object.create(TransitApp.prototype);
  app.esc = sandbox.window.TransitUtils.esc;
  app.lineAttr = () => '';
  app.catalogLine = () => null;
  app.availableLines = [];
  app.favoriteLines = [];
  app.landingFilter = 'all';
  app.landingSearch = 'meridian';
  app.LANDING_SEARCH_CAP = 60;
  app.expandedGroups = new Set();
  app.showTrainsInUI = true;

  // 3a. Landing stop cards HTML serialization
  const landingContainer = { innerHTML: '' };
  sandbox.document.getElementById = (id) => (id === 'landing-lines-container' ? landingContainer : null);
  app.pickerLines = () => [];
  app.linesByOperator = () => [];
  app.landingSearchResults = [
    { stopId: 'S_MER', stopName: 'Meridian Stop', lineId: '1', lineCode: 'L1', lat: 41.2, lon: 0 },
    { stopId: 'S_EQ', stopName: 'Equator Stop', lineId: '1', lineCode: 'L1', lat: 0, lon: 2.4 },
    { stopId: 'S_BAD', stopName: 'Invalid Stop', lineId: '1', lineCode: 'L1', lat: null, lon: '' }
  ];
  app.renderLandingLines();
  assert.match(landingContainer.innerHTML, /data-stop-id="S_MER"[^>]*data-lat="41\.2" data-lon="0"/);
  assert.match(landingContainer.innerHTML, /data-stop-id="S_EQ"[^>]*data-lat="0" data-lon="2\.4"/);
  assert.match(landingContainer.innerHTML, /data-stop-id="S_BAD"[^>]*data-lat="" data-lon=""/);

  // 3b. Docked & in-transit schematic bus chips HTML serialization
  const schematicHtml = app.renderSingleSchematicTrack({
    stops: [
      { id: 'ST1', name: 'Stop 1', seq: 1, lat: 41.2, lon: 0 },
      { id: 'ST2', name: 'Stop 2', seq: 2, lat: 0, lon: 2.4 }
    ],
    dirName: 'Anada',
    dirId: '0',
    lineColor: '#009485',
    lineCode: 'L1',
    activeVehicles: [
      { vehicleId: 'B_DOCK', fromSeq: 1, toSeq: 1, segmentProgress: 0, isRealTime: true, lat: 41.2, lon: 0 },
      { vehicleId: 'B_TRANSIT', fromSeq: 1, toSeq: 2, segmentProgress: 0.5, isRealTime: true, latitude: 0, longitude: 2.4 }
    ],
    currentTargetId: '',
    isHubStop: () => false,
    isBoth: false,
    dirIndex: 0
  });
  assert.match(schematicHtml, /data-vehicle-id="B_DOCK" data-lat="41\.2" data-lon="0"/);
  assert.match(schematicHtml, /data-vehicle-id="B_TRANSIT" data-lat="0" data-lon="2\.4"/);

  // 3c. Global search results HTML serialization & selection click handler
  const searchDropdown = { innerHTML: '', classList: { add() {}, remove() {} }, addEventListener() {} };
  app.renderSearchResults(
    [
      { type: 'stop', lineId: '1', stopId: 'SR1', stopName: 'Search Meridian', lat: 41.2, lon: 0 },
      { type: 'stop', lineId: '1', stopId: 'SR2', stopName: 'Search Equator', lat: 0, lon: 2.4 }
    ],
    searchDropdown,
    { value: '' }
  );
  assert.match(searchDropdown.innerHTML, /data-stop-id="SR1"[^>]*data-lat="41\.2" data-lon="0"/);
  assert.match(searchDropdown.innerHTML, /data-stop-id="SR2"[^>]*data-lat="0" data-lon="2\.4"/);

  const focused = [];
  app.switchLine = () => {};
  app.setTargetStop = () => {};
  app.inspectStop = () => {};
  app.mapController = { focusTargetStop: (lat, lon) => focused.push([lat, lon]) };

  const makeItem = (attrs) => ({ getAttribute: (k) => (k in attrs ? attrs[k] : null) });
  app.selectSearchResultItem(
    makeItem({ 'data-type': 'stop', 'data-line-id': '1', 'data-stop-id': 'SR1', 'data-name': 'Search Meridian', 'data-lat': '41.2', 'data-lon': '0' }),
    { value: 'mer' }
  );
  app.selectSearchResultItem(
    makeItem({ 'data-type': 'stop', 'data-line-id': '1', 'data-stop-id': 'SR2', 'data-name': 'Search Equator', 'data-lat': '0', 'data-lon': '2.4' }),
    { value: 'eq' }
  );
  app.selectSearchResultItem(
    makeItem({ 'data-type': 'stop', 'data-line-id': '1', 'data-stop-id': 'SR3', 'data-name': 'Search Bad', 'data-lat': '', 'data-lon': '2.4' }),
    { value: 'bad' }
  );
  assert.deepEqual(focused, [[41.2, 0], [0, 2.4]], 'search result selection focuses zero-coord stops and skips invalid coords');

  // 3d. Planner dropdown HTML serialization
  const runAsync = async () => {
    const plannerInput = {
      value: '',
      dataset: {},
      listeners: {},
      setAttribute() {},
      getAttribute() { return null; },
      removeAttribute() {},
      addEventListener(evt, fn) { this.listeners[evt] = fn; }
    };
    const plannerDropdown = {
      id: 'planner-origin-dropdown',
      innerHTML: '',
      style: {},
      listeners: {},
      setAttribute() {},
      getAttribute() { return null; },
      removeAttribute() {},
      querySelectorAll() { return []; },
      addEventListener(evt, fn) { this.listeners[evt] = fn; }
    };
    const prevGetById = sandbox.document.getElementById;
    sandbox.document.getElementById = (id) => (id === 'planner-origin-dropdown' ? plannerDropdown : prevGetById(id));
    sandbox.fetch = async (url) => ({
      ok: true,
      json: async () => (String(url).includes('/api/search/stops')
        ? {
            stops: [
              { id: 'PM1', name: 'Meridian Planner Stop', directionText: 'Anada', lat: 41.2, lon: 0 },
              { id: 'PE1', name: 'Equator Planner Stop', directionText: 'Tornada', lat: 0, lon: 2.4 }
            ]
          }
        : { results: [] })
    });
    app.setupPlannerAutocomplete(plannerInput, 'planner-origin-dropdown');
    plannerInput.value = 'Planner';
    plannerInput.listeners.input({ target: plannerInput });
    await new Promise(resolve => setImmediate(resolve));
    assert.match(plannerDropdown.innerHTML, /data-id="PM1"[^>]*data-lat="41\.2" data-lon="0"/);
    assert.match(plannerDropdown.innerHTML, /data-id="PE1"[^>]*data-lat="0" data-lon="2\.4"/);
  };

  runAsync().then(() => {
    ok('app.js serializes "0" in data-lat/data-lon and focuses zero-coordinate stops on click');
    console.log('🎉 ALL ZERO COORDINATE TESTS PASSED!');
  }).catch((err) => {
    console.error(err);
    process.exit(1);
  });
}

// 4. Service worker & HTML shell asset versions stay aligned
{
  const sw = read('public/sw.js');
  const cacheMatch = sw.match(/const CACHE_NAME = 'arribo-mataro-cache-v(\d+)';/);
  const verMatch = sw.match(/const VERSION = '([^']+)';/);
  assert.ok(cacheMatch, 'public/sw.js defines CACHE_NAME');
  assert.ok(verMatch, 'public/sw.js defines VERSION');
  const version = verMatch[1];
  for (const htmlPath of ['public/index.html', 'public/plan.html', 'public/dades.html', 'public/fonts.html']) {
    const html = read(htmlPath);
    const refs = [...html.matchAll(/\?v=([0-9.]+)/g)].map(m => m[1]);
    assert.ok(refs.length > 0, `${htmlPath} has versioned assets`);
    for (const ref of refs) {
      assert.equal(ref, version, `${htmlPath} asset version ${ref} matches sw.js VERSION ${version}`);
    }
  }
  ok('public/sw.js and all four HTML shells share the same bumped asset version');
}
