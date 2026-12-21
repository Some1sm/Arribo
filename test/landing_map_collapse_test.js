/**
 * test/landing_map_collapse_test.js
 *
 * Regression tests for landing map collapse guarding during programmatic
 * scroll-to-top and reduced-motion scroll behavior:
 *  1. navigateToLanding() from scrollY = 320 keeps the landing map expanded
 *     across upward smooth-scroll frames down to scrollY = 0.
 *  2. Calling scrollToLandingTop() from scrollY = 1800 keeps the map
 *     expanded even when smooth scrolling lasts beyond 700ms, clearing the
 *     guard at scrollY <= 0 or on scrollend.
 *  3. Scrolling downward mid-animation immediately clears _scrollingToLandingTop
 *     and collapses the map when scrollY > 40.
 *  4. Calling navigateToLanding() / scrollToLandingTop() from scrollY === 0
 *     does not arm _scrollingToLandingTop, so the next downward scroll collapses.
 *  5. showActiveLineView() resets _scrollingToLandingTop = false.
 *  6. Normal downward scroll past 40px collapses the map, while is-map-explore
 *     continues to block collapse.
 *  7. Reduced-motion preference (data-motion="reduced" or OS media query) uses
 *     behavior: 'auto' in navigateToLanding(), scrollToLandingTop(), and
 *     switchLine().
 *  8. Upward overscroll at the top (touch pull-down >= 36px or accumulated
 *     upward wheel >= 40) removes is-map-collapsed while respecting scroll,
 *     explore-mode, modal, and scrollable-target guards.
 */
'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');
const ok = (msg) => console.log(`  ✓ ${msg}`);

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...cs) { cs.forEach(c => set.add(c)); },
    remove(...cs) { cs.forEach(c => set.delete(c)); },
    toggle(c, force) {
      if (force === undefined) {
        if (set.has(c)) {
          set.delete(c);
          return false;
        }
        set.add(c);
        return true;
      }
      if (force) set.add(c);
      else set.delete(c);
      return Boolean(force);
    },
    contains(c) { return set.has(c); }
  };
}

function makeEl(id, extra = {}, onFocus = null) {
  const listeners = new Map();
  const attrs = new Map();
  const children = [];
  const el = {
    id,
    innerHTML: '',
    textContent: '',
    className: '',
    dataset: {},
    style: {},
    disabled: false,
    hidden: false,
    inert: false,
    focusCount: 0,
    lastFocusOpts: null,
    classList: makeClassList(extra.classes || []),
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatch(type, evt = {}) {
      for (const fn of listeners.get(type) || []) fn(evt);
    },
    listenerCount(type) {
      return (listeners.get(type) || []).length;
    },
    click() {
      for (const fn of listeners.get('click') || []) fn({ target: this });
    },
    focus(opts) {
      el.focusCount++;
      el.lastFocusOpts = opts || null;
      if (typeof extra.onFocus === 'function') extra.onFocus(el);
      if (typeof onFocus === 'function') onFocus(el);
    },
    append(child) {
      children.push(child);
      return child;
    },
    contains(target) {
      if (target === el) return true;
      return children.some((c) => c.contains(target));
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); }
  };
  return el;
}

