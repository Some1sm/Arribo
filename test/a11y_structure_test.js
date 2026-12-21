/**
 * test/a11y_structure_test.js
 *
 * Structural WCAG 2.2 Level A regression tests across Arribo! pages:
 *  1. Primary <nav class="header-nav"> landmark with localized aria-label on
 *     all five entry pages, containing primary site links and no utility toggles.
 *  2. Sequential heading hierarchy (no skipped heading levels) across landing,
 *     line tracker, planner sidebar, Observatory (Overview, Rankings, Monthly
 *     Report), Sources, and About pages, plus an active <h1> in line tracker view.
 *  3. Valid WAI-ARIA tablist/tabpanel bindings in #dades-view-tabs:
 *     - Every role="tab" has a unique id and aria-controls pointing to an
 *       existing role="tabpanel".
 *     - Every tabpanel has a valid aria-labelledby pointing to an existing tab.
 *     - #journalism-content-container updates aria-labelledby between overview
 *       and rankings in observatori.
 *     - No large tabpanel sets aria-live="polite"; tab switches announce via
 *       the dedicated .sr-only #dades-tab-status live region.
 */
'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const read = f => fl.read(f).replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const htmlFiles = fl.HTML_PAGE_FILES;

function extractTagBlocks(html, tagName) {
  const re = new RegExp(`<${tagName}\\b([^>]*)>([\\s\\S]*?)<\\/${tagName}>`, 'gi');
  const results = [];
  let m;
  while ((m = re.exec(html)) !== null) {
    results.push({ attrs: m[1], inner: m[2], full: m[0] });
  }
  return results;
}

function getAttr(attrStr, name) {
  const re = new RegExp(`\\b${name}\\s*=\\s*"([^"]*)"`, 'i');
  const m = re.exec(attrStr);
  return m ? m[1] : null;
}

function headingLevels(html) {
  const levels = [];
  for (const m of html.matchAll(/<h([1-6])\b[^>]*>/gi)) {
    levels.push(Number(m[1]));
  }
  return levels;
}

function assertNoSkippedHeadings(levels, label) {
  assert.ok(levels.length > 0, `${label}: expected at least one heading`);
  assert.equal(levels[0], 1, `${label}: first heading must be h1 (got h${levels[0]})`);
  for (let i = 1; i < levels.length; i++) {
    assert.ok(
      levels[i] <= levels[i - 1] + 1,
      `${label}: skipped heading level from h${levels[i - 1]} to h${levels[i]} (sequence: ${levels.map(n => `h${n}`).join(' -> ')})`
    );
  }
}

console.log('🧪 Testing semantic landmarks, heading hierarchy, and tabpanel ARIA...');

// ── 1. Primary <nav> landmarks across all five entry pages ─────────────
{
  for (const file of htmlFiles) {
    const html = read(file);
    const navs = extractTagBlocks(html, 'nav');
    assert.ok(navs.length >= 1, `${file}: must contain at least one <nav> landmark`);

    const primaryNav = navs.find(n => /\bheader-nav\b/.test(getAttr(n.attrs, 'class') || ''));
    assert.ok(primaryNav, `${file}: must contain <nav class="header-nav">`);
    assert.ok(getAttr(primaryNav.attrs, 'aria-label'), `${file}: <nav class="header-nav"> must have aria-label`);
    assert.ok(getAttr(primaryNav.attrs, 'data-i18n-aria-label'), `${file}: <nav class="header-nav"> must have data-i18n-aria-label`);

    const links = primaryNav.inner.match(/<a\b[^>]*href="[^"]+"[^>]*>/gi) || [];
    assert.ok(links.length >= 2, `${file}: <nav class="header-nav"> must contain primary site links`);
    assert.ok(!/class="[^"]*\blang-select\b/.test(primaryNav.inner), `${file}: .lang-select must stay outside <nav>`);
    assert.ok(!/class="[^"]*\bbtn-theme-toggle\b/.test(primaryNav.inner), `${file}: .btn-theme-toggle must stay outside <nav>`);
  }
  ok(`all ${htmlFiles.length} entry pages expose a named <nav class="header-nav"> with site links and no utility toggles`);
}

// ── 2. Sequential heading levels across static and dynamic views ───────
{
  // index.html landing view vs line tracker view
  const indexHtml = read('public/index.html');
  const landingStart = indexHtml.indexOf('<div class="page-view active" id="view-landing">');
  const activeStart = indexHtml.indexOf('<div class="page-view" id="view-active-line"');
  const mainEnd = indexHtml.indexOf('</main>', activeStart);
  assert.ok(landingStart > 0 && activeStart > landingStart && mainEnd > activeStart, 'index.html view markers found');

  const landingHtml = indexHtml.slice(landingStart, activeStart);
  const trackerHtml = indexHtml.slice(activeStart, mainEnd);

  assertNoSkippedHeadings(headingLevels(landingHtml), 'public/index.html (#view-landing)');
  assertNoSkippedHeadings(headingLevels(trackerHtml), 'public/index.html (#view-active-line)');
  assert.ok(/<h1\b[^>]*class="line-selector-heading"[\s\S]*?id="active-line-title"/.test(trackerHtml) || /<h1\b[^>]*id="active-line-title"/.test(trackerHtml), 'line tracker view exposes an active <h1>');

  // Dynamic landing groups in main app
  const appJs = fl.readConcat(fl.MAIN_APP_CORE_FILES);
  const landingGroupHeaders = [...appJs.matchAll(/<div class="landing-group-header">\s*<h([1-6])\b/g)].map(m => Number(m[1]));
  assert.ok(landingGroupHeaders.length >= 2, 'public/js/screens/main/ renders dynamic landing group headers');
  for (const lvl of landingGroupHeaders) {
    assert.equal(lvl, 2, `public/js/screens/main/ dynamic landing group heading must be h2 (got h${lvl})`);
  }

  // plan.html + journeyControls.js
  const planHtml = read('public/plan.html');
  const jcJs = read(fl.JOURNEY_CONTROLS_FILE);
  const planHeadings = headingLevels(planHtml);
  const jcRenderMatch = /this\.root\.innerHTML\s*=\s*`([^`]+)`/.exec(jcJs);
  assert.ok(jcRenderMatch, 'journeyControls.js render template found');
  const jcHeadings = headingLevels(jcRenderMatch[1]);
  assertNoSkippedHeadings([...planHeadings, ...jcHeadings], 'public/plan.html + journeyControls.js');

  // fonts.html & sobre.html
  const fontsHtml = read('public/fonts.html');
  assertNoSkippedHeadings(headingLevels(fontsHtml), 'public/fonts.html');
  const sobreHtml = read('public/sobre.html');
  assertNoSkippedHeadings(headingLevels(sobreHtml), 'public/sobre.html');

  // dades.html + observatori (Rankings & Monthly Report)
  const dadesHtml = read('public/dades.html');
  assertNoSkippedHeadings(headingLevels(dadesHtml), 'public/dades.html');

  const obsJs = fl.readConcat([...fl.OBSERVATORI_CORE_FILES, fl.OBSERVATORI_BOOT_FILE]);
  // Rankings tables and heatmap must use h3 (not h4 directly under h2)
  assert.ok(!/<h4 class="observatori-table-title">/.test(obsJs), 'public/js/screens/observatori/ must not use h4 for .observatori-table-title');
  assert.ok(!/<div class="dades-hourly-controls">\s*<h4 class="hourly-chart-title">/.test(obsJs), 'public/js/screens/observatori/ overview hourly chart must use h3, not h4');
  assert.ok(!/<section class="stop-hourly-section"><h4>/.test(obsJs), 'public/js/screens/observatori/ heatmap section must use h3, not h4');

  // Monthly report template: headings must start at h2 and never skip to h4
  const monthlyStart = obsJs.indexOf('monthlyContainer.innerHTML = `');
  const monthlyEnd = obsJs.indexOf('monthly-methodology-box', obsJs.indexOf('dades.mSec4', monthlyStart));
  assert.ok(monthlyStart > 0 && monthlyEnd > monthlyStart, 'public/js/screens/observatori/obs-monthly.js monthly report template found');
  const monthlyLevels = headingLevels(obsJs.slice(monthlyStart, monthlyEnd));
  assert.equal(monthlyLevels[0], 2, 'monthly report starts at h2');
  for (let i = 1; i < monthlyLevels.length; i++) {
    assert.ok(
      monthlyLevels[i] <= monthlyLevels[i - 1] + 1,
      `monthly report skipped heading level from h${monthlyLevels[i - 1]} to h${monthlyLevels[i]}`
    );
  }
  ok('all static and dynamic views have an active <h1> and zero skipped heading levels');
}

// ── 3. Observatory #dades-view-tabs ARIA tabpanel bindings & live region ─
{
  const dadesHtml = read('public/dades.html');

  // Extract the #dades-view-tabs tablist block
  const tablistStart = dadesHtml.indexOf('id="dades-view-tabs"');
  assert.ok(tablistStart > 0, 'dades.html has #dades-view-tabs');
  const tablistEnd = dadesHtml.indexOf('</div>', tablistStart);
  const tablistHtml = dadesHtml.slice(tablistStart, tablistEnd);

  const tabTags = [...tablistHtml.matchAll(/<button\b([^>]*role="tab"[^>]*)>/gi)];
  assert.ok(tabTags.length >= 6, `expected at least 6 tabs in #dades-view-tabs, found ${tabTags.length}`);

  const tabIds = new Set();
  const controlledIds = new Set();
  for (const m of tabTags) {
    const attrs = m[1];
    const id = getAttr(attrs, 'id');
    const controls = getAttr(attrs, 'aria-controls');
    assert.ok(id, `every role="tab" must have an id (${m[0]})`);
    assert.ok(!tabIds.has(id), `duplicate tab id "${id}"`);
    tabIds.add(id);
    assert.ok(controls, `tab #${id} must declare aria-controls`);
    controlledIds.add(controls);
  }

  for (const panelId of controlledIds) {
    const panelRe = new RegExp(`<([a-z0-9]+)\\b([^>]*\\bid="${panelId}"[^>]*)>`, 'i');
    const pm = panelRe.exec(dadesHtml);
    assert.ok(pm, `controlled panel #${panelId} must exist in dades.html`);
    const attrs = pm[2];
    assert.equal(getAttr(attrs, 'role'), 'tabpanel', `#${panelId} must have role="tabpanel"`);
    const labelledBy = getAttr(attrs, 'aria-labelledby');
    assert.ok(labelledBy && tabIds.has(labelledBy), `#${panelId} aria-labelledby ("${labelledBy}") must reference an existing tab id`);
    assert.equal(getAttr(attrs, 'aria-live'), null, `#${panelId} must not set aria-live on a full tabpanel container`);
  }

  // Dedicated .sr-only status live region exists
  const statusMatch = /<div\b([^>]*\bid="dades-tab-status"[^>]*)>/i.exec(dadesHtml);
  assert.ok(statusMatch, 'dades.html has dedicated #dades-tab-status live region');
  assert.ok(/\bsr-only\b/.test(getAttr(statusMatch[1], 'class') || ''), '#dades-tab-status uses .sr-only');
  assert.equal(getAttr(statusMatch[1], 'aria-live'), 'polite', '#dades-tab-status sets aria-live="polite"');

  // Behavioral check: public/js/screens/observatori/ updates aria-labelledby and #dades-tab-status on view switch
  const contentAttrs = new Map();
  const contentPanel = {
    setAttribute(k, v) { contentAttrs.set(k, String(v)); },
    getAttribute(k) { return contentAttrs.get(k) || null; }
  };
  const statusEl = { textContent: '' };
  const tabLabels = { overview: 'Resum', rankings: 'Línies i Parades', signal: 'GPS i Salut' };
  const sandbox = {
    window: { addEventListener() {}, location: { search: '' }, history: { replaceState() {} } },
    document: {
      activeElement: null,
      body: { dataset: {}, style: {}, classList: { toggle() {} } },
      getElementById: id => (id === 'journalism-content-container' ? contentPanel : id === 'dades-tab-status' ? statusEl : null),
      querySelector: sel => {
        for (const [k, label] of Object.entries(tabLabels)) {
          if (sel.includes(`"${k}"`)) return { querySelector: () => ({ textContent: label }) };
        }
        return null;
      },
      querySelectorAll: () => []
    },
    AbortController, URLSearchParams, console,
    requestAnimationFrame: fn => fn(),
    setTimeout, clearTimeout, setInterval, clearInterval,
    Intl, Date, Math, JSON, Object, Array, String, Number, Boolean, Promise, RegExp, Map, Set, Error, isNaN, parseInt, parseFloat, encodeURIComponent
  };
  sandbox.globalThis = sandbox;
  fl.loadSharedUtils(sandbox);
  fl.loadObservatori(sandbox);
  vm.runInContext('globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori-export.js' });
  const app = Object.create(sandbox.__ObservatoriApp.prototype);
  app.currentTab = 'journalism';
  app.currentHours = 24;
  app.updateUrl = () => {};
  app.loadJournalismReport = () => {};
  app.loadGpsGaps = () => {};

  app.setView('rankings');
  assert.equal(contentPanel.getAttribute('aria-labelledby'), 'tab-dades-rankings', 'switching to rankings updates #journalism-content-container aria-labelledby');
  assert.equal(statusEl.textContent, 'Línies i Parades', 'switching to rankings announces tab change in #dades-tab-status');

  app.setView('overview');
  assert.equal(contentPanel.getAttribute('aria-labelledby'), 'tab-dades-overview', 'switching to overview updates #journalism-content-container aria-labelledby');
  assert.equal(statusEl.textContent, 'Resum', 'switching to overview announces tab change in #dades-tab-status');

  app.setView('signal');
  assert.equal(statusEl.textContent, 'GPS i Salut', 'switching to signal announces tab change in #dades-tab-status');

  ok('#dades-view-tabs tabpanel ARIA bindings and #dades-tab-status live announcements verified');
}

