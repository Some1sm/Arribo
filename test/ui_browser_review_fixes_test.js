'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const fl = require('./helpers/frontendLoader.cjs');

const ROOT = path.resolve(__dirname, '..');

function makeElement(id, tag = 'div') {
  const listeners = new Map();
  const attrs = new Map();
  const classes = new Set();
  const el = {
    id,
    tagName: tag.toUpperCase(),
    style: {},
    dataset: {},
    hidden: false,
    disabled: false,
    value: '',
    textContent: '',
    _innerHTML: '',
    focused: false,
    get innerHTML() { return this._innerHTML; },
    set innerHTML(val) { this._innerHTML = String(val); },
    focus() { this.focused = true; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(type, ev = {}) {
      for (const fn of listeners.get(type) || []) fn(ev);
    },
    classList: {
      add: (c) => classes.add(c),
      remove: (c) => classes.delete(c),
      toggle: (c, force) => {
        if (force === undefined) {
          if (classes.has(c)) classes.delete(c);
          else classes.add(c);
        } else if (force) classes.add(c);
        else classes.delete(c);
      },
      contains: (c) => classes.has(c)
    }
  };
  return el;
}

async function testMonthlyReportTimeoutErrorAndRetry() {
  const elements = new Map([
    ['journalism-content-container', makeElement('journalism-content-container')],
    ['journalism-termometre-container', makeElement('journalism-termometre-container')],
    ['journalism-incidents-container', makeElement('journalism-incidents-container')],
    ['journalism-monthly-container', makeElement('journalism-monthly-container')],
    ['journalism-search-bar-wrap', makeElement('journalism-search-bar-wrap')]
  ]);

  let retryBtn = null;
  let fetchMode = 'hang';
  let fetchCalls = 0;

  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    AbortController,
    Date,
    Map,
    encodeURIComponent,
    ObservatoriApp: function ObservatoriApp() {},
    document: {
      getElementById(id) {
        if (id === 'btn-retry-monthly-report') return retryBtn;
        return elements.get(id) || null;
      }
    },
    fetch(url, opts = {}) {
      fetchCalls++;
      if (fetchMode === 'hang') {
        return new Promise((resolve, reject) => {
          opts.signal?.addEventListener('abort', () => {
            const err = new Error('Aborted');
            err.name = 'AbortError';
            reject(err);
          });
        });
      }
      if (fetchMode === 'error_shell') {
        return Promise.resolve({
          ok: true,
          status: 200,
          json: async () => ({ success: true, error: 'Monthly report query failed', month: '2026-12' })
        });
      }
      return Promise.resolve({
        ok: true,
        status: 200,
        json: async () => ({
          success: true,
          month: '2026-12',
          summary: { totalVisits: 120, onTimePct: 88, earlyPct: 4, latePct: 6, severeLatePct: 2 },
          linesPunctuality: [],
          hourlyPunctuality: [],
          worstStops: [],
          dataCoverage: { coveragePct: 95, activeFeedHours: 400, scheduledServiceHours: 420 },
          methodology: 'Test methodology'
        })
      });
    }
  };
  sandbox.globalThis = sandbox;
  sandbox.window = sandbox;

  fl.runFilesInContext(['public/js/screens/observatori/obs-monthly.js'], sandbox);

  const app = Object.assign(new sandbox.ObservatoriApp(), {
    _monthlyCache: new Map(),
    _monthlyTimeoutMs: 30,
    esc: (s) => String(s ?? ''),
    t: (k, vars) => (vars ? `${k}:${JSON.stringify(vars)}` : k),
    locale: () => 'en-GB',
    renderLineFilter() {},
    showGpsGaps() {},
    _makeRenderState: (k) => k,
    _isSameRenderState: (a, b) => a === b,
    _setBoundedCache: (m, k, v) => m.set(k, v),
    renderAccessibleTable: () => '<table></table>',
    initObservatoriTableScrolls() {}
  });
  const monthlyCtrl = new sandbox.ObsMonthlyController(app);
  app.loadMonthlyReport = (...a) => monthlyCtrl.loadMonthlyReport(...a);
  app.renderMonthlyReport = (...a) => monthlyCtrl.renderMonthlyReport(...a);

  // 1. Timeout must exit spinner, show timeout error, and render a Retry button
  retryBtn = makeElement('btn-retry-monthly-report', 'button');
  await app.loadMonthlyReport('2026-12', true);
  const mc = elements.get('journalism-monthly-container');
  assert.equal(mc.getAttribute('aria-busy'), 'false', 'aria-busy must clear after timeout');
  assert.ok(mc.innerHTML.includes('dades.mTimeoutError'), 'timeout message must render');
  assert.ok(mc.innerHTML.includes('btn-retry-monthly-report'), 'retry button must render on timeout');

  // 2. Server success:true + error field must also render error + Retry
  fetchMode = 'error_shell';
  await app.loadMonthlyReport('2026-12', true);
  assert.ok(mc.innerHTML.includes('Monthly report query failed'), 'res.error must be shown instead of empty report');
  assert.ok(mc.innerHTML.includes('btn-retry-monthly-report'), 'retry button must render on res.error');

  // 3. Clicking Retry forces reload and renders the monthly report
  fetchMode = 'ok';
  const callsBeforeRetry = fetchCalls;
  retryBtn.dispatchEvent('click');
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(fetchCalls > callsBeforeRetry, 'Retry button must trigger a fresh fetch');
  assert.ok(mc.innerHTML.includes('monthly-report-wrapper'), 'successful retry must render monthly report');
  console.log('  ✓ Monthly report timeout, res.error handling, and Retry button verified');
}

