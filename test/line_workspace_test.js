/**
 * test/line_workspace_test.js
 *
 * Unit tests for active-line workspace behavior:
 *  1. Mobile-to-desktop resize cleanup (window resize, matchMedia change, syncLineBannerOffset)
 *  2. Mobile sheet tablist / tabpanel ARIA wiring (static HTML + dynamic mobile/desktop toggle)
 *  3. Mobile sheet drag handle separator initial ARIA range values, keyboard/drag updates,
 *     dblclick reset resync, viewport resize resync, and arribo:lang relabeling
 *  4. Active-line live vehicle modal: marker click and openBusPopup bypass Leaflet popup/autoPan,
 *     live telemetry ticks and arribo:lang refresh #vehicle-modal-body in place while preserving
 *     ghost/source disclosure state and focus, and missing vehicles close the modal cleanly.
 */
'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...cls) { for (const c of cls) set.add(c); },
    remove(...cls) { for (const c of cls) set.delete(c); },
    toggle(c, force) {
      if (force === undefined) {
        if (set.has(c)) { set.delete(c); return false; }
        set.add(c); return true;
      }
      if (force) set.add(c); else set.delete(c);
      return Boolean(force);
    },
    contains(c) { return set.has(c); },
    toArray() { return [...set]; }
  };
}

function createStyleStore() {
  const props = new Map();
  return {
    _props: props,
    setProperty(k, v) { props.set(k, String(v)); },
    getPropertyValue(k) { return props.get(k) || ''; },
    removeProperty(k) { props.delete(k); }
  };
}

