'use strict';

/**
 * test/map_selection_itinerary_test.js
 *
 * Offline behavioral tests for TransitMap vehicle key stability across REST/SSE,
 * bus selection highlighting & reduced-motion panning, stop target/cancelled styles,
 * and itinerary / route overlay / full map resets.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createMockElement(html = '', id = '') {
  const attrs = new Map();
  const classes = new Set();
  const children = [];
  const styleProps = new Map();
  const el = {
    id,
    innerHTML: html,
    textContent: '',
    title: '',
    className: '',
    style: {
      setProperty(k, v) { styleProps.set(String(k), String(v)); },
      getPropertyValue(k) { return styleProps.get(String(k)) || ''; },
      removeProperty(k) { styleProps.delete(String(k)); }
    },
    attributes: attrs,
    children,
    classList: {
      add(cls) { classes.add(cls); },
      remove(cls) { classes.delete(cls); },
      toggle(cls, force) {
        const next = force === undefined ? !classes.has(cls) : Boolean(force);
        if (next) classes.add(cls);
        else classes.delete(cls);
        return next;
      },
      contains(cls) {
        return classes.has(cls);
      }
    },
    setAttribute(k, v) {
      attrs.set(String(k), String(v));
    },
    getAttribute(k) {
      return attrs.has(String(k)) ? attrs.get(String(k)) : null;
    },
    removeAttribute(k) {
      attrs.delete(String(k));
    },
    appendChild(child) {
      children.push(child);
      return child;
    },
    addEventListener() {},
    querySelector(sel) {
      if (sel === '.stop-marker-dot') return this._dot || (this._dot = createMockElement());
      if (sel === '.live-bus-marker-wrap') return this._wrap || (this._wrap = createMockElement());
      if (sel === '.bus-selection-ring') return this._ring || (this._ring = createMockElement());
      if (sel === '.live-bus-pin') return this._pin || (this._pin = createMockElement());
      if (sel === '.bus-status-dot') return this._statusDot || (this._statusDot = createMockElement());
      if (sel === '.bus-icon-inner') return this._iconInner || (this._iconInner = createMockElement());
      if (sel === '.bus-heading-cone') return this._cone || (this._cone = createMockElement());
      return null;
    },
    contains(child) {
      return child === this._dot;
    }
  };
  return el;
}

function createMockLeaflet() {
  const createdMarkers = [];
  const removedLayers = [];
  const setViewCalls = [];
  const layerGroups = [];

  const L = {
    canvas: () => ({}),
    latLng: (lat, lng) => ({ lat: Number(lat), lng: Number(lng) }),
    tileLayer: () => ({ addTo() { return this; } }),
    control: {
      zoom: () => ({ addTo() { return this; } })
    },
    layerGroup: () => {
      const lg = {
        clearCalls: 0,
        _layers: new Set(),
        addTo() { return this; },
        addLayer(layer) { this._layers.add(layer); return this; },
        clearLayers() {
          this.clearCalls++;
          this._layers.clear();
          return this;
        }
      };
      layerGroups.push(lg);
      return lg;
    },
    featureGroup: class {
      getBounds() { return { isValid: () => false }; }
    },
    polyline: (coords) => ({
      _coords: coords,
      addTo() { return this; },
      getLatLngs() {
        return (coords || []).map(([lat, lng]) => ({ lat, lng }));
      }
    }),
    divIcon: (opts) => ({ ...opts }),
    marker: (latLng, options = {}) => {
      const rootEl = createMockElement(options.icon?.html || '');
      if (options.title) rootEl.setAttribute('title', options.title);
      const marker = {
        _latLng: Array.isArray(latLng) ? { lat: latLng[0], lng: latLng[1] } : latLng,
        options: { ...options },
        _el: rootEl,
        _added: false,
        zIndexCalls: [],
        addTo() {
          this._added = true;
          return this;
        },
        getElement() {
          return this._added ? this._el : null;
        },
        getLatLng() {
          return this._latLng;
        },
        setLatLng(ll) {
          this._latLng = Array.isArray(ll) ? { lat: ll[0], lng: ll[1] } : ll;
          return this;
        },
        setZIndexOffset(z) {
          this.options.zIndexOffset = z;
          this.zIndexCalls.push(z);
          return this;
        },
        bindTooltip() { return this; },
        bindPopup() { return this; },
        isPopupOpen() { return false; },
        setPopupContent() { return this; },
        on() { return this; },
        openTooltip() { return this; },
        openPopup() { return this; }
      };
      createdMarkers.push(marker);
      return marker;
    },
    map: () => {
      const container = createMockElement('', 'map');
      return {
        _loaded: true,
        _zoom: 13,
        _container: container,
        on() { return this; },
        removeLayer(layer) {
          removedLayers.push(layer);
          return this;
        },
        invalidateSize() {},
        getSize() { return { x: 1280, y: 800 }; },
        getZoom() { return this._zoom; },
        setZoomForTest(z) { this._zoom = z; },
        fitBounds() { return this; },
        setView(latlng, zoom, opts) {
          setViewCalls.push({ latlng, zoom, opts });
          return this;
        },
        getContainer() { return this._container; }
      };
    }
  };

  return { L, createdMarkers, removedLayers, setViewCalls, layerGroups };
}

function loadMapEnvironment() {
  const listeners = new Map();
  const domById = new Map();
  const { L, createdMarkers, removedLayers, setViewCalls, layerGroups } = createMockLeaflet();

  const docElAttrs = new Map();
  const documentObj = {
    readyState: 'complete',
    hidden: false,
    body: createMockElement('', 'body'),
    documentElement: {
      lang: 'ca',
      getAttribute(k) {
        if (k === 'data-theme') return 'dark';
        return docElAttrs.has(k) ? docElAttrs.get(k) : null;
      },
      setAttribute(k, v) { docElAttrs.set(String(k), String(v)); },
      removeAttribute(k) { docElAttrs.delete(String(k)); }
    },
    getElementById(id) {
      return domById.get(id) || null;
    },
    createElement(tag) {
      const el = createMockElement('', '');
      Object.defineProperty(el, 'id', {
        get() { return this._id || ''; },
        set(val) {
          this._id = String(val);
          if (this._id) domById.set(this._id, el);
        }
      });
      el.tagName = String(tag || 'div').toUpperCase();
      return el;
    },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of listeners.get(ev.type) || []) fn(ev);
    }
  };

  let osReducedMotion = false;
  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    Map,
    Set,
    RegExp,
    Intl,
    URLSearchParams,
    L,
    setTimeout: () => 0,
    clearTimeout: () => {},
    requestAnimationFrame: () => 0,
    cancelAnimationFrame: () => {},
    matchMedia: (q) => ({
      matches: q.includes('prefers-reduced-motion') ? osReducedMotion : false,
      addEventListener() {}
    }),
    CustomEvent: class CustomEvent {
      constructor(type, init = {}) {
        this.type = type;
        this.detail = init.detail;
      }
    },
    localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
    sessionStorage: { getItem: () => null, setItem: () => {} },
    navigator: { languages: ['ca-ES'], language: 'ca-ES' },
    location: { search: '' },
    innerWidth: 1280,
    document: documentObj
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext(['ca', 'es', 'en'].flatMap((loc) => fl.I18N_LOCALE_FILES(loc)), sandbox);
  sandbox.__STRINGS = sandbox.__ARRIBO_I18N_DICTS__;
  fl.runFilesInContext([fl.I18N_ENGINE_FILE], sandbox);
  fl.loadMap(sandbox);

  return {
    sandbox,
    domById,
    createdMarkers,
    removedLayers,
    setViewCalls,
    layerGroups,
    setOsReducedMotion(val) {
      osReducedMotion = Boolean(val);
    }
  };
}

function runTests() {
  console.log('🧪 Testing TransitMap selection keys, highlighting, stop styles, and cleanup...');

  const env = loadMapEnvironment();
  const { TransitMap, TransitUtils } = env.sandbox;

  // 1. busMarkerKey stability across REST/SSE payloads and EST_ fallbacks
  {
    const map = new TransitMap('map');

    const restPayload = { vehicleId: '2675', tripId: 'mataro_2675', lat: 41.535, lon: 2.444 };
    const ssePayload = { vehicleId: ' 2675 ', lat: 41.536, lon: 2.445 };
    assert.equal(map.busMarkerKey(restPayload), '2675', 'REST payload keys on real vehicleId');
    assert.equal(map.busMarkerKey(ssePayload), '2675', 'SSE payload keys on trimmed vehicleId');
    assert.equal(map.busMarkerKey(restPayload), map.busMarkerKey(ssePayload), 'REST and SSE share identical marker key');

    const estWithTrip = { vehicleId: 'EST_1', tripId: 'sched_L1_0900', lat: 41.54, lon: 2.44 };
    assert.equal(map.busMarkerKey(estWithTrip), 'sched_L1_0900', 'EST_ vehicle falls back to tripId');

    const estNoTrip = { vehicleId: 'EST_2', tripId: '   ', lat: 41.54, lon: 2.44 };
    assert.equal(map.busMarkerKey(estNoTrip), 'EST_2', 'EST_ vehicle without tripId falls back to vehicleId');

    const anonNoTrip = { vehicleId: '', tripId: '', lat: 41.55, lon: 2.45 };
    assert.equal(map.busMarkerKey(anonNoTrip), '41.55_2.45', 'missing vehicleId and tripId falls back to lat_lon');

    // End-to-end REST -> SSE alternation reuses the same marker instance in busMarkersMap
    map.updateBusMarkers([restPayload], '#009485', '#3b82f6', null, null, 'L1');
    const firstMarker = map.busMarkersMap.get('2675').marker;
    assert.ok(firstMarker, 'marker created on REST update');

    map.updateBusMarkers([ssePayload], '#009485', '#3b82f6', null, null, 'L1');
    assert.equal(map.busMarkersMap.size, 1, 'no duplicate marker created on SSE update');
    assert.strictEqual(map.busMarkersMap.get('2675').marker, firstMarker, 'SSE update reuses existing REST marker instance');

    ok('busMarkerKey preserves marker identity across REST/SSE payloads and EST_/coord fallbacks');
  }

  // 2. isBusSelected matching and highlightBus ring, zIndexOffset, and reduced-motion panning
  {
    const map = new TransitMap('map');
    map.currentLineId = 'L1';
    env.setViewCalls.length = 0;

    const busA = { vehicleId: '2675', tripId: 'mataro_2675', id: 'v_2675', lat: 41.535, lon: 2.444 };
    const busB = { vehicleId: '2680', tripId: 'mataro_2680', id: 'v_2680', lat: 41.545, lon: 2.448 };
    map.updateBusMarkers([busA, busB], '#009485', '#3b82f6', null, null, 'L1');

    // isBusSelected checks tripId, vehicleId, id, and handles null/empty safely
    assert.equal(map.isBusSelected(busA, 'mataro_2675'), true, 'matches by tripId');
    assert.equal(map.isBusSelected(busA, ' 2675 '), true, 'matches by trimmed vehicleId');
    assert.equal(map.isBusSelected(busA, 'v_2675'), true, 'matches by id');
    assert.equal(map.isBusSelected(busA, '9999'), false, 'non-matching id returns false');
    assert.equal(map.isBusSelected(busA, ''), false, 'empty selectedId returns false');
    assert.equal(map.isBusSelected(null, '2675'), false, 'null bus returns false');

    const entryA = map.busMarkersMap.get('2675');
    const entryB = map.busMarkersMap.get('2680');
    const wrapA = entryA.marker.getElement().querySelector('.live-bus-marker-wrap');
    const ringA = entryA.marker.getElement().querySelector('.bus-selection-ring');
    const wrapB = entryB.marker.getElement().querySelector('.live-bus-marker-wrap');
    const ringB = entryB.marker.getElement().querySelector('.bus-selection-ring');

    // Select bus A without panning
    map.highlightBus('2675', false);
    assert.equal(map.selectedVehicleId, '2675');
    assert.equal(map.isBusSelected(busA), true, 'uses this.selectedVehicleId by default');
    assert.equal(wrapA.classList.contains('selected'), true, 'bus A wrap gets .selected');
    assert.equal(ringA.style.display, undefined, 'bus A selection ring visibility is CSS-driven, not inline style');
    assert.equal(entryA.marker.options.zIndexOffset, 5000, 'selected bus gets zIndexOffset 5000');
    assert.equal(wrapB.classList.contains('selected'), false, 'bus B wrap not selected');
    assert.equal(ringB.style.display, undefined, 'bus B selection ring visibility is CSS-driven, not inline style');
    assert.equal(entryB.marker.options.zIndexOffset, 2000, 'unselected bus gets zIndexOffset 2000');
    assert.equal(env.setViewCalls.length, 0, 'shouldPan=false does not pan map');

    // Switch selection to bus B with shouldPan=true and normal motion
    env.setOsReducedMotion(false);
    TransitUtils.setStoredMotion('default');
    map.map.setZoomForTest(13);
    map.highlightBus('mataro_2680', true);
    assert.equal(wrapA.classList.contains('selected'), false, 'bus A deselected on switch');
    assert.equal(ringA.style.display, undefined, 'bus A ring stays free of inline display overrides');
    assert.equal(entryA.marker.options.zIndexOffset, 2000, 'bus A zIndexOffset reset to 2000');
    assert.equal(wrapB.classList.contains('selected'), true, 'bus B selected on switch');
    assert.equal(ringB.style.display, undefined, 'bus B ring stays free of inline display overrides');
    assert.equal(entryB.marker.options.zIndexOffset, 5000, 'bus B zIndexOffset raised to 5000');
    assert.equal(env.setViewCalls.length, 1, 'shouldPan=true calls map.setView');
    assert.deepEqual({ ...env.setViewCalls[0].latlng }, { lat: 41.545, lng: 2.448 });
    assert.equal(env.setViewCalls[0].zoom, 15, 'zooms in to at least 15 when currentZoom < 15');
    assert.deepEqual({ ...env.setViewCalls[0].opts }, { animate: true, duration: 0.6 }, 'animated pan when reduced motion is off');

    // Pan with prefersReducedMotion() === true disables animation and preserves zoom > 15
    env.setOsReducedMotion(true);
    map.map.setZoomForTest(17);
    map.highlightBus('2675', true);
    assert.equal(env.setViewCalls.length, 2);
    assert.equal(env.setViewCalls[1].zoom, 17, 'preserves higher current zoom (> 15)');
    assert.deepEqual({ ...env.setViewCalls[1].opts }, { animate: false }, 'disables pan animation when prefersReducedMotion is true');

    // Fallback to coords when selected vehicle is not mounted in busMarkersMap
    map.highlightBus('unmounted_99', true, { lat: 41.552, lon: 2.432 });
    assert.equal(env.setViewCalls.length, 3, 'pans to fallback coords when marker not in map');
    assert.deepEqual({ ...env.setViewCalls[2].latlng }, { lat: 41.552, lng: 2.432 });
    assert.deepEqual({ ...env.setViewCalls[2].opts }, { animate: false });

    // Deselect all
    map.highlightBus(null, false);
    assert.equal(wrapA.classList.contains('selected'), false);
    assert.equal(ringA.style.display, undefined);
    assert.equal(entryA.marker.options.zIndexOffset, 2000);
    assert.equal(wrapB.classList.contains('selected'), false);
    assert.equal(ringB.style.display, undefined);
    assert.equal(entryB.marker.options.zIndexOffset, 2000);

    env.setOsReducedMotion(false);
    ok('isBusSelected and highlightBus toggle rings, zIndexOffset (5000/2000), fallback coords, and reduced-motion panning');
  }

  // 3. applyStopTargetStyles for regular, target, and cancelled stops
  {
    const map = new TransitMap('map');
    map.renderStops(
      [
        { id: '101', seq: 1, name: 'Stop A', lat: 41.534, lon: 2.444 },
        { id: '102', seq: 2, name: 'Stop B', lat: 41.539, lon: 2.445 },
        { id: '103', seq: 3, name: 'Stop C', lat: 41.543, lon: 2.442, isCancelled: true }
      ],
      '101',
      null,
      false,
      '#009485',
      null,
      null,
      null,
      null,
      '1',
      'both'
    );

    const dotA = map.stopMarkers[0].getElement().querySelector('.stop-marker-dot');
    const dotB = map.stopMarkers[1].getElement().querySelector('.stop-marker-dot');
    const dotC = map.stopMarkers[2].getElement().querySelector('.stop-marker-dot');

    // Switch target to stop 102
    map.applyStopTargetStyles('102');
    assert.equal(dotA.classList.contains('target'), false, 'non-target stop A loses .target class');
    assert.equal(dotA.style.getPropertyValue('--stop-color'), '', 'non-target stop A clears --stop-color');
    assert.equal(dotA.style.width, undefined, 'stop A uses CSS class sizing without inline width');

    assert.equal(dotB.classList.contains('target'), true, 'target stop B gets .target class');
    assert.equal(dotB.style.getPropertyValue('--stop-color'), '#009485', 'target stop B sets --stop-color to lineColor');
    assert.equal(dotB.style.width, undefined, 'stop B uses CSS class sizing without inline width');

    assert.equal(dotC.classList.contains('cancelled'), true, 'cancelled stop C keeps .cancelled class');
    assert.equal(dotC.classList.contains('target'), false, 'cancelled stop C does not receive .target class');
    assert.equal(dotC.style.getPropertyValue('--stop-color'), '', 'cancelled stop C has no --stop-color');
    assert.equal(dotC.style.width, undefined, 'cancelled stop C uses CSS class sizing without inline width');

    // Targeting cancelled stop 103 must keep cancelled styling intact
    map.applyStopTargetStyles('103');
    assert.equal(dotB.classList.contains('target'), false, 'previous target stop B cleared');
    assert.equal(dotB.style.getPropertyValue('--stop-color'), '');
    assert.equal(dotC.classList.contains('cancelled'), true, 'cancelled stop keeps .cancelled class');
    assert.equal(dotC.classList.contains('target'), false, 'cancelled stop does not receive .target class');

    // Clearing target resets all regular stops
    map.applyStopTargetStyles('');
    assert.equal(dotA.classList.contains('target'), false);
    assert.equal(dotB.classList.contains('target'), false);
    assert.equal(dotA.style.getPropertyValue('--stop-color'), '');
    assert.equal(dotB.style.getPropertyValue('--stop-color'), '');

    ok('applyStopTargetStyles mutates target, regular, and cancelled stop dots deterministically');
  }

  // 4. clearItinerary, clearRouteOverlays, and clearAll state and overlay resets
  {
    const map = new TransitMap('map');
    map.currentLineId = 'L1';

    // Set up itinerary state
    map.isItineraryMode = true;
    map._lastItinerary = { legs: [{ mode: 'WALK' }] };
    map._itineraryBadgeMarkers = [{ id: 'badge-1' }];
    map.itineraryLayerGroup = env.sandbox.L.layerGroup();
    map.itineraryLayerGroup.addLayer({ id: 'leg-poly' });

    map.clearItinerary();
    assert.equal(map.isItineraryMode, false, 'clearItinerary resets isItineraryMode');
    assert.equal(map._lastItinerary, null, 'clearItinerary clears _lastItinerary');
    assert.equal(map._itineraryBadgeMarkers.length, 0, 'clearItinerary empties _itineraryBadgeMarkers');
    assert.equal(map.itineraryLayerGroup.clearCalls, 1, 'clearItinerary calls itineraryLayerGroup.clearLayers()');
    assert.equal(map.itineraryLayerGroup._layers.size, 0);

    // Populate route overlays, buses, trail, fingerprint, and estimated route badge
    map.renderStops(
      [
        { id: '101', seq: 1, name: 'Stop A', lat: 41.534, lon: 2.444 },
        { id: '102', seq: 2, name: 'Stop B', lat: 41.539, lon: 2.445 }
      ],
      '101',
      [[41.534, 2.444], [41.539, 2.445]],
      false,
      '#009485',
      null,
      null,
      [{ id: '201', seq: 1, name: 'Stop X', lat: 41.552, lon: 2.431 }],
      '#3b82f6',
      '1',
      'both'
    );
    map.secondaryRoutePolyline = env.sandbox.L.polyline([[41.552, 2.431], [41.545, 2.438]]);
    const arrowMarker = env.sandbox.L.marker([41.536, 2.444]);
    map.directionalArrowMarkers = [arrowMarker];
    map.vehicleTrailPolyline = env.sandbox.L.polyline([[41.534, 2.444], [41.536, 2.444]]);
    map.updateBusMarkers(
      [{ vehicleId: '2675', lineCode: 'L1', lat: 41.535, lon: 2.444 }],
      '#009485',
      '#3b82f6',
      null,
      null,
      'L1'
    );
    map.highlightBus('2675', false);
    map.lastStopsFingerprint = 'fp-123';
    map._hasFittedInitialBounds = true;
    map.updateRouteSourceBadge({ estimated: true, source: 'osrm' });

    const badge = env.domById.get('route-source-badge');
    assert.ok(badge, 'route-source-badge created in map container');
    assert.equal(badge.style.display, 'block', 'estimated route badge shown before clearAll');

    const primaryPoly = map.routePolyline;
    const secondaryPoly = map.secondaryRoutePolyline;
    const busMarker = map.busMarkersMap.get('2675').marker;
    const trailPoly = map.vehicleTrailPolyline;
    const primaryStops = [...map.stopMarkers];
    const secondaryStops = [...map.secondaryStopMarkers];

    env.removedLayers.length = 0;
    map.clearAll();

    // Verify all overlays and markers were removed from Leaflet map
    assert.ok(env.removedLayers.includes(busMarker), 'clearAll removes bus marker from map');
    assert.ok(env.removedLayers.includes(trailPoly), 'clearAll removes vehicle trail from map');
    assert.ok(env.removedLayers.includes(primaryPoly), 'clearAll removes primary routePolyline');
    assert.ok(env.removedLayers.includes(secondaryPoly), 'clearAll removes secondaryRoutePolyline');
    assert.ok(env.removedLayers.includes(arrowMarker), 'clearAll removes directionalArrowMarkers');
    for (const m of [...primaryStops, ...secondaryStops]) {
      assert.ok(env.removedLayers.includes(m), 'clearAll removes all primary and secondary stop markers');
    }

    // Verify internal state resets
    assert.equal(map.busMarkersMap.size, 0, 'busMarkersMap cleared');
    assert.equal(map.selectedVehicleId, null, 'selectedVehicleId cleared');
    assert.equal(map.vehicleTrailPolyline, null, 'vehicleTrailPolyline cleared');
    assert.equal(map.stopMarkers.length, 0, 'stopMarkers reset');
    assert.equal(map.secondaryStopMarkers.length, 0, 'secondaryStopMarkers reset');
    assert.equal(map.directionalArrowMarkers.length, 0, 'directionalArrowMarkers reset');
    assert.equal(map.routePolyline, null, 'routePolyline reset');
    assert.equal(map.secondaryRoutePolyline, null, 'secondaryRoutePolyline reset');
    assert.equal(map.lastStopsFingerprint, null, 'lastStopsFingerprint reset');
    assert.equal(map._hasFittedInitialBounds, false, '_hasFittedInitialBounds reset');
    assert.equal(map._lastGeometryInfo, null, '_lastGeometryInfo reset');
    assert.equal(badge.style.display, 'none', 'route-source-badge hidden by clearAll');

    ok('clearItinerary, clearRouteOverlays, and clearAll reset overlays, cached fingerprints, and badge DOM');
  }

  console.log('🎉 ALL MAP SELECTION & ITINERARY TESTS PASSED!');
}

runTests();
