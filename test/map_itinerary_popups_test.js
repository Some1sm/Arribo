'use strict';

/**
 * test/map_itinerary_popups_test.js
 *
 * Offline vm.runInContext tests for TransitMap in public/js/features/map/:
 *  - renderItinerary (polylines, arrows, intermediate dots, walking legs, safe colors, fitBounds)
 *  - openItineraryStopPopup (board/transfer/alight/pass roles, async departures, error/empty fallbacks, stale seq cancellation)
 *  - layoutItineraryBadges (compact zoom <= 10 toggling, non-overlapping --badge-dx / --badge-dy collision offsets)
 *  - buildBusPopupHtml (live GPS, estimated, ghost, terminal layover, special service, GTFS-RT train delegation)
 *  - renderVehicleTrail (invalid point filtering, 2 km jump segmentation, previous trail cleanup)
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createDeferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function flushMicrotasks(turns = 8) {
  let p = Promise.resolve();
  for (let i = 0; i < turns; i++) p = p.then(() => {});
  return p;
}

function createMockStyle() {
  const customProps = new Map();
  return {
    setProperty(k, v) { customProps.set(String(k), String(v)); },
    getPropertyValue(k) { return customProps.get(String(k)) || ''; },
    _props: customProps
  };
}

function createMockElement(html = '', id = '', dims = {}) {
  const attrs = new Map();
  const classes = new Set();
  const children = [];
  const style = createMockStyle();
  const el = {
    id,
    innerHTML: html,
    textContent: '',
    title: '',
    className: '',
    offsetWidth: dims.width || 0,
    offsetHeight: dims.height || 0,
    style,
    attributes: attrs,
    children,
    classList: {
      add(...cs) { cs.forEach((c) => classes.add(c)); },
      remove(...cs) { cs.forEach((c) => classes.delete(c)); },
      toggle(cls, force) {
        const next = force === undefined ? !classes.has(cls) : Boolean(force);
        if (next) classes.add(cls);
        else classes.delete(cls);
        return next;
      },
      contains(cls) { return classes.has(cls); }
    },
    setAttribute(k, v) { attrs.set(String(k), String(v)); },
    getAttribute(k) { return attrs.has(String(k)) ? attrs.get(String(k)) : null; },
    removeAttribute(k) { attrs.delete(String(k)); },
    appendChild(child) {
      children.push(child);
      return child;
    },
    addEventListener() {},
    querySelector(sel) {
      if (sel === '.itinerary-node-badge' && html.includes('itinerary-node-badge')) {
        if (!this._badgeEl) {
          this._badgeEl = createMockElement('', '', {
            width: dims.width || 190,
            height: dims.height || 42
          });
        }
        return this._badgeEl;
      }
      if (sel === '.stop-marker-dot') return this._dot || (this._dot = createMockElement());
      return null;
    }
  };
  return el;
}

function createExtendedMockLeaflet({ onPopupOpen } = {}) {
  const createdPolylines = [];
  const createdCircleMarkers = [];
  const createdMarkers = [];
  const createdPopups = [];
  const removedLayers = [];
  const fitBoundsCalls = [];
  const layerGroups = [];
  let pointProjector = (ll) => ({
    x: Math.round((Number(ll.lng) - 2.40) * 10000),
    y: Math.round((41.58 - Number(ll.lat)) * 10000)
  });

  function attachEventApi(obj) {
    const handlers = new Map();
    obj._handlers = handlers;
    obj.on = function on(ev, fn) {
      if (!handlers.has(ev)) handlers.set(ev, []);
      handlers.get(ev).push(fn);
      return this;
    };
    obj.trigger = function trigger(ev, payload) {
      for (const fn of handlers.get(ev) || []) fn(payload);
    };
    return obj;
  }

  const L = {
    canvas: () => ({}),
    latLng: (lat, lng) => ({ lat: Number(lat), lng: Number(lng) }),
    latLngBounds: (points) => ({
      _points: Array.isArray(points) ? points.map((p) => [...p]) : [],
      isValid: () => Array.isArray(points) && points.length > 0
    }),
    tileLayer: () => ({ addTo() { return this; } }),
    control: { zoom: () => ({ addTo() { return this; } }) },
    layerGroup: () => {
      const lg = {
        clearCalls: 0,
        _layers: [],
        addTo() { return this; },
        addLayer(layer) {
          if (layer && typeof layer === 'object') layer._added = true;
          this._layers.push(layer);
          return this;
        },
        clearLayers() {
          this.clearCalls++;
          this._layers = [];
          return this;
        }
      };
      layerGroups.push(lg);
      return lg;
    },
    featureGroup: class {
      getBounds() { return { isValid: () => false }; }
    },
    polyline: (coords, options = {}) => {
      const poly = attachEventApi({
        _type: 'polyline',
        _coords: Array.from(coords || [], (p) => (Array.isArray(p) ? [p[0], p[1]] : p)),
        options: { ...options },
        _tooltip: null,
        _added: false,
        addTo(targetMap) {
          this._added = true;
          this._addedTo = targetMap;
          return this;
        },
        bindTooltip(html, tooltipOpts) {
          this._tooltip = { html, opts: { ...tooltipOpts } };
          return this;
        },
        getLatLngs() {
          return (coords || []).map(([lat, lng]) => ({ lat, lng }));
        }
      });
      createdPolylines.push(poly);
      return poly;
    },
    circleMarker: (latLng, options = {}) => {
      const cm = attachEventApi({
        _type: 'circleMarker',
        _latLng: Array.isArray(latLng) ? { lat: latLng[0], lng: latLng[1] } : latLng,
        options: { ...options },
        _tooltip: null,
        _added: false,
        addTo() { this._added = true; return this; },
        getLatLng() { return this._latLng; },
        bindTooltip(html, tooltipOpts) {
          this._tooltip = { html, opts: { ...tooltipOpts } };
          return this;
        }
      });
      createdCircleMarkers.push(cm);
      return cm;
    },
    divIcon: (opts) => ({ ...opts }),
    marker: (latLng, options = {}) => {
      const iconSize = Array.isArray(options.icon?.iconSize) ? options.icon.iconSize : [190, 42];
      const rootEl = createMockElement(options.icon?.html || '', '', {
        width: iconSize[0],
        height: iconSize[1]
      });
      const marker = attachEventApi({
        _type: 'marker',
        _latLng: Array.isArray(latLng) ? { lat: latLng[0], lng: latLng[1] } : latLng,
        options: { ...options },
        _el: rootEl,
        _tooltip: null,
        _added: false,
        addTo() { this._added = true; return this; },
        getElement() { return this._added ? this._el : null; },
        getLatLng() { return this._latLng; },
        setLatLng(ll) {
          this._latLng = Array.isArray(ll) ? { lat: ll[0], lng: ll[1] } : ll;
          return this;
        },
        setZIndexOffset(z) { this.options.zIndexOffset = z; return this; },
        bindTooltip(html, tooltipOpts) {
          this._tooltip = { html, opts: { ...tooltipOpts } };
          return this;
        },
        bindPopup() { return this; },
        isPopupOpen() { return false; },
        setPopupContent() { return this; },
        openTooltip() { return this; },
        openPopup() { return this; }
      });
      createdMarkers.push(marker);
      return marker;
    },
    popup: (options = {}) => {
      const popup = {
        options: { ...options },
        latLng: null,
        content: '',
        openedOn: null,
        setLatLng(ll) { this.latLng = [...ll]; return this; },
        setContent(html) { this.content = String(html); return this; },
        openOn(targetMap) {
          this.openedOn = targetMap;
          createdPopups.push(this);
          if (onPopupOpen) onPopupOpen(this);
          return this;
        }
      };
      return popup;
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
        latLngToContainerPoint(ll) { return pointProjector(ll); },
        fitBounds(bounds, opts) {
          fitBoundsCalls.push({ bounds, opts: JSON.parse(JSON.stringify(opts || {})) });
          return this;
        },
        setView() { return this; },
        getContainer() { return this._container; }
      };
    }
  };

  return {
    L,
    createdPolylines,
    createdCircleMarkers,
    createdMarkers,
    createdPopups,
    removedLayers,
    fitBoundsCalls,
    layerGroups,
    setPointProjector(fn) { pointProjector = fn; }
  };
}

function loadMapEnvironment({ fetchImpl } = {}) {
  const listeners = new Map();
  const domById = new Map();
  const popupDepBoxes = new Map();
  const rafQueue = [];

  const leaflet = createExtendedMockLeaflet({
    onPopupOpen(popup) {
      const match = popup.content.match(/data-popup-seq="(\d+)"/);
      if (match) {
        const seq = match[1];
        popupDepBoxes.set(seq, createMockElement(popup.content));
      }
    }
  });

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
    getElementById(id) { return domById.get(id) || null; },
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
    querySelector(sel) {
      const m = String(sel).match(/\.itin-stop-deps\[data-popup-seq="(\d+)"\]/);
      if (m) return popupDepBoxes.get(m[1]) || null;
      return null;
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

  let activeFetch = fetchImpl || (async () => ({ ok: true, status: 200, json: async () => ({ departures: [] }) }));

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
    encodeURIComponent,
    decodeURIComponent,
    L: leaflet.L,
    fetch: (...args) => activeFetch(...args),
    setTimeout: () => 0,
    clearTimeout: () => {},
    requestAnimationFrame: (fn) => {
      rafQueue.push(fn);
      return rafQueue.length;
    },
    cancelAnimationFrame: () => {},
    matchMedia: () => ({ matches: false, addEventListener() {} }),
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

  const mapInst = new sandbox.TransitMap('map');

  return {
    sandbox,
    mapInst,
    leaflet,
    popupDepBoxes,
    rafQueue,
    flushRaf() {
      while (rafQueue.length > 0) {
        const fn = rafQueue.shift();
        fn();
      }
    },
    setFetch(fn) { activeFetch = fn; }
  };
}

function makeTwoLegItinerary() {
  // Coordinates spaced ~1.8 km along leg 1 so createDirectionalArrows (>800m) emits arrows
  return {
    legs: [
      {
        lineId: 'L1',
        lineCode: 'L1',
        lineColor: 'javascript:alert(1)', // unsafe -> should fall back to #0ea5e9
        direction: 0,
        destination: 'Hospital <North>',
        departureTime: '14:10',
        isRealTime: true,
        stopsCount: 1,
        durationMinutes: 6,
        polyline: [
          [41.530, 2.440],
          [41.538, 2.440],
          [41.546, 2.440],
          ['bad', null] // invalid point should be filtered out
        ],
        fromStop: { id: 'S1', code: '101', name: 'Origin <Plaza>', lat: 41.530, lon: 2.440 },
        toStop: { id: 'S3', code: '103', name: 'Transfer Hub', lat: 41.546, lon: 2.440 },
        intermediateStops: [
          { id: 'S1', name: 'Origin <Plaza>', lat: 41.530, lon: 2.440 },
          { id: 'S2', code: '102', name: 'Midway Stop', lat: 41.538, lon: 2.440 },
          { id: 'S3', name: 'Transfer Hub', lat: 41.546, lon: 2.440 }
        ]
      },
      {
        lineId: 'L2',
        lineCode: 'L2',
        lineColor: '#16a34a',
        direction: 1,
        destination: 'Harbor Pier',
        departureTime: '14:22',
        isRealTime: false,
        stopsCount: 3,
        travelTimeMins: 9,
        polyline: [
          [41.547, 2.442],
          [41.547, 2.455]
        ],
        fromStop: { id: 'S4', code: '201', name: 'Transfer Annex', lat: 41.547, lon: 2.442 },
        toStop: { id: 'S6', code: '203', name: 'Harbor Pier', lat: 41.547, lon: 2.455 },
        intermediateStops: [
          { id: 'S4', name: 'Transfer Annex', lat: 41.547, lon: 2.442 },
          { id: 'S5', code: '202', name: 'Park Gate', lat: 41.547, lon: 2.449 },
          { id: 'S6', name: 'Harbor Pier', lat: 41.547, lon: 2.455 }
        ]
      }
    ],
    walkToFirstStop: {
      distanceMeters: 180,
      walkingMinutes: 2,
      approximate: false,
      fromName: 'Start <Street>',
      from: [41.528, 2.439],
      to: [41.530, 2.440]
    },
    transferWalk: {
      distanceMeters: 110,
      walkingMinutes: 2,
      approximate: true,
      from: [41.546, 2.440],
      to: [41.547, 2.442]
    },
    walkFromLastStop: {
      distanceMeters: 240,
      walkingMinutes: 3,
      approximate: true,
      from: [41.547, 2.455],
      to: [41.548, 2.457],
      toName: 'Pier <4>'
    }
  };
}

async function testRenderItinerary() {
  const env = loadMapEnvironment();
  const itin = makeTwoLegItinerary();

  env.mapInst.renderItinerary(itin);

  assert.equal(env.mapInst.isItineraryMode, true);
  assert.equal(env.mapInst._lastItinerary, itin);

  // Polylines: 2 bus legs * (casing + core) + 3 walking legs = 7 polylines
  assert.equal(env.leaflet.createdPolylines.length, 7);

  // Leg 0 core polyline had unsafe color -> fell back to #0ea5e9
  const leg0Casing = env.leaflet.createdPolylines[0];
  const leg0Core = env.leaflet.createdPolylines[1];
  assert.equal(leg0Casing.options.color, '#000000');
  assert.equal(leg0Core.options.color, '#0ea5e9');
  assert.equal(leg0Core._coords.length, 3); // invalid 4th point filtered out
  assert.ok(leg0Core._tooltip.html.includes('<strong>L1</strong>'));
  assert.ok(leg0Core._tooltip.html.includes('Hospital &lt;North&gt;'));

  // Leg 1 core polyline kept valid hex color #16a34a
  const leg1Core = env.leaflet.createdPolylines[3];
  assert.equal(leg1Core.options.color, '#16a34a');

  // Walking legs are dashed
  const walkPolys = env.leaflet.createdPolylines.slice(4);
  assert.equal(walkPolys.length, 3);
  assert.equal(walkPolys[0].options.color, '#38bdf8');
  assert.equal(walkPolys[0].options.dashArray, '6, 8');
  assert.equal(walkPolys[1].options.color, '#f59e0b');
  assert.equal(walkPolys[2].options.color, '#f59e0b');
  assert.ok(walkPolys.every((w) => w._tooltip && w._tooltip.html.length > 0));

  // Directional arrows created for long polylines
  const arrowMarkers = env.leaflet.createdMarkers.filter((m) => m.options.icon?.className === 'polyline-dir-arrow');
  assert.ok(arrowMarkers.length >= 2, `expected directional arrows, got ${arrowMarkers.length}`);

  // Intermediate stop dots: 1 per leg (slice(1, -1)) = 2 circleMarkers
  assert.equal(env.leaflet.createdCircleMarkers.length, 2);
  assert.ok(env.leaflet.createdCircleMarkers[0]._tooltip.html.includes('Midway Stop'));
  assert.equal(env.leaflet.createdCircleMarkers[0].options.color, '#0ea5e9');
  assert.ok(env.leaflet.createdCircleMarkers[1]._tooltip.html.includes('Park Gate'));
  assert.equal(env.leaflet.createdCircleMarkers[1].options.color, '#16a34a');

  // Origin + destination address pin markers (2 pins)
  const addressPins = env.leaflet.createdMarkers.filter((m) => m.options.icon?.className === 'custom-itinerary-pin');
  assert.equal(addressPins.length, 2);
  assert.ok(addressPins[0]._tooltip.html.includes('Start &lt;Street&gt;'));
  assert.ok(addressPins[1]._tooltip.html.includes('Pier &lt;4&gt;'));

  // Badge markers: board + transfer + destination = 3 badges
  assert.equal(env.mapInst._itineraryBadgeMarkers.length, 3);
  const originBadgeHtml = env.mapInst._itineraryBadgeMarkers[0].marker.options.icon.html;
  assert.ok(originBadgeHtml.includes('--node-color:#10b981'), 'unsafe origin color should fall back to #10b981');
  assert.ok(originBadgeHtml.includes('Origin &lt;Plaza&gt;'));
  assert.ok(originBadgeHtml.includes('14:10'));
  assert.ok(
    originBadgeHtml.includes('<div class="node-name node-name--row"><span class="node-name-text">Origin &lt;Plaza&gt;</span><span class="itinerary-node-rt '),
    'boarding badge must render .node-name-text beside .itinerary-node-rt inside .node-name--row'
  );

  const transferBadgeHtml = env.mapInst._itineraryBadgeMarkers[1].marker.options.icon.html;
  assert.ok(
    transferBadgeHtml.includes('<div class="node-name node-name--row"><span class="node-name-text">Transfer Hub</span><span class="itinerary-node-rt '),
    'transfer badge must render .node-name-text beside .itinerary-node-rt inside .node-name--row'
  );

  const destBadgeHtml = env.mapInst._itineraryBadgeMarkers[2].marker.options.icon.html;
  assert.ok(destBadgeHtml.includes('<div class="node-name">'), 'alight badge keeps plain .node-name');
  assert.ok(!destBadgeHtml.includes('node-name--row'), 'alight badge must not use .node-name--row');

  // CSS contract: .node-name-text truncates with ellipsis and .itinerary-node-rt never shrinks/wraps
  const itineraryCss = fl.read('public/css/components/itinerary.css').replace(/\/\*[\s\S]*?\*\//g, '');
  const extractRule = (selector) => {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const blocks = [...itineraryCss.matchAll(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`, 'g'))].map((m) => m[1]);
    assert.ok(blocks.length > 0, `missing CSS rule for ${selector}`);
    return blocks.join('\n');
  };
  const nameTextRule = extractRule('.itinerary-node-badge .node-name-text');
  assert.match(nameTextRule, /min-width:\s*0\b/, '.node-name-text must set min-width: 0');
  assert.match(nameTextRule, /overflow:\s*hidden\b/, '.node-name-text must set overflow: hidden');
  assert.match(nameTextRule, /text-overflow:\s*ellipsis\b/, '.node-name-text must set text-overflow: ellipsis');
  assert.match(nameTextRule, /white-space:\s*nowrap\b/, '.node-name-text must set white-space: nowrap');

  const rtRule = extractRule('.itinerary-node-rt');
  assert.match(rtRule, /flex-shrink:\s*0\b/, '.itinerary-node-rt must set flex-shrink: 0');
  assert.match(rtRule, /white-space:\s*nowrap\b/, '.itinerary-node-rt must set white-space: nowrap');

  const rowRule = extractRule('.itinerary-node-badge .node-name--row');
  const rowMax = Number(rowRule.match(/max-width:\s*(\d+)px/)?.[1]);
  assert.ok(rowMax > 140, `expected widened .node-name--row max-width > 140px, got ${rowMax}`);

  const compactRowRule = extractRule('.itinerary-node-badge.is-compact .node-name--row');
  const compactRowMax = Number(compactRowRule.match(/max-width:\s*(\d+)px/)?.[1]);
  assert.ok(compactRowMax > 115, `expected widened compact .node-name--row max-width > 115px, got ${compactRowMax}`);

  // fitBounds called by default
  assert.equal(env.leaflet.fitBoundsCalls.length, 1);
  assert.deepEqual(env.leaflet.fitBoundsCalls[0].opts, { padding: [60, 60], maxZoom: 16 });

  // requestAnimationFrame scheduled layoutItineraryBadges
  assert.equal(env.rafQueue.length, 1);
  env.flushRaf();

  // Clicking an intermediate circleMarker opens the 'pass' popup
  env.leaflet.createdCircleMarkers[0].trigger('click');
  assert.equal(env.leaflet.createdPopups.length, 1);
  assert.ok(env.leaflet.createdPopups[0].content.includes('Midway Stop'));
  assert.ok(env.leaflet.createdPopups[0].content.includes('2'));
  assert.ok(env.leaflet.createdPopups[0].content.includes('3'));

  // fitBounds: false skips fitBounds; walks <= 5m skipped
  const shortItin = {
    legs: [itin.legs[0]],
    walkToFirstStop: { distanceMeters: 5, walkingMinutes: 1, from: [41.529, 2.440], to: [41.530, 2.440] },
    walkFromLastStop: { distanceMeters: 4, walkingMinutes: 1, from: [41.546, 2.440], to: [41.5461, 2.440] }
  };
  const prevFitCount = env.leaflet.fitBoundsCalls.length;
  const prevPolyCount = env.leaflet.createdPolylines.length;
  env.mapInst.renderItinerary(shortItin, { fitBounds: false });
  assert.equal(env.leaflet.fitBoundsCalls.length, prevFitCount);
  // Only casing + core for 1 leg (no walking polylines)
  assert.equal(env.leaflet.createdPolylines.length - prevPolyCount, 2);

  ok('renderItinerary draws polylines, arrows, intermediate stop dots, walking legs, safe colors, and fitBounds');
}

async function testOpenItineraryStopPopup() {
  const fetchCalls = [];
  const pendingFetches = [];
  const env = loadMapEnvironment({
    fetchImpl: (url) => {
      fetchCalls.push(url);
      const d = createDeferred();
      pendingFetches.push(d);
      return d.promise;
    }
  });

  const leg1 = {
    lineId: 'L1',
    lineCode: 'L1',
    lineColor: '#e11d48',
    direction: 0,
    destination: 'Hospital <North>',
    departureTime: '14:15'
  };
  const leg2 = {
    lineId: 'L2',
    lineCode: 'L2',
    lineColor: '#0ea5e9',
    direction: 1,
    destination: 'Harbor',
    departureTime: '14:28'
  };

  // 1. Board role + async departure rendering (max 3 rows, live vs scheduled, <=0 / <1 / >=1 min)
  env.mapInst.openItineraryStopPopup([41.535, 2.441], {
    stop: { id: 'S1', code: '101', name: 'Central <Plaza>' },
    leg: leg1,
    role: 'board'
  });
  assert.equal(env.leaflet.createdPopups.length, 1);
  const p1 = env.leaflet.createdPopups[0];
  assert.deepEqual(p1.latLng, [41.535, 2.441]);
  assert.ok(p1.content.includes('Central &lt;Plaza&gt;'));
  assert.ok(p1.content.includes('#101'));
  assert.ok(p1.content.includes('14:15'));
  assert.ok(p1.content.includes('/#lL1'));
  assert.ok(p1.content.includes('google.com/maps/search'));
  assert.equal(fetchCalls[0], '/api/line/L1/stop/S1/departures?direction=0');

  pendingFetches[0].resolve({
    ok: true,
    json: async () => ({
      data: {
        departures: [
          { minutesAway: 0, clockTime: '14:15', isRealTime: true },
          { minutesAway: 0.4, clockTime: '14:16', isRealTime: true },
          { minutesAway: 7.4, clockTime: '14:22', isRealTime: false },
          { minutesAway: 15, clockTime: '14:30', isRealTime: false } // 4th should be sliced out
        ]
      }
    })
  });
  await flushMicrotasks();

  const box1 = env.popupDepBoxes.get('1');
  assert.ok(box1.innerHTML.includes('is-live'));
  assert.ok(box1.innerHTML.includes('● '));
  assert.ok(box1.innerHTML.includes('&lt;1 min'));
  assert.ok(box1.innerHTML.includes('7 min'));
  assert.ok(box1.innerHTML.includes('14:22'));
  assert.ok(!box1.innerHTML.includes('14:30'), 'only top 3 departures should be rendered');

  // 2. Transfer role renders prevLeg muted badge + arrow, and tests empty departures fallback
  env.mapInst.openItineraryStopPopup([41.540, 2.445], {
    stop: { id: 'S2', name: 'Hub' },
    leg: leg2,
    prevLeg: leg1,
    role: 'transfer'
  });
  const p2 = env.leaflet.createdPopups[1];
  assert.ok(p2.content.includes('itin-stop-badge-muted'));
  assert.ok(p2.content.includes('>L1<'));
  assert.ok(p2.content.includes('>L2<'));
  assert.ok(p2.content.includes('14:28'));

  pendingFetches[1].resolve({
    ok: true,
    json: async () => ({ departures: [] })
  });
  await flushMicrotasks();
  const box2 = env.popupDepBoxes.get('2');
  assert.ok(box2.innerHTML.includes('itin-stop-dep-empty'));

  // 3. Alight role omits departure time pill, and failed fetch renders empty fallback
  env.mapInst.openItineraryStopPopup([41.548, 2.455], {
    stop: { id: 'S3', name: 'Terminus' },
    leg: leg2,
    role: 'alight'
  });
  const p3 = env.leaflet.createdPopups[2];
  assert.ok(!p3.content.includes('itin-stop-time'));
  pendingFetches[2].reject(new Error('network error'));
  await flushMicrotasks();
  const box3 = env.popupDepBoxes.get('3');
  assert.ok(box3.innerHTML.includes('itin-stop-dep-empty'));

  // 4. Pass role without stopId skips fetch and omits .itin-stop-deps
  const fetchCountBefore = fetchCalls.length;
  env.mapInst.openItineraryStopPopup([41.542, 2.448], {
    stop: { name: 'Unnamed Waypoint' },
    leg: leg1,
    role: 'pass',
    stopNum: 2,
    totalStops: 5
  });
  assert.equal(fetchCalls.length, fetchCountBefore);
  const p4 = env.leaflet.createdPopups[3];
  assert.ok(!p4.content.includes('itin-stop-deps'));
  assert.ok(p4.content.includes('2') && p4.content.includes('5'));

  // 5. Stale-response cancellation via _itinStopPopupSeq
  env.mapInst.openItineraryStopPopup([41.535, 2.441], {
    stop: { id: 'S_OLD', name: 'Old Stop' },
    leg: leg1,
    role: 'board'
  }); // seq 5 -> pendingFetches[3]
  const oldBox = env.popupDepBoxes.get('5');
  const oldInitialHtml = oldBox.innerHTML;

  env.mapInst.openItineraryStopPopup([41.547, 2.455], {
    stop: { id: 'S_NEW', name: 'New Stop' },
    leg: leg2,
    role: 'board'
  }); // seq 6 -> pendingFetches[4]
  const newBox = env.popupDepBoxes.get('6');

  // Resolve newer fetch first
  pendingFetches[4].resolve({
    ok: true,
    json: async () => ({ departures: [{ minutesAway: 3, clockTime: '14:31', isRealTime: true }] })
  });
  await flushMicrotasks();
  assert.ok(newBox.innerHTML.includes('3 min'));

  // Now resolve older stale fetch -> must be ignored (oldBox untouched, newBox untouched)
  pendingFetches[3].resolve({
    ok: true,
    json: async () => ({ departures: [{ minutesAway: 99, clockTime: '16:00', isRealTime: false }] })
  });
  await flushMicrotasks();
  assert.equal(oldBox.innerHTML, oldInitialHtml);
  assert.ok(!newBox.innerHTML.includes('99 min'));

  ok('openItineraryStopPopup handles all roles, async departures, fallbacks, and _itinStopPopupSeq stale cancellation');
}

async function testLayoutItineraryBadges() {
  const env = loadMapEnvironment();
  const itin = makeTwoLegItinerary();

  // Force all 3 itinerary badges to project to the exact same screen pixel (400, 300)
  env.leaflet.setPointProjector(() => ({ x: 400, y: 300 }));
  env.mapInst.map.setZoomForTest(10); // <= 10 -> compact mode
  env.mapInst.renderItinerary(itin);
  env.flushRaf();

  assert.equal(env.mapInst._itineraryBadgeMarkers.length, 3);
  const pad = 8;
  const boxes = [];

  for (const item of env.mapInst._itineraryBadgeMarkers) {
    const el = item.marker.getElement().querySelector('.itinerary-node-badge');
    assert.equal(el.classList.contains('is-compact'), true, 'zoom 10 should add is-compact');
    const dx = Number(el.style.getPropertyValue('--badge-dx').replace('px', ''));
    const dy = Number(el.style.getPropertyValue('--badge-dy').replace('px', ''));
    assert.ok(Number.isFinite(dx) && Number.isFinite(dy));
    const l = 400 - item.anchorX + dx - pad;
    const t = 300 - item.anchorY + dy - pad;
    boxes.push({ l, t, r: l + el.offsetWidth + pad * 2, b: t + el.offsetHeight + pad * 2, dx, dy });
  }

  // First badge stays at (0, 0), colliding badges must be shifted away with zero overlap
  assert.equal(boxes[0].dx, 0);
  assert.equal(boxes[0].dy, 0);
  assert.ok(boxes[1].dx !== 0 || boxes[1].dy !== 0, 'second colliding badge must be offset');
  assert.ok(boxes[2].dx !== 0 || boxes[2].dy !== 0, 'third colliding badge must be offset');

  for (let i = 0; i < boxes.length; i++) {
    for (let j = i + 1; j < boxes.length; j++) {
      const ox = Math.max(0, Math.min(boxes[i].r, boxes[j].r) - Math.max(boxes[i].l, boxes[j].l));
      const oy = Math.max(0, Math.min(boxes[i].b, boxes[j].b) - Math.max(boxes[i].t, boxes[j].t));
      assert.equal(ox * oy, 0, `badges ${i} and ${j} should not overlap`);
    }
  }

  // Zoom 13 (> 10) removes is-compact, and well-separated points all remain at (0, 0)
  let seqIdx = 0;
  env.leaflet.setPointProjector(() => ({ x: 100 + seqIdx++ * 400, y: 200 }));
  env.mapInst.map.setZoomForTest(13);
  env.mapInst.layoutItineraryBadges();

  for (const item of env.mapInst._itineraryBadgeMarkers) {
    const el = item.marker.getElement().querySelector('.itinerary-node-badge');
    assert.equal(el.classList.contains('is-compact'), false, 'zoom 13 should remove is-compact');
    assert.equal(el.style.getPropertyValue('--badge-dx'), '0px');
    assert.equal(el.style.getPropertyValue('--badge-dy'), '0px');
  }

  // Narrow mobile viewport (360x600): switches to is-compact and clamps right-edge markers inside [0, 360]
  env.mapInst.map.getSize = () => ({ x: 360, y: 600 });
  const mobilePoints = [{ x: 340, y: 260 }, { x: 25, y: 30 }, { x: 200, y: 400 }];
  let mobileIdx = 0;
  env.leaflet.setPointProjector(() => mobilePoints[mobileIdx++ % mobilePoints.length]);
  env.mapInst.map.setZoomForTest(14);
  env.mapInst.layoutItineraryBadges();

  for (let i = 0; i < env.mapInst._itineraryBadgeMarkers.length; i++) {
    const item = env.mapInst._itineraryBadgeMarkers[i];
    const el = item.marker.getElement().querySelector('.itinerary-node-badge');
    assert.equal(el.classList.contains('is-compact'), true, 'narrow 360px map enables is-compact even at zoom 14');
    const dx = Number(el.style.getPropertyValue('--badge-dx').replace('px', ''));
    const p = mobilePoints[i];
    const rawL = p.x - item.anchorX + dx;
    const rawR = rawL + el.offsetWidth;
    assert.ok(rawL >= 0, `badge ${i} left (${rawL}) must be >= 0 on 360px map`);
    assert.ok(rawR <= 360, `badge ${i} right (${rawR}) must be <= 360 on 360px map`);
  }

  ok('layoutItineraryBadges toggles is-compact at zoom <= 10 or narrow widths, resolves overlaps, and clamps within 360px bounds');
}

async function testBuildBusPopupHtml() {
  const env = loadMapEnvironment();
  const { mapInst, sandbox } = env;

  // 1. GTFS-RT train delegation
  const trainCalls = [];
  sandbox.buildTrainPopupHtml = (bus, meta) => {
    trainCalls.push({ bus, meta });
    return '<div class="train-popup-delegated">R1 Train</div>';
  };
  const trainHtml = mapInst.buildBusPopupHtml(
    { positionSource: 'gtfsrt', agency: 'Rodalies', attribution: 'Renfe', lat: 41.53, lon: 2.44 },
    {}
  );
  assert.equal(trainHtml, '<div class="train-popup-delegated">R1 Train</div>');
  assert.equal(trainCalls.length, 1);
  assert.equal(trainCalls[0].meta.name, 'Rodalies');
  assert.equal(trainCalls[0].meta.attribution, 'Renfe');

  // 2. Live GPS bus with critical delay, off-route notice, chips, route ribbon, and showLineLink
  const liveHtml = mapInst.buildBusPopupHtml(
    {
      vehicleId: '2671',
      lineCode: 'L1',
      lat: 41.53612,
      lon: 2.44234,
      speedKmh: 31.6,
      delayMins: 6,
      delayStatus: 'delayed',
      fromStop: 'Stop <A>',
      toStop: 'Stop <B>',
      destination: 'Hospital',
      totalProgress: 64,
      offRoute: true,
      offRouteM: 120,
      isAccessible: true,
      isHybrid: true,
      modelName: 'Volvo 7900',
      tripStartTime: '14:00'
    },
    { isGhost: false, isEst: false, busColor: '#ef4444', bearingAngle: 90, showLineLink: true }
  );
  assert.ok(liveHtml.includes('Bus #2671'));
  assert.ok(liveHtml.includes('32 km/h'));
  assert.ok(liveHtml.includes('map-popup-metric-val critical'));
  assert.ok(liveHtml.includes('+6'));
  assert.ok(liveHtml.includes('map-popup-offroute-notice'));
  assert.ok(liveHtml.includes('120'));
  assert.ok(!liveHtml.includes('GPS:</strong>'), 'no lost-signal warning on a live bus');
  const heldHtml = mapInst.buildBusPopupHtml(
    { vehicleId: '2671', lineCode: 'L1', lat: 41.53612, lon: 2.44234, speedKmh: 0, isEstimated: true, isHeldPosition: true },
    { isGhost: false, isEst: true, busColor: '#ef4444', bearingAngle: 90 }
  );
  assert.ok(heldHtml.includes('Sense senyal GPS'), 'a stopped bus that lost its GPS says so');
  assert.ok(liveHtml.includes('Stop &lt;A&gt;'));
  assert.ok(liveHtml.includes('Stop &lt;B&gt;'));
  assert.ok(liveHtml.includes('64%'));
  assert.ok(liveHtml.includes('map-popup-chip pmr'));
  assert.ok(liveHtml.includes('map-popup-chip hybrid nerd-only'));
  assert.ok(liveHtml.includes('map-popup-chip model nerd-only'));
  assert.ok(liveHtml.includes('Volvo 7900'));
  assert.ok(liveHtml.includes('14:00'));
  assert.ok(liveHtml.includes('coords-item nerd-only'));
  assert.ok(liveHtml.includes('map-popup-metric-tile nerd-only'));
  assert.ok(liveHtml.includes('data-share-vehicle="2671"'));
  assert.ok(liveHtml.includes('data-share-line="L1"'));
  assert.ok(liveHtml.includes('map-popup-btn-primary" data-open-line="L1"'));
  assert.ok(liveHtml.includes('E <span class="map-popup-bearing-deg">(90°)</span>'));

  // 3. Early, on-time, unknown delay, electric, and secondary direction branches
  const earlyHtml = mapInst.buildBusPopupHtml(
    { vehicleId: '2672', lat: 41.53, lon: 2.44, delayMins: -2, delayStatus: 'early', isElectric: true },
    { isSecDir: true, bearingAngle: 180 }
  );
  assert.ok(earlyHtml.includes('map-popup-metric-val early'));
  assert.ok(earlyHtml.includes('map-popup-chip electric nerd-only'), 'electric chip carries nerd-only');
  assert.ok(earlyHtml.includes('Sentit contrari'));

  const unknownDelayHtml = mapInst.buildBusPopupHtml(
    { vehicleId: '2673', lat: 41.53, lon: 2.44, propulsion: 'CNG' },
    { isEst: true }
  );
  assert.ok(unknownDelayHtml.includes('map-popup-metric-val unknown'));
  assert.ok(unknownDelayHtml.includes('map-popup-status-badge estimated'));
  assert.ok(unknownDelayHtml.includes('Estimat'));
  assert.ok(unknownDelayHtml.includes('map-popup-chip propulsion nerd-only'), 'propulsion chip carries nerd-only');
  assert.ok(unknownDelayHtml.includes('CNG'));

  // 4. stop_predictions overrides isGhost -> treated as estimated predictions, not ghost
  const predHtml = mapInst.buildBusPopupHtml(
    { vehicleId: 'MOV1', lat: 41.53, lon: 2.44, positionSource: 'stop_predictions', delayMins: 0 },
    { isGhost: true, isEst: true }
  );
  assert.ok(!predHtml.includes('map-popup-ghost-notice'));
  assert.ok(predHtml.includes('map-popup-status-badge estimated'));
  assert.ok(predHtml.includes('data-toggle-source-notice="1"'), 'non-ghost popup includes source info toggle button');
  assert.ok(predHtml.includes('map-popup-source-notice') && predHtml.includes('ETA'), 'stop_predictions source notice explains ETA estimate');

  // 4b. operator_gps (e.g. C-10 live AMB GPS) exposes exact AMB source via info toggle
  const ambHtml = mapInst.buildBusPopupHtml(
    { vehicleId: 'MOV_AMB_1', lineCode: 'C-10', lat: 41.53, lon: 2.44, positionSource: 'operator_gps', delayMins: 1, attribution: 'AMB' },
    { isGhost: false, isEst: false, sourceNoticeOpen: true }
  );
  assert.ok(ambHtml.includes('map-popup-status-badge live'));
  assert.ok(ambHtml.includes('map-popup-source-notice is-open'), 'sourceNoticeOpen expands notice');
  assert.ok(ambHtml.includes('AMB'), 'operator_gps source notice mentions AMB live GPS feed');

  // 4c. gps_extrapolated explains dead-reckoning from last real GPS fix
  const extrapHtml = mapInst.buildBusPopupHtml(
    { vehicleId: 'MOV_EXT_1', lineCode: 'C-10', lat: 41.53, lon: 2.44, positionSource: 'gps_extrapolated' },
    { isGhost: false, isEst: true }
  );
  assert.ok(extrapHtml.includes('data-toggle-source-notice="1"'));
  assert.ok(extrapHtml.includes('GPS real rebut'), 'gps_extrapolated source notice explains extrapolation from last GPS');

  // 5. Ghost bus (only departureTime triggers hasChips; empty sourceTagText keeps footer nerd-only)
  const ghostHtml = mapInst.buildBusPopupHtml(
    { vehicleId: 'EST_L1_1400', lineCode: 'L1', lat: 41.53, lon: 2.44, departureTime: '14:00' },
    { isGhost: true, isEst: true }
  );
  assert.ok(ghostHtml.includes('map-popup-ghost-notice'));
  assert.ok(ghostHtml.includes('map-popup-status-badge ghost'));
  assert.ok(!ghostHtml.includes('data-toggle-source-notice'), 'ghost bus already toggles its explanation on the badge itself');
  assert.ok(ghostHtml.includes('map-popup-metric-val ghost'));
  assert.ok(!ghostHtml.includes('map-popup-chip ghost'), 'ghost popup should not repeat No GPS in a redundant fleet chip');
  assert.ok(!ghostHtml.includes('source-tag'), 'ghost popup should not repeat No GPS in the footer source tag');
  assert.ok(ghostHtml.includes('map-popup-coords-footer nerd-only'), 'ghost coords footer carries nerd-only when sourceTagText is empty');
  assert.ok(ghostHtml.includes('coords-item nerd-only'), 'ghost coords-item carries nerd-only');
  assert.ok(ghostHtml.includes('map-popup-fleet-chips'), 'departureTime alone triggers hasChips fleet chips container');
  assert.ok(ghostHtml.includes('<span class="map-popup-chip start-time">'), 'departureTime renders non-nerd-only start-time chip');
  assert.ok(ghostHtml.includes('14:00'));

  // Non-ghost bus with only departureTime set also triggers hasChips and renders start-time chip without nerd-only
  const depOnlyHtml = mapInst.buildBusPopupHtml(
    { vehicleId: '2674', lineCode: 'L2', lat: 41.53, lon: 2.44, departureTime: '15:15' },
    { isGhost: false, isEst: false }
  );
  assert.ok(depOnlyHtml.includes('map-popup-fleet-chips'), 'non-ghost departureTime alone triggers hasChips');
  assert.ok(depOnlyHtml.includes('<span class="map-popup-chip start-time">'), 'non-ghost departureTime renders start-time chip without nerd-only');
  assert.ok(depOnlyHtml.includes('15:15'));

  // 6. Terminal layover (live and ghost; totalProgress >= 90 selects toStop; speed tile and coords-item are nerd-only)
  const layoverLive = mapInst.buildBusPopupHtml(
    {
      vehicleId: '2675',
      lineCode: 'L3',
      lat: 41.54,
      lon: 2.45,
      isTerminalLayover: true,
      fromStop: 'Start Term',
      toStop: 'End Term',
      totalProgress: 95,
      departureTime: '14:40'
    },
    { isGhost: false }
  );
  assert.ok(layoverLive.includes('map-popup-bus-icon layover'));
  assert.ok(layoverLive.includes('End Term'));
  assert.ok(layoverLive.includes('0 km/h'));
  assert.ok(layoverLive.includes('14:40'));
  assert.ok(!layoverLive.includes('map-popup-ghost-notice'));
  assert.ok(
    /<div class="map-popup-metric-tile nerd-only"[^>]*>[\s\S]*?0 km\/h[\s\S]*?<\/div>/.test(layoverLive),
    'layover speed tile carries nerd-only'
  );
  assert.ok(layoverLive.includes('map-popup-coords-footer nerd-only'), 'layover coords footer carries nerd-only');
  assert.ok(layoverLive.includes('coords-item nerd-only'), 'layover coords-item carries nerd-only');

  const layoverGhost = mapInst.buildBusPopupHtml(
    {
      vehicleId: 'EST_L3',
      lineCode: 'L3',
      lat: 41.54,
      lon: 2.45,
      isTerminalLayover: true,
      fromStop: 'Start Term',
      totalProgress: 0,
      departureTime: '14:50'
    },
    { isGhost: true }
  );
  assert.ok(layoverGhost.includes('map-popup-bus-icon ghost'));
  assert.ok(layoverGhost.includes('map-popup-ghost-notice'));
  assert.ok(layoverGhost.includes('Start Term'));
  assert.ok(layoverGhost.includes('map-popup-metric-tile nerd-only'), 'ghost layover speed tile carries nerd-only');
  assert.ok(layoverGhost.includes('coords-item nerd-only'), 'ghost layover coords-item carries nerd-only');

  // 7. Special service omits progress tile and renders special service status
  const specialHtml = mapInst.buildBusPopupHtml(
    {
      vehicleId: '2680',
      lineCode: 'S1',
      lat: 41.54,
      lon: 2.45,
      isSpecialService: true,
      destination: 'Concert Venue',
      totalProgress: 50
    },
    {}
  );
  assert.ok(specialHtml.includes('Servei especial'));
  assert.ok(specialHtml.includes('Concert Venue'));
  assert.ok(!specialHtml.includes('map-popup-progress-track'), 'special service should not show progress bar');
  assert.ok(specialHtml.includes('<span class="map-popup-line-pill">S1</span>'), 'popup without hex busColor falls back to semantic CSS tokens');

  // 8. All 8 Mataró line colors pair background + contrastInk foreground on .map-popup-line-pill
  const mataroPillCases = [
    ['L1', '#ff00ff', '#111315'],
    ['L2', '#804000', '#ffffff'],
    ['L3', '#808080', '#111315'],
    ['L4', '#ff0000', '#111315'],
    ['L5', '#00ea00', '#111315'],
    ['L6', '#febf01', '#111315'],
    ['L7', '#80ffff', '#111315'],
    ['L8', '#008040', '#ffffff']
  ];
  for (const [code, bg, expectedInk] of mataroPillCases) {
    const html = mapInst.buildBusPopupHtml(
      { vehicleId: `V-${code}`, lineCode: code, lat: 41.54, lon: 2.45 },
      { busColor: bg }
    );
    assert.ok(
      html.includes(`<span class="map-popup-line-pill" style="background:${bg}; color:${expectedInk};">${code}</span>`),
      `buildBusPopupHtml must pair ${bg} with ${expectedInk} for ${code}`
    );
  }
  const preferredInkHtml = mapInst.buildBusPopupHtml(
    { vehicleId: 'V-PREF', lineCode: 'L5', textColor: '#000000', lat: 41.54, lon: 2.45 },
    { busColor: '#00ea00' }
  );
  assert.ok(
    preferredInkHtml.includes('<span class="map-popup-line-pill" style="background:#00ea00; color:#000000;">L5</span>'),
    'buildBusPopupHtml must honor passing bus.textColor'
  );

  ok('buildBusPopupHtml covers live GPS, estimated, ghost, terminal layover, special service, GTFS-RT train delegation, and contrastInk pills');
}

async function testRenderVehicleTrail() {
  const env = loadMapEnvironment();
  const { mapInst, leaflet } = env;

  // 1. Invalid inputs (<2 valid points) do nothing
  mapInst.renderVehicleTrail([]);
  assert.equal(mapInst.vehicleTrailPolyline, null);

  mapInst.renderVehicleTrail([
    { lat: 41.530, lon: 2.440 },
    { lat: 'bad', lon: 2.441 },
    null
  ]);
  assert.equal(mapInst.vehicleTrailPolyline, null);

  // 2. Points with invalid entries filtered out + >2km jump (distSq > 0.0004) splits segments and draws latest segment
  const beforePolys = leaflet.createdPolylines.length;
  mapInst.renderVehicleTrail([
    { lat: 41.500, lon: 2.400 },
    { lat: 41.502, lon: 2.401 },
    { lat: null, lon: 2.402 }, // filtered out
    // Jump of +0.04 deg lat (~4.4 km, distSq = 0.0016 > 0.0004) starts new segment
    { lat: 41.542, lon: 2.440 },
    { lat: 41.544, lon: 2.441 },
    { lat: 41.546, lon: 2.442 }
  ], '#ff00aa');

  assert.equal(leaflet.createdPolylines.length, beforePolys + 1);
  const firstTrail = mapInst.vehicleTrailPolyline;
  assert.ok(firstTrail);
  assert.equal(firstTrail.options.color, '#ff00aa');
  assert.equal(firstTrail.options.dashArray, '6, 6');
  assert.deepEqual(firstTrail._coords, [
    [41.542, 2.440],
    [41.544, 2.441],
    [41.546, 2.442]
  ]);

  // 3. Re-rendering clears previous trail first via map.removeLayer
  mapInst.renderVehicleTrail([
    { lat: 41.550, lon: 2.450 },
    { lat: 41.551, lon: 2.451 }
  ]);
  assert.ok(leaflet.removedLayers.includes(firstTrail));
  assert.equal(mapInst.vehicleTrailPolyline.options.color, '#00f2fe');
  assert.deepEqual(mapInst.vehicleTrailPolyline._coords, [
    [41.550, 2.450],
    [41.551, 2.451]
  ]);

  // 4. All consecutive points jump > 2km -> no segment has length > 1 -> no polyline created
  const prevTrail = mapInst.vehicleTrailPolyline;
  const polyCountBeforeJumps = leaflet.createdPolylines.length;
  mapInst.renderVehicleTrail([
    { lat: 41.500, lon: 2.400 },
    { lat: 41.550, lon: 2.450 },
    { lat: 41.600, lon: 2.500 }
  ]);
  assert.ok(leaflet.removedLayers.includes(prevTrail));
  assert.equal(mapInst.vehicleTrailPolyline, null);
  assert.equal(leaflet.createdPolylines.length, polyCountBeforeJumps);

  ok('renderVehicleTrail filters invalid points, segments across 2 km jumps, and clears prior trails');
}

(async () => {
  console.log('🧪 Running offline TransitMap itinerary, popup, badge layout, bus popup, and trail tests...');
  await testRenderItinerary();
  await testOpenItineraryStopPopup();
  await testLayoutItineraryBadges();
  await testBuildBusPopupHtml();
  await testRenderVehicleTrail();
  console.log('✅ All map itinerary overlay, popup, and vehicle trail tests passed!');
})().catch((err) => {
  console.error('❌ Test failure:', err);
  process.exit(1);
});
