/**
 * test/a11y_structure_test.js
 *
 * Structural WCAG 2.2 Level A regression tests across Arribo! pages:
 *  1. Primary <nav class="header-nav"> landmark with localized aria-label on
 *     all four entry pages, containing primary site links and no utility toggles.
 *  2. Sequential heading hierarchy (no skipped heading levels) across landing,
 *     line tracker, planner sidebar, Observatory (Overview, Rankings, Monthly
 *     Report), and Sources pages, plus an active <h1> in line tracker view.
 *  3. Valid WAI-ARIA tablist/tabpanel bindings in #dades-view-tabs:
 *     - Every role="tab" has a unique id and aria-controls pointing to an
 *       existing role="tabpanel".
 *     - Every tabpanel has a valid aria-labelledby pointing to an existing tab.
 *     - #journalism-content-container updates aria-labelledby between overview
 *       and rankings in observatori.js.
 *     - No large tabpanel sets aria-live="polite"; tab switches announce via
 *       the dedicated .sr-only #dades-tab-status live region.
 */
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..');
const read = f => fs.readFileSync(path.join(root, f), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const htmlFiles = [
  'public/index.html',
  'public/plan.html',
  'public/dades.html',
  'public/fonts.html'
];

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

// ── 1. Primary <nav> landmarks across all four entry pages ─────────────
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
  ok('all 4 entry pages expose a named <nav class="header-nav"> with site links and no utility toggles');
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

  // Dynamic landing groups in public/js/app.js
  const appJs = read('public/js/app.js');
  const landingGroupHeaders = [...appJs.matchAll(/<div class="landing-group-header">\s*<h([1-6])\b/g)].map(m => Number(m[1]));
  assert.ok(landingGroupHeaders.length >= 2, 'app.js renders dynamic landing group headers');
  for (const lvl of landingGroupHeaders) {
    assert.equal(lvl, 2, `app.js dynamic landing group heading must be h2 (got h${lvl})`);
  }

  // plan.html + journeyControls.js
  const planHtml = read('public/plan.html');
  const jcJs = read('public/js/journeyControls.js');
  const planHeadings = headingLevels(planHtml);
  const jcRenderMatch = /this\.root\.innerHTML\s*=\s*`([^`]+)`/.exec(jcJs);
  assert.ok(jcRenderMatch, 'journeyControls.js render template found');
  const jcHeadings = headingLevels(jcRenderMatch[1]);
  assertNoSkippedHeadings([...planHeadings, ...jcHeadings], 'public/plan.html + journeyControls.js');

  // fonts.html
  const fontsHtml = read('public/fonts.html');
  assertNoSkippedHeadings(headingLevels(fontsHtml), 'public/fonts.html');

  // dades.html + observatori.js (Rankings & Monthly Report)
  const dadesHtml = read('public/dades.html');
  assertNoSkippedHeadings(headingLevels(dadesHtml), 'public/dades.html');

  const obsJs = read('public/js/observatori.js');
  // Rankings tables and heatmap must use h3 (not h4 directly under h2)
  assert.ok(!/<h4 class="observatori-table-title">/.test(obsJs), 'observatori.js must not use h4 for .observatori-table-title');
  assert.ok(!/<div class="dades-hourly-controls">\s*<h4 class="hourly-chart-title">/.test(obsJs), 'observatori.js overview hourly chart must use h3, not h4');
  assert.ok(!/<section class="stop-hourly-section"><h4>/.test(obsJs), 'observatori.js heatmap section must use h3, not h4');

  // Monthly report template: headings must start at h2 and never skip to h4
  const monthlyStart = obsJs.indexOf('monthlyContainer.innerHTML = `');
  const monthlyEnd = obsJs.indexOf('</table>\n        </div>', obsJs.indexOf('dades.mSec4', monthlyStart));
  assert.ok(monthlyStart > 0 && monthlyEnd > monthlyStart, 'observatori.js monthly report template found');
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
  const obsJs = read('public/js/observatori.js');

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

  // Behavioral check: observatori.js updates aria-labelledby and #dades-tab-status on view switch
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
  vm.createContext(sandbox);
  vm.runInContext(read('public/js/utils.js'), sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(obsJs + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori.js' });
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

console.log('🎉 ALL ACCESSIBILITY STRUCTURE ASSERTIONS PASSED!');