function testZeroInlineScriptsOrHandlers() {
  const htmlFiles = ['index.html', 'plan.html', 'dades.html', 'fonts.html', 'sobre.html'];
  for (const name of htmlFiles) {
    const html = fs.readFileSync(path.join(ROOT, 'public', name), 'utf8');
    const scriptTags = html.match(/<script\b[^>]*>[\s\S]*?<\/script>/gi) || [];
    for (const tag of scriptTags) {
      assert.match(tag, /^<script\b[^>]*\bsrc=/i, `${name} must not contain inline <script> blocks: ${tag.slice(0, 80)}`);
      const body = tag.replace(/^<script\b[^>]*>/i, '').replace(/<\/script>$/i, '').trim();
      assert.equal(body, '', `${name} <script src=...> must have empty body`);
    }
    assert.equal(/\son(click|change|input|error|load|submit|keydown|keyup|focus|blur)\s*=/i.test(html), false, `${name} must not contain inline event handler attributes`);
  }
  console.log('  ✓ All 5 HTML shells contain zero inline <script> tags and zero inline on*= attributes');
}

function testStopListViewControlsAndCss() {
  const indexHtml = fs.readFileSync(path.join(ROOT, 'public/index.html'), 'utf8');
  assert.ok(indexHtml.includes('id="btn-stops-mode-list"'), 'index.html must include list toggle button');
  assert.ok(indexHtml.includes('aria-controls="stops-list-scroll"'), 'list tab must declare aria-controls');
  assert.ok(indexHtml.includes('aria-controls="stops-schematic-scroll"'), 'schematic tab must declare aria-controls');

  const schematicCss = fs.readFileSync(path.join(ROOT, 'public/css/components/schematic.css'), 'utf8');
  assert.ok(schematicCss.includes('scroll-margin-top:'), 'stop-view controls must set scroll-margin-top to avoid sticky header occlusion');
  assert.ok(schematicCss.includes('.btn-stops-view-mode > span') && schematicCss.includes('pointer-events: none'), 'inner span must not intercept hit-testing');
  assert.ok(schematicCss.includes('.btn-stops-view-mode:active'), 'stop-view controls must define active pressed styling');
  assert.ok(schematicCss.includes('.connection-banner[hidden]'), 'connection-banner[hidden] must force display: none');

  const responsiveCss = fs.readFileSync(path.join(ROOT, 'public/css/screens/responsive.css'), 'utf8');
  assert.ok(responsiveCss.includes('min-height: 40px'), 'mobile stop-view buttons must have touch-friendly min-height');

  const mapPopupsCss = fs.readFileSync(path.join(ROOT, 'public/css/components/map-popups.css'), 'utf8');
  assert.ok(mapPopupsCss.includes('.leaflet-container .leaflet-control-container'), 'map CSS must size Leaflet control container');
  assert.ok(mapPopupsCss.includes('display: flow-root'), 'map CSS must give .leaflet-top/.leaflet-bottom non-zero BFC height');
  console.log('  ✓ Stop-list controls, mobile touch targets, and Leaflet control wrapper CSS verified');
}

