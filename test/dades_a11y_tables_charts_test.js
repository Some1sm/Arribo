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
const fl = require('./helpers/frontendLoader.cjs');

const read = f => fl.read(f).replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const obsSrc = fl.readConcat([...fl.OBSERVATORI_CORE_FILES, fl.OBSERVATORI_BOOT_FILE]).replace(/\r\n/g, '\n');
const dadesHtml = read('public/dades.html');
const css = fl.bundleCss('public/css/dades.css').replace(/\r\n/g, '\n');

function loadObservatori(env = {}, opts = {}) {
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
  fl.loadSharedUtils(sandbox);
  fl.loadObservatori(sandbox, opts);
  return { ObservatoriApp: sandbox.ObservatoriApp, sandbox };
}

console.log('🧪 Testing Observatory accessible table and chart helpers...');

// 1. Source-level guard: zero role="button" on <th>, <td>, or <tr> in public/js/screens/observatori/ & dades.html
{
  const badRoleRe = /<(?:th|td|tr)\b[^>]*\brole\s*=\s*["']button["']/i;
  assert.ok(!badRoleRe.test(obsSrc), 'public/js/screens/observatori/ has zero role="button" on <th>, <td>, or <tr>');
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
  assert.ok(modalContent.innerHTML.includes('<span class="line-badge line-1 stop-drilldown-line-badge">L1</span>'), 'Mataró L1 drilldown badge uses .line-badge.line-1 without inline style');

  // Verify multi-operator catalog line (e.g. FGC L6) uses data-line instead of Mataró .line-6, and non-catalog line sets --line-color/--line-ink
  app.availableLines = [{ agencyId: 'fgc', id: 'L6', code: 'L6', color: '#8a82b8' }];
  app.moventisData = { lines: [{ code: 'C10', color: '#facc15' }] };
  app._heatmapStops = [
    { ...sampleStops[0], lineCode: 'L6', agencyId: 'fgc' },
    { ...sampleStops[0], lineCode: 'C10', agencyId: 'moventis' },
    { ...sampleStops[0], lineCode: 'X1', agencyId: 'other' }
  ];
  app.openStopHourlyDrilldown(0, 8);
  assert.ok(modalContent.innerHTML.includes('<span class="line-badge stop-drilldown-line-badge" data-line="fgc:L6">L6</span>'),
    'catalog multi-operator line uses data-line and never Mataró .line-6');
  app.openStopHourlyDrilldown(1, 8);
  assert.match(modalContent.innerHTML, /<span class="line-badge stop-drilldown-line-badge" style="--line-color:#facc15;--line-ink:#111315;">C10<\/span>/,
    'non-catalog line with custom hex sets --line-color and --line-ink');
  app.openStopHourlyDrilldown(2, 8);
  assert.ok(modalContent.innerHTML.includes('<span class="line-badge stop-drilldown-line-badge">X1</span>'),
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
  assert.ok(/<div class="hourly-chart-container" tabindex="0" role="region" aria-label="[^"]+">/.test(chartHtml), 'hourly chart scrollport has tabindex="0", role="region", and non-empty aria-label');
  assert.ok(/<div class="hourly-chart-track" role="img" aria-label="[^"]+">/.test(chartHtml), 'hourly chart inner track has role="img" and non-empty aria-label');
  assert.ok(chartHtml.includes('<figcaption class="sr-only">'), 'hourly chart includes <figcaption>');
  assert.ok(chartHtml.includes('<details class="hourly-chart-data-details">'), 'hourly chart includes collapsible <details> companion table');
  assert.ok(chartHtml.includes('<table class="observatori-table hourly-chart-data-table">'), 'companion data table is a semantic <table>');
  assert.ok(chartHtml.includes('<th scope="row">08:00-08:59</th>'), 'companion data table lists hour windows as row headers');
  assert.ok(chartHtml.includes('+3,8 min') && chartHtml.includes('42%') && chartHtml.includes('120'), 'companion data table lists avg delay, late %, and sample count');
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

// 7. renderAccessibleTable helper unit tests (default caption, scope="col", column options, escaping, validation)
{
  const { ObservatoriApp } = loadObservatori();
  const app = Object.create(ObservatoriApp.prototype);

  const basic = app.renderAccessibleTable({
    caption: 'Test <Caption>',
    columns: [
      'Line',
      { label: 'Delay', style: 'text-align:right;', title: 'Avg "delay"', className: 'num-col' },
      { label: 'Actions', srOnly: true }
    ],
    rowsHtml: '<tr><td>L1</td><td>+2 min</td><td><button type="button">Go</button></td></tr>'
  });
  assert.ok(basic.startsWith('<table class="observatori-table"><caption class="sr-only">Test &lt;Caption&gt;</caption><thead><tr>'), 'renders default class, escaped sr-only caption, and thead');
  assert.ok(basic.includes('<th scope="col">Line</th>'), 'string column renders <th scope="col">');
  assert.ok(basic.includes('<th class="num-col" scope="col" style="text-align:right;" title="Avg &quot;delay&quot;">Delay</th>'), 'object column preserves className, style, and escaped title');
  assert.ok(basic.includes('<th scope="col"><span class="sr-only">Actions</span></th>'), 'srOnly column wraps label in <span class="sr-only">');
  assert.ok(basic.includes('<tbody><tr><td>L1</td><td>+2 min</td><td><button type="button">Go</button></td></tr></tbody></table>'), 'wraps rowsHtml in <tbody>');

  const visibleCap = app.renderAccessibleTable({
    className: 'custom-table',
    caption: 'Visible title',
    captionClass: '',
    columns: [{ label: 'Hour', scope: 'col' }],
    rowsHtml: ''
  });
  assert.ok(visibleCap.startsWith('<table class="custom-table"><caption>Visible title</caption>'), 'supports custom className and visible caption when captionClass is empty');

  assert.throws(() => app.renderAccessibleTable({ caption: '', columns: ['A'] }), /caption/i, 'throws on empty caption');
  assert.throws(() => app.renderAccessibleTable({ caption: '   ', columns: ['A'] }), /caption/i, 'throws on whitespace caption');
  assert.throws(() => app.renderAccessibleTable({ caption: 'Valid', columns: [] }), /column/i, 'throws on empty columns');
  assert.throws(() => app.renderAccessibleTable({ caption: 'Valid', columns: ['A', { label: '   ' }] }), /label/i, 'throws on empty column label');
  ok('renderAccessibleTable emits accessible table markup, escapes dynamic text, and rejects empty captions or headers');
}

// 8. All 8 migrated tables render captions, scope="col", and localized Edge Cases action header
{
  // Verify dades.ecColAction exists in all 3 locale dictionaries
  for (const lang of ['ca', 'es', 'en']) {
    const file = fl.I18N_NAMESPACE_FILE('dades', lang);
    const src = read(file);
    assert.match(src, /'dades\.ecColAction':\s*['"][^'"]+['"]/, `${file} defines non-empty dades.ecColAction`);
  }

  // 8a. Forensic drilldown table: caption, 5 scope="col" headers, post-render translation & scroll anchor
  const translatedHeaders = Array.from({ length: 5 }, () => ({ textContent: '' }));
  const scroller = { scrollTop: -1 };
  const panel = { style: {}, scrollIntoView() {} };
  const summary = { innerHTML: '' };
  const content = {
    innerHTML: '',
    querySelector: sel => {
      if (sel === '.drilldown-table-scroll') return scroller;
      if (sel === 'tr.is-clicked-trip') return { offsetTop: 120 };
      if (sel === '.drilldown-samples-table thead tr') return { offsetHeight: 32 };
      return null;
    },
    querySelectorAll: sel => (sel === '.drilldown-samples-table thead th[scope="col"]' ? translatedHeaders : [])
  };
  const incidentsContainer = { innerHTML: '', querySelector: () => null, querySelectorAll: () => [] };
  const monthlyContainer = { innerHTML: '', querySelector: () => null, querySelectorAll: () => [] };
  const { ObservatoriApp } = loadObservatori({
    document: {
      activeElement: null,
      body: { dataset: {}, style: {} },
      getElementById: id => ({
        'incident-drilldown-panel': panel,
        'drilldown-content': content,
        'drilldown-summary': summary,
        'journalism-incidents-container': incidentsContainer,
        'journalism-monthly-container': monthlyContainer
      }[id] || null),
      querySelector: () => null,
      querySelectorAll: () => []
    }
  });
  const app = Object.create(ObservatoriApp.prototype);

  app._renderIncidentDrilldown({
    stopName: 'Pl. Tereses',
    episode: {
      distinctVehicles: ['2672'],
      run: {
        summary: { pattern: 'sustained', minDelay: 10, maxDelay: 14, stopCount: 1, fromTime: '08:10:00', toTime: '08:10:00' },
        trips: [{ isClickedTrip: true, startIndex: 0, direction: 0 }],
        stops: [{ stopName: 'Pl. Tereses', time: '08:10:00', lastTime: '08:10:00', delayMins: 14, isClicked: true, source: 'gps' }]
      }
    }
  }, 'L1', 'Pl. Tereses', false);
  assert.ok(content.innerHTML.includes('<table class="drilldown-samples-table"><caption class="sr-only">'), 'forensic drilldown table renders sr-only caption');
  assert.equal((content.innerHTML.match(/<th\b[^>]*scope="col"/g) || []).length, 5, 'forensic drilldown table has scope="col" on all 5 headers');
  assert.deepEqual(translatedHeaders.map(th => th.textContent), [
    'dades.invColPass', 'dades.invColDelay', 'dades.invColStop', 'dades.invColTimes', 'dades.invColSignal'
  ], 'forensic drilldown post-render header translation still updates all 5 th[scope="col"] cells');
  assert.equal(scroller.scrollTop, 88, 'forensic drilldown scroll anchor calculation (120 - 32 = 88) is preserved');

  // 8b. Investigation, Top Delayed, and Telemetry Anomalies tables
  const sampleInc = {
    lineCode: 'L1',
    stopName: 'Pl. Tereses',
    delayMins: 28,
    timestamp: Date.parse('2026-10-01T08:15:00Z'),
    vehicleId: '2672',
    isRealTime: true,
    anomalyType: 'trip_relink'
  };
  app.renderDelayIncidentsView({
    summary: { maxDelayMins: 28, maxCommercialDelayMins: 14, minDelayThreshold: 5 },
    topIncidents: [{ ...sampleInc, delayMins: 14 }],
    investigationIncidents: [sampleInc],
    telemetryAnomalies: [sampleInc],
    incidentTrips: []
  }, 'all', 168, 'top');
  const incTables = incidentsContainer.innerHTML.match(/<table\b[\s\S]*?<\/table>/g) || [];
  assert.equal(incTables.length, 3, 'incidents top tab renders all 3 tables (Top, Investigation, Anomalies)');
  for (const tbl of incTables) {
    assert.ok(tbl.includes('<caption class="sr-only">'), 'each incident table has an sr-only caption');
    assert.equal((tbl.match(/<th\b[^>]*scope="col"/g) || []).length, 8, 'each incident table has scope="col" on all 8 column headers');
  }

  // 8c. Edge Cases table (10 headers including sr-only action column)
  const ecHtml = app._renderEdgeCaseTable({
    snapshotRetentionHours: 6,
    edgeCases: [{
      kind: 'relink',
      lineCode: 'L2',
      vehicleId: '2679',
      fromTs: Date.parse('2026-10-01T08:00:00Z'),
      toTs: Date.parse('2026-10-01T08:05:00Z'),
      fromStop: 'Stop A',
      toStop: 'Stop B',
      delayBefore: 20,
      delayAfter: 0,
      gpsPoints: 3,
      signal: 'kept',
      stop: 'Stop A',
      at: Date.parse('2026-10-01T08:00:00Z')
    }]
  });
  assert.ok(ecHtml.includes('<table class="observatori-table edge-cases-table"><caption class="sr-only">'), 'edge-cases table has sr-only caption');
  assert.equal((ecHtml.match(/<th\b[^>]*scope="col"/g) || []).length, 10, 'edge-cases table has scope="col" on all 10 headers');
  assert.ok(ecHtml.includes('<th scope="col"><span class="sr-only">dades.ecColAction</span></th>'), 'edge-cases 10th header renders localized sr-only label');
  assert.ok(!/<th\b[^>]*>\s*<\/th>/i.test(ecHtml), 'edge-cases table has zero empty <th> cells');

  // 8d. Monthly Report tables (3 tables: 8 + 7 + 8 = 23 headers)
  app.renderMonthlyReport({
    month: '2026-10',
    generationTimestamp: Date.parse('2026-10-31T12:00:00Z'),
    summary: { totalVisits: 1000, onTimePct: 80, earlyPct: 5, latePct: 10, severeLatePct: 5, avgDelayMins: 1.2 },
    dataCoverage: { coveragePct: 99, activeFeedHours: 700, scheduledServiceHours: 708 },
    linesPunctuality: [{ lineCode: 'L1', visitCount: 200, onTimePct: 82, earlyPct: 4, latePct: 10, severeLatePct: 4, avgDelayMins: 1.1, maxDelayMins: 12 }],
    hourlyPunctuality: [{ hourLabel: '08:00', visitCount: 150, onTimePct: 75, earlyPct: 3, latePct: 15, severeLatePct: 7, avgDelayMins: 2.1 }],
    worstStops: [{ stopName: 'Pl. Tereses', lines: ['L1'], visitCount: 80, onTimePct: 65, latePct: 25, severeLatePct: 10, avgDelayMins: 3.4 }],
    methodology: 'Test methodology'
  });
  const monthlyTables = monthlyContainer.innerHTML.match(/<table\b[\s\S]*?<\/table>/g) || [];
  assert.equal(monthlyTables.length, 3, 'monthly report renders all 3 data tables');
  assert.deepEqual(
    monthlyTables.map(tbl => (tbl.match(/<th\b[^>]*scope="col"/g) || []).length),
    [8, 7, 8],
    'monthly report tables have scope="col" on all 23 headers (8 + 7 + 8)'
  );
  for (const tbl of monthlyTables) {
    assert.ok(tbl.includes('<caption class="sr-only">'), 'each monthly report table has an sr-only caption');
  }
  ok('all 8 migrated tables render localized captions, scope="col" headers, and Edge Cases sr-only action header');
}

// 9. Source-wide structural audit: EVERY <table> in public/js/screens/observatori/ must have a caption, scope on every <th>, and zero empty <th> cells
{
  const tableBlocks = obsSrc.match(/<table\b[\s\S]*?<\/table>/g) || [];
  const helperCalls = obsSrc.match(/this\.renderAccessibleTable\(/g) || [];
  assert.ok(tableBlocks.length >= 10, `expected at least 10 <table> templates (9 specialized + renderAccessibleTable), found ${tableBlocks.length}`);
  assert.ok(helperCalls.length >= 8, `expected at least 8 renderAccessibleTable call sites, found ${helperCalls.length}`);

  tableBlocks.forEach((block, idx) => {
    assert.match(block, /<caption\b[^>]*>[\s\S]*?<\/caption>/i, `table #${idx + 1} in public/js/screens/observatori/ must include a <caption>`);
    const capMatch = block.match(/<caption\b[^>]*>([\s\S]*?)<\/caption>/i);
    assert.ok(capMatch && capMatch[1].trim().length > 0, `table #${idx + 1} in public/js/screens/observatori/ must have a non-empty <caption>`);

    const thTags = [...block.matchAll(/<th\b([^>]*)>([\s\S]*?)<\/th>/gi)];
    for (const [, attrs, inner] of thTags) {
      assert.match(attrs, /\bscope\s*=\s*"(?:col|row|colgroup|rowgroup|\$\{this\.esc\(scope\)\})"/i,
        `table #${idx + 1} has <th> missing valid scope attribute: <th${attrs}>`);
      assert.ok(inner.trim().length > 0, `table #${idx + 1} has empty <th> cell: <th${attrs}></th>`);
    }
  });
  ok(`source-wide audit passed across all ${tableBlocks.length} <table> templates and ${helperCalls.length} renderAccessibleTable call sites`);
}

// 10. Operator comparison table rows expose a native jump button via renderCellButton()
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

// 11. Scrollable table wrapper helper, runtime coverage, source-wide structural audit, and :focus-visible CSS
{
  const { ObservatoriApp } = loadObservatori();
  const app = Object.create(ObservatoriApp.prototype);

  // 11a. renderScrollableTableWrapper unit tests
  const explicit = app.renderScrollableTableWrapper({
    label: 'Lines <Delay> "Table"',
    className: 'observatori-table-wrapper stop-heatmap-wrapper',
    style: 'max-height: 48vh; overflow:auto;',
    content: '<table><caption>Ignored</caption></table>'
  });
  assert.ok(
    explicit.startsWith('<div class="observatori-table-wrapper stop-heatmap-wrapper" tabindex="0" role="region" aria-label="Lines &lt;Delay&gt; &quot;Table&quot;" style="max-height: 48vh; overflow:auto;">'),
    'renderScrollableTableWrapper emits tabindex="0", role="region", escaped aria-label, className, and optional style'
  );

  const fromCaption = app.renderScrollableTableWrapper({
    content: '<table class="observatori-table"><caption class="sr-only">Derived &amp; Escaped</caption></table>'
  });
  assert.ok(
    fromCaption.startsWith('<div class="observatori-table-wrapper" tabindex="0" role="region" aria-label="Derived &amp; Escaped">'),
    'renderScrollableTableWrapper derives aria-label from <caption> when label is omitted'
  );

  assert.throws(
    () => app.renderScrollableTableWrapper({ content: '<table><tbody></tbody></table>' }),
    /label|caption/i,
    'renderScrollableTableWrapper rejects empty label without a <caption>'
  );

  // 11b. renderAccessibleTable({ scrollable: true }) delegates to focusable region wrapper using caption
  const wrapped = app.renderAccessibleTable({
    caption: 'Monthly Punctuality',
    columns: ['Line', 'Delay'],
    rowsHtml: '<tr><td>L1</td><td>+1 min</td></tr>',
    scrollable: true
  });
  assert.ok(
    wrapped.startsWith('<div class="observatori-table-wrapper" tabindex="0" role="region" aria-label="Monthly Punctuality"><table class="observatori-table">'),
    'renderAccessibleTable({ scrollable: true }) wraps table with focusable region named by caption'
  );

  const drilldownWrapped = app.renderAccessibleTable({
    className: 'drilldown-samples-table',
    caption: 'Forensic Panel',
    columns: ['Pas'],
    rowsHtml: '',
    scrollable: true,
    wrapperClass: 'drilldown-table-scroll'
  });
  assert.ok(
    drilldownWrapped.startsWith('<div class="drilldown-table-scroll" tabindex="0" role="region" aria-label="Forensic Panel"><table class="drilldown-samples-table">'),
    'renderAccessibleTable({ scrollable: true, wrapperClass: "drilldown-table-scroll" }) wraps forensic table'
  );

  // 11c. Runtime verification across rendered Observatory views & modals
  const assertAllWrappersFocusable = (html, contextName, expectedMinCount = 1) => {
    const wrappers = [...html.matchAll(/<div\b([^>]*\bclass="[^"]*\b(?:observatori-table-wrapper|drilldown-table-scroll)\b[^"]*"[^>]*)>/gi)];
    assert.ok(wrappers.length >= expectedMinCount, `${contextName} renders at least ${expectedMinCount} scrollable wrapper(s), found ${wrappers.length}`);
    for (const [, attrs] of wrappers) {
      assert.match(attrs, /\btabindex="0"/, `${contextName} wrapper must have tabindex="0": <div${attrs}>`);
      assert.match(attrs, /\brole="region"/, `${contextName} wrapper must have role="region": <div${attrs}>`);
      const ariaMatch = attrs.match(/\baria-label="([^"]+)"/);
      assert.ok(ariaMatch && ariaMatch[1].trim().length > 0, `${contextName} wrapper must have non-empty aria-label: <div${attrs}>`);
    }
  };

  const chartHtml = app.renderHourlyCongestionChart([
    { hour: '08', timeWindow: '08:00-08:59', avgDelay: 3.8, latePercentage: 42, sampleCount: 120 }
  ], 3.8, 'ca-ES');
  assertAllWrappersFocusable(chartHtml, 'renderHourlyCongestionChart', 1);

  const movHtml = app.renderMoventisLinesTableHtml({
    lines: [{ code: 'e11.1', lineRef: 'e11.1', routes: [{ dest: 'Barcelona', stops: 12 }], vehicles: [{}] }]
  });
  assertAllWrappersFocusable(movHtml, 'renderMoventisLinesTableHtml', 1);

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
  assertAllWrappersFocusable(app.renderStopHeatmap(sampleStops), 'renderStopHeatmap', 1);

  // Verify initObservatoriTableScrolls is called after rendering modals, incidents, and monthly report
  const modalContent = { innerHTML: '' };
  const backdrop = { style: {}, classList: { add() {} } };
  const closeBtn = { focus() {} };
  const incContainer = { innerHTML: '', querySelector: () => null, querySelectorAll: () => [] };
  const monContainer = { innerHTML: '', querySelector: () => null, querySelectorAll: () => [] };
  const ddPanel = { style: {}, scrollIntoView() {} };
  const ddContent = { innerHTML: '', querySelector: () => null, querySelectorAll: () => [] };
  const ddSummary = { innerHTML: '' };
  const { ObservatoriApp: WiredApp } = loadObservatori({
    document: {
      activeElement: null,
      body: { dataset: {}, style: {} },
      getElementById: id => ({
        'stop-drilldown-modal-backdrop': backdrop,
        'stop-drilldown-modal-content': modalContent,
        'stop-drilldown-close-btn': closeBtn,
        'journalism-incidents-container': incContainer,
        'journalism-monthly-container': monContainer,
        'incident-drilldown-panel': ddPanel,
        'drilldown-content': ddContent,
        'drilldown-summary': ddSummary
      }[id] || null),
      querySelector: () => null,
      querySelectorAll: () => []
    }
  });
  const wired = Object.create(WiredApp.prototype);
  let scrollInitCalls = 0;
  wired.initObservatoriTableScrolls = () => { scrollInitCalls++; };
  wired.availableLines = [];
  wired._heatmapStops = sampleStops;

  wired.openStopHourlyDrilldown(0, 8);
  assertAllWrappersFocusable(modalContent.innerHTML, 'openStopHourlyDrilldown', 1);
  assert.equal(scrollInitCalls, 1, 'openStopHourlyDrilldown invokes initObservatoriTableScrolls');

  wired.openHourSummaryDrilldown(8);
  assertAllWrappersFocusable(modalContent.innerHTML, 'openHourSummaryDrilldown', 1);
  assert.equal(scrollInitCalls, 2, 'openHourSummaryDrilldown invokes initObservatoriTableScrolls');

  wired._renderIncidentDrilldown({
    stopName: 'Pl. Tereses',
    episode: {
      distinctVehicles: ['2672'],
      run: {
        summary: { pattern: 'sustained', minDelay: 10, maxDelay: 14, stopCount: 1, fromTime: '08:10:00', toTime: '08:10:00' },
        trips: [{ isClickedTrip: true, startIndex: 0, direction: 0 }],
        stops: [{ stopName: 'Pl. Tereses', time: '08:10:00', lastTime: '08:10:00', delayMins: 14, isClicked: true, source: 'gps' }]
      }
    }
  }, 'L1', 'Pl. Tereses', false);
  assertAllWrappersFocusable(ddContent.innerHTML, '_renderIncidentDrilldown', 1);
  assert.equal(scrollInitCalls, 3, '_renderIncidentDrilldown invokes initObservatoriTableScrolls');

  const sampleInc = {
    lineCode: 'L1', stopName: 'Pl. Tereses', delayMins: 28,
    timestamp: Date.parse('2026-10-01T08:15:00Z'), vehicleId: '2672', isRealTime: true, anomalyType: 'trip_relink'
  };
  wired.renderDelayIncidentsView({
    summary: { maxDelayMins: 28, maxCommercialDelayMins: 14, minDelayThreshold: 5 },
    topIncidents: [{ ...sampleInc, delayMins: 14 }],
    investigationIncidents: [sampleInc],
    telemetryAnomalies: [sampleInc],
    incidentTrips: [],
    edgeCases: [{
      kind: 'relink', lineCode: 'L2', vehicleId: '2679',
      fromTs: Date.parse('2026-10-01T08:00:00Z'), toTs: Date.parse('2026-10-01T08:05:00Z'),
      fromStop: 'Stop A', toStop: 'Stop B', delayBefore: 20, delayAfter: 0,
      gpsPoints: 3, signal: 'kept', stop: 'Stop A', at: Date.parse('2026-10-01T08:00:00Z')
    }]
  }, 'all', 168, 'top');
  assertAllWrappersFocusable(incContainer.innerHTML, 'renderDelayIncidentsView', 4);
  assert.equal(scrollInitCalls, 4, 'renderDelayIncidentsView invokes initObservatoriTableScrolls');

  wired.renderMonthlyReport({
    month: '2026-10',
    generationTimestamp: Date.parse('2026-10-31T12:00:00Z'),
    summary: { totalVisits: 1000, onTimePct: 80, earlyPct: 5, latePct: 10, severeLatePct: 5, avgDelayMins: 1.2 },
    dataCoverage: { coveragePct: 99, activeFeedHours: 700, scheduledServiceHours: 708 },
    linesPunctuality: [{ lineCode: 'L1', visitCount: 200, onTimePct: 82, earlyPct: 4, latePct: 10, severeLatePct: 4, avgDelayMins: 1.1, maxDelayMins: 12 }],
    hourlyPunctuality: [{ hourLabel: '08:00', visitCount: 150, onTimePct: 75, earlyPct: 3, latePct: 15, severeLatePct: 7, avgDelayMins: 2.1 }],
    worstStops: [{ stopName: 'Pl. Tereses', lines: ['L1'], visitCount: 80, onTimePct: 65, latePct: 25, severeLatePct: 10, avgDelayMins: 3.4 }],
    methodology: 'Test methodology'
  });
  assertAllWrappersFocusable(monContainer.innerHTML, 'renderMonthlyReport', 3);
  assert.equal(scrollInitCalls, 5, 'renderMonthlyReport invokes initObservatoriTableScrolls');

  // 11d. Source-wide structural audit: zero raw <div class="observatori-table-wrapper|drilldown-table-scroll"> literals in public/js/screens/observatori/
  const rawWrapperRe = /<div\b[^>]*\bclass\s*=\s*["'][^"']*\b(?:observatori-table-wrapper|drilldown-table-scroll)\b/gi;
  const rawWrapperMatches = obsSrc.match(rawWrapperRe) || [];
  assert.equal(rawWrapperMatches.length, 0, `expected 0 raw scrollable wrapper <div> literals in public/js/screens/observatori/, found ${rawWrapperMatches.length}`);

  const wrapperHelperCalls = (obsSrc.match(/this\.renderScrollableTableWrapper\(/g) || []).length;
  const scrollableTableCalls = (obsSrc.match(/\bscrollable:\s*true\b/g) || []).length;
  assert.ok(wrapperHelperCalls >= 10, `expected >= 10 renderScrollableTableWrapper calls (9 custom + 1 in renderAccessibleTable), found ${wrapperHelperCalls}`);
  assert.ok(scrollableTableCalls >= 8, `expected >= 8 renderAccessibleTable({ scrollable: true }) calls, found ${scrollableTableCalls}`);

  // 11e. CSS guard: .observatori-table-wrapper:focus-visible and .drilldown-table-scroll:focus-visible use --focus-ring
  assert.match(
    css,
    /\.observatori-table-wrapper:focus-visible\s*,\s*\.drilldown-table-scroll:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--focus-ring\)\s*;[^}]*outline-offset:\s*2px\s*;/s,
    'dades.css defines :focus-visible with 2px solid var(--focus-ring) and outline-offset: 2px for .observatori-table-wrapper and .drilldown-table-scroll'
  );
  ok('all 17 scrollable table wrappers use shared focusable region helper, invoke initObservatoriTableScrolls, and define :focus-visible --focus-ring');
}

// 12. Shared drilldown metric cells and table scroll hint helpers
{
  const { ObservatoriApp } = loadObservatori();
  const app = Object.create(ObservatoriApp.prototype);

  // 12a. _renderDrilldownMetricCells: low-sample '*', delayColor thresholds (bus & rail), avgFontWeight, and null fallbacks
  const lowSample = app._renderDrilldownMetricCells(
    { sampleCount: 3, avgDelay: 5.4, maxDelay: 9.2, severeLatePct: null },
    { avgFontWeight: '800' }
  );
  assert.ok(lowSample.includes('<td>3 *</td>'), 'low sample count (1-4) appends * marker');
  assert.ok(lowSample.includes('style="font-weight:800; color:var(--accent-danger);"'), 'avgDelay > 3 uses --accent-danger and custom font-weight');
  assert.ok(lowSample.includes('<td>—</td>'), 'null severeLatePct falls back to em-dash');

  const lateBusSample = app._renderDrilldownMetricCells(
    { sampleCount: 5, avgDelay: 3.1, maxDelay: 6.0, severeLatePct: 20 },
    { avgFontWeight: '700' }
  );
  assert.ok(lateBusSample.includes('<td>5</td>'), 'sampleCount >= 5 omits * marker');
  assert.ok(lateBusSample.includes('style="font-weight:700; color:var(--accent-danger);"'), 'avgDelay > default onTimeMaxMins (3) uses --accent-danger and font-weight 700');
  assert.ok(lateBusSample.includes('<td>20%</td>'), 'numeric severeLatePct renders percentage');

  const normalSample = app._renderDrilldownMetricCells(
    { sampleCount: 0, avgDelay: 0.5, maxDelay: 1.0, severeLatePct: 0 }
  );
  assert.ok(normalSample.includes('<td>0</td>'), 'sampleCount === 0 omits * marker');
  assert.ok(normalSample.includes('style="font-weight:600; color:var(--accent-live);"'), 'on-time avgDelay (-1..3) uses --accent-live and default font-weight 600');
  assert.ok(normalSample.includes('<td>0%</td>'), 'zero severeLatePct renders 0% rather than em-dash');

  const earlySample = app._renderDrilldownMetricCells(
    { sampleCount: 8, avgDelay: -1.5, maxDelay: -0.5, severeLatePct: 0 }
  );
  assert.ok(earlySample.includes('style="font-weight:600; color:var(--punct-early);"'), 'early avgDelay (< -1) uses --punct-early');
  assert.ok(earlySample.includes('-1.5 min'), 'early avgDelay renders without leading plus');

  const nullSample = app._renderDrilldownMetricCells(
    { sampleCount: 0, avgDelay: null, maxDelay: null, severeLatePct: null }
  );
  assert.ok(nullSample.includes('style="font-weight:600; color:var(--text-muted);"'), 'null avgDelay uses --text-muted');

  const railOnTimeSample = app._renderDrilldownMetricCells(
    { sampleCount: 10, avgDelay: 5.0, maxDelay: 7.0, severeLatePct: 10 },
    { onTimeMaxMins: 5 }
  );
  assert.ok(railOnTimeSample.includes('style="font-weight:600; color:var(--accent-live);"'), 'rail avgDelay <= 5 uses --accent-live when onTimeMaxMins is 5');

  const railLateSample = app._renderDrilldownMetricCells(
    { sampleCount: 10, avgDelay: 5.1, maxDelay: 8.0, severeLatePct: 15 },
    { onTimeMaxMins: 5 }
  );
  assert.ok(railLateSample.includes('style="font-weight:600; color:var(--accent-danger);"'), 'rail avgDelay > 5 uses --accent-danger when onTimeMaxMins is 5');

  // 12b. renderTableScrollHint: aria-hidden markup and single source of truth across the 3 ranking tables
  const hintHtml = app.renderTableScrollHint();
  assert.ok(hintHtml.includes('<div class="observatori-table-scroll-hint" aria-hidden="true">'), 'renderTableScrollHint emits aria-hidden scroll hint container');
  assert.ok(hintHtml.includes('<span class="scroll-hint-icon">↔</span>'), 'scroll hint includes icon');
  assert.ok(hintHtml.includes('<span class="scroll-hint-chevron">›</span>'), 'scroll hint includes chevron');
  assert.equal((obsSrc.match(/this\.renderTableScrollHint\(\)/g) || []).length, 3, 'all 3 ranking tables use renderTableScrollHint()');
  assert.equal((obsSrc.match(/class="observatori-table-scroll-hint"/g) || []).length, 1, 'scroll hint markup is defined once in renderTableScrollHint()');
  ok('_renderDrilldownMetricCells and renderTableScrollHint preserve formatting, fallbacks, and single-source markup');
}

// 13. Mobile heatmap stop labels (WCAG 2.5.3 G211) and expand button naming (WCAG 4.1.2 ARIA14 & G108)
{
  // 13a. All three locale dictionaries define non-empty dades.heatColExpand and dades.heatColCollapse
  for (const file of ['ca', 'es', 'en'].map(l => fl.I18N_NAMESPACE_FILE('dades', l))) {
    const src = read(file);
    assert.match(src, /'dades\.heatColExpand':\s*['"][^'"]+['"]/, `${file} defines non-empty dades.heatColExpand`);
    assert.match(src, /'dades\.heatColCollapse':\s*['"][^'"]+['"]/, `${file} defines non-empty dades.heatColCollapse`);
  }

  // 13b. renderStopHeatmap() emits single .stop-heat-name without dual spans or overriding aria-label,
  // and initializes .stop-heat-col-expand with dades.heatColExpand
  const { ObservatoriApp } = loadObservatori();
  const app = Object.create(ObservatoriApp.prototype);
  app.availableLines = [];
  const sampleStops = [{
    stopName: 'El Palau',
    lineCode: 'L3',
    agencyId: 'mataro',
    arrivalCount: 18,
    avgDelay: 2.5,
    maxDelay: 6,
    hourly: Array.from({ length: 24 }, (_, h) => ({
      hour: String(h).padStart(2, '0'),
      sampleCount: h === 9 ? 8 : 0,
      avgDelay: h === 9 ? 2.5 : null,
      maxDelay: h === 9 ? 6 : null,
      severeLatePct: h === 9 ? 10 : null
    }))
  }];

  const html = app.renderStopHeatmap(sampleStops);
  assert.ok(!html.includes('stop-heat-name-short'), 'renderStopHeatmap omits legacy .stop-heat-name-short');
  assert.ok(!html.includes('stop-heat-name-full'), 'renderStopHeatmap omits legacy .stop-heat-name-full');
  assert.ok(!obsSrc.includes('shortStopLabel'), 'obs-heatmap.js removes shortStopLabel helper');

  const rowBtnMatch = html.match(/<button\b[^>]*class="observatori-cell-btn stop-heat-row-btn"[^>]*>[\s\S]*?<\/button>/);
  assert.ok(rowBtnMatch, 'renderStopHeatmap emits .stop-heat-row-btn');
  assert.ok(!/\baria-label="/.test(rowBtnMatch[0]), '.stop-heat-row-btn omits overriding aria-label so accessible name matches visible text');
  assert.ok(rowBtnMatch[0].includes('<span class="stop-heat-name">El Palau</span> <span class="stop-heat-line-code">L3</span>'),
    '.stop-heat-row-btn renders single .stop-heat-name beside .stop-heat-line-code');

  const expandBtnMatch = html.match(/<button\b[^>]*class="stop-heat-col-expand"[^>]*>/);
  assert.ok(expandBtnMatch, 'renderStopHeatmap emits .stop-heat-col-expand');
  assert.ok(expandBtnMatch[0].includes('aria-expanded="false"'), '.stop-heat-col-expand initializes aria-expanded="false"');
  assert.ok(expandBtnMatch[0].includes('aria-label="dades.heatColExpand"'), '.stop-heat-col-expand initializes aria-label to dades.heatColExpand');
  assert.ok(expandBtnMatch[0].includes('title="dades.heatColExpand"'), '.stop-heat-col-expand initializes title to dades.heatColExpand');

  // 13c. Clicking .stop-heat-col-expand toggles aria-expanded and swaps aria-label & title
  const clickHandlers = [];
  const mainContainer = {
    addEventListener(type, fn) {
      if (type === 'click') clickHandlers.push(fn);
    }
  };
  const { ObservatoriApp: BootApp } = loadObservatori({
    document: {
      activeElement: null,
      hidden: false,
      body: { dataset: {}, style: {} },
      addEventListener() {},
      getElementById: () => null,
      querySelector: sel => (sel === '.observatori-page-container' ? mainContainer : null),
      querySelectorAll: () => []
    },
    setInterval: () => 0,
    clearInterval: () => {}
  }, { boot: true });
  const bootApp = Object.create(BootApp.prototype);
  bootApp.bindEvents();
  assert.ok(clickHandlers.length >= 1, 'bindEvents registers .observatori-page-container click handler');

  let expandedState = false;
  const tableEl = {
    classList: {
      toggle(cls) {
        assert.equal(cls, 'is-col-expanded');
        expandedState = !expandedState;
        return expandedState;
      }
    }
  };
  const btnAttrs = new Map([
    ['aria-expanded', 'false'],
    ['aria-label', 'dades.heatColExpand'],
    ['title', 'dades.heatColExpand']
  ]);
  const expandBtn = {
    closest: sel => (sel === '.stop-heatmap' ? tableEl : null),
    setAttribute(k, v) { btnAttrs.set(k, v); },
    getAttribute(k) { return btnAttrs.get(k); }
  };
  const fakeEvent = {
    preventDefault() {},
    target: { closest: sel => (sel === '.stop-heatmap button.stop-heat-col-expand' ? expandBtn : null) }
  };

  for (const fn of clickHandlers) fn(fakeEvent);
  assert.equal(btnAttrs.get('aria-expanded'), 'true', 'first click sets aria-expanded="true"');
  assert.equal(btnAttrs.get('aria-label'), 'dades.heatColCollapse', 'first click updates aria-label to dades.heatColCollapse');
  assert.equal(btnAttrs.get('title'), 'dades.heatColCollapse', 'first click updates title to dades.heatColCollapse');

  for (const fn of clickHandlers) fn(fakeEvent);
  assert.equal(btnAttrs.get('aria-expanded'), 'false', 'second click sets aria-expanded="false"');
  assert.equal(btnAttrs.get('aria-label'), 'dades.heatColExpand', 'second click restores aria-label to dades.heatColExpand');
  assert.equal(btnAttrs.get('title'), 'dades.heatColExpand', 'second click restores title to dades.heatColExpand');

  // 13d. CSS uses flex layout + CSS ellipsis truncation in collapsed mobile state without dual-span display toggles
  assert.ok(!css.includes('.stop-heat-name-short'), 'heatmap.css removes .stop-heat-name-short rules');
  assert.ok(!css.includes('.stop-heat-name-full'), 'heatmap.css removes .stop-heat-name-full rules');
  assert.match(
    css,
    /\.stop-heatmap\s+\.stop-heat-row-btn\s*\{[^}]*display:\s*flex[^}]*gap:\s*0\.25rem[^}]*min-width:\s*0/s,
    '.stop-heat-row-btn is a flex container with gap: 0.25rem and min-width: 0'
  );
  assert.match(
    css,
    /\.stop-heat-line-code\s*\{[^}]*flex-shrink:\s*0/s,
    '.stop-heat-line-code sets flex-shrink: 0'
  );
  assert.match(
    css,
    /@media\s*\(max-width:\s*640px\)\s*\{[\s\S]*?\.stop-heatmap:not\(\.is-col-expanded\)\s+\.stop-heat-name\s*\{[^}]*overflow:\s*hidden[^}]*text-overflow:\s*ellipsis[^}]*white-space:\s*nowrap[^}]*min-width:\s*0/s,
    'heatmap.css applies CSS ellipsis truncation to .stop-heat-name when collapsed under @media (max-width: 640px)'
  );
  ok('mobile heatmap stop labels use single DOM node with CSS ellipsis and localized expand/collapse button naming');
}