function createMockElement(tag = 'div', { id = '', classes = [], attrs = {}, rect = null, marginTop = '200px' } = {}) {
  const attrMap = new Map(Object.entries(attrs).map(([k, v]) => [k, String(v)]));
  const listeners = new Map();
  const children = [];
  const el = {
    tagName: tag.toUpperCase(),
    id,
    className: classes.join(' '),
    classList: createClassList(classes),
    dataset: {},
    style: createStyleStore(),
    hidden: false,
    inert: false,
    textContent: '',
    _innerHTML: '',
    _marginTop: marginTop,
    _rect: rect || { top: 0, bottom: 56, height: 56, width: 390 },
    children,
    set innerHTML(val) {
      this._innerHTML = String(val || '');
      this._onInnerHTML?.(this._innerHTML);
    },
    get innerHTML() {
      return this._innerHTML;
    },
    setAttribute(k, v) { attrMap.set(String(k), String(v)); },
    getAttribute(k) { return attrMap.has(String(k)) ? attrMap.get(String(k)) : null; },
    removeAttribute(k) { attrMap.delete(String(k)); },
    hasAttribute(k) { return attrMap.has(String(k)); },
    getBoundingClientRect() { return this._rect; },
    appendChild(child) {
      children.push(child);
      child.parentNode = this;
      return child;
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(type, ev = {}) {
      const event = { type, target: this, preventDefault() { this.defaultPrevented = true; }, ...ev };
      for (const fn of listeners.get(type) || []) fn(event);
      return event;
    },
    querySelector(sel) {
      if (this._querySelector) return this._querySelector(sel);
      if (sel.startsWith('.')) {
        const cls = sel.slice(1);
        return children.find((c) => c.className.split(/\s+/).includes(cls) || c.classList.contains(cls)) || null;
      }
      return null;
    },
    querySelectorAll(sel) {
      if (this._querySelectorAll) return this._querySelectorAll(sel);
      return [];
    },
    contains(other) {
      if (other === this) return true;
      return children.some((c) => c === other || c.contains?.(other));
    },
    focus() {
      this._focused = true;
      if (this._ownerDoc) this._ownerDoc.activeElement = this;
    },
    setPointerCapture() {},
    releasePointerCapture() {}
  };
  return el;
}

function createWorkspaceEnv({ viewportWidth = 390, viewportHeight = 800, lang = 'ca' } = {}) {
  let width = viewportWidth;
  let height = viewportHeight;
  let currentLang = lang;
  const translations = {
    ca: { 'line.resizeAria': 'Alçada del mapa', 'map.wide': 'Ample', 'map.showPanel': 'Panell', 'schedule.show': 'Mostrar', 'schedule.hide': 'Ocultar', 'map.popup.speedLabel': 'Velocitat' },
    en: { 'line.resizeAria': 'Map height', 'map.wide': 'Wide', 'map.showPanel': 'Panel', 'schedule.show': 'Show', 'schedule.hide': 'Hide', 'map.popup.speedLabel': 'Speed' }
  };

  const windowListeners = new Map();
  const docListeners = new Map();
  const mqListeners = new Map();
  const elementsById = new Map();

  const registerEl = (el) => {
    el._ownerDoc = documentObj;
    if (el.id) elementsById.set(el.id, el);
    return el;
  };

  const documentObj = {
    activeElement: null,
    documentElement: { getAttribute: () => 'dark' },
    body: null,
    getElementById(id) { return elementsById.get(id) || null; },
    querySelector(sel) {
      if (sel === '.app-header') return headerEl;
      if (sel === '#view-active-line .direction-bar') return dirBarEl;
      if (sel === '#view-active-line .target-card') return targetCardEl;
      if (sel === '#view-active-line .line-workspace-panel') return panelEl;
      return null;
    },
    querySelectorAll(sel) {
      if (sel === '#mobile-sheet-tabs .mobile-sheet-tab') return [tabDep, tabSched, tabStops];
      return [];
    },
    createElement(tag) {
      const el = createMockElement(tag);
      el._ownerDoc = documentObj;
      el._onInnerHTML = (html) => {
        if (html.includes('id="vehicle-modal-close-btn"')) {
          const closeBtn = registerEl(createMockElement('button', { id: 'vehicle-modal-close-btn', classes: ['modal-close-btn'] }));
          const bodyEl = registerEl(createMockElement('div', { id: 'vehicle-modal-body', classes: ['vehicle-modal-body'] }));
          // Parse simple popup disclosure elements inside #vehicle-modal-body on innerHTML writes
          bodyEl._onInnerHTML = (inner) => {
            bodyEl._parsedNodes = {};
            if (inner.includes('data-toggle-ghost-notice')) {
              const ghostOpen = /class="map-popup-ghost-notice[^"]*is-open/.test(inner);
              const btn = createMockElement('button', { attrs: { 'aria-expanded': ghostOpen ? 'true' : 'false' } });
              btn._ownerDoc = documentObj;
              const notice = createMockElement('div', { classes: ghostOpen ? ['map-popup-ghost-notice', 'is-open'] : ['map-popup-ghost-notice'] });
              bodyEl._parsedNodes['[data-toggle-ghost-notice]'] = btn;
              bodyEl._parsedNodes['.map-popup-ghost-notice'] = notice;
            }
            if (inner.includes('data-toggle-source-notice')) {
              const srcOpen = /class="map-popup-source-notice[^"]*is-open/.test(inner);
              const btn = createMockElement('button', { attrs: { 'aria-expanded': srcOpen ? 'true' : 'false' } });
              btn._ownerDoc = documentObj;
              const notice = createMockElement('div', { classes: srcOpen ? ['map-popup-source-notice', 'is-open'] : ['map-popup-source-notice'] });
              bodyEl._parsedNodes['[data-toggle-source-notice]'] = btn;
              bodyEl._parsedNodes['.map-popup-source-notice'] = notice;
            }
            if (inner.includes('data-share-vehicle')) {
              const shareBtn = createMockElement('button');
              shareBtn._ownerDoc = documentObj;
              bodyEl._parsedNodes['[data-share-vehicle]'] = shareBtn;
            }
          };
          bodyEl._querySelector = (sel) => bodyEl._parsedNodes?.[sel] || null;
          el.appendChild(closeBtn);
          el.appendChild(bodyEl);
        }
      };
      return el;
    },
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
    dispatchEvent(type, ev = {}) {
      for (const fn of docListeners.get(type) || []) fn({ type, ...ev });
    }
  };

  documentObj.body = registerEl(createMockElement('body'));
  const origAppend = documentObj.body.appendChild.bind(documentObj.body);
  documentObj.body.appendChild = (child) => {
    if (child.id) elementsById.set(child.id, child);
    return origAppend(child);
  };

  const headerEl = createMockElement('header', { classes: ['app-header'], rect: { top: 0, bottom: 60, height: 60 } });
  const dirBarEl = createMockElement('div', { classes: ['direction-bar'], rect: { top: 60, bottom: 130, height: 70 } });
  const targetCardEl = createMockElement('div', { classes: ['target-card'], marginTop: '210px' });
  const panelEl = createMockElement('div', { classes: ['line-workspace-panel'], rect: { width: 410, height: 600 } });

  const tabDep = registerEl(createMockElement('button', { id: 'mobile-tab-departures', classes: ['mobile-sheet-tab', 'active'], attrs: { role: 'tab', 'aria-controls': 'departures-card' } }));
  tabDep.dataset.sheetTab = 'departures';
  const tabSched = registerEl(createMockElement('button', { id: 'mobile-tab-schedule', classes: ['mobile-sheet-tab'], attrs: { role: 'tab', 'aria-controls': 'line-schedule-card' } }));
  tabSched.dataset.sheetTab = 'schedule';
  const tabStops = registerEl(createMockElement('button', { id: 'mobile-tab-stops', classes: ['mobile-sheet-tab'], attrs: { role: 'tab', 'aria-controls': 'stops-browser-card' } }));
  tabStops.dataset.sheetTab = 'stops';

  const tabsWrap = registerEl(createMockElement('div', { id: 'mobile-sheet-tabs' }));
  tabsWrap._querySelectorAll = () => [tabDep, tabSched, tabStops];
  const depCard = registerEl(createMockElement('div', { id: 'departures-card', classes: ['departures-card'] }));
  const schedCard = registerEl(createMockElement('section', { id: 'line-schedule-card', classes: ['line-schedule-card'] }));
  const stopsCard = registerEl(createMockElement('div', { id: 'stops-browser-card', classes: ['stops-browser-card'] }));
  const mapContainer = registerEl(createMockElement('div', { id: 'map-container' }));
  const mapResizeBar = registerEl(createMockElement('div', { id: 'map-resize-bar', attrs: { 'aria-label': 'Alçada del mapa' } }));
  const modalCloseBtn = registerEl(createMockElement('button', { id: 'modal-close-btn', attrs: { 'aria-label': 'Tancar finestra' } }));

  const evalMq = (query) => {
    if (query === '(max-width: 1080px)') return width <= 1080;
    if (query === '(min-width: 1081px)') return width >= 1081;
    return false;
  };

  const windowObj = {
    get innerWidth() { return width; },
    get innerHeight() { return height; },
    matchMedia(query) {
      return {
        get matches() { return evalMq(query); },
        addEventListener(type, fn) {
          if (type !== 'change') return;
          if (!mqListeners.has(query)) mqListeners.set(query, []);
          mqListeners.get(query).push(fn);
        }
      };
    },
    addEventListener(type, fn) {
      if (!windowListeners.has(type)) windowListeners.set(type, []);
      windowListeners.get(type).push(fn);
    },
    dispatchEvent(type, ev = {}) {
      for (const fn of windowListeners.get(type) || []) fn({ type, ...ev });
    },
    getComputedStyle(el) {
      return { marginTop: el?._marginTop || '200px' };
    },
    TransitUtils: {
      esc(v) {
        return String(v ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
      },
      t(key, vars) {
        let s = translations[currentLang]?.[key] || key;
        if (vars && typeof vars === 'object') {
          for (const [k, v] of Object.entries(vars)) s = s.replaceAll(`{${k}}`, String(v));
        }
        return s;
      },
      bindMapPopupHandlers() {},
      getTileLayerUrl: () => 'https://tiles.example/{z}/{x}/{y}.png',
      prefersReducedMotion: () => true,
      contrastInk: () => '#ffffff',
      parseCoordPair: (lat, lon) => ({ lat: Number(lat), lon: Number(lon) }),
      serviceArea: () => ({ center: [41.54, 2.44], zoom: 13 })
    }
  };
  windowObj.ArriboI18n = {
    get lang() { return currentLang; },
    t(key, vars) { return windowObj.TransitUtils.t(key, vars); }
  };
  windowObj.window = windowObj;

  function TransitApp() {
    this.mapController = {
      invalidateSize() { this.invalidateCount = (this.invalidateCount || 0) + 1; },
      fitRouteBounds() {}
    };
  }

  const sandbox = {
    window: windowObj,
    document: documentObj,
    navigator: {},
    console,
    Date,
    Math,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Map,
    Set,
    WeakMap,
    WeakSet,
    RegExp,
    Error,
    parseFloat,
    parseInt,
    isFinite,
    isNaN,
    getComputedStyle: windowObj.getComputedStyle,
    TransitApp,
    performance: { now: () => Date.now() },
    setTimeout,
    clearTimeout
  };
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(fl.read('public/js/screens/main/line-desktop.js'), sandbox, { filename: 'public/js/screens/main/line-desktop.js' });
  vm.runInContext(fl.read('public/js/screens/main/line-mobile.js'), sandbox, { filename: 'public/js/screens/main/line-mobile.js' });

  const app = new sandbox.TransitApp();
  windowObj.transitApp = app;

  const setViewport = (w, h = height) => {
    const prevDesktop = width >= 1081;
    width = w;
    height = h;
    const nextDesktop = width >= 1081;
    if (prevDesktop !== nextDesktop) {
      for (const fn of mqListeners.get('(min-width: 1081px)') || []) fn({ matches: nextDesktop });
    }
    windowObj.dispatchEvent('resize');
  };

  const setLang = (nextLang) => {
    currentLang = nextLang;
    mapResizeBar.setAttribute('aria-label', translations[nextLang]['line.resizeAria']);
    modalCloseBtn.setAttribute('aria-label', nextLang === 'en' ? 'Close window' : 'Tancar finestra');
    documentObj.dispatchEvent('arribo:lang', { detail: { lang: nextLang } });
  };

  return {
    sandbox,
    windowObj,
    documentObj,
    app,
    els: { targetCardEl, depCard, schedCard, stopsCard, mapContainer, mapResizeBar, modalCloseBtn },
    setViewport,
    setLang
  };
}