// ── 4. Accessible map resize controls (WCAG 2.2 SC 2.1.1, 2.4.7, 2.5.7, 4.1.2) ─
{
  const indexHtml = read('public/index.html');
  const baseCss = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css');

  const controlsStart = indexHtml.indexOf('<div class="map-resize-controls">');
  assert.ok(controlsStart > 0, 'index.html wraps #map-resize-bar in .map-resize-controls');
  const controlsEnd = indexHtml.indexOf('</div>\n          </div>', controlsStart);
  assert.ok(controlsEnd > controlsStart, '.map-resize-controls wrapper closes cleanly');
  const controlsHtml = indexHtml.slice(controlsStart, controlsEnd);

  const decBtnMatch = /<button\b([^>]*\bid="btn-map-height-decrease"[^>]*)>/i.exec(controlsHtml);
  assert.ok(decBtnMatch, '#btn-map-height-decrease is a native <button> inside .map-resize-controls');
  assert.equal(getAttr(decBtnMatch[1], 'type'), 'button', '#btn-map-height-decrease sets type="button"');
  assert.equal(getAttr(decBtnMatch[1], 'data-i18n-aria-label'), 'line.resizeDecreaseAria', '#btn-map-height-decrease binds line.resizeDecreaseAria');
  assert.ok(getAttr(decBtnMatch[1], 'aria-label'), '#btn-map-height-decrease provides Catalan fallback aria-label');

  const incBtnMatch = /<button\b([^>]*\bid="btn-map-height-increase"[^>]*)>/i.exec(controlsHtml);
  assert.ok(incBtnMatch, '#btn-map-height-increase is a native <button> inside .map-resize-controls');
  assert.equal(getAttr(incBtnMatch[1], 'type'), 'button', '#btn-map-height-increase sets type="button"');
  assert.equal(getAttr(incBtnMatch[1], 'data-i18n-aria-label'), 'line.resizeIncreaseAria', '#btn-map-height-increase binds line.resizeIncreaseAria');
  assert.ok(getAttr(incBtnMatch[1], 'aria-label'), '#btn-map-height-increase provides Catalan fallback aria-label');

  const barMatch = /<div\b([^>]*\bid="map-resize-bar"[^>]*)>([\s\S]*?)<\/div>/i.exec(controlsHtml);
  assert.ok(barMatch, '#map-resize-bar exists inside .map-resize-controls');
  const barAttrs = barMatch[1];
  assert.equal(getAttr(barAttrs, 'role'), 'separator', '#map-resize-bar exposes role="separator"');
  assert.equal(getAttr(barAttrs, 'aria-orientation'), 'horizontal', '#map-resize-bar exposes aria-orientation="horizontal"');
  assert.equal(getAttr(barAttrs, 'aria-controls'), 'map-container', '#map-resize-bar controls #map-container');
  assert.equal(getAttr(barAttrs, 'tabindex'), '0', '#map-resize-bar is keyboard focusable (tabindex="0")');
  assert.equal(getAttr(barAttrs, 'aria-valuemin'), '260', '#map-resize-bar sets aria-valuemin="260"');
  assert.equal(getAttr(barAttrs, 'aria-valuemax'), '900', '#map-resize-bar sets aria-valuemax="900"');
  assert.equal(getAttr(barAttrs, 'aria-valuenow'), '480', '#map-resize-bar sets aria-valuenow="480"');
  assert.equal(getAttr(barAttrs, 'aria-valuetext'), '480 px', '#map-resize-bar sets aria-valuetext="480 px"');
  assert.equal(getAttr(barAttrs, 'data-i18n-aria-label'), 'line.resizeAria', '#map-resize-bar binds line.resizeAria');
  assert.ok(getAttr(barAttrs, 'aria-label'), '#map-resize-bar provides Catalan fallback aria-label');
  assert.equal(getAttr(barAttrs, 'data-i18n-title'), 'line.resizeTitle', '#map-resize-bar binds line.resizeTitle');
  assert.ok(getAttr(barAttrs, 'title'), '#map-resize-bar provides Catalan fallback title');
  assert.match(barMatch[2], /<span\b[^>]*class="resize-handle-dots"[^>]*aria-hidden="true"/, '.resize-handle-dots is aria-hidden="true"');

  // Localized strings across es and en (Catalan comes from HTML fallback attributes above)
  for (const lang of ['es', 'en']) {
    const dictSrc = fl.readConcat(fl.I18N_LOCALE_FILES(lang, ['common', 'main']));
    for (const key of ['line.resizeTitle', 'line.resizeAria', 'line.resizeDecreaseAria', 'line.resizeIncreaseAria']) {
      assert.ok(dictSrc.includes(`'${key}':`), `${lang} (common+main) defines ${key}`);
    }
  }

  // Visible focus rings in base.css
  assert.match(baseCss, /\.map-resize-bar:focus-visible\s*\{[^}]*outline\s*:\s*2px\s+solid\s+var\(--focus-ring\)/, '.map-resize-bar defines :focus-visible outline with --focus-ring');
  assert.match(baseCss, /\.map-resize-step-btn:focus-visible\s*\{[^}]*outline\s*:\s*2px\s+solid\s+var\(--focus-ring\)/, '.map-resize-step-btn defines :focus-visible outline with --focus-ring');

  // Behavioral VM check on TransitApp.prototype.setupMapResizeControls
  const makeEl = (id, initialAttrs = {}) => {
    const listeners = new Map();
    const attrs = new Map(Object.entries(initialAttrs));
    const classes = new Set();
    return {
      id,
      disabled: false,
      title: '',
      textContent: '',
      style: {},
      offsetHeight: 0,
      getBoundingClientRect() {
        const h = parseInt(this.style.height, 10);
        return { height: Number.isFinite(h) ? h : 480 };
      },
      classList: {
        add: c => classes.add(c),
        remove: c => classes.delete(c),
        toggle: (c, f) => (f === undefined ? (classes.has(c) ? classes.delete(c) : classes.add(c)) : (f ? classes.add(c) : classes.delete(c))),
        contains: c => classes.has(c)
      },
      setAttribute: (k, v) => attrs.set(k, String(v)),
      getAttribute: k => (attrs.has(k) ? attrs.get(k) : null),
      querySelector: () => null,
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatch(type, ev = {}) {
        const event = { type, cancelable: true, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...ev };
        for (const fn of listeners.get(type) || []) fn(event);
        return event;
      }
    };
  };

  const winListeners = new Map();
  const win = {
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = winListeners.get(type) || [];
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatch(type, ev = {}) {
      const event = { type, cancelable: true, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...ev };
      for (const fn of [...(winListeners.get(type) || [])]) fn(event);
      return event;
    }
  };

  const mapContainer = makeEl('map-container');
  const resizeBar = makeEl('map-resize-bar', { 'aria-valuenow': '480', 'aria-valuetext': '480 px' });
  const decBtn = makeEl('btn-map-height-decrease');
  const incBtn = makeEl('btn-map-height-increase');
  const expandBtn = makeEl('btn-map-expand-width');
  const expandLabel = makeEl('map-expand-label');
  const explorerGrid = makeEl('explorer-grid');
  const elMap = {
    'map-container': mapContainer,
    'map-resize-bar': resizeBar,
    'btn-map-height-decrease': decBtn,
    'btn-map-height-increase': incBtn,
    'btn-map-expand-width': expandBtn,
    'map-expand-label': expandLabel
  };

  const sandbox = {
    window: win,
    document: {
      body: { style: {} },
      getElementById: id => elMap[id] || null,
      querySelector: sel => (sel === '.explorer-grid' ? explorerGrid : null),
      querySelectorAll: () => []
    },
    performance: { now: () => 1000 },
    requestAnimationFrame: () => {},
    setTimeout, clearTimeout, setInterval, clearInterval,
    console, Math, Number, String, Boolean, Array, Object, JSON, Date, RegExp, Map, Set, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.globalThis = sandbox;
  fl.loadSharedUtils(sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('globalThis.__TransitApp = TransitApp;', sandbox, { filename: 'main-app-export.js' });

  let invalidateCount = 0;
  const transitApp = Object.create(sandbox.__TransitApp.prototype);
  transitApp.mapController = { invalidateSize() { invalidateCount++; } };
  transitApp.syncSchedulePlacement = () => {};
  transitApp.setupMapResizeControls();

  assert.equal(resizeBar.getAttribute('aria-valuenow'), '480', 'initial aria-valuenow is 480');
  assert.equal(decBtn.disabled, false, 'decrease button enabled at 480px');
  assert.equal(incBtn.disabled, false, 'increase button enabled at 480px');

  // Keyboard interactions
  const downEv = resizeBar.dispatch('keydown', { key: 'ArrowDown' });
  assert.equal(downEv.defaultPrevented, true, 'ArrowDown calls preventDefault');
  assert.equal(mapContainer.style.height, '520px', 'ArrowDown increases height by 40px');
  assert.equal(resizeBar.getAttribute('aria-valuenow'), '520');
  assert.equal(resizeBar.getAttribute('aria-valuetext'), '520 px');

  const upEv = resizeBar.dispatch('keydown', { key: 'ArrowUp' });
  assert.equal(upEv.defaultPrevented, true, 'ArrowUp calls preventDefault');
  assert.equal(mapContainer.style.height, '480px', 'ArrowUp decreases height by 40px');

  const pgDownEv = resizeBar.dispatch('keydown', { key: 'PageDown' });
  assert.equal(pgDownEv.defaultPrevented, true, 'PageDown calls preventDefault');
  assert.equal(mapContainer.style.height, '600px', 'PageDown increases height by 120px');

  const pgUpEv = resizeBar.dispatch('keydown', { key: 'PageUp' });
  assert.equal(pgUpEv.defaultPrevented, true, 'PageUp calls preventDefault');
  assert.equal(mapContainer.style.height, '480px', 'PageUp decreases height by 120px');

  const tabEv = resizeBar.dispatch('keydown', { key: 'Tab' });
  assert.equal(tabEv.defaultPrevented, false, 'unhandled keys do not call preventDefault');

  const homeEv = resizeBar.dispatch('keydown', { key: 'Home' });
  assert.equal(homeEv.defaultPrevented, true, 'Home calls preventDefault');
  assert.equal(mapContainer.style.height, '260px', 'Home jumps to 260px');
  assert.equal(resizeBar.getAttribute('aria-valuenow'), '260');
  assert.equal(decBtn.disabled, true, 'decrease button disabled at min 260px');
  assert.equal(incBtn.disabled, false, 'increase button enabled at min 260px');

  const endEv = resizeBar.dispatch('keydown', { key: 'End' });
  assert.equal(endEv.defaultPrevented, true, 'End calls preventDefault');
  assert.equal(mapContainer.style.height, '900px', 'End jumps to 900px');
  assert.equal(resizeBar.getAttribute('aria-valuenow'), '900');
  assert.equal(decBtn.disabled, false, 'decrease button enabled at max 900px');
  assert.equal(incBtn.disabled, true, 'increase button disabled at max 900px');

  // Step buttons (-80px / +80px)
  decBtn.dispatch('click');
  assert.equal(mapContainer.style.height, '820px', 'decrease button steps -80px');
  assert.equal(incBtn.disabled, false, 'increase button re-enabled below 900px');
  incBtn.dispatch('click');
  assert.equal(mapContainer.style.height, '900px', 'increase button steps +80px and clamps at 900px');
  assert.equal(incBtn.disabled, true, 'increase button disabled at 900px');

  // Click preset cycling: 900 -> 260 -> 480 -> 700 -> 900
  resizeBar.dispatch('click');
  assert.equal(mapContainer.style.height, '260px', 'click at 900px cycles to 260px');
  resizeBar.dispatch('click');
  assert.equal(mapContainer.style.height, '480px', 'click at 260px cycles to 480px');
  resizeBar.dispatch('click');
  assert.equal(mapContainer.style.height, '700px', 'click at 480px cycles to 700px');
  resizeBar.dispatch('click');
  assert.equal(mapContainer.style.height, '900px', 'click at 700px cycles to 900px');

  // Drag >= 4px resizes and suppresses trailing click
  resizeBar.dispatch('keydown', { key: 'Home' }); // 260px
  resizeBar.dispatch('mousedown', { clientY: 100 });
  win.dispatch('mousemove', { clientY: 150 }); // +50px -> 310px
  win.dispatch('mouseup');
  assert.equal(mapContainer.style.height, '310px', 'drag >= 4px resizes map container');
  resizeBar.dispatch('click');
  assert.equal(mapContainer.style.height, '310px', 'trailing click after drag is suppressed');

  // Subsequent pure click after drag works again
  resizeBar.dispatch('click');
  assert.equal(mapContainer.style.height, '480px', 'subsequent click after drag cycles to next preset');

  // Rapid consecutive steps during CSS transition (getBoundingClientRect lagging behind style.height)
  const origGetRect = mapContainer.getBoundingClientRect;
  mapContainer.getBoundingClientRect = () => ({ height: 495 });
  resizeBar.dispatch('keydown', { key: 'Home' }); // 260px
  incBtn.dispatch('click'); // 340px (must not read lagging 495px)
  assert.equal(mapContainer.style.height, '340px', 'rapid step uses target inline height during CSS transition');
  mapContainer.getBoundingClientRect = origGetRect;

  // Expand width button syncs ARIA height to 560px and back to 480px
  expandBtn.dispatch('click');
  assert.equal(mapContainer.style.height, '560px', 'expand width sets 560px height');
  assert.equal(resizeBar.getAttribute('aria-valuenow'), '560', 'expand width syncs aria-valuenow to 560');
  assert.equal(resizeBar.getAttribute('aria-valuetext'), '560 px', 'expand width syncs aria-valuetext to 560 px');
  expandBtn.dispatch('click');
  assert.equal(mapContainer.style.height, '', 'collapse width resets inline height');
  assert.equal(resizeBar.getAttribute('aria-valuenow'), '480', 'collapse width syncs aria-valuenow back to 480');
  assert.equal(resizeBar.getAttribute('aria-valuetext'), '480 px', 'collapse width syncs aria-valuetext back to 480 px');

  assert.ok(invalidateCount > 10, 'mapController.invalidateSize() called on height updates');
  ok('#map-resize-bar ARIA separator, localized labels, focus rings, keyboard, step buttons, preset cycling, and drag threshold verified');
}

// ── 5. Sticky header scroll-padding-top & syncStickyHeaderOffset (WCAG 2.2 SC 2.4.11 / 2.4.12 / C43) ─
{
  const baseCss = fl.bundleCss('public/css/base.css');
  const dadesCss = fl.bundleCss('public/css/dades.css');
  const planCss = fl.bundleCss('public/css/plan.css');

  // Static CSS checks: :root defaults, html scroll-padding-top, mobile defaults, dades & plan containers
  const constsStart = baseCss.indexOf('/* Constants */\n:root {');
  const constsEnd = baseCss.indexOf('\n}\n', constsStart);
  assert.ok(constsStart >= 0 && constsEnd > constsStart, 'base.css /* Constants */ :root block found');
  const constsBlock = baseCss.slice(constsStart, constsEnd);
  assert.match(constsBlock, /--header-height\s*:\s*56px\s*;/, 'base.css :root defines --header-height: 56px');
  assert.match(constsBlock, /--sticky-offset-top\s*:\s*72px\s*;/, 'base.css :root defines --sticky-offset-top: 72px');

  const htmlRuleMatch = /(?:^|\n)html\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(htmlRuleMatch, 'base.css html rule found');
  assert.match(htmlRuleMatch[1], /scroll-padding-top\s*:\s*var\(--sticky-offset-top\)\s*;/, 'base.css html applies scroll-padding-top: var(--sticky-offset-top)');

  const mobileStart = baseCss.indexOf('@media (max-width: 768px) {');
  assert.ok(mobileStart >= 0, 'base.css @media (max-width: 768px) block found');
  const mobileSnippet = baseCss.slice(mobileStart, mobileStart + 400);
  assert.match(mobileSnippet, /:root\s*\{[^}]*--header-height\s*:\s*136px\s*;[^}]*--sticky-offset-top\s*:\s*152px\s*;/s,
    'base.css mobile media query defines progressive-enhancement --header-height: 136px and --sticky-offset-top: 152px');

  const toolbarMatch = /\.observatori-toolbar\s*\{[^}]*position\s*:\s*sticky;[^}]*\}/.exec(dadesCss);
  assert.ok(toolbarMatch, 'dades.css sticky .observatori-toolbar rule found');
  assert.match(toolbarMatch[0], /top\s*:\s*var\(--header-height\)\s*;/, 'dades.css .observatori-toolbar pins at top: var(--header-height)');

  const mobileUnstickMatch = /@media\s*\(max-width:\s*768px\)\s*\{[^{]*\.observatori-toolbar\s*\{([^}]*)\}/.exec(dadesCss.slice(toolbarMatch.index + toolbarMatch[0].length));
  assert.ok(mobileUnstickMatch, 'dades.css defines @media (max-width: 768px) .observatori-toolbar override after sticky rule');
  assert.match(mobileUnstickMatch[1], /position\s*:\s*static\s*;/, 'dades.css mobile .observatori-toolbar disables sticky via position: static');
  assert.match(mobileUnstickMatch[1], /top\s*:\s*auto\s*;/, 'dades.css mobile .observatori-toolbar resets top: auto');
  assert.match(mobileUnstickMatch[1], /z-index\s*:\s*auto\s*;/, 'dades.css mobile .observatori-toolbar resets z-index: auto');

  const heatmapMatch = /\.stop-heatmap-wrapper[\s\S]*?\{([^}]*)\}/.exec(dadesCss);
  assert.ok(heatmapMatch, 'dades.css .stop-heatmap-wrapper rule found');
  assert.match(heatmapMatch[1], /scroll-padding-top\s*:/, 'dades.css .stop-heatmap-wrapper declares scroll-padding-top');

  const planResultsMatch = /\.plan-results-area\s*\{([^}]*)\}/.exec(planCss);
  assert.ok(planResultsMatch, 'plan.css .plan-results-area rule found');
  assert.match(planResultsMatch[1], /scroll-padding-top\s*:/, 'plan.css .plan-results-area declares scroll-padding-top');

  // Behavioral VM checks for TransitUtils.syncStickyHeaderOffset with ResizeObserver
  const makeMockEnv = ({ withResizeObserver = true, withMatchMedia = false, headerHeight = 56, toolbarHeight = 0, toolbarPosition = 'sticky' } = {}) => {
    const props = new Map();
    const docListeners = new Map();
    const winListeners = new Map();
    const mqlListeners = new Map();
    const roInstances = [];
    let currentHeaderH = headerHeight;
    let currentToolbarH = toolbarHeight;
    let currentToolbarPos = toolbarPosition;

    const headerEl = headerHeight !== null ? {
      getBoundingClientRect: () => ({ height: currentHeaderH })
    } : null;
    const toolbarEl = toolbarHeight !== null ? {
      getBoundingClientRect: () => ({ height: currentToolbarH })
    } : null;

    const doc = {
      readyState: 'complete',
      documentElement: {
        style: {
          setProperty(k, v) { props.set(k, String(v)); },
          getPropertyValue(k) { return props.get(k) || ''; }
        },
        getAttribute: () => null
      },
      querySelector: sel => {
        if (sel === '.app-header') return headerEl;
        if (sel === '.observatori-toolbar') return toolbarEl;
        return null;
      },
      querySelectorAll: () => [],
      getElementById: () => null,
      addEventListener(type, fn) {
        if (!docListeners.has(type)) docListeners.set(type, []);
        docListeners.get(type).push(fn);
      },
      removeEventListener(type, fn) {
        const list = docListeners.get(type) || [];
        const idx = list.indexOf(fn);
        if (idx >= 0) list.splice(idx, 1);
      }
    };

    const sandbox = {
      document: doc,
      getComputedStyle: el => (el === toolbarEl ? { display: 'flex', visibility: 'visible', position: currentToolbarPos } : { display: 'block', visibility: 'visible', position: 'sticky' }),
      addEventListener(type, fn) {
        if (!winListeners.has(type)) winListeners.set(type, []);
        winListeners.get(type).push(fn);
      },
      removeEventListener(type, fn) {
        const list = winListeners.get(type) || [];
        const idx = list.indexOf(fn);
        if (idx >= 0) list.splice(idx, 1);
      },
      setTimeout, clearTimeout,
      console, Math, Number, String, Boolean, Array, Object, JSON, Date, RegExp, Map, Set, Promise, Error, isNaN, parseInt, parseFloat
    };
    if (withResizeObserver) {
      sandbox.ResizeObserver = class MockResizeObserver {
        constructor(cb) {
          this.cb = cb;
          this.observed = [];
          this.disconnected = false;
          roInstances.push(this);
        }
        observe(el) { this.observed.push(el); }
        disconnect() { this.disconnected = true; }
        trigger() { if (!this.disconnected) this.cb([]); }
      };
    }
    if (withMatchMedia) {
      sandbox.matchMedia = query => ({
        matches: false,
        media: query,
        addEventListener(type, fn) {
          if (type !== 'change') return;
          if (!mqlListeners.has(query)) mqlListeners.set(query, []);
          mqlListeners.get(query).push(fn);
        },
        removeEventListener(type, fn) {
          if (type !== 'change') return;
          const list = mqlListeners.get(query) || [];
          const idx = list.indexOf(fn);
          if (idx >= 0) list.splice(idx, 1);
        }
      });
    }
    sandbox.window = sandbox;
    sandbox.globalThis = sandbox;
    fl.loadSharedUtils(sandbox);

    return {
      sandbox,
      props,
      roInstances,
      winListeners,
      mqlListeners,
      headerEl,
      toolbarEl,
      setHeaderHeight(h) { currentHeaderH = h; },
      setToolbarHeight(h) { currentToolbarH = h; },
      setToolbarPosition(p) { currentToolbarPos = p; },
      fireResize() {
        for (const fn of [...(winListeners.get('resize') || [])]) fn();
      },
      fireMediaChange(query = '(max-width: 768px)') {
        for (const fn of [...(mqlListeners.get(query) || [])]) fn({ matches: true, media: query });
      }
    };
  };

  // Desktop single sticky header (56px -> 72px offset)
  const desktopEnv = makeMockEnv({ withResizeObserver: true, headerHeight: 56, toolbarHeight: null });
  assert.equal(typeof desktopEnv.sandbox.TransitUtils.syncStickyHeaderOffset, 'function', 'TransitUtils exposes syncStickyHeaderOffset');
  assert.equal(desktopEnv.props.get('--header-height'), '56px', 'desktop auto-init sets --header-height to 56px');
  assert.equal(desktopEnv.props.get('--sticky-offset-top'), '72px', 'desktop auto-init sets --sticky-offset-top to 72px');
  assert.equal(desktopEnv.roInstances.length, 1, 'ResizeObserver created on auto-init');
  assert.equal(desktopEnv.roInstances[0].observed.length, 1, 'ResizeObserver observes .app-header');

  // Mobile header wrap resize (132.3px -> ceil 133px header, 149px offset)
  desktopEnv.setHeaderHeight(132.3);
  desktopEnv.roInstances[0].trigger();
  assert.equal(desktopEnv.props.get('--header-height'), '133px', 'ResizeObserver updates --header-height to 133px');
  assert.equal(desktopEnv.props.get('--sticky-offset-top'), '149px', 'ResizeObserver updates --sticky-offset-top to 149px');

  // Observatory page with stacked sticky .observatori-toolbar
  const dadesEnv = makeMockEnv({ withResizeObserver: true, headerHeight: 56, toolbarHeight: 52, toolbarPosition: 'sticky' });
  assert.equal(dadesEnv.props.get('--header-height'), '56px', 'dades --header-height remains 56px (header only)');
  assert.equal(dadesEnv.props.get('--sticky-offset-top'), '124px', 'dades --sticky-offset-top includes header + sticky toolbar + 16px buffer');
  assert.equal(dadesEnv.roInstances[0].observed.length, 2, 'ResizeObserver observes both .app-header and .observatori-toolbar');

  // Non-sticky toolbar is excluded from offset
  dadesEnv.setToolbarPosition('static');
  dadesEnv.roInstances[0].trigger();
  assert.equal(dadesEnv.props.get('--sticky-offset-top'), '72px', 'static .observatori-toolbar is excluded from --sticky-offset-top');

  // Crossing the 768px breakpoint without toolbar height changing updates --sticky-offset-top via matchMedia
  const mqlEnv = makeMockEnv({ withResizeObserver: true, withMatchMedia: true, headerHeight: 56, toolbarHeight: 52, toolbarPosition: 'sticky' });
  assert.equal(mqlEnv.props.get('--sticky-offset-top'), '124px', 'initial desktop offset includes sticky toolbar');
  assert.equal((mqlEnv.mqlListeners.get('(max-width: 768px)') || []).length, 1, 'syncStickyHeaderOffset subscribes to (max-width: 768px) matchMedia');
  mqlEnv.setToolbarPosition('static');
  mqlEnv.fireMediaChange('(max-width: 768px)');
  assert.equal(mqlEnv.props.get('--sticky-offset-top'), '72px', 'matchMedia change to mobile excludes static toolbar without ResizeObserver firing');
  mqlEnv.setToolbarPosition('sticky');
  mqlEnv.fireMediaChange('(max-width: 768px)');
  assert.equal(mqlEnv.props.get('--sticky-offset-top'), '124px', 'matchMedia change back to desktop restores sticky toolbar offset');
  const mqlHandle = mqlEnv.sandbox.TransitUtils.syncStickyHeaderOffset();
  assert.equal((mqlEnv.mqlListeners.get('(max-width: 768px)') || []).length, 2, 'second handle registers its own matchMedia listener');
  mqlHandle.disconnect();
  assert.equal((mqlEnv.mqlListeners.get('(max-width: 768px)') || []).length, 1, 'disconnect removes matchMedia listener');

  // Legacy fallback without ResizeObserver uses window resize listener and disconnects cleanly
  const fallbackEnv = makeMockEnv({ withResizeObserver: false, headerHeight: 60, toolbarHeight: null });
  assert.equal(fallbackEnv.props.get('--header-height'), '60px', 'fallback sets initial --header-height');
  assert.equal(fallbackEnv.props.get('--sticky-offset-top'), '76px', 'fallback sets initial --sticky-offset-top');
  assert.equal((fallbackEnv.winListeners.get('resize') || []).length, 1, 'fallback registers window resize listener');
  fallbackEnv.setHeaderHeight(140);
  fallbackEnv.fireResize();
  assert.equal(fallbackEnv.props.get('--header-height'), '140px', 'resize fallback updates --header-height');
  assert.equal(fallbackEnv.props.get('--sticky-offset-top'), '156px', 'resize fallback updates --sticky-offset-top');

  const handle = fallbackEnv.sandbox.TransitUtils.syncStickyHeaderOffset();
  handle.disconnect();
  assert.equal(handle.update(), null, 'disconnected handle becomes a no-op');

  // Missing/0px header does not clobber CSS defaults
  const zeroEnv = makeMockEnv({ withResizeObserver: true, headerHeight: 0, toolbarHeight: null });
  assert.equal(zeroEnv.props.has('--header-height'), false, '0px header does not overwrite CSS --header-height default');
  assert.equal(zeroEnv.props.has('--sticky-offset-top'), false, '0px header does not overwrite CSS --sticky-offset-top default');

  ok('sticky header scroll-padding-top CSS rules and TransitUtils.syncStickyHeaderOffset verified');
}

