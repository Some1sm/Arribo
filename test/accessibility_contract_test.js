/**
 * test/accessibility_contract_test.js
 *
 * Automated WCAG 2.2 & Design System v1 accessibility contract checks:
 *  1. TransitUtils.syncPressedGroup & TransitUtils.syncDisclosure behavior (VM)
 *  2. Valid ARIA parent/child markup (schedule tablist/tab, departure list/listitem)
 *  3. Programmatic localized labels on all 5 search inputs & 4 icon-only buttons
 *  4. PWA update banner keeps native <button> role inside a role="status" live region (VM)
 *  5. Planner segmented groups, disclosure sync, polite live results, h1->h2->h3 order,
 *     and keyboard focus restoration in JourneyControls (VM)
 *  6. Observatori segmented filter pill groups expose role="group", accessible name, and aria-pressed
 */
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..');
const read = f => fs.readFileSync(path.join(root, f), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const indexHtml = read('public/index.html');
const planHtml = read('public/plan.html');
const dadesHtml = read('public/dades.html');
const appJs = read('public/js/app.js');
const utilsJs = read('public/js/utils.js');
const pwaJs = read('public/js/pwa.js');
const planJs = read('public/js/plan.js');
const journeyJs = read('public/js/journeyControls.js');
const obsJs = read('public/js/observatori.js');

function makeMockEl(tag = 'div', extra = {}) {
  const attrs = new Map();
  const classes = new Set();
  const children = [];
  const listeners = new Map();
  return {
    tagName: tag.toUpperCase(),
    id: '',
    type: '',
    className: '',
    textContent: '',
    innerHTML: '',
    hidden: false,
    dataset: {},
    focused: 0,
    children,
    focus() { this.focused++; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    appendChild(child) { children.push(child); return child; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (classes.has(c)) classes.delete(c); else classes.add(c);
        } else if (force) classes.add(c);
        else classes.delete(c);
      },
      contains(c) { return classes.has(c); }
    },
    ...extra
  };
}

function getTagById(html, id) {
  const re = new RegExp(`<[^>]*\\bid="${id}"[^>]*>`, 'i');
  const m = re.exec(html);
  assert.ok(m, `element #${id} must exist`);
  return m[0];
}

console.log('🧪 Testing WCAG 2.2 & Design System v1 accessibility contracts...');