function createMapWithVehiclesEnv() {
  const env = createWorkspaceEnv({ viewportWidth: 1280, viewportHeight: 800, lang: 'ca' });
  const { sandbox, windowObj, app } = env;

  const createdMarkers = [];
  let mapAutoPanCount = 0;

  const L = {
    tileLayer: () => ({ addTo() { return this; } }),
    layerGroup: () => ({ addTo() { return this; }, clearLayers() {} }),
    divIcon: (opts) => ({ ...opts }),
    latLng: (lat, lng) => ({ lat, lng }),
    marker: (latLng, options = {}) => {
      const listeners = new Map();
      const rootEl = createMockElement('div');
      let boundPopupFn = null;
      let popupOpen = false;
      const marker = {
        _latLng: Array.isArray(latLng) ? { lat: latLng[0], lng: latLng[1] } : latLng,
        options: { ...options },
        _el: rootEl,
        _bindPopupCalls: 0,
        _openPopupCalls: 0,
        _closePopupCalls: 0,
        addTo() { return this; },
        getElement() { return this._el; },
        getLatLng() { return this._latLng; },
        setLatLng(ll) { this._latLng = Array.isArray(ll) ? { lat: ll[0], lng: ll[1] } : ll; return this; },
        setZIndexOffset(z) { this.options.zIndexOffset = z; return this; },
        bindPopup(fn, opts) {
          this._bindPopupCalls++;
          boundPopupFn = fn;
          this._popupOpts = opts;
          return this;
        },
        openPopup() {
          this._openPopupCalls++;
          popupOpen = true;
          if (this._popupOpts?.autoPan) mapAutoPanCount++;
          for (const fn of listeners.get('popupopen') || []) fn();
          return this;
        },
        closePopup() {
          this._closePopupCalls++;
          popupOpen = false;
          return this;
        },
        isPopupOpen() { return popupOpen; },
        getPopup() { return boundPopupFn ? { getElement: () => null } : null; },
        setPopupContent(html) { this._lastPopupHtml = html; return this; },
        on(type, fn) {
          if (!listeners.has(type)) listeners.set(type, []);
          listeners.get(type).push(fn);
          return this;
        },
        fire(type) {
          for (const fn of listeners.get(type) || []) fn();
          if (type === 'click' && boundPopupFn) this.openPopup();
        }
      };
      createdMarkers.push(marker);
      return marker;
    },
    map: () => ({
      on() { return this; },
      setView() { return this; },
      removeLayer() {},
      invalidateSize() {},
      getZoom: () => 14,
      getContainer: () => null
    })
  };

  sandbox.L = L;
  windowObj.L = L;

  // Load shared a11y + map modules via frontendLoader
  vm.runInContext(fl.read('public/js/shared/a11y.js'), sandbox, { filename: 'public/js/shared/a11y.js' });
  vm.runInContext(fl.read('public/js/features/map/map-helpers.js'), sandbox, { filename: 'public/js/features/map/map-helpers.js' });
  vm.runInContext(fl.read('public/js/features/map/map-core.js'), sandbox, { filename: 'public/js/features/map/map-core.js' });
  vm.runInContext(fl.read('public/js/features/map/map-vehicles.js'), sandbox, { filename: 'public/js/features/map/map-vehicles.js' });

  const mapController = new windowObj.TransitMap('map-container');
  app.mapController = mapController;

  return {
    ...env,
    mapController,
    createdMarkers,
    getAutoPanCount: () => mapAutoPanCount
  };
}