function createHarness({ initialScrollY = 0, osReduced = false, reducedAttr = false, autoJumpOnAutoScroll = true } = {}) {
  const elements = new Map();
  const winListeners = new Map();
  const docAttrs = new Map();
  const timers = new Map();
  const rafQueue = [];
  let nextTimerId = 1;
  let invalidateCount = 0;
  let modalOpen = false;
  if (reducedAttr) docAttrs.set('data-motion', 'reduced');

  const body = { classList: makeClassList() };
  const scrollCalls = [];
  let currentScrollY = initialScrollY;
  let nowMs = 1000;

  const FakeDate = class extends Date {
    static now() { return nowMs; }
  };

  let activeElement = null;
  const documentObj = {
    title: '',
    body,
    get activeElement() { return activeElement; },
    set activeElement(v) { activeElement = v; },
    documentElement: {
      setAttribute(k, v) { docAttrs.set(k, String(v)); },
      getAttribute(k) { return docAttrs.has(k) ? docAttrs.get(k) : null; },
      removeAttribute(k) { docAttrs.delete(k); }
    },
    getElementById(id) {
      if (elements.has(id)) return elements.get(id);
      const created = makeEl(id, { onFocus: (el) => { activeElement = el; } });
      elements.set(id, created);
      return created;
    },
    removeElementById(id) {
      elements.set(id, null);
    },
    restoreElementById(id, el) {
      elements.set(id, el);
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener() {}
  };

  const sandbox = {
    console,
    Date: FakeDate,
    Math,
    Number,
    String,
    Array,
    Object,
    Map,
    Set,
    RegExp,
    JSON,
    Promise,
    Error,
    TypeError,
    setTimeout(fn, ms = 0) {
      const id = nextTimerId++;
      timers.set(id, { fn, runAt: nowMs + ms });
      return id;
    },
    clearTimeout(id) { timers.delete(id); },
    setInterval() { return 1; },
    clearInterval() {},
    requestAnimationFrame(fn) {
      rafQueue.push(fn);
      return rafQueue.length;
    },
    cancelAnimationFrame() {},
    document: documentObj,
    location: { hash: '', pathname: '/' },
    history: { pushState() {}, replaceState() {} },
    localStorage: {
      getItem() { return null; },
      setItem() {},
      removeItem() {}
    },
    matchMedia: (query) => ({
      matches: query === '(prefers-reduced-motion: reduce)' ? osReduced : false,
      addEventListener() {}
    }),
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    scrollTo(opts) {
      const top = typeof opts === 'object' && opts !== null ? opts.top : opts;
      const behavior = typeof opts === 'object' && opts !== null ? opts.behavior : undefined;
      scrollCalls.push({ top, behavior });
      if (autoJumpOnAutoScroll && behavior === 'auto') {
        currentScrollY = top;
      }
    }
  };

  Object.defineProperty(sandbox, 'scrollY', {
    get() { return currentScrollY; },
    set(v) { currentScrollY = v; },
    enumerable: true,
    configurable: true
  });
  Object.defineProperty(sandbox, 'pageYOffset', {
    get() { return currentScrollY; },
    enumerable: true,
    configurable: true
  });

  sandbox.window = sandbox;
  sandbox.self = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext(['public/js/features/map/map-helpers.js'], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('window.TransitApp = TransitApp;', sandbox);

  const app = Object.create(sandbox.TransitApp.prototype);
  app.ensureViewModeControlsExist = () => {};
  app._syncNetworkMapFullscreen = () => {};
  app.setLandingForegroundInert = () => {};
  app.pauseNetworkMap = () => {};
  app.resumeNetworkMap = () => {};
  app._cancelRailStationRequest = () => {};
  app.renderLandingHeader = () => {};
  app.renderLandingFavoriteLines = () => {};
  app.renderLandingFavorites = () => {};
  app.updateHeaderFavoritesBadge = () => {};
  app.renderLandingLines = () => {};
  app.networkMap = { map: { invalidateSize() { invalidateCount++; } } };
  sandbox.TransitUtils = Object.assign({}, sandbox.TransitUtils, {
    ModalFocusManager: Object.assign({}, sandbox.TransitUtils?.ModalFocusManager, {
      isOpen: () => modalOpen
    })
  });
  app.setupLandingMapCollapse();

  const fireScroll = (y) => {
    currentScrollY = y;
    for (const fn of winListeners.get('scroll') || []) fn();
  };
  const fireScrollEnd = (y = currentScrollY) => {
    currentScrollY = y;
    for (const fn of winListeners.get('scrollend') || []) fn();
  };
  const fireWindowEvent = (type, evt = {}) => {
    for (const fn of winListeners.get(type) || []) fn(evt);
  };
  const flushRaf = () => {
    while (rafQueue.length) rafQueue.shift()();
  };
  const advanceTime = (ms) => {
    nowMs += ms;
    for (const [id, timer] of [...timers.entries()]) {
      if (timer.runAt <= nowMs) {
        timers.delete(id);
        timer.fn();
      }
    }
  };
  const setScrollY = (y) => { currentScrollY = y; };
  const setModalOpen = (open) => { modalOpen = Boolean(open); };
  const setReducedMotionAttr = (enabled) => {
    if (enabled) docAttrs.set('data-motion', 'reduced');
    else docAttrs.delete('data-motion');
  };

  return {
    app,
    sandbox,
    body,
    documentObj,
    elements,
    scrollCalls,
    fireScroll,
    fireScrollEnd,
    fireWindowEvent,
    flushRaf,
    advanceTime,
    setScrollY,
    setModalOpen,
    setReducedMotionAttr,
    getInvalidateCount: () => invalidateCount
  };
}

console.log('🧪 Testing landing map collapse scroll guard & reduced-motion scroll...');

// 1. Return navigation from scrollY = 320 keeps landing map expanded through smooth scroll to 0.
{
  const h = createHarness({ initialScrollY: 0 });
  h.app.showActiveLineView();
  h.fireScroll(320);
  assert.equal(h.body.classList.contains('is-landing-view'), false);

  h.app.navigateToLanding();
  assert.equal(h.body.classList.contains('is-landing-view'), true);
  assert.equal(h.body.classList.contains('is-map-collapsed'), false);
  assert.equal(h.app._scrollingToLandingTop, true);
  assert.deepEqual(h.scrollCalls.at(-1), { top: 0, behavior: 'smooth' });

  for (const frameY of [240, 160, 80, 45, 0]) {
    h.fireScroll(frameY);
    assert.equal(h.body.classList.contains('is-map-collapsed'), false, `map stays expanded at scrollY=${frameY}`);
  }
  assert.equal(h.app._scrollingToLandingTop, false, 'guard clears when scrollY reaches 0');

  // Subsequent normal downward scroll past 40px collapses the map.
  h.fireScroll(45);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'subsequent downward scroll collapses map');
  ok('navigateToLanding() from scrollY = 320 keeps landing map expanded and collapses on next downward scroll');
}

// 2. Calling scrollToLandingTop() from scrollY = 1800 stays expanded past 700ms.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view');
  h.fireScroll(1800);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true);

  h.app.scrollToLandingTop();
  assert.equal(h.body.classList.contains('is-map-collapsed'), false);
  assert.equal(h.app._scrollingToLandingTop, true);
  assert.deepEqual(h.scrollCalls.at(-1), { top: 0, behavior: 'smooth' });

  // Simulate long smooth scroll lasting well past 700ms (no scrollend fired yet).
  h.advanceTime(300);
  h.fireScroll(1300);
  h.advanceTime(450); // t = +750ms
  h.fireScroll(750);
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'map does not re-collapse at 750ms');
  h.advanceTime(350); // t = +1100ms
  h.fireScroll(180);
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'map does not re-collapse at 1100ms');
  h.advanceTime(200); // t = +1300ms
  h.fireScroll(0);
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'map stays expanded at scrollY = 0');
  assert.equal(h.app._scrollingToLandingTop, false, 'guard clears at scrollY = 0 without requiring scrollend');

  // Also verify scrollend clears the guard even if animation stops before 0.
  h.fireScroll(600);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true);
  h.app.scrollToLandingTop();
  assert.equal(h.app._scrollingToLandingTop, true);
  h.fireScroll(300);
  h.fireScrollEnd(300);
  assert.equal(h.app._scrollingToLandingTop, false, 'scrollend clears _scrollingToLandingTop');
  h.fireScroll(360);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'downward scroll after scrollend collapses map');
  ok('scrollToLandingTop() from scrollY = 1800 stays expanded past 700ms and clears on scrollY <= 0 or scrollend');
}

