'use strict';

/**
 * test/line_desktop_scroll_offset_test.js
 *
 * Regression tests for desktop active-line banner offset synchronization on
 * scroll, resize, dynamic banner height changes, and explore-mode restore.
 */

const assert = require('node:assert/strict');
const { read, runFilesInContext } = require('./helpers/frontendLoader.cjs');

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add: (...names) => names.forEach((n) => set.add(n)),
    remove: (...names) => names.forEach((n) => set.delete(n)),
    contains: (name) => set.has(name),
    toggle: (name, force) => {
      if (force === undefined) {
        if (set.has(name)) { set.delete(name); return false; }
        set.add(name); return true;
      }
      if (force) { set.add(name); return true; }
      set.delete(name); return false;
    }
  };
}

function createHarness({ withRaf = true, desktopMatches = true, initialScrollY = 0, banners = {} } = {}) {
  let scrollY = initialScrollY;
  const listeners = new Map();
  const docListeners = new Map();
  const mqListeners = [];
  const styleProps = new Map();
  const setPropertyCalls = [];
  const removePropertyCalls = [];
  const scrollToCalls = [];
  let rafIdSeq = 0;
  const rafQueue = new Map();
  const cancelledRafIds = [];
  const resizeObservers = [];

  const headerBottom = 56;
  const headerEl = {
    getBoundingClientRect: () => ({ top: 0, bottom: headerBottom, height: headerBottom })
  };

  const bannerEls = new Map();
  for (const [id, cfg] of Object.entries(banners)) {
    const state = {
      hidden: Boolean(cfg.hidden),
      classList: makeClassList(cfg.classes || []),
      style: { display: cfg.display || 'flex' },
      docTop: cfg.docTop ?? headerBottom,
      height: cfg.height ?? 72
    };
    bannerEls.set(id, {
      get hidden() { return state.hidden; },
      set hidden(v) { state.hidden = v; },
      classList: state.classList,
      style: state.style,
      _state: state,
      getBoundingClientRect: () => {
        const top = state.docTop - scrollY;
        return { top, bottom: top + state.height, height: state.height };
      }
    });
  }

  const mapContainer = { style: { position: '', height: '', minHeight: '', maxHeight: '' } };

  const body = {
    classList: makeClassList(['is-landing-view']),
    style: {
      setProperty(k, v) {
        styleProps.set(k, v);
        setPropertyCalls.push([k, v]);
      },
      removeProperty(k) {
        styleProps.delete(k);
        removePropertyCalls.push(k);
      },
      getPropertyValue(k) {
        return styleProps.get(k) || '';
      }
    }
  };

  const document = {
    body,
    activeElement: null,
    getElementById(id) {
      if (id === 'map-container') return mapContainer;
      return bannerEls.get(id) || null;
    },
    querySelector(sel) {
      if (sel === '.app-header') return headerEl;
      return null;
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, new Set());
      docListeners.get(type).add(fn);
    }
  };

  class FakeResizeObserver {
    constructor(cb) {
      this.cb = cb;
      this.observed = [];
      this.disconnected = false;
      resizeObservers.push(this);
    }
    observe(el) { this.observed.push(el); }
    disconnect() { this.disconnected = true; }
    trigger() { if (!this.disconnected) this.cb([]); }
  }

  function TransitApp() {
    this.mapController = {
      invalidateCalls: 0,
      fitCalls: 0,
      invalidateSize() { this.invalidateCalls += 1; },
      fitRouteBounds() { this.fitCalls += 1; }
    };
  }

  const sandbox = {
    document,
    TransitApp,
    ResizeObserver: FakeResizeObserver,
    TransitUtils: { t: (k) => k },
    matchMedia: () => ({
      matches: desktopMatches,
      addEventListener: (_ev, fn) => mqListeners.push(fn)
    }),
    addEventListener(type, fn, opts) {
      if (!listeners.has(type)) listeners.set(type, new Map());
      listeners.get(type).set(fn, opts);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    scrollTo(_x, y) {
      scrollY = y;
      scrollToCalls.push(y);
    }
  };

  Object.defineProperty(sandbox, 'scrollY', {
    get() { return scrollY; },
    set(v) { scrollY = v; },
    enumerable: true,
    configurable: true
  });

  if (withRaf) {
    sandbox.requestAnimationFrame = (cb) => {
      const id = ++rafIdSeq;
      rafQueue.set(id, cb);
      return id;
    };
    sandbox.cancelAnimationFrame = (id) => {
      if (rafQueue.delete(id)) cancelledRafIds.push(id);
    };
  }

  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  sandbox.self = sandbox;

  runFilesInContext(['public/js/screens/main/line-desktop.js'], sandbox);

  const app = new sandbox.TransitApp();

  function dispatchWindow(type) {
    for (const fn of [...(listeners.get(type)?.keys() || [])]) fn();
  }

  function dispatchKeydown(ev) {
    for (const fn of [...(docListeners.get('keydown') || [])]) fn(ev);
  }

  function flushRaf() {
    const entries = [...rafQueue.entries()];
    rafQueue.clear();
    for (const [, cb] of entries) cb();
    return entries.length;
  }

  return {
    app,
    sandbox,
    body,
    bannerEls,
    listeners,
    styleProps,
    setPropertyCalls,
    removePropertyCalls,
    scrollToCalls,
    rafQueue,
    cancelledRafIds,
    resizeObservers,
    dispatchWindow,
    dispatchKeydown,
    flushRaf,
    setScrollY(y) { scrollY = y; }
  };
}