console.log('🧪 Testing active-line workspace (resize cleanup, sheet ARIA, drag handle, live vehicle modal)...');

// ── 1. Static HTML: #mobile-sheet-tabs IDs and aria-controls ────────────
{
  const html = fl.read('public/index.html');
  assert.match(html, /id="mobile-tab-departures"[^>]*aria-controls="departures-card"/, 'departures tab has stable ID and targets departures-card');
  assert.match(html, /id="mobile-tab-schedule"[^>]*aria-controls="line-schedule-card"/, 'schedule tab has stable ID and targets line-schedule-card');
  assert.match(html, /id="mobile-tab-stops"[^>]*aria-controls="stops-browser-card"/, 'stops tab has stable ID and targets stops-browser-card');
  assert.match(html, /class="departures-card"\s+id="departures-card"/, '.departures-card has id="departures-card"');
  assert.match(html, /class="stops-browser-card"\s+id="stops-browser-card"/, '.stops-browser-card has id="stops-browser-card"');
  // No orphaned static role="tabpanel" on desktop initial HTML
  assert.doesNotMatch(html, /id="departures-card"[^>]*role="tabpanel"/, 'departures-card does not hardcode role="tabpanel" in static HTML');
  assert.doesNotMatch(html, /id="line-schedule-card"[^>]*role="tabpanel"/, 'line-schedule-card does not hardcode role="tabpanel" in static HTML');
  assert.doesNotMatch(html, /id="stops-browser-card"[^>]*role="tabpanel"/, 'stops-browser-card does not hardcode role="tabpanel" in static HTML');
  ok('public/index.html defines mobile sheet tab IDs, aria-controls targets, and card IDs without orphaned desktop tabpanels');
}