// 3. Reversing downward mid-animation clears guard immediately and collapses past 40px.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view');
  h.fireScroll(900);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true);

  h.app.scrollToLandingTop();
  assert.equal(h.app._scrollingToLandingTop, true);
  h.fireScroll(500);
  assert.equal(h.body.classList.contains('is-map-collapsed'), false);

  // User flicks downward mid-animation.
  h.fireScroll(560);
  assert.equal(h.app._scrollingToLandingTop, false, 'downward reversal clears guard immediately');
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'downward reversal past 40px collapses map');
  ok('downward scroll mid-animation clears guard immediately and collapses past 40px');
}

// 4. scrollY === 0 at call time does not arm the guard.
{
  const h = createHarness({ initialScrollY: 0 });
  h.app.navigateToLanding();
  assert.equal(h.app._scrollingToLandingTop, false, 'guard is not armed when already at scrollY = 0');

  h.fireScroll(41);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'next downward scroll collapses normally');

  // scrollToLandingTop when already at 0 also does not arm the guard.
  h.fireScroll(0);
  h.app.scrollToLandingTop();
  assert.equal(h.app._scrollingToLandingTop, false, 'scrollToLandingTop at scrollY = 0 does not arm guard');
  h.fireScroll(55);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true);
  ok('scrollY === 0 at call time leaves guard unarmed so next downward scroll collapses');
}

// 5. showActiveLineView() resets stale _scrollingToLandingTop state.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view');
  h.fireScroll(400);
  h.app.scrollToLandingTop();
  assert.equal(h.app._scrollingToLandingTop, true);

  h.app.showActiveLineView();
  assert.equal(h.app._scrollingToLandingTop, false, 'showActiveLineView() resets _scrollingToLandingTop');
  ok('showActiveLineView() clears _scrollingToLandingTop');
}

// 6. Downward threshold (<= 40px stays expanded, > 40px collapses) & is-map-explore stays unaffected.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view');

  h.fireScroll(40);
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'scrollY = 40 does not collapse');

  h.body.classList.add('is-map-explore');
  h.fireScroll(120);
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'is-map-explore blocks collapse');

  h.body.classList.remove('is-map-explore');
  h.fireScroll(160);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'downward scroll past 40px collapses when not exploring');
  ok('40px downward threshold and is-map-explore protection remain intact');
}

