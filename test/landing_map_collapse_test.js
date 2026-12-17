/**
 * test/landing_map_collapse_test.js
 *
 * Regression tests for landing map collapse guarding during programmatic
 * scroll-to-top and reduced-motion scroll behavior:
 *  1. navigateToLanding() from scrollY = 320 keeps the landing map expanded
 *     across upward smooth-scroll frames down to scrollY = 0.
 *  2. Clicking #btn-landing-expand-map from scrollY = 1800 keeps the map
 *     expanded even when smooth scrolling lasts beyond 700ms, clearing the
 *     guard at scrollY <= 0 or on scrollend.
 *  3. Scrolling downward mid-animation immediately clears _scrollingToLandingTop
 *     and collapses the map when scrollY > 40.
 *  4. Calling navigateToLanding() / #btn-landing-expand-map from scrollY === 0
 *     does not arm _scrollingToLandingTop, so the next downward scroll collapses.
 *  5. showActiveLineView() resets _scrollingToLandingTop = false.
 *  6. Normal downward scroll past 40px collapses the map, while is-map-explore
 *     continues to block collapse.
 *  7. Reduced-motion preference (data-motion="reduced" or OS media query) uses
 *     behavior: 'auto' in navigateToLanding(), #btn-landing-expand-map, and
 *     switchLine().
 */
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const utilsSrc = fs.readFileSync(path.join(ROOT, 'public/js/utils.js'), 'utf8');
const appSrc = fs.readFileSync(path.join(ROOT, 'public/js/app.js'), 'utf8');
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

function makeEl(id, extra = {}) {
  const listeners = new Map();
  const attrs = new Map();
  return {
    id,
    innerHTML: '',
    textContent: '',
    className: '',
    dataset: {},
    style: {},
    classList: makeClassList(extra.classes || []),
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    click() {
      for (const fn of listeners.get('click') || []) fn({ target: this });
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); }
  };
}

function createHarness({ initialScrollY = 0, osReduced = false, reducedAttr = false, autoJumpOnAutoScroll = true } = {}) {
  const elements = new Map();
  const winListeners = new Map();
  const docAttrs = new Map();
  if (reducedAttr) docAttrs.set('data-motion', 'reduced');

  const body = { classList: makeClassList() };
  const scrollCalls = [];
  let currentScrollY = initialScrollY;
  let nowMs = 1000;

  const FakeDate = class extends Date {
    static now() { return nowMs; }
  };

  const documentObj = {
    title: '',
    body,
    documentElement: {
      setAttribute(k, v) { docAttrs.set(k, String(v)); },
      getAttribute(k) { return docAttrs.has(k) ? docAttrs.get(k) : null; },
      removeAttribute(k) { docAttrs.delete(k); }
    },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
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
    setTimeout() { return 1; },
    clearTimeout() {},
    setInterval() { return 1; },
    clearInterval() {},
    requestAnimationFrame() { return 1; },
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
  vm.runInContext(utilsSrc, sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(`${appSrc}\nwindow.TransitApp = TransitApp;`, sandbox, { filename: 'public/js/app.js' });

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
  app.setupLandingMapCollapse();

  const fireScroll = (y) => {
    currentScrollY = y;
    for (const fn of winListeners.get('scroll') || []) fn();
  };
  const fireScrollEnd = (y = currentScrollY) => {
    currentScrollY = y;
    for (const fn of winListeners.get('scrollend') || []) fn();
  };
  const advanceTime = (ms) => { nowMs += ms; };
  const setScrollY = (y) => { currentScrollY = y; };
  const setReducedMotionAttr = (enabled) => {
    if (enabled) docAttrs.set('data-motion', 'reduced');
    else docAttrs.delete('data-motion');
  };

  return {
    app,
    body,
    documentObj,
    scrollCalls,
    fireScroll,
    fireScrollEnd,
    advanceTime,
    setScrollY,
    setReducedMotionAttr,
    getExpandBtn: () => documentObj.getElementById('btn-landing-expand-map')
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

// 2. Clicking #btn-landing-expand-map from scrollY = 1800 stays expanded past 700ms.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view');
  h.fireScroll(1800);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true);

  h.getExpandBtn().click();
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
  h.getExpandBtn().click();
  assert.equal(h.app._scrollingToLandingTop, true);
  h.fireScroll(300);
  h.fireScrollEnd(300);
  assert.equal(h.app._scrollingToLandingTop, false, 'scrollend clears _scrollingToLandingTop');
  h.fireScroll(360);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true, 'downward scroll after scrollend collapses map');
  ok('#btn-landing-expand-map from scrollY = 1800 stays expanded past 700ms and clears on scrollY <= 0 or scrollend');
}

// 3. Reversing downward mid-animation clears guard immediately and collapses past 40px.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view');
  h.fireScroll(900);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true);

  h.getExpandBtn().click();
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

  // Expand button when already at 0 also does not arm the guard.
  h.fireScroll(0);
  h.getExpandBtn().click();
  assert.equal(h.app._scrollingToLandingTop, false, 'expand click at scrollY = 0 does not arm guard');
  h.fireScroll(55);
  assert.equal(h.body.classList.contains('is-map-collapsed'), true);
  ok('scrollY === 0 at call time leaves guard unarmed so next downward scroll collapses');
}

// 5. showActiveLineView() resets stale _scrollingToLandingTop state.
{
  const h = createHarness({ initialScrollY: 0 });
  h.body.classList.add('is-landing-view');
  h.fireScroll(400);
  h.getExpandBtn().click();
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

// 7. Reduced-motion preference uses behavior: 'auto' in navigateToLanding, expand button, and selectLine.
{
  // 7a. Explicit data-motion="reduced" attribute
  const h1 = createHarness({ initialScrollY: 320, reducedAttr: true });
  h1.app.navigateToLanding();
  assert.deepEqual(h1.scrollCalls.at(-1), { top: 0, behavior: 'auto' }, 'navigateToLanding honors data-motion="reduced"');
  assert.equal(h1.app._scrollingToLandingTop, false, 'reduced-motion auto scroll does not arm smooth-scroll guard');
  h1.fireScroll(60);
  assert.equal(h1.body.classList.contains('is-map-collapsed'), true, 'downward scroll collapses after reduced-motion auto scroll');

  h1.getExpandBtn().click();
  assert.deepEqual(h1.scrollCalls.at(-1), { top: 0, behavior: 'auto' }, 'expand button honors data-motion="reduced"');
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

  ok('reduced-motion preference selects behavior: "auto" across navigateToLanding(), expand button, and switchLine()');
}

console.log('🎉 ALL LANDING MAP COLLAPSE ASSERTIONS PASSED!');
