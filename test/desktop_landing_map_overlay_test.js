/**
 * test/desktop_landing_map_overlay_test.js
 *
 * Regression tests for desktop (>= 960px) landing map stacking context,
 * Explore Map visibility + inert focus containment, and viewport resize cleanup:
 *  1. Desktop CSS flattens #landing-network-map-section and .network-map-frame
 *     out of stacking contexts, removes z-index from .app-main, and fixes only
 *     #network-map-container at z-index: 1 so HUD controls and the filter dialog
 *     stay above foreground cards and .app-footer.
 *  2. Desktop .landing-hero-card clears the top-right HUD pill row.
 *  3. Explore Map mode hides foreground sections with visibility: hidden (and
 *     clean visibility transitions) in CSS and toggles inert in JS, moving
 *     trapped focus to #network-map-fullscreen.
 *  4. Leaving the landing view (showActiveLineView) clears is-map-explore and
 *     restores inert = false on .app-footer and landing foreground sections.
 *  5. Resizing across 960px clears is-map-explore below 960px, clears
 *     is-pseudo-fullscreen above 960px, and clicking #network-map-fullscreen
 *     below 960px recovers even if a resize event was missed.
 */
'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

const css = (fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css')).replace(/\r\n/g, '\n');
const appJs = fl.readConcat(fl.MAIN_APP_CORE_FILES).replace(/\r\n/g, '\n');

const mediaBlock = (query) => {
  const blocks = [];
  let at = css.indexOf(`@media ${query} {`);
  while (at >= 0) {
    let depth = 0;
    for (let i = css.indexOf('{', at); i < css.length; i++) {
      if (css[i] === '{') depth++;
      else if (css[i] === '}' && --depth === 0) {
        blocks.push(css.slice(at, i + 1));
        break;
      }
    }
    at = css.indexOf(`@media ${query} {`, at + 1);
  }
  assert.ok(blocks.length > 0, `missing @media ${query}`);
  return blocks.join('\n');
};

const rule = (scope, selector) => {
  const re = new RegExp(`(^|\\n)\\s*${selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*\\{([^}]*)\\}`);
  const m = re.exec(scope);
  return m ? m[2] : null;
};

function extractMethod(src, signature) {
  const start = src.indexOf(signature);
  assert.ok(start >= 0, `missing method ${signature} in public/js/screens/main/`);
  const braceStart = src.indexOf('{', start);
  let depth = 0;
  let inSingle = false;
  let inDouble = false;
  let inTemplate = false;
  let inLineComment = false;
  let inBlockComment = false;
  let escaped = false;
  for (let i = braceStart; i < src.length; i++) {
    const ch = src[i];
    const next = src[i + 1];
    if (inLineComment) {
      if (ch === '\n') inLineComment = false;
      continue;
    }
    if (inBlockComment) {
      if (ch === '*' && next === '/') {
        inBlockComment = false;
        i++;
      }
      continue;
    }
    if (inSingle || inDouble || inTemplate) {
      if (escaped) {
        escaped = false;
        continue;
      }
      if (ch === '\\') {
        escaped = true;
        continue;
      }
      if (inSingle && ch === '\'') inSingle = false;
      else if (inDouble && ch === '"') inDouble = false;
      else if (inTemplate && ch === '`') inTemplate = false;
      continue;
    }
    if (ch === '/' && next === '/') {
      inLineComment = true;
      i++;
      continue;
    }
    if (ch === '/' && next === '*') {
      inBlockComment = true;
      i++;
      continue;
    }
    if (ch === '\'') { inSingle = true; continue; }
    if (ch === '"') { inDouble = true; continue; }
    if (ch === '`') { inTemplate = true; continue; }
    if (ch === '{') depth++;
    else if (ch === '}' && --depth === 0) {
      return src.slice(start, i + 1);
    }
  }
  throw new Error(`unterminated method ${signature}`);
}

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...names) { names.forEach((n) => set.add(n)); },
    remove(...names) { names.forEach((n) => set.delete(n)); },
    contains(name) { return set.has(name); },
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
    },
  };
}