// 1. Scroll shrinks --line-banner-offset to 0px via rAF-coalesced passive listeners and skips redundant writes
{
  const h = createHarness({
    banners: {
      'upstream-outage-banner': { docTop: 68, height: 64 },
      'route-disruption-banner': { docTop: 144, height: 76 }
    }
  });

  h.app.enterActiveLineDesktop();
  assert.equal(h.styleProps.get('--line-banner-offset'), '164px');
  assert.equal(h.setPropertyCalls.length, 1);

  // Passive scroll and resize listeners are registered
  const scrollEntries = [...h.listeners.get('scroll').values()];
  const resizeEntries = [...h.listeners.get('resize').values()];
  assert.equal(scrollEntries.length, 1);
  assert.equal(scrollEntries[0]?.passive, true);
  assert.equal(resizeEntries.length, 1);
  assert.equal(resizeEntries[0]?.passive, true);

  // Multiple scroll events before rAF coalesce into one queued frame
  h.setScrollY(100);
  h.dispatchWindow('scroll');
  h.setScrollY(120);
  h.dispatchWindow('scroll');
  assert.equal(h.rafQueue.size, 1);
  assert.equal(h.flushRaf(), 1);
  assert.equal(h.styleProps.get('--line-banner-offset'), '44px');
  assert.equal(h.setPropertyCalls.length, 2);

  // Scrolling past banners shrinks offset to 0px
  h.setScrollY(300);
  h.dispatchWindow('scroll');
  h.flushRaf();
  assert.equal(h.styleProps.get('--line-banner-offset'), '0px');
  assert.equal(h.setPropertyCalls.length, 3);

  // Further scroll frames while still at 0px skip redundant setProperty calls
  h.setScrollY(420);
  h.dispatchWindow('scroll');
  h.flushRaf();
  h.setScrollY(560);
  h.dispatchWindow('scroll');
  h.flushRaf();
  assert.equal(h.styleProps.get('--line-banner-offset'), '0px');
  assert.equal(h.setPropertyCalls.length, 3);

  // Scrolling back up restores positive offset
  h.setScrollY(0);
  h.dispatchWindow('scroll');
  h.flushRaf();
  assert.equal(h.styleProps.get('--line-banner-offset'), '164px');
  assert.equal(h.setPropertyCalls.length, 4);
}

// 2. Resize and ResizeObserver (e.g. #rail-alerts-drawer expanding) update --line-banner-offset
{
  const h = createHarness({
    banners: {
      'route-disruption-banner': { docTop: 68, height: 64 }
    }
  });
  h.app.enterActiveLineDesktop();
  assert.equal(h.styleProps.get('--line-banner-offset'), '76px');
  assert.equal(h.resizeObservers.length, 1);

  // Simulate #rail-alerts-drawer expanding banner height
  h.bannerEls.get('route-disruption-banner')._state.height = 180;
  h.resizeObservers[0].trigger();
  h.flushRaf();
  assert.equal(h.styleProps.get('--line-banner-offset'), '192px');

  // Simulate banner wrapping taller on window resize
  h.bannerEls.get('route-disruption-banner')._state.height = 210;
  h.dispatchWindow('resize');
  h.flushRaf();
  assert.equal(h.styleProps.get('--line-banner-offset'), '222px');
}