// ── 6. Explore Map hidden overlays inert, visibility, and Escape focus (WCAG 2.2 SC 2.4.3 / 2.4.7 / 1.3.2) ─
{
  const baseCss = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css');

  // Static CSS checks inside the desktop landing @media (min-width: 960px) block
  const legendDefaultMatch = /body\.is-landing-view\s+\.network-map-legend\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(legendDefaultMatch, 'base.css defines body.is-landing-view .network-map-legend');
  assert.match(legendDefaultMatch[1], /opacity\s*:\s*0\s*;/, 'default desktop .network-map-legend sets opacity: 0');
  assert.match(legendDefaultMatch[1], /visibility\s*:\s*hidden\s*;/, 'default desktop .network-map-legend sets visibility: hidden');
  assert.match(legendDefaultMatch[1], /pointer-events\s*:\s*none\s*;/, 'default desktop .network-map-legend sets pointer-events: none');
  assert.match(legendDefaultMatch[1], /visibility\s+0s\s+linear\s+200ms/, 'default desktop .network-map-legend delays visibility on hide');

  const legendExploreMatch = /body\.is-landing-view\.is-map-explore\s+\.network-map-legend\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(legendExploreMatch, 'base.css defines body.is-landing-view.is-map-explore .network-map-legend');
  assert.match(legendExploreMatch[1], /opacity\s*:\s*1\s*;/, 'explore desktop .network-map-legend sets opacity: 1');
  assert.match(legendExploreMatch[1], /visibility\s*:\s*visible\s*;/, 'explore desktop .network-map-legend sets visibility: visible');
  assert.match(legendExploreMatch[1], /pointer-events\s*:\s*auto\s*;/, 'explore desktop .network-map-legend restores pointer-events: auto');
  assert.match(legendExploreMatch[1], /visibility\s+0s\s+linear\s+0s/, 'explore desktop .network-map-legend switches visibility immediately on show');

  const heroDefaultMatch = /body\.is-landing-view\s+\.landing-hero-card\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(heroDefaultMatch, 'base.css defines body.is-landing-view .landing-hero-card');
  assert.match(heroDefaultMatch[1], /visibility\s+0s\s+linear\s+0s/, 'desktop .landing-hero-card switches visibility immediately on show');

  const sheetDefaultMatch = /body\.is-landing-view\s+\.landing-discovery-sheet\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(sheetDefaultMatch, 'base.css defines body.is-landing-view .landing-discovery-sheet');
  assert.match(sheetDefaultMatch[1], /visibility\s+0s\s+linear\s+0s/, 'desktop .landing-discovery-sheet switches visibility immediately on show');

  const footerDefaultMatch = /body\.is-landing-view\s+\.app-footer\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(footerDefaultMatch, 'base.css defines body.is-landing-view .app-footer');
  assert.match(footerDefaultMatch[1], /visibility\s+0s\s+linear\s+0s/, 'desktop .app-footer switches visibility immediately on show');

  const heroExploreMatch = /body\.is-landing-view\.is-map-explore\s+\.landing-hero-card\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(heroExploreMatch, 'base.css defines body.is-landing-view.is-map-explore .landing-hero-card');
  assert.match(heroExploreMatch[1], /opacity\s*:\s*0\s*;/, 'explore .landing-hero-card sets opacity: 0');
  assert.match(heroExploreMatch[1], /visibility\s*:\s*hidden\s*;/, 'explore .landing-hero-card sets visibility: hidden');
  assert.match(heroExploreMatch[1], /pointer-events\s*:\s*none\s*;/, 'explore .landing-hero-card sets pointer-events: none');
  assert.match(heroExploreMatch[1], /visibility\s+0s\s+linear\s+200ms/, 'explore .landing-hero-card delays visibility on hide');

  const sheetFooterExploreMatch = /body\.is-landing-view\.is-map-explore\s+\.landing-discovery-sheet,\s*\n\s*body\.is-landing-view\.is-map-explore\s+\.app-footer\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(sheetFooterExploreMatch, 'base.css defines explore rule for .landing-discovery-sheet and .app-footer');
  assert.match(sheetFooterExploreMatch[1], /opacity\s*:\s*0\s*;/, 'explore .landing-discovery-sheet and .app-footer set opacity: 0');
  assert.match(sheetFooterExploreMatch[1], /visibility\s*:\s*hidden\s*;/, 'explore .landing-discovery-sheet and .app-footer set visibility: hidden');
  assert.match(sheetFooterExploreMatch[1], /pointer-events\s*:\s*none\s*;/, 'explore .landing-discovery-sheet and .app-footer set pointer-events: none');
  assert.match(sheetFooterExploreMatch[1], /visibility\s+0s\s+linear\s+200ms/, 'explore .landing-discovery-sheet and .app-footer delay visibility on hide');

  // Behavioral VM checks on TransitApp.prototype.setupNetworkMapFullscreen, showLandingView, and showActiveLineView
  const makeClassList = (initial = []) => {
    const set = new Set(initial);
    return {
      add: (...cs) => cs.forEach(c => set.add(c)),
      remove: (...cs) => cs.forEach(c => set.delete(c)),
      toggle: (c, f) => (f === undefined ? (set.has(c) ? (set.delete(c), false) : (set.add(c), true)) : (f ? (set.add(c), true) : (set.delete(c), false))),
      contains: c => set.has(c)
    };
  };

  let activeElement = null;
  const makeNode = (id, { classes = [], children = [] } = {}) => {
    const listeners = new Map();
    const attrs = new Map();
    const node = {
      id,
      inert: false,
      dataset: {},
      title: '',
      classList: makeClassList(classes),
      setAttribute: (k, v) => attrs.set(k, String(v)),
      getAttribute: k => (attrs.has(k) ? attrs.get(k) : null),
      removeAttribute: k => attrs.delete(k),
      contains: el => el === node || children.includes(el),
      focus() { activeElement = node; },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatch(type, ev = {}) {
        const event = { type, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...ev };
        for (const fn of listeners.get(type) || []) fn(event);
        return event;
      }
    };
    return node;
  };

  const heroInput = makeNode('hero-search-input');
  const heroCard = makeNode('landing-hero-card', { children: [heroInput] });
  const discoverySheet = makeNode('landing-discovery-sheet');
  const appFooter = makeNode('app-footer');
  const legend = makeNode('network-map-legend');
  const frame = makeNode('network-map-frame');
  const fsBtn = makeNode('network-map-fullscreen');
  fsBtn.closest = sel => (sel === '.network-map-frame' ? frame : null);
  const landingView = makeNode('view-landing', { classes: ['active'] });
  const activeLineView = makeNode('view-active-line');

  const docListeners = new Map();
  let desktopMatches = true;
  let modalOpen = false;
  const mqListeners = [];
  const bodyClassList = makeClassList(['is-landing-view']);

  const doc = {
    body: { classList: bodyClassList },
    fullscreenEnabled: false,
    fullscreenElement: null,
    title: '',
    get activeElement() { return activeElement; },
    getElementById(id) {
      if (id === 'network-map-fullscreen') return fsBtn;
      if (id === 'network-map-legend') return legend;
      if (id === 'view-landing') return landingView;
      if (id === 'view-active-line') return activeLineView;
      return null;
    },
    querySelector(sel) {
      if (sel === '.landing-hero-card') return heroCard;
      if (sel === '.landing-discovery-sheet') return discoverySheet;
      if (sel === '.app-footer') return appFooter;
      return null;
    },
    querySelectorAll: () => [],
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatch(type, ev = {}) {
      const event = { type, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...ev };
      for (const fn of docListeners.get(type) || []) fn(event);
      return event;
    }
  };

  const win = {
    addEventListener() {},
    matchMedia: () => ({
      get matches() { return desktopMatches; },
      addEventListener(type, fn) {
        if (type === 'change') mqListeners.push(fn);
      }
    }),
    TransitUtils: {
      ModalFocusManager: {
        isOpen: () => modalOpen
      }
    }
  };

  const sandbox = {
    window: win,
    document: doc,
    requestAnimationFrame: fn => fn(),
    setTimeout, clearTimeout, setInterval, clearInterval,
    console, Math, Number, String, Boolean, Array, Object, JSON, Date, RegExp, Map, Set, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.globalThis = sandbox;
  fl.loadMainApp(sandbox);
  vm.runInContext('globalThis.__TransitApp = TransitApp;', sandbox, { filename: 'main-app-export.js' });

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.networkMap = { map: { scrollWheelZoom: { enable() {}, disable() {} }, invalidateSize() {} } };
  app.ensureViewModeControlsExist = () => {};
  app.pauseNetworkMap = () => {};
  app.resumeNetworkMap = () => {};
  app._cancelRailStationRequest = () => {};
  app.renderLandingHeader = () => {};
  app.renderLandingFavoriteLines = () => {};
  app.renderLandingFavorites = () => {};
  app.updateHeaderFavoritesBadge = () => {};

  // 1) Initial desktop landing state: overlays active, legend hidden & inert
  app.setupNetworkMapFullscreen();
  assert.equal(heroCard.inert, false, 'initial desktop landing: .landing-hero-card is not inert');
  assert.equal(discoverySheet.inert, false, 'initial desktop landing: .landing-discovery-sheet is not inert');
  assert.equal(appFooter.inert, false, 'initial desktop landing: .app-footer is not inert');
  assert.equal(legend.inert, true, 'initial desktop landing: #network-map-legend is inert');
  assert.equal(legend.getAttribute('aria-hidden'), 'true', 'initial desktop landing: #network-map-legend has aria-hidden="true"');

  // 2) Entering Explore Map while focus is inside .landing-hero-card moves focus to #network-map-fullscreen
  heroInput.focus();
  assert.equal(doc.activeElement, heroInput, 'precondition: focus starts inside .landing-hero-card');
  fsBtn.dispatch('click');
  assert.equal(bodyClassList.contains('is-map-explore'), true, 'clicking fullscreen toggles is-map-explore on desktop');
  assert.equal(heroCard.inert, true, 'explore mode: .landing-hero-card is inert');
  assert.equal(discoverySheet.inert, true, 'explore mode: .landing-discovery-sheet is inert');
  assert.equal(appFooter.inert, true, 'explore mode: .app-footer is inert');
  assert.equal(legend.inert, false, 'explore mode: #network-map-legend is not inert');
  assert.equal(legend.getAttribute('aria-hidden'), 'false', 'explore mode: #network-map-legend has aria-hidden="false"');
  assert.equal(doc.activeElement, fsBtn, 'entering explore mode moves focus out of hidden overlay to #network-map-fullscreen');

  // 3) Escape respects defaultPrevented and open modals without exiting Explore Map
  doc.dispatch('keydown', { key: 'Escape', defaultPrevented: true });
  assert.equal(bodyClassList.contains('is-map-explore'), true, 'defaultPrevented Escape does not exit Explore Map');
  modalOpen = true;
  doc.dispatch('keydown', { key: 'Escape' });
  assert.equal(bodyClassList.contains('is-map-explore'), true, 'Escape while a modal is open does not exit Explore Map');
  modalOpen = false;

  // 4) Escape exits Explore Map and restores focus to #network-map-fullscreen
  activeElement = null;
  doc.dispatch('keydown', { key: 'Escape' });
  assert.equal(bodyClassList.contains('is-map-explore'), false, 'Escape exits Explore Map');
  assert.equal(heroCard.inert, false, 'Escape exit clears inert on .landing-hero-card');
  assert.equal(discoverySheet.inert, false, 'Escape exit clears inert on .landing-discovery-sheet');
  assert.equal(appFooter.inert, false, 'Escape exit clears inert on .app-footer');
  assert.equal(legend.inert, true, 'Escape exit restores inert on #network-map-legend');
  assert.equal(legend.getAttribute('aria-hidden'), 'true', 'Escape exit restores aria-hidden="true" on #network-map-legend');
  assert.equal(doc.activeElement, fsBtn, 'Escape exit restores focus to #network-map-fullscreen');

  // 5) Resizing below 960px preserves Explore Map mode on mobile landing (mobile also uses floating map)
  fsBtn.dispatch('click');
  assert.equal(bodyClassList.contains('is-map-explore'), true, 're-entered Explore Map before resize');
  desktopMatches = false;
  for (const fn of mqListeners) fn({ matches: false });
  assert.equal(bodyClassList.contains('is-map-explore'), true, 'resizing below 960px preserves Explore Map on mobile landing');
  assert.equal(heroCard.inert, true, 'mobile Explore Map keeps .landing-hero-card inert');
  assert.equal(discoverySheet.inert, true, 'mobile Explore Map keeps .landing-discovery-sheet inert');
  assert.equal(appFooter.inert, true, 'mobile Explore Map keeps .app-footer inert');
  assert.equal(legend.inert, false, 'mobile Explore Map keeps #network-map-legend interactive');
  assert.equal(legend.getAttribute('aria-hidden'), 'false', 'mobile Explore Map keeps aria-hidden="false" on #network-map-legend');
  fsBtn.dispatch('click');
  assert.equal(bodyClassList.contains('is-map-explore'), false, 'clicking fullscreen exits mobile Explore Map');

  // 6) Navigating to line tracker view from desktop Explore Map clears inert on shared .app-footer
  desktopMatches = true;
  for (const fn of mqListeners) fn({ matches: true });
  fsBtn.dispatch('click');
  assert.equal(appFooter.inert, true, 'precondition: .app-footer is inert in Explore Map');
  app.showActiveLineView();
  assert.equal(bodyClassList.contains('is-landing-view'), false, 'showActiveLineView removes is-landing-view');
  assert.equal(bodyClassList.contains('is-map-explore'), false, 'showActiveLineView removes is-map-explore');
  assert.equal(heroCard.inert, false, 'showActiveLineView clears inert on .landing-hero-card');
  assert.equal(discoverySheet.inert, false, 'showActiveLineView clears inert on .landing-discovery-sheet');
  assert.equal(appFooter.inert, false, 'showActiveLineView clears inert on shared .app-footer');
  assert.equal(legend.inert, false, 'showActiveLineView clears inert on #network-map-legend');
  assert.equal(legend.getAttribute('aria-hidden'), 'false', 'showActiveLineView sets aria-hidden="false" on #network-map-legend');

  // 7) Returning to desktop landing view re-hides #network-map-legend
  app.showLandingView();
  assert.equal(bodyClassList.contains('is-landing-view'), true, 'showLandingView restores is-landing-view');
  assert.equal(heroCard.inert, false, 'showLandingView keeps .landing-hero-card interactive');
  assert.equal(appFooter.inert, false, 'showLandingView keeps .app-footer interactive');
  assert.equal(legend.inert, true, 'showLandingView re-applies inert to #network-map-legend on desktop');
  assert.equal(legend.getAttribute('aria-hidden'), 'true', 'showLandingView re-applies aria-hidden="true" to #network-map-legend on desktop');

  ok('Explore Map CSS visibility transitions, inert/aria-hidden sync, and Escape/overlay focus management verified');
}

// ── 12. Desktop static fleet badge vs accessible mobile fleet pill button ─
{
  const indexHtml = read('public/index.html');
  const baseCss = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css');

  // 1) Static HTML structure
  const pillMatch = /<button\b([^>]*\bid="network-map-fleet-pill"[^>]*)>([\s\S]*?)<\/button>/i.exec(indexHtml);
  assert.ok(pillMatch, 'index.html contains #network-map-fleet-pill button');
  const pillAttrs = pillMatch[1];
  const pillInner = pillMatch[2];
  assert.equal(getAttr(pillAttrs, 'aria-expanded'), 'false', '#network-map-fleet-pill starts collapsed');
  assert.ok(getAttr(pillAttrs, 'aria-label'), '#network-map-fleet-pill declares an initial aria-label before counts load');
  assert.equal(getAttr(pillAttrs, 'data-i18n-aria-label'), 'netMap.fleetPillAria', '#network-map-fleet-pill binds netMap.fleetPillAria for pre-load localization');

  // Static #network-map-fleet-badge must be outside #network-map-fleet-pill
  assert.ok(/<span\b[^>]*\bid="network-map-fleet-badge"[^>]*>/.test(indexHtml), 'index.html contains #network-map-fleet-badge');
  assert.ok(!/id="network-map-fleet-badge"/.test(pillInner), '#network-map-fleet-badge is a sibling outside #network-map-fleet-pill');

  // Inside #network-map-fleet-pill: #network-map-fleet-full, accessible #network-map-fleet-compact, hidden chevron
  assert.ok(/<span\b[^>]*\bid="network-map-fleet-full"[^>]*>/.test(pillInner), '#network-map-fleet-pill contains #network-map-fleet-full');
  const compactMatch = /<span\b([^>]*\bid="network-map-fleet-compact"[^>]*)>/i.exec(pillInner);
  assert.ok(compactMatch, '#network-map-fleet-pill contains #network-map-fleet-compact');
  assert.equal(getAttr(compactMatch[1], 'aria-hidden'), null, '#network-map-fleet-compact must not set aria-hidden="true"');
  const chevronMatch = /<svg\b([^>]*class="[^"]*\bnetwork-map-fleet-chevron\b[^"]*"[^>]*)>/i.exec(pillInner);
  assert.ok(chevronMatch, '#network-map-fleet-pill contains .network-map-fleet-chevron');
  assert.equal(getAttr(chevronMatch[1], 'aria-hidden'), 'true', '.network-map-fleet-chevron keeps aria-hidden="true"');

  // 2) CSS breakpoint visibility: display: none by default (no display: contents), mobile swaps badge & pill
  const defaultPillRule = /(?:^|\n)\.network-map-fleet-pill\s*\{([^}]*)\}/.exec(baseCss);
  assert.ok(defaultPillRule, 'base.css defines default .network-map-fleet-pill rule');
  assert.ok(/display:\s*none\b/.test(defaultPillRule[1]), '.network-map-fleet-pill uses display: none outside mobile');
  assert.ok(!/display:\s*contents\b/.test(defaultPillRule[1]), '.network-map-fleet-pill does not use display: contents');

  const mobileStart = baseCss.indexOf('@media (max-width: 959px)');
  assert.ok(mobileStart > 0, 'base.css defines @media (max-width: 959px)');
  let depth = 0;
  let mobileEnd = mobileStart;
  for (let i = baseCss.indexOf('{', mobileStart); i < baseCss.length; i++) {
    if (baseCss[i] === '{') depth++;
    else if (baseCss[i] === '}' && --depth === 0) { mobileEnd = i + 1; break; }
  }
  const mobileCss = baseCss.slice(mobileStart, mobileEnd);
  assert.ok(/#network-map-fleet-badge[\s\S]*?display:\s*none\b/.test(mobileCss), 'mobile landing hides static #network-map-fleet-badge');
  assert.ok(/body\.is-landing-view\s+\.network-map-fleet-pill\s*\{[^}]*display:\s*inline-flex\b/.test(mobileCss), 'mobile landing shows .network-map-fleet-pill as inline-flex');
  assert.ok(/body\.is-landing-view\s+\.network-map-fleet-pill\s+\.network-map-fleet-full\s*\{[^}]*display:\s*none\b/.test(mobileCss), 'mobile collapsed pill hides .network-map-fleet-full');
  assert.ok(/body\.is-landing-view\s+\.network-map-fleet-pill\.is-expanded\s+\.network-map-fleet-full\s*\{[^}]*display:\s*inline\b/.test(mobileCss), 'mobile expanded pill shows .network-map-fleet-full');
  assert.ok(/body\.is-landing-view\s+\.network-map-fleet-pill\.is-expanded\s+\.network-map-fleet-compact\s*\{[^}]*display:\s*none\b/.test(mobileCss), 'mobile expanded pill hides .network-map-fleet-compact');

  // 3) Behavioral checks: updateNetworkMapBadge(), mobile-only click guard, desktop matchMedia reset, matchMedia fallback
  const makeMockEl = (initialAttrs = {}) => {
    const attrs = new Map(Object.entries(initialAttrs));
    const classes = new Set();
    const listeners = new Map();
    return {
      textContent: '—',
      dataset: {},
      classList: {
        add(c) { classes.add(c); },
        remove(c) { classes.delete(c); },
        contains(c) { return classes.has(c); },
        toggle(c) {
          if (classes.has(c)) { classes.delete(c); return false; }
          classes.add(c); return true;
        }
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatch(type) {
        for (const fn of (listeners.get(type) || [])) fn();
      }
    };
  };

  const badgeEl = makeMockEl();
  const fullEl = makeMockEl();
  const compactEl = makeMockEl();
  const pillEl = makeMockEl({ 'aria-expanded': 'false', 'aria-label': 'Estat de la flota en directe' });
  const elMap = new Map([
    ['network-map-fleet-badge', badgeEl],
    ['network-map-fleet-full', fullEl],
    ['network-map-fleet-compact', compactEl],
    ['network-map-fleet-pill', pillEl]
  ]);

  let isDesktop = false;
  const mqListeners = [];
  const win = {
    addEventListener() {},
    matchMedia: () => ({
      get matches() { return isDesktop; },
      addEventListener(type, fn) {
        if (type === 'change') mqListeners.push(fn);
      }
    }),
    ArriboI18n: {
      t(k, v) {
        if (k === 'netMap.busesSplit') return `${v.total} busos · ${v.live} en directe · ${v.estimated} estimats`;
        if (k === 'netMap.busesLive') return `${v.total} busos en directe`;
        if (k === 'netMap.noBusesNow') return 'Sense autobusos ara mateix';
        if (k === 'netMap.trainMany') return `${v.n} trens`;
        return k;
      }
    },
    TransitUtils: {
      t(k, v, fb) { return win.ArriboI18n ? win.ArriboI18n.t(k, v) : (fb ?? k); }
    }
  };
  const doc = {
    body: { classList: { contains: () => true, add() {}, remove() {} } },
    getElementById: id => elMap.get(id) || null
  };

  const sandbox = {
    window: win,
    document: doc,
    setTimeout, clearTimeout, setInterval, clearInterval,
    console, Math, Number, String, Boolean, Array, Object, JSON, Date, RegExp, Map, Set, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.globalThis = sandbox;
  fl.loadMainApp(sandbox);
  vm.runInContext('globalThis.__TransitApp = TransitApp;', sandbox, { filename: 'main-app-export.js' });

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.networkMap = {
    lineFilter: 'all',
    fleetCounts: () => ({ total: 12, live: 10, estimated: 2 }),
    trainCounts: () => ({ total: 3, inView: false, stale: 0 })
  };

  // updateNetworkMapBadge populates all three spans and removes initial aria-label
  app.updateNetworkMapBadge();
  assert.equal(badgeEl.textContent, '12 busos · 10 en directe · 2 estimats · 3 trens', 'updateNetworkMapBadge writes full count to #network-map-fleet-badge');
  assert.equal(fullEl.textContent, '12 busos · 10 en directe · 2 estimats · 3 trens', 'updateNetworkMapBadge writes full count to #network-map-fleet-full');
  assert.equal(compactEl.textContent, '12 busos', 'updateNetworkMapBadge writes short count to #network-map-fleet-compact');
  assert.equal(pillEl.getAttribute('aria-label'), null, 'updateNetworkMapBadge removes initial aria-label from #network-map-fleet-pill');

  // Zero-bus branch also populates all three spans and keeps aria-label removed
  pillEl.setAttribute('aria-label', 'Estat de la flota en directe');
  app.networkMap.fleetCounts = () => ({ total: 0, live: 0, estimated: 0 });
  app.updateNetworkMapBadge();
  assert.equal(badgeEl.textContent, 'Sense autobusos ara mateix · 3 trens', 'zero-bus branch updates #network-map-fleet-badge');
  assert.equal(fullEl.textContent, 'Sense autobusos ara mateix · 3 trens', 'zero-bus branch updates #network-map-fleet-full');
  assert.equal(compactEl.textContent, 'Sense autobusos ara mateix', 'zero-bus branch updates #network-map-fleet-compact');
  assert.equal(pillEl.getAttribute('aria-label'), null, 'zero-bus branch removes initial aria-label from #network-map-fleet-pill');

  // setupLandingMapCollapse click guard & desktop viewport reset
  app.setupLandingMapCollapse();
  pillEl.dispatch('click');
  assert.equal(pillEl.classList.contains('is-expanded'), true, 'mobile click expands #network-map-fleet-pill');
  assert.equal(pillEl.getAttribute('aria-expanded'), 'true', 'mobile click sets aria-expanded="true"');

  // Crossing to desktop resets .is-expanded and aria-expanded="false"
  isDesktop = true;
  for (const fn of mqListeners) fn({ matches: true });
  assert.equal(pillEl.classList.contains('is-expanded'), false, 'crossing 960px removes .is-expanded');
  assert.equal(pillEl.getAttribute('aria-expanded'), 'false', 'crossing 960px resets aria-expanded="false"');

  // Clicking on desktop is a no-op
  pillEl.dispatch('click');
  assert.equal(pillEl.classList.contains('is-expanded'), false, 'desktop click does not expand #network-map-fleet-pill');
  assert.equal(pillEl.getAttribute('aria-expanded'), 'false', 'desktop click keeps aria-expanded="false"');

  // Minimal environment without window.matchMedia does not throw and still toggles
  const pillNoMq = makeMockEl({ 'aria-expanded': 'false' });
  const sandboxNoMq = {
    window: { addEventListener() {} },
    document: {
      body: { classList: { contains: () => true, add() {}, remove() {} } },
      getElementById: id => (id === 'network-map-fleet-pill' ? pillNoMq : null)
    },
    setTimeout, clearTimeout, setInterval, clearInterval,
    console, Math, Number, String, Boolean, Array, Object, JSON, Date, RegExp, Map, Set, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandboxNoMq.globalThis = sandboxNoMq;
  fl.loadMainApp(sandboxNoMq);
  vm.runInContext('globalThis.__TransitApp = TransitApp;', sandboxNoMq, { filename: 'main-app-export.js' });
  const appNoMq = Object.create(sandboxNoMq.__TransitApp.prototype);
  appNoMq.setupLandingMapCollapse();
  pillNoMq.dispatch('click');
  assert.equal(pillNoMq.classList.contains('is-expanded'), true, 'without matchMedia, click safely toggles .is-expanded');
  assert.equal(pillNoMq.getAttribute('aria-expanded'), 'true', 'without matchMedia, click safely sets aria-expanded="true"');

  ok('desktop static fleet badge and accessible mobile fleet pill button verified');
}


// ── 7. Landing filter dock overflow clipping & toggle/Escape focus ─────
{
  const css = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css');

  assert.ok(
    /\.landing-op-row\s+\.pill\.is-clipped\s*\{[^}]*visibility:\s*hidden/i.test(css),
    'base.css must hide clipped operator pills with .landing-op-row .pill.is-clipped { visibility: hidden; }'
  );

  const makeClassList = (initial = []) => {
    const set = new Set(initial);
    return {
      add(...names) { names.forEach(n => set.add(n)); },
      remove(...names) { names.forEach(n => set.delete(n)); },
      contains: n => set.has(n),
      toggle(n, force) {
        if (typeof force === 'boolean') {
          if (force) set.add(n);
          else set.delete(n);
          return force;
        }
        if (set.has(n)) { set.delete(n); return false; }
        set.add(n);
        return true;
      }
    };
  };

  let activeElement = null;
  let rowWidth = 380;
  let modalOpen = false;
  const docListeners = new Map();
  const winListeners = new Map();

  const makeBtn = (attrsMap, classes, rectFn) => {
    const attrs = new Map(Object.entries(attrsMap));
    const node = {
      classList: makeClassList(classes),
      inert: false,
      focusCalls: [],
      getAttribute: k => (attrs.has(k) ? attrs.get(k) : null),
      setAttribute(k, v) { attrs.set(k, String(v)); },
      removeAttribute(k) { attrs.delete(k); },
      focus(opts) {
        this.focusCalls.push(opts || null);
        activeElement = this;
      },
      contains: target => target === node,
      closest(sel) {
        if (sel === '[data-op-row-toggle]' && attrs.has('data-op-row-toggle')) return node;
        if (sel === '[data-op-lines-toggle]' && attrs.has('data-op-lines-toggle')) return node;
        if (sel === '[data-filter]' && attrs.has('data-filter')) return node;
        return null;
      },
      getBoundingClientRect: rectFn
    };
    return node;
  };

  const outsideEl = makeBtn({ id: 'outside-el' }, [], () => ({ left: 0, right: 100, width: 100 }));
  const heroCard = { classList: makeClassList(['landing-hero-card']) };

  let currentWrap = null;
  let currentRow = null;
  let currentPills = [];
  let currentToggle = null;
  let rawHtml = '';

  const dock = {
    classList: makeClassList(['pill-group']),
    get innerHTML() { return rawHtml; },
    set innerHTML(html) {
      rawHtml = String(html);
      const wrapMatch = /<div class="([^"]*landing-op-row-wrap[^"]*)">/.exec(rawHtml);
      const wrapClasses = wrapMatch ? wrapMatch[1].split(/\s+/).filter(Boolean) : [];
      currentPills = [];
      const pillRe = /<button\b([^>]*data-filter="([^"]*)"[^>]*)>/g;
      let m;
      let idx = 0;
      while ((m = pillRe.exec(rawHtml)) !== null) {
        const i = idx++;
        const filterVal = m[2];
        const clsMatch = /class="([^"]*)"/.exec(m[1]);
        const cls = clsMatch ? clsMatch[1].split(/\s+/).filter(Boolean) : ['pill'];
        currentPills.push(makeBtn(
          { 'data-filter': filterVal },
          cls,
          () => ({ left: i * 95, right: i * 95 + 90, width: 90 })
        ));
      }
      const hasToggleBtn = rawHtml.includes('data-op-row-toggle="1"');
      currentToggle = hasToggleBtn
        ? makeBtn({ 'data-op-row-toggle': '1' }, ['pill', 'landing-op-row-toggle'], () => ({ left: 370, right: 400, width: 30 }))
        : null;
      currentRow = {
        classList: makeClassList(['landing-op-row']),
        querySelectorAll: sel => (sel === '.pill' ? currentPills : []),
        getBoundingClientRect: () => ({ left: 0, right: rowWidth, width: rowWidth })
      };
      currentWrap = {
        classList: makeClassList(wrapClasses),
        querySelector: sel => (sel === '.landing-op-row' ? currentRow : null)
      };
      // Replacing innerHTML detaches old nodes; drop activeElement to null (simulating body) if it was inside dock
      if (activeElement && activeElement !== outsideEl) {
        activeElement = null;
      }
    },
    contains(target) {
      if (!target) return false;
      if (target === dock || target === currentToggle) return true;
      return currentPills.includes(target);
    },
    querySelector(sel) {
      if (sel === '.landing-op-row-wrap') return currentWrap;
      if (sel === '[data-op-row-toggle]') return currentToggle;
      return null;
    },
    querySelectorAll(sel) {
      if (sel === '[data-filter]') return currentPills;
      return [];
    }
  };

  const doc = {
    get activeElement() { return activeElement; },
    getElementById: id => (id === 'landing-filter-tabs' ? dock : null),
    querySelector: sel => (sel === '.landing-hero-card' ? heroCard : null),
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatch(type, ev = {}) {
      const event = { type, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...ev };
      for (const fn of docListeners.get(type) || []) fn(event);
      return event;
    }
  };

  const win = {
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    dispatch(type, ev = {}) {
      for (const fn of winListeners.get(type) || []) fn(ev);
    },
    TransitUtils: {
      t(k, v, fb) { return win.ArriboI18n ? win.ArriboI18n.t(k, v) : (fb ?? k); },
      ModalFocusManager: {
        isOpen: () => modalOpen
      }
    }
  };

  const sandbox = {
    window: win,
    document: doc,
    console, Math, Number, String, Boolean, Array, Object, JSON, Date, RegExp, Map, Set, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.globalThis = sandbox;
  fl.loadMainApp(sandbox);
  vm.runInContext('globalThis.__TransitApp = TransitApp;', sandbox, { filename: 'main-app-export.js' });

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.landingFilter = 'all';
  app.landingOpRowExpanded = false;
  app.landingOpLinesExpanded = false;
  app.landingOpLineQuery = '';
  app.esc = s => String(s ?? '');
  app.renderLandingOpLinePillsHtml = () => '';
  const ops = ['mataro', 'renfe_rodalies', 'fgc', 'moventis', 'amb', 'tram', 'tmb', 'sagales', 'girona'];
  app.catalogOperators = () => ops.map(id => ({ id, name: id, shortName: id }));
  app.pickerLines = () => ops.map((id, i) => ({ id: `L${i}`, lineRef: `${id}:L${i}`, code: `L${i}`, agencyId: id, mode: id === 'fgc' ? 'rail' : 'bus' }));

  // 1) Collapsed row clips pills overflowing past rowWidth (360px -> pills 0..3 fit, pills 4+ overflow)
  app.renderLandingFilterTabs();
  assert.ok(currentPills.length > 6, 'rendered >6 pills so row toggle is present');
  assert.ok(currentToggle, 'row toggle button rendered');
  for (let i = 0; i < 4; i++) {
    assert.equal(currentPills[i].inert, false, `fitting pill ${i} is not inert`);
    assert.equal(currentPills[i].getAttribute('tabindex'), null, `fitting pill ${i} has no tabindex="-1"`);
    assert.equal(currentPills[i].getAttribute('aria-hidden'), null, `fitting pill ${i} has no aria-hidden`);
    assert.equal(currentPills[i].classList.contains('is-clipped'), false, `fitting pill ${i} is not marked is-clipped`);
  }
  for (let i = 4; i < currentPills.length; i++) {
    assert.equal(currentPills[i].inert, true, `overflowing pill ${i} is inert`);
    assert.equal(currentPills[i].getAttribute('tabindex'), '-1', `overflowing pill ${i} has tabindex="-1"`);
    assert.equal(currentPills[i].getAttribute('aria-hidden'), 'true', `overflowing pill ${i} has aria-hidden="true"`);
    assert.equal(currentPills[i].classList.contains('is-clipped'), true, `overflowing pill ${i} has is-clipped class`);
  }

  // 2) Zero-width layout skips clipping so pills never become permanently inert
  rowWidth = 0;
  win.dispatch('resize');
  for (let i = 0; i < currentPills.length; i++) {
    assert.equal(currentPills[i].inert, false, `zero-width layout clears inert on pill ${i}`);
    assert.equal(currentPills[i].getAttribute('tabindex'), null, `zero-width layout clears tabindex on pill ${i}`);
    assert.equal(currentPills[i].getAttribute('aria-hidden'), null, `zero-width layout clears aria-hidden on pill ${i}`);
    assert.equal(currentPills[i].classList.contains('is-clipped'), false, `zero-width layout clears is-clipped on pill ${i}`);
  }

  // 3) Resize back to 380px re-clips overflowing pills; resizing narrower while a pill is focused moves focus to toggle
  rowWidth = 380;
  win.dispatch('resize');
  assert.equal(currentPills[3].inert, false, 'pill 3 fits at 380px');
  assert.equal(currentPills[4].inert, true, 'pill 4 clips at 380px');
  currentPills[3].focus();
  rowWidth = 290;
  win.dispatch('resize');
  assert.equal(currentPills[3].inert, true, 'pill 3 clips after resizing to 290px');
  assert.equal(doc.activeElement, currentToggle, 'focus on newly clipped pill relocates to [data-op-row-toggle]');
  rowWidth = 380;
  win.dispatch('resize');

  // 4) Expanding via toggle clears clipping on all pills and preserves focus on [data-op-row-toggle]
  currentToggle.focus();
  const prevToggle = currentToggle;
  app.landingOpRowExpanded = true;
  app.renderLandingFilterTabs({ focusToggle: true });
  assert.notEqual(currentToggle, prevToggle, 'dock.innerHTML replaced toggle node');
  assert.equal(doc.activeElement, currentToggle, 'expanding op row restores focus to new [data-op-row-toggle]');
  for (let i = 0; i < currentPills.length; i++) {
    assert.equal(currentPills[i].inert, false, `expanded pill ${i} is not inert`);
    assert.equal(currentPills[i].getAttribute('tabindex'), null, `expanded pill ${i} has no tabindex`);
    assert.equal(currentPills[i].getAttribute('aria-hidden'), null, `expanded pill ${i} has no aria-hidden`);
    assert.equal(currentPills[i].classList.contains('is-clipped'), false, `expanded pill ${i} has no is-clipped`);
  }

  // 5) Escape respects ev.defaultPrevented and ModalFocusManager.isOpen()
  doc.dispatch('keydown', { key: 'Escape', defaultPrevented: true });
  assert.equal(app.landingOpRowExpanded, true, 'defaultPrevented Escape does not collapse op row');
  modalOpen = true;
  doc.dispatch('keydown', { key: 'Escape' });
  assert.equal(app.landingOpRowExpanded, true, 'Escape while a modal is open does not collapse op row');
  modalOpen = false;

  // 6) Escape collapses op row, re-clips overflowing pills, and restores focus to [data-op-row-toggle]
  currentPills[5].focus();
  const escEv = doc.dispatch('keydown', { key: 'Escape' });
  assert.equal(escEv.defaultPrevented, true, 'Escape calls preventDefault when collapsing op row');
  assert.equal(app.landingOpRowExpanded, false, 'Escape collapses op row');
  assert.equal(doc.activeElement, currentToggle, 'Escape restores focus to [data-op-row-toggle]');
  assert.equal(currentPills[4].inert, true, 'Escape re-clips overflowing pills');

  // 7) Clicking outside collapses without stealing focus from outside control
  app.landingOpRowExpanded = true;
  app.renderLandingFilterTabs();
  outsideEl.focus();
  doc.dispatch('click', { target: outsideEl });
  assert.equal(app.landingOpRowExpanded, false, 'outside click collapses op row');
  assert.equal(doc.activeElement, outsideEl, 'outside click does not steal focus from outside element');

  ok('landing filter dock overflow clipping, resize sync, and toggle/Escape focus restoration verified');
}

// ── Observatori scope toggle CSS visibility, overflow, and hit targets ──
{
  const railCss = read('public/css/dades/rail.css');

  const toggleRule = railCss.match(/\.dades-scope-toggle\s*\{([^}]*)\}/);
  assert.ok(toggleRule, 'rail.css defines .dades-scope-toggle rule');
  assert.ok(/min-width:\s*32px/.test(toggleRule[1]), '.dades-scope-toggle enforces >=32px desktop min-width');
  assert.ok(/min-height:\s*32px/.test(toggleRule[1]), '.dades-scope-toggle enforces >=32px desktop min-height');
  assert.ok(/touch-action:\s*manipulation/.test(toggleRule[1]), '.dades-scope-toggle sets touch-action: manipulation');
  assert.ok(/-webkit-tap-highlight-color:\s*transparent/.test(toggleRule[1]), '.dades-scope-toggle sets -webkit-tap-highlight-color: transparent');

  const toggleFocusRule = railCss.match(/\.dades-scope-toggle:focus-visible\s*\{([^}]*)\}/);
  assert.ok(toggleFocusRule, 'rail.css defines .dades-scope-toggle:focus-visible rule');
  assert.ok(/outline:\s*2px\s+solid\s+var\(--focus-ring\)/.test(toggleFocusRule[1]), '.dades-scope-toggle:focus-visible uses standard 2px focus ring');

  const extraCollapsedRule = railCss.match(/\.dades-scope-extra\s*\{([^}]*)\}/);
  assert.ok(extraCollapsedRule, 'rail.css defines .dades-scope-extra rule');
  assert.ok(/visibility:\s*hidden/.test(extraCollapsedRule[1]), 'collapsed .dades-scope-extra sets visibility: hidden');
  assert.ok(/overflow:\s*hidden/.test(extraCollapsedRule[1]), 'collapsed .dades-scope-extra sets overflow: hidden');

  const extraOpenRule = railCss.match(/\.dades-scope-extra\.is-open\s*\{([^}]*)\}/);
  assert.ok(extraOpenRule, 'rail.css defines .dades-scope-extra.is-open rule');
  assert.ok(/visibility:\s*visible/.test(extraOpenRule[1]), 'open .dades-scope-extra.is-open restores visibility: visible');
  assert.ok(/max-height:\s*none/.test(extraOpenRule[1]), 'open .dades-scope-extra.is-open removes max-height cap');
  assert.ok(/overflow:\s*visible/.test(extraOpenRule[1]), 'open .dades-scope-extra.is-open uses overflow: visible');
  assert.ok(!/max-height:\s*220px/.test(railCss), 'rail.css does not cap .dades-scope-extra.is-open at max-height: 220px');

  const mobileMediaMatch = railCss.match(/@media\s*\(max-width:\s*640px\)\s*\{([\s\S]*?)\n\}/);
  assert.ok(mobileMediaMatch, 'rail.css defines @media (max-width: 640px) block');
  const mobileToggleRule = mobileMediaMatch[1].match(/\.dades-scope-toggle\s*\{([^}]*)\}/);
  assert.ok(mobileToggleRule, 'mobile media query styles .dades-scope-toggle');
  assert.ok(/min-width:\s*40px/.test(mobileToggleRule[1]), 'mobile .dades-scope-toggle enforces >=40px min-width');
  assert.ok(/min-height:\s*40px/.test(mobileToggleRule[1]), 'mobile .dades-scope-toggle enforces >=40px min-height');

  ok('Observatori scope toggle CSS visibility, unclipped wrapping, focus ring, and desktop/mobile hit targets verified');
}