// 7. Reduced-motion preference uses behavior: 'auto' in navigateToLanding, scrollToLandingTop, and switchLine.
{
  // 7a. Explicit data-motion="reduced" attribute
  const h1 = createHarness({ initialScrollY: 320, reducedAttr: true });
  h1.app.navigateToLanding();
  assert.deepEqual(h1.scrollCalls.at(-1), { top: 0, behavior: 'auto' }, 'navigateToLanding honors data-motion="reduced"');
  assert.equal(h1.app._scrollingToLandingTop, false, 'reduced-motion auto scroll does not arm smooth-scroll guard');
  h1.fireScroll(60);
  assert.equal(h1.body.classList.contains('is-map-collapsed'), true, 'downward scroll collapses after reduced-motion auto scroll');

  h1.app.scrollToLandingTop();
  assert.deepEqual(h1.scrollCalls.at(-1), { top: 0, behavior: 'auto' }, 'scrollToLandingTop honors data-motion="reduced"');
  assert.equal(h1.app._scrollingToLandingTop, false);

  // 7b. OS prefers-reduced-motion: reduce + switchLine()
  const setupSwitchLineStubs = (app) => {
    Object.assign(app, {
      availableLines: [{ id: '1', code: 'L1', name: 'Línia 1', directions: [{ dirId: '0', name: 'Circular' }] }],
      lineCache: new Map(),
      targetEtaCache: new Map(),
      allStops: [],
      pollInterval: 15,
      TARGET_ETA_TTL_MS: 10000,
      railCatalogLine() { return null; },
      updateActiveLineFavButton() {},
      syncSchedulePlacement() {},
      isMapWidthExpanded() { return true; },
      loadLineSchedule() {},
      updateHeaderBrand() {},
      renderLineBanner() {},
      renderDirectionButtons() {},
      renderTargetCardLoading() {},
      updateCountdownLabel() {},
      refreshAllData() {},
      startAnimationLoop() {}
    });
  };

  const h2 = createHarness({ initialScrollY: 200, osReduced: true });
  setupSwitchLineStubs(h2.app);
  h2.app.switchLine('1');
  assert.deepEqual(h2.scrollCalls.at(-1), { top: 0, behavior: 'auto' }, 'switchLine() honors OS prefers-reduced-motion');

  // Verify normal motion switchLine() still uses 'smooth'.
  const h3 = createHarness({ initialScrollY: 200, osReduced: false });
  setupSwitchLineStubs(h3.app);
  h3.app.switchLine('1');
  assert.deepEqual(h3.scrollCalls.at(-1), { top: 0, behavior: 'smooth' }, 'switchLine() uses smooth scrolling when motion is not reduced');

  ok('reduced-motion preference selects behavior: "auto" across navigateToLanding(), scrollToLandingTop(), and switchLine()');
}