function testConnectivityAndPlannerStatus() {
  const bodyChildren = [];
  const docClassList = makeElement('html').classList;
  const listeners = new Map();
  let navOnLine = false;
  const statusCalls = [];

  const sandbox = {
    console,
    navigator: {
      get onLine() { return navOnLine; }
    },
    document: {
      readyState: 'complete',
      documentElement: { classList: docClassList },
      body: {
        appendChild(el) { bodyChildren.push(el); }
      },
      createElement(tag) { return makeElement('', tag); },
      addEventListener() {}
    },
    planApp: {
      lastSearchUrl: '/api/plan?from=A&to=B',
      stopPolling() {},
      refreshLiveDepartures() {},
      startPolling() {},
      updateConnectivityStatus(offline) { statusCalls.push(offline); }
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  fl.runFilesInContext([fl.PWA_FILE], sandbox);
  sandbox.ArriboConnectivity.registerPlanner(sandbox.planApp);
  sandbox.TransitPwa.init();

  const banner = bodyChildren.find((el) => el.className === 'connection-banner');
  assert.ok(banner, 'pwa.js must create connection-banner');
  assert.equal(banner.hidden, false, 'initial offline state must show banner');
  assert.equal(sandbox.ArriboConnectivity.isOffline(), true);

  // Successful live API response clears false-positive offline banner
  sandbox.ArriboConnectivity.markOnline();
  assert.equal(banner.hidden, true, 'markOnline must hide stale offline banner');
  assert.equal(docClassList.contains('is-offline'), false, 'markOnline must clear is-offline class');
  assert.equal(sandbox.ArriboConnectivity.isOffline(), false);
  assert.equal(statusCalls[statusCalls.length - 1], false, 'markOnline must update planner connectivity status');

  // Explicit offline event restores banner
  for (const fn of listeners.get('offline') || []) fn();
  assert.equal(banner.hidden, false, 'offline event must show banner again');
  assert.equal(statusCalls[statusCalls.length - 1], true);

  // Explicit online event clears banner
  navOnLine = true;
  for (const fn of listeners.get('online') || []) fn();
  assert.equal(banner.hidden, true, 'online event must hide banner');
  assert.equal(statusCalls[statusCalls.length - 1], false);
  console.log('  ✓ ArriboConnectivity markOnline() and planner connectivity status sync verified');
}

function testPlannerGpsInlineErrors() {
  const originInput = makeElement('page-planner-origin', 'input');
  const originError = makeElement('page-planner-origin-error', 'div');
  const gpsBtn = makeElement('btn-page-planner-gps', 'button');
  const elements = new Map([
    ['page-planner-origin', originInput],
    ['page-planner-origin-error', originError],
    ['btn-page-planner-gps', gpsBtn]
  ]);
  let alertCalled = false;
  const announced = [];
  let geoErrorToEmit = { code: 2 };

  const sandbox = {
    console,
    alert() { alertCalled = true; },
    navigator: {
      geolocation: {
        getCurrentPosition(_ok, errCb) {
          errCb(geoErrorToEmit);
        }
      }
    },
    TransitUtils: {
      announceStatus(msg, politeness) { announced.push({ msg, politeness }); }
    },
    ArriboI18n: { t: (k) => k },
    PlannerPageApp: function PlannerPageApp() {},
    document: {
      getElementById: (id) => elements.get(id) || null
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  fl.runFilesInContext(['public/js/screens/planner/planner-form.js'], sandbox);

  const app = Object.assign(new sandbox.PlannerPageApp(), {
    t: (k) => k
  });
  const formCtrl = new sandbox.PlannerFormController(app);
  app.handleGpsLocation = (...a) => formCtrl.handleGpsLocation(...a);

  // 1. POSITION_UNAVAILABLE (e.g. Google network location provider 403)
  app.handleGpsLocation();
  assert.equal(alertCalled, false, 'GPS error must not trigger blocking alert()');
  assert.equal(originError.hidden, false, 'inline origin error must be visible');
  assert.equal(originError.textContent, 'plan.geoError');
  assert.equal(originInput.getAttribute('aria-invalid'), 'true');
  assert.equal(originInput.focused, true, 'origin input must receive focus for manual entry');
  assert.equal(announced.length, 1);

  // 2. PERMISSION_DENIED
  originInput.focused = false;
  geoErrorToEmit = { code: 1 };
  app.handleGpsLocation();
  assert.equal(originError.textContent, 'plan.geoDenied');
  assert.equal(originInput.focused, true);

  // 3. TIMEOUT
  originInput.focused = false;
  geoErrorToEmit = { code: 3 };
  app.handleGpsLocation();
  assert.equal(originError.textContent, 'plan.geoTimeout');
  assert.equal(originInput.focused, true);

  // 4. Geolocation unsupported
  originInput.focused = false;
  sandbox.navigator.geolocation = null;
  app.handleGpsLocation();
  assert.equal(alertCalled, false, 'unsupported geolocation must not trigger blocking alert()');
  assert.equal(originError.textContent, 'plan.geoUnavailable');
  assert.equal(originInput.focused, true);
  console.log('  ✓ Planner GPS errors show inline field guidance, announce assertively, and focus origin input');
}

(async () => {
  console.log('Running UI browser-review fixes regression tests...');
  await testMonthlyReportTimeoutErrorAndRetry();
  testZeroInlineScriptsOrHandlers();
  testStopListViewControlsAndCss();
  testConnectivityAndPlannerStatus();
  testPlannerGpsInlineErrors();
  console.log('All UI browser-review fixes regression tests passed.');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