// ── 9. Workspace card reorder DOM sync, focus management, labels & live announcements ──
{
  const workspaceCss = read('public/css/screens/line-workspace.css');
  // Static mobile CSS order: 1..6 rules must be removed; #view-explorer-grid scoping and expanded-width layout preserved
  assert.ok(!/\[data-workspace-card="target"\]\s*\{\s*order:\s*1/.test(workspaceCss), 'line-workspace.css removes static mobile order: 1..6 rules');
  assert.ok(/#view-explorer-grid\s+#map-container\b/.test(workspaceCss), 'line-workspace.css scopes #map-container to #view-explorer-grid');
  assert.ok(/#view-explorer-grid\s+\.corridor-section\b/.test(workspaceCss), 'line-workspace.css scopes .corridor-section to #view-explorer-grid');
  assert.ok(/\.explorer-grid\.expanded-width\s+\.line-workspace-panel\s*\{[\s\S]*?display:\s*grid/.test(workspaceCss), 'line-workspace.css styles expanded-width .line-workspace-panel as a grid');
  assert.ok(/\.explorer-grid\.expanded-width\s+\.line-workspace-panel\s+\.stops-browser-card\s*\{[\s\S]*?grid-column:\s*1\s*\/\s*-1/.test(workspaceCss), 'line-workspace.css spans .stops-browser-card across both columns in expanded-width');

  // Verify all 3 locale files define the new parameterized card reorder keys
  for (const lang of ['ca', 'es', 'en']) {
    const src = fl.readConcat(fl.I18N_LOCALE_FILES(lang));
    for (const key of [
      'line.moveUpCard',
      'line.moveDownCard',
      'line.reorderResetCard',
      'line.reorderEntered',
      'line.reorderMoved',
      'line.reorderResetDone',
      'line.reorderExited'
    ]) {
      assert.ok(src.includes(`'${key}':`), `${lang}.js defines ${key}`);
    }
  }

  // Behavioral DOM + focus + labels + #arribo-live-polite test
  const makeClassList = (initial = []) => {
    const set = new Set(initial);
    return {
      add: (...c) => c.forEach(x => set.add(x)),
      remove: (...c) => c.forEach(x => set.delete(x)),
      contains: c => set.has(c),
      toggle: (c, force) => {
        const next = force === undefined ? !set.has(c) : Boolean(force);
        if (next) set.add(c); else set.delete(c);
        return next;
      }
    };
  };

  let activeEl = null;
  let singleCol = false;
  const mqListeners = [];
  const docListeners = new Map();
  const winListeners = new Map();
  const elsById = new Map();
  const moveOps = [];

  const makeEl = (tag, id = '', classes = []) => {
    const attrs = new Map();
    const listeners = new Map();
    const children = [];
    let text = '';
    const el = {
      tagName: tag.toUpperCase(),
      id,
      className: classes.join(' '),
      classList: makeClassList(classes),
      style: {},
      hidden: false,
      disabled: false,
      children,
      parentNode: null,
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        const eventObj = { target: this, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...ev };
        for (const fn of listeners.get(eventObj.type) || []) fn(eventObj);
        return eventObj;
      },
      appendChild(child) {
        if (child.parentNode && Array.isArray(child.parentNode.children)) {
          const i = child.parentNode.children.indexOf(child);
          if (i >= 0) child.parentNode.children.splice(i, 1);
        }
        child.parentNode = this;
        children.push(child);
        return child;
      },
      prepend(child) {
        if (child.parentNode && Array.isArray(child.parentNode.children)) {
          const i = child.parentNode.children.indexOf(child);
          if (i >= 0) child.parentNode.children.splice(i, 1);
        }
        child.parentNode = this;
        children.unshift(child);
        return child;
      },
      insertBefore(child, ref) {
        moveOps.push({ op: 'insertBefore', parent: this.id || this.className, card: child.getAttribute('data-workspace-card') });
        if (child.parentNode && Array.isArray(child.parentNode.children)) {
          const i = child.parentNode.children.indexOf(child);
          if (i >= 0) child.parentNode.children.splice(i, 1);
        }
        child.parentNode = this;
        const idx = children.indexOf(ref);
        if (idx >= 0) children.splice(idx, 0, child);
        else children.push(child);
        return child;
      },
      matches(sel) {
        if (sel === '*') return true;
        if (sel.includes(',')) return sel.split(',').some(p => this.matches(p.trim()));
        if (sel.startsWith('.')) {
          const cls = sel.slice(1);
          return this.classList.contains(cls) || this.className.split(/\s+/).includes(cls);
        }
        const mVal = sel.match(/^\[([^=\]]+)="([^"]*)"\]$/);
        if (mVal) return this.getAttribute(mVal[1]) === mVal[2];
        const mAttr = sel.match(/^\[([^\]]+)\]$/);
        if (mAttr) return this.getAttribute(mAttr[1]) !== null;
        return this.tagName === sel.toUpperCase();
      },
      closest(sel) {
        let cur = this;
        while (cur) {
          if (cur.matches(sel)) return cur;
          cur = cur.parentNode;
        }
        return null;
      },
      contains(other) {
        let cur = other;
        while (cur) {
          if (cur === this) return true;
          cur = cur.parentNode;
        }
        return false;
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = node => {
          for (const ch of node.children) {
            if (ch.matches(sel)) out.push(ch);
            walk(ch);
          }
        };
        walk(this);
        return out;
      },
      querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
      focus() {
        if (!this.disabled && !this.hidden) activeEl = this;
      }
    };
    Object.defineProperty(el, 'textContent', {
      get() { return text; },
      set(v) { text = String(v ?? ''); },
      enumerable: true
    });
    Object.defineProperty(el, 'innerHTML', {
      get() { return ''; },
      set(v) {
        if (el.className === 'card-reorder-bar') {
          children.length = 0;
          const lblMatch = String(v).match(/<span class="card-reorder-label">([\s\S]*?)<\/span>/);
          const lbl = makeEl('span', '', ['card-reorder-label']);
          lbl.textContent = lblMatch ? lblMatch[1] : '';
          el.appendChild(lbl);
          const wrap = makeEl('div', '', ['card-reorder-btns']);
          for (const dir of ['up', 'down', 'reset']) {
            const btn = makeEl('button', '', ['card-reorder-btn']);
            btn.setAttribute('data-reorder-dir', dir);
            const re = new RegExp(`data-reorder-dir="${dir}"[^>]*title="([^"]*)"[^>]*aria-label="([^"]*)"`);
            const m = String(v).match(re);
            if (m) {
              btn.setAttribute('title', m[1]);
              btn.setAttribute('aria-label', m[2]);
            }
            wrap.appendChild(btn);
          }
          el.appendChild(wrap);
        }
      },
      enumerable: true
    });
    if (id) elsById.set(id, el);
    return el;
  };

  const body = makeEl('body');
  activeEl = body;
  const grid = makeEl('section', 'view-explorer-grid', ['explorer-grid', 'line-workspace-grid']);
  const leftPanel = makeEl('div', '', ['line-workspace-panel']);
  const heroEtaGrid = makeEl('section', '', ['hero-eta-grid']);
  const rightPanel = makeEl('div', '', ['line-workspace-map']);
  leftPanel.appendChild(heroEtaGrid);
  grid.appendChild(leftPanel);
  grid.appendChild(rightPanel);
  body.appendChild(grid);

  const cardTitles = {
    target: 'Pl. Tereses',
    departures: 'Properes sortides',
    stops: 'Parades (24)',
    map: 'Mapa en temps real',
    schedule: 'Horari complet',
    telemetry: 'Recorregut de la línia'
  };
  const cards = {};
  for (const id of ['target', 'departures', 'stops', 'map', 'schedule', 'telemetry']) {
    const c = makeEl('div', `card-${id}`);
    c.setAttribute('data-workspace-card', id);
    const h = makeEl(id === 'target' ? 'h2' : 'h3');
    h.textContent = cardTitles[id];
    c.appendChild(h);
    cards[id] = c;
  }
  heroEtaGrid.appendChild(cards.target);
  heroEtaGrid.appendChild(cards.departures);
  leftPanel.appendChild(cards.stops);
  rightPanel.appendChild(cards.map);
  rightPanel.appendChild(cards.schedule);
  rightPanel.appendChild(cards.telemetry);

  const settingsBtn = makeEl('button', 'btn-header-settings');
  const settingsMenu = makeEl('div', 'header-settings-menu');
  const toggleBtn = makeEl('button', 'btn-reorder-cards');
  toggleBtn.appendChild(makeEl('span'));
  settingsMenu.appendChild(toggleBtn);
  const banner = makeEl('div', 'reorder-mode-banner');
  banner.hidden = true;
  const resetBtn = makeEl('button', 'btn-reorder-reset');
  const doneBtn = makeEl('button', 'btn-reorder-done');
  banner.appendChild(resetBtn);
  banner.appendChild(doneBtn);
  const outsideBtn = makeEl('button', 'unrelated-control');
  body.appendChild(settingsBtn);
  body.appendChild(settingsMenu);
  body.appendChild(banner);
  body.appendChild(outsideBtn);

  const storage = new Map();
  const docObj = {
    body,
    documentElement: { lang: 'ca', setAttribute() {} },
    get activeElement() { return activeEl; },
    getElementById(id) { return elsById.get(id) || body.querySelectorAll('*').find(e => e.id === id) || null; },
    querySelector(sel) { return body.querySelector(sel); },
    querySelectorAll(sel) { return body.querySelectorAll(sel); },
    createElement(tag) { return makeEl(tag); },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    }
  };
  const winObj = {
    document: docObj,
    localStorage: {
      getItem: k => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v))
    },
    getComputedStyle: () => ({ display: 'block', visibility: 'visible' }),
    matchMedia(q) {
      return {
        get matches() { return q.includes('1080px') ? singleCol : false; },
        addEventListener(type, fn) { if (type === 'change') mqListeners.push(fn); }
      };
    },
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    requestAnimationFrame: fn => { fn(); return 1; },
    cancelAnimationFrame: () => {}
  };

  const sandbox = {
    window: winObj,
    document: docObj,
    localStorage: winObj.localStorage,
    requestAnimationFrame: winObj.requestAnimationFrame,
    cancelAnimationFrame: winObj.cancelAnimationFrame,
    console, Math, Number, String, Boolean, Array, Object, JSON, Date, RegExp, Map, Set, Promise, Error, isNaN, parseInt, parseFloat, setTimeout, clearTimeout
  };
  sandbox.globalThis = sandbox;
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext([...fl.I18N_LOCALE_FILES('ca'), fl.I18N_ENGINE_FILE], sandbox);
  fl.loadMainApp(sandbox);
  winObj.TransitUtils = winObj.TransitUtils || sandbox.TransitUtils;
  winObj.ArriboI18n = winObj.ArriboI18n || sandbox.ArriboI18n;
  vm.runInContext('globalThis.__TransitApp = TransitApp;', sandbox, { filename: 'main-app-reorder-export.js' });

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.esc = s => String(s ?? '');
  app.mapController = { invalidateSize() {} };
  app.setupWorkspaceCardOrder();

  const cardIdsOf = parent => parent.children.map(c => c.getAttribute('data-workspace-card')).filter(Boolean);

  // Desktop DOM order: LEFT_IDS directly inside .line-workspace-panel, RIGHT_IDS directly inside .line-workspace-map
  assert.deepEqual(cardIdsOf(leftPanel), ['target', 'departures', 'stops'], 'desktop left panel DOM order matches visual order');
  assert.deepEqual(cardIdsOf(rightPanel), ['map', 'schedule', 'telemetry'], 'desktop right panel DOM order matches visual order');
  for (const c of Object.values(cards)) {
    assert.equal(c.style.order, '', 'inline style.order is cleared');
  }

  // All 18 card reorder buttons have distinct card-specific localized aria-label & title
  const allReorderBtns = grid.querySelectorAll('.card-reorder-btn');
  assert.equal(allReorderBtns.length, 18, '6 cards x 3 buttons = 18 reorder buttons');
  const uniqueLabels = new Set(allReorderBtns.map(b => b.getAttribute('aria-label')));
  assert.equal(uniqueLabels.size, 18, 'all 18 card reorder buttons have distinct aria-label values');
  assert.equal(cards.target.querySelector('[data-reorder-dir="up"]').getAttribute('aria-label'), 'Pujar Pl. Tereses');
  assert.equal(cards.map.querySelector('[data-reorder-dir="down"]').getAttribute('aria-label'), 'Baixar Mapa en temps real');

  // Transition 1: Enter reorder mode -> focus moves to #btn-reorder-done, #arribo-live-polite announces
  toggleBtn.focus();
  toggleBtn.dispatchEvent({ type: 'click' });
  assert.equal(docObj.activeElement, doneBtn, 'entering reorder mode moves focus to #btn-reorder-done');
  const livePolite = body.querySelectorAll('div').find(el => el.id === 'arribo-live-polite');
  assert.ok(livePolite, '#arribo-live-polite live region is created');
  assert.ok(livePolite.textContent.includes('ordenació'), 'entering reorder mode announces via #arribo-live-polite');

  // Transition 2a: Move target down (not at boundary) -> DOM order updates, focus stays on down button, live region announces
  const targetBar = cards.target.querySelector('.card-reorder-bar');
  const targetDown = cards.target.querySelector('[data-reorder-dir="down"]');
  const targetUp = cards.target.querySelector('[data-reorder-dir="up"]');
  targetDown.focus();
  targetBar.dispatchEvent({ type: 'click', target: targetDown });
  assert.deepEqual(cardIdsOf(leftPanel), ['departures', 'target', 'stops'], 'moving target down updates DOM order');
  assert.equal(docObj.activeElement, targetDown, 'focus stays on clicked move button when still enabled');
  assert.equal(livePolite.textContent, 'Pl. Tereses mogut a la posició 2 de 3');

  // Transition 2b: Move target down again to bottom boundary -> down becomes disabled, focus moves to opposite up button (never BODY)
  targetBar.dispatchEvent({ type: 'click', target: targetDown });
  assert.deepEqual(cardIdsOf(leftPanel), ['departures', 'stops', 'target'], 'moving target to bottom updates DOM order');
  assert.equal(targetDown.disabled, true, 'down button disables at bottom boundary');
  assert.equal(docObj.activeElement, targetUp, 'boundary disable shifts focus to opposite sibling button instead of BODY');
  assert.equal(livePolite.textContent, 'Pl. Tereses mogut a la posició 3 de 3');

  // Transition 3: Card reset button -> DOM order resets, focus returns to clicked reset button, live region announces
  const targetReset = cards.target.querySelector('[data-reorder-dir="reset"]');
  targetReset.focus();
  targetBar.dispatchEvent({ type: 'click', target: targetReset });
  assert.deepEqual(cardIdsOf(leftPanel), ['target', 'departures', 'stops'], 'card reset restores DOM order');
  assert.equal(docObj.activeElement, targetReset, 'card reset restores focus to the card reset button');
  assert.equal(livePolite.textContent, 'Ordre de seccions restablert');

  // Transition 4a: Exit via Done button -> focus restores to #btn-header-settings, live region announces
  doneBtn.focus();
  doneBtn.dispatchEvent({ type: 'click' });
  assert.equal(docObj.activeElement, settingsBtn, 'Done button restores focus to #btn-header-settings');
  assert.equal(livePolite.textContent, 'Mode d\'ordenació finalitzat');

  // Transition 4b: Re-enter and exit via Escape from a card button -> focus restores to #btn-header-settings
  toggleBtn.dispatchEvent({ type: 'click' });
  targetDown.focus();
  for (const fn of docListeners.get('keydown') || []) {
    fn({ key: 'Escape', defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } });
  }
  assert.equal(docObj.activeElement, settingsBtn, 'Escape from card button restores focus to #btn-header-settings');

  // Programmatic teardown outside reorder UI must not steal unrelated focus
  toggleBtn.dispatchEvent({ type: 'click' });
  outsideBtn.focus();
  app._setWorkspaceReordering(false);
  assert.equal(docObj.activeElement, outsideBtn, 'programmatic teardown does not steal unrelated focus');

  // Viewport switch to mobile (<= 1080px) outside reorder mode syncs all 6 cards directly into #view-explorer-grid
  singleCol = true;
  for (const fn of mqListeners) fn({ matches: true });
  assert.deepEqual(
    cardIdsOf(grid),
    ['target', 'departures', 'map', 'schedule', 'telemetry', 'stops'],
    'mobile viewport switch orders all 6 cards directly inside #view-explorer-grid'
  );

  // Switch back to desktop (> 1080px) restores two-column DOM placement
  singleCol = false;
  for (const fn of mqListeners) fn({ matches: false });
  assert.deepEqual(cardIdsOf(leftPanel), ['target', 'departures', 'stops'], 'returning to desktop restores left panel DOM order');
  assert.deepEqual(cardIdsOf(rightPanel), ['map', 'schedule', 'telemetry'], 'returning to desktop restores right panel DOM order');

  // Hidden card edge case: when schedule is hidden and map moves down past telemetry, if only 1 card is visible, focus falls back to #btn-reorder-done
  cards.schedule.hidden = true;
  toggleBtn.dispatchEvent({ type: 'click' });
  const mapBar = cards.map.querySelector('.card-reorder-bar');
  const mapDown = cards.map.querySelector('[data-reorder-dir="down"]');
  const mapUp = cards.map.querySelector('[data-reorder-dir="up"]');
  mapDown.focus();
  mapBar.dispatchEvent({ type: 'click', target: mapDown });
  assert.equal(mapDown.disabled, true, 'map down button disables when schedule is hidden and map reaches bottom');
  assert.equal(docObj.activeElement, mapUp, 'focus moves to opposite sibling when hidden card is skipped');

  ok('workspace card reorder DOM sync, 4 focus transitions, 18 card-specific labels, and #arribo-live-polite announcements verified');
}

