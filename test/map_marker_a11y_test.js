/**
 * test/map_marker_a11y_test.js
 *
 * Regression tests for WCAG 2.2 SC 4.1.2 (Name, Role, Value) and SC 2.5.8
 * (Target Size Minimum) on Leaflet stop and live vehicle markers.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function createMockElement(html = '') {
  const attrs = new Map();
  const classes = new Set();
  const el = {
    innerHTML: html,
    style: {},
    attributes: attrs,
    classList: {
      toggle(cls, force) {
        if (force) classes.add(cls);
        else classes.delete(cls);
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
  const L = {
    canvas: () => ({}),
    tileLayer: () => ({ addTo() { return this; } }),
    control: {
      zoom: () => ({ addTo() { return this; } })
    },
    layerGroup: () => ({
      addTo() { return this; },
      clearLayers() {}
    }),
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
          return this;
        },
        bindTooltip() { return this; },
        bindPopup() { return this; },
        isPopupOpen() { return false; },
        setPopupContent() { return this; },
        on() { return this; },
        openTooltip() { return this; }
      };
      createdMarkers.push(marker);
      return marker;
    },
    map: () => ({
      _loaded: true,
      on() { return this; },
      removeLayer() {},
      invalidateSize() {},
      getSize() { return { x: 1280, y: 800 }; },
      fitBounds() { return this; },
      setView() { return this; },
      getContainer() { return null; }
    })
  };
  return { L, createdMarkers };
}

function loadMapEnvironment() {
  const listeners = new Map();
  const { L, createdMarkers } = createMockLeaflet();
  const documentObj = {
    readyState: 'complete',
    hidden: false,
    documentElement: { lang: 'ca', getAttribute() { return 'dark'; }, setAttribute() {} },
    getElementById() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of listeners.get(ev.type) || []) fn(ev);
    }
  };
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
    CustomEvent: class CustomEvent {
      constructor(type, init = {}) {
        this.type = type;
        this.detail = init.detail;
      }
    },
    localStorage: { getItem: () => null, setItem: () => {} },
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
  fl.runFilesInContext(['ca', 'es', 'en'].flatMap(loc => fl.I18N_LOCALE_FILES(loc)), sandbox);
  sandbox.__STRINGS = sandbox.__ARRIBO_I18N_DICTS__;
  fl.runFilesInContext([fl.I18N_ENGINE_FILE], sandbox);
  fl.loadMap(sandbox);
  return { sandbox, createdMarkers };
}

console.log('🧪 Testing map marker accessibility and 24px target sizes...');

const { sandbox } = loadMapEnvironment();
const { __STRINGS: STRINGS, ArriboI18n, TransitMap } = sandbox;

// 1. i18n keys exist in ca, es, en with matching placeholders and honest timetable wording
{
  const requiredKeys = [
    'map.stop.ariaLabel',
    'map.stop.ariaCancelled',
    'map.stop.ariaDir2',
    'map.vehicle.ariaLabel',
    'map.vehicle.ariaLabelNoId',
    'map.vehicle.statusLive',
    'map.vehicle.statusEstimated',
    'map.vehicle.statusTimetable',
    'map.vehicle.statusLayover'
  ];
  const ph = s => [...String(s).matchAll(/\{([a-zA-Z0-9_]+)\}/g)].map(m => m[1]).sort();
  for (const key of requiredKeys) {
    for (const lang of ['ca', 'es', 'en']) {
      assert.ok(STRINGS[lang][key] && STRINGS[lang][key].length > 0, `Missing ${lang}.${key}`);
    }
    assert.deepEqual(ph(STRINGS.ca[key]), ph(STRINGS.es[key]), `Placeholder mismatch ca/es for ${key}`);
    assert.deepEqual(ph(STRINGS.ca[key]), ph(STRINGS.en[key]), `Placeholder mismatch ca/en for ${key}`);
  }
  for (const lang of ['ca', 'es', 'en']) {
    assert.ok(
      !/\b(estimat|estimada|estimado|estimated)\b/i.test(STRINGS[lang]['map.vehicle.statusTimetable']),
      `Timetable status in ${lang} must not say estimated`
    );
  }
  ok('localized stop and vehicle marker label templates exist in ca, es, and en');
}

// 2. Stop markers have 24x24px hit targets, centered anchor [12, 12], preserved dot sizes, and localized accessible names
{
  ArriboI18n.setLang('ca');
  const map = new TransitMap('map');
  map.renderStops(
    [
      { id: '101', seq: 1, name: 'Estació Rodalies', lat: 41.534, lon: 2.444 },
      { id: '102', seq: 2, name: 'Plaça de les Tereses', lat: 41.539, lon: 2.445 },
      { id: '103', seq: 3, name: 'Camí de la Geganta', lat: 41.543, lon: 2.442, isCancelled: true }
    ],
    '102',
    null,
    false,
    '#009485',
    null,
    null,
    [
      { id: '201', seq: 1, name: 'Hospital de Mataró', lat: 41.552, lon: 2.431 }
    ],
    '#3b82f6',
    '1',
    'both'
  );

  assert.equal(map.stopMarkers.length, 3, 'expected 3 primary stop markers');
  assert.equal(map.secondaryStopMarkers.length, 1, 'expected 1 secondary stop marker');

  for (const m of [...map.stopMarkers, ...map.secondaryStopMarkers]) {
    assert.deepEqual(Array.from(m.options.icon.iconSize), [24, 24], 'stop marker iconSize must be [24, 24]');
    assert.deepEqual(Array.from(m.options.icon.iconAnchor), [12, 12], 'stop marker iconAnchor must be [12, 12]');
    const el = m.getElement();
    assert.ok(el, 'marker element must exist after addTo(map)');
    assert.ok(m.options.title && m.options.title.length > 0, 'marker title option must be set');
    assert.equal(el.getAttribute('aria-label'), m.options.title, 'aria-label must match localized title');
  }

  // Visual dot sizes preserved via CSS classes in map-markers.css
  const mapPopupsCss = fl.read('public/css/components/map-markers.css');
  assert.ok(map.stopMarkers[0].options.icon.html.includes('class="stop-marker-dot"'), 'regular stop uses .stop-marker-dot class');
  assert.ok(/\.stop-marker-dot\s*\{[^}]*width:\s*14px;/.test(mapPopupsCss), 'regular stop visual dot stays 14px in CSS');
  assert.ok(map.stopMarkers[1].options.icon.html.includes('class="stop-marker-dot target"'), 'target stop uses .stop-marker-dot.target class');
  assert.ok(/\.stop-marker-dot\.target\s*\{[^}]*width:\s*22px;/.test(mapPopupsCss), 'target stop visual dot stays 22px in CSS');
  assert.ok(map.stopMarkers[2].options.icon.html.includes('class="stop-marker-dot cancelled"'), 'cancelled stop uses .stop-marker-dot.cancelled class');
  assert.ok(/\.stop-marker-dot\.cancelled\s*\{[^}]*width:\s*20px;/.test(mapPopupsCss), 'cancelled stop visual dot stays 20px in CSS');
  assert.ok(map.stopMarkers[2].options.icon.html.includes('aria-hidden="true">✕</span>'), 'cancelled glyph ✕ is aria-hidden');
  assert.ok(map.secondaryStopMarkers[0].options.icon.html.includes('class="stop-marker-dot secondary"'), 'secondary stop uses .stop-marker-dot.secondary class');
  assert.ok(/\.stop-marker-dot\.secondary\s*\{[^}]*width:\s*12px;/.test(mapPopupsCss), 'secondary stop visual dot stays 12px in CSS');

  // Localized stop labels in Catalan
  assert.equal(map.stopMarkers[0].getElement().getAttribute('aria-label'), 'Parada 1: Estació Rodalies');
  assert.equal(map.stopMarkers[2].getElement().getAttribute('aria-label'), 'Parada 3: Camí de la Geganta, fora de servei');
  assert.equal(map.secondaryStopMarkers[0].getElement().getAttribute('aria-label'), 'Parada 1: Hospital de Mataró (Sentit 2)');

  // Language switch updates existing stop markers
  ArriboI18n.setLang('en');
  assert.equal(map.stopMarkers[0].getElement().getAttribute('aria-label'), 'Stop 1: Estació Rodalies');
  assert.equal(map.stopMarkers[2].getElement().getAttribute('aria-label'), 'Stop 3: Camí de la Geganta, out of service');
  assert.equal(map.secondaryStopMarkers[0].getElement().getAttribute('aria-label'), 'Stop 1: Hospital de Mataró (Direction 2)');
  ok('primary, cancelled, and secondary stop markers expose 24px targets and localized aria-label/title');
}

// 3. Live vehicle markers set localized aria-label/title, hide decorative glyphs, and update on reuse
{
  ArriboI18n.setLang('en');
  const map = new TransitMap('map');
  map.currentLineId = 'L1';

  map.updateBusMarkers(
    [
      { vehicleId: '2675', lineCode: 'L1', direction: '0', lat: 41.535, lon: 2.444, isEstimated: false },
      { vehicleId: 'EST_1', lineCode: 'L1', direction: '1', lat: 41.565, lon: 2.465, isEstimated: true, isGhostVehicle: true },
      { vehicleId: '2679', lineCode: 'L1', direction: '0', lat: 41.548, lon: 2.435, isTerminalLayover: true }
    ],
    '#009485',
    '#3b82f6',
    null,
    null,
    'L1'
  );

  const liveEntry = map.busMarkersMap.get(map.busMarkerKey({ vehicleId: '2675' }));
  const ghostEntry = map.busMarkersMap.get(map.busMarkerKey({ vehicleId: 'EST_1' }));
  const layoverEntry = map.busMarkersMap.get(map.busMarkerKey({ vehicleId: '2679' }));
  assert.ok(liveEntry && ghostEntry && layoverEntry, 'expected all 3 vehicle markers in busMarkersMap');

  assert.equal(liveEntry.marker.getElement().getAttribute('aria-label'), 'Vehicle line L1, #2675, live');
  assert.equal(liveEntry.marker.options.title, 'Vehicle line L1, #2675, live');
  assert.equal(ghostEntry.marker.getElement().getAttribute('aria-label'), 'Vehicle line L1, #EST_1, scheduled timetable');
  assert.equal(layoverEntry.marker.getElement().getAttribute('aria-label'), 'Vehicle line L1, #2679, at terminus layover');

  assert.ok(ghostEntry.marker.options.icon.html.includes('aria-hidden="true">⚡</span>'), 'ghost glyph ⚡ is aria-hidden');
  assert.ok(layoverEntry.marker.options.icon.html.includes('aria-hidden="true">🅿️</span>'), 'layover glyph 🅿️ is aria-hidden');

  // Reuse existing marker 2675 with updated status (estimated)
  map.updateBusMarkers(
    [
      { vehicleId: '2675', lineCode: 'L1', lat: 41.536, lon: 2.445, isEstimated: true }
    ],
    '#009485',
    '#3b82f6',
    null,
    null,
    'L1'
  );
  assert.equal(liveEntry.marker.getElement().getAttribute('aria-label'), 'Vehicle line L1, #2675, estimated position');
  assert.equal(liveEntry.marker.getElement().getAttribute('title'), 'Vehicle line L1, #2675, estimated position');

  // Language switch updates existing vehicle marker
  ArriboI18n.setLang('es');
  assert.equal(liveEntry.marker.getElement().getAttribute('aria-label'), 'Vehículo línea L1, #2675, posición estimada');
  ok('live, estimated, scheduled, and layover vehicle markers expose localized names, hide emojis, and update on reuse');
}

// 4. CSS rules center stop dots inside 24px targets and provide focus-visible rings with --focus-ring
{
  const css = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css');
  const stopRule = /\.c10-stop-marker\s*\{([^}]*)\}/.exec(css);
  assert.ok(stopRule, 'public/css/base.css + public/css/index.css must define .c10-stop-marker');
  for (const decl of ['display: flex', 'align-items: center', 'justify-content: center', 'min-width: 24px', 'min-height: 24px']) {
    assert.ok(stopRule[1].includes(decl), `.c10-stop-marker must include "${decl}"`);
  }
  assert.match(
    css,
    /\.c10-stop-marker:focus-visible,\s*\.c10-live-bus-icon:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--focus-ring\);/,
    'stop and live vehicle markers must define a :focus-visible outline using var(--focus-ring)'
  );
  ok('CSS defines 24px flex-centered .c10-stop-marker and var(--focus-ring) :focus-visible outlines');
}

// 5. Decorative arrows & map-pick pins skip keyboard focus; itinerary pins & node badges expose names + :focus-visible rings
{
  ArriboI18n.setLang('ca');
  const map = new TransitMap('map');

  // 5a. Directional polyline arrows are non-interactive and non-focusable
  const arrows = map.createDirectionalArrows([[41.534, 2.444], [41.542, 2.448], [41.552, 2.452]], '#009485', 200);
  assert.ok(arrows.length > 0, 'createDirectionalArrows should create at least one arrow');
  for (const a of arrows) {
    assert.equal(a.options.interactive, false, 'direction arrow must set interactive: false');
    assert.equal(a.options.keyboard, false, 'direction arrow must set keyboard: false');
    assert.ok(a.options.icon.html.includes('aria-hidden="true"'), 'direction arrow glyph must be aria-hidden');
  }

  // 5b. Map-pick pins in planner-form.js set interactive: false and keyboard: false
  const plannerFormSrc = fl.read('public/js/screens/planner/planner-form.js');
  assert.match(
    plannerFormSrc,
    /placePickMarker[\s\S]*?interactive:\s*false,\s*keyboard:\s*false/,
    'placePickMarker must pass interactive: false, keyboard: false to L.marker'
  );

  // 5c. Itinerary node badges and walking pins expose localized accessible names via title + aria-label
  const { buildItineraryWalkPinLabel, buildItineraryNodeLabel } = sandbox.TransitMapHelpers;
  const walkLabel = buildItineraryWalkPinLabel(
    { headerKey: 'map.itin.originPin', rawName: 'Plaça Santa Anna', fallbackKey: 'map.itin.originFallback', fallbackText: "Punt d'origen" },
    '120 m · 2 min'
  );
  assert.ok(!walkLabel.includes('<'), 'walking pin label strips HTML tags');
  assert.ok(walkLabel.includes('Plaça Santa Anna') && walkLabel.includes('120 m'), 'walking pin label includes name and distance');
  const boardLabel = buildItineraryNodeLabel({
    role: 'board',
    leg: { lineCode: 'L1', departureTime: '08:15' },
    stop: { name: 'Estació Rodalies' }
  });
  assert.ok(boardLabel.includes('L1') && boardLabel.includes('Estació Rodalies') && boardLabel.includes('08:15'), 'board node label includes line, stop, and time');
  const alightLabel = buildItineraryNodeLabel({
    role: 'alight',
    leg: { lineCode: 'L1' },
    stop: { name: 'Hospital de Mataró' }
  });
  assert.ok(alightLabel.includes('L1') && alightLabel.includes('Hospital de Mataró'), 'alight node label includes line and stop');

  // 5d. itinerary.css defines visible :focus-visible rings for itinerary markers and walking pins
  const itineraryCss = fl.read('public/css/components/itinerary.css');
  assert.match(
    itineraryCss,
    /\.custom-itinerary-marker:focus-visible \.itinerary-node-badge,\s*\.custom-itinerary-pin:focus-visible \.itinerary-walk-pin\s*\{[^}]*outline:\s*3px solid var\(--focus-ring\);/,
    'itinerary markers and walking pins must define :focus-visible rings using var(--focus-ring)'
  );
  ok('decorative arrows & pick pins skip keyboard focus; itinerary pins & node badges expose accessible names and :focus-visible rings');
}

console.log('🎉 ALL MAP MARKER ACCESSIBILITY ASSERTIONS PASSED!');
