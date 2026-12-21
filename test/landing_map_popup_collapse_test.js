'use strict';

/**
 * test/landing_map_popup_collapse_test.js
 *
 * Offline Node VM test suite covering four landing map interaction flows across
 * public/js/features/map/network-core.js and public/js/screens/main/:
 *   1. NetworkMap.panPopupIntoView & popupopen hook (landing/explore guards,
 *      hero-card and discovery-sheet overlap tightening, upward pan clamping,
 *      2 px deadzone, requestAnimationFrame scheduling & sync fallback, and
 *      TransitUtils.prefersReducedMotion animation control).
 *   2. NetworkMap.handleRouteClick Mataró bus hit-test priority (zoom-based
 *      hit radius, hidden-layer exclusion, closest-bus tie-breaking, early
 *      return before polyline popups, and route fallback outside hit radius).
 *   3. TransitApp.setupLandingMapCollapse & collapse clear paths (idempotent
 *      binding, y > 40 scroll collapse, landing/explore guards, expand button
 *      smooth scroll & 700 ms _suppressMapCollapseUntil boundary, fleet pill
 *      is-expanded / aria-expanded toggling, and clearing is-map-collapsed on
 *      Explore Map entry and showActiveLineView).
 *   4. TransitApp.updateNetworkMapBadge (zero-bus, live-only, live+estimated
 *      split, line-scoped prefix, train singular/plural/inView/stale, middot
 *      and bullet splitting into #network-map-fleet-compact, and guards).
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);
const plain = (v) => JSON.parse(JSON.stringify(v));

const PX_PER_DEG = 1000;

function toLatLngObj(p) {
  if (Array.isArray(p)) return { lat: Number(p[0]), lng: Number(p[1]) };
  return { lat: Number(p?.lat), lng: Number(p?.lng ?? p?.lon) };
}

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...names) {
      for (const n of names) set.add(n);
    },
    remove(...names) {
      for (const n of names) set.delete(n);
    },
    contains(name) {
      return set.has(name);
    },
    toggle(name, force) {
      if (typeof force === 'boolean') {
        if (force) set.add(name);
        else set.delete(name);
        return force;
      }
      if (set.has(name)) {
        set.delete(name);
        return false;
      }
      set.add(name);
      return true;
    }
  };
}

function makeRect(left, top, width, height) {
  return {
    left,
    top,
    width,
    height,
    right: left + width,
    bottom: top + height
  };
}

function makeEl(id = '', opts = {}) {
  const attrs = new Map();
  const listeners = new Map();
  let rect = opts.rect || makeRect(0, 0, 0, 0);
  const el = {
    id,
    tagName: (opts.tagName || 'DIV').toUpperCase(),
    classList: makeClassList(opts.classes || []),
    dataset: { ...(opts.dataset || {}) },
    style: {},
    title: '',
    textContent: '',
    innerHTML: '',
    inert: false,
    focusCount: 0,
    setAttribute(k, v) {
      attrs.set(k, String(v));
    },
    getAttribute(k) {
      return attrs.has(k) ? attrs.get(k) : null;
    },
    removeAttribute(k) {
      attrs.delete(k);
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    listenerCount(type) {
      return (listeners.get(type) || []).length;
    },
    click(ev = {}) {
      const list = [...(listeners.get('click') || [])];
      for (const fn of list) fn({ target: el, preventDefault() {}, ...ev });
    },
    async clickAsync(ev = {}) {
      const list = [...(listeners.get('click') || [])];
      for (const fn of list) await fn({ target: el, preventDefault() {}, ...ev });
    },
    focus() {
      el.focusCount++;
    },
    contains(other) {
      return other === el;
    },
    closest(selector) {
      if (typeof opts.closest === 'function') return opts.closest(selector);
      return null;
    },
    getBoundingClientRect() {
      return rect;
    },
    setRect(nextRect) {
      rect = nextRect;
    },
    appendChild(child) {
      return child;
    },
    remove() {}
  };
  return el;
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
  isValid() {
    return (
      Number.isFinite(this.south) &&
      Number.isFinite(this.west) &&
      Number.isFinite(this.north) &&
      Number.isFinite(this.east)
    );
  }
  extend(other) {
    if (!other || !other.isValid()) return this;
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

// ---------------------------------------------------------------------------
// Harness A: NetworkMap sandbox (panPopupIntoView + handleRouteClick)
// ---------------------------------------------------------------------------
function loadNetworkMapSandbox(opts = {}) {
  const clock = { now: opts.initialNow ?? 1_765_000_000_000 };
  const rafQueue = [];
  let reduceMotion = Boolean(opts.reduceMotion);

  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(clock.now);
      else super(...args);
    }
    static now() {
      return clock.now;
    }
  }

  const body = makeEl('body', { classes: opts.bodyClasses || ['is-landing-view'] });
  const containerEl = makeEl('network-map-container', {
    rect: opts.mapRect || makeRect(0, 0, 1000, 800)
  });
  let heroEl = opts.heroRect ? makeEl('hero', { rect: opts.heroRect }) : null;
  let sheetEl = opts.sheetRect ? makeEl('landing-discovery-sheet', { rect: opts.sheetRect }) : null;

  class BaseCanvas {
    constructor(options = {}) {
      this.options = { ...options };
      this._ctx = {};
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
    hasLayer(layer) {
      return this._layers.has(layer);
    }
    clearLayers() {
      this._layers.clear();
      return this;
    }
    eachLayer(fn) {
      for (const layer of this._layers) fn(layer);
    }
    getBounds() {
      const acc = new MockBounds(NaN, NaN, NaN, NaN);
      for (const layer of this._layers) {
        if (typeof layer.getBounds === 'function') acc.extend(layer.getBounds());
      }
      return acc;
    }
  }

  class MockPolyline {
    constructor(pts, options = {}) {
      this.options = { ...options };
      this._latlngs = (pts || []).map(toLatLngObj);
      this._bounds = MockBounds.fromPoints(this._latlngs);
    }
    getLatLngs() { return this._latlngs; }
    getBounds() { return this._bounds; }
    addTo(target) {
      if (target && typeof target.addLayer === 'function') target.addLayer(this);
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
      this._panByCalls = [];
      this._container = containerEl;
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
    getContainer() { return this._container; }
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
    panBy(offset, options) {
      this._panByCalls.push({ offset: [offset[0], offset[1]], options: { ...options } });
      return this;
    }
    fitBounds() { return this; }
    invalidateSize() { return this; }
    remove() {}
  }

  const L = {
    Canvas: BaseCanvas,
    canvas(options) { return new BaseCanvas(options); },
    map() { return new MockMap(); },
    featureGroup() { return new MockLayerGroup(); },
    layerGroup() { return new MockLayerGroup(); },
    polyline(pts, options) { return new MockPolyline(pts, options); },
    popup(options) { return new MockPopup(options); },
    point(x, y) { return { x, y }; },
    latLngBounds(a, b) {
      const p1 = toLatLngObj(a);
      const p2 = toLatLngObj(b);
      return new MockBounds(
        Math.min(p1.lat, p2.lat),
        Math.min(p1.lng, p2.lng),
        Math.max(p1.lat, p2.lat),
        Math.max(p1.lng, p2.lng)
      );
    },
    LineUtil: { pointToSegmentDistance }
  };

  class BaseTransitMap {
    constructor(containerId) {
      this.containerId = containerId;
      this.map = null;
      this.busMarkersMap = new Map();
      this.initMap();
    }
    initMap() {}
    updateTileLayer() {}
    setupResizeObserver() {}
    getTheme() { return 'dark'; }
    clearVehicleMarkers() {}
  }

  const documentObj = {
    body,
    documentElement: {
      dataset: { theme: 'dark' },
      classList: makeClassList()
    },
    getElementById(id) {
      if (id === 'network-map-container') return containerEl;
      if (id === 'landing-discovery-sheet') return sheetEl;
      return null;
    },
    querySelector(sel) {
      if (sel === '#view-landing .landing-hero-card') return heroEl;
      return null;
    }
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    Date: FakeDate,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    RegExp,
    Map,
    Set,
    setTimeout(fn) { return fn; },
    clearTimeout() {},
    L,
    TransitMap: BaseTransitMap,
    document: documentObj,
    window: null,
    TransitUtils: {
      prefersReducedMotion() { return reduceMotion; },
      t(k, v, fb) { return sandbox.ArriboI18n ? sandbox.ArriboI18n.t(k, v) : (fb ?? k); },
      esc(v) {
        return String(v ?? '')
          .replace(/&/g, '&amp;')
          .replace(/</g, '&lt;')
          .replace(/>/g, '&gt;')
          .replace(/"/g, '&quot;');
      }
    },
    ArriboI18n: {
      t(k, v = {}) {
        return String(k).replace(/\{(\w+)\}/g, (_, key) => String(v[key] ?? ''));
      }
    }
  };

  if (!opts.disableRaf) {
    sandbox.requestAnimationFrame = (fn) => {
      rafQueue.push(fn);
      return rafQueue.length;
    };
  }

  sandbox.window = sandbox;
  vm.createContext(sandbox);
  fl.loadNetworkMap(sandbox);
  vm.runInContext('this.__NetworkMap = NetworkMap;', sandbox);

  return {
    NetworkMap: sandbox.__NetworkMap,
    clock,
    body,
    containerEl,
    rafQueue,
    flushRaf() {
      let ran = 0;
      while (rafQueue.length > 0) {
        const fn = rafQueue.shift();
        fn();
        ran++;
      }
      return ran;
    },
    setHeroEl(el) { heroEl = el; },
    setSheetEl(el) { sheetEl = el; },
    setReduceMotion(val) { reduceMotion = Boolean(val); }
  };
}

// ---------------------------------------------------------------------------
// Harness B: TransitApp sandbox (setupLandingMapCollapse + clear paths + badge)
// ---------------------------------------------------------------------------
const EN_STRINGS = {
  'netMap.noBusesNow': 'No buses right now',
  'netMap.busesSplit': '{total} buses · {live} GPS · {estimated} estimated',
  'netMap.busesLive': '{total} buses · {live} live GPS',
  'netMap.trainOne': '{n} train',
  'netMap.trainMany': '{n} trains',
  'netMap.inView': ' in view',
  'netMap.staleCount': ' ({n} stale)',
  'netMap.fullscreen': 'Full-screen map',
  'netMap.exitFullscreen': 'Exit full screen'
};

function makeI18nStub(overrides = {}) {
  const dict = { ...EN_STRINGS, ...overrides };
  return {
    t(key, vars = {}) {
      const tpl = dict[key] ?? key;
      return String(tpl).replace(/\{(\w+)\}/g, (_, k) => String(vars[k] ?? ''));
    }
  };
}

function loadAppSandbox(opts = {}) {
  const clock = { now: opts.initialNow ?? 1_765_100_000_000 };
  const elements = new Map();
  const winListeners = new Map();
  const docListeners = new Map();
  const scrollToCalls = [];
  const rafQueue = [];

  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(clock.now);
      else super(...args);
    }
    static now() {
      return clock.now;
    }
  }

  const body = makeEl('body', { classes: opts.bodyClasses || ['is-landing-view'] });
  const addElement = (id, elOpts = {}) => {
    const el = makeEl(id, elOpts);
    elements.set(id, el);
    return el;
  };

  const landingView = addElement('view-landing', { classes: ['active'] });
  const activeLineView = addElement('view-active-line');
  const mapContainer = addElement('network-map-container');
  const heroSearch = addElement('landing-hero-search-input', { tagName: 'INPUT' });
  const fleetPill = addElement('network-map-fleet-pill', { tagName: 'BUTTON' });
  const badgeEl = addElement('network-map-fleet-badge', { tagName: 'SPAN' });
  const compactEl = addElement('network-map-fleet-compact', { tagName: 'SPAN' });
  const frameEl = addElement('network-map-frame', { classes: ['network-map-frame'] });
  const fsBtn = addElement('network-map-fullscreen', {
    tagName: 'BUTTON',
    closest: (sel) => (sel === '.network-map-frame' ? frameEl : null)
  });
  const legendEl = addElement('network-map-legend');
  const heroOverlay = makeEl('hero-card', { classes: ['landing-hero-card'] });
  const sheetOverlay = makeEl('sheet-card', { classes: ['landing-discovery-sheet'] });
  const footerOverlay = makeEl('footer', { classes: ['app-footer'] });

  const documentObj = {
    body,
    fullscreenEnabled: false,
    fullscreenElement: null,
    activeElement: null,
    documentElement: { dataset: { theme: 'dark' }, classList: makeClassList() },
    getElementById(id) {
      return elements.get(id) || null;
    },
    querySelector(sel) {
      if (sel === '.landing-hero-card') return heroOverlay;
      if (sel === '.landing-discovery-sheet') return sheetOverlay;
      if (sel === '.app-footer') return footerOverlay;
      return null;
    },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = docListeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    createElement(tag) {
      return makeEl('', { tagName: tag });
    }
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    Date: FakeDate,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    RegExp,
    Map,
    Set,
    Promise,
    Error,
    TypeError,
    URLSearchParams,
    encodeURIComponent,
    setTimeout(fn) { return fn; },
    clearTimeout() {},
    setInterval() { return 1; },
    clearInterval() {},
    requestAnimationFrame(fn) {
      rafQueue.push(fn);
      return rafQueue.length;
    },
    cancelAnimationFrame() {},
    localStorage: {
      getItem() { return null; },
      setItem() {}
    },
    navigator: { language: 'en', onLine: true },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/' },
    document: documentObj,
    scrollY: 0,
    pageYOffset: 0,
    scrollTo(arg) {
      scrollToCalls.push(plain(arg));
    },
    matchMedia(q) {
      const s = String(q || '');
      if (s.includes('prefers-reduced-motion') || s.includes('min-width: 960px')) {
        return { matches: false, addEventListener() {} };
      }
      return { matches: true, addEventListener() {} };
    },
    ArriboI18n: opts.disableI18n ? undefined : makeI18nStub(opts.i18nOverrides),
    window: null
  };

  sandbox.window = sandbox;
  sandbox.addEventListener = (type, fn, options) => {
    if (!winListeners.has(type)) winListeners.set(type, []);
    winListeners.get(type).push({ fn, options });
  };
  sandbox.removeEventListener = (type, fn) => {
    const list = winListeners.get(type);
    if (!list) return;
    const idx = list.findIndex((entry) => entry.fn === fn);
    if (idx >= 0) list.splice(idx, 1);
  };

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext([fl.REQUESTS_FILE, fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  function createApp(overrides = {}) {
    const app = Object.create(sandbox.__TransitApp.prototype);
    Object.assign(app, {
      ensureViewModeControlsExist() {},
      setLandingForegroundInert() {},
      pauseNetworkMap() {},
      networkMap: {
        lineFilter: 'all',
        map: {
          invalidateSize() {},
          scrollWheelZoom: { enable() {}, disable() {} }
        },
        fleetCounts() { return { live: 0, estimated: 0, total: 0 }; },
        trainCounts() { return { total: 0, inView: false, stale: 0 }; }
      },
      ...overrides
    });
    return app;
  }

  return {
    sandbox,
    clock,
    body,
    elements,
    landingView,
    activeLineView,
    mapContainer,
    heroSearch,
    fleetPill,
    badgeEl,
    compactEl,
    frameEl,
    fsBtn,
    legendEl,
    scrollToCalls,
    winListeners,
    createApp,
    fireWindowScroll() {
      for (const entry of [...(winListeners.get('scroll') || [])]) {
        entry.fn({ type: 'scroll' });
      }
    },
    fireWindowEvent(type, evt = {}) {
      for (const entry of [...(winListeners.get(type) || [])]) {
        entry.fn(evt);
      }
    }
  };
}

// ---------------------------------------------------------------------------
// 1. NetworkMap.panPopupIntoView & popupopen hook
// ---------------------------------------------------------------------------
function testPanPopupIntoView() {
  console.log('\n1. NetworkMap.panPopupIntoView & popupopen hook');

  // 1a. Landing-view and Explore Map guards + missing map/popup/panBy guards
  {
    const env = loadNetworkMapSandbox({
      bodyClasses: [],
      mapRect: makeRect(0, 0, 1000, 800)
    });
    const nm = new env.NetworkMap('network-map-container');
    const popupEl = makeEl('popup', { rect: makeRect(5, 5, 220, 120) });
    const popup = { getElement: () => popupEl };

    // Missing is-landing-view -> no pan
    nm.panPopupIntoView(popup);
    assert.equal(env.flushRaf(), 0, 'non-landing view must return before scheduling RAF');
    assert.equal(nm.map._panByCalls.length, 0);

    // Explore Map active -> no pan
    env.body.classList.add('is-landing-view', 'is-map-explore');
    nm.panPopupIntoView(popup);
    assert.equal(env.flushRaf(), 0, 'Explore Map mode must skip panning');
    assert.equal(nm.map._panByCalls.length, 0);

    // Null popup or missing panBy -> safe no-op
    env.body.classList.remove('is-map-explore');
    nm.panPopupIntoView(null);
    assert.equal(env.flushRaf(), 0, 'null popup must be ignored');

    const savedPanBy = nm.map.panBy;
    nm.map.panBy = null;
    nm.panPopupIntoView(popup);
    assert.equal(env.flushRaf(), 0, 'map without panBy function must be ignored');
    nm.map.panBy = savedPanBy;

    // Zero-dimension popup rect -> no pan
    popupEl.setRect(makeRect(10, 10, 0, 100));
    nm.panPopupIntoView(popup);
    assert.equal(env.flushRaf(), 1);
    assert.equal(nm.map._panByCalls.length, 0, 'zero-width popup must not pan');

    // Missing popup element -> no pan
    nm.panPopupIntoView({ getElement: () => null });
    assert.equal(env.flushRaf(), 1);
    assert.equal(nm.map._panByCalls.length, 0, 'popup without DOM element must not pan');
    ok('panPopupIntoView enforces landing/explore, null, and zero-dimension guards');
  }

  // 1b. popupopen event triggers _lastPopupAt update and deferred RAF panPopupIntoView
  {
    const env = loadNetworkMapSandbox({
      initialNow: 1_765_000_123_456,
      bodyClasses: ['is-landing-view'],
      mapRect: makeRect(0, 0, 1000, 800),
      heroRect: makeRect(20, 20, 420, 160) // bottom = 180 -> safeTop = 194
    });
    const nm = new env.NetworkMap('network-map-container');
    const popupEl = makeEl('popup', { rect: makeRect(100, 150, 200, 100) });
    const popup = { getElement: () => popupEl };

    nm.map.fire('popupopen', { popup });
    assert.equal(nm._lastPopupAt, 1_765_000_123_456, 'popupopen must stamp _lastPopupAt');
    assert.equal(nm.map._panByCalls.length, 0, 'pan must be deferred until RAF fires');

    assert.equal(env.flushRaf(), 1, 'exactly one RAF callback should be queued');
    assert.equal(nm.map._panByCalls.length, 1);
    // pop.top = 150, safeTop = 180 + 14 = 194 -> dy = 150 - 194 = -44
    assert.deepEqual(plain(nm.map._panByCalls[0]), {
      offset: [0, -44],
      options: { animate: true, duration: 0.25 }
    });
    ok('popupopen updates _lastPopupAt and schedules panPopupIntoView via requestAnimationFrame');
  }

  // 1c. Hero card overlap vs non-overlap, left/right clamping, and reduced motion
  {
    const env = loadNetworkMapSandbox({
      bodyClasses: ['is-landing-view'],
      mapRect: makeRect(0, 0, 1000, 800),
      heroRect: makeRect(20, 20, 380, 160) // x: 20..400, bottom: 180 -> safeTop = 194 when overlapping X
    });
    const nm = new env.NetworkMap('network-map-container');

    // Popup to the RIGHT of hero (left=420 >= hero.right=400): no hero X-overlap,
    // so safeTop remains mapRect.top + 16 = 16; pop.top = 100 is already safe.
    // Right edge overflows: pop.right = 1020 > safeRight (984) -> dx = +36.
    const rightPopupEl = makeEl('popup', { rect: makeRect(820, 100, 200, 100) });
    nm.panPopupIntoView({ getElement: () => rightPopupEl });
    env.flushRaf();
    assert.equal(nm.map._panByCalls.length, 1);
    assert.deepEqual(plain(nm.map._panByCalls[0]), {
      offset: [36, 0],
      options: { animate: true, duration: 0.25 }
    });

    // Left edge overflow + hero overlap + reduced motion enabled
    env.setReduceMotion(true);
    const leftHeroPopupEl = makeEl('popup', { rect: makeRect(6, 170, 200, 100) });
    // safeLeft = 16 -> dx = 6 - 16 = -10
    // overlaps hero X (6 < 400 && 206 > 20), safeTop = 194 -> dy = 170 - 194 = -24
    nm.panPopupIntoView({ getElement: () => leftHeroPopupEl });
    env.flushRaf();
    assert.equal(nm.map._panByCalls.length, 2);
    assert.deepEqual(plain(nm.map._panByCalls[1]), {
      offset: [-10, -24],
      options: { animate: false, duration: 0.25 }
    });
    ok('panPopupIntoView handles hero X-overlap, left/right safe bounds, and prefersReducedMotion()');
  }

  // 1d. Discovery sheet overlap tightening & upward pan clamping (Math.min(upNeeded, maxUp))
  {
    const env = loadNetworkMapSandbox({
      bodyClasses: ['is-landing-view'],
      mapRect: makeRect(0, 0, 412, 700),
      heroRect: makeRect(12, 12, 388, 120),      // bottom = 132 -> safeTop = 146
      sheetRect: makeRect(0, 480, 412, 220)      // top = 480 -> safeBottom = 466
    });
    const nm = new env.NetworkMap('network-map-container');

    // Plenty of headroom: pop.top = 360, height = 140 -> pop.bottom = 500 > safeBottom (466)
    // upNeeded = 34, maxUp = 360 - 146 = 214 -> dy = +34
    const p1 = makeEl('p1', { rect: makeRect(60, 360, 240, 140) });
    nm.panPopupIntoView({ getElement: () => p1 });
    env.flushRaf();
    assert.deepEqual(plain(nm.map._panByCalls[0].offset), [0, 34]);

    // Tight headroom: pop.top = 166 (only 20 px below safeTop=146), height = 340 -> pop.bottom = 506
    // upNeeded = 506 - 466 = 40, maxUp = 166 - 146 = 20 -> clamped to dy = +20
    const p2 = makeEl('p2', { rect: makeRect(60, 166, 240, 340) });
    nm.panPopupIntoView({ getElement: () => p2 });
    env.flushRaf();
    assert.deepEqual(plain(nm.map._panByCalls[1].offset), [0, 20]);

    // Non-overlapping sheet X (narrow sheet on right): safeBottom stays mapRect.bottom - 16 = 684
    env.setSheetEl(makeEl('landing-discovery-sheet', { rect: makeRect(300, 480, 112, 220) }));
    const p3 = makeEl('p3', { rect: makeRect(40, 400, 200, 150) }); // right = 240 <= 300, bottom = 550 <= 684
    nm.panPopupIntoView({ getElement: () => p3 });
    env.flushRaf();
    assert.equal(nm.map._panByCalls.length, 2, 'popup not overlapping sheet horizontally must not pan');
    ok('panPopupIntoView tightens safeBottom around #landing-discovery-sheet and clamps upward pan');
  }

  // 1e. 2 px deadzone + Math.round + synchronous fallback when requestAnimationFrame is unavailable
  {
    const env = loadNetworkMapSandbox({
      disableRaf: true,
      bodyClasses: ['is-landing-view'],
      mapRect: makeRect(0, 0, 1000, 800)
    });
    const nm = new env.NetworkMap('network-map-container');

    // Within 2 px deadzone: safeLeft = 16, safeTop = 16 -> dx = -1.9, dy = -1.9 -> skipped
    const deadzoneEl = makeEl('dz', { rect: makeRect(14.1, 14.1, 200, 100) });
    nm.panPopupIntoView({ getElement: () => deadzoneEl });
    assert.equal(nm.map._panByCalls.length, 0, 'sub-2px delta must stay inside deadzone');

    // Exactly at 2 px threshold on dx with fractional dy -> runs synchronously (no RAF) & rounds
    const edgeEl = makeEl('edge', { rect: makeRect(13.4, 15.6, 200, 100) });
    // dx = 13.4 - 16 = -2.6 -> Math.round(-2.6) = -3
    // dy = 15.6 - 16 = -0.4 -> Math.round(-0.4) = -0 (0 in JSON)
    nm.panPopupIntoView({ getElement: () => edgeEl });
    assert.equal(nm.map._panByCalls.length, 1, 'must run synchronously when requestAnimationFrame is absent');
    assert.equal(nm.map._panByCalls[0].offset[0], -3);
    assert.equal(nm.map._panByCalls[0].offset[1] === 0, true);
    ok('panPopupIntoView enforces 2 px deadzone, rounds pan deltas, and falls back synchronously without RAF');
  }
}

// ---------------------------------------------------------------------------
// 2. NetworkMap.handleRouteClick Mataró bus hit-test priority
// ---------------------------------------------------------------------------
function testHandleRouteClickBusPriority() {
  console.log('\n2. NetworkMap.handleRouteClick Mataró bus hit-test priority');
  const env = loadNetworkMapSandbox({ initialNow: 1_765_000_000_000 });
  const nm = new env.NetworkMap('network-map-container');

  // Set up an L1 Mataró route polyline at lat = 41.540, lng = 2.400..2.480
  nm.setLineCatalog([{ code: 'L1', name: 'Circular', color: '#009485' }]);
  nm.loadLineGeometry('L1', {
    color: '#009485',
    coords: [[41.540, 2.400], [41.540, 2.480]]
  });

  function makeBusMarker(id, lat, lng, { visible = true } = {}) {
    const marker = {
      id,
      _latlng: { lat, lng },
      openCount: 0,
      getLatLng() { return this._latlng; },
      setRadius() {},
      openPopup() { this.openCount++; }
    };
    if (visible) nm.busLayer.addLayer(marker);
    nm.busMarkersMap.set(id, { marker });
    return marker;
  }

  // Helper: 1 px = 0.001 deg along longitude/latitude
  const busA = makeBusMarker('L1|2670', 41.540, 2.440, { visible: true });

  // 2a. Zoom-based hit radius when _vehRadius is unset: (_vehRadius || vehicleRadiusForZoom(zoom)) + 6
  // z = 10 -> vehicleRadiusForZoom(10) = 5 -> hitRadius = 11 px
  nm._vehRadius = 0;
  nm.map._zoom = 10;
  nm.map._openedPopups.length = 0;
  // Click 11 px east of busA (on L1 polyline) -> hits busA and returns early before route popup
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.451 } });
  assert.equal(busA.openCount, 1, 'z=10 click at 11 px must hit bus marker');
  assert.equal(nm.map._openedPopups.length, 0, 'hitting bus must return early before route polyline popup');

  // Click 11.5 px east of busA (still 0 px from L1 polyline) -> outside 11 px radius -> falls back to route popup
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.4515 } });
  assert.equal(busA.openCount, 1, 'z=10 click at 11.5 px must miss bus marker');
  assert.equal(nm.map._openedPopups.length, 1, 'miss outside bus hitRadius must fall back to route popup');

  // z = 12 -> vehicleRadiusForZoom(12) = 6.5 -> hitRadius = 12.5 px
  nm._vehRadius = 0;
  nm.map._zoom = 12;
  nm.map._openedPopups.length = 0;
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.4525 } }); // 12.5 px
  assert.equal(busA.openCount, 2, 'z=12 click at 12.5 px must hit bus marker');
  assert.equal(nm.map._openedPopups.length, 0);

  // z = 13 -> vehicleRadiusForZoom(13) = 9 -> hitRadius = 15 px
  nm._vehRadius = 0;
  nm.map._zoom = 13;
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.455 } }); // 15 px
  assert.equal(busA.openCount, 3, 'z=13 click at 15 px must hit bus marker');

  // z = 15 -> vehicleRadiusForZoom(15) = 11 -> hitRadius = 17 px
  nm._vehRadius = 0;
  nm.map._zoom = 15;
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.457 } }); // 17 px
  assert.equal(busA.openCount, 4, 'z=15 click at 17 px must hit bus marker');

  // Explicit _vehRadius overrides zoom formula: _vehRadius = 4 -> hitRadius = 10 px
  nm._vehRadius = 4;
  nm.map._zoom = 15;
  nm.map._openedPopups.length = 0;
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.451 } }); // 11 px > 10 px
  assert.equal(busA.openCount, 4, 'explicit _vehRadius=4 must shrink hitRadius to 10 px');
  assert.equal(nm.map._openedPopups.length, 1, 'click outside explicit _vehRadius must fall back to route popup');
  ok('handleRouteClick computes (_vehRadius || vehicleRadiusForZoom(zoom)) + 6 hit radius and falls back to routes');

  // 2b. Hidden-layer exclusion & malformed marker resilience
  nm._vehRadius = 11; // hitRadius = 17 px
  nm.map._openedPopups.length = 0;
  const hiddenBus = makeBusMarker('L1|2671', 41.540, 2.445, { visible: false }); // 0 px from click, but hidden
  nm.busMarkersMap.set('L1|null', { marker: null });
  nm.busMarkersMap.set('L1|noll', { marker: { getLatLng: () => null, openPopup() { throw new Error('should not open'); } } });
  nm.busLayer.addLayer(nm.busMarkersMap.get('L1|noll').marker);

  // Click at 2.445: 0 px from hiddenBus, 5 px from visible busA -> must skip hiddenBus and open busA
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.445 } });
  assert.equal(hiddenBus.openCount, 0, 'hidden bus not in busLayer must never be hit-tested');
  assert.equal(busA.openCount, 5, 'closest visible bus within hitRadius must open instead of hidden bus');
  assert.equal(nm.map._openedPopups.length, 0);

  // Hide busA too -> no visible bus within hitRadius -> falls back to route popup
  nm.busLayer.removeLayer(busA);
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.445 } });
  assert.equal(busA.openCount, 5);
  assert.equal(hiddenBus.openCount, 0);
  assert.equal(nm.map._openedPopups.length, 1, 'when all nearby buses are hidden, route fallback must open');
  ok('handleRouteClick excludes hidden busLayer markers and malformed entries');

  // 2c. Closest-bus selection & exact tie-breaking
  nm.busLayer.addLayer(busA);
  const busB = makeBusMarker('L1|2672', 41.540, 2.448, { visible: true }); // 8 px east of busA
  nm.map._openedPopups.length = 0;

  // Click at 2.446: 6 px from busA, 2 px from busB -> busB wins
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.446 } });
  assert.equal(busB.openCount, 1, 'closer visible bus (2 px) must beat farther bus (6 px)');
  assert.equal(busA.openCount, 5);
  assert.equal(nm.map._openedPopups.length, 0);

  // Click at exact midpoint 2.444: 4 px from busA, 4 px from busB -> <= lets later busB win cleanly with 1 popup
  nm.handleRouteClick({ latlng: { lat: 41.540, lng: 2.444 } });
  assert.equal(busB.openCount, 2, 'equal-distance tie must deterministically open a single bus popup');
  assert.equal(busA.openCount, 5);
  assert.equal(nm.map._openedPopups.length, 0);
  ok('handleRouteClick breaks ties deterministically and returns early before route polylines');
}

// ---------------------------------------------------------------------------
// 3. TransitApp.setupLandingMapCollapse & collapse clear paths
// ---------------------------------------------------------------------------
async function testLandingMapCollapseAndClearPaths() {
  console.log('\n3. TransitApp.setupLandingMapCollapse & collapse clear paths');

  // 3a. Idempotent binding + y > 40 threshold + pageYOffset fallback + landing/explore guards
  {
    const env = loadAppSandbox({
      initialNow: 1_765_100_000_000,
      bodyClasses: ['is-landing-view']
    });
    const app = env.createApp();

    app.setupLandingMapCollapse();
    app.setupLandingMapCollapse(); // second call must be a no-op

    assert.equal(env.winListeners.get('scroll').length, 1, 'scroll listener must be bound only once');
    assert.equal(env.winListeners.get('wheel').length, 1, 'wheel overscroll listener must be bound only once');
    assert.equal(env.winListeners.get('touchmove').length, 1, 'touchmove overscroll listener must be bound only once');
    assert.equal(env.fleetPill.listenerCount('click'), 1, 'fleet pill click must be bound only once');
    assert.equal(env.fleetPill.dataset.ready, '1');

    // At y = 40 -> does not collapse
    env.sandbox.scrollY = 40;
    env.fireWindowScroll();
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'y=40 must not collapse');

    // Non-landing view at y = 120 -> does not collapse
    env.body.classList.remove('is-landing-view');
    env.sandbox.scrollY = 120;
    env.fireWindowScroll();
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'non-landing view must not collapse');

    // Explore Map active at y = 120 -> does not collapse
    env.body.classList.add('is-landing-view', 'is-map-explore');
    env.fireWindowScroll();
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'Explore Map mode must not collapse');

    // Normal landing view scrolling down from top to y = 41 -> collapses
    env.body.classList.remove('is-map-explore');
    env.sandbox.scrollY = 0;
    env.fireWindowScroll();
    env.sandbox.scrollY = 41;
    env.fireWindowScroll();
    assert.equal(env.body.classList.contains('is-map-collapsed'), true, 'y > 40 on landing view must collapse');
    assert.equal(env.mapContainer.inert, true, 'collapsed landing map container must be inert');
    assert.equal(env.mapContainer.getAttribute('aria-hidden'), 'true', 'collapsed landing map container must set aria-hidden');

    // pageYOffset fallback when scrollY is not a number
    env.body.classList.remove('is-map-collapsed');
    app.syncLandingMapInert();
    assert.equal(env.mapContainer.inert, false);
    assert.equal(env.mapContainer.getAttribute('aria-hidden'), null);
    env.sandbox.scrollY = undefined;
    env.sandbox.pageYOffset = 0;
    env.fireWindowScroll();
    env.sandbox.pageYOffset = 40;
    env.fireWindowScroll();
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'pageYOffset=40 must not collapse');
    env.sandbox.pageYOffset = 42;
    env.fireWindowScroll();
    assert.equal(env.body.classList.contains('is-map-collapsed'), true, 'pageYOffset > 40 must collapse');
    ok('setupLandingMapCollapse enforces idempotent binding, y > 40 threshold, pageYOffset fallback, and mode guards');

    // 3b. scrollToLandingTop smooth scroll & _scrollingToLandingTop guard + upward overscroll expand
    env.sandbox.scrollY = 200;
    env.fireWindowScroll();
    app.scrollToLandingTop();
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'scrollToLandingTop must clear is-map-collapsed');
    assert.equal(env.mapContainer.inert, false, 'scrollToLandingTop must clear map container inert');
    assert.equal(env.mapContainer.getAttribute('aria-hidden'), null, 'scrollToLandingTop must clear map container aria-hidden');
    assert.equal(app._scrollingToLandingTop, true, 'scrollToLandingTop must arm _scrollingToLandingTop guard');
    assert.deepEqual(env.scrollToCalls, [{ top: 0, behavior: 'smooth' }]);

    // Upward scroll frames on the way back to top stay uncollapsed
    env.sandbox.scrollY = 120;
    env.fireWindowScroll();
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'upward scroll during return-to-top must stay uncollapsed');

    // Reaching top clears the guard, and subsequent downward scroll > 40 re-collapses
    env.sandbox.scrollY = 0;
    env.fireWindowScroll();
    assert.equal(app._scrollingToLandingTop, false, 'reaching y=0 clears _scrollingToLandingTop');
    env.sandbox.scrollY = 60;
    env.fireWindowScroll();
    assert.equal(env.body.classList.contains('is-map-collapsed'), true, 'downward scroll > 40 after reaching top collapses again');

    // Upward wheel at y=0 clears is-map-collapsed
    env.sandbox.scrollY = 0;
    env.fireWindowEvent('wheel', { deltaY: -50 });
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'upward wheel at y=0 clears is-map-collapsed');
    assert.equal(env.mapContainer.inert, false, 'upward wheel expand must clear map container inert');
    assert.equal(env.mapContainer.getAttribute('aria-hidden'), null, 'upward wheel expand must clear aria-hidden');
    ok('scrollToLandingTop scrolls smoothly to top with upward guard and overscroll wheel expands at top');

    // 3c. Fleet pill is-expanded and aria-expanded toggling (+ dataset.ready guard across instances)
    env.fleetPill.click();
    assert.equal(env.fleetPill.classList.contains('is-expanded'), true);
    assert.equal(env.fleetPill.getAttribute('aria-expanded'), 'true');

    env.fleetPill.click();
    assert.equal(env.fleetPill.classList.contains('is-expanded'), false);
    assert.equal(env.fleetPill.getAttribute('aria-expanded'), 'false');

    // Fresh app instance seeing fleetPill.dataset.ready === '1' must not double-bind fleetPill
    const app2 = env.createApp();
    app2.setupLandingMapCollapse();
    assert.equal(env.fleetPill.listenerCount('click'), 1, 'fleetPill.dataset.ready must prevent duplicate click binding');
    ok('#network-map-fleet-pill toggles is-expanded and aria-expanded without duplicate listeners');
  }

  // 3d. Clearing is-map-collapsed on Explore Map entry (L7530-L7532) and showActiveLineView (L575)
  {
    const env = loadAppSandbox({
      bodyClasses: ['is-landing-view', 'is-map-collapsed']
    });
    const app = env.createApp();
    app.setupNetworkMapFullscreen();
    assert.equal(env.mapContainer.inert, true, 'initial setup with is-map-collapsed marks map container inert');
    assert.equal(env.mapContainer.getAttribute('aria-hidden'), 'true');

    // Entering Explore Map removes is-map-collapsed and restores map container interactivity
    await env.fsBtn.clickAsync();
    assert.equal(env.body.classList.contains('is-map-explore'), true, 'fullscreen button on landing enters Explore Map');
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'entering Explore Map must clear is-map-collapsed');
    assert.equal(env.mapContainer.inert, false, 'entering Explore Map must restore map container inert = false');
    assert.equal(env.mapContainer.getAttribute('aria-hidden'), null, 'entering Explore Map must clear aria-hidden');

    // Leaving Explore Map stays uncollapsed
    await env.fsBtn.clickAsync();
    assert.equal(env.body.classList.contains('is-map-explore'), false);
    assert.equal(env.body.classList.contains('is-map-collapsed'), false);
    assert.equal(env.mapContainer.inert, false);

    // Re-set landing + collapsed (not explore), then leave via showActiveLineView()
    env.body.classList.add('is-landing-view', 'is-map-collapsed');
    app.syncLandingMapInert();
    assert.equal(env.mapContainer.inert, true);
    env.body.classList.add('is-map-explore');
    app.showActiveLineView();
    assert.equal(env.body.classList.contains('is-landing-view'), false);
    assert.equal(env.body.classList.contains('is-map-explore'), false);
    assert.equal(env.body.classList.contains('is-map-collapsed'), false, 'showActiveLineView must clear is-map-collapsed');
    assert.equal(env.mapContainer.inert, false, 'showActiveLineView must restore map container inert = false');
    assert.equal(env.mapContainer.getAttribute('aria-hidden'), null, 'showActiveLineView must clear aria-hidden');
    assert.equal(env.landingView.classList.contains('active'), false);
    assert.equal(env.activeLineView.classList.contains('active'), true);
    ok('is-map-collapsed and map inert state are cleared on Explore Map entry and showActiveLineView');
  }
}

// ---------------------------------------------------------------------------
// 4. TransitApp.updateNetworkMapBadge
// ---------------------------------------------------------------------------
function testUpdateNetworkMapBadge() {
  console.log('\n4. TransitApp.updateNetworkMapBadge');

  const env = loadAppSandbox();
  let fleet = { live: 0, estimated: 0, total: 0 };
  let trains = { total: 0, inView: false, stale: 0 };
  const networkMap = {
    lineFilter: 'all',
    fleetCounts: () => fleet,
    trainCounts: () => trains
  };
  const app = env.createApp({ networkMap });

  // 4a. Zero buses, no trains, no line scope
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, 'No buses right now');
  assert.equal(env.compactEl.textContent, 'No buses right now');

  // 4b. Zero buses WITH line scope and trains (compact excludes train text)
  networkMap.lineFilter = 'L3';
  trains = { total: 2, inView: true, stale: 1 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, 'L3 · No buses right now · 2 trains in view (1 stale)');
  assert.equal(env.compactEl.textContent, 'L3 · No buses right now');

  // 4c. Live-only buses, no trains, all lines
  networkMap.lineFilter = 'all';
  fleet = { live: 4, estimated: 0, total: 4 };
  trains = { total: 0, inView: false, stale: 0 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, '4 buses · 4 live GPS');
  assert.equal(env.compactEl.textContent, '4 buses');

  // 4d. Live + estimated split
  fleet = { live: 3, estimated: 2, total: 5 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, '5 buses · 3 GPS · 2 estimated');
  assert.equal(env.compactEl.textContent, '5 buses');

  // 4e. Line-scoped filter prefix with live + estimated
  networkMap.lineFilter = 'L1';
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, 'L1 · 5 buses · 3 GPS · 2 estimated');
  assert.equal(env.compactEl.textContent, 'L1 · 5 buses');

  // 4f. Train counts: singular, plural, inView, stale, combined
  networkMap.lineFilter = 'all';
  fleet = { live: 2, estimated: 0, total: 2 };

  trains = { total: 1, inView: false, stale: 0 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, '2 buses · 2 live GPS · 1 train');
  assert.equal(env.compactEl.textContent, '2 buses');

  trains = { total: 3, inView: false, stale: 0 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, '2 buses · 2 live GPS · 3 trains');

  trains = { total: 1, inView: true, stale: 0 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, '2 buses · 2 live GPS · 1 train in view');

  trains = { total: 2, inView: false, stale: 1 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, '2 buses · 2 live GPS · 2 trains (1 stale)');

  trains = { total: 4, inView: true, stale: 2 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, '2 buses · 2 live GPS · 4 trains in view (2 stale)');
  ok('updateNetworkMapBadge formats zero-bus, live-only, split, line-scoped, and all train count combinations');

  // 4g. Bullet (•) separator splitting into #network-map-fleet-compact
  env.sandbox.ArriboI18n = makeI18nStub({
    'netMap.busesSplit': '  {total} buses • {live} GPS • {estimated} est  '
  });
  networkMap.lineFilter = 'L6';
  fleet = { live: 1, estimated: 1, total: 2 };
  trains = { total: 0, inView: false, stale: 0 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, 'L6 ·   2 buses • 1 GPS • 1 est  ');
  assert.equal(env.compactEl.textContent, 'L6 · 2 buses');

  // 4h. Missing compact element, missing badge/networkMap, and missing ArriboI18n fallback
  env.elements.delete('network-map-fleet-compact');
  env.sandbox.ArriboI18n = undefined;
  networkMap.lineFilter = 'all';
  fleet = { live: 1, estimated: 0, total: 1 };
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, 'netMap.busesLive', 'missing ArriboI18n falls back to raw i18n key');

  // Missing networkMap -> safe no-op
  app.networkMap = null;
  app.updateNetworkMapBadge();
  assert.equal(env.badgeEl.textContent, 'netMap.busesLive');

  // Missing badge element -> safe no-op
  app.networkMap = networkMap;
  env.elements.delete('network-map-fleet-badge');
  assert.doesNotThrow(() => app.updateNetworkMapBadge());
  ok('updateNetworkMapBadge handles bullet splitting, missing compact/badge/networkMap, and missing i18n');
}

(async () => {
  console.log('Running offline landing map interaction tests...');
  testPanPopupIntoView();
  testHandleRouteClickBusPriority();
  await testLandingMapCollapseAndClearPaths();
  testUpdateNetworkMapBadge();
  console.log('\nALL LANDING MAP INTERACTION TESTS PASSED');
})();