console.log('🎉 ALL ACCESSIBILITY STRUCTURE ASSERTIONS PASSED!');

// =========================================================================
// 13. Shared disclosure helper, trilingual keys, and three disclosure controls
//     (stop-modal .modal-hub-toggle, observatori .stop-heat-col-expand,
//     and bus popup [data-toggle-ghost-notice] live/lang refresh preservation)
// =========================================================================
console.log('\n13. Shared disclosure helpers and dynamic disclosure controls (WCAG 2.2 SC 4.1.2)');

function loadLocaleDict(lang) {
  const sandbox = { window: {} };
  sandbox.globalThis = sandbox.window;
  for (const filePath of fl.I18N_LOCALE_FILES(lang)) {
    vm.runInNewContext(read(filePath), sandbox, { filename: filePath });
  }
  return sandbox.window.__ARRIBO_I18N_DICTS__?.[lang] || {};
}

const localeDicts = {
  ca: loadLocaleDict('ca'),
  es: loadLocaleDict('es'),
  en: loadLocaleDict('en')
};

const REQUIRED_DISCLOSURE_KEYS = [
  'modal.hubToggleExpand',
  'modal.hubToggleCollapse',
  'dades.heatColExpand',
  'dades.heatColCollapse',
  'map.popup.noGpsToggleExpand',
  'map.popup.noGpsToggleCollapse'
];