// 3. exitActiveLineDesktop detaches listeners, disconnects ResizeObserver, cancels queued rAF, and resets offset
{
  const h = createHarness({
    banners: {
      'route-disruption-banner': { docTop: 68, height: 64 }
    }
  });
  h.app.enterActiveLineDesktop();
  // Idempotent re-entry does not duplicate listeners or observers
  h.app.enterActiveLineDesktop();
  assert.equal(h.listeners.get('scroll').size, 1);
  assert.equal(h.listeners.get('resize').size, 1);
  assert.equal(h.resizeObservers.length, 1);

  // Queue a pending rAF then exit before it flushes
  h.setScrollY(30);
  h.dispatchWindow('scroll');
  assert.equal(h.rafQueue.size, 1);

  h.app.exitActiveLineDesktop();
  assert.equal(h.cancelledRafIds.length, 1);
  assert.equal(h.rafQueue.size, 0);
  assert.equal(h.listeners.get('scroll').size, 0);
  assert.equal(h.listeners.get('resize').size, 0);
  assert.equal(h.resizeObservers[0].disconnected, true);
  assert.equal(h.styleProps.has('--line-banner-offset'), false);

  // Re-entering desktop view re-writes offset even if value matches previous
  h.setScrollY(0);
  h.app.enterActiveLineDesktop();
  assert.equal(h.styleProps.get('--line-banner-offset'), '76px');
}

// 4. Explore-mode exit restores window.scrollTo BEFORE syncing --line-banner-offset (toggle & Escape)
{
  const h = createHarness({
    banners: {
      'route-disruption-banner': { docTop: 68, height: 72 }
    }
  });
  const btn = { classList: makeClassList(), setAttribute() {}, focus() {} };
  const label = { textContent: '' };
  const { toggleExplore } = h.app.setupLineDesktopExplore(btn, label, null);

  h.app.enterActiveLineDesktop();
  h.setScrollY(300);
  h.dispatchWindow('scroll');
  h.flushRaf();
  assert.equal(h.styleProps.get('--line-banner-offset'), '0px');

  // Enter explore mode (scrolls to 0, removes --line-banner-offset)
  assert.equal(toggleExplore(), true);
  assert.equal(h.sandbox.scrollY, 0);
  assert.equal(h.styleProps.has('--line-banner-offset'), false);

  // Exit explore mode via toggle: must restore scrollY=300 BEFORE syncLineBannerOffset => 0px (not 84px!)
  assert.equal(toggleExplore(), true);
  assert.equal(h.sandbox.scrollY, 300);
  assert.equal(h.styleProps.get('--line-banner-offset'), '0px');

  // Repeat exit via Escape key
  assert.equal(toggleExplore(), true);
  assert.equal(h.sandbox.scrollY, 0);
  h.dispatchKeydown({ key: 'Escape', defaultPrevented: false });
  assert.equal(h.sandbox.scrollY, 300);
  assert.equal(h.styleProps.get('--line-banner-offset'), '0px');
}

// 5. Fallback to synchronous execution when requestAnimationFrame is unavailable
{
  const h = createHarness({
    withRaf: false,
    banners: {
      'route-disruption-banner': { docTop: 68, height: 64 }
    }
  });
  h.app.enterActiveLineDesktop();
  assert.equal(h.styleProps.get('--line-banner-offset'), '76px');
  h.setScrollY(300);
  h.dispatchWindow('scroll');
  assert.equal(h.styleProps.get('--line-banner-offset'), '0px');
}

// 6. CSS removes vertical top transition lag on Leaflet top-left controls and route-source-badge
{
  const css = read('public/css/screens/line-desktop.css');
  const zoomRule = css.match(/#map-container\s+\.leaflet-top\.leaflet-left\s*\{[^}]*\}/);
  const badgeRule = css.match(/#map-container\s+\.route-source-badge\s*\{[^}]*\}/);
  assert.ok(zoomRule, 'Expected .leaflet-top.leaflet-left rule in line-desktop.css');
  assert.ok(badgeRule, 'Expected .route-source-badge rule in line-desktop.css');
  assert.match(zoomRule[0], /transition:\s*left\s+200ms\s+var\(--ease-out\);/);
  assert.doesNotMatch(zoomRule[0], /transition:[^;]*\btop\b/);
  assert.match(badgeRule[0], /transition:\s*left\s+200ms\s+var\(--ease-out\);/);
  assert.doesNotMatch(badgeRule[0], /transition:[^;]*\btop\b/);
}

console.log('line_desktop_scroll_offset_test: all assertions passed');