// ── 2. Mobile-to-desktop resize cleanup & dynamic tabpanel ARIA ─────────
{
  const { app, documentObj, els, setViewport } = createWorkspaceEnv({ viewportWidth: 390, viewportHeight: 800 });
  app.setupLineDesktopExplore(null, null, els.mapContainer);
  app.enterActiveLineDesktop();

  assert.equal(documentObj.body.classList.contains('is-mobile-line-view'), true, 'mobile line class added at 390px');
  assert.equal(documentObj.body.style.getPropertyValue('--mobile-header-h'), '60px', '--mobile-header-h set in mobile mode');
  assert.equal(documentObj.body.style.getPropertyValue('--mobile-map-ctrl-top'), '78px', '--mobile-map-ctrl-top set in mobile mode');
  documentObj.body.style.setProperty('--mobile-map-window', '240px');

  // Mobile mode applies role="tabpanel" and aria-labelledby to all three cards
  assert.equal(els.depCard.getAttribute('role'), 'tabpanel');
  assert.equal(els.depCard.getAttribute('aria-labelledby'), 'mobile-tab-departures');
  assert.equal(els.schedCard.getAttribute('role'), 'tabpanel');
  assert.equal(els.schedCard.getAttribute('aria-labelledby'), 'mobile-tab-schedule');
  assert.equal(els.stopsCard.getAttribute('role'), 'tabpanel');
  assert.equal(els.stopsCard.getAttribute('aria-labelledby'), 'mobile-tab-stops');

  // Resize from mobile (390px) to desktop (1280px)
  setViewport(1280, 900);

  assert.equal(documentObj.body.classList.contains('is-mobile-line-view'), false, 'is-mobile-line-view removed on desktop resize');
  assert.equal(documentObj.body.style.getPropertyValue('--mobile-header-h'), '', '--mobile-header-h removed on desktop resize');
  assert.equal(documentObj.body.style.getPropertyValue('--mobile-map-ctrl-top'), '', '--mobile-map-ctrl-top removed on desktop resize');
  assert.equal(documentObj.body.style.getPropertyValue('--mobile-map-window'), '', '--mobile-map-window removed on desktop resize');

  // Desktop mode removes orphaned tabpanel roles and aria-labelledby
  for (const [name, card] of [['departures-card', els.depCard], ['line-schedule-card', els.schedCard], ['stops-browser-card', els.stopsCard]]) {
    assert.equal(card.getAttribute('role'), null, `${name} omits role="tabpanel" on desktop`);
    assert.equal(card.getAttribute('aria-labelledby'), null, `${name} omits aria-labelledby on desktop`);
  }

  // Even if stale mobile state is re-injected on desktop, syncLineBannerOffset() cleans it up unconditionally
  documentObj.body.classList.add('is-mobile-line-view');
  documentObj.body.style.setProperty('--mobile-map-window', '180px');
  app.syncLineBannerOffset();
  assert.equal(documentObj.body.classList.contains('is-mobile-line-view'), false, 'syncLineBannerOffset removes stale is-mobile-line-view');
  assert.equal(documentObj.body.style.getPropertyValue('--mobile-map-window'), '', 'syncLineBannerOffset removes stale --mobile-map-window');

  ok('mobile-to-desktop resize and syncLineBannerOffset clean up body class, CSS vars, and tabpanel roles');
}

