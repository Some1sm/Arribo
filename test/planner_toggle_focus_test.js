/**
 * test/planner_toggle_focus_test.js
 *
 * Regression tests for PlannerPageApp.toggleSearchForm and the desktop resize
 * listener in public/js/screens/planner/planner-core.js:
 *  - Expanding from #btn-trip-edit or #btn-expand-search displays #plan-search-form
 *    first, moves focus to #page-planner-origin, and then hides #plan-trip-summary.
 *  - Collapsing on mobile (innerWidth <= 768) with itineraries from inside
 *    #plan-search-form (#btn-page-planner-search or inputs) displays
 *    #plan-trip-summary first, moves focus to #btn-trip-edit, and then hides
 *    #plan-search-form.
 *  - Falls back to #btn-expand-search and ModalFocusManager.getFocusable when
 *    preferred targets are missing or disabled.
 *  - Does not steal focus when document.activeElement is document.body or outside
 *    the container being hidden (e.g. automatic checkUrlParams search) or on
 *    desktop viewports when focus stays in the visible form.
 *  - Relocates focus from #plan-trip-summary to #page-planner-origin on desktop
 *    fallback (toggleSearchForm(false) with innerWidth > 768) and desktop resize.
 */
'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function createPlannerMockEnv(options = {}) {
  const windowListeners = new Map();
  const docListeners = new Map();
  let activeElement = null;
  const focusTimeline = [];

  function matchesFocusable(el) {
    if (el.disabled || el.hidden) return false;
    const tag = el.tagName;
    if (tag === 'BUTTON' || tag === 'INPUT' || tag === 'SELECT' || tag === 'TEXTAREA') return true;
    if (tag === 'A' && el.hasAttribute('href')) return true;
    const ti = el.getAttribute('tabindex');
    if (ti !== null && ti !== '-1') return true;
    return false;
  }

  function isElementHiddenByDisplay(el) {
    let cur = el;
    while (cur) {
      if (cur.style && cur.style.display === 'none') return true;
      cur = cur.parentElement;
    }
    return false;
  }

  function makeNode(tagName, id = '', extra = {}) {
    const attrs = new Map();
    const classes = new Set();
    const children = [];
    const style = { display: '' };

    const node = {
      tagName: tagName.toUpperCase(),
      id,
      className: '',
      textContent: '',
      value: '',
      parentElement: null,
      children,
      style,
      inert: false,
      hidden: false,
      disabled: false,
      isConnected: true,
      focusCount: 0,
      focus() {
        this.focusCount++;
        focusTimeline.push({
          event: 'focus',
          id: this.id,
          hiddenByDisplay: isElementHiddenByDisplay(this)
        });
        // Mirror browser behavior: focusing an element inside display:none fails.
        if (!isElementHiddenByDisplay(this)) {
          activeElement = this;
        }
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      hasAttribute(k) { return attrs.has(k); },
      closest(sel) {
        if (sel === '[hidden], [inert]') {
          let cur = this;
          while (cur) {
            if (cur.hidden || cur.inert) return cur;
            cur = cur.parentElement;
          }
        }
        return null;
      },
      contains(target) {
        if (target === this) return true;
        return children.some(c => c.contains(target));
      },
      getClientRects() {
        return isElementHiddenByDisplay(this) ? [] : [{ width: 100, height: 32 }];
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = (n) => {
          for (const c of n.children) {
            if (matchesFocusable(c, sel)) out.push(c);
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
      appendChild(child) {
        child.parentElement = this;
        children.push(child);
        return child;
      },
      removeChild(child) {
        const idx = children.indexOf(child);
        if (idx !== -1) {
          children.splice(idx, 1);
          child.parentElement = null;
          child.isConnected = false;
        }
        return child;
      },
      classList: {
        add(...cs) { cs.forEach(c => classes.add(c)); },
        remove(...cs) { cs.forEach(c => classes.delete(c)); },
        contains(c) { return classes.has(c); },
        toggle(c, force) {
          if (typeof force === 'boolean') {
            if (force) classes.add(c);
            else classes.delete(c);
            return force;
          }
          if (classes.has(c)) { classes.delete(c); return false; }
          classes.add(c);
          return true;
        }
      },
      addEventListener() {},
      ...extra
    };

    // Track display mutations to assert display-before-focus and focus-before-hide ordering.
    // Also mirror browser behavior: hiding the ancestor of activeElement drops focus to body.
    let displayVal = '';
    Object.defineProperty(style, 'display', {
      get() { return displayVal; },
      set(v) {
        displayVal = String(v);
        focusTimeline.push({ event: 'display', id: node.id, display: displayVal });
        if (displayVal === 'none' && activeElement && node.contains(activeElement)) {
          activeElement = body;
        }
      },
      enumerable: true,
      configurable: true
    });

    return node;
  }

  const body = makeNode('BODY', 'body');
  const documentElement = makeNode('HTML', 'html');
  activeElement = body;

  const headerBtn = makeNode('BUTTON', 'header-outside-btn');
  const summary = makeNode('DIV', 'plan-trip-summary');
  const btnExpandSearch = makeNode('BUTTON', 'btn-expand-search');
  const btnTripEdit = makeNode('BUTTON', 'btn-trip-edit');
  summary.appendChild(btnExpandSearch);
  summary.appendChild(btnTripEdit);

  const form = makeNode('DIV', 'plan-search-form');
  const originInput = makeNode('INPUT', 'page-planner-origin');
  const gpsBtn = makeNode('BUTTON', 'btn-page-planner-gps');
  const destInput = makeNode('INPUT', 'page-planner-dest');
  const searchBtn = makeNode('BUTTON', 'btn-page-planner-search');
  form.appendChild(originInput);
  form.appendChild(gpsBtn);
  form.appendChild(destInput);
  form.appendChild(searchBtn);

  const sidebar = makeNode('DIV', 'plan-sidebar');
  body.appendChild(headerBtn);
  body.appendChild(summary);
  body.appendChild(form);
  body.appendChild(sidebar);

  const document = {
    body,
    documentElement,
    readyState: 'complete',
    get activeElement() { return activeElement; },
    set activeElement(v) { activeElement = v; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, new Set());
      docListeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      docListeners.get(type)?.delete(fn);
    },
    createElement(tag) {
      return makeNode(tag);
    },
    getElementById(id) {
      return body.querySelector(`#${id}`);
    },
    querySelector(sel) {
      return body.querySelector(sel);
    }
  };

  const sandbox = {
    window: null,
    document,
    innerWidth: options.innerWidth ?? 390,
    innerHeight: options.innerHeight,
    location: { search: '' },
    navigator: { onLine: true },
    URLSearchParams,
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    getComputedStyle(el) {
      return {
        display: isElementHiddenByDisplay(el) ? 'none' : (el.style.display || 'block'),
        visibility: 'visible'
      };
    },
    addEventListener(type, fn) {
      if (!windowListeners.has(type)) windowListeners.set(type, new Set());
      windowListeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      windowListeners.get(type)?.delete(fn);
    },
    dispatchWindowEvent(type) {
      for (const fn of [...(windowListeners.get(type) || [])]) fn();
    },
    requestAnimationFrame(fn) { fn(); return 1; },
    cancelAnimationFrame() {},
    setTimeout, clearTimeout,
    console, Map, Set, Array, Object, String, Number, Boolean, RegExp, Math, Date, JSON, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext(['public/js/screens/planner/planner-core.js'], sandbox);

  const app = Object.create(sandbox.PlannerPageApp.prototype);
  app.currentItineraries = [];
  app.currentSheetState = 'split';
  app.mapController = null;

  return {
    sandbox,
    document,
    body,
    app,
    focusTimeline,
    makeNode,
    nodes: {
      headerBtn,
      summary,
      btnExpandSearch,
      btnTripEdit,
      form,
      originInput,
      gpsBtn,
      destInput,
      searchBtn,
      sidebar
    }
  };
}

console.log('🧪 Testing PlannerPageApp.toggleSearchForm focus relocation...');

// 1. Expanding from #btn-trip-edit moves focus to #page-planner-origin before hiding #plan-trip-summary
{
  const env = createPlannerMockEnv({ innerWidth: 390 });
  const { app, document, focusTimeline, nodes } = env;
  nodes.summary.style.display = 'flex';
  nodes.form.style.display = 'none';
  nodes.btnTripEdit.focus();
  focusTimeline.length = 0;

  app.toggleSearchForm(true);

  assert.equal(nodes.form.style.display, 'block', 'search form is shown on expand');
  assert.equal(nodes.summary.style.display, 'none', 'trip summary is hidden on expand');
  assert.equal(document.activeElement, nodes.originInput, 'focus moves from #btn-trip-edit to #page-planner-origin');
  assert.equal(app.currentSheetState, 'expanded', 'mobile sheet expands when search form opens');

  const showFormIdx = focusTimeline.findIndex(e => e.event === 'display' && e.id === 'plan-search-form' && e.display === 'block');
  const focusOriginIdx = focusTimeline.findIndex(e => e.event === 'focus' && e.id === 'page-planner-origin');
  const hideSummaryIdx = focusTimeline.findIndex(e => e.event === 'display' && e.id === 'plan-trip-summary' && e.display === 'none');
  assert.ok(showFormIdx !== -1 && focusOriginIdx > showFormIdx && hideSummaryIdx > focusOriginIdx,
    'display order is show form -> focus origin -> hide summary');
  ok('expand from #btn-trip-edit displays form, focuses #page-planner-origin, then hides summary');
}

// 2. Expanding from #btn-expand-search moves focus to #page-planner-origin
{
  const env = createPlannerMockEnv({ innerWidth: 390 });
  const { app, document, nodes } = env;
  nodes.summary.style.display = 'flex';
  nodes.form.style.display = 'none';
  nodes.btnExpandSearch.focus();

  app.toggleSearchForm(true);

  assert.equal(document.activeElement, nodes.originInput, 'focus moves from #btn-expand-search to #page-planner-origin');
  ok('expand from #btn-expand-search relocates focus to #page-planner-origin');
}

// 3. Mobile collapse with itineraries from #btn-page-planner-search moves focus to #btn-trip-edit
{
  const env = createPlannerMockEnv({ innerWidth: 390 });
  const { app, document, focusTimeline, nodes } = env;
  app.currentItineraries = [{ durationSec: 900 }];
  nodes.summary.style.display = 'none';
  nodes.form.style.display = 'block';
  nodes.searchBtn.focus();
  focusTimeline.length = 0;

  app.toggleSearchForm(false);

  assert.equal(nodes.summary.style.display, 'flex', 'trip summary is shown on mobile collapse');
  assert.equal(nodes.form.style.display, 'none', 'search form is hidden on mobile collapse');
  assert.equal(document.activeElement, nodes.btnTripEdit, 'focus moves from #btn-page-planner-search to #btn-trip-edit');

  const showSummaryIdx = focusTimeline.findIndex(e => e.event === 'display' && e.id === 'plan-trip-summary' && e.display === 'flex');
  const focusEditIdx = focusTimeline.findIndex(e => e.event === 'focus' && e.id === 'btn-trip-edit');
  const hideFormIdx = focusTimeline.findIndex(e => e.event === 'display' && e.id === 'plan-search-form' && e.display === 'none');
  assert.ok(showSummaryIdx !== -1 && focusEditIdx > showSummaryIdx && hideFormIdx > focusEditIdx,
    'display order is show summary -> focus edit button -> hide form');
  ok('mobile collapse from #btn-page-planner-search displays summary, focuses #btn-trip-edit, then hides form');
}

// 4. Mobile collapse from a form input (#page-planner-origin) also moves focus to #btn-trip-edit
{
  const env = createPlannerMockEnv({ innerWidth: 390 });
  const { app, document, nodes } = env;
  app.currentItineraries = [{ durationSec: 900 }];
  nodes.summary.style.display = 'none';
  nodes.form.style.display = 'block';
  nodes.originInput.focus();

  app.toggleSearchForm(false);

  assert.equal(document.activeElement, nodes.btnTripEdit, 'focus moves from form input to #btn-trip-edit on mobile collapse');
  ok('mobile collapse from form input relocates focus to #btn-trip-edit');
}

// 5. Fallbacks when preferred focus targets are disabled or missing
{
  const env = createPlannerMockEnv({ innerWidth: 390 });
  const { app, document, makeNode, nodes } = env;
  app.currentItineraries = [{ durationSec: 900 }];

  // 5a. Disabled #page-planner-origin falls back to ModalFocusManager.getFocusable(form)[0] (#btn-page-planner-gps)
  nodes.originInput.disabled = true;
  nodes.summary.style.display = 'flex';
  nodes.form.style.display = 'none';
  nodes.btnTripEdit.focus();

  app.toggleSearchForm(true);
  assert.equal(document.activeElement, nodes.gpsBtn, 'disabled #page-planner-origin falls back to first focusable in form');

  // 5b. Disabled #btn-trip-edit falls back to #btn-expand-search on mobile collapse
  nodes.btnTripEdit.disabled = true;
  nodes.searchBtn.focus();
  app.toggleSearchForm(false);
  assert.equal(document.activeElement, nodes.btnExpandSearch, 'disabled #btn-trip-edit falls back to #btn-expand-search');

  // 5c. Both #btn-trip-edit and #btn-expand-search disabled falls back to ModalFocusManager.getFocusable(summary)[0]
  const extraSummaryBtn = makeNode('BUTTON', 'btn-summary-fallback');
  nodes.summary.appendChild(extraSummaryBtn);
  nodes.btnExpandSearch.disabled = true;
  nodes.summary.style.display = 'none';
  nodes.form.style.display = 'block';
  nodes.searchBtn.focus();
  app.toggleSearchForm(false);
  assert.equal(document.activeElement, extraSummaryBtn, 'falls back to ModalFocusManager.getFocusable(summary)[0]');
  ok('ModalFocusManager.getFocusable and secondary ID fallbacks work when preferred targets are unavailable');
}

// 6. Does not steal focus when activeElement is BODY (e.g. checkUrlParams) or outside hidden container
{
  const env = createPlannerMockEnv({ innerWidth: 390 });
  const { app, document, body, nodes } = env;
  app.currentItineraries = [{ durationSec: 900 }];

  // 6a. Automatic search on load (activeElement === body)
  nodes.summary.style.display = 'none';
  nodes.form.style.display = 'block';
  document.activeElement = body;
  app.toggleSearchForm(false);
  assert.equal(document.activeElement, body, 'mobile collapse does not steal focus from BODY');

  // 6b. Focus outside both containers on expand
  nodes.headerBtn.focus();
  app.toggleSearchForm(true);
  assert.equal(document.activeElement, nodes.headerBtn, 'expand does not steal focus from outside container');

  // 6c. Focus outside both containers on collapse
  nodes.headerBtn.focus();
  app.toggleSearchForm(false);
  assert.equal(document.activeElement, nodes.headerBtn, 'collapse does not steal focus from outside container');
  ok('focus is never stolen when activeElement is BODY or outside the hidden container');
}

// 7. Desktop viewport (> 768px) leaves focus inside visible form unchanged and relocates if summary held focus
{
  const env = createPlannerMockEnv({ innerWidth: 1280 });
  const { app, document, nodes } = env;
  app.currentItineraries = [{ durationSec: 900 }];

  // 7a. Desktop search keeps focus on #btn-page-planner-search
  nodes.summary.style.display = 'none';
  nodes.form.style.display = 'block';
  nodes.searchBtn.focus();
  app.toggleSearchForm(false);
  assert.equal(nodes.form.style.display, 'block', 'desktop keeps search form visible');
  assert.equal(nodes.summary.style.display, 'none', 'desktop keeps summary hidden');
  assert.equal(document.activeElement, nodes.searchBtn, 'desktop collapse leaves focus on #btn-page-planner-search');

  // 7b. Desktop fallback branch relocates focus if #plan-trip-summary held focus
  nodes.summary.style.display = 'flex';
  nodes.form.style.display = 'none';
  nodes.btnTripEdit.focus();
  app.toggleSearchForm(false);
  assert.equal(nodes.form.style.display, 'block', 'desktop fallback displays form');
  assert.equal(nodes.summary.style.display, 'none', 'desktop fallback hides summary');
  assert.equal(document.activeElement, nodes.originInput, 'desktop fallback relocates focus from summary to #page-planner-origin');
  ok('desktop toggleSearchForm keeps form focus intact and relocates focus if summary held focus');
}

// 8. Desktop resize listener relocates focus when resizing from mobile (> 768px) while summary holds focus
{
  const env = createPlannerMockEnv({ innerWidth: 390 });
  const { sandbox, document, nodes } = env;

  // Stub init dependencies so init() registers the real window resize listener
  const app = Object.create(sandbox.PlannerPageApp.prototype);
  app.currentItineraries = [{ durationSec: 900 }];
  app.initTheme = () => {};
  app.initMap = () => {};
  app.bindEvents = () => {};
  app.checkUrlParams = () => {};
  app.handleVisibilityChange = () => {};
  sandbox.JourneyControls = function JourneyControls() {};
  app.init();

  // 8a. Summary holds focus, then viewport resizes to desktop
  nodes.summary.style.display = 'flex';
  nodes.form.style.display = 'none';
  nodes.btnTripEdit.focus();

  sandbox.innerWidth = 1024;
  sandbox.dispatchWindowEvent('resize');

  assert.equal(nodes.form.style.display, 'block', 'resize to desktop displays form');
  assert.equal(nodes.summary.style.display, 'none', 'resize to desktop hides summary');
  assert.equal(document.activeElement, nodes.originInput, 'resize to desktop relocates focus from summary to #page-planner-origin');

  // 8b. Focus outside summary stays untouched on desktop resize
  nodes.headerBtn.focus();
  sandbox.dispatchWindowEvent('resize');
  assert.equal(document.activeElement, nodes.headerBtn, 'resize to desktop does not steal focus from outside summary');
  ok('desktop resize listener relocates focus from hidden summary and preserves outside focus');
}

// 9. Mobile sheet-peek hides & marks .plan-results-wrapper inert, rescues focus, and restores on expand or desktop resize
{
  const env = createPlannerMockEnv({ innerWidth: 390 });
  const { sandbox, document, makeNode, nodes } = env;

  const btnSheetMap = makeNode('button', { id: 'btn-sheet-map' });
  const resultsWrapper = makeNode('div', { id: 'plan-results-wrapper' });
  resultsWrapper.classList.add('plan-results-wrapper');
  const attrs = new Map();
  resultsWrapper.setAttribute = (k, v) => attrs.set(k, String(v));
  resultsWrapper.getAttribute = (k) => (attrs.has(k) ? attrs.get(k) : null);
  resultsWrapper.removeAttribute = (k) => attrs.delete(k);
  const routeCardBtn = makeNode('button', { id: 'route-card-1' });
  resultsWrapper.appendChild(routeCardBtn);
  nodes.sidebar.appendChild(btnSheetMap);
  nodes.sidebar.appendChild(resultsWrapper);
  const origQuerySelector = document.querySelector.bind(document);
  document.querySelector = (sel) => (sel === '.plan-results-wrapper' ? resultsWrapper : origQuerySelector(sel));

  const app = Object.create(sandbox.PlannerPageApp.prototype);
  app.currentItineraries = [{ durationSec: 600 }];
  app.currentSheetState = 'split';
  app.mapController = null;
  app.initTheme = () => {};
  app.initMap = () => {};
  app.bindEvents = () => {};
  app.checkUrlParams = () => {};
  app.handleVisibilityChange = () => {};
  sandbox.JourneyControls = function JourneyControls() {};
  app.init();

  // Focus inside route results, then collapse sheet to peek
  routeCardBtn.focus();
  assert.equal(document.activeElement, routeCardBtn);

  app.setSheetState('peek');
  assert.equal(resultsWrapper.hidden, true, 'sheet-peek hides .plan-results-wrapper on mobile');
  assert.equal(resultsWrapper.inert, true, 'sheet-peek marks .plan-results-wrapper inert on mobile');
  assert.equal(resultsWrapper.getAttribute('aria-hidden'), 'true', 'sheet-peek sets aria-hidden="true" on .plan-results-wrapper');
  assert.equal(document.activeElement, btnSheetMap, 'focus inside collapsed results is rescued to #btn-sheet-map');

  // Expand to split restores access
  app.setSheetState('split');
  assert.equal(resultsWrapper.hidden, false, 'sheet-split restores .plan-results-wrapper hidden=false');
  assert.equal(resultsWrapper.inert, false, 'sheet-split restores .plan-results-wrapper inert=false');
  assert.equal(resultsWrapper.getAttribute('aria-hidden'), null, 'sheet-split removes aria-hidden');

  // Collapse again, then resize above 768px restores access
  app.setSheetState('peek');
  assert.equal(resultsWrapper.inert, true);
  sandbox.innerWidth = 1024;
  sandbox.dispatchWindowEvent('resize');
  assert.equal(resultsWrapper.hidden, false, 'desktop resize restores .plan-results-wrapper hidden=false');
  assert.equal(resultsWrapper.inert, false, 'desktop resize restores .plan-results-wrapper inert=false');
  assert.equal(resultsWrapper.getAttribute('aria-hidden'), null, 'desktop resize removes aria-hidden');

  // Clean up sheet resize timer
  if (app._sheetResizeTimer) clearTimeout(app._sheetResizeTimer);
  ok('mobile sheet-peek removes collapsed route results from Tab order/AT, rescues focus, and restores on expand or desktop resize');
}

// 10. Mobile planner autocomplete stacking isolation & map overflow clipping
{
  const layoutCss = fl.read('public/css/plan/layout.css');
  const mapViewRule = /\.plan-map-view\s*\{([^}]*)\}/.exec(layoutCss);
  assert.ok(mapViewRule, 'public/css/plan/layout.css must define .plan-map-view');
  assert.match(mapViewRule[1], /z-index:\s*1\s*;/, '.plan-map-view must set z-index: 1 below .plan-sidebar (500)');
  assert.match(mapViewRule[1], /isolation:\s*isolate\s*;/, '.plan-map-view must isolate its stacking context');
  assert.match(mapViewRule[1], /overflow:\s*hidden\s*;/, '.plan-map-view must clip map overlays inside its container');
  ok('.plan-map-view isolates map overlays below .plan-sidebar and clips overflow');
}

// 11. Wide short-viewport landscape (844x390): collapses form into summary with focus handoff,
//     reopens from #btn-trip-edit / #btn-expand-search, and responds to resize across height breakpoint
{
  const env = createPlannerMockEnv({ innerWidth: 844, innerHeight: 390 });
  const { sandbox, document, nodes } = env;

  const app = Object.create(sandbox.PlannerPageApp.prototype);
  app.currentItineraries = [{ durationSec: 900 }];
  app.currentSheetState = 'split';
  app.mapController = null;
  app.initTheme = () => {};
  app.initMap = () => {};
  app.bindEvents = () => {};
  app.checkUrlParams = () => {};
  app.handleVisibilityChange = () => {};
  sandbox.JourneyControls = function JourneyControls() {};
  app.init();

  // 11a. Collapse on 844x390 with itineraries
  nodes.summary.style.display = 'none';
  nodes.form.style.display = 'block';
  nodes.searchBtn.focus();
  app.toggleSearchForm(false);
  assert.equal(nodes.summary.style.display, 'flex', '844x390 shows #plan-trip-summary when itineraries exist');
  assert.equal(nodes.form.style.display, 'none', '844x390 collapses #plan-search-form');
  assert.equal(document.activeElement, nodes.btnTripEdit, '844x390 collapse hands focus to #btn-trip-edit');

  // 11b. Expand from #btn-trip-edit on 844x390
  app.toggleSearchForm(true);
  assert.equal(nodes.form.style.display, 'block', '844x390 expand reopens #plan-search-form');
  assert.equal(nodes.summary.style.display, 'none', '844x390 expand hides #plan-trip-summary');
  assert.equal(document.activeElement, nodes.originInput, '844x390 expand moves focus to #page-planner-origin');
  assert.equal(app.currentSheetState, 'split', '844x390 expand does not alter mobile sheet state above 768px');

  // 11c. Expand from #btn-expand-search on 844x390
  app.toggleSearchForm(false);
  nodes.btnExpandSearch.focus();
  app.toggleSearchForm(true);
  assert.equal(document.activeElement, nodes.originInput, '844x390 expand from #btn-expand-search moves focus to #page-planner-origin');

  // 11d. Resize from 844x390 to desktop 1280x800 restores form and relocates focus from summary
  app.toggleSearchForm(false);
  nodes.btnTripEdit.focus();
  sandbox.innerWidth = 1280;
  sandbox.innerHeight = 800;
  sandbox.dispatchWindowEvent('resize');
  assert.equal(nodes.form.style.display, 'block', 'resize to 1280x800 restores #plan-search-form');
  assert.equal(nodes.summary.style.display, 'none', 'resize to 1280x800 hides #plan-trip-summary');
  assert.equal(document.activeElement, nodes.originInput, 'resize to 1280x800 relocates focus from summary to #page-planner-origin');

  // 11e. Resize from desktop 1280x800 down to 844x390 collapses form into summary with focus handoff
  nodes.searchBtn.focus();
  sandbox.innerWidth = 844;
  sandbox.innerHeight = 390;
  sandbox.dispatchWindowEvent('resize');
  assert.equal(nodes.summary.style.display, 'flex', 'resize from desktop to 844x390 shows #plan-trip-summary');
  assert.equal(nodes.form.style.display, 'none', 'resize from desktop to 844x390 collapses #plan-search-form');
  assert.equal(document.activeElement, nodes.btnTripEdit, 'resize from desktop to 844x390 hands focus to #btn-trip-edit');

  ok('wide short-viewport landscape (844x390) collapses, expands, and resizes with focus handoff');
}

console.log('✅ All PlannerPageApp.toggleSearchForm focus tests passed!');