// 14. Scoped initObservatoriTableScrolls(root) and in-place switchIncidentSubTab scroll init
{
  const makeScrollWrapper = () => {
    const classes = new Set();
    let listeners = 0;
    return {
      scrollWidth: 400,
      clientWidth: 200,
      scrollLeft: 0,
      scrollHeight: 100,
      clientHeight: 100,
      scrollTop: 0,
      closest: () => null,
      addEventListener() { listeners++; },
      removeEventListener() {},
      get listenerCount() { return listeners; },
      classList: {
        toggle(c, f) { if (f) classes.add(c); else classes.delete(c); },
        remove(...cs) { cs.forEach(c => classes.delete(c)); },
        contains(c) { return classes.has(c); }
      }
    };
  };

  const docWrapper = makeScrollWrapper();
  const panelWrapper = makeScrollWrapper();
  let docQueries = 0;
  let panelQueries = 0;

  const panelEl = {
    innerHTML: '',
    querySelectorAll(sel) {
      if (sel === '.observatori-table-wrapper, .drilldown-table-scroll') {
        panelQueries++;
        return [panelWrapper];
      }
      return [];
    }
  };

  const { ObservatoriApp } = loadObservatori({
    window: { innerWidth: 1024, addEventListener() {}, location: { search: '' } },
    document: {
      body: { dataset: {} },
      getElementById: id => (id === 'incident-tab-panel' ? panelEl : null),
      querySelector: () => null,
      querySelectorAll(sel) {
        if (sel === '.observatori-table-wrapper, .drilldown-table-scroll') {
          docQueries++;
          return [docWrapper];
        }
        return [];
      }
    }
  });

  const app = Object.create(ObservatoriApp.prototype);
  app.getLineColor = () => '#2563eb';
  app.chipInk = () => '#ffffff';
  app._currentIncidentLine = 'all';
  app._currentIncidentHours = 168;
  app._currentIncidentMode = 'top';

  // Scoped call only queries root, not document
  app.initObservatoriTableScrolls(panelEl);
  assert.equal(panelQueries, 1, 'initObservatoriTableScrolls(root) queries root');
  assert.equal(docQueries, 0, 'initObservatoriTableScrolls(root) does not query document');
  assert.equal(panelWrapper.listenerCount, 1, 'root wrapper receives scroll listener');
  assert.equal(docWrapper.listenerCount, 0, 'document wrapper outside root is untouched');

  // Default call without arguments queries document
  app.initObservatoriTableScrolls();
  assert.equal(docQueries, 1, 'initObservatoriTableScrolls() defaults to document');
  assert.equal(docWrapper.listenerCount, 1, 'document wrapper receives scroll listener on default call');

  // switchIncidentSubTab scopes initObservatoriTableScrolls to #incident-tab-panel
  const sampleInc = {
    lineCode: 'L1', stopName: 'Pl. Tereses', delayMins: 28,
    timestamp: Date.parse('2026-10-01T08:15:00Z'), vehicleId: '2672', isRealTime: true, anomalyType: 'trip_relink'
  };
  app.lastIncidentData = {
    summary: { maxDelayMins: 28, maxCommercialDelayMins: 14, minDelayThreshold: 5 },
    topIncidents: [{ ...sampleInc, delayMins: 14 }],
    investigationIncidents: [sampleInc],
    telemetryAnomalies: [sampleInc],
    incidentTrips: [],
    edgeCases: []
  };

  app.switchIncidentSubTab('investigation');
  assert.equal(panelQueries, 2, 'switchIncidentSubTab(investigation) scopes scroll init to #incident-tab-panel');
  assert.equal(docQueries, 1, 'switchIncidentSubTab(investigation) does not query document wrappers');
  assert.match(panelEl.innerHTML, /class="observatori-table-wrapper"[^>]*tabindex="0"[^>]*role="region"/, 'investigation sub-tab keeps focusable scrollable table wrapper');

  app.switchIncidentSubTab('top');
  assert.equal(panelQueries, 3, 'switchIncidentSubTab(top) scopes scroll init to #incident-tab-panel');
  assert.equal(docQueries, 1, 'switchIncidentSubTab(top) does not query document wrappers');

  ok('initObservatoriTableScrolls(root) scopes wrapper queries and switchIncidentSubTab targets #incident-tab-panel');
}