// ── 1. TransitUtils.syncPressedGroup & syncDisclosure (VM) ──────────────
{
  const sandbox = {
    window: {},
    document: { addEventListener() {}, documentElement: { setAttribute() {} } },
    navigator: { onLine: true },
    console,
    Date, Math, Number, String, Array, Object, Map, Set, RegExp, Intl, JSON
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(utilsJs, sandbox, { filename: 'public/js/utils.js' });
  const { syncPressedGroup, syncDisclosure } = sandbox.TransitUtils;
  assert.equal(typeof syncPressedGroup, 'function', 'TransitUtils.syncPressedGroup must be defined');
  assert.equal(typeof syncDisclosure, 'function', 'TransitUtils.syncDisclosure must be defined');

  const btnA = makeMockEl('button');
  const btnB = makeMockEl('button');
  const group = { querySelectorAll: () => [btnA, btnB] };
  syncPressedGroup(group, btnB);
  assert.equal(btnA.classList.contains('active'), false);
  assert.equal(btnA.getAttribute('aria-pressed'), 'false');
  assert.equal(btnB.classList.contains('active'), true);
  assert.equal(btnB.getAttribute('aria-pressed'), 'true');

  syncPressedGroup([btnA, btnB], el => el === btnA, { activeClass: 'is-active' });
  assert.equal(btnA.classList.contains('is-active'), true);
  assert.equal(btnA.getAttribute('aria-pressed'), 'true');
  assert.equal(btnB.classList.contains('is-active'), false);
  assert.equal(btnB.getAttribute('aria-pressed'), 'false');

  const trigger = makeMockEl('button');
  const panel = makeMockEl('div', { id: 'planner-secondary-options' });
  syncDisclosure(trigger, panel, true, { openClass: 'is-open', collapsedClass: 'is-collapsed' });
  assert.equal(trigger.getAttribute('aria-expanded'), 'true');
  assert.equal(trigger.getAttribute('aria-controls'), 'planner-secondary-options');
  assert.equal(trigger.classList.contains('is-open'), true);
  assert.equal(panel.classList.contains('is-collapsed'), false);

  syncDisclosure(trigger, panel, false, { openClass: 'is-open', collapsedClass: 'is-collapsed' });
  assert.equal(trigger.getAttribute('aria-expanded'), 'false');
  assert.equal(trigger.classList.contains('is-open'), false);
  assert.equal(panel.classList.contains('is-collapsed'), true);
  ok('TransitUtils.syncPressedGroup and syncDisclosure synchronize classes and ARIA states');
}

// ── 2. ARIA parent/child hierarchies in index.html & app.js ─────────────
{
  const depList = getTagById(indexHtml, 'departures-list-container');
  const modalDepList = getTagById(indexHtml, 'modal-departures-list');
  assert.ok(/\brole="list"/.test(depList), '#departures-list-container must have role="list"');
  assert.ok(/\brole="list"/.test(modalDepList), '#modal-departures-list must have role="list"');

  assert.ok(
    /class="sched-seg-btn[^"]*"\s+role="tab"\s+aria-selected="/.test(appJs),
    '.sched-seg-btn inside role="tablist" must declare role="tab" and aria-selected'
  );
  assert.ok(
    /return hasActiveBus \? `<div role="listitem">\$\{itemHtml\}<\/div>` : itemHtml;/.test(appJs),
    'clickable departure rows inside role="list" must be wrapped in role="listitem"'
  );
  assert.ok(
    !/role="button"[^>]*dep\.ariaLocate/.test(appJs),
    'clickable departure buttons must not override visible text with a mismatched aria-label'
  );
  ok('ARIA parent/child hierarchies (schedule tabs, departure lists) and label-in-name hold');
}

// ── 3. All 5 search inputs & 4 icon-only buttons in index.html ──────────
{
  const searchIds = [
    'global-search-input',
    'landing-hero-search-input',
    'network-map-filter-search',
    'line-picker-search-input',
    'disruptions-search-input'
  ];
  for (const id of searchIds) {
    const tag = getTagById(indexHtml, id);
    assert.ok(/\baria-label="[^"]+"/.test(tag), `#${id} must have a non-empty aria-label`);
    assert.ok(/\bdata-i18n-aria-label="[^"]+"/.test(tag), `#${id} must have data-i18n-aria-label`);
  }

  const iconBtnIds = [
    'btn-nearby-close',
    'btn-clear-stop-search',
    'btn-itinerary-close',
    'btn-planner-swap'
  ];
  for (const id of iconBtnIds) {
    const tag = getTagById(indexHtml, id);
    assert.ok(/\baria-label="[^"]+"/.test(tag), `#${id} must have a non-empty aria-label`);
    assert.ok(/\bdata-i18n-aria-label="[^"]+"/.test(tag), `#${id} must have data-i18n-aria-label`);
  }
  ok('all 5 search inputs and 4 icon-only buttons in index.html have localized aria-label');
}

