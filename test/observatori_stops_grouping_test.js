/**
 * test/observatori_stops_grouping_test.js
 *
 * Verifies grouped-by-line stop header averages and delay colors in
 * ObservatoriApp._renderReportStopsSection:
 *  1. Visit-weighted averaging weights stops by arrivalCount instead of
 *     unweighted mean (low-volume outlier vs high-volume stop).
 *  2. Null, empty, or non-finite avgDelay and non-positive arrivalCount
 *     stops are excluded rather than coerced to 0 in the denominator.
 *  3. All-invalid groups render null average as muted "—" (var(--text-muted)).
 *  4. Rail operator onTimeMaxMins: 5 colors +4.2 min as on-time
 *     (var(--accent-live)) and +5.5 min as danger (var(--accent-danger)).
 *  5. Exact +3.0 min bus boundary colors as on-time (var(--accent-live)),
 *     and missing onTimeMaxMins falls back to 3.
 *  6. Early (< -1 min) colors as var(--punct-early) and on-time colors as
 *     var(--accent-live).
 */
'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function createApp(lang = 'ca') {
  const windowObj = {
    ArriboI18n: {
      lang,
      t: k => k
    },
    location: { pathname: '/dades', search: '', href: 'http://localhost/dades' },
    history: { replaceState() {}, pushState() {} },
    addEventListener() {},
    removeEventListener() {},
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    innerWidth: 1280
  };
  const documentObj = {
    body: { dataset: { dadesScope: 'all' } },
    documentElement: { setAttribute() {}, getAttribute: () => null },
    getElementById: () => null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
    removeEventListener() {}
  };

  const ctx = vm.createContext({
    window: windowObj,
    self: windowObj,
    globalThis: windowObj,
    document: documentObj,
    console,
    URL,
    URLSearchParams,
    setTimeout,
    clearTimeout,
    AbortController,
    DOMException
  });
  windowObj.window = windowObj;
  windowObj.document = documentObj;

  fl.loadSharedUtils(ctx);
  fl.loadObservatori(ctx, { includeBoot: false });

  const ObservatoriApp = vm.runInContext('ObservatoriApp', ctx);
  const app = Object.create(ObservatoriApp.prototype);
  app.groupByLine = true;
  app.worstStopsLimit = 50;
  app.availableLines = [];
  app.sorts = { worstStops: { key: 'avgDelay', asc: false } };
  app.getLineColor = () => '#0066cc';
  app.chipInk = () => '#ffffff';
  return app;
}

function renderGroupedHeader(app, worstStops) {
  const html = app._renderReportStopsSection({
    worstStops,
    isAllStopsMode: true,
    matchingPunctualCount: 0,
    matchingTotalCount: worstStops.length,
    matchingBottleneckCount: 0,
    filterText: '',
    lineFilter: ''
  });
  const headers = [];
  const headerRe = /<tr class="observatori-group-header-row">([\s\S]*?)<\/tr>/g;
  let m;
  while ((m = headerRe.exec(html)) !== null) {
    const block = m[1];
    const badge = block.match(/class="observatori-line-badge"[^>]*>([^<]+)<\/span>/)?.[1] || '';
    const avgMatch = block.match(/dades\.groupAvgDelay\s*<strong([^>]*)>([^<]+)<\/strong>/);
    headers.push({
      lineCode: badge,
      strongAttrs: avgMatch ? avgMatch[1] : '',
      avgText: avgMatch ? avgMatch[2] : ''
    });
  }
  return { html, headers };
}

console.log('🧪 Testing Observatori grouped stop header averages and delay colors...');

// 1. Visit-weighted averaging: low-volume outlier vs high-volume stop
{
  const app = createApp('ca');
  const { headers } = renderGroupedHeader(app, [
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L1',
      stopName: 'Outlier Stop',
      avgDelay: 10.0,
      maxDelay: 12.0,
      arrivalCount: 1,
      onTimeMaxMins: 3,
      overallRank: 1
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L1',
      stopName: 'Busy Stop',
      avgDelay: 1.0,
      maxDelay: 3.0,
      arrivalCount: 99,
      onTimeMaxMins: 3,
      overallRank: 2
    }
  ]);

  assert.equal(headers.length, 1);
  // Weighted average = (10*1 + 1*99) / 100 = 1.09 -> +1,1 min (unweighted would be +5,5 min)
  assert.equal(headers[0].avgText, '+1,1 min');
  assert.match(headers[0].strongAttrs, /style="color:var\(--accent-live\);"/);
  assert.doesNotMatch(headers[0].strongAttrs, /u-text-danger|u-text-warning/);
  ok('visit-weighted mean prevents low-volume outlier from skewing header delay');
}

