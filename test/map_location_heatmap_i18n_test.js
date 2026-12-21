'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function createDomNode(tagName, id = '') {
  const attrs = new Map();
  const listeners = new Map();
  const children = [];
  const node = {
    tagName: String(tagName || 'DIV').toUpperCase(),
    id,
    className: '',
    innerHTML: '',
    style: {},
    children,
    parentNode: null,
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      const eventObj = { target: this, ...ev };
      for (const fn of listeners.get(eventObj.type) || []) fn(eventObj);
    },
    appendChild(child) {
      child.parentNode = this;
      children.push(child);
      return child;
    },
    matches(selector) {
      if (selector.startsWith('.')) {
        return this.className.split(/\s+/).includes(selector.slice(1));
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
    }
  };
  return node;
}

function loadMapHarness(opts = {}) {
  const elements = new Map();
  const sessionMap = new Map(Object.entries(opts.initialSession || {}));
  const mapContainer = createDomNode('div', 'map');
  elements.set('map', mapContainer);

  let currentLang = opts.lang || 'ca';
  let secureContext = opts.isSecureContext !== undefined ? opts.isSecureContext : true;
  let geoCalls = [];
  let geoBehavior = opts.geoBehavior || null;

  class MockLayerGroup {
    constructor() {
      this._layers = new Set();
      this.clearCalls = 0;
    }
    addTo(map) {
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
    clearLayers() {
      this.clearCalls += 1;
      this._layers.clear();
      return this;
    }
    getLayers() {
      return Array.from(this._layers);
    }
  }

  class MockMarker {
    constructor(latlng, options = {}) {
      this._latlng = { lat: Number(latlng[0]), lng: Number(latlng[1]) };
      this.options = { ...options };
      this._el = createDomNode('div');
      this._popupHtml = null;
      this.setLatLngCalls = [];
      this.setRadiusCalls = [];
    }
    addTo(target) {
      if (target && typeof target.addLayer === 'function') target.addLayer(this);
      return this;
    }
    setLatLng(latlng) {
      this.setLatLngCalls.push(Array.isArray(latlng) ? [...latlng] : { ...latlng });
      this._latlng = Array.isArray(latlng)
        ? { lat: Number(latlng[0]), lng: Number(latlng[1]) }
        : { lat: Number(latlng.lat), lng: Number(latlng.lng) };
      return this;
    }
    setRadius(r) {
      this.setRadiusCalls.push(r);
      this.options.radius = r;
      return this;
    }
    setPopupContent(html) {
      this._popupHtml = html;
      return this;
    }
    getElement() {
      return this._el;
    }
    on() { return this; }
  }

  class MockPolyline {
    constructor(coords, options = {}) {
      this.coords = coords;
      this.options = { ...options };
      this.tooltipHtml = null;
      this.tooltipOptions = null;
    }
    bindTooltip(html, options) {
      this.tooltipHtml = html;
      this.tooltipOptions = options;
      return this;
    }
  }

  class MockMap {
    constructor() {
      this._layers = new Set();
      this.removedLayers = [];
      this._handlers = new Map();
    }
    setView() { return this; }
    getContainer() { return mapContainer; }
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
    on(ev, fn) {
      if (!this._handlers.has(ev)) this._handlers.set(ev, []);
      this._handlers.get(ev).push(fn);
      return this;
    }
    invalidateSize() {}
  }

  const L = {
    map: () => new MockMap(),
    layerGroup: () => new MockLayerGroup(),
    marker: (latlng, options) => new MockMarker(latlng, options),
    circle: (latlng, options) => new MockMarker(latlng, options),
    divIcon: (options) => ({ ...options }),
    tileLayer: () => ({ addTo() { return this; }, remove() {} }),
    polyline: (coords, options) => new MockPolyline(coords, options)
  };

  const documentListeners = new Map();
  const documentObj = {
    hidden: false,
    documentElement: { getAttribute: () => 'dark' },
    getElementById(id) {
      return elements.get(id) || null;
    },
    createElement(tag) {
      const node = createDomNode(tag);
      const origDesc = Object.getOwnPropertyDescriptor(node, 'id');
      let currentId = node.id;
      Object.defineProperty(node, 'id', {
        get() { return currentId; },
        set(val) {
          if (currentId && elements.get(currentId) === node) elements.delete(currentId);
          currentId = String(val);
          if (currentId) elements.set(currentId, node);
        },
        enumerable: origDesc ? origDesc.enumerable : true,
        configurable: true
      });
      return node;
    },
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener(type, fn) {
      if (!documentListeners.has(type)) documentListeners.set(type, []);
      documentListeners.get(type).push(fn);
    }
  };

  const sessionStorageStub = {
    getItem(k) { return sessionMap.has(k) ? sessionMap.get(k) : null; },
    setItem(k, v) { sessionMap.set(k, String(v)); },
    removeItem(k) { sessionMap.delete(k); }
  };

  let permissionState = opts.permissionState || null;
  let permissionQueryCalls = 0;
  const navigatorStub = {
    geolocation: opts.hasGeolocation === false ? null : {
      getCurrentPosition(success, error, options) {
        geoCalls.push({ success, error, options });
        if (typeof geoBehavior === 'function') geoBehavior(success, error, options);
      }
    },
    ...(permissionState !== null ? {
      permissions: {
        query(desc) {
          permissionQueryCalls += 1;
          if (permissionState === 'reject') return Promise.reject(new Error('unsupported'));
          return Promise.resolve({ name: desc?.name, state: permissionState });
        }
      }
    } : {})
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
    JSON,
    Intl,
    parseInt,
    parseFloat,
    isNaN,
    isFinite,
    setTimeout,
    clearTimeout,
    L,
    navigator: navigatorStub,
    sessionStorage: sessionStorageStub,
    document: documentObj,
    ArriboI18n: i18n,
    getComputedStyle: () => ({ getPropertyValue: () => '' })
  };

  Object.defineProperty(sandbox, 'isSecureContext', {
    get() { return secureContext; },
    set(val) { secureContext = Boolean(val); },
    enumerable: true,
    configurable: true
  });
  sandbox.window = sandbox;
  sandbox.self = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.loadSharedUtils(ctx);
  fl.loadMap(ctx);
  const { TransitMap, snapStopToPolyline } = vm.runInContext('({ TransitMap, snapStopToPolyline })', ctx);

  return {
    TransitMap,
    snapStopToPolyline,
    sandbox,
    sessionMap,
    elements,
    mapContainer,
    i18n,
    MockMarker,
    getGeoCalls: () => geoCalls,
    getPermissionQueryCalls: () => permissionQueryCalls,
    resetGeoCalls: () => { geoCalls = []; },
    setGeoBehavior: (fn) => { geoBehavior = fn; },
    setGeolocation: (val) => { navigatorStub.geolocation = val; },
    dispatchDocEvent(type) {
      for (const fn of documentListeners.get(type) || []) fn({ type });
    }
  };
}

function testSnapStopToPolyline() {
  const { snapStopToPolyline } = loadMapHarness();

  // Short or non-array polylines (< 10 vertices) return null
  assert.equal(snapStopToPolyline(41.5000, 2.4000, null), null);
  assert.equal(snapStopToPolyline(41.5000, 2.4000, [[41.5000, 2.4000]]), null);
  const ninePts = Array.from({ length: 9 }, (_, i) => [41.5000 + i * 0.0005, 2.4000]);
  assert.equal(snapStopToPolyline(41.5000, 2.4000, ninePts), null);

  // Synthetic 12-vertex polyline (~55m spacing), plus invalid vertices mixed in
  const poly = [
    null,
    ['bad', 2.4000],
    [41.5000, 2.4000],
    [41.5005, 2.4000],
    [41.5010, 2.4000],
    [41.5015, 2.4000],
    [41.5020, 2.4000],
    [41.5025, 2.4000],
    [41.5030, 2.4000],
    [41.5035, 2.4000],
    [41.5040, 2.4000],
    [41.5045, undefined]
  ];

  // Snaps to nearest vertex within default maxSnapM (120m)
  const snapped = snapStopToPolyline(41.5021, 2.4001, poly);
  assert.deepEqual([...snapped], [41.5020, 2.4000], 'must snap to nearest valid vertex');

  // Beyond maxSnapM returns null
  assert.equal(snapStopToPolyline(41.5021, 2.4001, poly, 5), null, 'must return null when distance exceeds maxSnapM');
  assert.equal(snapStopToPolyline(41.5500, 2.4500, poly), null);

  // All invalid vertices returns null
  const allInvalid = Array.from({ length: 12 }, () => [null, 'x']);
  assert.equal(snapStopToPolyline(41.5000, 2.4000, allInvalid), null);
}

async function testUserLocationAndPermissionHints() {
  const flush = () => new Promise((resolve) => setImmediate(resolve));

  // 1. Passive startup without navigator.permissions or with prompt/denied does NOT request location or show toast
  for (const permissionState of [null, 'prompt', 'denied', 'reject']) {
    const h = loadMapHarness({ isSecureContext: true, permissionState });
    h.setGeoBehavior((_ok, err) => err({ code: 1 }));
    const tm = new h.TransitMap('map');
    await flush();
    assert.equal(h.getGeoCalls().length, 0, `passive startup (permission=${permissionState}) must not call getCurrentPosition`);
    assert.equal(h.elements.get('user-location-badge'), undefined, `passive startup (permission=${permissionState}) must not create #user-location-badge`);
    assert.equal(tm._lastLocHintState, null);
  }

  // 1b. Passive startup in insecure or unsupported browser stays silent (no toast)
  {
    const h = loadMapHarness({ isSecureContext: false, permissionState: 'granted' });
    const tm = new h.TransitMap('map');
    await flush();
    assert.equal(h.getGeoCalls().length, 0);
    assert.equal(h.elements.get('user-location-badge'), undefined);
    assert.equal(tm._lastLocHintState, null);
  }

  // 1c. Passive startup when permission is 'granted' plots user location automatically and suppresses hints on error
  {
    const h = loadMapHarness({ isSecureContext: true, permissionState: 'granted' });
    h.setGeoBehavior((ok) => ok({ coords: { latitude: 41.54, longitude: 2.44, accuracy: 35 } }));
    const tm = new h.TransitMap('map');
    await flush();
    assert.equal(h.getPermissionQueryCalls(), 1);
    assert.equal(h.getGeoCalls().length, 1, 'granted permission must fetch position passively on startup');
    assert.ok(tm.userLocationMarker, 'granted passive startup must render userLocationMarker');
    assert.equal(h.elements.get('user-location-badge'), undefined, 'granted passive startup must not show hint badge');
  }
  {
    const h = loadMapHarness({ isSecureContext: true, permissionState: 'granted' });
    h.setGeoBehavior((_ok, err) => err({ code: 2 }));
    const tm = new h.TransitMap('map');
    await flush();
    assert.equal(h.getGeoCalls().length, 1);
    assert.equal(h.elements.get('user-location-badge'), undefined, 'passive startup failure must suppress #user-location-badge');
    assert.equal(tm._lastLocHintState, null);
  }

  // 2. Explicit user-initiated request in insecure context shows 'insecure' hint without calling geolocation
  {
    const h = loadMapHarness({ isSecureContext: false });
    const tm = new h.TransitMap('map');
    tm.requestUserLocation({ userInitiated: true });
    assert.equal(h.getGeoCalls().length, 0);
    const badge = h.elements.get('user-location-badge');
    assert.ok(badge, 'location permission badge must be created');
    assert.equal(badge.getAttribute('role'), 'status');
    assert.equal(badge.style.display, 'flex');
    assert.equal(tm._lastLocHintState, 'insecure');
    assert.match(badge.innerHTML, /ca:map\.loc\.insecure/);
  }

  // 3. Explicit user-initiated request in unsupported browser shows 'unsupported'
  {
    const h = loadMapHarness({ isSecureContext: true, hasGeolocation: false });
    const tm = new h.TransitMap('map');
    tm.requestUserLocation({ userInitiated: true });
    const badge = h.elements.get('user-location-badge');
    assert.equal(tm._lastLocHintState, 'unsupported');
    assert.match(badge.innerHTML, /ca:map\.loc\.unsupported/);
  }

  // 4. Denied (code 1) vs error (code 2/3), delegated retry & close clicks, and success marker/circle updates
  {
    const h = loadMapHarness({ isSecureContext: true });
    h.setGeoBehavior((_ok, err) => err({ code: 1 }));
    const tm = new h.TransitMap('map');
    tm.requestUserLocation({ userInitiated: true });

    const badge = h.elements.get('user-location-badge');
    assert.equal(tm._lastLocHintState, 'denied');
    assert.match(badge.innerHTML, /ca:map\.loc\.denied/);
    assert.equal(badge.style.display, 'flex');

    // Retry click hides badge and triggers requestUserLocation -> now return error code 3
    h.setGeoBehavior((_ok, err) => err({ code: 3 }));
    const retryTarget = createDomNode('button');
    retryTarget.className = 'user-location-badge-retry';
    badge.dispatchEvent({ type: 'click', target: retryTarget });
    assert.equal(tm._lastLocHintState, 'error');
    assert.match(badge.innerHTML, /ca:map\.loc\.error/);

    // Next retry succeeds -> hides hint, renders pulsing marker + accuracy circle capped at 500m
    h.setGeoBehavior((ok) => ok({ coords: { latitude: 41.5010, longitude: 2.4010, accuracy: 920 } }));
    badge.dispatchEvent({ type: 'click', target: retryTarget });
    assert.equal(badge.style.display, 'none');
    assert.equal(tm._lastLocHintState, null);
    assert.ok(tm.userLocationMarker, 'userLocationMarker must be created');
    assert.equal(tm.userLocationMarker.options.icon.className, 'user-location-marker');
    assert.match(tm.userLocationMarker.options.icon.html, /user-location-pulse/);
    assert.ok(tm.userLocationAccuracyCircle, 'accuracy circle must be created');
    assert.equal(tm.userLocationAccuracyCircle.options.radius, 500, 'accuracy circle radius must cap at 500m');

    // Subsequent renderUserLocationMarker updates existing marker and circle (still capped at 500m)
    tm.renderUserLocationMarker(41.5020, 2.4020, 750);
    assert.deepEqual(tm.userLocationMarker.setLatLngCalls, [[41.5020, 2.4020]]);
    assert.deepEqual(tm.userLocationAccuracyCircle.setLatLngCalls, [[41.5020, 2.4020]]);
    assert.deepEqual(tm.userLocationAccuracyCircle.setRadiusCalls, [500]);

    // Update with finite radius under cap
    tm.renderUserLocationMarker(41.5025, 2.4025, 85);
    assert.deepEqual(tm.userLocationAccuracyCircle.setRadiusCalls, [500, 85]);

    // Update with accuracyMeters = 0 removes accuracy circle from map and clears reference
    const circleRef = tm.userLocationAccuracyCircle;
    tm.renderUserLocationMarker(41.5030, 2.4030, 0);
    assert.equal(tm.userLocationAccuracyCircle, null);
    assert.ok(tm.map.removedLayers.includes(circleRef), 'accuracy circle must be removed when accuracy drops to 0');

    // Show hint again and test delegated close click -> sets sessionStorage dismissal
    tm.showLocationPermissionHint('denied');
    assert.equal(badge.style.display, 'flex');
    const closeTarget = createDomNode('button');
    closeTarget.className = 'user-location-badge-close';
    badge.dispatchEvent({ type: 'click', target: closeTarget });
    assert.equal(h.sessionMap.get('arribo_loc_hint_dismissed'), '1');
    assert.equal(badge.style.display, 'none');
    assert.equal(tm._lastLocHintState, null);

    // Explicit hideLocationPermissionHint
    tm.showLocationPermissionHint('error');
    assert.equal(badge.style.display, 'flex');
    tm.hideLocationPermissionHint();
    assert.equal(badge.style.display, 'none');
    assert.equal(tm._lastLocHintState, null);
  }
}

function testCongestionHeatmap() {
  const h = loadMapHarness({ initialSession: { arribo_loc_hint_dismissed: '1' } });
  const tm = new h.TransitMap('map');

  // Render with mix of invalid (<2 points, missing coords) and valid segments + XSS payload
  tm.renderCongestionHeatmap([
    { coords: null, label: 'No coords', avgSpeedKmh: 10 },
    { coords: [[41.5000, 2.4000]], label: 'Single point', avgSpeedKmh: 15 },
    {
      coords: [[41.5000, 2.4000], [41.5010, 2.4010]],
      color: '#ef4444',
      label: '<img src=x onerror=alert(1)>',
      avgSpeedKmh: '12 <script>'
    },
    {
      coords: [[41.5010, 2.4010], [41.5020, 2.4020]],
      label: 'Avinguda Central',
      avgSpeedKmh: 28
    }
  ]);

  assert.equal(tm.trafficLayerGroup.clearCalls, 1);
  const layers = tm.trafficLayerGroup.getLayers();
  assert.equal(layers.length, 2, 'segments with fewer than 2 points must be skipped');

  assert.equal(layers[0].options.color, '#ef4444');
  assert.equal(layers[0].tooltipOptions.sticky, true);
  assert.equal(layers[0].tooltipOptions.className, 'traffic-tooltip');
  assert.doesNotMatch(layers[0].tooltipHtml, /<img|<script>/, 'tooltip HTML must escape untrusted label and speed');
  assert.match(layers[0].tooltipHtml, /&lt;img src=x onerror=alert\(1\)&gt;/);
  assert.match(layers[0].tooltipHtml, /12 &lt;script&gt;/);

  // Second segment uses default green color when color is omitted
  assert.equal(layers[1].options.color, '#10b981');
  assert.match(layers[1].tooltipHtml, /<strong>Avinguda Central<\/strong> • 28 km\/h/);

  // Re-rendering clears prior layers first
  tm.renderCongestionHeatmap([
    { coords: [[41.5030, 2.4030], [41.5040, 2.4040]], label: 'Segment Nou', avgSpeedKmh: 31 }
  ]);
  assert.equal(tm.trafficLayerGroup.clearCalls, 2);
  assert.equal(tm.trafficLayerGroup.getLayers().length, 1);

  // clearCongestionHeatmap empties trafficLayerGroup
  tm.clearCongestionHeatmap();
  assert.equal(tm.trafficLayerGroup.clearCalls, 3);
  assert.equal(tm.trafficLayerGroup.getLayers().length, 0);

  // Safe when trafficLayerGroup is null
  tm.trafficLayerGroup = null;
  tm.clearCongestionHeatmap();
}

function testOnLangChange() {
  const h = loadMapHarness({ initialSession: { arribo_loc_hint_dismissed: '1' }, lang: 'ca' });
  const tm = new h.TransitMap('map');

  const routeBadgeCalls = [];
  const itineraryCalls = [];
  const popupCalls = [];

  tm.updateRouteSourceBadge = (info) => routeBadgeCalls.push({ lang: h.i18n.lang, info: info ? { ...info } : info });
  tm.renderItinerary = (itinerary, opts) => itineraryCalls.push({ lang: h.i18n.lang, itinerary, opts: opts ? { ...opts } : opts });
  tm.buildBusPopupHtml = (busData, popupCtx) => {
    popupCalls.push({ lang: h.i18n.lang, busData, popupCtx });
    return `<div data-lang="${h.i18n.lang}">${busData.vehicleRef}</div>`;
  };

  // Seed geometry info, visible location banner, standalone itinerary, primary/secondary stops, and bus markers
  tm._lastGeometryInfo = { source: 'official', points: 42 };
  tm.showLocationPermissionHint('denied');
  tm.isItineraryMode = true;
  tm._lastItinerary = { legs: [{ mode: 'BUS' }] };

  const primaryNormal = new h.MockMarker([41.5000, 2.4000]);
  primaryNormal._stopMeta = { name: 'Plaça Nord', seq: 1, isCancelled: false };
  const primaryCancelled = new h.MockMarker([41.5010, 2.4000]);
  primaryCancelled._stopMeta = { name: 'Parc Est', seq: 2, isCancelled: true };
  const secondaryStop = new h.MockMarker([41.5020, 2.4000]);
  secondaryStop._stopMeta = { name: 'Terminal Sud', seq: 3 };

  tm.stopMarkers = [primaryNormal, primaryCancelled];
  tm.secondaryStopMarkers = [secondaryStop];

  const busMarker = new h.MockMarker([41.5005, 2.4005]);
  tm.busMarkersMap.set('trip-1', {
    marker: busMarker,
    busData: { vehicleId: '2670', vehicleRef: '2670', lineCode: 'L1', isEstimated: false },
    popupCtx: { isGhost: false, isEst: false, lineCode: 'L1' }
  });

  // Switch language to English and trigger arribo:lang event
  h.i18n.setLang('en');
  h.dispatchDocEvent('arribo:lang');

  // 1. Route source badge refreshed
  assert.equal(routeBadgeCalls.length, 1);
  assert.equal(routeBadgeCalls[0].lang, 'en');
  assert.deepEqual(routeBadgeCalls[0].info, { source: 'official', points: 42 });

  // 2. Visible location banner refreshed in new language
  const locBadge = h.elements.get('user-location-badge');
  assert.match(locBadge.innerHTML, /en:map\.loc\.denied/);

  // 3. Standalone itinerary re-rendered with fitBounds: false
  assert.equal(itineraryCalls.length, 1);
  assert.equal(itineraryCalls[0].lang, 'en');
  assert.deepEqual(itineraryCalls[0].opts, { fitBounds: false });

  // 4. Primary (normal & cancelled) and secondary stop ARIA labels refreshed
  assert.match(primaryNormal.getElement().getAttribute('aria-label'), /^en:map\.stop\.ariaLabel:/);
  assert.match(primaryCancelled.getElement().getAttribute('aria-label'), /^en:map\.stop\.ariaCancelled:/);
  assert.match(secondaryStop.getElement().getAttribute('aria-label'), /^en:map\.stop\.ariaDir2:/);
  assert.equal(secondaryStop.options.title, secondaryStop.getElement().getAttribute('aria-label'));

  // 5. Bus popup HTML and vehicle ARIA label refreshed
  assert.equal(popupCalls.length, 1);
  assert.equal(busMarker._popupHtml, '<div data-lang="en">2670</div>');
  assert.match(busMarker.getElement().getAttribute('aria-label'), /^en:map\.vehicle\.ariaLabel:/);

  // 6. When location badge is hidden and window.planApp is present, neither location hint nor standalone itinerary re-runs
  tm.hideLocationPermissionHint();
  h.sandbox.planApp = {};
  h.i18n.setLang('es');
  tm.onLangChange();
  assert.equal(itineraryCalls.length, 1, 'must skip standalone itinerary refresh when window.planApp exists');
  assert.equal(locBadge.style.display, 'none', 'must not reopen hidden location banner on language change');
  assert.equal(busMarker._popupHtml, '<div data-lang="es">2670</div>');
}

async function main() {
  testSnapStopToPolyline();
  await testUserLocationAndPermissionHints();
  testCongestionHeatmap();
  testOnLangChange();
  console.log('PASS map_location_heatmap_i18n_test (all 8 audited public/js/features/map/ functions verified)');
}

main().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