for (const lang of ['ca', 'es', 'en']) {
  for (const key of REQUIRED_DISCLOSURE_KEYS) {
    const val = localeDicts[lang][key];
    assert.equal(typeof val, 'string', `${lang} must define string key ${key}`);
    assert.ok(val.trim().length > 0, `${lang} key ${key} must be non-empty`);
  }
  assert.ok(localeDicts[lang]['modal.hubToggleExpand'].includes('{count}'), `${lang} modal.hubToggleExpand must include {count}`);
  assert.notEqual(localeDicts[lang]['dades.heatColExpand'], localeDicts[lang]['dades.heatColStopLine'], `${lang} heatColExpand must not reuse static heading`);
  assert.notEqual(localeDicts[lang]['dades.heatColCollapse'], localeDicts[lang]['dades.heatColStopLine'], `${lang} heatColCollapse must not reuse static heading`);
}
ok('all 6 disclosure i18n keys exist and are non-empty across ca, es, and en');

function makeTestTranslator(langRef) {
  return (key, vars) => {
    const dict = localeDicts[langRef.current] || localeDicts.ca;
    let str = dict[key] ?? key;
    if (vars && typeof str === 'string') {
      for (const [k, v] of Object.entries(vars)) {
        str = str.replaceAll(`{${k}}`, String(v));
      }
    }
    return str;
  };
}

function makeMiniClassList(initial = []) {
  const set = new Set(initial);
  return {
    add: (...cls) => cls.forEach(c => set.add(c)),
    remove: (...cls) => cls.forEach(c => set.delete(c)),
    contains: c => set.has(c),
    toggle: (c, force) => {
      const next = force === undefined ? !set.has(c) : Boolean(force);
      if (next) set.add(c);
      else set.delete(c);
      return next;
    }
  };
}

// 13a. Unit tests for syncDisclosureButton, disclosureAttrs, refreshMarkerPopup, clearMarkerPopupState
{
  const a11yWin = {};
  const a11yDoc = { activeElement: null, readyState: 'complete', addEventListener() {} };
  const a11ySandbox = {
    window: a11yWin,
    document: a11yDoc,
    console, Math, Number, String, Boolean, Array, Object, Map, Set, WeakMap, WeakSet, Error, setTimeout, clearTimeout
  };
  a11ySandbox.globalThis = a11yWin;
  a11yWin.document = a11yDoc;
  vm.runInNewContext(read('public/js/shared/a11y.js'), a11ySandbox, { filename: 'public/js/shared/a11y.js' });

  const { syncDisclosureButton, disclosureAttrs, refreshMarkerPopup, clearMarkerPopupState } = a11yWin.__ArriboShared;
  assert.equal(typeof syncDisclosureButton, 'function', 'syncDisclosureButton exported on window.__ArriboShared');
  assert.equal(typeof disclosureAttrs, 'function', 'disclosureAttrs exported on window.__ArriboShared');
  assert.equal(typeof refreshMarkerPopup, 'function', 'refreshMarkerPopup exported on window.__ArriboShared');
  assert.equal(typeof clearMarkerPopupState, 'function', 'clearMarkerPopupState exported on window.__ArriboShared');

  const btnAttrs = new Map();
  const mockBtn = {
    setAttribute: (k, v) => btnAttrs.set(k, String(v)),
    getAttribute: k => (btnAttrs.has(k) ? btnAttrs.get(k) : null)
  };

  assert.throws(() => syncDisclosureButton(mockBtn, { expanded: false, expandLabel: '', collapseLabel: 'Hide' }), /non-empty/);
  assert.throws(() => syncDisclosureButton(mockBtn, { expanded: false, expandLabel: 'Show', collapseLabel: '   ' }), /non-empty/);
  assert.throws(() => disclosureAttrs({ expanded: false, expandLabel: '', collapseLabel: 'Hide' }), /non-empty/);

  syncDisclosureButton(mockBtn, { expanded: false, expandLabel: 'Show more', collapseLabel: 'Show less', controlsId: 'panel-1' });
  assert.equal(mockBtn.getAttribute('aria-expanded'), 'false');
  assert.equal(mockBtn.getAttribute('aria-label'), 'Show more');
  assert.equal(mockBtn.getAttribute('title'), 'Show more');
  assert.equal(mockBtn.getAttribute('aria-controls'), 'panel-1');

  syncDisclosureButton(mockBtn, { expanded: true, expandLabel: 'Show more', collapseLabel: 'Show less', controlsId: 'panel-1' });
  assert.equal(mockBtn.getAttribute('aria-expanded'), 'true');
  assert.equal(mockBtn.getAttribute('aria-label'), 'Show less');
  assert.equal(mockBtn.getAttribute('title'), 'Show less');
  assert.equal(mockBtn.getAttribute('aria-controls'), 'panel-1');

  const attrsStr = disclosureAttrs({ expanded: true, expandLabel: 'Show', collapseLabel: 'Hide "info"', controlsId: 'notice-7' });
  assert.ok(attrsStr.includes('aria-expanded="true"'));
  assert.ok(attrsStr.includes('aria-label="Hide &quot;info&quot;"'));
  assert.ok(attrsStr.includes('title="Hide &quot;info&quot;"'));
  assert.ok(attrsStr.includes('aria-controls="notice-7"'));

  // refreshMarkerPopup unit test (state + focus preservation + popupclose cleanup)
  const makePopupNode = (open) => {
    const toggleAttrs = new Map([['aria-expanded', String(open)]]);
    const toggle = {
      getAttribute: k => toggleAttrs.get(k) ?? null,
      setAttribute: (k, v) => toggleAttrs.set(k, String(v)),
      focus() { a11yDoc.activeElement = toggle; },
      contains: el => el === toggle
    };
    const notice = { classList: makeMiniClassList(open ? ['map-popup-ghost-notice', 'is-open'] : ['map-popup-ghost-notice']) };
    return {
      toggle,
      notice,
      querySelector: sel => (sel === '[data-toggle-ghost-notice]' ? toggle : (sel === '.map-popup-ghost-notice' ? notice : null))
    };
  };

  let popupOpen = false;
  let popupNode = makePopupNode(true);
  const markerEvents = new Map();
  const mockMarker = {
    isPopupOpen: () => popupOpen,
    getPopup: () => ({ getElement: () => popupNode }),
    on: (ev, fn) => {
      if (!markerEvents.has(ev)) markerEvents.set(ev, []);
      markerEvents.get(ev).push(fn);
    },
    emit: ev => { for (const fn of markerEvents.get(ev) || []) fn(); },
    setPopupContent(html) {
      const nextOpen = html.includes('is-open');
      a11yDoc.activeElement = null; // Simulate Leaflet innerHTML replacement dropping focus
      popupNode = makePopupNode(nextOpen);
    }
  };

  // Closed popup skipped when onlyIfOpen: true
  let builtCount = 0;
  const skipped = refreshMarkerPopup(mockMarker, () => { builtCount++; return '<div/>'; }, { onlyIfOpen: true });
  assert.equal(skipped, false, 'refreshMarkerPopup skips closed popup by default');
  assert.equal(builtCount, 0);

  // Open popup preserves open state and restores focus to new toggle button
  popupOpen = true;
  const prevToggle = popupNode.toggle;
  prevToggle.focus();
  let capturedState = null;
  refreshMarkerPopup(mockMarker, ({ ghostNoticeOpen }) => {
    capturedState = ghostNoticeOpen;
    return `<div class="map-popup-ghost-notice${ghostNoticeOpen ? ' is-open' : ''}"></div>`;
  });
  assert.equal(capturedState, true, 'refreshMarkerPopup captures open ghost notice state');
  assert.notEqual(popupNode.toggle, prevToggle, 'setPopupContent replaced toggle DOM node');
  assert.equal(a11yDoc.activeElement, popupNode.toggle, 'refreshMarkerPopup restores focus to replaced toggle button');

  // Closing popup clears tracked state
  mockMarker.emit('popupclose');
  popupNode = { querySelector: () => null };
  let afterCloseState = null;
  refreshMarkerPopup(mockMarker, ({ ghostNoticeOpen }) => {
    afterCloseState = ghostNoticeOpen;
    return '<div/>';
  });
  assert.equal(afterCloseState, false, 'popupclose clears tracked disclosure state');

  ok('shared a11y disclosure & live-popup refresh helpers verified');
}

// 13b. Behavioral VM test: .modal-hub-toggle in stop-modal.js across ca, es, en
const stopModalCheckPromise = (async () => {
  for (const lang of ['ca', 'es', 'en']) {
    const langRef = { current: lang };
    const t = makeTestTranslator(langRef);

    function createEl(tag) {
      const attrs = new Map();
      const listeners = new Map();
      const el = {
        tagName: tag.toUpperCase(),
        id: '',
        className: '',
        hidden: false,
        textContent: '',
        title: '',
        style: {},
        children: [],
        classList: makeMiniClassList(),
        setAttribute: (k, v) => attrs.set(k, String(v)),
        getAttribute: k => (attrs.has(k) ? attrs.get(k) : null),
        appendChild(child) { this.children.push(child); return child; },
        addEventListener(type, fn) {
          if (!listeners.has(type)) listeners.set(type, []);
          listeners.get(type).push(fn);
        },
        click() { for (const fn of listeners.get('click') || []) fn({ target: el }); },
        querySelector(sel) {
          if (sel === '.modal-hub-toggle-count') return this._countSpan || null;
          if (sel === '.modal-hub-toggle') return findByClass(this, 'modal-hub-toggle');
          if (sel === '.modal-hub-pills') return findByClass(this, 'modal-hub-pills');
          return null;
        }
      };
      Object.defineProperty(el, 'innerHTML', {
        get() { return this._html || ''; },
        set(val) {
          this._html = String(val);
          this.children = [];
          this._countSpan = this._html.includes('modal-hub-toggle-count') ? { hidden: false } : null;
        }
      });
      return el;
    }

    function findByClass(root, cls) {
      if ((root.className || '').split(/\s+/).includes(cls)) return root;
      for (const ch of root.children || []) {
        const found = findByClass(ch, cls);
        if (found) return found;
      }
      return null;
    }

    const box = createEl('div');
    box.id = 'modal-hub-connections';
    const doc = {
      readyState: 'complete',
      addEventListener() {},
      getElementById: id => (id === 'modal-hub-connections' ? box : null),
      createElement: tag => createEl(tag)
    };
    const win = {
      document: doc,
      ArriboI18n: { t },
      TransitApp: { prototype: {} },
      TransitUtils: { t, contrastInk: () => '#ffffff' }
    };
    const sandbox = {
      window: win,
      document: doc,
      TransitApp: win.TransitApp,
      console, Math, Number, String, Boolean, Array, Object, Map, Set, WeakMap, WeakSet, Promise, Error, encodeURIComponent, setTimeout, clearTimeout
    };
    sandbox.globalThis = win;

    vm.runInNewContext(read('public/js/shared/a11y.js'), sandbox, { filename: 'public/js/shared/a11y.js' });
    vm.runInNewContext(read('public/js/screens/main/stop-modal.js'), sandbox, { filename: 'public/js/screens/main/stop-modal.js' });

    const appInst = Object.create(win.TransitApp.prototype);
    appInst.activeLineId = '1';
    appInst._createRequest = () => ({
      cancel() {},
      json: async () => ({
        connections: [1, 2, 3, 4, 5].map(i => ({ lineId: `L${i}`, code: `L${i}`, agency: 'Mataró', stopName: `Stop ${i}`, distanceMeters: 50 * i }))
      })
    });

    await appInst.loadModalHubConnections({ lat: 41.54, lon: 2.44 }, '1001');

    const toggleBtn = findByClass(box, 'modal-hub-toggle');
    const pills = findByClass(box, 'modal-hub-pills');
    assert.ok(toggleBtn, `${lang}: .modal-hub-toggle rendered when connections > 3`);
    assert.ok(pills && pills.id, `${lang}: .modal-hub-pills has a stable id`);
    assert.equal(toggleBtn.getAttribute('aria-controls'), pills.id, `${lang}: aria-controls references .modal-hub-pills`);
    assert.equal(toggleBtn.getAttribute('aria-expanded'), 'false');
    const expectedExpand = t('modal.hubToggleExpand', { count: 2 });
    const expectedCollapse = t('modal.hubToggleCollapse');
    assert.equal(toggleBtn.getAttribute('aria-label'), expectedExpand, `${lang}: collapsed aria-label is localized`);
    assert.equal(toggleBtn.getAttribute('title'), expectedExpand, `${lang}: collapsed title is localized`);

    toggleBtn.click();
    const countBadge = toggleBtn._countSpan || findByClass(toggleBtn, 'modal-hub-toggle-count');
    assert.equal(toggleBtn.getAttribute('aria-expanded'), 'true', `${lang}: expanded sets aria-expanded="true"`);
    assert.equal(countBadge.hidden, true, `${lang}: +N badge hides visually when expanded`);
    assert.equal(toggleBtn.getAttribute('aria-label'), expectedCollapse, `${lang}: expanded keeps non-empty localized collapse aria-label`);
    assert.equal(toggleBtn.getAttribute('title'), expectedCollapse, `${lang}: expanded keeps non-empty localized collapse title`);

    toggleBtn.click();
    assert.equal(toggleBtn.getAttribute('aria-expanded'), 'false', `${lang}: second click collapses`);
    assert.equal(countBadge.hidden, false, `${lang}: +N badge reappears on collapse`);
    assert.equal(toggleBtn.getAttribute('aria-label'), expectedExpand, `${lang}: collapse restores expand aria-label`);
  }
  ok('.modal-hub-toggle exposes aria-controls and localized expand/collapse accessible names across ca, es, en');
})();