// ── 3. Mobile sheet drag handle separator ARIA init, dblclick, resize, lang ─
{
  const { app, documentObj, els, setViewport, setLang } = createWorkspaceEnv({ viewportWidth: 390, viewportHeight: 800, lang: 'ca' });
  app.enterActiveLineDesktop();

  const handle = els.targetCardEl.querySelector('.mobile-sheet-drag-handle');
  assert.ok(handle, 'setupMobileSheetDrag creates .mobile-sheet-drag-handle');
  assert.equal(handle.getAttribute('role'), 'separator');
  assert.equal(handle.getAttribute('aria-orientation'), 'horizontal');
  assert.equal(handle.getAttribute('aria-controls'), 'map-container');
  assert.equal(handle.getAttribute('aria-label'), 'Alçada del mapa');
  assert.equal(handle.getAttribute('aria-valuemin'), '56');
  assert.equal(handle.getAttribute('aria-valuemax'), '560'); // 800 - 130 - 110
  assert.equal(handle.getAttribute('aria-valuenow'), '210'); // from computed marginTop
  assert.equal(handle.getAttribute('aria-valuetext'), '210 px');

  // ArrowDown increases height by 32px
  handle.dispatchEvent('keydown', { key: 'ArrowDown' });
  assert.equal(documentObj.body.style.getPropertyValue('--mobile-map-window'), '242px');
  assert.equal(handle.getAttribute('aria-valuenow'), '242');
  assert.equal(handle.getAttribute('aria-valuetext'), '242 px');

  // dblclick resets --mobile-map-window and resyncs aria-valuenow/valuetext back to default (210)
  handle.dispatchEvent('dblclick');
  assert.equal(documentObj.body.style.getPropertyValue('--mobile-map-window'), '');
  assert.equal(handle.getAttribute('aria-valuenow'), '210');
  assert.equal(handle.getAttribute('aria-valuetext'), '210 px');

  // Viewport height resize recomputes aria-valuemax
  setViewport(390, 640);
  assert.equal(handle.getAttribute('aria-valuemax'), '400'); // 640 - 130 - 110

  // Language change updates separator aria-label
  setLang('en');
  assert.equal(handle.getAttribute('aria-label'), 'Map height');

  ok('mobile sheet drag handle exposes initial ARIA range values and resyncs on keydown, dblclick, resize, and arribo:lang');
}

