/**
 * test/dades_a11y_tables_charts_test.js
 *
 * Unit & structural tests for Observatory accessible table and chart helpers:
 *  - renderSortableHeader: <th scope="col" aria-sort="..."> + nested native <button>
 *  - All 18 sortable headers across Lines Most Affected, Bottlenecks, and Operator Comparison
 *  - Focus preservation after handleJournalismSort re-renders
 *  - Captions and scope="col" on all Rankings and Stop Drilldown Modal tables
 *  - renderCellButton: zero role="button" on <th>, <td>, <tr> in heatmap & drilldown modals
 *  - renderHourlyCongestionChart: <figure>, role="img", aria-label, <figcaption>, <details> data <table>
 *  - /api/health link in public/dades.html uses .observatori-inline-link without text-decoration:none
 */
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..');
const read = f => fs.readFileSync(path.join(root, f), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const obsSrc = read('public/js/observatori.js');
const dadesHtml = read('public/dades.html');
const css = read('public/css/dades.css');

function loadObservatori(env = {}) {
  const sandbox = {
    window: { addEventListener() {}, location: { search: '' } },
    document: {
      activeElement: null,
      body: { dataset: {}, style: {}, classList: { _s: new Set(), toggle(c, v) { if (v) this._s.add(c); else this._s.delete(c); } } },
      getElementById: () => null,
      querySelector: () => null,
      querySelectorAll: () => []
    },
    AbortController,
    URLSearchParams,
    console,
    requestAnimationFrame: fn => fn(),
    setTimeout, clearTimeout, setInterval, clearInterval,
    Intl, Date, Math, JSON, Object, Array, String, Number, Boolean, Promise, RegExp, Map, Set, Error, isNaN, parseInt, parseFloat, encodeURIComponent,
    ...env
  };
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(obsSrc + '\n;globalThis.__ObservatoriApp = ObservatoriApp;', sandbox, { filename: 'observatori.js' });
  return { ObservatoriApp: sandbox.__ObservatoriApp, sandbox };
}

console.log('🧪 Testing Observatory accessible table and chart helpers...');

// 1. Source-level guard: zero role="button" on <th>, <td>, or <tr> in observatori.js & dades.html
{
  const badRoleRe = /<(?:th|td|tr)\b[^>]*\brole\s*=\s*["']button["']/i;
  assert.ok(!badRoleRe.test(obsSrc), 'observatori.js has zero role="button" on <th>, <td>, or <tr>');
  assert.ok(!badRoleRe.test(dadesHtml), 'dades.html has zero role="button" on <th>, <td>, or <tr>');
  ok('zero <th>, <td>, or <tr> elements carry role="button"');
}

// 2. renderSortableHeader outputs <th scope="col" aria-sort="..."> with nested native <button>
{
  const { ObservatoriApp } = loadObservatori();
  const app = Object.create(ObservatoriApp.prototype);
  app.sorts = { mostDelayed: { key: 'avgDelay', asc: false } };

  const activeDesc = app.renderSortableHeader('mostDelayed', 'avgDelay', 'Avg Delay');
  assert.ok(activeDesc.includes('<th scope="col" aria-sort="descending">'), 'active descending header sets scope="col" and aria-sort="descending"');
  assert.ok(activeDesc.includes('<button type="button" class="observatori-sort-btn" data-sort-table="mostDelayed" data-sort-key="avgDelay">'), 'renders native sort button');
  assert.ok(activeDesc.includes('class="observatori-sort-arrow is-active" aria-hidden="true">▼</span>'), 'sort arrow is aria-hidden and active');

  app.sorts.mostDelayed.asc = true;
  const activeAsc = app.renderSortableHeader('mostDelayed', 'avgDelay', 'Avg Delay', 'sticky-col');
  assert.ok(activeAsc.includes('<th class="sticky-col" scope="col" aria-sort="ascending">'), 'active ascending header preserves class and sets aria-sort="ascending"');
  assert.ok(activeAsc.includes('aria-hidden="true">▲</span>'), 'ascending arrow is ▲');

  const inactive = app.renderSortableHeader('mostDelayed', 'lineCode', 'Line', 'sticky-col');
  assert.ok(inactive.includes('<th class="sticky-col" scope="col" aria-sort="none">'), 'inactive header sets aria-sort="none"');
  assert.ok(inactive.includes('class="observatori-sort-arrow" aria-hidden="true">↕</span>'), 'inactive arrow is ↕');

  // Count all 18 renderSortableHeader call sites across the 3 sortable tables
  const calls = obsSrc.match(/this\.renderSortableHeader\(/g) || [];
  assert.equal(calls.length, 18, 'all 18 sortable headers use renderSortableHeader');
  ok('renderSortableHeader emits valid scope, aria-sort, and nested native <button> for all 18 headers');
}

// 3. handleJournalismSort preserves keyboard focus on the activated sort button
{
  let focused = 0;
  let queriedSelector = null;
  const fakeBtn = { focus() { focused++; } };
  const { ObservatoriApp } = loadObservatori({
    document: {
      body: { dataset: {}, style: {} },
      getElementById: () => null,
      querySelector: sel => { queriedSelector = sel; return fakeBtn; },
      querySelectorAll: () => []
    }
  });
  const app = Object.create(ObservatoriApp.prototype);
  app.currentReport = { summary: {} };
  let rendered = 0;
  app.renderJournalismReport = () => { rendered++; };

  app.handleJournalismSort('mostDelayed', 'avgDelay');
  assert.equal(rendered, 1, 'sorting triggers report re-render');
  assert.equal(queriedSelector, 'button[data-sort-table="mostDelayed"][data-sort-key="avgDelay"]');
  assert.equal(focused, 1, 'focus is restored to the activated sort button');
  ok('handleJournalismSort preserves focus on the activated sort button after re-render');
}

// 4. Stop Heatmap and Drilldown Modals use nested native <button type="button">, captions, and scope="col"
{
  const modalContent = { innerHTML: '' };
  const backdrop = { style: {}, classList: { add() {} } };
  const closeBtn = { focus() {} };
  const { ObservatoriApp } = loadObservatori({
    document: {
      activeElement: null,
      body: { dataset: {}, style: {} },
      getElementById: id => ({
        'stop-drilldown-modal-backdrop': backdrop,
        'stop-drilldown-modal-content': modalContent,
        'stop-drilldown-close-btn': closeBtn
      }[id] || null),
      querySelector: () => null,
      querySelectorAll: () => []
    }
  });
  const app = Object.create(ObservatoriApp.prototype);
  app.availableLines = [];
  const sampleStops = [{
    stopName: 'Pl. Tereses',
    lineCode: 'L1',
    agencyId: 'mataro',
    arrivalCount: 25,
    avgDelay: 4.2,
    maxDelay: 9,
    hourly: Array.from({ length: 24 }, (_, h) => ({
      hour: String(h).padStart(2, '0'),
      sampleCount: h === 8 ? 10 : 0,
      avgDelay: h === 8 ? 4.2 : null,
      maxDelay: h === 8 ? 9 : null,
      severeLatePct: h === 8 ? 20 : null
    }))
  }];

  const heatmapHtml = app.renderStopHeatmap(sampleStops);
  assert.ok(!/role="button"/.test(heatmapHtml), 'heatmap HTML has zero role="button"');
  assert.ok(heatmapHtml.includes('<caption>'), 'heatmap table has a caption');
  assert.ok(heatmapHtml.includes('<th scope="col"><button type="button" class="observatori-cell-btn stop-heat-col-btn" data-hour="8"'), 'heatmap hour header has nested native button');
  assert.ok(heatmapHtml.includes('<th scope="row"><button type="button" class="observatori-cell-btn stop-heat-row-btn" data-stop-idx="0"'), 'heatmap stop header has nested native button');
  assert.ok(heatmapHtml.includes('<td class="stop-heat-cell heat-moderate"><button type="button" class="observatori-cell-btn stop-heat-cell-btn" data-stop-idx="0" data-hour="8"'), 'heatmap data cell has nested native button');

  app.openStopHourlyDrilldown(0, 8);
  assert.ok(!/role="button"/.test(modalContent.innerHTML), 'stop drilldown modal has zero role="button"');
  assert.ok(modalContent.innerHTML.includes('<caption class="sr-only">'), 'stop drilldown modal table has sr-only caption');
  assert.equal((modalContent.innerHTML.match(/<th scope="col">/g) || []).length, 5, 'stop drilldown modal has scope="col" on all 5 column headers');
  assert.ok(modalContent.innerHTML.includes('<button type="button" class="observatori-cell-btn drilldown-row-btn" data-select-drilldown-hour="8"'), 'stop drilldown modal rows use nested native button');
  assert.ok(modalContent.innerHTML.includes('<span class="stop-drilldown-line-badge line-badge line-1">L1</span>'), 'Mataró L1 drilldown badge uses .line-badge.line-1 without inline style');

  // Verify multi-operator catalog line (e.g. FGC L6) uses data-line instead of Mataró .line-6, and non-catalog line pairs chipInk
  app.availableLines = [{ agencyId: 'fgc', id: 'L6', code: 'L6', color: '#8a82b8' }];
  app.moventisData = { lines: [{ code: 'C10', color: '#facc15' }] };
  app._heatmapStops = [
    { ...sampleStops[0], lineCode: 'L6', agencyId: 'fgc' },
    { ...sampleStops[0], lineCode: 'C10', agencyId: 'moventis' },
    { ...sampleStops[0], lineCode: 'X1', agencyId: 'other' }
  ];
  app.openStopHourlyDrilldown(0, 8);
  assert.ok(modalContent.innerHTML.includes('<span class="stop-drilldown-line-badge line-badge" data-line="fgc:L6">L6</span>'),
    'catalog multi-operator line uses data-line and never Mataró .line-6');
  app.openStopHourlyDrilldown(1, 8);
  assert.match(modalContent.innerHTML, /<span class="stop-drilldown-line-badge" style="background:#facc15;color:[^"]+;">C10<\/span>/,
    'non-catalog line with custom hex pairs background with chipInk color');
  app.openStopHourlyDrilldown(2, 8);
  assert.ok(modalContent.innerHTML.includes('<span class="stop-drilldown-line-badge">X1</span>'),
    'unknown line falls back to default .stop-drilldown-line-badge tokens without inline style');
  app._heatmapStops = sampleStops;

  app.openHourSummaryDrilldown(8);
  assert.ok(!/role="button"/.test(modalContent.innerHTML), 'hour summary modal has zero role="button"');
  assert.ok(modalContent.innerHTML.includes('<span class="stop-drilldown-line-badge">⏰ 08:00h</span>'),
    'hour summary badge uses default --action/--on-action tokens without inline style');
  assert.ok(modalContent.innerHTML.includes('<caption class="sr-only">'), 'hour summary modal table has sr-only caption');
  assert.equal((modalContent.innerHTML.match(/<th scope="col"/g) || []).length, 6, 'hour summary modal has scope="col" on all 6 column headers');
  assert.ok(modalContent.innerHTML.includes('<button type="button" class="observatori-cell-btn drilldown-stop-btn" data-switch-stop-idx="0" data-switch-hour="8"'), 'hour summary modal rows use nested native button');
  ok('Stop Heatmap and both Stop Drilldown Modal tables preserve table semantics with nested native buttons, captions, and token-based badges');
}

// 5. renderHourlyCongestionChart outputs <figure>, role="img", aria-label, <figcaption>, and companion <details> data <table>
{
  const { ObservatoriApp } = loadObservatori();
  const app = Object.create(ObservatoriApp.prototype);
  const serviceHours = [
    { hour: '08', timeWindow: '08:00-08:59', avgDelay: 3.8, latePercentage: 42, sampleCount: 120 },
    { hour: '09', timeWindow: '09:00-09:59', avgDelay: 1.9, latePercentage: 18, sampleCount: 95 },
    { hour: '10', timeWindow: '10:00-10:59', avgDelay: 0.4, latePercentage: 4, sampleCount: 80 }
  ];
  const chartHtml = app.renderHourlyCongestionChart(serviceHours, 3.8, 'ca-ES');
  assert.ok(chartHtml.includes('<figure class="hourly-chart-figure">'), 'hourly chart is wrapped in <figure>');
  assert.ok(/<div class="hourly-chart-container" role="img" aria-label="[^"]+">/.test(chartHtml), 'hourly chart container has role="img" and non-empty aria-label');
  assert.ok(chartHtml.includes('<figcaption class="sr-only">'), 'hourly chart includes <figcaption>');
  assert.ok(chartHtml.includes('<details class="hourly-chart-data-details">'), 'hourly chart includes collapsible <details> companion table');
  assert.ok(chartHtml.includes('<table class="observatori-table hourly-chart-data-table">'), 'companion data table is a semantic <table>');
  assert.ok(chartHtml.includes('<th scope="row">08:00-08:59</th>'), 'companion data table lists hour windows as row headers');
  assert.ok(chartHtml.includes('+3.8 min') && chartHtml.includes('42%') && chartHtml.includes('120'), 'companion data table lists avg delay, late %, and sample count');
  assert.ok(!/style="/.test(chartHtml), 'renderHourlyCongestionChart introduces zero inline style attributes');
  ok('renderHourlyCongestionChart renders accessible <figure> and companion data <table> without inline styles');
}

// 6. /api/health link in public/dades.html uses .observatori-inline-link with underline and focus-visible
{
  const linkMatch = dadesHtml.match(/<a\b[^>]*href="\/api\/health"[^>]*>/);
  assert.ok(linkMatch, 'dades.html contains /api/health link');
  assert.ok(linkMatch[0].includes('class="observatori-inline-link"'), '/api/health link uses .observatori-inline-link class');
  assert.ok(!linkMatch[0].includes('text-decoration:none') && !linkMatch[0].includes('style='), '/api/health link has no inline text-decoration:none');
  assert.ok(/\.observatori-inline-link\s*\{[^}]*text-decoration:\s*underline/s.test(css), '.observatori-inline-link enforces visible underline');
  assert.ok(/\.observatori-inline-link:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--focus-ring\)/s.test(css), '.observatori-inline-link has :focus-visible ring using --focus-ring');
  ok('/api/health link uses Design System v1 .observatori-inline-link with underline and :focus-visible ring');
}

// 7. Operator comparison table rows expose a native jump button via renderCellButton()
{
  assert.match(
    obsSrc,
    /<tr class="dades-op-row-clickable" data-jump-scope="\$\{this\.esc\(scopeTarget\)\}"[^>]*>\s*<td class="sticky-col"[^>]*>\$\{this\.renderCellButton\(\{[^}]*className:\s*'dades-op-jump-btn'[^}]*attrs:\s*`data-jump-scope="\$\{this\.esc\(scopeTarget\)\}"`/s,
    'operator comparison rows render a native button via renderCellButton() with class dades-op-jump-btn and data-jump-scope'
  );
  assert.ok(
    /\.observatori-cell-btn:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--focus-ring\)/s.test(css),
    '.observatori-cell-btn defines :focus-visible outline using --focus-ring'
  );
  assert.ok(
    /\.dades-op-jump-btn:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--focus-ring\)/s.test(css),
    '.dades-op-jump-btn defines :focus-visible outline using --focus-ring'
  );

  // Verify renderCellButton emits native <button type="button"> with data-jump-scope and aria-label
  const { ObservatoriApp } = loadObservatori();
  const app = Object.create(ObservatoriApp.prototype);
  const btnHtml = app.renderCellButton({
    content: 'Mataró Bus <span class="dades-op-jump-arrow" aria-hidden="true">→</span>',
    className: 'dades-op-jump-btn',
    attrs: 'data-jump-scope="mataro"',
    title: 'Obrir el detall de Mataró Bus',
    ariaLabel: 'Obrir el detall de Mataró Bus'
  });
  assert.ok(btnHtml.startsWith('<button type="button" class="observatori-cell-btn dades-op-jump-btn" data-jump-scope="mataro"'), 'operator cell button is a native button with data-jump-scope');
  assert.ok(btnHtml.includes('aria-label="Obrir el detall de Mataró Bus"'), 'operator cell button carries descriptive aria-label');
  ok('operator comparison table uses native .dades-op-jump-btn via renderCellButton() with --focus-ring');
}

console.log('🎉 ALL OBSERVATORY ACCESSIBILITY TABLE & CHART TESTS PASSED!');