// 14. Shared TransitUtils.renderScrollableRegion helper, 6 bypassed charts/tables, public/js/screens/observatori/operators.js audit, and :focus-visible CSS
{
  const { ObservatoriApp, sandbox } = loadObservatori();
  const { renderScrollableRegion } = sandbox.window.TransitUtils;
  assert.equal(typeof renderScrollableRegion, 'function', 'window.TransitUtils.renderScrollableRegion is exported');

  // 14a. Unit tests for renderScrollableRegion
  const explicit = renderScrollableRegion({
    label: 'Chart <A> & "B"',
    className: 'hourly-chart-container op-chart',
    attrs: 'data-region="hourly"',
    content: '<div class="hourly-chart-track" role="img" aria-label="Chart"></div>'
  });
  assert.equal(
    explicit,
    '<div class="hourly-chart-container op-chart" tabindex="0" role="region" aria-label="Chart &lt;A&gt; &amp; &quot;B&quot;" data-region="hourly"><div class="hourly-chart-track" role="img" aria-label="Chart"></div></div>',
    'renderScrollableRegion escapes className, label, and preserves optional attrs'
  );

  const fromCaption = renderScrollableRegion({
    className: 'op-table-wrap',
    content: '<table class="op-table"><caption>Lines &amp; "Stats"</caption></table>'
  });
  assert.ok(
    fromCaption.startsWith('<div class="op-table-wrap" tabindex="0" role="region" aria-label="Lines &amp; &quot;Stats&quot;"><table class="op-table">'),
    'renderScrollableRegion derives aria-label from inner <caption> when label is omitted'
  );

  const noClass = renderScrollableRegion({
    label: 'Generic Region',
    content: '<span>Body</span>'
  });
  assert.equal(
    noClass,
    '<div tabindex="0" role="region" aria-label="Generic Region"><span>Body</span></div>',
    'renderScrollableRegion omits class attribute when className is empty'
  );

  assert.throws(
    () => renderScrollableRegion({ content: '<div>No caption</div>' }),
    /label|caption/i,
    'renderScrollableRegion throws when both label and <caption> are missing'
  );
  assert.throws(
    () => renderScrollableRegion({ label: '   ', content: '<table><caption>   </caption></table>' }),
    /label|caption/i,
    'renderScrollableRegion throws when label and <caption> are whitespace-only'
  );

  // 14b. Runtime verification for obs-adapters.js charts (renderRailHourly & renderMoventisExtras)
  const app = Object.create(ObservatoriApp.prototype);
  const railHtml = app.renderRailHourly({
    agency: 'Rodalies',
    shortName: 'Rodalies',
    onTimeMaxMins: 5,
    hourlyDelays: [{ hour: '08', timeWindow: '08:00 - 09:00', visitCount: 20, avgDelay: 3.2, latePercentage: 15 }]
  }, false);
  assert.match(
    railHtml,
    /<div class="hourly-chart-container op-chart" tabindex="0" role="region" aria-label="[^"]+"><div class="hourly-chart-track" role="img" aria-label="[^"]+">/,
    'renderRailHourly renders focusable region scrollport wrapping inner role="img" track'
  );

  const movHtml = app.renderMoventisExtras({
    lines: [],
    delays: {
      summary: { onTimeMaxMins: 3, buckets: {} },
      daily: [{ date: '2026-10-15', onTimePct: 82, avgDelayMins: 1.4, observations: 40 }]
    }
  });
  assert.match(
    movHtml,
    /<div class="hourly-chart-container op-chart is-trend" tabindex="0" role="region" aria-label="[^"]+"><div class="hourly-chart-track" role="img" aria-label="[^"]+">/,
    'renderMoventisExtras renders focusable region scrollport wrapping inner role="img" track'
  );

  // 14c. Source-wide structural audit including public/js/screens/observatori/operators.js
  const allObsSrc = fl.readConcat([...fl.OBSERVATORI_CORE_FILES, fl.OBSERVATORI_BOOT_FILE, fl.OPERATORS_FILE]).replace(/\r\n/g, '\n');
  const opSrc = read(fl.OPERATORS_FILE);

  const rawOpTableRe = /<div\b[^>]*\bclass\s*=\s*["'][^"']*\bop-table-wrap\b/gi;
  const rawChartRe = /<div\b[^>]*\bclass\s*=\s*["'][^"']*\bhourly-chart-container\b/gi;
  assert.equal((allObsSrc.match(rawOpTableRe) || []).length, 0, 'zero raw .op-table-wrap <div> literals bypass renderScrollableRegion across Observatory and public/js/screens/observatori/operators.js');
  assert.equal((allObsSrc.match(rawChartRe) || []).length, 0, 'zero raw .hourly-chart-container <div> literals bypass renderScrollableRegion across Observatory and public/js/screens/observatori/operators.js');

  const opHelperCalls = (opSrc.match(/window\.TransitUtils\.renderScrollableRegion\(/g) || []).length;
  assert.ok(opHelperCalls >= 3, `public/js/screens/observatori/operators.js uses window.TransitUtils.renderScrollableRegion at all 3 sites (found ${opHelperCalls})`);

  assert.match(
    read('public/js/screens/observatori/obs-report.js'),
    /renderScrollableTableWrapper\([^)]*\)\s*\{[\s\S]*?window\.TransitUtils\.renderScrollableRegion\(/,
    'obs-report.js delegates renderScrollableTableWrapper to window.TransitUtils.renderScrollableRegion'
  );

  // 14d. CSS :focus-visible rules for charts and operator tables use var(--focus-ring)
  assert.match(
    css,
    /\.hourly-chart-container:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--focus-ring\)\s*;[^}]*outline-offset:\s*2px\s*;/s,
    'charts.css defines .hourly-chart-container:focus-visible with 2px solid var(--focus-ring) and outline-offset: 2px'
  );
  assert.match(
    css,
    /\.op-table-wrap:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--focus-ring\)\s*;[^}]*outline-offset:\s*2px\s*;/s,
    'rail.css defines .op-table-wrap:focus-visible with 2px solid var(--focus-ring) and outline-offset: 2px'
  );
  ok('TransitUtils.renderScrollableRegion powers all Observatory charts and operator tables with :focus-visible --focus-ring');
}

console.log('🎉 ALL OBSERVATORY ACCESSIBILITY TABLE & CHART TESTS PASSED!');