function createHarness({ desktop = true } = {}) {
  let isDesktop = desktop;
  let activeElement = null;
  const docListeners = new Map();
  const mqListeners = [];
  let invalidateCount = 0;
  let wheelEnabled = true;

  function makeEl(id = '', classes = []) {
    const attrs = new Map();
    const listeners = new Map();
    const children = [];
    const el = {
      id,
      classList: makeClassList(classes),
      dataset: {},
      title: '',
      inert: false,
      children,
      focusCount: 0,
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      async dispatch(type, evt = {}) {
        for (const fn of (listeners.get(type) || [])) {
          await fn(evt);
        }
      },
      focus(opts) {
        this.focusCount++;
        this.lastFocusOpts = opts || null;
        activeElement = this;
      },
      contains(target) {
        if (target === this) return true;
        return children.some((c) => c.contains(target));
      },
      append(child) {
        children.push(child);
        return child;
      },
      closest() { return null; },
    };
    return el;
  }

  const body = makeEl('body', ['is-landing-view']);
  const landingView = makeEl('view-landing', ['page-view', 'active']);
  const activeLineView = makeEl('view-active-line', ['page-view']);
  const heroCard = makeEl('', ['landing-hero-card']);
  const heroInput = makeEl('landing-hero-search-input');
  heroCard.append(heroInput);
  const discoverySheet = makeEl('landing-discovery-sheet', ['landing-discovery-sheet']);
  const sheetBtn = makeEl('sheet-btn');
  discoverySheet.append(sheetBtn);
  const footer = makeEl('', ['app-footer']);
  const footerLink = makeEl('footer-link-home');
  footer.append(footerLink);
  const frame = makeEl('', ['network-map-frame']);
  const fullscreenBtn = makeEl('network-map-fullscreen', ['network-map-fullscreen-btn']);
  fullscreenBtn.closest = (sel) => (sel === '.network-map-frame' ? frame : null);

  const byId = new Map([
    ['view-landing', landingView],
    ['view-active-line', activeLineView],
    ['landing-discovery-sheet', discoverySheet],
    ['landing-hero-search-input', heroInput],
    ['network-map-fullscreen', fullscreenBtn],
  ]);
  const bySelector = new Map([
    ['#view-landing .landing-hero-card', heroCard],
    ['.landing-hero-card', heroCard],
    ['.landing-discovery-sheet', discoverySheet],
    ['.app-footer', footer],
  ]);

  const doc = {
    body,
    fullscreenEnabled: false,
    fullscreenElement: null,
    get activeElement() { return activeElement; },
    set activeElement(v) { activeElement = v; },
    getElementById(id) { return byId.get(id) || null; },
    querySelector(sel) { return bySelector.get(sel) || null; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatch(type, evt = {}) {
      for (const fn of (docListeners.get(type) || [])) fn(evt);
    },
  };

  const scrollCalls = [];
  const winListeners = new Map();
  const win = {
    ArriboI18n: { t: (k) => k },
    scrollY: 0,
    pageYOffset: 0,
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    dispatch(type, evt = {}) {
      for (const fn of (winListeners.get(type) || [])) fn(evt);
    },
    scrollTo(opts) { scrollCalls.push(opts); },
    matchMedia(query) {
      assert.equal(query, '(min-width: 960px)');
      return {
        get matches() { return isDesktop; },
        addEventListener(type, fn) {
          if (type === 'change') mqListeners.push(fn);
        },
      };
    },
  };

  const snippet = `
    class HarnessApp {
      constructor() {
        this.networkMap = {
          map: {
            scrollWheelZoom: {
              enable: () => { __hooks.setWheel(true); },
              disable: () => { __hooks.setWheel(false); },
            },
            invalidateSize: () => { __hooks.onInvalidate(); },
          },
        };
      }
      ensureViewModeControlsExist() {}
      pauseNetworkMap() {}
      ${extractMethod(appJs, '\n  showActiveLineView() {')}
      ${extractMethod(appJs, '\n  setLandingForegroundInert(')}
      ${extractMethod(appJs, '\n  _preferredScrollBehavior(')}
      ${extractMethod(appJs, '\n  scrollToLandingTop(')}
      ${extractMethod(appJs, '\n  setupNetworkMapFullscreen() {')}
      ${extractMethod(appJs, '\n  setupLandingMapCollapse() {')}
    }
    new HarnessApp();
  `;

  const app = vm.runInNewContext(snippet, {
    document: doc,
    window: win,
    requestAnimationFrame: (fn) => fn(),
    setTimeout,
    clearTimeout,
    Promise,
    __hooks: {
      onInvalidate: () => { invalidateCount++; },
      setWheel: (v) => { wheelEnabled = v; },
    },
  });

  return {
    app,
    body,
    doc,
    byId,
    heroCard,
    heroInput,
    discoverySheet,
    footer,
    frame,
    fullscreenBtn,
    scrollCalls,
    win,
    setDesktop(next) {
      isDesktop = next;
      for (const fn of mqListeners) fn({ matches: next });
    },
    getInvalidateCount: () => invalidateCount,
    isWheelEnabled: () => wheelEnabled,
  };
}

console.log('🧪 Testing desktop landing map stacking, focus containment, and resize cleanup...');

// 1. Desktop CSS stacking context flattening & hero clearance
{
  const desktop = mediaBlock('(min-width: 960px)');

  const appMain = rule(desktop, 'body.is-landing-view .app-main') || '';
  assert.ok(!/\bz-index\s*:/.test(appMain), 'desktop .app-main must not create a z-index stacking context');
  assert.ok(/pointer-events:\s*none/.test(appMain), 'desktop .app-main passes pointer events through to the map');

  const mapSection = rule(desktop, 'body.is-landing-view #landing-network-map-section') || '';
  assert.ok(/position:\s*static/.test(mapSection), '#landing-network-map-section is position: static on desktop');
  assert.ok(/pointer-events:\s*none/.test(mapSection), '#landing-network-map-section has pointer-events: none');
  assert.ok(!/position:\s*fixed/.test(mapSection) && !/\bz-index\s*:/.test(mapSection), '#landing-network-map-section must not be fixed or set z-index');

  const mapFrame = rule(desktop, 'body.is-landing-view .landing-network-map-section .network-map-frame') || '';
  assert.ok(/position:\s*static/.test(mapFrame), '.network-map-frame is position: static on desktop');
  assert.ok(/pointer-events:\s*none/.test(mapFrame), '.network-map-frame has pointer-events: none');

  const mapContainer = rule(desktop, 'body.is-landing-view #network-map-container') || '';
  assert.ok(/position:\s*fixed/.test(mapContainer), '#network-map-container is position: fixed on desktop');
  assert.ok(/top:\s*var\(--header-height\)/.test(mapContainer), '#network-map-container starts below --header-height');
  assert.ok(/right:\s*0/.test(mapContainer) && /bottom:\s*0/.test(mapContainer) && /left:\s*0/.test(mapContainer), '#network-map-container pins to viewport edges');
  assert.ok(/z-index:\s*1\b/.test(mapContainer), '#network-map-container stays behind foreground cards at z-index: 1');
  assert.ok(/pointer-events:\s*auto/.test(mapContainer), '#network-map-container remains interactive');

  const groupHeader = rule(desktop, 'body.is-landing-view .landing-network-map-section .landing-group-header') || '';
  const fsBtn = rule(desktop, 'body.is-landing-view .network-map-fullscreen-btn') || '';
  const legend = rule(desktop, 'body.is-landing-view .network-map-legend') || '';
  assert.ok(/z-index:\s*520\b/.test(groupHeader), '.landing-group-header floats at root z-index: 520');
  assert.ok(/z-index:\s*520\b/.test(fsBtn), '.network-map-fullscreen-btn floats at root z-index: 520');
  assert.ok(/pointer-events:\s*auto/.test(fsBtn), '.network-map-fullscreen-btn restores pointer-events: auto inside pointer-events: none frame');
  assert.ok(/z-index:\s*520\b/.test(legend), '.network-map-legend floats at root z-index: 520');

  const hero = rule(desktop, 'body.is-landing-view .landing-hero-card') || '';
  const marginMatch = /margin:\s*([0-9.]+)rem\s+auto\s+0/.exec(hero);
  assert.ok(marginMatch && Number(marginMatch[1]) >= 2.5, 'desktop .landing-hero-card top margin clears the top-right HUD pill row');

  ok('desktop CSS flattens map wrapper stacking and clears the top-right HUD pill row');
}

// 2. Explore Map CSS visibility: hidden and transition rules
{
  const desktop = mediaBlock('(min-width: 960px)');
  const heroBase = rule(desktop, 'body.is-landing-view .landing-hero-card') || '';
  const sheetBase = rule(desktop, 'body.is-landing-view .landing-discovery-sheet') || '';
  const footerBase = rule(desktop, 'body.is-landing-view .app-footer') || '';
  assert.ok(/visibility:\s*visible/.test(heroBase) && /visibility\s+0s/.test(heroBase), 'hero transitions visibility cleanly on reveal');
  assert.ok(/visibility:\s*visible/.test(sheetBase) && /visibility\s+0s/.test(sheetBase), 'discovery sheet transitions visibility cleanly on reveal');
  assert.ok(/visibility:\s*visible/.test(footerBase) && /visibility\s+0s/.test(footerBase), 'footer transitions visibility cleanly on reveal');

  const exploreHero = rule(desktop, 'body.is-landing-view.is-map-explore .landing-hero-card') || '';
  const exploreLower = rule(desktop, 'body.is-landing-view.is-map-explore .landing-discovery-sheet,\n  body.is-landing-view.is-map-explore .app-footer') || '';
  assert.ok(/visibility:\s*hidden/.test(exploreHero), 'Explore Map sets visibility: hidden on .landing-hero-card');
  assert.ok(/visibility:\s*hidden/.test(exploreLower), 'Explore Map sets visibility: hidden on .landing-discovery-sheet and .app-footer');

  ok('Explore Map CSS hides foreground containers with visibility: hidden and clean transitions');
}

// 3. JS behavior: inert focus containment, view switch cleanup, and resize cleanup
(async () => {
  const h = createHarness({ desktop: true });
  h.app.setupNetworkMapFullscreen();

  assert.equal(h.heroCard.inert, false);
  assert.equal(h.discoverySheet.inert, false);
  assert.equal(h.footer.inert, false);
  assert.equal(h.isWheelEnabled(), false, 'desktop landing background disables wheel zoom until Explore Map');

  // Focus inside hero before entering Explore Map mode
  h.heroInput.focus();
  assert.equal(h.doc.activeElement, h.heroInput);

  await h.fullscreenBtn.dispatch('click');
  assert.equal(h.body.classList.contains('is-map-explore'), true);
  assert.equal(h.fullscreenBtn.getAttribute('aria-pressed'), 'true');
  assert.equal(h.heroCard.inert, true, 'hero card becomes inert in Explore Map mode');
  assert.equal(h.discoverySheet.inert, true, 'discovery sheet becomes inert in Explore Map mode');
  assert.equal(h.footer.inert, true, 'footer becomes inert in Explore Map mode');
  assert.equal(h.doc.activeElement, h.fullscreenBtn, 'focus trapped inside newly inert hero moves to #network-map-fullscreen');
  assert.equal(h.isWheelEnabled(), true, 'Explore Map enables wheel zoom');
  ok('Explore Map sets inert on foreground sections and moves trapped focus to #network-map-fullscreen');

  // Switching away to active line view clears is-map-explore and inert on .app-footer
  h.app.showActiveLineView();
  assert.equal(h.body.classList.contains('is-landing-view'), false);
  assert.equal(h.body.classList.contains('is-map-explore'), false);
  assert.equal(h.heroCard.inert, false);
  assert.equal(h.discoverySheet.inert, false);
  assert.equal(h.footer.inert, false, 'switching to line view restores interactive .app-footer');
  ok('showActiveLineView clears is-map-explore and inert on foreground sections');

  // Return to landing view, re-enter Explore Map, then resize below 960px (mobile also uses floating Explore Map)
  h.body.classList.add('is-landing-view');
  await h.fullscreenBtn.dispatch('click');
  assert.equal(h.body.classList.contains('is-map-explore'), true);
  assert.equal(h.heroCard.inert, true);

  const beforeResizeInvalidates = h.getInvalidateCount();
  h.setDesktop(false);
  assert.equal(h.body.classList.contains('is-map-explore'), true, 'resizing below 960px preserves Explore Map on mobile landing');
  assert.equal(h.fullscreenBtn.getAttribute('aria-pressed'), 'true', 'aria-pressed stays true in mobile Explore Map');
  assert.equal(h.heroCard.inert, true);
  assert.equal(h.discoverySheet.inert, true);
  assert.equal(h.footer.inert, true);
  assert.ok(h.getInvalidateCount() > beforeResizeInvalidates, 'invalidateSize runs on desktop-to-mobile resize');
  ok('resizing below 960px preserves mobile Explore Map, inert, and triggers invalidateSize');

  // Exit mobile Explore Map cleanly
  await h.fullscreenBtn.dispatch('click');
  assert.equal(h.body.classList.contains('is-map-explore'), false, 'clicking fullscreen exits mobile Explore Map');
  assert.equal(h.fullscreenBtn.getAttribute('aria-pressed'), 'false');
  assert.equal(h.heroCard.inert, false);
  assert.equal(h.discoverySheet.inert, false);
  assert.equal(h.footer.inert, false);

  // Outside landing view, pseudo-fullscreen still works and clears cleanly when entering landing view
  h.body.classList.remove('is-landing-view');
  await h.fullscreenBtn.dispatch('click');
  assert.equal(h.frame.classList.contains('is-pseudo-fullscreen'), true);
  assert.equal(h.body.classList.contains('network-map-fullscreen-open'), true);
  assert.equal(h.fullscreenBtn.getAttribute('aria-pressed'), 'true');

  h.body.classList.add('is-landing-view');
  const beforeUpInvalidates = h.getInvalidateCount();
  h.setDesktop(true);
  assert.equal(h.frame.classList.contains('is-pseudo-fullscreen'), false, 'resizing on landing view leaves pseudo-fullscreen');
  assert.equal(h.body.classList.contains('network-map-fullscreen-open'), false);
  assert.equal(h.fullscreenBtn.getAttribute('aria-pressed'), 'false');
  assert.ok(h.getInvalidateCount() > beforeUpInvalidates, 'invalidateSize runs on mobile-to-desktop resize');
  ok('resizing on landing view clears pseudo-fullscreen cleanly');

  // Verify mobile (< 960px) CSS defines floating map, zoom offsets, map window peek, and 2-col line grid
  const mobile = mediaBlock('(max-width: 959px)');
  assert.ok(/position:\s*fixed/.test(rule(mobile, 'body.is-landing-view #network-map-container') || ''), 'mobile #network-map-container is fixed full-viewport');
  const mobileLandingVar = rule(mobile, 'body.is-landing-view') || '';
  assert.ok(/--mobile-landing-zoom-top:\s*280px/.test(mobileLandingVar), 'mobile body.is-landing-view defines --mobile-landing-zoom-top: 280px');
  const mobileZoom = rule(mobile, 'body.is-landing-view #network-map-container .leaflet-top.leaflet-left') || '';
  assert.ok(/top:\s*var\(--mobile-landing-zoom-top,\s*280px\)/.test(mobileZoom), 'mobile .leaflet-top.leaflet-left uses var(--mobile-landing-zoom-top, 280px)');
  assert.ok(/transition:\s*top\s+200ms\s+var\(--ease-out\)/.test(mobileZoom), 'mobile .leaflet-top.leaflet-left transitions top smoothly');
  const landscape = mediaBlock('(max-height: 500px) and (max-width: 959px)');
  const landscapeZoom = rule(landscape, 'body.is-landing-view #network-map-container .leaflet-top.leaflet-left') || '';
  assert.ok(/top:\s*var\(--mobile-landing-zoom-top,\s*280px\)/.test(landscapeZoom), 'mobile landscape .leaflet-top.leaflet-left uses var(--mobile-landing-zoom-top, 280px)');
  const reducedMotion = mediaBlock('(prefers-reduced-motion: reduce)');
  assert.ok(/transition:\s*none\s*!important/.test(reducedMotion), 'unified prefers-reduced-motion policy disables .leaflet-top.leaflet-left transition');
  const mobileExploreZoom = rule(mobile, 'body.is-landing-view.is-map-explore #network-map-container .leaflet-top.leaflet-left') || '';
  assert.ok(/top:\s*auto/.test(mobileExploreZoom) && /bottom:\s*24px/.test(mobileExploreZoom), 'mobile Explore Map pins .leaflet-top.leaflet-left near the bottom');
  const mobileMapWindow = rule(mobile, 'body.is-landing-view .landing-map-window') || '';
  const mobileMapWindowSubtract = /height:\s*clamp\([^,]+,\s*calc\(100dvh\s*-\s*(\d+)px\)/.exec(mobileMapWindow);
  assert.ok(mobileMapWindowSubtract && Number(mobileMapWindowSubtract[1]) >= 450, 'mobile .landing-map-window uses clamp() with enough subtraction for discovery sheet peek');
  assert.ok(/grid-template-columns:\s*1fr\b/.test(rule(mobile, 'body.is-landing-view .landing-lines-grid') || ''), 'mobile .landing-lines-grid uses 1-column grid so titles stay readable');
  const lineOperator = rule(css, '.landing-line-operator') || '';
  assert.ok(/display:\s*block/.test(lineOperator) && !/display:\s*flex/.test(lineOperator), '.landing-line-operator uses block layout for ellipsis truncation');
  assert.ok(/white-space:\s*nowrap/.test(lineOperator) && /overflow:\s*hidden/.test(lineOperator) && /text-overflow:\s*ellipsis/.test(lineOperator), '.landing-line-operator keeps nowrap, hidden overflow, and ellipsis');
  ok('mobile CSS (< 960px) defines floating map, zoom offsets, sheet peek window, 2-column line grid, and block operator ellipsis');

  // Verify upward overscroll at scrollY <= 0 removes is-map-collapsed without stealing focus
  h.app.setupLandingMapCollapse();
  h.body.classList.add('is-landing-view', 'is-map-collapsed');
  h.win.scrollY = 0;
  h.doc.activeElement = h.footer;
  h.win.dispatch('wheel', { deltaY: -60 });
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'upward wheel at top removes is-map-collapsed');
  assert.equal(h.doc.activeElement, h.footer, 'upward overscroll expand does not steal focus');

  h.body.classList.add('is-map-collapsed');
  h.win.dispatch('touchstart', { touches: [{ clientY: 100 }] });
  h.win.dispatch('touchmove', { touches: [{ clientY: 140 }] });
  h.win.dispatch('touchend');
  assert.equal(h.body.classList.contains('is-map-collapsed'), false, 'upward overscroll touch at top removes is-map-collapsed');
  assert.equal(h.doc.activeElement, h.footer, 'touch overscroll expand does not steal focus');
  ok('upward overscroll at top removes is-map-collapsed without stealing focus');


  // 4. Explore Map Escape ordering (Filter modal & Settings popover) and showActiveLineView Filter cleanup
  {
    let activeEl = null;
    const docListeners = new Map();

    function makeNode(tag, id = '', classes = []) {
      const attrs = new Map();
      const nodeListeners = new Map();
      const children = [];
      const node = {
        tagName: tag.toUpperCase(),
        id,
        className: classes.join(' '),
        classList: makeClassList(classes),
        dataset: {},
        title: '',
        inert: false,
        hidden: false,
        disabled: false,
        isConnected: true,
        parentElement: null,
        children,
        focusCount: 0,
        setAttribute(k, v) { attrs.set(k, String(v)); },
        getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
        hasAttribute(k) { return attrs.has(k); },
        removeAttribute(k) { attrs.delete(k); },
        addEventListener(type, fn) {
          if (!nodeListeners.has(type)) nodeListeners.set(type, []);
          nodeListeners.get(type).push(fn);
        },
        async dispatch(type, evt = {}) {
          const event = {
            type,
            target: node,
            defaultPrevented: false,
            stopped: false,
            preventDefault() { this.defaultPrevented = true; },
            stopPropagation() { this.stopped = true; },
            ...evt,
          };
          for (const fn of [...(nodeListeners.get(type) || [])]) {
            await fn(event);
          }
          return event;
        },
        focus() {
          this.focusCount++;
          activeEl = this;
        },
        contains(target) {
          if (target === this) return true;
          return children.some((c) => c.contains(target));
        },
        appendChild(child) {
          child.parentElement = this;
          children.push(child);
          return child;
        },
        hasChildNodes() { return children.length > 0; },
        querySelectorAll() {
          const out = [];
          const walk = (n) => {
            for (const c of n.children) {
              if (!c.disabled && !c.hidden && (c.tagName === 'BUTTON' || c.tagName === 'INPUT')) out.push(c);
              walk(c);
            }
          };
          walk(this);
          return out;
        },
        querySelector(sel) {
          if (sel.startsWith('#')) {
            const targetId = sel.slice(1);
            const find = (n) => {
              for (const c of n.children) {
                if (c.id === targetId) return c;
                const hit = find(c);
                if (hit) return hit;
              }
              return null;
            };
            return find(this);
          }
          return this.querySelectorAll(sel)[0] || null;
        },
        closest() { return null; },
      };
      return node;
    }

    const body = makeNode('BODY', 'body', ['is-landing-view']);
    const header = makeNode('HEADER');
    const settingsWrap = makeNode('DIV', 'header-settings-wrap');
    const settingsBtn = makeNode('BUTTON', 'btn-header-settings');
    settingsBtn.setAttribute('aria-expanded', 'false');
    const settingsMenu = makeNode('DIV', 'header-settings-menu');
    settingsMenu.hidden = true;
    settingsWrap.appendChild(settingsBtn);
    settingsWrap.appendChild(settingsMenu);
    header.appendChild(settingsWrap);

    const main = makeNode('MAIN', 'main-content', ['app-main']);
    const landingView = makeNode('DIV', 'view-landing', ['page-view', 'active']);
    const activeLineView = makeNode('DIV', 'view-active-line', ['page-view']);
    const heroCard = makeNode('DIV', '', ['landing-hero-card']);
    const discoverySheet = makeNode('DIV', 'landing-discovery-sheet', ['landing-discovery-sheet']);
    const frame = makeNode('DIV', '', ['network-map-frame']);
    const fullscreenBtn = makeNode('BUTTON', 'network-map-fullscreen', ['network-map-fullscreen-btn']);
    fullscreenBtn.closest = (sel) => (sel === '.network-map-frame' ? frame : null);

    const filterWrap = makeNode('DIV', 'network-map-filter-wrap');
    const filterBtn = makeNode('BUTTON', 'network-map-filter-btn');
    filterBtn.setAttribute('aria-expanded', 'false');
    const filterCount = makeNode('SPAN', 'network-map-filter-count');
    filterWrap.appendChild(filterBtn);
    filterWrap.appendChild(filterCount);

    landingView.appendChild(heroCard);
    landingView.appendChild(discoverySheet);
    landingView.appendChild(filterWrap);
    landingView.appendChild(frame);
    frame.appendChild(fullscreenBtn);
    main.appendChild(landingView);
    main.appendChild(activeLineView);

    const filterModal = makeNode('DIV', 'network-map-filter-modal');
    filterModal.hidden = true;
    const filterBackdrop = makeNode('DIV', 'network-map-filter-backdrop');
    filterBackdrop.hidden = true;
    const filterMenu = makeNode('DIV', 'network-map-filter-menu');
    filterMenu.hidden = true;
    const filterReset = makeNode('BUTTON', 'network-map-filter-reset');
    filterReset.hidden = true;
    const filterClose = makeNode('BUTTON', 'network-map-filter-close');
    const filterSearch = makeNode('INPUT', 'network-map-filter-search');
    const modesEl = makeNode('DIV', 'network-map-filter-modes');
    const opsEl = makeNode('DIV', 'network-map-filter-ops');
    const linesEl = makeNode('DIV', 'network-map-filter-lines');
    const modesSec = makeNode('DIV', 'network-map-filter-modes-section');
    const opsSec = makeNode('DIV', 'network-map-filter-ops-section');
    const linesSec = makeNode('DIV', 'network-map-filter-lines-section');
    const emptyEl = makeNode('DIV', 'network-map-filter-empty');
    filterMenu.appendChild(filterReset);
    filterMenu.appendChild(filterClose);
    filterMenu.appendChild(filterSearch);
    modesSec.appendChild(modesEl);
    opsSec.appendChild(opsEl);
    linesSec.appendChild(linesEl);
    filterMenu.appendChild(modesSec);
    filterMenu.appendChild(opsSec);
    filterMenu.appendChild(linesSec);
    filterMenu.appendChild(emptyEl);
    filterModal.appendChild(filterBackdrop);
    filterModal.appendChild(filterMenu);

    const footer = makeNode('FOOTER', '', ['app-footer']);
    for (const el of [header, main, filterModal, footer]) {
      body.appendChild(el);
    }

    const bySelector = new Map([
      ['#view-landing .landing-hero-card', heroCard],
      ['.landing-hero-card', heroCard],
      ['.landing-discovery-sheet', discoverySheet],
      ['.app-footer', footer],
    ]);

    const doc = {
      body,
      documentElement: makeNode('HTML'),
      fullscreenEnabled: false,
      fullscreenElement: null,
      get activeElement() { return activeEl; },
      set activeElement(v) { activeEl = v; },
      createElement(tag) { return makeNode(tag); },
      getElementById(id) { return body.querySelector(`#${id}`); },
      querySelector(sel) { return bySelector.get(sel) || body.querySelector(sel); },
      addEventListener(type, fn, capture = false) {
        if (!docListeners.has(type)) docListeners.set(type, []);
        docListeners.get(type).push({ fn, capture: Boolean(capture) });
      },
      removeEventListener(type, fn, capture = false) {
        const arr = docListeners.get(type);
        if (!arr) return;
        const idx = arr.findIndex((item) => item.fn === fn && item.capture === Boolean(capture));
        if (idx !== -1) arr.splice(idx, 1);
      },
      dispatch(type, evt = {}) {
        const event = {
          type,
          defaultPrevented: false,
          stopped: false,
          preventDefault() { this.defaultPrevented = true; },
          stopPropagation() { this.stopped = true; },
          ...evt,
        };
        const arr = [...(docListeners.get(type) || [])];
        for (const item of arr.filter((x) => x.capture)) item.fn(event);
        for (const item of arr.filter((x) => !x.capture)) item.fn(event);
        return event;
      },
    };

    const sandbox = {
      window: null,
      document: doc,
      navigator: { onLine: true },
      ArriboI18n: { t: (k) => k },
      AbortController,
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      matchMedia: () => ({ matches: true, addEventListener() {} }),
      addEventListener() {},
      removeEventListener() {},
      requestAnimationFrame: (fn) => fn(),
      cancelAnimationFrame() {},
      setTimeout, clearTimeout, encodeURIComponent,
      console, Map, Set, Array, Object, String, Number, Boolean, RegExp, Math, Date, JSON, Promise, Error, isNaN, parseInt, parseFloat,
    };
    sandbox.window = sandbox;
    sandbox.globalThis = sandbox;
    vm.createContext(sandbox);
    fl.loadSharedUtils(sandbox);
    fl.loadMainApp(sandbox);
    vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

    sandbox.TransitUtils.initHeaderSettingsMenu();
    const app = Object.create(sandbox.__TransitApp.prototype);
    app.networkMap = { map: { scrollWheelZoom: { enable() {}, disable() {} }, invalidateSize() {} } };
    app.networkMapUserFilter = { hiddenModes: new Set(), hiddenOps: new Set(), onlyLines: new Set() };
    app.ensureViewModeControlsExist = () => {};
    app.pauseNetworkMap = () => {};
    app.renderNetworkMapFilterBody = () => {};
    app.saveNetworkMapFilter = () => {};
    app.updateNetworkMapBadge = () => {};
    app.setupNetworkMapFullscreen();
    app.renderNetworkMapFilter();

    // 4a. Enter Explore Map -> open Filter modal -> first Escape closes Filter only; second Escape exits Explore Map
    await fullscreenBtn.dispatch('click');
    assert.equal(body.classList.contains('is-map-explore'), true, 'entered Explore Map');

    filterBtn.focus();
    await filterBtn.dispatch('click');
    assert.equal(filterMenu.hidden, false, 'Filter opens inside Explore Map');
    assert.equal(doc.activeElement, filterSearch, 'focus moves into Filter search');

    doc.dispatch('keydown', { key: 'Escape' });
    assert.equal(filterMenu.hidden, true, 'first Escape closes Filter modal');
    assert.equal(body.classList.contains('network-map-filter-open'), false, 'first Escape removes body.network-map-filter-open');
    assert.equal(body.classList.contains('is-map-explore'), true, 'first Escape keeps Explore Map active');
    assert.equal(doc.activeElement, filterBtn, 'first Escape restores focus to #network-map-filter-btn, not #network-map-fullscreen');

    doc.dispatch('keydown', { key: 'Escape' });
    assert.equal(body.classList.contains('is-map-explore'), false, 'second Escape exits Explore Map');
    assert.equal(doc.activeElement, fullscreenBtn, 'second Escape restores focus to #network-map-fullscreen');

    // 4b. Enter Explore Map -> open Settings -> first Escape closes Settings only; second Escape exits Explore Map
    await fullscreenBtn.dispatch('click');
    assert.equal(body.classList.contains('is-map-explore'), true, 're-entered Explore Map');

    settingsBtn.focus();
    await settingsBtn.dispatch('click');
    assert.equal(settingsMenu.hidden, false, 'Settings opens inside Explore Map');

    doc.dispatch('keydown', { key: 'Escape' });
    assert.equal(settingsMenu.hidden, true, 'first Escape closes Settings popover');
    assert.equal(body.classList.contains('is-map-explore'), true, 'first Escape keeps Explore Map active when Settings closes');
    assert.equal(doc.activeElement, settingsBtn, 'first Escape restores focus to #btn-header-settings');

    doc.dispatch('keydown', { key: 'Escape' });
    assert.equal(body.classList.contains('is-map-explore'), false, 'second Escape exits Explore Map after Settings closed');
    assert.equal(doc.activeElement, fullscreenBtn, 'second Escape restores focus to #network-map-fullscreen');

    // 4c. showActiveLineView() while Filter modal is open (even inside Explore Map) closes Filter, clears scroll-lock & inert
    await fullscreenBtn.dispatch('click');
    await filterBtn.dispatch('click');
    assert.equal(body.classList.contains('network-map-filter-open'), true, 'precondition: Filter scroll-lock active');
    assert.equal(sandbox.TransitUtils.ModalFocusManager.isOpen(), true, 'precondition: ModalFocusManager open');

    app.showActiveLineView();
    assert.equal(filterModal.hidden, true, 'showActiveLineView hides #network-map-filter-modal');
    assert.equal(filterMenu.hidden, true, 'showActiveLineView hides #network-map-filter-menu');
    assert.equal(filterBackdrop.hidden, true, 'showActiveLineView hides #network-map-filter-backdrop');
    assert.equal(body.classList.contains('network-map-filter-open'), false, 'showActiveLineView removes body.network-map-filter-open');
    assert.equal(filterBtn.getAttribute('aria-expanded'), 'false', 'showActiveLineView resets filter aria-expanded');
    assert.equal(sandbox.TransitUtils.ModalFocusManager.isOpen(), false, 'showActiveLineView releases ModalFocusManager');
    assert.equal(header.inert, false, 'showActiveLineView restores header inert');
    assert.equal(main.inert, false, 'showActiveLineView restores main inert');
    assert.equal(footer.inert, false, 'showActiveLineView restores footer inert even when leaving Explore Map + Filter');
    assert.equal(heroCard.inert, false, 'showActiveLineView restores heroCard inert');
    assert.equal(discoverySheet.inert, false, 'showActiveLineView restores discoverySheet inert');
    ok('Explore Map Escape ordering (Filter & Settings) and showActiveLineView Filter cleanup verified');
  }

  // ── 5. syncMobileLandingZoomTop() dynamic offset & cleanup ────────────
  {
    const makeEl = (id, classes = []) => {
      const attrs = new Map();
      const listeners = new Map();
      return {
        id,
        dataset: {},
        textContent: '',
        classList: makeClassList(classes),
        setAttribute: (k, v) => attrs.set(k, String(v)),
        getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
        removeAttribute: (k) => attrs.delete(k),
        addEventListener: (t, fn) => {
          if (!listeners.has(t)) listeners.set(t, []);
          listeners.get(t).push(fn);
        },
        dispatch: (t, evt = {}) => Promise.all((listeners.get(t) || []).map((fn) => fn(evt))),
      };
    };
    const body = makeEl('body', ['is-landing-view']);
    let headerRect = { top: 260, bottom: 294.2, height: 34.2 };
    const mapRect = { top: 56, bottom: 800, height: 744 };
    const mapProps = new Map();
    const mapContainer = Object.assign(makeEl('network-map-container'), {
      style: {
        setProperty: (k, v) => mapProps.set(k, String(v)),
        removeProperty: (k) => mapProps.delete(k),
        getPropertyValue: (k) => mapProps.get(k) || '',
      },
      getBoundingClientRect: () => mapRect,
    });
    const heroCard = makeEl('hero');
    const groupHeader = Object.assign(makeEl('group-header'), {
      getBoundingClientRect: () => headerRect,
    });
    const fleetPill = makeEl('network-map-fleet-pill');
    const fleetBadge = makeEl('network-map-fleet-badge');
    const fleetFull = makeEl('network-map-fleet-full');
    const fleetCompact = makeEl('network-map-fleet-compact');
    const frame = makeEl('frame');
    const fullscreenBtn = Object.assign(makeEl('network-map-fullscreen'), {
      closest: (sel) => (sel === '.network-map-frame' ? frame : null),
    });

    const byId = new Map([
      ['network-map-container', mapContainer],
      ['network-map-fleet-pill', fleetPill],
      ['network-map-fleet-badge', fleetBadge],
      ['network-map-fleet-full', fleetFull],
      ['network-map-fleet-compact', fleetCompact],
      ['network-map-fullscreen', fullscreenBtn],
    ]);
    const doc = {
      body,
      fullscreenEnabled: false,
      fullscreenElement: null,
      activeElement: null,
      getElementById: (id) => byId.get(id) || null,
      querySelector: (sel) => {
        if (sel === '.landing-hero-card') return heroCard;
        if (sel === '.landing-network-map-section .landing-group-header') return groupHeader;
        return null;
      },
      addEventListener: () => {},
    };

    let isDesktop = false;
    const mqListeners = [];
    const winListeners = new Map();
    const win = {
      scrollY: 0,
      matchMedia: (q) => ({
        matches: q === '(min-width: 960px)' ? isDesktop : !isDesktop,
        addEventListener: (type, fn) => { if (type === 'change') mqListeners.push(fn); },
      }),
      addEventListener: (type, fn) => {
        if (!winListeners.has(type)) winListeners.set(type, []);
        winListeners.get(type).push(fn);
      },
      dispatch: (type, evt = {}) => { for (const fn of winListeners.get(type) || []) fn(evt); },
      TransitUtils: { t: (k, vars) => (vars ? `${k}:${JSON.stringify(vars)}` : k) },
    };

    const rafQueue = [];
    const flushRaf = () => {
      while (rafQueue.length) {
        const fn = rafQueue.shift();
        fn();
      }
    };
    const observed = [];
    let roCallback = null;
    class FakeResizeObserver {
      constructor(cb) { roCallback = cb; }
      observe(el) { observed.push(el); }
      disconnect() {}
    }

    const snippet = `
      class ZoomApp {
        constructor() {
          this.networkMap = {
            lineFilter: 'all',
            fleetCounts: () => ({ live: 120, estimated: 45, total: 165 }),
            trainCounts: () => ({ total: 12, inView: true, stale: 0 }),
            map: { invalidateSize: () => {} },
          };
        }
        setLandingForegroundInert() {}
        ${extractMethod(appJs, '\n  syncMobileLandingZoomTop() {')}
        ${extractMethod(appJs, '\n  setupNetworkMapFullscreen() {')}
        ${extractMethod(appJs, '\n  setupLandingMapCollapse() {')}
        ${extractMethod(appJs, '\n  updateNetworkMapBadge() {')}
      }
      new ZoomApp();
    `;
    const app = vm.runInNewContext(snippet, {
      document: doc,
      window: win,
      requestAnimationFrame: (fn) => rafQueue.push(fn),
      ResizeObserver: FakeResizeObserver,
      setTimeout,
      clearTimeout,
      Promise,
    });

    app.setupNetworkMapFullscreen();
    assert.equal(rafQueue.length >= 1, true, 'syncMobileLandingZoomTop batches work inside requestAnimationFrame');
    flushRaf();
    // Math.ceil(Math.max(0, 294.2 - 56) + 10) = Math.ceil(248.2) = 249px
    assert.equal(mapProps.get('--mobile-landing-zoom-top'), '249px', 'initial mobile preview computes ceil(header.bottom - map.top + 10)');
    assert.deepEqual(observed, [heroCard, groupHeader], 'ResizeObserver observes .landing-hero-card and .landing-group-header');

    // Expanding fleet pill increases header height and updates offset in next RAF
    headerRect = { top: 260, bottom: 326.6, height: 66.6 };
    fleetPill.dispatch('click');
    assert.equal(fleetPill.classList.contains('is-expanded'), true, 'fleet pill expands on mobile tap');
    flushRaf();
    // Math.ceil(Math.max(0, 326.6 - 56) + 10) = Math.ceil(280.6) = 281px
    assert.equal(mapProps.get('--mobile-landing-zoom-top'), '281px', 'fleet pill expansion updates --mobile-landing-zoom-top');

    // ResizeObserver callback triggers resync when hero wraps
    headerRect = { top: 292, bottom: 358.1, height: 66.1 };
    roCallback();
    flushRaf();
    assert.equal(mapProps.get('--mobile-landing-zoom-top'), '313px', 'ResizeObserver updates --mobile-landing-zoom-top on hero wrap');

    // updateNetworkMapBadge triggers resync
    headerRect = { top: 292, bottom: 370.4, height: 78.4 };
    app.updateNetworkMapBadge();
    flushRaf();
    assert.equal(mapProps.get('--mobile-landing-zoom-top'), '325px', 'updateNetworkMapBadge updates --mobile-landing-zoom-top');

    // Entering Explore Map removes --mobile-landing-zoom-top
    await fullscreenBtn.dispatch('click');
    flushRaf();
    assert.equal(body.classList.contains('is-map-explore'), true, 'entered Explore Map');
    assert.equal(mapProps.has('--mobile-landing-zoom-top'), false, 'entering is-map-explore clears --mobile-landing-zoom-top');

    // Exiting Explore Map restores --mobile-landing-zoom-top
    await fullscreenBtn.dispatch('click');
    flushRaf();
    assert.equal(mapProps.get('--mobile-landing-zoom-top'), '325px', 'exiting is-map-explore restores --mobile-landing-zoom-top');

    // Switching to desktop (>= 960px) clears --mobile-landing-zoom-top
    isDesktop = true;
    for (const fn of mqListeners) fn({ matches: true });
    flushRaf();
    assert.equal(mapProps.has('--mobile-landing-zoom-top'), false, 'switching to (min-width: 960px) clears --mobile-landing-zoom-top');

    // Returning to mobile restores --mobile-landing-zoom-top, then leaving is-landing-view clears it
    isDesktop = false;
    for (const fn of mqListeners) fn({ matches: false });
    flushRaf();
    assert.equal(mapProps.get('--mobile-landing-zoom-top'), '325px', 'returning to mobile restores --mobile-landing-zoom-top');
    body.classList.remove('is-landing-view');
    app._syncNetworkMapFullscreen();
    flushRaf();
    assert.equal(mapProps.has('--mobile-landing-zoom-top'), false, 'leaving body.is-landing-view clears --mobile-landing-zoom-top');
    ok('syncMobileLandingZoomTop() measures header height in RAF, reacts to pill/ResizeObserver/badge updates, and clears on explore/desktop/active-line');
  }

  console.log('🎉 ALL DESKTOP & MOBILE LANDING MAP OVERLAY ASSERTIONS PASSED!');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
