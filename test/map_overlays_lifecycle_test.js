'use strict';

/**
 * test/map_overlays_lifecycle_test.js
 *
 * Offline vm.runInContext tests for:
 *  - public/js/features/map/map-helpers.js
 *    (fitItineraryBoundsOnMap narrow-screen padding, layoutItineraryBadgeList
 *     pushOverlayRect obstacle collection, bindPopupNoticeToggle fallback)
 *  - public/js/features/map/map-core.js
 *    (initMap popupopen/zoomend/moveend handlers, refreshBusPopup sourceNoticeOpen
 *     preservation, setupResizeObserver callback, destroy() teardown)
 *  - public/js/features/map/map-vehicles.js
 *    (openBusPopup, removeBusMarker physical-vehicle deduplication in updateBusMarkers,
 *     focusTargetStop delayed tooltip and highlight timers)
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createFakeTimers() {
  let now = 0;
  let nextId = 1;
  const timers = new Map();

  function setTimeoutFake(fn, delay = 0) {
    const id = nextId++;
    timers.set(id, { id, fn, delay: Number(delay) || 0, fireAt: now + (Number(delay) || 0), cleared: false });
    return id;
  }

  function clearTimeoutFake(id) {
    const entry = timers.get(id);
    if (entry) {
      entry.cleared = true;
      timers.delete(id);
    }
  }

  function advanceBy(ms) {
    now += ms;
    while (true) {
      let earliest = null;
      for (const entry of timers.values()) {
        if (!entry.cleared && entry.fireAt <= now) {
          if (!earliest || entry.fireAt < earliest.fireAt || (entry.fireAt === earliest.fireAt && entry.id < earliest.id)) {
            earliest = entry;
          }
        }
      }
      if (!earliest) break;
      timers.delete(earliest.id);
      earliest.fn();
    }
  }

  return { setTimeout: setTimeoutFake, clearTimeout: clearTimeoutFake, advanceBy };
}

function createStyle() {
  const custom = new Map();
  return {
    display: '',
    transform: '',
    boxShadow: '',
    transition: '',
    setProperty(k, v) { custom.set(String(k), String(v)); },
    getPropertyValue(k) { return custom.get(String(k)) || ''; }
  };
}

function createDomEl(opts = {}) {
  const attrs = new Map();
  const classes = new Set(opts.classes || []);
  const style = createStyle();
  if (opts.display !== undefined) style.display = opts.display;
  const el = {
    id: opts.id || '',
    hidden: Boolean(opts.hidden),
    style,
    offsetWidth: opts.offsetWidth || 0,
    offsetHeight: opts.offsetHeight || 0,
    clientWidth: opts.clientWidth ?? 400,
    clientHeight: opts.clientHeight ?? 600,
    isConnected: opts.isConnected ?? true,
    offsetParent: opts.offsetParent === undefined ? {} : opts.offsetParent,
    parentElement: opts.parentElement || null,
    _rect: opts.rect || null,
    _queryMap: new Map(),
    _queryAllMap: new Map(),
    _closestMap: new Map(),
    classList: {
      add(...cs) { cs.forEach((c) => classes.add(c)); },
      remove(...cs) { cs.forEach((c) => classes.delete(c)); },
      toggle(c, force) {
        const next = force === undefined ? !classes.has(c) : Boolean(force);
        if (next) classes.add(c);
        else classes.delete(c);
        return next;
      },
      contains(c) { return classes.has(c); }
    },
    setAttribute(k, v) { attrs.set(String(k), String(v)); },
    getAttribute(k) { return attrs.has(String(k)) ? attrs.get(String(k)) : null; },
    appendChild(child) { return child; },
    addEventListener() {},
    getBoundingClientRect() { return this._rect; },
    querySelector(sel) { return this._queryMap.get(sel) || null; },
    querySelectorAll(sel) { return this._queryAllMap.get(sel) || []; },
    closest(sel) { return this._closestMap.get(sel) || null; }
  };
  return el;
}

function createMockLeaflet({ mapSize = { x: 390, y: 640 }, zoom = 14, container = null } = {}) {
  const fitBoundsCalls = [];
  const removedLayers = [];
  const invalidateCalls = [];
  const flyToCalls = [];
  const setViewCalls = [];
  let mapRemoved = false;

  function makeEventHost(obj) {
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

  const mapInstance = makeEventHost({
    _loaded: true,
    _size: mapSize,
    _zoom: zoom,
    _container: container,
    setView(center, z, opts) { setViewCalls.push({ center, z, opts }); this._zoom = z; return this; },
    flyTo(center, z, opts) { flyToCalls.push({ center, z, opts }); this._zoom = z; return this; },
    getSize() { return this._size; },
    getZoom() { return this._zoom; },
    getContainer() { return this._container; },
    latLngToContainerPoint(ll) { return { x: ll.x ?? 80, y: ll.y ?? 80 }; },
    fitBounds(bounds, opts) { fitBoundsCalls.push({ bounds, opts }); },
    invalidateSize(opts) { invalidateCalls.push(opts); },
    removeLayer(layer) { removedLayers.push(layer); },
    remove() { mapRemoved = true; }
  });

  const L = {
    map() { return mapInstance; },
    tileLayer(url, opts) {
      return { url, opts, addTo() { return this; } };
    },
    layerGroup() {
      return {
        layers: [],
        addTo() { return this; },
        clearLayers() { this.layers = []; }
      };
    },
    latLngBounds(pts) {
      return {
        _pts: pts,
        isValid() { return Array.isArray(pts) && pts.length >= 2 && pts.every((p) => Number.isFinite(p[0]) && Number.isFinite(p[1])); }
      };
    },
    divIcon(opts) { return opts; },
    marker(latlng, opts) {
      let currentLatLng = { lat: latlng[0], lng: latlng[1] };
      let popupOpened = 0;
      let popupContent = null;
      let zIndex = opts?.zIndexOffset || 0;
      const el = createDomEl();
      const marker = makeEventHost({
        options: { ...(opts || {}) },
        addTo() { return this; },
        getLatLng() { return currentLatLng; },
        setLatLng(next) { currentLatLng = { lat: next[0], lng: next[1] }; return this; },
        setZIndexOffset(z) { zIndex = z; },
        getZIndexOffset() { return zIndex; },
        getElement() { return el; },
        bindPopup(content) { popupContent = content; return this; },
        openPopup() { popupOpened += 1; return this; },
        getPopupOpenCount() { return popupOpened; },
        getPopupContent() { return popupContent; },
        isPopupOpen() { return popupOpened > 0; },
        setPopupContent(html) { popupContent = html; }
      });
      return marker;
    }
  };

  return {
    L,
    mapInstance,
    fitBoundsCalls,
    removedLayers,
    invalidateCalls,
    flyToCalls,
    setViewCalls,
    isMapRemoved: () => mapRemoved
  };
}

function createMapHarness({ innerWidth = 390, mapSize = { x: 390, y: 640 }, reducedMotion = false, withSharedSync = true } = {}) {
  const timers = createFakeTimers();
  const docListeners = new Map();
  const removedDocListeners = [];
  const resizeObservers = [];
  const boundPopups = [];
  const clearedPopupMarkers = [];

  const parentEl = createDomEl();
  const containerEl = createDomEl({
    id: 'test-map',
    parentElement: parentEl,
    rect: { left: 0, top: 0, right: mapSize.x, bottom: mapSize.y, width: mapSize.x, height: mapSize.y }
  });

  const leaflet = createMockLeaflet({ mapSize, container: containerEl });

  class MockResizeObserver {
    constructor(cb) {
      this.cb = cb;
      this.observed = [];
      this.disconnected = false;
      resizeObservers.push(this);
    }
    observe(target) { this.observed.push(target); }
    disconnect() { this.disconnected = true; }
    trigger(entries) { this.cb(entries); }
  }

  const documentObj = {
    documentElement: {
      getAttribute(k) { return k === 'data-theme' ? 'dark' : null; }
    },
    body: { classList: { contains() { return false; } } },
    createElement() { return createDomEl(); },
    getElementById(id) { return id === 'test-map' ? containerEl : null; },
    addEventListener(ev, fn) {
      if (!docListeners.has(ev)) docListeners.set(ev, []);
      docListeners.get(ev).push(fn);
    },
    removeEventListener(ev, fn) {
      removedDocListeners.push({ ev, fn });
      const list = docListeners.get(ev);
      if (list) {
        const idx = list.indexOf(fn);
        if (idx >= 0) list.splice(idx, 1);
      }
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    }
  };

  const sharedObj = {
    clearMarkerPopupState(marker) { clearedPopupMarkers.push(marker); },
    refreshMarkerPopup(marker, buildHtml) {
      const html = buildHtml({ ghostNoticeOpen: false });
      marker.setPopupContent(html);
      return true;
    }
  };
  if (withSharedSync) {
    sharedObj.syncDisclosureButton = (btn, { expanded, expandLabel, collapseLabel, controlsId }) => {
      btn.setAttribute('aria-expanded', String(expanded));
      btn.setAttribute('aria-label', expanded ? collapseLabel : expandLabel);
      if (controlsId) btn.setAttribute('aria-controls', controlsId);
    };
  }

  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    Boolean,
    RegExp,
    Map,
    Set,
    JSON,
    Promise,
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    AbortController,
    DOMException,
    innerWidth,
    L: leaflet.L,
    ResizeObserver: MockResizeObserver,
    document: documentObj,
    navigator: {},
    __ArriboShared: sharedObj,
    TransitUtils: {
      esc(s) {
        return String(s ?? '')
          .replace(/&/g, '&amp;')
          .replace(/</g, '&lt;')
          .replace(/>/g, '&gt;')
          .replace(/"/g, '&quot;');
      },
      escapeHtml(s) { return this.esc(s); },
      getTileLayerUrl() { return 'https://tiles.example/{z}/{x}/{y}.png'; },
      bindMapPopupHandlers(popup) { boundPopups.push(popup); },
      prefersReducedMotion() { return reducedMotion; },
      parseCoordPair(lat, lon) {
        const la = Number(lat);
        const lo = Number(lon);
        return (Number.isFinite(la) && Number.isFinite(lo)) ? { lat: la, lon: lo } : null;
      },
      contrastInk() { return '#ffffff'; }
    }
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.loadMap(ctx);

  return {
    ctx,
    sandbox,
    timers,
    leaflet,
    containerEl,
    parentEl,
    documentObj,
    docListeners,
    removedDocListeners,
    resizeObservers,
    boundPopups,
    clearedPopupMarkers
  };
}

function testFitItineraryBoundsNarrowAndWide() {
  const h = createMapHarness({ innerWidth: 390, mapSize: { x: 390, y: 640 } });
  const points = [[41.535, 2.435], [41.545, 2.455]];

  // Guards
  assert.equal(h.ctx.fitItineraryBoundsOnMap(null, points), false);
  assert.equal(h.ctx.fitItineraryBoundsOnMap(h.leaflet.mapInstance, [[41.54, 2.44]]), false);

  // Narrow screen (<= 768px) uses asymmetric paddingTopLeft / paddingBottomRight
  const fittedNarrow = h.ctx.fitItineraryBoundsOnMap(h.leaflet.mapInstance, points);
  assert.equal(fittedNarrow, true);
  assert.equal(h.leaflet.fitBoundsCalls.length, 1);
  const narrowOpts = JSON.parse(JSON.stringify(h.leaflet.fitBoundsCalls[0].opts));
  assert.deepStrictEqual(narrowOpts.paddingTopLeft, [55, 82]);
  assert.deepStrictEqual(narrowOpts.paddingBottomRight, [55, 96]);
  assert.equal(narrowOpts.maxZoom, 16);
  assert.equal(narrowOpts.animate, false);

  // Wide screen (> 768px) uses symmetric [60, 60] padding
  h.sandbox.innerWidth = 1280;
  h.leaflet.mapInstance._size = { x: 1200, y: 800 };
  const fittedWide = h.ctx.fitItineraryBoundsOnMap(h.leaflet.mapInstance, points);
  assert.equal(fittedWide, true);
  const wideOpts = JSON.parse(JSON.stringify(h.leaflet.fitBoundsCalls[1].opts));
  assert.deepStrictEqual(wideOpts.padding, [60, 60]);
  assert.equal(wideOpts.maxZoom, 16);

  ok('fitItineraryBoundsOnMap computes narrow asymmetric padding and wide symmetric padding');
}

function testPushOverlayRectAndBadgeAvoidance() {
  const h = createMapHarness({ innerWidth: 390, mapSize: { x: 390, y: 640 } });

  // Populate DOM overlay obstacles inside container and parent
  const zoomCtrl = createDomEl({ rect: { left: 10, top: 10, right: 60, bottom: 90, width: 50, height: 80 } });
  const hiddenAttr = createDomEl({ hidden: true, rect: { left: 0, top: 600, right: 200, bottom: 640, width: 200, height: 40 } });
  const locBadge = createDomEl({ display: 'none', rect: { left: 100, top: 10, right: 220, bottom: 50, width: 120, height: 40 } });
  const walkPin = createDomEl({ rect: { left: 70, top: 60, right: 260, bottom: 110, width: 190, height: 50 } });
  const zeroPin = createDomEl({ rect: { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 } });
  const pickBanner = createDomEl({ rect: { left: 10, top: 550, right: 380, bottom: 600, width: 370, height: 50 } });
  const floatingRoutes = createDomEl({ rect: { left: 260, top: 500, right: 380, bottom: 540, width: 120, height: 40 } });

  h.containerEl._queryMap.set('.leaflet-control-zoom', zoomCtrl);
  h.containerEl._queryMap.set('.leaflet-control-attribution', hiddenAttr);
  h.containerEl._queryMap.set('.user-location-badge', locBadge);
  h.containerEl._queryAllMap.set('.itinerary-walk-pin', [walkPin, zeroPin]);
  h.parentEl._queryMap.set('.plan-map-pick-banner', pickBanner);
  h.parentEl._queryMap.set('.btn-floating-routes', floatingRoutes);

  const badgeEl = createDomEl({ offsetWidth: 160, offsetHeight: 40 });
  const rootEl = createDomEl();
  rootEl._queryMap.set('.itinerary-node-badge', badgeEl);

  const badgeMarker = {
    anchorX: 10,
    anchorY: 20,
    marker: {
      getElement() { return rootEl; },
      getLatLng() { return { x: 80, y: 80 }; }
    }
  };

  h.ctx.layoutItineraryBadgeList(h.leaflet.mapInstance, [badgeMarker]);
  const dy = Number(badgeEl.style.getPropertyValue('--badge-dy').replace('px', ''));
  assert.notEqual(dy, 0, 'badge shifts vertically to avoid overlapping walkPin obstacle');

  // Fallback narrow-screen obstacles when container rect is unavailable
  h.containerEl._rect = null;
  h.ctx.layoutItineraryBadgeList(h.leaflet.mapInstance, [badgeMarker]);
  assert.ok(badgeEl.style.getPropertyValue('--badge-dx').endsWith('px'));

  ok('layoutItineraryBadgeList collects pushOverlayRect obstacles and avoids collisions');
}

function testMapCoreEventsResizeObserverAndDestroy() {
  const h = createMapHarness({ innerWidth: 1024, mapSize: { x: 1024, y: 700 } });
  const map = new h.ctx.TransitMap('test-map');

  // popupopen delegates to TransitUtils.bindMapPopupHandlers
  const fakePopup = { id: 'p-1' };
  h.leaflet.mapInstance.trigger('popupopen', { popup: fakePopup });
  assert.equal(h.boundPopups.length, 1);
  assert.equal(h.boundPopups[0], fakePopup);

  // zoomend & moveend call layoutItineraryBadges only in itinerary mode
  let layoutCalls = 0;
  map.layoutItineraryBadges = () => { layoutCalls += 1; };
  map.isItineraryMode = false;
  h.leaflet.mapInstance.trigger('zoomend');
  h.leaflet.mapInstance.trigger('moveend');
  assert.equal(layoutCalls, 0);

  map.isItineraryMode = true;
  h.leaflet.mapInstance.trigger('zoomend');
  h.leaflet.mapInstance.trigger('moveend');
  assert.equal(layoutCalls, 2);

  // ResizeObserver calls invalidateSize only for positive contentRect dimensions
  assert.equal(h.resizeObservers.length, 1);
  assert.equal(h.resizeObservers[0].observed[0], h.containerEl);
  h.resizeObservers[0].trigger([{ contentRect: { width: 0, height: 0 } }]);
  assert.equal(h.leaflet.invalidateCalls.length, 0);
  h.resizeObservers[0].trigger([{ contentRect: { width: 800, height: 500 } }]);
  assert.equal(h.leaflet.invalidateCalls.length, 1);
  assert.deepStrictEqual(
    JSON.parse(JSON.stringify(h.leaflet.invalidateCalls[0])),
    { pan: false, debounceMoveend: true }
  );

  // refreshBusPopup preserves sourceNoticeOpen=true
  const srcNotice = createDomEl({ classes: ['is-open'] });
  const prevPopupEl = createDomEl();
  prevPopupEl._queryMap.set('.map-popup-source-notice', srcNotice);
  let receivedCtx = null;
  map.buildBusPopupHtml = (_bus, ctxArg) => { receivedCtx = ctxArg; return '<div>popup</div>'; };
  const fakeMarker = {
    getPopup() { return { getElement() { return prevPopupEl; } }; },
    setPopupContent() {}
  };
  map.refreshBusPopup(fakeMarker, { vehicleId: 'B1' }, { isEst: false });
  assert.equal(receivedCtx.sourceNoticeOpen, true);

  // destroy() cleans up document listener, ResizeObserver, markers, and map
  map.destroy();
  assert.equal(h.removedDocListeners.some((r) => r.ev === 'arribo:lang'), true);
  assert.equal(h.resizeObservers[0].disconnected, true);
  assert.equal(map.resizeObserver, null);
  assert.equal(h.leaflet.isMapRemoved(), true);
  assert.equal(map.map, null);
  assert.equal(map.busMarkersMap.size, 0);

  ok('TransitMap handles popupopen/zoomend/moveend, ResizeObserver, sourceNoticeOpen, and destroy()');
}

function testPopupNoticeToggleFallback() {
  const h = createMapHarness({ withSharedSync: false });
  const card = createDomEl();
  const notice = createDomEl({ id: 'src-notice-1' });
  const btn = createDomEl();
  btn._closestMap.set('[data-toggle-source-notice]', btn);
  btn._closestMap.set('.map-popup-card', card);
  card._queryMap.set('.map-popup-source-notice', notice);

  h.documentObj.dispatchEvent({ type: 'click', target: btn });
  assert.equal(notice.classList.contains('is-open'), true);
  assert.equal(btn.getAttribute('aria-expanded'), 'true');
  assert.equal(btn.getAttribute('aria-controls'), 'src-notice-1');
  assert.ok(btn.getAttribute('aria-label'));

  h.documentObj.dispatchEvent({ type: 'click', target: btn });
  assert.equal(notice.classList.contains('is-open'), false);
  assert.equal(btn.getAttribute('aria-expanded'), 'false');

  ok('bindPopupNoticeToggle fallback updates aria-expanded/aria-label/aria-controls on click');
}

function testVehiclesOpenPopupRemoveMarkerAndFocusStop() {
  const h = createMapHarness({ reducedMotion: false });
  const map = new h.ctx.TransitMap('test-map');

  // Seed a bus marker via updateBusMarkers
  map.updateBusMarkers([
    { tripId: 'trip-1', vehicleId: 'veh-42', vehicleRef: 'BUS-42', lat: 41.54, lon: 2.44, direction: '0' }
  ], '#009485', '#38bdf8', null, null, 'L1');
  assert.equal(map.busMarkersMap.size, 1);
  const firstEntry = Array.from(map.busMarkersMap.values())[0];

  // openBusPopup opens matching marker by vehicleId/tripId and ignores empty/unknown IDs
  map.openBusPopup('');
  map.openBusPopup('unknown-id');
  assert.equal(firstEntry.marker.getPopupOpenCount(), 0);
  map.openBusPopup('veh-42');
  assert.equal(firstEntry.marker.getPopupOpenCount(), 1);

  // Two entries sharing physical vehicleRef under different marker keys trigger removeBusMarker()
  map.updateBusMarkers([
    { tripId: 'trip-1', vehicleId: 'veh-42', vehicleRef: 'BUS-42', lat: 41.54, lon: 2.44, direction: '0' },
    { tripId: 'trip-2', vehicleId: 'veh-42b', vehicleRef: 'BUS-42', lat: 41.541, lon: 2.441, direction: '0' }
  ], '#009485', '#38bdf8', null, null, 'L1');
  assert.equal(map.busMarkersMap.size, 1);
  assert.ok(h.leaflet.removedLayers.includes(firstEntry.marker), 'old physical-vehicle marker removed from map');
  assert.ok(h.clearedPopupMarkers.includes(firstEntry.marker), 'clearMarkerPopupState called on removed marker');

  // focusTargetStop flies to target, opens tooltip at 450ms, highlights dot, and resets at 3000ms
  const dotEl = createDomEl();
  let tooltipOpened = 0;
  const stopMarker = {
    _stopMeta: { id: 'stop-99' },
    _dotEl: dotEl,
    getLatLng() { return { lat: 41.542, lng: 2.446 }; },
    openTooltip() { tooltipOpened += 1; },
    getElement() { return null; }
  };
  map.stopMarkers = [stopMarker];

  map.focusTargetStop(41.542, 2.446, 'stop-99');
  assert.equal(h.leaflet.flyToCalls.length, 1);
  assert.equal(tooltipOpened, 0);

  h.timers.advanceBy(450);
  assert.equal(tooltipOpened, 1);
  assert.equal(dotEl.style.transform, 'scale(2.2)');
  assert.ok(dotEl.style.boxShadow.includes('0 0 16px'));

  h.timers.advanceBy(3000);
  assert.equal(dotEl.style.transform, '');
  assert.equal(dotEl.style.boxShadow, '');

  ok('openBusPopup, removeBusMarker deduplication, and focusTargetStop timers work as expected');
}

console.log('Running map overlays & lifecycle tests...');
testFitItineraryBoundsNarrowAndWide();
testPushOverlayRectAndBadgeAvoidance();
testMapCoreEventsResizeObserverAndDestroy();
testPopupNoticeToggleFallback();
testVehiclesOpenPopupRemoveMarkerAndFocusStop();
console.log('All map overlays & lifecycle tests passed.');