// 2. Null/empty/non-finite avgDelay and non-positive arrivalCount excluded from denominator
{
  const app = createApp('ca');
  const { headers } = renderGroupedHeader(app, [
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L2',
      stopName: 'Valid Stop',
      avgDelay: 4.0,
      maxDelay: 6.0,
      arrivalCount: 10,
      onTimeMaxMins: 3,
      overallRank: 1
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L2',
      stopName: 'Null Delay Stop',
      avgDelay: null,
      maxDelay: 0,
      arrivalCount: 50,
      onTimeMaxMins: 3,
      overallRank: 2
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L2',
      stopName: 'Empty Delay Stop',
      avgDelay: '',
      maxDelay: 0,
      arrivalCount: 25,
      onTimeMaxMins: 3,
      overallRank: 3
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L2',
      stopName: 'NaN Delay Stop',
      avgDelay: 'not-a-number',
      maxDelay: 0,
      arrivalCount: 20,
      onTimeMaxMins: 3,
      overallRank: 4
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L2',
      stopName: 'Zero Visits Stop',
      avgDelay: 0.0,
      maxDelay: 0,
      arrivalCount: 0,
      onTimeMaxMins: 3,
      overallRank: 5
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L2',
      stopName: 'Negative Visits Stop',
      avgDelay: -5.0,
      maxDelay: 0,
      arrivalCount: -3,
      onTimeMaxMins: 3,
      overallRank: 6
    }
  ]);

  assert.equal(headers.length, 1);
  // Only Valid Stop contributes -> +4,0 min (> 3 -> danger)
  assert.equal(headers[0].avgText, '+4,0 min');
  assert.match(headers[0].strongAttrs, /style="color:var\(--accent-danger\);"/);
  ok('null, empty, non-finite avgDelay and non-positive arrivalCount stops are excluded');
}

// 3. All stops invalid -> null average rendered as muted em-dash
{
  const app = createApp('ca');
  const { headers } = renderGroupedHeader(app, [
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L3',
      stopName: 'Missing Delay',
      avgDelay: null,
      arrivalCount: 15,
      onTimeMaxMins: 3,
      overallRank: 1
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L3',
      stopName: 'No Visits',
      avgDelay: 2.5,
      arrivalCount: 0,
      onTimeMaxMins: 3,
      overallRank: 2
    }
  ]);

  assert.equal(headers.length, 1);
  assert.equal(headers[0].avgText, '—');
  assert.match(headers[0].strongAttrs, /style="color:var\(--text-muted\);"/);
  ok('all-invalid group renders muted "—" with var(--text-muted)');
}

// 4. Rail operator onTimeMaxMins: 5 coloring (both within and above threshold)
{
  const app = createApp('en');
  const { headers } = renderGroupedHeader(app, [
    {
      agencyId: 'rodalies',
      agency: 'Rodalies',
      lineCode: 'R1',
      stopName: 'Mataró',
      avgDelay: 4.2,
      arrivalCount: 40,
      onTimeMaxMins: 5,
      overallRank: 1
    },
    {
      agencyId: 'fgc',
      agency: 'FGC',
      lineCode: 'S1',
      stopName: 'Terrassa',
      avgDelay: 5.5,
      arrivalCount: 30,
      onTimeMaxMins: 5,
      overallRank: 2
    }
  ]);

  const r1 = headers.find(h => h.lineCode === 'R1');
  const s1 = headers.find(h => h.lineCode === 'S1');
  assert.ok(r1 && s1);
  assert.equal(r1.avgText, '+4.2 min');
  assert.match(r1.strongAttrs, /style="color:var\(--accent-live\);"/);
  assert.equal(s1.avgText, '+5.5 min');
  assert.match(s1.strongAttrs, /style="color:var\(--accent-danger\);"/);
  ok('rail onTimeMaxMins: 5 colors +4.2 min on-time and +5.5 min danger');
}

// 5. Exact +3.0 min bus boundary and missing onTimeMaxMins fallback to 3
{
  const app = createApp('en');
  const { headers } = renderGroupedHeader(app, [
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L4',
      stopName: 'Boundary Stop A',
      avgDelay: 3.0,
      arrivalCount: 20,
      overallRank: 1
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L5',
      stopName: 'Over Boundary Stop',
      avgDelay: 3.1,
      arrivalCount: 20,
      onTimeMaxMins: undefined,
      overallRank: 2
    }
  ]);

  const l4 = headers.find(h => h.lineCode === 'L4');
  const l5 = headers.find(h => h.lineCode === 'L5');
  assert.ok(l4 && l5);
  assert.equal(l4.avgText, '+3.0 min');
  assert.match(l4.strongAttrs, /style="color:var\(--accent-live\);"/);
  assert.equal(l5.avgText, '+3.1 min');
  assert.match(l5.strongAttrs, /style="color:var\(--accent-danger\);"/);
  ok('exact +3.0 min bus boundary is on-time and missing onTimeMaxMins falls back to 3');
}

// 6. Early (< -1 min) and on-time (0.0 min) coloring
{
  const app = createApp('ca');
  const { headers } = renderGroupedHeader(app, [
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L6',
      stopName: 'Early Stop',
      avgDelay: -1.5,
      arrivalCount: 12,
      onTimeMaxMins: 3,
      overallRank: 1
    },
    {
      agencyId: 'mataro',
      agency: 'Mataró Bus',
      lineCode: 'L7',
      stopName: 'Zero Delay Stop',
      avgDelay: 0,
      arrivalCount: 15,
      onTimeMaxMins: 3,
      overallRank: 2
    }
  ]);

  const l6 = headers.find(h => h.lineCode === 'L6');
  const l7 = headers.find(h => h.lineCode === 'L7');
  assert.ok(l6 && l7);
  assert.equal(l6.avgText, '-1,5 min');
  assert.match(l6.strongAttrs, /style="color:var\(--punct-early\);"/);
  assert.equal(l7.avgText, '0,0 min');
  assert.match(l7.strongAttrs, /style="color:var\(--accent-live\);"/);
  ok('early (< -1 min) renders var(--punct-early) and 0.0 min renders var(--accent-live)');
}

console.log('🎉 ALL OBSERVATORI STOPS GROUPING ASSERTIONS PASSED!');