// 13c. Behavioral VM test: .stop-heat-col-expand in obs-heatmap.js + obs-boot.js across ca, es, en
for (const lang of ['ca', 'es', 'en']) {
  const langRef = { current: lang };
  const t = makeTestTranslator(langRef);

  const mainClickHandlers = [];
  const mainContainer = {
    addEventListener(type, fn) {
      if (type === 'click') mainClickHandlers.push(fn);
    }
  };
  const doc = {
    readyState: 'complete',
    body: { dataset: {} },
    addEventListener() {},
    getElementById: () => null,
    querySelector: sel => (sel === '.observatori-page-container' ? mainContainer : null),
    querySelectorAll: () => []
  };
  const win = {
    document: doc,
    location: { search: '', pathname: '/dades' },
    addEventListener() {},
    ObservatoriApp: function ObservatoriApp() { this.t = t; this.esc = s => String(s ?? '').replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;'); },
    TransitUtils: { esc: s => String(s ?? '') }
  };
  win.ObservatoriApp.prototype.renderCellButton = ({ className, attrs, title, ariaLabel, label, content }) =>
    `<button type="button" class="${className}" ${attrs || ''} title="${title || ''}" aria-label="${ariaLabel || ''}">${content || label || ''}</button>`;
  win.ObservatoriApp.prototype.renderScrollableTableWrapper = ({ content }) => `<div class="wrapper">${content}</div>`;

  const sandbox = {
    window: win,
    document: doc,
    location: win.location,
    console, Math, Number, String, Boolean, Array, Object, Map, Set, WeakMap, WeakSet, Error, URLSearchParams,
    setTimeout, clearTimeout, setInterval: () => 0, clearInterval() {}
  };
  sandbox.globalThis = win;

  vm.runInNewContext(read('public/js/shared/a11y.js'), sandbox, { filename: 'public/js/shared/a11y.js' });
  vm.runInNewContext(read('public/js/screens/observatori/obs-heatmap.js'), sandbox, { filename: 'public/js/screens/observatori/obs-heatmap.js' });
  vm.runInNewContext(read('public/js/screens/observatori/obs-boot.js'), sandbox, { filename: 'public/js/screens/observatori/obs-boot.js' });

  const obs = new win.ObservatoriApp();
  const html = obs.renderStopHeatmap([{
    stopName: 'Plaça de les Tereses',
    lineCode: 'L1',
    hourly: Array.from({ length: 24 }, (_, h) => (h === 8 ? { sampleCount: 6, avgDelay: 2.1, maxDelay: 4, severeLatePct: 0 } : { sampleCount: 0 }))
  }]);

  const tableMatch = /<table\b([^>]*)>/i.exec(html);
  assert.ok(tableMatch, `${lang}: heatmap renders <table>`);
  const tableId = getAttr(tableMatch[1], 'id');
  assert.ok(tableId, `${lang}: heatmap table has an id`);

  const expandBtnBlock = extractTagBlocks(html, 'button').find(b => (getAttr(b.attrs, 'class') || '').includes('stop-heat-col-expand'));
  assert.ok(expandBtnBlock, `${lang}: heatmap renders .stop-heat-col-expand`);
  assert.equal(getAttr(expandBtnBlock.attrs, 'aria-expanded'), 'false');
  assert.equal(getAttr(expandBtnBlock.attrs, 'aria-controls'), tableId);
  assert.equal(getAttr(expandBtnBlock.attrs, 'aria-label'), t('dades.heatColExpand'));
  assert.equal(getAttr(expandBtnBlock.attrs, 'title'), t('dades.heatColExpand'));
  assert.notEqual(getAttr(expandBtnBlock.attrs, 'aria-label'), t('dades.heatColStopLine'));

  // Simulate clicking .stop-heat-col-expand through obs-boot.js delegated handler
  obs.bindEvents();
  const tableEl = { id: tableId, classList: makeMiniClassList(['observatori-table', 'stop-heatmap']) };
  const btnAttrs = new Map([
    ['aria-expanded', 'false'],
    ['aria-label', t('dades.heatColExpand')],
    ['title', t('dades.heatColExpand')],
    ['aria-controls', tableId]
  ]);
  const btnEl = {
    closest: sel => (sel === '.stop-heatmap button.stop-heat-col-expand' ? btnEl : (sel === '.stop-heatmap' ? tableEl : null)),
    setAttribute: (k, v) => btnAttrs.set(k, String(v)),
    getAttribute: k => btnAttrs.get(k) ?? null
  };

  assert.ok(mainClickHandlers.length > 0, `${lang}: obs-boot binds click handler on .observatori-page-container`);
  for (const fn of mainClickHandlers) fn({ target: btnEl, preventDefault() {} });

  assert.equal(tableEl.classList.contains('is-col-expanded'), true, `${lang}: click expands heatmap column`);
  assert.equal(btnEl.getAttribute('aria-expanded'), 'true');
  assert.equal(btnEl.getAttribute('aria-label'), t('dades.heatColCollapse'));
  assert.equal(btnEl.getAttribute('title'), t('dades.heatColCollapse'));

  for (const fn of mainClickHandlers) fn({ target: btnEl, preventDefault() {} });
  assert.equal(tableEl.classList.contains('is-col-expanded'), false, `${lang}: second click collapses heatmap column`);
  assert.equal(btnEl.getAttribute('aria-expanded'), 'false');
  assert.equal(btnEl.getAttribute('aria-label'), t('dades.heatColExpand'));
  assert.equal(btnEl.getAttribute('title'), t('dades.heatColExpand'));
}
ok('.stop-heat-col-expand exposes localized expand/collapse labels and updates on click across ca, es, en');

// 13d. Behavioral VM test: [data-toggle-ghost-notice] live refresh + network refresh + language switch
{
  const langRef = { current: 'ca' };
  const t = makeTestTranslator(langRef);
  const docListeners = new Map();
  let activeElement = null;

  const doc = {
    readyState: 'complete',
    get activeElement() { return activeElement; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    getElementById: () => null,
    querySelector: () => null
  };

  function parseGhostPopupDom(html) {
    const btnBlock = extractTagBlocks(html, 'button').find(b => b.attrs.includes('data-toggle-ghost-notice'));
    const noticeMatch = /<div\b([^>]*class="[^"]*map-popup-ghost-notice[^"]*"[^>]*)>/i.exec(html);
    assert.ok(btnBlock, 'ghost popup renders [data-toggle-ghost-notice] button');
    assert.ok(noticeMatch, 'ghost popup renders .map-popup-ghost-notice container');

    const noticeId = getAttr(noticeMatch[1], 'id');
    const noticeClasses = (getAttr(noticeMatch[1], 'class') || '').split(/\s+/).filter(Boolean);
    const noticeEl = { id: noticeId, classList: makeMiniClassList(noticeClasses) };

    const btnAttrs = new Map();
    for (const name of ['aria-expanded', 'aria-label', 'title', 'aria-controls']) {
      const val = getAttr(btnBlock.attrs, name);
      if (val !== null) btnAttrs.set(name, val);
    }
    const cardEl = {
      querySelector: sel => (sel === '.map-popup-ghost-notice' ? noticeEl : (sel === '[data-toggle-ghost-notice]' ? btnEl : null))
    };
    const btnEl = {
      getAttribute: k => btnAttrs.get(k) ?? null,
      setAttribute: (k, v) => btnAttrs.set(k, String(v)),
      closest: sel => (sel === '[data-toggle-ghost-notice]' ? btnEl : (sel === '.map-popup-card' ? cardEl : null)),
      focus() { activeElement = btnEl; },
      contains: el => el === btnEl
    };
    return {
      btnEl,
      noticeEl,
      querySelector: sel => cardEl.querySelector(sel)
    };
  }

  function createStatefulMarker() {
    let popupOpen = false;
    let popupHtml = '';
    let popupDom = null;
    const listeners = new Map();
    const marker = {
      options: {},
      _latLng: { lat: 41.54, lng: 2.44 },
      addTo() { return marker; },
      setLatLng(ll) { marker._latLng = Array.isArray(ll) ? { lat: ll[0], lng: ll[1] } : ll; return marker; },
      getLatLng() { return marker._latLng; },
      setZIndexOffset() { return marker; },
      setStyle() { return marker; },
      getElement() { return null; },
      on(ev, fn) {
        if (!listeners.has(ev)) listeners.set(ev, []);
        listeners.get(ev).push(fn);
        return marker;
      },
      emit(ev) { for (const fn of listeners.get(ev) || []) fn(); },
      bindPopup(fn) { marker._popupFactory = fn; return marker; },
      openPopup() {
        popupOpen = true;
        popupHtml = typeof marker._popupFactory === 'function' ? marker._popupFactory() : popupHtml;
        popupDom = parseGhostPopupDom(popupHtml);
        return marker;
      },
      closePopup() {
        popupOpen = false;
        popupDom = null;
        activeElement = null;
        marker.emit('popupclose');
        return marker;
      },
      isPopupOpen: () => popupOpen,
      getPopup: () => ({ getElement: () => popupDom }),
      setPopupContent(html) {
        popupHtml = html;
        if (popupOpen) {
          activeElement = null; // Simulate DOM replacement dropping focus
          popupDom = parseGhostPopupDom(html);
        }
        return marker;
      },
      getPopupDom: () => popupDom,
      getPopupHtml: () => popupHtml
    };
    return marker;
  }

  const fakeL = {
    Canvas: { extend: () => function FakeCanvas() {} },
    marker: () => createStatefulMarker(),
    circleMarker: () => createStatefulMarker(),
    divIcon: opts => opts
  };

  const win = {
    document: doc,
    innerWidth: 390,
    L: fakeL,
    ArriboI18n: { t, get lang() { return langRef.current; } },
    TransitUtils: {
      esc: s => String(s ?? '').replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;'),
      contrastInk: () => '#ffffff'
    }
  };
  const sandbox = {
    window: win,
    document: doc,
    L: fakeL,
    console, Math, Number, String, Boolean, Array, Object, Date, RegExp, Map, Set, WeakMap, WeakSet, Error, setTimeout, clearTimeout
  };
  sandbox.globalThis = win;

  vm.runInNewContext(read('public/js/shared/a11y.js'), sandbox, { filename: 'public/js/shared/a11y.js' });
  vm.runInNewContext(read('public/js/features/map/map-helpers.js'), sandbox, { filename: 'public/js/features/map/map-helpers.js' });
  vm.runInNewContext(read('public/js/features/map/map-core.js'), sandbox, { filename: 'public/js/features/map/map-core.js' });
  vm.runInNewContext(read('public/js/features/map/map-vehicles.js'), sandbox, { filename: 'public/js/features/map/map-vehicles.js' });
  vm.runInNewContext(read('public/js/features/map/network-core.js'), sandbox, { filename: 'public/js/features/map/network-core.js' });
  vm.runInNewContext(read('public/js/features/map/network-vehicles.js'), sandbox, { filename: 'public/js/features/map/network-vehicles.js' });

  // Single-line TransitMap live refresh & language switch
  const tm = Object.create(win.TransitMap.prototype);
  tm.map = { removeLayer() {} };
  tm.isItineraryMode = false;
  tm.currentLineId = 'L1';
  tm.busMarkersMap = new Map();
  tm.activePolylineCoords = [];
  tm.secondaryRoutePolyline = null;
  tm.stopMarkers = [];
  tm.secondaryStopMarkers = [];

  const ghostBus = {
    vehicleId: 'EST_L1_1400',
    tripId: 'EST_L1_1400',
    lineCode: 'L1',
    lat: 41.54,
    lon: 2.44,
    isGhostVehicle: true,
    isEstimated: true,
    totalProgress: 25,
    departureTime: '14:00'
  };

  tm.updateBusMarkers([ghostBus], '#009485', '#38bdf8', null, null, 'L1');
  const entry = tm.busMarkersMap.get('EST_L1_1400');
  assert.ok(entry && entry.marker, 'ghost bus marker created');
  entry.marker.openPopup();

  const initialDom = entry.marker.getPopupDom();
  assert.equal(initialDom.btnEl.getAttribute('aria-expanded'), 'false');
  assert.equal(initialDom.btnEl.getAttribute('aria-controls'), initialDom.noticeEl.id, 'aria-controls binds to .map-popup-ghost-notice id');
  assert.equal(initialDom.btnEl.getAttribute('aria-label'), t('map.popup.noGpsToggleExpand'));
  assert.equal(initialDom.noticeEl.classList.contains('is-open'), false);

  // User focuses and clicks [data-toggle-ghost-notice]
  initialDom.btnEl.focus();
  for (const fn of docListeners.get('click') || []) fn({ target: initialDom.btnEl });
  assert.equal(initialDom.noticeEl.classList.contains('is-open'), true, 'clicking ghost toggle opens notice');
  assert.equal(initialDom.btnEl.getAttribute('aria-expanded'), 'true');
  assert.equal(initialDom.btnEl.getAttribute('aria-label'), t('map.popup.noGpsToggleCollapse'));

  // Live telemetry update via updateBusMarkers preserves .is-open and focus
  tm.updateBusMarkers([{ ...ghostBus, totalProgress: 42 }], '#009485', '#38bdf8', null, null, 'L1');
  const refreshedDom = entry.marker.getPopupDom();
  assert.notEqual(refreshedDom.btnEl, initialDom.btnEl, 'live update rebuilt popup DOM');
  assert.equal(refreshedDom.noticeEl.classList.contains('is-open'), true, 'updateBusMarkers preserves open ghost notice');
  assert.equal(refreshedDom.btnEl.getAttribute('aria-expanded'), 'true');
  assert.equal(refreshedDom.btnEl.getAttribute('aria-label'), t('map.popup.noGpsToggleCollapse'));
  assert.equal(doc.activeElement, refreshedDom.btnEl, 'updateBusMarkers restores keyboard focus to ghost toggle');
  assert.ok(entry.marker.getPopupHtml().includes('42%'), 'live update refreshed bus telemetry metrics');

  // Language switch via onLangChange preserves .is-open, focus, and translates labels
  langRef.current = 'en';
  tm.onLangChange();
  const enDom = entry.marker.getPopupDom();
  assert.equal(enDom.noticeEl.classList.contains('is-open'), true, 'onLangChange preserves open ghost notice');
  assert.equal(enDom.btnEl.getAttribute('aria-expanded'), 'true');
  assert.equal(enDom.btnEl.getAttribute('aria-label'), localeDicts.en['map.popup.noGpsToggleCollapse']);
  assert.equal(doc.activeElement, enDom.btnEl, 'onLangChange restores keyboard focus to ghost toggle');

  // NetworkMap redrawLineBuses preserves .is-open and focus
  const nm = Object.create(win.NetworkMap.prototype);
  nm.map = { getZoom: () => 13, removeLayer() {} };
  nm.busLayer = { addLayer() {}, removeLayer() {} };
  nm.busCanvas = {};
  nm.busMarkersMap = new Map();
  nm.busKeysByLine = new Map();
  nm.lineGeometries = new Map([['L1', { color: '#009485', primary: [], secondary: [] }]]);
  nm.busesByLine = new Map([['L1', [ghostBus]]]);
  nm.isLineVisible = () => true;
  nm.themeTokens = () => ({ ring: '#ffffff', neutral: '#64748b', liveDot: '#22c55e', estDot: '#f59e0b' });

  nm.redrawLineBuses('L1');
  const netEntry = nm.busMarkersMap.get('L1|EST_L1_1400');
  assert.ok(netEntry && netEntry.marker, 'network map ghost bus marker created');
  netEntry.marker.openPopup();
  const netInitDom = netEntry.marker.getPopupDom();
  netInitDom.btnEl.focus();
  for (const fn of docListeners.get('click') || []) fn({ target: netInitDom.btnEl });
  assert.equal(netInitDom.noticeEl.classList.contains('is-open'), true);

  nm.busesByLine.set('L1', [{ ...ghostBus, totalProgress: 60 }]);
  nm.redrawLineBuses('L1');
  const netRefreshedDom = netEntry.marker.getPopupDom();
  assert.equal(netRefreshedDom.noticeEl.classList.contains('is-open'), true, 'network-vehicles redrawLineBuses preserves open ghost notice');
  assert.equal(netRefreshedDom.btnEl.getAttribute('aria-expanded'), 'true');
  assert.equal(doc.activeElement, netRefreshedDom.btnEl, 'network-vehicles redrawLineBuses restores keyboard focus');
  assert.ok(netEntry.marker.getPopupHtml().includes('60%'), 'network-vehicles refreshed bus metrics');

  // Layover ghost popup also binds aria-controls and supports ghostNoticeOpen
  const layoverOpenHtml = tm.buildBusPopupHtml({ ...ghostBus, isTerminalLayover: true, fromStop: 'Terminal A' }, { isGhost: true, ghostNoticeOpen: true });
  const layoverDom = parseGhostPopupDom(layoverOpenHtml);
  assert.equal(layoverDom.btnEl.getAttribute('aria-controls'), layoverDom.noticeEl.id);
  assert.equal(layoverDom.btnEl.getAttribute('aria-expanded'), 'true');
  assert.equal(layoverDom.noticeEl.classList.contains('is-open'), true);

  // Closing popup resets state on reopen
  entry.marker.closePopup();
  entry.marker.openPopup();
  assert.equal(entry.marker.getPopupDom().noticeEl.classList.contains('is-open'), false, 'reopened popup starts collapsed after popupclose');

  ok('[data-toggle-ghost-notice] binds aria-controls and preserves open state & focus across live, network, and language refreshes');
}

// ── Mobile landing footer containment & Observatori feed chip wrapping ─
{
  const landingMobileCss = read('public/css/screens/landing-mobile.css');
  const railCss = read('public/css/dades/rail.css');
  const designSystemCss = read('public/css/components/design-system.css');

  const mobileFooterRule = /body\.is-landing-view\s+\.app-footer\s*\{([^}]+)\}/.exec(landingMobileCss);
  assert.ok(mobileFooterRule, 'landing-mobile.css defines body.is-landing-view .app-footer');
  const footerMarginMatch = /\bmargin\s*:\s*([^;]+);/.exec(mobileFooterRule[1]);
  assert.ok(footerMarginMatch, 'mobile landing footer declares margin');
  assert.ok(!/-\d|-\./.test(footerMarginMatch[1]), `mobile landing footer must not use negative margins (got "${footerMarginMatch[1]}")`);
  assert.equal(footerMarginMatch[1].trim(), '0 0.5rem 1rem', 'mobile landing footer uses 0.5rem horizontal inset');

  const tierGroupRule = /\.op-tier-group\s*\{([^}]+)\}/.exec(railCss);
  assert.ok(tierGroupRule, 'rail.css defines .op-tier-group');
  assert.match(tierGroupRule[1], /\bmin-width\s*:\s*0\b/, '.op-tier-group sets min-width: 0');

  const opFeedRule = /\.op-feed\s*\{([^}]+)\}/.exec(railCss);
  assert.ok(opFeedRule, 'rail.css defines .op-feed');
  assert.match(opFeedRule[1], /\bmin-width\s*:\s*0\b/, '.op-feed sets min-width: 0');
  assert.match(opFeedRule[1], /\bmax-width\s*:\s*100%/, '.op-feed sets max-width: 100%');

  const opFeedChipRule = /\.op-feed\s+\.chip\s*,\s*\.op-feed\s+\.op-dropped-chip\s*\{([^}]+)\}/.exec(railCss);
  assert.ok(opFeedChipRule, 'rail.css scopes wrapping rules to .op-feed .chip and .op-feed .op-dropped-chip');
  assert.match(opFeedChipRule[1], /\bwhite-space\s*:\s*normal\b/, '.op-feed .chip sets white-space: normal');
  assert.match(opFeedChipRule[1], /\bmax-width\s*:\s*100%/, '.op-feed .chip sets max-width: 100%');
  assert.match(opFeedChipRule[1], /\boverflow-wrap\s*:\s*anywhere\b/, '.op-feed .chip sets overflow-wrap: anywhere');

  const opFeedDotRule = /\.op-feed\s+\.chip::before\s*\{([^}]+)\}/.exec(railCss);
  assert.ok(opFeedDotRule, 'rail.css defines .op-feed .chip::before');
  assert.match(opFeedDotRule[1], /\bflex-shrink\s*:\s*0\b/, '.op-feed .chip::before sets flex-shrink: 0');

  const globalChipRule = /(?:^|\n)\.chip\s*\{([^}]+)\}/.exec(designSystemCss);
  assert.ok(globalChipRule, 'design-system.css defines global .chip');
  assert.match(globalChipRule[1], /\bwhite-space\s*:\s*nowrap\b/, 'global .chip retains white-space: nowrap');

  ok('mobile landing footer avoids negative horizontal margins and Observatori .op-feed chips wrap cleanly');
}