// ── 4. Active-line live vehicle modal: bypass Leaflet popup, live refresh, disclosure/focus, lang, removal ─
{
  const { app, documentObj, mapController, createdMarkers, getAutoPanCount, setLang } = createMapWithVehiclesEnv();
  documentObj.body.classList.add('is-active-line-view');

  const bus1Tick1 = {
    vehicleId: 'BUS-101',
    vehicleRef: '101',
    lineId: 'L1',
    lineCode: 'L1',
    lat: 41.54,
    lon: 2.44,
    speedKmh: 24,
    totalProgress: 40,
    delayMins: 1,
    destination: 'Hospital',
    positionSource: 'siri'
  };
  const bus2Tick1 = {
    vehicleId: 'BUS-202',
    vehicleRef: '202',
    lineId: 'L1',
    lineCode: 'L1',
    lat: 41.55,
    lon: 2.45,
    speedKmh: 18,
    totalProgress: 60,
    delayMins: 0,
    destination: 'Centre',
    positionSource: 'siri'
  };

  mapController.updateBusMarkers([bus1Tick1, bus2Tick1], '#009485', '#38bdf8', null, null, 'L1');
  assert.equal(createdMarkers.length, 2, 'two markers created');
  assert.equal(createdMarkers[0]._bindPopupCalls, 0, 'active-line marker does not bind Leaflet popup');

  // Click marker 0 -> opens vehicle modal directly without calling openPopup / autoPan
  createdMarkers[0].fire('click');
  assert.equal(createdMarkers[0]._openPopupCalls, 0, 'marker click does not call marker.openPopup()');
  assert.equal(getAutoPanCount(), 0, 'marker click does not trigger Leaflet autoPan');
  const modal = documentObj.getElementById('vehicle-modal-backdrop');
  const modalBody = documentObj.getElementById('vehicle-modal-body');
  assert.ok(modal && modal.classList.contains('active'), 'vehicle modal opens on marker click');
  assert.match(modalBody.innerHTML, /24 km\/h/, 'modal renders initial speed');
  assert.match(modalBody.innerHTML, /40%/, 'modal renders initial progress');

  // Open source disclosure notice and focus its toggle button
  const srcNotice = modalBody.querySelector('.map-popup-source-notice');
  const srcToggle = modalBody.querySelector('[data-toggle-source-notice]');
  assert.ok(srcNotice && srcToggle, 'source notice and toggle exist in modal');
  srcNotice.classList.add('is-open');
  srcToggle.setAttribute('aria-expanded', 'true');
  srcToggle.focus();
  assert.equal(documentObj.activeElement, srcToggle);

  // Live telemetry tick updates BUS-101 and BUS-202
  const bus1Tick2 = { ...bus1Tick1, speedKmh: 37, totalProgress: 68, delayMins: 4 };
  const bus2Tick2 = { ...bus2Tick1, speedKmh: 55, totalProgress: 90 };
  mapController.updateBusMarkers([bus1Tick2, bus2Tick2], '#009485', '#38bdf8', null, null, 'L1');

  assert.match(modalBody.innerHTML, /37 km\/h/, 'live tick updates modal speed in place');
  assert.match(modalBody.innerHTML, /68%/, 'live tick updates modal progress in place');
  assert.doesNotMatch(modalBody.innerHTML, /55 km\/h/, 'other bus updates do not overwrite tracked bus modal');

  // Disclosure state and focus are preserved across live HTML update
  const nextSrcNotice = modalBody.querySelector('.map-popup-source-notice');
  const nextSrcToggle = modalBody.querySelector('[data-toggle-source-notice]');
  assert.equal(nextSrcNotice.classList.contains('is-open'), true, 'source notice remains open after live tick');
  assert.equal(nextSrcToggle.getAttribute('aria-expanded'), 'true', 'source toggle aria-expanded remains true');
  assert.equal(documentObj.activeElement, nextSrcToggle, 'focus stays on source toggle button after live tick');

  // Language change refreshes modal body via TransitMap.onLangChange
  assert.match(modalBody.innerHTML, /Velocitat/, 'modal renders Catalan speed label before language switch');
  setLang('en');
  assert.match(modalBody.innerHTML, /Speed/, 'modal refreshes localized content on arribo:lang');
  assert.equal(documentObj.getElementById('vehicle-modal-close-btn').getAttribute('aria-label'), 'Close window', 'close button aria-label updates on arribo:lang');
  assert.equal(modalBody.querySelector('.map-popup-source-notice').classList.contains('is-open'), true, 'disclosure stays open across arribo:lang');

  // openBusPopup also bypasses Leaflet openPopup in active-line view
  app.closeVehicleModal();
  assert.equal(modal.classList.contains('active'), false, 'closeVehicleModal closes backdrop');
  mapController.openBusPopup('BUS-202');
  assert.equal(createdMarkers[1]._openPopupCalls, 0, 'openBusPopup does not call marker.openPopup() in active-line view');
  assert.equal(getAutoPanCount(), 0, 'openBusPopup does not trigger Leaflet autoPan');
  assert.equal(modal.classList.contains('active'), true, 'openBusPopup opens vehicle modal directly');
  assert.match(modalBody.innerHTML, /55 km\/h/, 'openBusPopup renders selected bus');

  // Removing tracked vehicle from busMarkersMap closes modal cleanly
  mapController.updateBusMarkers([], '#009485', '#38bdf8', null, null, 'L1');
  assert.equal(modal.classList.contains('active'), false, 'modal closes cleanly when tracked vehicle leaves busMarkersMap');

  ok('active-line vehicle modal bypasses Leaflet popups/autoPan, refreshes live ticks and arribo:lang with disclosure/focus preservation, and closes on vehicle removal');
}

