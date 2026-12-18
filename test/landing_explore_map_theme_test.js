'use strict';

/**
 * test/landing_explore_map_theme_test.js
 *
 * Unified offline Node VM regression suite covering:
 *   1. Landing and active-line body class transitions (showLandingView, ensureNetworkMap, showActiveLineView)
 *   2. setupNetworkMapFullscreen across desktop (>= 960 px) and mobile (< 960 px) viewports:
 *      idempotency guard, scrollWheelZoom gating, Explore Map toggle, aria-pressed/i18n sync,
 *      Escape exit, native fullscreen refusal & 700 ms timeout fallback, and matchMedia resize sync
 *   3. TransitApp theme lifecycle: getInitialTheme precedence, initTheme OS change listener
 *      (with and without saved preference), toggleTheme, and setTheme propagation to both maps
 *   4. TransitMap.prototype.setTheme and NetworkMap.prototype.setTheme: tile layer updates,
 *      _themeTokens invalidation, bus/Moventis/train marker restyling, canvas redraws, null-map safety
 *   5. Mataró bus marker styling in redrawLineBuses: ghost vs live fillOpacity (0.82 vs 0.96),
 *      dashArray: null, _stale: false, and existing.ring !== ring restyling
 *   6. Desktop @media (min-width: 960px) legend CSS gating in public/css/base.css
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

const THEME_TOKENS = {
  dark: {
    '--bg-surface': '#111827',
    '--accent-live': '#22c55e',
    '--accent-warning': '#f59e0b',
    '--text-muted': '#94a3b8',
  },
  light: {
    '--bg-surface': '#ffffff',
    '--accent-live': '#16a34a',
    '--accent-warning': '#d97706',
    '--text-muted': '#64748b',
  },
};

const I18N_MAP = {
  'netMap.fullscreen': 'Explorar mapa',
  'netMap.exitFullscreen': 'Sortir del mapa',
  'index.themeToLight': 'Canvia a tema clar',
  'index.themeToDark': 'Canvia a tema fosc',
};

function createClassList() {
  const set = new Set();
  return {
    add(...classes) {
      for (const c of classes) {
        if (c) set.add(c);
      }
    },
    remove(...classes) {
      for (const c of classes) {
        if (c) set.delete(c);
      }
    },
    toggle(c, force) {
      if (force === undefined) {
        if (set.has(c)) {
          set.delete(c);
          return false;
        }
        set.add(c);
        return true;
      }
      if (force) {
        set.add(c);
        return true;
      }
      set.delete(c);
      return false;
    },
    contains(c) {
      return set.has(c);
    },
    values() {
      return [...set];
    },
  };
}

function createMockElement(id, tag = 'div') {
  const attrs = new Map();
  const listeners = new Map();
  const el = {
    id,
    tagName: tag.toUpperCase(),
    innerHTML: '',
    textContent: '',
    title: '',
    className: '',
    hidden: false,
    style: {},
    dataset: {},
    children: [],
    parentElement: null,
    classList: createClassList(),
    setAttribute(name, value) {
      attrs.set(name, String(value));
    },
    getAttribute(name) {
      return attrs.has(name) ? attrs.get(name) : null;
    },
    removeAttribute(name) {
      attrs.delete(name);
    },
    hasAttribute(name) {
      return attrs.has(name);
    },
    appendChild(child) {
      child.parentElement = this;
      this.children.push(child);
      return child;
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
    dispatchEvent(type, event = {}) {
      const list = [...(listeners.get(type) || [])];
      return list.map((fn) => fn(event));
    },
    listenerCount(type) {
      return (listeners.get(type) || []).length;
    },
    closest(selector) {
      let cur = this;
      while (cur) {
        if (selector.startsWith('.') && cur.classList.contains(selector.slice(1))) return cur;
        if (selector.startsWith('#') && cur.id === selector.slice(1)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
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
      const lat = Array.isArray(p) ? Number(p[0]) : Number(p?.lat);
      const lng = Array.isArray(p) ? Number(p[1]) : Number(p?.lng ?? p?.lon);
      if (!Number.isFinite(lat) || !Number.isFinite(lng)) continue;
      if (lat < south) south = lat;
      if (lat > north) north = lat;
      if (lng < west) west = lng;
      if (lng > east) east = lng;
    }
    return new MockBounds(south, west, north, east);
  }
  isValid() {
    return Number.isFinite(this.south) && Number.isFinite(this.west)
      && Number.isFinite(this.north) && Number.isFinite(this.east);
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

function createFakeTimers() {
  let now = 1_700_000_000_000;
  let nextId = 1;
  const timers = new Map();
  const rafQueue = [];

  const setTimeoutFn = (fn, delay = 0) => {
    const id = nextId++;
    timers.set(id, { id, fn, at: now + Math.max(0, Number(delay) || 0) });
    return id;
  };
  const clearTimeoutFn = (id) => {
    timers.delete(id);
  };
  const advanceBy = (ms) => {
    const target = now + ms;
    while (true) {
      let earliest = null;
      for (const entry of timers.values()) {
        if (entry.at <= target && (!earliest || entry.at < earliest.at || (entry.at === earliest.at && entry.id < earliest.id))) {
          earliest = entry;
        }
      }
      if (!earliest) break;
      timers.delete(earliest.id);
      now = earliest.at;
      earliest.fn();
    }
    now = target;
  };
  const requestAnimationFrameFn = (fn) => {
    const id = nextId++;
    rafQueue.push({ id, fn });
    return id;
  };
  const cancelAnimationFrameFn = (id) => {
    const idx = rafQueue.findIndex((item) => item.id === id);
    if (idx >= 0) rafQueue.splice(idx, 1);
  };
  const flushRaf = () => {
    const pending = rafQueue.splice(0, rafQueue.length);
    for (const item of pending) item.fn(now);
    return pending.length;
  };

  return {
    now: () => now,
    setTimeout: setTimeoutFn,
    clearTimeout: clearTimeoutFn,
    requestAnimationFrame: requestAnimationFrameFn,
    cancelAnimationFrame: cancelAnimationFrameFn,
    advanceBy,
    flushRaf,
    pendingTimerCount: () => timers.size,
    pendingRafCount: () => rafQueue.length,
  };
}

async function flushMicrotasks(turns = 6) {
  for (let i = 0; i < turns; i++) {
    await Promise.resolve();
  }
}

function createVmHarness(opts = {}) {
  const timers = createFakeTimers();
  const storageMap = new Map(Object.entries(opts.initialStorage || {}));
  const localStorage = {
    getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
    setItem(k, v) { storageMap.set(k, String(v)); },
    removeItem(k) { storageMap.delete(k); },
    clear() { storageMap.clear(); },
    _dump() { return Object.fromEntries(storageMap.entries()); },
  };

  const mediaState = new Map(Object.entries({
    '(min-width: 960px)': opts.isDesktop !== undefined ? Boolean(opts.isDesktop) : true,
    '(prefers-color-scheme: light)': Boolean(opts.prefersLight),
    '(prefers-color-scheme: dark)': Boolean(opts.prefersDark),
  }));
  const mediaListeners = new Map();

  function matchMedia(query) {
    if (!mediaListeners.has(query)) mediaListeners.set(query, []);
    return {
      media: query,
      get matches() { return Boolean(mediaState.get(query)); },
      addEventListener(type, fn) {
        if (type === 'change') mediaListeners.get(query).push(fn);
      },
      removeEventListener(type, fn) {
        if (type !== 'change') return;
        const list = mediaListeners.get(query);
        const idx = list.indexOf(fn);
        if (idx >= 0) list.splice(idx, 1);
      },
    };
  }

  function setMediaMatch(query, matches, { fireChange = true } = {}) {
    mediaState.set(query, Boolean(matches));
    if (fireChange) {
      const list = [...(mediaListeners.get(query) || [])];
      for (const fn of list) fn({ matches: Boolean(matches), media: query });
    }
  }

  const elements = new Map();
  const registerEl = (id, tag = 'div') => {
    const el = createMockElement(id, tag);
    elements.set(id, el);
    return el;
  };

  const viewLanding = registerEl('view-landing');
  viewLanding.classList.add('active');
  registerEl('view-active-line');
  registerEl('header-line-badge');
  registerEl('header-mode-badge');
  registerEl('header-subtitle');
  registerEl('btn-theme-toggle', 'button');
  registerEl('map-container');
  registerEl('network-map-container');
  registerEl('network-map-legend');
  registerEl('network-map-fleet-badge');
  registerEl('network-map-trains-toggle');

  const frame = createMockElement('network-map-frame', 'div');
  frame.classList.add('network-map-frame');
  const fsBtn = registerEl('network-map-fullscreen', 'button');
  frame.appendChild(fsBtn);

  const docListeners = new Map();
  const document = {
    hidden: false,
    title: '',
    fullscreenEnabled: opts.fullscreenEnabled !== undefined ? opts.fullscreenEnabled : true,
    fullscreenElement: null,
    documentElement: createMockElement('html', 'html'),
    body: createMockElement('body', 'body'),
    getElementById(id) { return elements.get(id) || null; },
    createElement(tag) { return createMockElement('', tag); },
    querySelector() { return null; },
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
    dispatchEvent(type, event = {}) {
      const list = [...(docListeners.get(type) || [])];
      return list.map((fn) => fn(event));
    },
    async exitFullscreen() {
      this.fullscreenElement = null;
      this.dispatchEvent('fullscreenchange');
    },
  };
  document.documentElement.setAttribute('data-theme', opts.initialDataTheme || 'dark');

  const tileLayerCalls = [];
  const removedTileLayers = [];
  let computedStyleCalls = 0;

  class BaseCanvas {
    constructor(options = {}) {
      this.options = { ...options };
      this._layers = new Set();
      this._ctx = {};
      this.redrawCalls = 0;
    }
    _addLayer(l) { this._layers.add(l); }
    _removeLayer(l) { this._layers.delete(l); }
    _updatePath() {}
    _redraw() { this.redrawCalls += 1; }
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
      this._latlngs = latlngs.map((p) => ({ lat: Number(p[0]), lng: Number(p[1]) }));
      this.options = { ...options };
      this._bounds = MockBounds.fromPoints(this._latlngs);
    }
    addTo(group) { group.addLayer(this); return this; }
    getBounds() { return this._bounds; }
    getLatLngs() { return this._latlngs; }
    setStyle(s) { Object.assign(this.options, s); return this; }
  }

  class MockCircleMarker {
    constructor(latlng, options = {}) {
      this._latlng = { lat: Number(latlng[0]), lng: Number(latlng[1]) };
      this.options = { ...options };
      this.styleCalls = [];
      this._popupOpen = false;
      this._popupHtml = '';
    }
    addTo(group) { group.addLayer(this); return this; }
    bindPopup() { return this; }
    getPopup() { return null; }
    isPopupOpen() { return this._popupOpen; }
    setPopupContent(html) { this._popupHtml = html; return this; }
    setLatLng(ll) { this._latlng = { lat: Number(ll[0]), lng: Number(ll[1]) }; return this; }
    getLatLng() { return this._latlng; }
    setStyle(s) {
      this.styleCalls.push({ ...s });
      Object.assign(this.options, s);
      return this;
    }
    on() { return this; }
  }

  class MockMap {
    constructor(containerId) {
      this._containerId = containerId;
      this._handlers = new Map();
      this._layers = new Set();
      this._zoom = 13;
      this._bounds = new MockBounds(41.52, 2.42, 41.56, 2.46);
      this.invalidateSizeCalls = 0;
      this.fitBoundsCalls = [];
      this.wheelEnabled = true;
      this.wheelEnableCalls = 0;
      this.wheelDisableCalls = 0;
      this.scrollWheelZoom = {
        enable: () => {
          this.wheelEnabled = true;
          this.wheelEnableCalls += 1;
        },
        disable: () => {
          this.wheelEnabled = false;
          this.wheelDisableCalls += 1;
        },
      };
    }
    setView(_center, zoom) { this._zoom = zoom; return this; }
    getZoom() { return this._zoom; }
    getBounds() { return this._bounds; }
    getContainer() { return elements.get(this._containerId) || elements.get('network-map-container'); }
    addLayer(l) { this._layers.add(l); return this; }
    removeLayer(l) {
      this._layers.delete(l);
      if (l && l._isTileLayer) removedTileLayers.push(l);
      return this;
    }
    hasLayer(l) { return this._layers.has(l); }
    createPane() { return { style: {} }; }
    invalidateSize() { this.invalidateSizeCalls += 1; }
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
    fitBounds(bounds, optsArg) {
      this.fitBoundsCalls.push({ bounds, opts: optsArg });
      if (bounds && typeof bounds.isValid === 'function' && bounds.isValid()) {
        this._bounds = new MockBounds(bounds.south, bounds.west, bounds.north, bounds.east);
      }
      return this;
    }
    remove() { this._layers.clear(); }
  }

  const L = {
    Canvas: BaseCanvas,
    canvas: (o) => new BaseCanvas(o),
    map: (id) => new MockMap(id),
    tileLayer: (url, o) => {
      const layer = {
        _isTileLayer: true,
        url,
        options: { ...o },
        addTo(map) {
          map.addLayer(this);
          return this;
        },
      };
      tileLayerCalls.push(layer);
      return layer;
    },
    featureGroup: () => new MockLayerGroup(),
    layerGroup: () => new MockLayerGroup(),
    polyline: (pts, o) => new MockPolyline(pts, o),
    circleMarker: (ll, o) => new MockCircleMarker(ll, o),
    marker: (ll, o) => new MockCircleMarker(ll, o),
    divIcon: (o) => ({ ...o }),
    latLngBounds: (sw, ne) => new MockBounds(sw.lat, sw.lng, ne.lat, ne.lng),
    control: { zoom: () => ({ addTo() { return this; } }) },
  };

  const sandbox = {
    console,
    Math,
    Date: Object.assign(function FakeDate(...args) {
      return args.length ? new Date(...args) : new Date(timers.now());
    }, {
      now: () => timers.now(),
      parse: Date.parse,
      UTC: Date.UTC,
    }),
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
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    requestAnimationFrame: timers.requestAnimationFrame,
    cancelAnimationFrame: timers.cancelAnimationFrame,
    L,
    document,
    localStorage,
    matchMedia,
    getComputedStyle(el) {
      computedStyleCalls += 1;
      const theme = el?.getAttribute?.('data-theme') === 'light' ? 'light' : 'dark';
      const tokens = THEME_TOKENS[theme];
      return {
        getPropertyValue(name) {
          return tokens[name] || '';
        },
      };
    },
    ArriboI18n: {
      t(key) { return Object.prototype.hasOwnProperty.call(I18N_MAP, key) ? I18N_MAP[key] : key; },
    },
    navigator: {},
    ResizeObserver: undefined,
    fetch: async () => { throw new Error('Unexpected offline fetch call'); },
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  vm.createContext(sandbox);
  if (opts.loadUtils !== false) {
    fl.loadSharedUtils(sandbox);
  }
  if (opts.loadMaps !== false) {
    fl.loadMap(sandbox);
    fl.loadNetworkMap(sandbox);
  }
  if (opts.loadApp !== false) {
    fl.loadMainApp(sandbox);
    vm.runInContext('window.TransitApp = TransitApp;', sandbox);
  }

  return {
    sandbox,
    document,
    elements,
    frame,
    fsBtn,
    localStorage,
    timers,
    setMediaMatch,
    tileLayerCalls,
    removedTileLayers,
    getComputedStyleCalls: () => computedStyleCalls,
    resetComputedStyleCalls: () => { computedStyleCalls = 0; },
  };
}

function makeStubApp(sandbox) {
  const app = Object.create(sandbox.TransitApp.prototype);
  app.currentTheme = 'dark';
  app.availableLines = [];
  app.catalogAllLines = [];
  app.landingFilter = 'all';
  app.networkMapSeq = 0;
  app.networkTrainsSeq = 0;
  app.renderLandingHeader = () => {};
  app.renderLandingFavoriteLines = () => {};
  app.renderLandingFavorites = () => {};
  app.updateHeaderFavoritesBadge = () => {};
  app.resumeNetworkMap = () => {};
  app.ensureViewModeControlsExist = () => {};
  app.pauseNetworkMap = () => {};
  app.catalogOperators = () => [];
  app.readNetworkMapFilter = () => null;
  app.loadNetworkRailRoutes = () => {};
  app.renderNetworkTrainToggle = () => {};
  app.refreshNetworkMap = () => {};
  app.startNetworkMapTimer = () => {};
  app.startAnimationLoop = () => {};
  return app;
}

// ============================================================================
// 1. Landing and active-line body class transitions
// ============================================================================
function testLandingAndActiveLineTransitions() {
  const env = createVmHarness();
  const app = makeStubApp(env.sandbox);
  const viewLanding = env.elements.get('view-landing');
  const viewActive = env.elements.get('view-active-line');

  const nm = new env.sandbox.NetworkMap('network-map-container');
  app.networkMap = nm;

  let mapInvalidateCalls = 0;
  let mapFitCalls = 0;
  app.mapController = {
    invalidateSize() { mapInvalidateCalls += 1; },
    fitRouteBounds() { mapFitCalls += 1; },
  };

  // showLandingView adds is-landing-view and schedules RAF invalidateSize.
  viewLanding.classList.remove('active');
  viewActive.classList.add('active');
  const beforeInv = nm.map.invalidateSizeCalls;

  app.showLandingView();
  assert.equal(env.document.body.classList.contains('is-landing-view'), true, 'showLandingView adds is-landing-view');
  assert.equal(viewLanding.classList.contains('active'), true, 'showLandingView activates #view-landing');
  assert.equal(viewActive.classList.contains('active'), false, 'showLandingView deactivates #view-active-line');
  assert.equal(nm.map.invalidateSizeCalls, beforeInv, 'invalidateSize is deferred to requestAnimationFrame');
  assert.equal(env.timers.flushRaf() >= 1, true, 'showLandingView schedules a RAF callback');
  assert.equal(nm.map.invalidateSizeCalls, beforeInv + 1, 'RAF callback calls networkMap.map.invalidateSize');

  // showActiveLineView removes both is-landing-view and is-map-explore.
  env.document.body.classList.add('is-map-explore');
  app.showActiveLineView();
  assert.equal(env.document.body.classList.contains('is-landing-view'), false, 'showActiveLineView removes is-landing-view');
  assert.equal(env.document.body.classList.contains('is-map-explore'), false, 'showActiveLineView removes is-map-explore');
  assert.equal(viewLanding.classList.contains('active'), false, 'showActiveLineView deactivates #view-landing');
  assert.equal(viewActive.classList.contains('active'), true, 'showActiveLineView activates #view-active-line');
  assert.equal(mapInvalidateCalls, 1, 'showActiveLineView invalidates mapController immediately');
  env.timers.advanceBy(100);
  assert.equal(mapInvalidateCalls, 2, 'showActiveLineView invalidates mapController again after 100ms');
  assert.equal(mapFitCalls, 1, 'showActiveLineView fits route bounds after 100ms');

  // ensureNetworkMap adds is-landing-view only when #view-landing is active.
  const env2 = createVmHarness();
  const app2 = makeStubApp(env2.sandbox);
  env2.elements.get('view-landing').classList.remove('active');
  app2.ensureNetworkMap();
  assert.equal(env2.document.body.classList.contains('is-landing-view'), false, 'ensureNetworkMap does not add is-landing-view when landing is inactive');

  const env3 = createVmHarness();
  const app3 = makeStubApp(env3.sandbox);
  env3.elements.get('view-landing').classList.add('active');
  app3.ensureNetworkMap();
  assert.equal(env3.document.body.classList.contains('is-landing-view'), true, 'ensureNetworkMap adds is-landing-view when #view-landing is active');
  assert.equal(env3.fsBtn.dataset.ready, '1', 'ensureNetworkMap wires setupNetworkMapFullscreen');
  assert.equal(app3.networkMap.map.wheelEnabled, false, 'desktop landing map disables scrollWheelZoom on initial setup');

  ok('showLandingView, ensureNetworkMap, and showActiveLineView manage body classes and resize invalidation');
}

// ============================================================================
// 2. setupNetworkMapFullscreen (desktop & mobile)
// ============================================================================
async function testSetupNetworkMapFullscreenDesktopAndMobile() {
  // 2a. Missing DOM elements return safely.
  {
    const env = createVmHarness({ isDesktop: true });
    const app = makeStubApp(env.sandbox);
    env.elements.delete('network-map-fullscreen');
    assert.doesNotThrow(() => app.setupNetworkMapFullscreen(), 'missing button does not throw');
  }

  // 2b. Desktop Explore Map, idempotency, scrollWheelZoom gating, aria/i18n, Escape, and 960px matchMedia sync.
  {
    const env = createVmHarness({ isDesktop: true });
    const app = makeStubApp(env.sandbox);
    app.networkMap = new env.sandbox.NetworkMap('network-map-container');
    env.document.body.classList.add('is-landing-view');

    app.setupNetworkMapFullscreen();
    assert.equal(env.fsBtn.dataset.ready, '1', 'sets btn.dataset.ready = "1"');
    const clickListenersAfterFirst = env.fsBtn.listenerCount('click');
    app.setupNetworkMapFullscreen();
    assert.equal(env.fsBtn.listenerCount('click'), clickListenersAfterFirst, 'second setupNetworkMapFullscreen call is idempotent');

    // Initial desktop background state: scroll-wheel zoom disabled, aria-pressed false, fullscreen i18n keys.
    assert.equal(app.networkMap.map.wheelEnabled, false, 'desktop landing disables scrollWheelZoom initially');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'false', 'aria-pressed starts false');
    assert.equal(env.fsBtn.dataset.i18nTitle, 'netMap.fullscreen', 'initial i18nTitle is netMap.fullscreen');
    assert.equal(env.fsBtn.dataset.i18nAriaLabel, 'netMap.fullscreen', 'initial i18nAriaLabel is netMap.fullscreen');
    assert.equal(env.fsBtn.title, I18N_MAP['netMap.fullscreen'], 'initial title uses i18n text');
    assert.equal(env.fsBtn.getAttribute('aria-label'), I18N_MAP['netMap.fullscreen'], 'initial aria-label uses i18n text');
    const inv0 = app.networkMap.map.invalidateSizeCalls;
    env.timers.flushRaf();
    assert.equal(app.networkMap.map.invalidateSizeCalls, inv0 + 1, 'initial sync schedules invalidateSize via RAF');

    // Click enters Explore Map mode.
    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(env.document.body.classList.contains('is-map-explore'), true, 'click adds is-map-explore on desktop');
    assert.equal(env.frame.classList.contains('is-pseudo-fullscreen'), false, 'desktop Explore Map does not use pseudo-fullscreen');
    assert.equal(app.networkMap.map.wheelEnabled, true, 'Explore Map enables scrollWheelZoom');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'true', 'Explore Map sets aria-pressed="true"');
    assert.equal(env.fsBtn.dataset.i18nTitle, 'netMap.exitFullscreen', 'Explore Map updates i18nTitle');
    assert.equal(env.fsBtn.dataset.i18nAriaLabel, 'netMap.exitFullscreen', 'Explore Map updates i18nAriaLabel');
    assert.equal(env.fsBtn.title, I18N_MAP['netMap.exitFullscreen'], 'Explore Map updates title');
    assert.equal(env.fsBtn.getAttribute('aria-label'), I18N_MAP['netMap.exitFullscreen'], 'Explore Map updates aria-label');
    const inv1 = app.networkMap.map.invalidateSizeCalls;
    env.timers.flushRaf();
    assert.equal(app.networkMap.map.invalidateSizeCalls, inv1 + 1, 'Explore Map toggle triggers invalidateSize');

    // Non-Escape key does not exit Explore Map.
    env.document.dispatchEvent('keydown', { key: 'Enter' });
    assert.equal(env.document.body.classList.contains('is-map-explore'), true, 'non-Escape key keeps Explore Map active');

    // Escape exits Explore Map and re-disables scrollWheelZoom.
    env.document.dispatchEvent('keydown', { key: 'Escape' });
    assert.equal(env.document.body.classList.contains('is-map-explore'), false, 'Escape removes is-map-explore');
    assert.equal(app.networkMap.map.wheelEnabled, false, 'Escape re-disables scrollWheelZoom on desktop landing');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'false', 'Escape resets aria-pressed="false"');
    assert.equal(env.fsBtn.dataset.i18nTitle, 'netMap.fullscreen', 'Escape resets i18nTitle');

    // Click twice toggles Explore Map on then off.
    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(env.document.body.classList.contains('is-map-explore'), true, 'click re-enters Explore Map');
    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(env.document.body.classList.contains('is-map-explore'), false, 'second click exits Explore Map');
    assert.equal(app.networkMap.map.wheelEnabled, false, 'second click re-disables scrollWheelZoom');

    // Crossing the 960px breakpoint on landing keeps floating-map scrollWheelZoom disabled until Explore Map.
    env.setMediaMatch('(min-width: 960px)', false);
    assert.equal(app.networkMap.map.wheelEnabled, false, 'mobile landing keeps scrollWheelZoom disabled until Explore Map');
    env.setMediaMatch('(min-width: 960px)', true);
    assert.equal(app.networkMap.map.wheelEnabled, false, 'crossing back >= 960px on landing keeps scrollWheelZoom disabled');
  }

  // 2c. Mobile landing view uses Explore Map (floating-map background); non-landing mobile uses pseudo-fullscreen.
  {
    const env = createVmHarness({ isDesktop: false, fullscreenEnabled: false });
    const app = makeStubApp(env.sandbox);
    app.networkMap = new env.sandbox.NetworkMap('network-map-container');
    env.document.body.classList.add('is-landing-view');

    app.setupNetworkMapFullscreen();
    assert.equal(app.networkMap.map.wheelEnabled, false, 'mobile landing disables scrollWheelZoom until Explore Map');

    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(env.document.body.classList.contains('is-map-explore'), true, 'mobile landing click enters Explore Map');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'true', 'mobile Explore Map sets aria-pressed="true"');

    // Escape exits mobile Explore Map.
    env.document.dispatchEvent('keydown', { key: 'Escape' });
    assert.equal(env.document.body.classList.contains('is-map-explore'), false, 'Escape exits mobile Explore Map');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'false', 'Escape resets aria-pressed="false"');

    // Outside landing view, unavailable native fullscreen falls back to pseudo-fullscreen.
    env.document.body.classList.remove('is-landing-view');
    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(env.frame.classList.contains('is-pseudo-fullscreen'), true, 'non-landing unavailable native fullscreen adds is-pseudo-fullscreen');
    assert.equal(env.document.body.classList.contains('network-map-fullscreen-open'), true, 'adds network-map-fullscreen-open body lock');
    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(env.frame.classList.contains('is-pseudo-fullscreen'), false, 'second click exits pseudo-fullscreen');
    assert.equal(env.document.body.classList.contains('network-map-fullscreen-open'), false, 'second click removes body lock');
  }

  // 2d. Mobile: native fullscreen succeeds and exits cleanly without pseudo-fullscreen.
  {
    const env = createVmHarness({ isDesktop: false, fullscreenEnabled: true });
    const app = makeStubApp(env.sandbox);
    app.networkMap = new env.sandbox.NetworkMap('network-map-container');
    let exitCalls = 0;
    env.document.exitFullscreen = async () => {
      exitCalls += 1;
      env.document.fullscreenElement = null;
      env.document.dispatchEvent('fullscreenchange');
    };
    env.frame.requestFullscreen = async () => {
      env.document.fullscreenElement = env.frame;
      env.document.dispatchEvent('fullscreenchange');
    };

    app.setupNetworkMapFullscreen();
    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(env.document.fullscreenElement, env.frame, 'native fullscreen sets fullscreenElement');
    assert.equal(env.frame.classList.contains('is-pseudo-fullscreen'), false, 'successful native fullscreen does not add pseudo-fullscreen');
    assert.equal(env.document.body.classList.contains('network-map-fullscreen-open'), false, 'successful native fullscreen does not add body lock');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'true', 'native fullscreen sets aria-pressed="true"');

    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(exitCalls, 1, 'second click calls document.exitFullscreen()');
    assert.equal(env.document.fullscreenElement, null, 'exitFullscreen clears fullscreenElement');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'false', 'exit resets aria-pressed="false"');
  }

  // 2e. Mobile: native fullscreen refusal (rejected promise) falls back to pseudo-fullscreen.
  {
    const env = createVmHarness({ isDesktop: false, fullscreenEnabled: true });
    const app = makeStubApp(env.sandbox);
    app.networkMap = new env.sandbox.NetworkMap('network-map-container');
    env.frame.requestFullscreen = () => Promise.reject(new Error('Permission denied'));

    app.setupNetworkMapFullscreen();
    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();
    assert.equal(env.frame.classList.contains('is-pseudo-fullscreen'), true, 'refused native fullscreen falls back to is-pseudo-fullscreen');
    assert.equal(env.document.body.classList.contains('network-map-fullscreen-open'), true, 'refused native fullscreen adds body lock');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'true', 'refusal fallback sets aria-pressed="true"');
  }

  // 2f. Mobile: native fullscreen hangs -> 700 ms fake-timer timeout falls back to pseudo-fullscreen.
  {
    const env = createVmHarness({ isDesktop: false, fullscreenEnabled: true });
    const app = makeStubApp(env.sandbox);
    app.networkMap = new env.sandbox.NetworkMap('network-map-container');
    env.frame.requestFullscreen = () => new Promise(() => {}); // Never settles

    app.setupNetworkMapFullscreen();
    env.fsBtn.dispatchEvent('click');
    await flushMicrotasks();

    // Before 700 ms, fallback has not fired yet.
    env.timers.advanceBy(699);
    await flushMicrotasks();
    assert.equal(env.frame.classList.contains('is-pseudo-fullscreen'), false, 'does not trigger fallback before 700ms');

    // At 700 ms, fallback activates deterministically.
    env.timers.advanceBy(1);
    await flushMicrotasks();
    assert.equal(env.frame.classList.contains('is-pseudo-fullscreen'), true, 'triggers is-pseudo-fullscreen fallback at 700ms');
    assert.equal(env.document.body.classList.contains('network-map-fullscreen-open'), true, 'adds body lock on 700ms timeout fallback');
    assert.equal(env.fsBtn.getAttribute('aria-pressed'), 'true', 'timeout fallback sets aria-pressed="true"');
  }

  ok('setupNetworkMapFullscreen covers desktop Explore Map, wheel gating, Escape, breakpoint sync, and mobile native/refusal/700ms fallbacks');
}

// ============================================================================
// 3. TransitApp theme lifecycle
// ============================================================================
function testTransitAppThemeLifecycle() {
  // 3a. getInitialTheme delegates to TransitUtils.getStoredTheme when available (real public/js/shared/utils.js).
  {
    const env = createVmHarness({ initialStorage: { bad_amb_theme: 'light' }, loadMaps: false });
    const app = makeStubApp(env.sandbox);
    assert.equal(app.getInitialTheme(), 'light', 'delegates to TransitUtils.getStoredTheme and migrates legacy bad_amb_theme');
    assert.equal(env.localStorage.getItem('arribo_theme'), 'light', 'TransitUtils.getStoredTheme migrates legacy key to arribo_theme');
  }

  // 3b. getInitialTheme custom TransitUtils.getStoredTheme delegation.
  {
    const env = createVmHarness({ loadUtils: false, loadMaps: false });
    let called = 0;
    env.sandbox.TransitUtils = {
      getStoredTheme() { called += 1; return 'light'; },
    };
    const app = makeStubApp(env.sandbox);
    assert.equal(app.getInitialTheme(), 'light', 'returns value from TransitUtils.getStoredTheme');
    assert.equal(called, 1, 'calls TransitUtils.getStoredTheme exactly once');
  }

  // 3c. getInitialTheme fallback precedence without TransitUtils.getStoredTheme:
  //     arribo_theme > bad_amb_theme > prefers-color-scheme: light > dark default.
  {
    const env = createVmHarness({ loadUtils: false, loadMaps: false, prefersLight: true });
    const app = makeStubApp(env.sandbox);

    // arribo_theme wins over bad_amb_theme and prefers-color-scheme: light.
    env.localStorage.setItem('arribo_theme', 'dark');
    env.localStorage.setItem('bad_amb_theme', 'light');
    assert.equal(app.getInitialTheme(), 'dark', 'arribo_theme takes precedence over bad_amb_theme and media query');

    // Invalid arribo_theme falls through (non-empty invalid string is truthy in ||, so test absent arribo_theme).
    env.localStorage.removeItem('arribo_theme');
    assert.equal(app.getInitialTheme(), 'light', 'legacy bad_amb_theme is used when arribo_theme is absent');

    // Invalid saved value falls through to prefers-color-scheme: light.
    env.localStorage.setItem('bad_amb_theme', 'sepia');
    assert.equal(app.getInitialTheme(), 'light', 'invalid stored theme falls back to prefers-color-scheme: light');

    // No saved preference and prefers-color-scheme: light false -> dark default.
    env.localStorage.clear();
    env.setMediaMatch('(prefers-color-scheme: light)', false, { fireChange: false });
    assert.equal(app.getInitialTheme(), 'dark', 'defaults to dark when nothing saved and prefers-color-scheme: light is false');
  }

  // 3d. initTheme sets data-theme, listens to prefers-color-scheme: dark change, honors saved preferences.
  {
    const env = createVmHarness({ loadMaps: false });
    const app = makeStubApp(env.sandbox);
    const mapCalls = [];
    const netCalls = [];
    app.mapController = { setTheme: (t) => mapCalls.push(t) };
    app.networkMap = { setTheme: (t) => netCalls.push(t) };
    app.currentTheme = 'dark';

    app.initTheme();
    assert.equal(env.document.documentElement.getAttribute('data-theme'), 'dark', 'initTheme sets documentElement data-theme');

    // Without saved preference, OS change switches theme with save=false (no localStorage write) and propagates to both maps.
    env.setMediaMatch('(prefers-color-scheme: dark)', false);
    assert.equal(app.currentTheme, 'light', 'OS change to light updates currentTheme when no preference saved');
    assert.equal(env.document.documentElement.getAttribute('data-theme'), 'light', 'OS change updates data-theme attribute');
    assert.equal(env.localStorage.getItem('arribo_theme'), null, 'OS change does not persist arribo_theme');
    assert.equal(env.localStorage.getItem('bad_amb_theme'), null, 'OS change does not persist bad_amb_theme');
    assert.deepEqual(mapCalls, ['light'], 'OS change propagates to mapController.setTheme');
    assert.deepEqual(netCalls, ['light'], 'OS change propagates to networkMap.setTheme');

    env.setMediaMatch('(prefers-color-scheme: dark)', true);
    assert.equal(app.currentTheme, 'dark', 'OS change back to dark updates currentTheme');
    assert.deepEqual(mapCalls, ['light', 'dark'], 'OS change back to dark propagates to mapController');
    assert.deepEqual(netCalls, ['light', 'dark'], 'OS change back to dark propagates to networkMap');

    // With saved arribo_theme, OS change is ignored.
    env.localStorage.setItem('arribo_theme', 'dark');
    env.setMediaMatch('(prefers-color-scheme: dark)', false);
    assert.equal(app.currentTheme, 'dark', 'saved arribo_theme blocks OS theme override');
    assert.equal(mapCalls.length, 2, 'saved arribo_theme prevents redundant mapController.setTheme');

    // With saved legacy bad_amb_theme only, OS change is also ignored.
    env.localStorage.removeItem('arribo_theme');
    env.localStorage.setItem('bad_amb_theme', 'dark');
    env.setMediaMatch('(prefers-color-scheme: dark)', false);
    assert.equal(app.currentTheme, 'dark', 'saved legacy bad_amb_theme blocks OS theme override');
    assert.equal(netCalls.length, 2, 'saved legacy bad_amb_theme prevents redundant networkMap.setTheme');
  }

  // 3e. toggleTheme and setTheme persistence (with and without TransitUtils.setStoredTheme) and dual-map propagation.
  {
    const env = createVmHarness({ loadMaps: false });
    const app = makeStubApp(env.sandbox);
    const mapCalls = [];
    const netCalls = [];
    app.mapController = { setTheme: (t) => mapCalls.push(t) };
    app.networkMap = { setTheme: (t) => netCalls.push(t) };
    app.currentTheme = 'dark';

    app.toggleTheme();
    assert.equal(app.currentTheme, 'light', 'toggleTheme flips dark -> light');
    assert.equal(env.document.documentElement.getAttribute('data-theme'), 'light', 'toggleTheme updates data-theme');
    assert.equal(env.localStorage.getItem('arribo_theme'), 'light', 'toggleTheme persists arribo_theme');
    assert.equal(env.localStorage.getItem('bad_amb_theme'), 'light', 'toggleTheme persists legacy bad_amb_theme');
    assert.deepEqual(mapCalls, ['light'], 'toggleTheme propagates to mapController.setTheme');
    assert.deepEqual(netCalls, ['light'], 'toggleTheme propagates to networkMap.setTheme');

    app.toggleTheme();
    assert.equal(app.currentTheme, 'dark', 'toggleTheme flips light -> dark');
    assert.equal(env.localStorage.getItem('arribo_theme'), 'dark', 'second toggle persists dark');
    assert.deepEqual(mapCalls, ['light', 'dark'], 'second toggle propagates to mapController');
    assert.deepEqual(netCalls, ['light', 'dark'], 'second toggle propagates to networkMap');

    // Fallback direct storage path when TransitUtils.setStoredTheme is unavailable.
    const envNoUtils = createVmHarness({ loadUtils: false, loadMaps: false });
    const appNoUtils = makeStubApp(envNoUtils.sandbox);
    appNoUtils.mapController = null;
    appNoUtils.networkMap = null;
    appNoUtils.setTheme('light', true);
    assert.equal(envNoUtils.document.documentElement.getAttribute('data-theme'), 'light', 'fallback setTheme updates data-theme');
    assert.equal(envNoUtils.localStorage.getItem('arribo_theme'), 'light', 'fallback setTheme writes arribo_theme');
    assert.equal(envNoUtils.localStorage.getItem('bad_amb_theme'), 'light', 'fallback setTheme writes bad_amb_theme');

    envNoUtils.localStorage.clear();
    appNoUtils.setTheme('dark', false);
    assert.equal(envNoUtils.document.documentElement.getAttribute('data-theme'), 'dark', 'setTheme(theme, false) still updates data-theme');
    assert.equal(envNoUtils.localStorage.getItem('arribo_theme'), null, 'setTheme(theme, false) skips localStorage');
  }

  ok('TransitApp theme lifecycle covers getInitialTheme precedence, OS listener, toggleTheme, and dual-map propagation');
}

// ============================================================================
// 4. TransitMap.prototype.setTheme & NetworkMap.prototype.setTheme
// ============================================================================
function testMapAndNetworkMapSetTheme() {
  // 4a. TransitMap.prototype.setTheme updates tile layer on change and no-ops on same theme.
  {
    const env = createVmHarness({ loadApp: false });
    const tm = new env.sandbox.TransitMap('map-container');
    const initialTileCount = env.tileLayerCalls.length;
    const firstLayer = tm.tileLayer;
    assert.ok(firstLayer.url.includes('/dark_all/'), 'initial TransitMap tile layer uses dark tiles');

    // No-op when theme is unchanged.
    tm.setTheme('dark');
    assert.equal(env.tileLayerCalls.length, initialTileCount, 'TransitMap.setTheme no-ops when theme is unchanged');

    // Switching to light removes old tile layer and adds voyager light tiles.
    tm.setTheme('light');
    assert.equal(tm.currentTheme, 'light', 'TransitMap.setTheme updates currentTheme');
    assert.equal(env.tileLayerCalls.length, initialTileCount + 1, 'TransitMap.setTheme creates a new tile layer');
    assert.equal(env.removedTileLayers.includes(firstLayer), true, 'TransitMap.setTheme removes previous tile layer');
    assert.ok(tm.tileLayer.url.includes('/voyager/'), 'light theme switches to CARTO voyager tiles');
  }

  // 4b. NetworkMap.prototype.setTheme invalidates _themeTokens, restyles all 3 marker maps, and redraws both canvases.
  {
    const env = createVmHarness({ loadApp: false });
    const nm = new env.sandbox.NetworkMap('network-map-container');
    const initialTileCount = env.tileLayerCalls.length;

    // Prime _themeTokens in dark mode.
    const darkTokens = nm.themeTokens();
    assert.equal(darkTokens.ring, THEME_TOKENS.dark['--bg-surface'], 'initial themeTokens reads dark ring');

    // Populate busMarkersMap (live, ghost, estimated).
    const liveBusMarker = env.sandbox.L.circleMarker([41.54, 2.44], {});
    const ghostBusMarker = env.sandbox.L.circleMarker([41.541, 2.441], {});
    const estBusMarker = env.sandbox.L.circleMarker([41.542, 2.442], {});
    nm.busMarkersMap.set('L1|101', { marker: liveBusMarker, isGhost: false, isEst: false, ring: darkTokens.ring });
    nm.busMarkersMap.set('L1|102', { marker: ghostBusMarker, isGhost: true, isEst: false, ring: darkTokens.ring });
    nm.busMarkersMap.set('L1|103', { marker: estBusMarker, isGhost: false, isEst: true, ring: darkTokens.ring });

    // Populate movMarkers (live GPS vs estimated).
    const liveMovMarker = env.sandbox.L.circleMarker([41.55, 2.45], {});
    const estMovMarker = env.sandbox.L.circleMarker([41.551, 2.451], {});
    nm.movMarkers.set('mov-live', { marker: liveMovMarker, isLiveGps: true, ring: darkTokens.ring });
    nm.movMarkers.set('mov-est', { marker: estMovMarker, isLiveGps: false, ring: darkTokens.ring });

    // Populate trainMarkers (live, estimated, stale, missing lineColor fallback).
    const liveTrainMarker = env.sandbox.L.circleMarker([41.53, 2.43], {});
    const estTrainMarker = env.sandbox.L.circleMarker([41.531, 2.431], {});
    const staleTrainMarker = env.sandbox.L.circleMarker([41.532, 2.432], {});
    const noColorTrainMarker = env.sandbox.L.circleMarker([41.533, 2.433], {});
    nm.trainMarkers.set('t-live', { marker: liveTrainMarker, stale: false, lineColor: '#3b82f6', data: { isEstimated: false }, ring: darkTokens.ring });
    nm.trainMarkers.set('t-est', { marker: estTrainMarker, stale: false, lineColor: '#ef4444', data: { isEstimated: true }, ring: darkTokens.ring });
    nm.trainMarkers.set('t-stale', { marker: staleTrainMarker, stale: true, lineColor: '#10b981', data: { isEstimated: false }, ring: darkTokens.ring });
    nm.trainMarkers.set('t-nocolor', { marker: noColorTrainMarker, stale: false, lineColor: '', data: { isEstimated: false }, ring: darkTokens.ring });

    // Switch DOM data-theme to light and invoke NetworkMap.prototype.setTheme directly.
    env.document.documentElement.setAttribute('data-theme', 'light');
    env.resetComputedStyleCalls();
    const vehRedrawBefore = nm.vehicleCanvas.redrawCalls;
    const busRedrawBefore = nm.busCanvas.redrawCalls;

    nm.setTheme('light');

    const lightRing = THEME_TOKENS.light['--bg-surface'];
    const lightLive = THEME_TOKENS.light['--accent-live'];
    const lightEst = THEME_TOKENS.light['--accent-warning'];
    const lightNeutral = THEME_TOKENS.light['--text-muted'];

    assert.equal(env.tileLayerCalls.length, initialTileCount + 1, 'NetworkMap.setTheme updates tile layer via super.setTheme');
    assert.ok(nm.tileLayer.url.includes('/voyager/'), 'NetworkMap tile layer switches to light URL');
    assert.equal(env.getComputedStyleCalls(), 1, 'NetworkMap.setTheme invalidates _themeTokens and re-reads computed styles');
    assert.equal(nm._themeTokens.ring, lightRing, '_themeTokens cache now holds light ring');

    // Verify busMarkersMap restyling & entry.ring updates.
    assert.equal(liveBusMarker.options.color, lightRing, 'live bus color updated to light ring');
    assert.equal(liveBusMarker.options._ringColor, lightRing, 'live bus _ringColor updated');
    assert.equal(liveBusMarker.options._dotColor, lightLive, 'live bus _dotColor uses light liveDot');
    assert.equal(nm.busMarkersMap.get('L1|101').ring, lightRing, 'live bus entry.ring updated');

    assert.equal(ghostBusMarker.options._ringColor, lightRing, 'ghost bus _ringColor updated');
    assert.equal(ghostBusMarker.options._dotColor, lightEst, 'ghost bus _dotColor uses light estDot');
    assert.equal(nm.busMarkersMap.get('L1|102').ring, lightRing, 'ghost bus entry.ring updated');

    assert.equal(estBusMarker.options._ringColor, lightRing, 'estimated bus _ringColor updated');
    assert.equal(estBusMarker.options._dotColor, lightEst, 'estimated bus _dotColor uses light estDot');
    assert.equal(nm.busMarkersMap.get('L1|103').ring, lightRing, 'estimated bus entry.ring updated');

    // Verify movMarkers restyling & entry.ring updates.
    assert.equal(liveMovMarker.options.color, lightRing, 'live Moventis color updated');
    assert.equal(liveMovMarker.options._ringColor, lightRing, 'live Moventis _ringColor updated');
    assert.equal(liveMovMarker.options._dotColor, lightLive, 'live Moventis _dotColor uses light liveDot');
    assert.equal(nm.movMarkers.get('mov-live').ring, lightRing, 'live Moventis entry.ring updated');

    assert.equal(estMovMarker.options._ringColor, lightRing, 'estimated Moventis _ringColor updated');
    assert.equal(estMovMarker.options._dotColor, lightEst, 'estimated Moventis _dotColor uses light estDot');
    assert.equal(nm.movMarkers.get('mov-est').ring, lightRing, 'estimated Moventis entry.ring updated');

    // Verify trainMarkers restyling (live, estimated, stale, no-color fallback) & entry.ring updates.
    assert.equal(liveTrainMarker.options.color, lightRing, 'live train color uses light ring');
    assert.equal(liveTrainMarker.options.fillColor, '#3b82f6', 'live train preserves lineColor fill');
    assert.equal(liveTrainMarker.options._ringColor, lightRing, 'live train _ringColor updated');
    assert.equal(liveTrainMarker.options._dotColor, lightLive, 'live train _dotColor uses light liveDot');
    assert.equal(nm.trainMarkers.get('t-live').ring, lightRing, 'live train entry.ring updated');

    assert.equal(estTrainMarker.options.color, lightRing, 'estimated train color uses light ring');
    assert.equal(estTrainMarker.options.fillColor, '#ef4444', 'estimated train preserves lineColor fill');
    assert.equal(estTrainMarker.options._dotColor, lightEst, 'estimated train _dotColor uses light estDot');
    assert.equal(nm.trainMarkers.get('t-est').ring, lightRing, 'estimated train entry.ring updated');

    assert.equal(staleTrainMarker.options.color, lightNeutral, 'stale train color uses neutral token');
    assert.equal(staleTrainMarker.options.fillColor, lightRing, 'stale train fillColor uses ring token');
    assert.equal(staleTrainMarker.options._ringColor, lightRing, 'stale train _ringColor updated');
    assert.equal(staleTrainMarker.options._dotColor, lightNeutral, 'stale train _dotColor uses neutral token');
    assert.equal(nm.trainMarkers.get('t-stale').ring, lightRing, 'stale train entry.ring updated');

    assert.equal(noColorTrainMarker.options.fillColor, lightNeutral, 'train without lineColor falls back to neutral');

    // Verify both canvases redrew.
    assert.equal(nm.vehicleCanvas.redrawCalls, vehRedrawBefore + 1, 'vehicleCanvas._redraw() called when _ctx exists');
    assert.equal(nm.busCanvas.redrawCalls, busRedrawBefore + 1, 'busCanvas._redraw() called when _ctx exists');

    // Verify canvases skip _redraw when _ctx is falsy.
    nm.vehicleCanvas._ctx = null;
    nm.busCanvas._ctx = null;
    env.document.documentElement.setAttribute('data-theme', 'dark');
    nm.setTheme('dark');
    assert.equal(nm.vehicleCanvas.redrawCalls, vehRedrawBefore + 1, 'vehicleCanvas._redraw() skipped when _ctx is null');
    assert.equal(nm.busCanvas.redrawCalls, busRedrawBefore + 1, 'busCanvas._redraw() skipped when _ctx is null');

    // Safe early return when this.map is null.
    nm.map = null;
    nm._themeTokens = { key: 'stale', ring: '#000' };
    const prevStyleCount = liveBusMarker.styleCalls.length;
    assert.doesNotThrow(() => nm.setTheme('light'), 'NetworkMap.setTheme returns safely when this.map is null');
    assert.equal(nm._themeTokens, null, 'NetworkMap.setTheme still invalidates _themeTokens when this.map is null');
    assert.equal(liveBusMarker.styleCalls.length, prevStyleCount, 'NetworkMap.setTheme does not touch markers when this.map is null');
  }

  ok('TransitMap.setTheme and NetworkMap.setTheme update tiles, invalidate tokens, restyle all vehicle types, redraw canvases, and guard null map');
}

// ============================================================================
// 5. Mataró bus marker styling in redrawLineBuses
// ============================================================================
function testRedrawLineBusesStyling() {
  const env = createVmHarness({ loadApp: false });
  const nm = new env.sandbox.NetworkMap('network-map-container');
  nm.lineGeometries.set('L1', {
    color: '#e11d48',
    name: 'Línia 1',
    primary: [[41.535, 2.435], [41.545, 2.445]],
    secondary: [[41.545, 2.445], [41.535, 2.435]],
  });

  // Initial creation: one live bus and one ghost bus.
  nm.busesByLine.set('L1', [
    { vehicleId: '2601', lineId: '1', lat: 41.538, lon: 2.438, direction: 0, isGhostVehicle: false, isEstimated: false },
    { vehicleId: '2602', lineId: '1', lat: 41.540, lon: 2.440, direction: 0, isGhostVehicle: true, isEstimated: false },
  ]);
  nm.redrawLineBuses('L1');

  const liveEntry = nm.busMarkersMap.get('L1|2601');
  const ghostEntry = nm.busMarkersMap.get('L1|2602');
  assert.ok(liveEntry && ghostEntry, 'both live and ghost Mataró bus markers are created');

  const darkRing = THEME_TOKENS.dark['--bg-surface'];
  const darkLive = THEME_TOKENS.dark['--accent-live'];
  const darkEst = THEME_TOKENS.dark['--accent-warning'];

  assert.equal(liveEntry.marker.options.fillOpacity, 0.96, 'initial live bus uses fillOpacity 0.96');
  assert.equal(liveEntry.marker.options.dashArray, null, 'initial live bus sets dashArray: null');
  assert.equal(liveEntry.marker.options._stale, false, 'initial live bus sets _stale: false');
  assert.equal(liveEntry.marker.options.color, darkRing, 'initial live bus uses dark ring color');
  assert.equal(liveEntry.marker.options._dotColor, darkLive, 'initial live bus uses liveDot');
  assert.equal(liveEntry.ring, darkRing, 'initial live entry stores ring');

  assert.equal(ghostEntry.marker.options.fillOpacity, 0.82, 'initial ghost bus uses fillOpacity 0.82');
  assert.equal(ghostEntry.marker.options.dashArray, null, 'initial ghost bus sets dashArray: null');
  assert.equal(ghostEntry.marker.options._stale, false, 'initial ghost bus sets _stale: false');
  assert.equal(ghostEntry.marker.options._dotColor, darkEst, 'initial ghost bus uses estDot');
  assert.equal(ghostEntry.ring, darkRing, 'initial ghost entry stores ring');

  // Re-running with identical state does NOT call setStyle redundantly.
  const liveCallsBeforeNoop = liveEntry.marker.styleCalls.length;
  nm.redrawLineBuses('L1');
  assert.equal(liveEntry.marker.styleCalls.length, liveCallsBeforeNoop, 'unchanged bus state skips redundant setStyle');

  // Transition live -> ghost and ghost -> live updates fillOpacity, dashArray, _stale, and _dotColor.
  nm.busesByLine.set('L1', [
    { vehicleId: '2601', lineId: '1', lat: 41.539, lon: 2.439, direction: 0, isGhostVehicle: true, isEstimated: false },
    { vehicleId: '2602', lineId: '1', lat: 41.541, lon: 2.441, direction: 0, isGhostVehicle: false, isEstimated: false },
  ]);
  nm.redrawLineBuses('L1');

  assert.equal(liveEntry.marker.options.fillOpacity, 0.82, 'live -> ghost updates fillOpacity to 0.82');
  assert.equal(liveEntry.marker.options.dashArray, null, 'live -> ghost keeps dashArray: null');
  assert.equal(liveEntry.marker.options._stale, false, 'live -> ghost keeps _stale: false');
  assert.equal(liveEntry.marker.options._dotColor, darkEst, 'live -> ghost switches _dotColor to estDot');
  assert.equal(liveEntry.isGhost, true, 'liveEntry.isGhost updated to true');

  assert.equal(ghostEntry.marker.options.fillOpacity, 0.96, 'ghost -> live updates fillOpacity to 0.96');
  assert.equal(ghostEntry.marker.options.dashArray, null, 'ghost -> live keeps dashArray: null');
  assert.equal(ghostEntry.marker.options._stale, false, 'ghost -> live keeps _stale: false');
  assert.equal(ghostEntry.marker.options._dotColor, darkLive, 'ghost -> live switches _dotColor to liveDot');
  assert.equal(ghostEntry.isGhost, false, 'ghostEntry.isGhost updated to false');

  // Changing theme tokens so existing.ring !== ring restyles existing markers even when ghost/est/pinBg are unchanged.
  env.document.documentElement.setAttribute('data-theme', 'light');
  const styleCountBeforeRingChange = ghostEntry.marker.styleCalls.length;
  nm.redrawLineBuses('L1');

  const lightRing = THEME_TOKENS.light['--bg-surface'];
  const lightLive = THEME_TOKENS.light['--accent-live'];
  assert.equal(ghostEntry.marker.styleCalls.length, styleCountBeforeRingChange + 1, 'existing.ring !== ring triggers setStyle');
  assert.equal(ghostEntry.marker.options.color, lightRing, 'ring change updates marker color');
  assert.equal(ghostEntry.marker.options._ringColor, lightRing, 'ring change updates marker _ringColor');
  assert.equal(ghostEntry.marker.options._dotColor, lightLive, 'ring change updates marker _dotColor');
  assert.equal(ghostEntry.marker.options.fillOpacity, 0.96, 'ring change preserves live fillOpacity 0.96');
  assert.equal(ghostEntry.marker.options.dashArray, null, 'ring change keeps dashArray: null');
  assert.equal(ghostEntry.marker.options._stale, false, 'ring change keeps _stale: false');
  assert.equal(ghostEntry.ring, lightRing, 'ring change updates existing.ring');

  ok('redrawLineBuses sets ghost/live fillOpacity (0.82/0.96), dashArray: null, _stale: false, and restyles on existing.ring !== ring');
}

// ============================================================================
// 6. Desktop legend CSS gating in public/css/base.css
// ============================================================================
function extractMediaBlocks(css, query) {
  const clean = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const needle = `@media ${query}`;
  const blocks = [];
  let idx = clean.indexOf(needle);
  while (idx >= 0) {
    const open = clean.indexOf('{', idx);
    if (open < 0) break;
    let depth = 0;
    for (let i = open; i < clean.length; i++) {
      if (clean[i] === '{') depth += 1;
      else if (clean[i] === '}') {
        depth -= 1;
        if (depth === 0) {
          blocks.push(clean.slice(idx, i + 1));
          break;
        }
      }
    }
    idx = clean.indexOf(needle, idx + needle.length);
  }
  return blocks;
}

function findRuleBody(scope, selector) {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const re = new RegExp(`(^|\\n)\\s*${escaped}\\s*\\{([^}]*)\\}`);
  const m = re.exec(scope);
  return m ? { index: m.index, body: m[2] } : null;
}

function stripMediaBlocks(css) {
  const clean = css.replace(/\/\*[\s\S]*?\*\//g, '');
  let out = '';
  let i = 0;
  while (i < clean.length) {
    const idx = clean.indexOf('@media ', i);
    if (idx < 0) {
      out += clean.slice(i);
      break;
    }
    out += clean.slice(i, idx);
    const open = clean.indexOf('{', idx);
    if (open < 0) break;
    let depth = 0;
    let end = open;
    for (let j = open; j < clean.length; j++) {
      if (clean[j] === '{') depth += 1;
      else if (clean[j] === '}') {
        depth -= 1;
        if (depth === 0) {
          end = j + 1;
          break;
        }
      }
    }
    i = end;
  }
  return out;
}

function testDesktopLegendCssGating() {
  const baseCss = (fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css')).replace(/\r\n/g, '\n');
  const unscopedCss = stripMediaBlocks(baseCss);
  const blocks = extractMediaBlocks(baseCss, '(min-width: 960px)');
  assert.ok(blocks.length > 0, 'public/css/index.css contains @media (min-width: 960px) block(s)');
  const desktopCss = blocks.join('\n');

  const hiddenRule = findRuleBody(unscopedCss, 'body.is-landing-view .network-map-legend');
  assert.ok(hiddenRule, 'missing shared body.is-landing-view .network-map-legend rule in unscoped CSS');
  assert.match(hiddenRule.body, /\bopacity\s*:\s*0\s*;/, 'landing hides .network-map-legend with opacity: 0');
  assert.match(hiddenRule.body, /\btransform\s*:\s*translateY\(\s*10px\s*\)\s*;/, 'landing shifts .network-map-legend with transform: translateY(10px)');

  const desktopLegendRule = findRuleBody(desktopCss, 'body.is-landing-view .network-map-legend');
  assert.ok(desktopLegendRule, 'missing desktop body.is-landing-view .network-map-legend override inside @media (min-width: 960px)');
  assert.match(desktopLegendRule.body, /\bleft\s*:\s*16px\s*;/, 'desktop positions .network-map-legend at left: 16px');
  assert.match(desktopLegendRule.body, /\bbottom\s*:\s*16px\s*;/, 'desktop positions .network-map-legend at bottom: 16px');

  const exploreRule = findRuleBody(unscopedCss, 'body.is-landing-view.is-map-explore .network-map-legend');
  assert.ok(exploreRule, 'missing shared body.is-landing-view.is-map-explore .network-map-legend rule in unscoped CSS');
  assert.match(exploreRule.body, /\bopacity\s*:\s*1\s*;/, 'Explore Map reveals .network-map-legend with opacity: 1');
  assert.match(exploreRule.body, /\btransform\s*:\s*translateY\(\s*0(?:px)?\s*\)\s*;/, 'Explore Map resets transform: translateY(0)');
  assert.ok(exploreRule.index > hiddenRule.index, 'Explore Map reveal rule appears after hidden landing rule');

  ok('landing shared CSS hides legend on landing and reveals it in Explore Map mode with desktop @media (min-width: 960px) positioning');
}

(async () => {
  console.log('🧪 Testing landing map, Explore Map, theme lifecycle, and desktop legend CSS...');
  const start = Date.now();
  testLandingAndActiveLineTransitions();
  await testSetupNetworkMapFullscreenDesktopAndMobile();
  testTransitAppThemeLifecycle();
  testMapAndNetworkMapSetTheme();
  testRedrawLineBusesStyling();
  testDesktopLegendCssGating();
  console.log(`✅ All landing, explore map, and theme lifecycle tests passed (${Date.now() - start} ms)`);
})().catch((err) => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
