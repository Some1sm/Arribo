'use strict';

/**
 * test/landing_filter_controls_test.js
 *
 * Offline node:vm behavioral tests for landing filter controls in public/js/app.js:
 *  - renderLandingFilterTabs: hasRowToggle threshold (items.length > 6),
 *    aria-expanded, is-op-expanded sync on #landing-filter-tabs and
 *    .landing-hero-card, and _opRowOutsideBound single-bind guard with
 *    outside-click and Escape dismissal.
 *  - Delegated dock handlers (setupLandingControls): [data-op-row-toggle],
 *    [data-op-lines-toggle], [data-filter] auto-collapse & cross-operator
 *    query/expansion reset, and [data-op-line-filter] input updates.
 *  - renderLandingOpLinePillsHtml & updateLandingOpLinePills: 24-line collapse
 *    cap, active-line pinning when collapsed, search filtering, and empty-match
 *    rendering.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const utilsSrc = fs.readFileSync(path.join(ROOT, 'public/js/utils.js'), 'utf8');
const stopFeaturesSrc = fs.readFileSync(path.join(ROOT, 'public/js/stopFeatures.js'), 'utf8');
const appSrc = fs.readFileSync(path.join(ROOT, 'public/js/app.js'), 'utf8');

function ok(msg) {
  console.log(`  ✓ ${msg}`);
}

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(c) { set.add(c); },
    remove(c) { set.delete(c); },
    toggle(c, force) {
      const next = force === undefined ? !set.has(c) : Boolean(force);
      if (next) set.add(c);
      else set.delete(c);
      return next;
    },
    contains(c) { return set.has(c); }
  };
}

function makeElement(id = '', opts = {}) {
  const attrs = new Map();
  const listeners = new Map();
  const descendants = new Set();
  const el = {
    id,
    tagName: opts.tagName || 'DIV',
    value: '',
    hidden: false,
    innerHTML: '',
    textContent: '',
    style: {},
    dataset: {},
    classList: makeClassList(opts.classes || []),
    setAttribute(k, v) { attrs.set(String(k), String(v)); },
    getAttribute(k) { return attrs.has(String(k)) ? attrs.get(String(k)) : null; },
    removeAttribute(k) { attrs.delete(String(k)); },
    hasAttribute(k) { return attrs.has(String(k)); },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    getListeners(type) {
      return listeners.get(type) || [];
    },
    dispatch(type, ev = {}) {
      const event = {
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this.propagationStopped = true; },
        defaultPrevented: false,
        propagationStopped: false,
        ...ev
      };
      for (const fn of listeners.get(type) || []) {
        fn(event);
      }
      return event;
    },
    addDescendant(node) {
      descendants.add(node);
    },
    appendChild(child) {
      if (child) descendants.add(child);
      return child;
    },
    contains(node) {
      return node === el || descendants.has(node);
    }
  };
  return el;
}

function makeDelegatedTarget(matchSelector, props = {}) {
  const attrs = props.attrs || {};
  const node = {
    value: props.value ?? '',
    getAttribute(k) {
      return Object.prototype.hasOwnProperty.call(attrs, k) ? String(attrs[k]) : null;
    },
    closest(sel) {
      return sel === matchSelector ? node : null;
    }
  };
  return node;
}

function createHarness(opts = {}) {
  const dock = makeElement('landing-filter-tabs');
  const heroCard = makeElement('landing-hero-card', { classes: ['landing-hero-card'] });
  const subdockPills = makeElement('landing-op-subdock-pills', { classes: ['landing-op-subdock-pills'] });
  const heroInput = makeElement('landing-hero-search-input', { tagName: 'INPUT' });
  const clearBtn = makeElement('btn-landing-search-clear', { tagName: 'BUTTON' });

  const byId = new Map([
    ['landing-filter-tabs', dock],
    ['landing-hero-search-input', heroInput],
    ['btn-landing-search-clear', clearBtn]
  ]);
  const docListeners = new Map();

  const documentObj = {
    hidden: false,
    readyState: 'complete',
    body: makeElement('body'),
    documentElement: {
      getAttribute: () => 'dark',
      setAttribute() {},
      removeAttribute() {}
    },
    getElementById(id) {
      return byId.get(id) || null;
    },
    querySelector(sel) {
      if (sel === '.landing-hero-card') return heroCard;
      if (sel === '#landing-filter-tabs .landing-op-subdock-pills') {
        return opts.omitSubdockPills ? null : subdockPills;
      }
      return null;
    },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    getListeners(type) {
      return docListeners.get(type) || [];
    },
    dispatch(type, ev = {}) {
      for (const fn of docListeners.get(type) || []) {
        fn(ev);
      }
    },
    createElement(tag) {
      return makeElement('', { tagName: String(tag || 'DIV').toUpperCase() });
    }
  };

  const sandbox = {
    console,
    Math,
    Date,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Map,
    Set,
    RegExp,
    Error,
    Promise,
    JSON,
    Intl,
    URLSearchParams,
    encodeURIComponent,
    decodeURIComponent,
    parseInt,
    parseFloat,
    isNaN,
    isFinite,
    setTimeout: () => 0,
    clearTimeout: () => {},
    setInterval: () => 0,
    clearInterval: () => {},
    navigator: { language: 'ca' },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/' },
    document: documentObj,
    window: null,
    ArriboI18n: opts.i18n || undefined
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = () => {};
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  vm.runInContext(utilsSrc, sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(stopFeaturesSrc, sandbox, { filename: 'public/js/stopFeatures.js' });
  vm.runInContext(`${appSrc}\nthis.__TransitApp = TransitApp;`, sandbox, { filename: 'public/js/app.js' });

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.availableLines = opts.availableLines || [];
  app.catalogAllLines = opts.catalogAllLines || [];
  app.availableOperators = opts.availableOperators || [];
  app.landingFilter = opts.landingFilter || 'all';
  app.landingOpRowExpanded = Boolean(opts.landingOpRowExpanded);
  app.landingOpLinesExpanded = Boolean(opts.landingOpLinesExpanded);
  app.landingOpLineQuery = opts.landingOpLineQuery || '';
  app.landingSearch = '';
  app.landingSearchResults = null;
  app.applyCalls = 0;
  app.renderLandingLinesCalls = 0;
  app.applyLandingFilterToNetworkMap = () => { app.applyCalls++; };
  app.renderLandingLines = () => { app.renderLandingLinesCalls++; };

  return { app, dock, heroCard, subdockPills, documentObj };
}

function buildOperatorCatalog(operatorCount, linesPerOp = 1) {
  const operators = [];
  const availableLines = [];
  const catalogAllLines = [];
  for (let i = 1; i <= operatorCount; i++) {
    const opId = i === 1 ? 'mataro' : `op${i}`;
    operators.push({ id: opId, name: `Operator ${i}`, shortName: `Op${i}` });
    for (let j = 1; j <= linesPerOp; j++) {
      if (opId === 'mataro') {
        availableLines.push({
          id: String(j),
          code: `L${j}`,
          name: `Mataró Line ${j}`,
          agencyId: 'mataro',
          mode: 'bus'
        });
      } else {
        catalogAllLines.push({
          id: `${opId}_${j}`,
          lineRef: `${opId}:B${j}`,
          code: `B${j}`,
          name: `Op${i} Route ${j}`,
          agencyId: opId,
          mode: 'bus',
          openable: true
        });
      }
    }
  }
  return { operators, availableLines, catalogAllLines };
}

function buildManyLines(count, opId = 'tmb') {
  const lines = [];
  for (let i = 1; i <= count; i++) {
    lines.push({
      id: `${opId}_${i}`,
      lineRef: `${opId}:L${i}`,
      code: `L${i}`,
      name: i === 28 ? 'Diagonal Express' : `Route Number ${i}`,
      agencyId: opId,
      mode: 'bus',
      openable: true
    });
  }
  return lines;
}

function runTests() {
  console.log('🧪 Testing landing filter controls (row collapse, floating dropdown, sub-dock line search)...');

  // 1. hasRowToggle threshold (items.length <= 6 vs > 6), aria-expanded, and is-op-expanded sync
  {
    // Exact boundary: 1 ("all") + 1 ("mode:bus") + 4 operators = 6 items -> hasRowToggle === false
    const cat6 = buildOperatorCatalog(4);
    const h6 = createHarness({
      availableOperators: cat6.operators,
      availableLines: cat6.availableLines,
      catalogAllLines: cat6.catalogAllLines,
      landingOpRowExpanded: true
    });
    h6.app.renderLandingFilterTabs();

    assert.ok(!h6.dock.innerHTML.includes('data-op-row-toggle'), '6 items must not render row toggle button');
    assert.ok(!h6.dock.innerHTML.includes('has-toggle'), '6 items must not set has-toggle class');
    assert.equal(h6.dock.classList.contains('is-op-expanded'), false, 'is-op-expanded stays false when hasRowToggle is false');
    assert.equal(h6.heroCard.classList.contains('is-op-expanded'), false, 'hero card is-op-expanded stays false when hasRowToggle is false');

    // Boundary + 1: 1 ("all") + 1 ("mode:bus") + 5 operators = 7 items -> hasRowToggle === true
    const cat7 = buildOperatorCatalog(5);
    const h7 = createHarness({
      availableOperators: cat7.operators,
      availableLines: cat7.availableLines,
      catalogAllLines: cat7.catalogAllLines,
      landingOpRowExpanded: false
    });
    h7.app.renderLandingFilterTabs();

    assert.ok(h7.dock.innerHTML.includes('data-op-row-toggle="1"'), '7 items must render row toggle button');
    assert.ok(h7.dock.innerHTML.includes('has-toggle'), '7 items must add has-toggle class');
    assert.ok(h7.dock.innerHTML.includes('aria-expanded="false"'), 'collapsed row toggle has aria-expanded="false"');
    assert.equal(h7.dock.classList.contains('is-op-expanded'), false);
    assert.equal(h7.heroCard.classList.contains('is-op-expanded'), false);

    // Expanding sets aria-expanded="true" and syncs is-op-expanded on both dock and hero card
    h7.app.landingOpRowExpanded = true;
    h7.app.renderLandingFilterTabs();
    assert.ok(h7.dock.innerHTML.includes('aria-expanded="true"'), 'expanded row toggle has aria-expanded="true"');
    assert.ok(h7.dock.innerHTML.includes('landing-op-row-wrap is-expanded has-toggle'));
    assert.equal(h7.dock.classList.contains('is-op-expanded'), true, 'dock gains is-op-expanded');
    assert.equal(h7.heroCard.classList.contains('is-op-expanded'), true, 'hero card gains is-op-expanded');

    // Collapsing removes is-op-expanded from both
    h7.app.landingOpRowExpanded = false;
    h7.app.renderLandingFilterTabs();
    assert.equal(h7.dock.classList.contains('is-op-expanded'), false);
    assert.equal(h7.heroCard.classList.contains('is-op-expanded'), false);

    ok('renderLandingFilterTabs enforces hasRowToggle (> 6), aria-expanded, and is-op-expanded sync');
  }

  // 2. _opRowOutsideBound single-bind guard, outside-click dismissal, and Escape dismissal
  {
    const cat7 = buildOperatorCatalog(5);
    const h = createHarness({
      availableOperators: cat7.operators,
      availableLines: cat7.availableLines,
      catalogAllLines: cat7.catalogAllLines,
      landingOpRowExpanded: false
    });

    h.app.renderLandingFilterTabs();
    h.app.renderLandingFilterTabs();
    h.app.renderLandingFilterTabs();

    assert.equal(h.app._opRowOutsideBound, true, '_opRowOutsideBound flag set on first render');
    assert.equal(h.documentObj.getListeners('click').length, 1, 'document click listener bound only once');
    assert.equal(h.documentObj.getListeners('keydown').length, 1, 'document keydown listener bound only once');

    // Expand dropdown
    h.app.landingOpRowExpanded = true;
    h.app.renderLandingFilterTabs();
    assert.equal(h.dock.classList.contains('is-op-expanded'), true);

    // Click inside dock does NOT collapse dropdown
    const insideNode = makeElement('inside-pill');
    h.dock.addDescendant(insideNode);
    h.documentObj.dispatch('click', { target: insideNode });
    assert.equal(h.app.landingOpRowExpanded, true, 'click inside #landing-filter-tabs keeps dropdown open');
    assert.equal(h.dock.classList.contains('is-op-expanded'), true);

    // Click outside dock collapses dropdown and updates classes
    const outsideNode = makeElement('outside-el');
    h.documentObj.dispatch('click', { target: outsideNode });
    assert.equal(h.app.landingOpRowExpanded, false, 'click outside #landing-filter-tabs collapses dropdown');
    assert.equal(h.dock.classList.contains('is-op-expanded'), false);
    assert.equal(h.heroCard.classList.contains('is-op-expanded'), false);

    // Re-expand and test keydown: non-Escape does nothing, Escape collapses
    h.app.landingOpRowExpanded = true;
    h.app.renderLandingFilterTabs();
    h.documentObj.dispatch('keydown', { key: 'Enter' });
    assert.equal(h.app.landingOpRowExpanded, true, 'non-Escape keydown leaves dropdown open');

    h.documentObj.dispatch('keydown', { key: 'Escape' });
    assert.equal(h.app.landingOpRowExpanded, false, 'Escape keydown collapses dropdown');
    assert.equal(h.dock.classList.contains('is-op-expanded'), false);
    assert.equal(h.heroCard.classList.contains('is-op-expanded'), false);

    ok('_opRowOutsideBound binds once and dismisses floating dropdown on outside click or Escape');
  }

  // 3. Delegated dock handlers (setupLandingControls): row toggle, lines toggle, filter click, line search input
  {
    const tmbLines = buildManyLines(30, 'tmb');
    const cat = buildOperatorCatalog(5);
    const operators = [...cat.operators, { id: 'tmb', name: 'TMB Bus', shortName: 'TMB' }];
    const catalogAllLines = [...cat.catalogAllLines, ...tmbLines];

    const h = createHarness({
      availableOperators: operators,
      availableLines: cat.availableLines,
      catalogAllLines,
      landingFilter: 'all'
    });
    h.app.setupLandingControls();
    h.app.renderLandingFilterTabs();

    // 3a. [data-op-row-toggle] click opens and closes floating dropdown
    const rowToggleEv = h.dock.dispatch('click', {
      target: makeDelegatedTarget('[data-op-row-toggle]')
    });
    assert.equal(rowToggleEv.defaultPrevented, true);
    assert.equal(rowToggleEv.propagationStopped, true);
    assert.equal(h.app.landingOpRowExpanded, true);
    assert.equal(h.dock.classList.contains('is-op-expanded'), true);
    assert.equal(h.heroCard.classList.contains('is-op-expanded'), true);

    // 3b. [data-filter] click auto-collapses open operator row, selects operator, and calls map/lines refresh
    const pickTmbEv = h.dock.dispatch('click', {
      target: makeDelegatedTarget('[data-filter]', { attrs: { 'data-filter': 'op:tmb' } })
    });
    assert.equal(pickTmbEv.defaultPrevented, true);
    assert.equal(h.app.landingOpRowExpanded, false, 'selecting a filter auto-collapses operator row');
    assert.equal(h.app.landingFilter, 'op:tmb');
    assert.equal(h.app.applyCalls, 1);
    assert.equal(h.app.renderLandingLinesCalls, 1);
    assert.ok(h.dock.innerHTML.includes('data-op-line-filter="1"'), 'sub-dock search input renders for >24 lines');
    assert.ok(h.dock.innerHTML.includes('data-op-lines-toggle="1"'), 'sub-dock expand toggle renders for >24 lines');

    // 3c. [data-op-lines-toggle] toggles landingOpLinesExpanded
    const linesToggleEv = h.dock.dispatch('click', {
      target: makeDelegatedTarget('[data-op-lines-toggle]')
    });
    assert.equal(linesToggleEv.defaultPrevented, true);
    assert.equal(h.app.landingOpLinesExpanded, true);
    assert.ok(h.dock.innerHTML.includes('landing-op-subdock is-expanded'));
    assert.ok(h.dock.innerHTML.includes('Mostra menys'));

    // 3d. [data-op-line-filter] input updates query and refreshes sub-dock pills
    h.dock.dispatch('input', {
      target: makeDelegatedTarget('[data-op-line-filter]', { value: 'diagonal' })
    });
    assert.equal(h.app.landingOpLineQuery, 'diagonal');
    assert.ok(h.subdockPills.innerHTML.includes('data-filter="tmb:L28"'), 'sub-dock pills filtered to matching line');
    assert.ok(!h.subdockPills.innerHTML.includes('data-filter="tmb:L1"'), 'non-matching lines excluded');

    // 3e. Selecting a line within the SAME operator preserves landingOpLineQuery and landingOpLinesExpanded
    h.dock.dispatch('click', {
      target: makeDelegatedTarget('[data-filter]', { attrs: { 'data-filter': 'tmb:L28' } })
    });
    assert.equal(h.app.landingFilter, 'tmb:L28');
    assert.equal(h.app.landingOpLineQuery, 'diagonal', 'same-operator line selection preserves query');
    assert.equal(h.app.landingOpLinesExpanded, true, 'same-operator line selection preserves expanded state');

    // 3f. Switching to a DIFFERENT operator resets landingOpLineQuery and landingOpLinesExpanded
    h.dock.dispatch('click', {
      target: makeDelegatedTarget('[data-filter]', { attrs: { 'data-filter': 'op:mataro' } })
    });
    assert.equal(h.app.landingFilter, 'op:mataro');
    assert.equal(h.app.landingOpLineQuery, '', 'switching operators resets landingOpLineQuery');
    assert.equal(h.app.landingOpLinesExpanded, false, 'switching operators resets landingOpLinesExpanded');

    ok('delegated dock handlers manage row/line toggles, auto-collapse, operator reset, and line search input');
  }

  // 4. renderLandingOpLinePillsHtml & updateLandingOpLinePills: 24-line cap, active pinning, search, empty state
  {
    const tmbLines = buildManyLines(30, 'tmb');
    const lineItems = tmbLines.map(l => ({ value: l.lineRef, label: l.code, line: l }));
    const h = createHarness({ landingFilter: 'op:tmb' });

    // 4a. Collapsed 24-line cap + "+6 més" toggle
    h.app.landingOpLinesExpanded = false;
    h.app.landingOpLineQuery = '';
    const collapsedHtml = h.app.renderLandingOpLinePillsHtml(lineItems);
    const collapsedPills = collapsedHtml.match(/data-filter="[^"]+"/g) || [];
    assert.equal(collapsedPills.length, 24, 'collapsed state renders exactly 24 line pills');
    assert.ok(collapsedHtml.includes('data-op-lines-toggle="1"'), 'collapsed state includes expand button');
    assert.ok(collapsedHtml.includes('+6 més'), 'expand button shows remaining line count');

    // 4b. Active-line pinning when collapsed (active line #28 outside first 24 is pinned first)
    h.app.landingFilter = 'tmb:L28';
    const pinnedHtml = h.app.renderLandingOpLinePillsHtml(lineItems);
    const pinnedPills = pinnedHtml.match(/data-filter="[^"]+"/g) || [];
    assert.equal(pinnedPills.length, 24, 'pinned collapsed state still caps at 24 line pills');
    assert.equal(pinnedPills[0], 'data-filter="tmb:L28"', 'active line beyond cap is pinned at index 0');
    assert.ok(pinnedHtml.includes('class="pill is-active" aria-pressed="true" data-filter="tmb:L28"'));

    // 4c. Expanded renders all 30 pills and "Mostra menys"
    h.app.landingOpLinesExpanded = true;
    const expandedHtml = h.app.renderLandingOpLinePillsHtml(lineItems);
    const expandedPills = expandedHtml.match(/data-filter="[^"]+"/g) || [];
    assert.equal(expandedPills.length, 30, 'expanded state renders all 30 line pills');
    assert.ok(expandedHtml.includes('Mostra menys'), 'expanded toggle label switches to Mostra menys');

    // 4d. Search filters by label (code) and by line name (case-insensitive, trimmed) and hides toggle
    h.app.landingOpLinesExpanded = false;
    h.app.landingOpLineQuery = '  EXPRESS  ';
    const byNameHtml = h.app.renderLandingOpLinePillsHtml(lineItems);
    const byNamePills = byNameHtml.match(/data-filter="[^"]+"/g) || [];
    assert.deepEqual(byNamePills, ['data-filter="tmb:L28"'], 'search matches line.name case-insensitively');
    assert.ok(!byNameHtml.includes('data-op-lines-toggle'), 'search hides +N més toggle button');

    h.app.landingOpLineQuery = 'l29';
    const byCodeHtml = h.app.renderLandingOpLinePillsHtml(lineItems);
    const byCodePills = byCodeHtml.match(/data-filter="[^"]+"/g) || [];
    assert.deepEqual(byCodePills, ['data-filter="tmb:L29"'], 'search matches line code case-insensitively');

    // 4e. Empty-match rendering
    h.app.landingOpLineQuery = 'zzz-no-match';
    const emptyHtml = h.app.renderLandingOpLinePillsHtml(lineItems);
    assert.ok(emptyHtml.includes('class="landing-op-empty"'), 'empty match renders .landing-op-empty');
    assert.ok(emptyHtml.includes('Cap línia trobada'), 'empty match renders fallback label');

    // 4f. updateLandingOpLinePills writes to host and safely no-ops when missing host/items
    h.app._landingOpLineItems = lineItems;
    h.app.landingOpLineQuery = 'diagonal';
    h.app.updateLandingOpLinePills();
    assert.ok(h.subdockPills.innerHTML.includes('data-filter="tmb:L28"'));

    const hMissing = createHarness({ omitSubdockPills: true });
    hMissing.app._landingOpLineItems = lineItems;
    hMissing.app.updateLandingOpLinePills(); // must not throw when host is absent
    h.app._landingOpLineItems = null;
    h.app.updateLandingOpLinePills(); // must not throw when _landingOpLineItems is null

    ok('renderLandingOpLinePillsHtml and updateLandingOpLinePills handle 24-line cap, active pinning, search, and empty state');
  }

  console.log('🎉 ALL LANDING FILTER CONTROLS TESTS PASSED!');
}

runTests();