// ── Localized <title> and dynamic document.title updates (WCAG 2.2 SC 2.4.2, 3.1.2) ─
{
  const loadLocaleDict = (lang, namespaces) => {
    const dicts = {};
    const s = {
      window: {
        ArriboI18n: {
          _register(code, d) { dicts[code] = Object.assign(dicts[code] || {}, d); }
        }
      }
    };
    s.globalThis = s.window;
    for (const file of fl.I18N_LOCALE_FILES(lang, namespaces)) {
      vm.runInNewContext(read(file), s, { filename: file });
    }
    return dicts[lang] || {};
  };

  for (const file of htmlFiles) {
    const html = read(file);
    const titles = extractTagBlocks(html, 'title');
    assert.equal(titles.length, 1, `${file}: must have exactly one <title> element`);
    const titleEl = titles[0];
    assert.ok(titleEl.inner.trim().length > 0, `${file}: <title> must have non-empty Catalan text`);
    const i18nKey = getAttr(titleEl.attrs, 'data-i18n');
    assert.ok(i18nKey, `${file}: <title> must bind a data-i18n key`);

    const nsMatch = /data-i18n-namespaces="([^"]+)"/i.exec(html);
    const namespaces = nsMatch ? nsMatch[1].trim().split(/\s+/) : ['common'];
    for (const lang of ['es', 'en']) {
      const dict = loadLocaleDict(lang, namespaces);
      assert.ok(typeof dict[i18nKey] === 'string' && dict[i18nKey].trim().length > 0, `${file}: ${lang} dictionary defines ${i18nKey}`);
    }
  }

  const mainDicts = {
    ca: loadLocaleDict('ca', ['common', 'main']),
    es: loadLocaleDict('es', ['common', 'main']),
    en: loadLocaleDict('en', ['common', 'main'])
  };
  for (const lang of ['ca', 'es', 'en']) {
    for (const key of ['title.lines', 'title.trains', 'title.activeLine']) {
      assert.ok(typeof mainDicts[lang][key] === 'string' && mainDicts[lang][key].trim().length > 0, `${lang} main dictionary defines ${key}`);
    }
    assert.ok(mainDicts[lang]['title.activeLine'].startsWith('{line}'), `${lang} title.activeLine leads with {line} (G88/G127)`);
  }
  const catalanLeakRe = /\b(temps real|transport públic|busos i trens)\b/i;
  for (const lang of ['es', 'en']) {
    for (const key of ['title.lines', 'title.trains', 'title.activeLine']) {
      assert.doesNotMatch(mainDicts[lang][key], catalanLeakRe, `${lang} ${key} has no Catalan leftovers`);
    }
  }

  // Behavioral VM check on TransitApp.prototype + ArriboI18n.setLang
  const docListeners = new Map();
  const titleNode = {
    tagName: 'TITLE',
    dataset: { i18n: 'title.lines' },
    get textContent() { return doc.title; },
    set textContent(v) { doc.title = String(v); }
  };
  const doc = {
    title: 'Arribo! | Transport públic de Catalunya en temps real',
    readyState: 'complete',
    documentElement: {
      lang: 'ca',
      getAttribute(attr) { return attr === 'data-i18n-namespaces' ? 'common main' : null; }
    },
    body: { classList: { add() {}, remove() {}, toggle() {} }, dataset: {}, style: {} },
    head: { appendChild() {} },
    getElementById: () => null,
    querySelector: () => null,
    querySelectorAll(sel) {
      if (sel === '[data-i18n]') return [titleNode];
      return [];
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    }
  };
  const win = {
    document: doc,
    location: { hash: '', search: '', pathname: '/' },
    history: { replaceState() {}, pushState() {} },
    addEventListener() {},
    localStorage: { getItem: () => null, setItem() {} }
  };
  const sandbox = {
    window: win,
    document: doc,
    CustomEvent: class CustomEvent { constructor(type, init = {}) { this.type = type; this.detail = init.detail; } },
    URLSearchParams,
    console, Math, Number, String, Boolean, Array, Object, Date, RegExp, Map, Set, Promise, Error, setTimeout, clearTimeout
  };
  sandbox.globalThis = win;
  vm.createContext(sandbox);
  for (const lang of ['ca', 'es', 'en']) {
    for (const file of fl.I18N_LOCALE_FILES(lang, ['common', 'main'])) {
      vm.runInContext(read(file), sandbox, { filename: file });
    }
  }
  vm.runInContext(read(fl.I18N_ENGINE_FILE), sandbox, { filename: fl.I18N_ENGINE_FILE });
  vm.runInContext(read('public/js/shared/formatters.js'), sandbox, { filename: 'public/js/shared/formatters.js' });
  vm.runInContext(read('public/js/shared/utils.js'), sandbox, { filename: 'public/js/shared/utils.js' });
  vm.runInContext(read('public/js/screens/main/app-core.js'), sandbox, { filename: 'public/js/screens/main/app-core.js' });
  vm.runInContext(read('public/js/screens/main/landing-catalog.js'), sandbox, { filename: 'public/js/screens/main/landing-catalog.js' });
  vm.runInContext(read('public/js/screens/main/line-status.js'), sandbox, { filename: 'public/js/screens/main/line-status.js' });
  vm.runInContext(read('public/js/screens/main/landing-search.js'), sandbox, { filename: 'public/js/screens/main/landing-search.js' });
  vm.runInContext('globalThis.__TransitApp = TransitApp;', sandbox, { filename: 'export-transit-app.js' });

  const app = Object.create(win.__TransitApp.prototype);
  app.activeLineId = null;
  app.activeLineData = null;
  app.targetStopsByLine = {};
  app.availableLines = [{ id: '1', code: 'L1', name: 'Circular Mataró' }];
  app.catalogAllLines = [];
  app.operators = [{ id: 'mataro', name: 'Mataró Bus', mode: 'bus' }];
  app.catalogOperators = () => app.operators;
  app.pickerLines = () => app.availableLines;
  app.renderLandingFeatures = () => {};
  app.renderLandingFavoriteLines = () => {};
  app.renderLandingFavorites = () => {};
  app.updateHeaderFavoritesBadge = () => {};
  app.resumeNetworkMap = () => {};
  app.pauseNetworkMap = () => {};
  app.ensureViewModeControlsExist = () => {};
  app.setLandingForegroundInert = () => {};
  app._cancelRailStationRequest = () => {};
  app.updateThemeButton = () => {};
  app.renderLandingFilterTabs = () => {};
  app.renderLandingLines = () => {};
  app.renderPickerFilterTabs = () => {};
  app.renderLinePickerHeader = () => {};
  app.renderLinePicker = () => {};
  app.renderDirectionButtons = () => {};
  app.updateTargetFavButton = () => {};
  app.updateCountdownLabel = () => {};
  app.renderLineBanner = () => {};
  app.renderDisruptionsBanner = () => {};
  app.renderRailPanel = () => {};
  app.updateActiveBusesCount = () => {};
  app.populateSelect = () => {};
  app.renderRouteTimeline = () => {};
  app.setStopsViewMode = () => {};
  app.renderStopsBrowser = () => {};
  app.renderMapDirectionLegend = () => {};

  app.setupLandingControls();

  // 1. Single-operator fallback (ops.length <= 1) across ca, en, es
  app.showLandingView();
  assert.equal(doc.title, mainDicts.ca['title.lines'], 'single-operator landing view sets ca title.lines');
  win.ArriboI18n.setLang('en');
  assert.equal(doc.title, mainDicts.en['title.lines'], 'live switch to en updates single-operator landing title');
  assert.doesNotMatch(doc.title, catalanLeakRe);
  win.ArriboI18n.setLang('es');
  assert.equal(doc.title, mainDicts.es['title.lines'], 'live switch to es updates single-operator landing title');
  assert.doesNotMatch(doc.title, catalanLeakRe);

  // 2. Multi-operator with rail across es, en, ca
  app.operators = [
    { id: 'mataro', name: 'Mataró Bus', mode: 'bus' },
    { id: 'rodalies', name: 'Rodalies', mode: 'rail' }
  ];
  app.renderLandingHeader();
  assert.equal(doc.title, mainDicts.es['title.trains'], 'multi-operator rail landing view sets es title.trains');
  win.ArriboI18n.setLang('en');
  assert.equal(doc.title, mainDicts.en['title.trains'], 'live switch to en updates rail landing title');

  // 3. Active line view: optimistic catalog lookup, updateHeaderBrand, and live arribo:lang switch
  app.activeLineId = '1';
  app.activeLineData = null;
  app.showActiveLineView();
  assert.equal(doc.title, 'L1 — Circular Mataró | Live | Arribo!', 'showActiveLineView sets optimistic localized active line title');

  // Language switch before activeLineData finishes loading must still keep line title (not reset to title.lines)
  win.ArriboI18n.setLang('es');
  assert.equal(doc.title, 'L1 — Circular Mataró | Tiempo real | Arribo!', 'arribo:lang updates active line title before activeLineData loads');
  assert.doesNotMatch(doc.title, catalanLeakRe);

  // Full line data via updateHeaderBrand (including name starting with code and name === code)
  app.activeLineData = { id: '1', code: 'L1', name: 'L1 Circular' };
  app.updateHeaderBrand(app.activeLineData);
  assert.equal(doc.title, 'L1 Circular | Tiempo real | Arribo!', 'updateHeaderBrand avoids duplicating code when name starts with code');

  app.activeLineData = { id: 'rodalies:R1', code: 'R1', name: 'R1' };
  app.activeLineId = 'rodalies:R1';
  app.updateHeaderBrand(app.activeLineData);
  assert.equal(doc.title, 'R1 | Tiempo real | Arribo!', 'updateHeaderBrand avoids duplicating code when name equals code');

  win.ArriboI18n.setLang('en');
  assert.equal(doc.title, 'R1 | Live | Arribo!', 'arribo:lang translates active line title with activeLineData to en');
  win.ArriboI18n.setLang('ca');
  assert.equal(doc.title, 'R1 | Temps real | Arribo!', 'arribo:lang translates active line title with activeLineData to ca');

  // 4. Invalid line recovery restores localized landing title
  win.ArriboI18n.setLang('en');
  app.activeLineId = null;
  app.activeLineData = null;
  app.showLandingView();
  assert.equal(doc.title, mainDicts.en['title.trains'], 'returning to landing view restores localized landing title');

  ok('all HTML pages bind localized <title> keys and TransitApp updates document.title across landing, active line, single-operator fallback, and arribo:lang switches');
}

// ── Mobile sheet drag handle ARIA, focus order, scroll-invariant bounds & tap cycling ──
{
  const makeNode = (tagName, initialAttrs = {}) => {
    const listeners = new Map();
    const attrs = new Map(Object.entries(initialAttrs));
    const classes = new Set();
    const children = [];
    const node = {
      tagName: tagName.toUpperCase(),
      className: '',
      dataset: {},
      children,
      get firstChild() { return children[0] || null; },
      prepend(child) { children.unshift(child); },
      insertBefore(child, ref) {
        const idx = children.indexOf(ref);
        if (idx >= 0) children.splice(idx, 0, child);
        else children.push(child);
      },
      appendChild(child) { children.push(child); },
      querySelector(sel) {
        if (sel === '.mobile-sheet-drag-handle') {
          return children.find((c) => c.className === 'mobile-sheet-drag-handle') || null;
        }
        return null;
      },
      classList: {
        add: (c) => classes.add(c),
        remove: (c) => classes.delete(c),
        toggle: (c, f) => (f === undefined ? (classes.has(c) ? classes.delete(c) : classes.add(c)) : (f ? classes.add(c) : classes.delete(c))),
        contains: (c) => classes.has(c)
      },
      setAttribute: (k, v) => attrs.set(k, String(v)),
      getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
      setPointerCapture() {},
      releasePointerCapture() {},
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatch(type, ev = {}) {
        const event = { type, cancelable: true, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...ev };
        for (const fn of listeners.get(type) || []) fn(event);
        return event;
      }
    };
    return node;
  };

  const cssVars = new Map();
  const bodyClasses = new Set(['is-active-line-view', 'is-mobile-line-view']);
  const body = {
    dataset: {},
    classList: {
      add: (c) => bodyClasses.add(c),
      remove: (c) => bodyClasses.delete(c),
      toggle: (c, f) => (f === undefined ? (bodyClasses.has(c) ? bodyClasses.delete(c) : bodyClasses.add(c)) : (f ? bodyClasses.add(c) : bodyClasses.delete(c))),
      contains: (c) => bodyClasses.has(c)
    },
    style: {
      setProperty: (k, v) => cssVars.set(k, String(v)),
      getPropertyValue: (k) => cssVars.get(k) || '',
      removeProperty: (k) => cssVars.delete(k)
    }
  };

  const existingHero = makeNode('div');
  existingHero.className = 'eta-hero-display';
  const card = makeNode('div');
  card.appendChild(existingHero);

  const resizeBar = makeNode('div', {
    'aria-label': 'Alçada del mapa',
    title: 'Arrossega o prem per canviar l\'alçada del mapa'
  });

  const winListeners = new Map();
  const frames = [];
  const mapVars = new Map();
  let mapWrites = 0;
  const mapContainer = {
    style: {
      setProperty: (k, v) => { mapWrites++; mapVars.set(k, String(v)); },
      getPropertyValue: (k) => mapVars.get(k) || '',
      removeProperty: (k) => mapVars.delete(k)
    }
  };
  const sheetTabs = makeNode('div');

  let dirBarBottom = 180;
  const dirBar = { getBoundingClientRect: () => ({ bottom: dirBarBottom, height: 48 }) };
  const appHeader = { getBoundingClientRect: () => ({ bottom: 56, height: 56 }) };

  const win = {
    innerHeight: 812,
    scrollY: 0,
    matchMedia: () => ({ matches: true }),
    addEventListener(type, fn) { winListeners.set(type, fn); }
  };

  const sandbox = {
    window: win,
    requestAnimationFrame: (fn) => frames.push(fn),
    document: {
      body,
      createElement: (tag) => makeNode(tag),
      getElementById: (id) => ({ 'map-resize-bar': resizeBar, 'map-container': mapContainer, 'mobile-sheet-tabs': sheetTabs }[id] || null),
      querySelector: (sel) => {
        if (sel === '#view-active-line .target-card') return card;
        if (sel === '#view-active-line .direction-bar') return dirBar;
        if (sel === '.app-header') return appHeader;
        return null;
      },
      querySelectorAll: () => []
    },
    getComputedStyle: () => ({ marginTop: '200px' }),
    setTimeout, clearTimeout, setInterval, clearInterval,
    console, Math, Number, String, Boolean, Array, Object, JSON, Date, RegExp, Map, Set, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.globalThis = sandbox;
  fl.loadSharedUtils(sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('globalThis.__TransitApp = TransitApp;', sandbox, { filename: 'main-app-mobile-sheet-export.js' });

  let invalidateCount = 0;
  const app = Object.create(sandbox.__TransitApp.prototype);
  app.mapController = { invalidateSize() { invalidateCount++; } };
  app.setupMobileSheetDrag();

  // 1. First-child DOM placement in .target-card (WCAG 2.4.3 Focus Order)
  assert.equal(card.children.length, 2, 'setupMobileSheetDrag inserts handle into .target-card');
  const handle = card.firstChild;
  assert.equal(handle.className, 'mobile-sheet-drag-handle', '.mobile-sheet-drag-handle is prepended as first child of .target-card');
  assert.equal(card.children[1], existingHero, 'existing .target-card content follows the drag handle');

  // 2. Initial ARIA range attributes on load (WCAG 4.1.2)
  assert.equal(handle.getAttribute('role'), 'separator', 'handle exposes role="separator"');
  assert.equal(handle.getAttribute('aria-orientation'), 'horizontal', 'handle exposes aria-orientation="horizontal"');
  assert.equal(handle.getAttribute('aria-controls'), 'map-container', 'handle exposes aria-controls="map-container"');
  assert.equal(handle.getAttribute('tabindex'), '0', 'handle is keyboard focusable');
  assert.equal(handle.getAttribute('aria-label'), 'Alçada del mapa', 'handle copies aria-label from #map-resize-bar');
  assert.equal(handle.getAttribute('title'), 'Arrossega o prem per canviar l\'alçada del mapa', 'handle copies title from #map-resize-bar');
  assert.equal(handle.getAttribute('aria-valuemin'), '56', 'initial aria-valuemin is 56');
  assert.equal(handle.getAttribute('aria-valuemax'), '522', 'initial aria-valuemax is 522 (812 - 180 - 110)');
  assert.equal(handle.getAttribute('aria-valuenow'), '200', 'initial aria-valuenow is 200');
  assert.equal(handle.getAttribute('aria-valuetext'), '200 px', 'initial aria-valuetext is "200 px"');

  // 3. Scroll-invariant aria-valuemax when window.scrollY > 0 and direction-bar rect goes negative
  win.scrollY = 1412;
  dirBarBottom = 180 - 1412; // -1232 in viewport coordinates
  app.syncMobileLineMetrics();
  assert.equal(handle.getAttribute('aria-valuemax'), '522', 'aria-valuemax stays scroll-invariant (522, not 1838) when scrolled');
  assert.equal(handle.getAttribute('aria-valuenow'), '200', 'aria-valuenow remains 200 after scroll metric sync');

  // Short viewport clamping: max >= 136 and presets remain strictly ordered
  win.scrollY = 0;
  win.innerHeight = 320;
  dirBarBottom = 220;
  app.syncMobileLineMetrics();
  assert.equal(handle.getAttribute('aria-valuemin'), '56', 'short viewport keeps aria-valuemin=56');
  assert.equal(handle.getAttribute('aria-valuemax'), '136', 'short viewport enforces aria-valuemax >= 136');
  assert.equal(handle.getAttribute('aria-valuenow'), '136', 'short viewport clamps aria-valuenow to max');
  assert.equal(handle.getAttribute('aria-valuetext'), '136 px', 'short viewport updates aria-valuetext');

  // Restore standard 812px mobile viewport
  win.innerHeight = 812;
  dirBarBottom = 180;
  app.syncMobileLineMetrics();
  assert.equal(handle.getAttribute('aria-valuemax'), '522', 'restored viewport updates aria-valuemax back to 522');

  // Scrolling moves the map controls once per frame, scoped to the map, and skips unchanged values
  app.setupMobileSheetTabs();
  const drain = () => frames.splice(0).forEach((fn) => fn());
  dirBarBottom = 100;
  mapWrites = 0;
  for (let i = 0; i < 5; i++) winListeners.get('scroll')();
  assert.equal(frames.length, 1, 'scroll events in one frame share one update');
  drain();
  assert.equal(mapVars.get('--mobile-map-ctrl-top'), '56px', 'controls follow the direction bar (100 - 56 + 12)');
  assert.equal(cssVars.has('--mobile-map-ctrl-top'), false, 'the variable is not written on <body>');
  winListeners.get('scroll')();
  drain();
  assert.equal(mapWrites, 1, 'an unchanged offset is not written again');
  dirBarBottom = 180;
  app.syncMobileLineMetrics();

  // Periodic refreshes keep identical markup (and so keyboard focus), unless another writer changed it
  let writes = 0;
  const box = { firstChild: null, lastChild: null, set innerHTML(v) { writes++; this.firstChild = this.lastChild = { v }; } };
  app.setHtmlIfChanged(box, '<b>1</b>');
  app.setHtmlIfChanged(box, '<b>1</b>');
  assert.equal(writes, 1, 'identical markup is not rebuilt');
  app.setHtmlIfChanged(box, '<b>2</b>');
  assert.equal(writes, 2, 'changed markup is');
  box.lastChild = { appended: true };
  app.setHtmlIfChanged(box, '<b>2</b>');
  assert.equal(writes, 3, 'content appended by another writer is replaced');

  // 4. Single-pointer click preset cycling: [56, 289, 522] (WCAG 2.5.7)
  // Current is 200 -> next preset above 208 is 289 -> then 522 -> wraps to 56 -> 289
  handle.dispatch('click');
  assert.equal(cssVars.get('--mobile-map-window'), '289px', 'first click cycles from 200px to mid preset 289px');
  assert.equal(handle.getAttribute('aria-valuenow'), '289');
  assert.equal(handle.getAttribute('aria-valuetext'), '289 px');
  handle.dispatch('click');
  assert.equal(cssVars.get('--mobile-map-window'), '522px', 'second click cycles to max preset 522px');
  assert.equal(handle.getAttribute('aria-valuenow'), '522');
  handle.dispatch('click');
  assert.equal(cssVars.get('--mobile-map-window'), '56px', 'third click wraps to min preset 56px');
  assert.equal(handle.getAttribute('aria-valuenow'), '56');

  // Keyboard Enter and Space trigger the same preset cycle
  const enterEv = handle.dispatch('keydown', { key: 'Enter' });
  assert.equal(enterEv.defaultPrevented, true, 'Enter calls preventDefault');
  assert.equal(cssVars.get('--mobile-map-window'), '289px', 'Enter cycles from 56px to 289px');
  const spaceEv = handle.dispatch('keydown', { key: ' ' });
  assert.equal(spaceEv.defaultPrevented, true, 'Space calls preventDefault');
  assert.equal(cssVars.get('--mobile-map-window'), '522px', 'Space cycles from 289px to 522px');

  // 5. Sub-threshold pointer jitter (< 4px) does not drag or suppress click
  handle.dispatch('pointerdown', { pointerType: 'touch', pointerId: 1, clientY: 300 });
  handle.dispatch('pointermove', { pointerType: 'touch', pointerId: 1, clientY: 302 }); // +2px < 4px
  handle.dispatch('pointerup', { pointerType: 'touch', pointerId: 1, clientY: 302 });
  assert.equal(cssVars.get('--mobile-map-window'), '522px', 'pointer move < 4px does not resize');
  assert.equal(card.classList.contains('is-sheet-dragging'), false, 'pointer move < 4px does not add is-sheet-dragging');
  handle.dispatch('click');
  assert.equal(cssVars.get('--mobile-map-window'), '56px', 'tap after < 4px movement still triggers click preset cycle');

  // 6. Drag >= 4px resizes smoothly and suppresses trailing click
  handle.dispatch('pointerdown', { pointerType: 'touch', pointerId: 2, clientY: 200 });
  handle.dispatch('pointermove', { pointerType: 'touch', pointerId: 2, clientY: 260 }); // +60px -> 116px
  assert.equal(card.classList.contains('is-sheet-dragging'), true, 'drag >= 4px adds is-sheet-dragging');
  handle.dispatch('pointerup', { pointerType: 'touch', pointerId: 2, clientY: 260 });
  assert.equal(card.classList.contains('is-sheet-dragging'), false, 'pointerup removes is-sheet-dragging');
  assert.equal(cssVars.get('--mobile-map-window'), '116px', 'drag >= 4px sets --mobile-map-window to 116px');
  assert.equal(handle.getAttribute('aria-valuenow'), '116');
  assert.equal(handle.getAttribute('aria-valuetext'), '116 px');

  handle.dispatch('click');
  assert.equal(cssVars.get('--mobile-map-window'), '116px', 'trailing click immediately after drag is suppressed');

  handle.dispatch('click');
  assert.equal(cssVars.get('--mobile-map-window'), '289px', 'subsequent pure click after drag cycles to next preset');

  // 7. dblclick resets --mobile-map-window and re-syncs ARIA attributes
  handle.dispatch('dblclick');
  assert.equal(cssVars.has('--mobile-map-window'), false, 'dblclick removes --mobile-map-window');
  assert.equal(handle.getAttribute('aria-valuenow'), '200', 'dblclick re-syncs aria-valuenow to default 200');
  assert.equal(handle.getAttribute('aria-valuetext'), '200 px', 'dblclick re-syncs aria-valuetext to "200 px"');
  assert.ok(invalidateCount >= 7, 'mapController.invalidateSize called across preset, drag, and reset actions');

  ok('mobile sheet drag handle prepends first, initializes scroll-invariant ARIA, cycles presets on click/Enter/Space, guards drag vs click, and re-syncs on dblclick');
}

stopModalCheckPromise.then(() => {
  console.log('🎉 ALL ACCESSIBILITY STRUCTURE ASSERTIONS PASSED!');
}).catch(err => {
  console.error(err);
  process.exit(1);
});