// 8. Upward overscroll at the top expands the map window (touch & wheel) with guards.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view', 'is-map-collapsed');

  // 8a. Touch pull-down < 36px does not expand; >= 36px expands and calls invalidateSize()
  h.fireWindowEvent('touchstart', { touches: [{ clientY: 100 }] });
  h.fireWindowEvent('touchmove', { touches: [{ clientY: 135 }] });
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'touch pull-down of 35px does not expand');
  h.fireWindowEvent('touchmove', { touches: [{ clientY: 136 }] });
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'touch pull-down of 36px expands map window');
  assert.equal(h.app._scrollingToLandingTop, false);
  assert.equal(h.app._lastLandingScrollY, 0);
  h.flushRaf();
  assert.equal(h.getInvalidateCount(), 1, 'expanding triggers invalidateSize via rAF');
  h.fireWindowEvent('touchend');

  // 8b. Continuous drag starting while scrollY > 0 latches once scrollY <= 0 is hit
  h.body.classList.add('is-map-collapsed');
  h.setScrollY(120);
  h.fireWindowEvent('touchstart', { touches: [{ clientY: 100 }] });
  h.fireWindowEvent('touchmove', { touches: [{ clientY: 160 }] });
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'touch drag while scrollY > 0 does not expand');
  h.setScrollY(0);
  h.fireWindowEvent('touchmove', { touches: [{ clientY: 200 }] }); // latches touchStartY = 200
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'first touchmove at scrollY = 0 only latches start');
  h.fireWindowEvent('touchmove', { touches: [{ clientY: 236 }] }); // 36px past latch
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'drag 36px past top latch expands');
  h.fireWindowEvent('touchcancel');

  // 8c. Wheel upward accumulation >= 40 expands; resets on downward delta or after 300ms
  h.body.classList.add('is-map-collapsed');
  h.fireWindowEvent('wheel', { deltaY: -20 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'single -20 wheel tick does not expand');
  h.fireWindowEvent('wheel', { deltaY: 5 }); // resets accumulator
  h.fireWindowEvent('wheel', { deltaY: -25 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'wheel accumulator reset after downward tick');
  h.advanceTime(301); // 300ms reset timer fires
  h.fireWindowEvent('wheel', { deltaY: -20 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'wheel accumulator reset after 300ms timeout');
  h.fireWindowEvent('wheel', { deltaY: -20 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'accumulated -40 upward wheel expands');

  // 8d. Guards: scrollY > 0, is-map-explore, open modal, blocked scrollable targets
  h.body.classList.add('is-map-collapsed');
  h.setScrollY(10);
  h.fireWindowEvent('wheel', { deltaY: -100 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'blocked when scrollY > 0');

  h.setScrollY(0);
  h.body.classList.add('is-map-explore');
  h.fireWindowEvent('wheel', { deltaY: -100 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'blocked when is-map-explore');
  h.body.classList.remove('is-map-explore');

  h.setModalOpen(true);
  h.fireWindowEvent('wheel', { deltaY: -100 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'blocked when modal is open');
  h.setModalOpen(false);

  for (const blockedSel of ['.landing-search-results-dropdown', '.modal-backdrop.active', '.landing-op-row.is-expanded', '.network-map-filter-menu']) {
    const target = { closest: (sel) => sel.split(',').map(s => s.trim()).includes(blockedSel) ? {} : null };
    h.fireWindowEvent('wheel', { deltaY: -100, target });
    assert.equal(h.body.classList.contains('is-map-collapsed'), true, `blocked inside ${blockedSel}`);
  }

  ok('upward overscroll at top (touch & wheel) expands map window and enforces all guards');
}

  // 9. Scroll-up over expanded landing map at top zooms in without hijacking scroll-down.
{
  const h = createHarness({ initialScrollY: 0 });
  const mapEl = h.documentObj.getElementById('network-map-container');
  const resetBtn = h.documentObj.getElementById('network-map-reset-view');
  resetBtn.hidden = true;
  h.body.classList.add('is-landing-view');

  let zoom = 9;
  const minZoom = 7;
  const maxZoom = 11;
  const zoomAroundCalls = [];
  let zoomInCalls = 0;
  let zoomOutCalls = 0;
  const mapListeners = {};
  h.app.networkMap = {
    map: {
      getZoom: () => zoom,
      getMinZoom: () => minZoom,
      getMaxZoom: () => maxZoom,
      getCenter: () => ({ lat: 41.5, lng: 2.0 }),
      setView: (_c, z) => { zoom = z; },
      setZoom: (z) => { zoom = z; },
      on: (ev, fn) => { (mapListeners[ev] ||= []).push(fn); },
      mouseEventToContainerPoint: (e) => ({ x: e.clientX || 0, y: e.clientY || 0 }),
      setZoomAround: (pt, z) => { zoomAroundCalls.push({ pt, z }); zoom = z; },
      zoomIn: (d = 1) => { zoomInCalls += 1; zoom = Math.min(maxZoom, zoom + d); },
      zoomOut: (d = 1) => { zoomOutCalls += 1; zoom = Math.max(minZoom, zoom - d); },
      invalidateSize: () => {}
    }
  };

  // Re-calling bind is idempotent.
  h.app.setupLandingMapCollapse();
  h.sandbox.TransitMapHelpers.bindLandingScrollUpZoom(h.app);
  assert.equal(mapEl.listenerCount('wheel'), 1, 'wheel zoom listener is bound only once');
  assert.equal(resetBtn.hidden, true, 'reset view chip starts hidden');

  const wheel = (opts = {}) => {
    let prevented = false;
    const evt = { deltaY: 0, deltaX: 0, deltaMode: 0, shiftKey: false, clientX: 120, clientY: 240, preventDefault() { prevented = true; }, ...opts };
    mapEl.dispatch('wheel', evt);
    return prevented;
  };

  // 9a. Plain scroll down never prevents default and never zooms.
  assert.equal(wheel({ deltaY: 80 }), false, 'scroll down is not prevented');
  assert.equal(zoom, 9);

  // 9b. Scroll up at top prevents default, zooms around cursor, respects cooldown & maxZoom, reveals reset chip.
  assert.equal(wheel({ deltaY: -20 }), true, 'small upward tick at top prevents bounce');
  assert.equal(zoom, 9, 'does not zoom until accumulated delta >= 40');
  h.advanceTime(251); // resets partial accumulator
  assert.equal(wheel({ deltaY: -20 }), true);
  assert.equal(zoom, 9, 'partial accumulator reset after 250ms');
  assert.equal(wheel({ deltaY: -25 }), true);
  assert.equal(zoom, 10, 'accumulated -45 zooms in by 1');
  assert.equal(resetBtn.hidden, false, 'reset view chip shows after zooming past base zoom');
  assert.deepEqual(zoomAroundCalls.at(-1), { pt: { x: 120, y: 240 }, z: 10 });

  // Clicking reset view chip returns to base zoom and hides chip.
  resetBtn.click();
  assert.equal(zoom, 9, 'reset view chip restores base zoom');
  assert.equal(resetBtn.hidden, true, 'reset view chip hides after reset');

  // Zoom in again to test Shift + scroll down zoom out.
  h.advanceTime(250);
  assert.equal(wheel({ deltaY: -60 }), true);
  assert.equal(zoom, 10);
  assert.equal(resetBtn.hidden, false);

  // Shift + scroll down zooms out; plain scroll down still does not.
  assert.equal(wheel({ deltaY: 60 }), false, 'plain scroll down passes through while zoomed in');
  h.advanceTime(250);
  assert.equal(wheel({ deltaY: 60, shiftKey: true }), true, 'shift+scroll down zooms out');
  assert.equal(zoom, 9, 'shift+scroll down zoomed out to 9');
  assert.equal(resetBtn.hidden, true, 'reset chip hides when back at base zoom');

  // Shift + horizontal deltaX fallback (macOS/Chrome Shift+wheel remap) zooms out to minZoom.
  h.advanceTime(250);
  assert.equal(wheel({ deltaY: 0, deltaX: 60, shiftKey: true }), true, 'shift+deltaX fallback zooms out');
  assert.equal(zoom, 8);
  h.advanceTime(250);
  assert.equal(wheel({ deltaY: 60, shiftKey: true }), true);
  assert.equal(zoom, 7, 'clamped to minZoom');
  h.advanceTime(250);
  assert.equal(wheel({ deltaY: 60, shiftKey: true }), true);
  assert.equal(zoom, 7, 'stays clamped at minZoom');

  // Zoom back to 9 for cooldown / maxZoom checks.
  zoom = 10;
  h.advanceTime(100);
  assert.equal(wheel({ deltaY: -60 }), true);
  assert.equal(zoom, 10, '180ms cooldown suppresses rapid inertia zoom');

  // After cooldown, deltaMode = 1 line scroll scales by 16 (3 * 16 = 48 >= 40).
  h.advanceTime(100);
  assert.equal(wheel({ deltaY: -3, deltaMode: 1 }), true);
  assert.equal(zoom, 11, 'deltaMode=1 line wheel zooms to maxZoom');

  // At maxZoom, still prevents bounce but does not exceed maxZoom.
  h.advanceTime(250);
  assert.equal(wheel({ deltaY: -80 }), true);
  assert.equal(zoom, 11, 'clamped at maxZoom');

  // 9c. Guards: scrollY > 0, is-map-collapsed, is-map-explore, modal open, ctrl/meta, popup/filter targets.
  zoom = 9;
  h.setScrollY(50);
  assert.equal(wheel({ deltaY: -80 }), false, 'does not intercept when scrollY > 0');
  assert.equal(wheel({ deltaY: 80, shiftKey: true }), false, 'shift+scroll down ignored when scrollY > 0');
  h.setScrollY(0);

  h.body.classList.add('is-map-collapsed');
  assert.equal(wheel({ deltaY: -80 }), false, 'yields to overscroll expand when is-map-collapsed');
  h.body.classList.remove('is-map-collapsed');

  h.body.classList.add('is-map-explore');
  assert.equal(wheel({ deltaY: -80 }), false, 'yields to native Leaflet zoom in Explore Map');
  h.body.classList.remove('is-map-explore');

  h.setModalOpen(true);
  assert.equal(wheel({ deltaY: -80 }), false, 'does not zoom while modal is open');
  h.setModalOpen(false);

  assert.equal(wheel({ deltaY: -80, ctrlKey: true }), false, 'does not intercept ctrl+wheel');
  assert.equal(wheel({ deltaY: -80, metaKey: true }), false, 'does not intercept meta+wheel');

  for (const sel of ['.leaflet-popup', '.network-map-filter-menu']) {
    const target = { closest: (q) => q.split(',').map(s => s.trim()).includes(sel) ? {} : null };
    assert.equal(wheel({ deltaY: -80, target }), false, `does not intercept inside ${sel}`);
  }
  assert.equal(zoom, 9, 'none of the guarded wheel events changed zoom');

  // 9d. Fallback to map.zoomIn(1) / map.zoomOut(1) when setZoomAround is absent.
  h.app.networkMap.map = {
    zoomIn: () => { zoomInCalls += 1; zoom += 1; },
    zoomOut: () => { zoomOutCalls += 1; zoom -= 1; }
  };
  h.advanceTime(250);
  assert.equal(wheel({ deltaY: -80 }), true);
  assert.equal(zoomInCalls, 1, 'falls back to map.zoomIn(1)');
  h.advanceTime(250);
  assert.equal(wheel({ deltaY: 80, shiftKey: true }), true);
  assert.equal(zoomOutCalls, 1, 'falls back to map.zoomOut(1)');

  ok('scroll-up zoom-in, shift+scroll down zoom-out, reset view chip, and guards all pass');
}

// 10. Collapsed landing map sets inert + aria-hidden, relocates trapped focus, and restores on expand / active-line.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view');
  const mapEl = h.documentObj.getElementById('network-map-container');
  const zoomInBtn = makeEl('leaflet-zoom-in', { onFocus: (el) => { h.documentObj.activeElement = el; } });
  mapEl.append(zoomInBtn);
  const sheetEl = h.documentObj.getElementById('landing-discovery-sheet');
  const sheetCardBtn = makeEl('sheet-line-card', { onFocus: (el) => { h.documentObj.activeElement = el; } });
  sheetEl.append(sheetCardBtn);
  const expandBtn = h.documentObj.getElementById('btn-landing-expand-map');
  const heroSearch = h.documentObj.getElementById('landing-hero-search-input');

  // Initial expanded state is interactive
  assert.equal(mapEl.inert, false);
  assert.equal(mapEl.getAttribute('aria-hidden'), null);

  // Focus inside #network-map-container moves to #btn-landing-expand-map with preventScroll on collapse
  zoomInBtn.focus();
  assert.equal(h.documentObj.activeElement, zoomInBtn);
  h.fireScroll(80);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true);
  assert.equal(mapEl.inert, true, 'collapsed landing map container is marked inert');
  assert.equal(mapEl.getAttribute('aria-hidden'), 'true', 'collapsed landing map container has aria-hidden="true"');
  assert.equal(h.documentObj.activeElement, expandBtn, 'focus inside map moves to #btn-landing-expand-map');
  assert.deepEqual({ ...expandBtn.lastFocusOpts }, { preventScroll: true });

  // scrollToLandingTop() restores inert = false and removes aria-hidden
  h.app.scrollToLandingTop();
  assert.equal(h.body.classList.contains('is-map-collapsed'), false);
  assert.equal(mapEl.inert, false, 'scrollToLandingTop restores map container inert = false');
  assert.equal(mapEl.getAttribute('aria-hidden'), null, 'scrollToLandingTop removes aria-hidden');

  // Without #btn-landing-expand-map, focus falls back to #landing-hero-search-input
  h.fireScroll(0);
  const origGetById = h.documentObj.getElementById.bind(h.documentObj);
  h.documentObj.getElementById = (id) => (id === 'btn-landing-expand-map' ? null : origGetById(id));
  zoomInBtn.focus();
  h.fireScroll(90);
  assert.equal(mapEl.inert, true);
  assert.equal(h.documentObj.activeElement, heroSearch, 'falls back to #landing-hero-search-input when expand button is absent');
  assert.deepEqual({ ...heroSearch.lastFocusOpts }, { preventScroll: true });
  h.documentObj.getElementById = origGetById;

  // Upward overscroll at top restores inert = false and removes aria-hidden
  h.setScrollY(0);
  h.fireWindowEvent('wheel', { deltaY: -60 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), false);
  assert.equal(mapEl.inert, false, 'upward overscroll expand restores map container inert = false');
  assert.equal(mapEl.getAttribute('aria-hidden'), null, 'upward overscroll expand removes aria-hidden');

  // Focus inside #landing-discovery-sheet is NOT stolen on collapse
  sheetCardBtn.focus();
  const prevExpandCount = expandBtn.focusCount;
  const prevSearchCount = heroSearch.focusCount;
  h.fireScroll(100);
  assert.equal(mapEl.inert, true);
  assert.equal(h.documentObj.activeElement, sheetCardBtn, 'focus in discovery sheet is not stolen on collapse');
  assert.equal(expandBtn.focusCount, prevExpandCount);
  assert.equal(heroSearch.focusCount, prevSearchCount);

  // showActiveLineView() restores inert = false and removes aria-hidden
  h.app.showActiveLineView();
  assert.equal(h.body.classList.contains('is-map-collapsed'), false);
  assert.equal(mapEl.inert, false, 'showActiveLineView restores map container inert = false');
  assert.equal(mapEl.getAttribute('aria-hidden'), null, 'showActiveLineView removes aria-hidden');

  ok('collapsed landing map sets inert + aria-hidden, relocates trapped focus safely, and restores on expand/active-line');
}

// 11. Dedicated #btn-landing-expand-map button: click activation, reduced motion,
//     invalidateSize(), keyboard focus handoff, i18n parity, and CSS guardrails.
{
  const h = createHarness({ initialScrollY: 220, osReduced: false });
  h.body.classList.add('is-landing-view', 'is-map-collapsed');
  const expandBtn = h.documentObj.getElementById('btn-landing-expand-map');
  const fsBtn = h.documentObj.getElementById('network-map-fullscreen');
  const heroInput = h.documentObj.getElementById('landing-hero-search-input');

  // Re-calling setupLandingMapCollapse is idempotent for #btn-landing-expand-map.
  h.app.setupLandingMapCollapse();
  assert.equal(expandBtn.listenerCount('click'), 1, '#btn-landing-expand-map click listener is bound once');

  // 10a. Unfocused click expands, scrolls smoothly to top, calls invalidateSize(), and does not steal focus.
  const otherEl = h.documentObj.getElementById('other-control');
  h.documentObj.activeElement = otherEl;
  expandBtn.click();
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'clicking #btn-landing-expand-map clears is-map-collapsed');
  assert.deepEqual(h.scrollCalls.at(-1), { top: 0, behavior: 'smooth' }, 'click scrolls smoothly to top when motion is not reduced');
  assert.equal(h.app._scrollingToLandingTop, true, 'click arms _scrollingToLandingTop during smooth scroll');
  h.flushRaf();
  assert.equal(h.getInvalidateCount(), 1, 'click triggers map invalidateSize via rAF');
  assert.equal(h.documentObj.activeElement, otherEl, 'unfocused click does not steal focus');

  // 10b. Keyboard/focused activation relocates focus to #network-map-fullscreen with preventScroll: true.
  h.body.classList.add('is-map-collapsed');
  h.setScrollY(180);
  expandBtn.focus();
  assert.equal(h.documentObj.activeElement, expandBtn, 'precondition: expand button holds focus');
  expandBtn.click();
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'focused activation clears is-map-collapsed');
  assert.equal(h.documentObj.activeElement, fsBtn, 'focused activation moves focus to #network-map-fullscreen');
  assert.equal(fsBtn.lastFocusOpts?.preventScroll, true, 'focus handoff uses preventScroll: true');
  h.flushRaf();
  assert.equal(h.getInvalidateCount(), 2, 'focused activation triggers invalidateSize via rAF');

  // 10c. Fallback to #landing-hero-search-input when #network-map-fullscreen is disabled, hidden, or missing.
  h.body.classList.add('is-map-collapsed');
  fsBtn.disabled = true;
  expandBtn.focus();
  expandBtn.click();
  assert.equal(h.documentObj.activeElement, heroInput, 'falls back to #landing-hero-search-input when #network-map-fullscreen is disabled');
  assert.equal(heroInput.lastFocusOpts?.preventScroll, true, 'fallback focus handoff uses preventScroll: true');
  fsBtn.disabled = false;

  h.body.classList.add('is-map-collapsed');
  fsBtn.hidden = true;
  expandBtn.focus();
  expandBtn.click();
  assert.equal(h.documentObj.activeElement, heroInput, 'falls back to #landing-hero-search-input when #network-map-fullscreen is hidden');
  fsBtn.hidden = false;

  h.body.classList.add('is-map-collapsed');
  h.documentObj.removeElementById('network-map-fullscreen');
  expandBtn.focus();
  expandBtn.click();
  assert.equal(h.documentObj.activeElement, heroInput, 'falls back to #landing-hero-search-input when #network-map-fullscreen is missing');
  h.documentObj.restoreElementById('network-map-fullscreen', fsBtn);

  // 10d. Reduced-motion preference uses behavior: 'auto' on button activation.
  const hReduced = createHarness({ initialScrollY: 220, osReduced: true });
  hReduced.body.classList.add('is-landing-view', 'is-map-collapsed');
  const expandBtnReduced = hReduced.documentObj.getElementById('btn-landing-expand-map');
  expandBtnReduced.click();
  assert.equal(hReduced.body.classList.contains('is-map-collapsed'), false, 'reduced-motion click clears is-map-collapsed');
  assert.deepEqual(hReduced.scrollCalls.at(-1), { top: 0, behavior: 'auto' }, 'reduced-motion click scrolls with behavior: "auto"');
  hReduced.flushRaf();
  assert.equal(hReduced.getInvalidateCount(), 1, 'reduced-motion click invokes invalidateSize');

  // 10e. Markup, trilingual i18n parity, and desktop/mobile CSS rules.
  const indexHtml = fl.read('public/index.html');
  assert.match(indexHtml, /id="btn-landing-expand-map"/, 'index.html renders #btn-landing-expand-map');
  assert.match(indexHtml, /data-i18n-aria-label="netMap\.showMapWindow"[^>]*aria-label="Mostra el mapa"/, '#btn-landing-expand-map binds Catalan aria-label to netMap.showMapWindow');
  assert.match(indexHtml, /data-i18n="netMap\.showMapWindow">Mostra el mapa</, '#btn-landing-expand-map renders Catalan visible label from netMap.showMapWindow');

  for (const locale of ['es', 'en']) {
    const src = fl.read(`public/js/i18n/main/${locale}.js`);
    assert.match(src, /'netMap\.showMapWindow'\s*:\s*"[^"]+"/, `${locale}.js defines netMap.showMapWindow`);
  }

  const desktopCss = fl.read('public/css/screens/landing-desktop.css');
  assert.match(desktopCss, /\.landing-sheet-expand-map-btn[\s\S]*?display:\s*none;/, 'landing-desktop.css hides .landing-sheet-expand-map-btn by default');
  assert.match(desktopCss, /body\.is-landing-view\.is-map-collapsed\s+\.landing-sheet-expand-map-btn\s*\{[\s\S]*?min-height:\s*max\(32px,\s*var\(--target-size-min\)\);/, 'landing-desktop.css enforces >= 32px desktop and 40px mobile (--target-size-min) min-height');
  assert.match(desktopCss, /body\.is-landing-view\.is-map-collapsed\s+\.landing-sheet-expand-map-btn:focus-visible\s*\{[\s\S]*?outline:\s*2px solid var\(--focus-ring\);/, 'landing-desktop.css sets 2px solid var(--focus-ring) on :focus-visible');

  ok('#btn-landing-expand-map restores collapsed map on click/keyboard with focus handoff, reduced motion, i18n parity, and target-size/focus CSS');
}

console.log('🎉 ALL LANDING MAP COLLAPSE ASSERTIONS PASSED!');