// ── 4. PWA update banner keeps native button role inside live status ────
{
  const body = makeMockEl('body');
  const sandbox = {
    window: {},
    document: {
      body,
      readyState: 'complete',
      documentElement: makeMockEl('html'),
      createElement: tag => makeMockEl(tag),
      addEventListener() {}
    },
    navigator: { onLine: true },
    addEventListener() {},
    console
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(pwaJs, sandbox, { filename: 'public/js/pwa.js' });
  sandbox.TransitPwa.init();

  const updateRegion = body.children.find(el => el.className === 'update-banner-region');
  assert.ok(updateRegion, 'pwa.js must create a dedicated .update-banner-region container');
  assert.equal(updateRegion.getAttribute('role'), 'status', 'update-banner-region must have role="status"');
  assert.equal(updateRegion.getAttribute('aria-live'), 'polite', 'update-banner-region must have aria-live="polite"');
  const updateBtn = updateRegion.children.find(el => el.className === 'update-banner');
  assert.ok(updateBtn, 'update-banner button must be inside update-banner-region');
  assert.equal(updateBtn.tagName, 'BUTTON');
  assert.equal(updateBtn.type, 'button');
  assert.equal(updateBtn.getAttribute('role'), null, 'update-banner <button> must keep its native button role');
  ok('pwa.js wraps native update <button> inside a role="status" aria-live="polite" container');
}

// ── 5. Planner segmented groups, disclosure, live results, headings & focus
{
  const sheetGroup = getTagById(planHtml, 'sheet-view-toggles');
  assert.ok(/\brole="group"/.test(sheetGroup) && /\baria-label="[^"]+"/.test(sheetGroup), '#sheet-view-toggles must be a labeled group');
  for (const id of ['btn-sheet-map', 'btn-sheet-split', 'btn-sheet-routes']) {
    assert.ok(/\baria-pressed="(?:true|false)"/.test(getTagById(planHtml, id)), `#${id} must declare aria-pressed`);
  }

  const prefsGroup = getTagById(planHtml, 'planner-prefs-group');
  assert.ok(/\brole="group"/.test(prefsGroup) && /\baria-labelledby="planner-prefs-label"/.test(prefsGroup), '#planner-prefs-group must use role="group" and aria-labelledby');

  const timeTabs = getTagById(planHtml, 'planner-time-tabs');
  assert.ok(/\brole="group"/.test(timeTabs) && /\baria-labelledby="planner-time-label"/.test(timeTabs), '#planner-time-tabs must use role="group" and aria-labelledby');
  assert.ok(/\baria-pressed="true"/.test(getTagById(planHtml, 'btn-time-now')), '#btn-time-now must initialize aria-pressed="true"');
  assert.ok(/\baria-pressed="false"/.test(getTagById(planHtml, 'btn-time-future')), '#btn-time-future must initialize aria-pressed="false"');

  const toggleBtn = getTagById(planHtml, 'btn-toggle-secondary-options');
  const secPanel = getTagById(planHtml, 'planner-secondary-options');
  const isCollapsedInitially = /\bis-collapsed\b/.test(secPanel);
  assert.ok(/\baria-controls="planner-secondary-options"/.test(toggleBtn), '#btn-toggle-secondary-options must have aria-controls="planner-secondary-options"');
  assert.ok(
    new RegExp(`\\baria-expanded="${isCollapsedInitially ? 'false' : 'true'}"`).test(toggleBtn),
    '#btn-toggle-secondary-options initial aria-expanded must match #planner-secondary-options visibility'
  );
  assert.ok(/syncDisclosure/.test(planJs), 'plan.js must sync secondary options via TransitUtils.syncDisclosure');

  const resultsArea = getTagById(planHtml, 'page-planner-results');
  assert.ok(/\baria-live="polite"/.test(resultsArea), '#page-planner-results must have aria-live="polite"');

  // Heading order & focus restoration in JourneyControls (VM)
  assert.ok(journeyJs.includes('<h2>') && journeyJs.includes('<h3>') && !journeyJs.includes('<h4>'), 'journeyControls.js must use h2/h3 under plan.html h1');

  let savedList = [{ id: 'j1', label: 'A → B', from: { name: 'A', query: 'A' }, to: { name: 'B', query: 'B' }, preference: 'least_walking' }];
  const focusedSelectors = [];
  const rootEl = {
    innerHTML: '',
    addEventListener() {},
    removeEventListener() {},
    querySelector(sel) {
      return { focus() { focusedSelectors.push(sel); } };
    }
  };
  const prefFast = makeMockEl('button', { dataset: { pref: 'fastest' } });
  const prefWalk = makeMockEl('button', { dataset: { pref: 'least_walking' } });
  const jSandbox = {
    window: {},
    document: {
      getElementById: id => (id === 'journey-library' ? rootEl : null),
      querySelectorAll: sel => (sel === '[data-pref]' ? [prefFast, prefWalk] : [])
    },
    TransitUtils: {
      esc: s => String(s ?? ''),
      syncPressedGroup(nodes, matcher) {
        for (const el of Array.from(nodes)) {
          const active = Boolean(matcher(el));
          el.classList.toggle('active', active);
          el.setAttribute('aria-pressed', active ? 'true' : 'false');
        }
      }
    },
    TransitJourneys: {
      listSaved: () => savedList,
      listRecent: () => [],
      rename(id, name) { savedList = savedList.map(j => (j.id === id ? { ...j, label: name } : j)); },
      remove(id) { savedList = savedList.filter(j => j.id !== id); }
    },
    prompt: () => 'Home',
    confirm: () => true,
    console
  };
  jSandbox.window = jSandbox;
  vm.createContext(jSandbox);
  vm.runInContext(journeyJs, jSandbox, { filename: 'public/js/journeyControls.js' });
  const jc = new jSandbox.JourneyControls({ selectedPreference: 'fastest', runSearch() {} });
  assert.ok(rootEl.innerHTML.includes('<h2>') && rootEl.innerHTML.includes('<h3>'), 'JourneyControls renders h2 and h3');

  // Restore saved journey -> syncs preference aria-pressed + restores focus
  const journeyBtn = { hasAttribute: () => false, dataset: { journey: 'j1', saved: 'true' }, closest: () => journeyBtn };
  jc.handle({ target: journeyBtn });
  assert.equal(prefWalk.getAttribute('aria-pressed'), 'true', 'restoring saved journey updates aria-pressed on active preference pill');
  assert.equal(prefFast.getAttribute('aria-pressed'), 'false', 'restoring saved journey clears aria-pressed on inactive preference pill');
  assert.equal(focusedSelectors.at(-1), '[data-journey="j1"][data-saved="true"]', 'restoring journey restores focus to row');

  // Rename -> restores focus to rename button
  const renameBtn = { hasAttribute: () => false, dataset: { rename: 'j1' }, closest: () => renameBtn };
  jc.handle({ target: renameBtn });
  assert.equal(focusedSelectors.at(-1), '[data-rename="j1"]', 'renaming journey restores focus to rename button');

  // Remove last saved item -> falls back focus to [data-save]
  const removeBtn = { hasAttribute: () => false, dataset: { remove: 'j1' }, closest: () => removeBtn };
  jc.handle({ target: removeBtn });
  assert.equal(focusedSelectors.at(-1), '[data-save]', 'removing last saved journey restores focus to save button');
  ok('planner segmented controls, disclosure, live results, heading order, and focus restoration pass');
}

// ── 6. Observatori segmented filter pill groups ─────────────────────────
{
  for (const attr of ['data-gps-mode="gps"', 'data-gps-line="all"', 'data-gps-hide=""']) {
    assert.ok(
      new RegExp(`${attr}[^>]*aria-pressed="true"`).test(dadesHtml),
      `dades.html active pill (${attr}) must have aria-pressed="true"`
    );
  }
  assert.ok(
    /incident-filter-options incident-filter-options--period" role="group" aria-labelledby="incident-filter-period-label"/.test(obsJs),
    'Top Incidents period filter group must declare role="group" and aria-labelledby'
  );
  assert.ok(
    /incident-filter-options incident-filter-options--lines" role="group" aria-labelledby="incident-filter-line-label"/.test(obsJs),
    'Top Incidents line filter group must declare role="group" and aria-labelledby'
  );
  for (const marker of ['data-ranking-tier="measured"', 'data-toggle-min-visits="1"', 'data-lines-limit="15"', 'data-toggle-stop-mode="bottlenecks"', 'data-worst-limit="10"', 'data-incident-hours="24"', 'data-incident-line="all"']) {
    assert.ok(
      new RegExp(`${marker}[^>]*aria-pressed="`).test(obsJs),
      `observatori.js filter pill (${marker}) must declare aria-pressed`
    );
  }
  ok('Observatori GPS, Rankings, Stops, and Top Incidents segmented controls declare group roles and aria-pressed');
}

console.log('🎉 ALL ACCESSIBILITY CONTRACT ASSERTIONS PASSED!');