// ── 5. Ghost notice disclosure state and focus preservation ─────────────
{
  const { documentObj, mapController, createdMarkers } = createMapWithVehiclesEnv();
  documentObj.body.classList.add('is-active-line-view');

  const ghost1 = {
    vehicleId: 'EST_L1_1',
    tripId: 'T_GHOST_1',
    lineId: 'L1',
    lineCode: 'L1',
    lat: 41.54,
    lon: 2.44,
    isGhostVehicle: true,
    isEstimated: true,
    totalProgress: 25
  };
  mapController.updateBusMarkers([ghost1], '#009485', '#38bdf8', null, null, 'L1');
  createdMarkers[0].fire('click');

  const modalBody = documentObj.getElementById('vehicle-modal-body');
  const ghostNotice = modalBody.querySelector('.map-popup-ghost-notice');
  const ghostToggle = modalBody.querySelector('[data-toggle-ghost-notice]');
  assert.ok(ghostNotice && ghostToggle, 'ghost notice and toggle rendered');
  ghostNotice.classList.add('is-open');
  ghostToggle.setAttribute('aria-expanded', 'true');
  ghostToggle.focus();

  mapController.updateBusMarkers([{ ...ghost1, totalProgress: 42 }], '#009485', '#38bdf8', null, null, 'L1');
  assert.match(modalBody.innerHTML, /42%/, 'ghost bus progress updates live');
  assert.equal(modalBody.querySelector('.map-popup-ghost-notice').classList.contains('is-open'), true, 'ghost notice stays open after live tick');
  assert.equal(documentObj.activeElement, modalBody.querySelector('[data-toggle-ghost-notice]'), 'focus stays on ghost toggle after live tick');

  ok('ghost notice disclosure state and focus survive live modal updates');
}

// ── 6. Non-active-line mode keeps standard Leaflet popups unchanged ─────
{
  const { documentObj, mapController, createdMarkers } = createMapWithVehiclesEnv();
  assert.equal(documentObj.body.classList.contains('is-active-line-view'), false);

  mapController.updateBusMarkers([{
    vehicleId: 'BUS-303',
    vehicleRef: '303',
    lineId: 'L1',
    lat: 41.54,
    lon: 2.44
  }], '#009485', '#38bdf8', null, null, 'L1');

  assert.equal(createdMarkers[0]._bindPopupCalls, 1, 'non-active-line marker binds standard Leaflet popup');
  mapController.openBusPopup('BUS-303');
  assert.equal(createdMarkers[0]._openPopupCalls, 1, 'non-active-line openBusPopup calls marker.openPopup()');

  ok('non-active-line map retains standard Leaflet popups');
}

console.log('✅ All active-line workspace tests passed.');
