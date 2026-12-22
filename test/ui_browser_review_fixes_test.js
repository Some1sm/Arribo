'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ROOT = path.resolve(__dirname, '..');

function makeClassList(initial = []) {
  const classes = new Set(initial);
  return {
    add: (...cs) => { for (const c of cs) if (c) classes.add(c); },
    remove: (...cs) => { for (const c of cs) classes.delete(c); },
    toggle: (c, force) => {
      if (force === undefined) {
        if (classes.has(c)) classes.delete(c);
        else classes.add(c);
      } else if (force) classes.add(c);
      else classes.delete(c);
    },
    contains: (c) => classes.has(c)
  };
}

function makeElement(id = '', tag = 'div', extra = {}) {
  const listeners = new Map();
  const attrs = new Map();
  const classList = makeClassList();
  const prepended = [];
  const el = {
    id,
    tagName: tag.toUpperCase(),
    className: '',
    style: {},
    dataset: {},
    hidden: false,
    disabled: false,
    value: '',
    textContent: '',
    scrollTop: 0,
    _innerHTML: '',
    focused: false,
    prepended,
    get innerHTML() { return this._innerHTML; },
    set innerHTML(val) { this._innerHTML = String(val); },
    focus() { this.focused = true; },
    blur() { this.focused = false; },
    click() { this.dispatchEvent('click', { target: this, preventDefault() {}, stopPropagation() {} }); },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    removeAttribute(k) { attrs.delete(k); },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(typeOrEv, evArg) {
      const type = typeof typeOrEv === 'string' ? typeOrEv : typeOrEv?.type;
      const ev = typeof typeOrEv === 'string' ? (evArg || {}) : typeOrEv;
      if (ev && !ev.type) ev.type = type;
      if (ev && !ev.target) ev.target = this;
      if (ev && typeof ev.preventDefault !== 'function') ev.preventDefault = () => {};
      if (ev && typeof ev.stopPropagation !== 'function') ev.stopPropagation = () => {};
      for (const fn of [...(listeners.get(type) || [])]) fn(ev);
    },
    querySelector: () => null,
    querySelectorAll: () => [],
    closest: () => null,
    contains: () => false,
    prepend(node) { prepended.unshift(node); },
    appendChild() {},
    classList,
    ...extra
  };
  return el;
}

async function testObservatoriMonthlyLifecycleAndErrors() {
  const elements = new Map([
    ['journalism-content-container', makeElement('journalism-content-container')],
    ['journalism-termometre-container', makeElement('journalism-termometre-container')],
    ['journalism-incidents-container', makeElement('journalism-incidents-container')],
    ['journalism-monthly-container', makeElement('journalism-monthly-container')],
    ['journalism-search-bar-wrap', makeElement('journalism-search-bar-wrap')],
    ['dades-tab-status', makeElement('dades-tab-status')]
  ]);

  let retryBtn = null;
  let fetchMode = 'hang';
  let fetchCalls = 0;
  let lastAbortSignal = null;

  const docBody = makeElement('body', 'body');
  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    AbortController,
    Date,
    Map,
    Set,
    URLSearchParams,
    encodeURIComponent,
    requestAnimationFrame: (fn) => fn(),
    location: { search: '', pathname: '/dades' },
    history: { replaceState() {} },
    TransitUtils: { esc: (s) => String(s ?? ''), t: (k, v, fb) => (sandbox.ArriboI18n ? sandbox.ArriboI18n.t(k, v) : (fb ?? k)) },
    ArriboI18n: {
      lang: 'en',
      t: (k, vars) => (vars ? `${k}:${JSON.stringify(vars)}` : k)
    },
    document: {
      body: docBody,
      documentElement: makeElement('html', 'html'),
      getElementById(id) {
        if (id === 'btn-retry-monthly-report') return retryBtn;
        return elements.get(id) || null;
      },
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener() {}
    },
    fetch(url, opts = {}) {
      fetchCalls++;
      lastAbortSignal = opts.signal || null;
      if (fetchMode === 'hang') {
        return new Promise((_resolve, reject) => {
          opts.signal?.addEventListener('abort', () => {
            const err = new Error('Aborted');
            err.name = 'AbortError';
            reject(err);
          });
        });
      }
      if (fetchMode === 'http_500_non_json') {
        return Promise.resolve({
          ok: false,
          status: 500,
          json: async () => { throw new SyntaxError('Unexpected token < in JSON'); }
        });
      }
      if (fetchMode === 'network_type_error') {
        return Promise.reject(new TypeError('Failed to fetch'));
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

  const ctx = vm.createContext(sandbox);
  fl.loadObservatori(ctx);

  const app = Object.assign(Object.create(ctx.ObservatoriApp.prototype), {
    currentHours: 24,
    currentTab: 'monthly',
    currentView: 'monthly',
    _monthlyCache: new Map(),
    _monthlyTimeoutMs: 30,
    _monthlyAbort: null,
    _monthlyTimeout: null,
    _currentMonthlyMonth: '2026-12',
    renderLineFilter() {},
    showGpsGaps() {},
    loadJournalismReport() {},
    renderAccessibleTable: () => '<table></table>',
    initObservatoriTableScrolls() {}
  });

  const mc = elements.get('journalism-monthly-container');

  // 1. Switching away via real obs-core.js setView('overview') aborts in-flight monthly fetch
  //    and non-timeout AbortError renders no stale error banner.
  app._monthlyTimeoutMs = 5000;
  fetchMode = 'hang';
  const pendingLoad = app.loadMonthlyReport('2026-12', true);
  assert.ok(app._monthlyReq && app._monthlyReq.controller, 'in-flight monthly fetch must register _monthlyReq.controller');
  assert.equal(mc.getAttribute('aria-busy'), 'true', 'aria-busy must be true while loading');
  const inflightSignal = lastAbortSignal;
  assert.equal(inflightSignal.aborted, false);

  app.setView('overview');
  await pendingLoad;
  assert.equal(inflightSignal.aborted, true, 'setView must abort in-flight monthly fetch');
  assert.equal(app._monthlyReq.controller, null, '_monthlyReq.controller must be cleared after abort');
  assert.equal(mc.getAttribute('aria-busy'), 'false', 'aria-busy must clear after abort');
  assert.equal(mc.innerHTML.includes('monthly-error-state'), false, 'non-timeout AbortError must not render error banner');
  assert.equal(mc.innerHTML.includes('dades.mTimeoutError'), false, 'non-timeout AbortError must not render timeout error');
  assert.equal(mc.innerHTML.includes('dades.mConnError'), false, 'non-timeout AbortError must not render connection error');

  // 2. Non-JSON HTTP 500 must render HTTP 500 fallback + Retry button
  fetchMode = 'http_500_non_json';
  retryBtn = makeElement('btn-retry-monthly-report', 'button');
  await app.loadMonthlyReport('2026-12', true);
  assert.equal(mc.getAttribute('aria-busy'), 'false', 'aria-busy must clear after HTTP 500');
  assert.ok(mc.innerHTML.includes('monthly-error-state') && mc.innerHTML.includes('role="alert"'), 'HTTP 500 must render alert error state');
  assert.ok(mc.innerHTML.includes('HTTP 500'), 'non-JSON HTTP 500 must display HTTP 500 fallback detail');
  assert.ok(mc.innerHTML.includes('btn-retry-monthly-report'), 'retry button must render on HTTP 500');

  // 3. Network TypeError must render dades.mConnError + Retry button
  fetchMode = 'network_type_error';
  retryBtn = makeElement('btn-retry-monthly-report', 'button');
  await app.loadMonthlyReport('2026-12', true);
  assert.equal(mc.getAttribute('aria-busy'), 'false', 'aria-busy must clear after network TypeError');
  assert.ok(mc.innerHTML.includes('monthly-error-state') && mc.innerHTML.includes('role="alert"'), 'TypeError must render alert error state');
  assert.ok(mc.innerHTML.includes('dades.mConnError'), 'network TypeError must render dades.mConnError');
  assert.ok(mc.innerHTML.includes('Failed to fetch'), 'network TypeError must include error message');
  assert.ok(mc.innerHTML.includes('btn-retry-monthly-report'), 'retry button must render on TypeError');

  // 4. Timeout must exit spinner, show timeout error, and render a Retry button
  app._monthlyTimeoutMs = 30;
  fetchMode = 'hang';
  retryBtn = makeElement('btn-retry-monthly-report', 'button');
  await app.loadMonthlyReport('2026-12', true);
  assert.equal(mc.getAttribute('aria-busy'), 'false', 'aria-busy must clear after timeout');
  assert.ok(mc.innerHTML.includes('dades.mTimeoutError'), 'timeout message must render');
  assert.ok(mc.innerHTML.includes('btn-retry-monthly-report'), 'retry button must render on timeout');

  // 5. Server success:true + error field must also render error + Retry
  fetchMode = 'error_shell';
  retryBtn = makeElement('btn-retry-monthly-report', 'button');
  await app.loadMonthlyReport('2026-12', true);
  assert.ok(mc.innerHTML.includes('Monthly report query failed'), 'res.error must be shown instead of empty report');
  assert.ok(mc.innerHTML.includes('btn-retry-monthly-report'), 'retry button must render on res.error');

  // 6. Clicking Retry forces reload and renders the monthly report
  fetchMode = 'ok';
  const callsBeforeRetry = fetchCalls;
  retryBtn.dispatchEvent('click');
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(fetchCalls > callsBeforeRetry, 'Retry button must trigger a fresh fetch');
  assert.ok(mc.innerHTML.includes('monthly-report-wrapper'), 'successful retry must render monthly report');
  console.log('  ✓ Observatori real modules (obs-core + obs-monthly): setView abort, AbortError suppression, HTTP 500, TypeError, timeout, and Retry verified');
}

function testZeroInlineScriptsOrHandlers() {
  const htmlFiles = fl.HTML_PAGE_FILES.map(f => f.replace(/^public\//, ''));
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
  console.log('  ✓ All public/ HTML shells contain zero inline <script> tags and zero inline on*= attributes');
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
  const noticesCss = fs.readFileSync(path.join(ROOT, 'public/css/components/notices.css'), 'utf8');
  assert.ok(noticesCss.includes('.connection-banner[hidden]'), 'connection-banner[hidden] must force display: none');

  const responsiveCss = fs.readFileSync(path.join(ROOT, 'public/css/screens/responsive.css'), 'utf8');
  assert.ok(responsiveCss.includes('min-height: 40px'), 'mobile stop-view buttons must have touch-friendly min-height');

  const mapPopupsCss = fs.readFileSync(path.join(ROOT, 'public/css/components/map-popups.css'), 'utf8');
  assert.ok(mapPopupsCss.includes('.leaflet-container .leaflet-control-container'), 'map CSS must size Leaflet control container');
  assert.ok(mapPopupsCss.includes('display: flow-root'), 'map CSS must give .leaflet-top/.leaflet-bottom non-zero BFC height');
  console.log('  ✓ Stop-list controls, mobile touch targets, and Leaflet control wrapper CSS verified');
}

function testStopsViewKeyboardNavigationAndRovingTabindex() {
  const schematicBtn = makeElement('btn-stops-mode-schematic', 'button');
  schematicBtn.setAttribute('data-mode', 'schematic');
  schematicBtn.closest = (sel) => (sel === '.btn-stops-view-mode' ? schematicBtn : null);

  const listBtn = makeElement('btn-stops-mode-list', 'button');
  listBtn.setAttribute('data-mode', 'list');
  listBtn.closest = (sel) => (sel === '.btn-stops-view-mode' ? listBtn : null);

  const schedBtn = makeElement('btn-stops-mode-schedule', 'button');
  schedBtn.setAttribute('data-mode', 'schedule');
  schedBtn.hidden = true;
  schedBtn.closest = (sel) => (sel === '.btn-stops-view-mode' ? schedBtn : null);

  const modePills = makeElement('stops-view-mode-pills', 'div');
  modePills.querySelectorAll = (sel) => (sel === '.btn-stops-view-mode' ? [schematicBtn, listBtn, schedBtn] : []);

  const listScroll = makeElement('stops-list-scroll', 'div');
  const schematicScroll = makeElement('stops-schematic-scroll', 'div');
  const schedScroll = makeElement('stops-schedule-scroll', 'div');
  const searchWrapper = makeElement('stops-search-wrapper', 'div');
  const searchInput = makeElement('stop-search-input', 'input');

  const elements = new Map([
    ['stops-view-mode-pills', modePills],
    ['btn-stops-mode-schematic', schematicBtn],
    ['btn-stops-mode-list', listBtn],
    ['btn-stops-mode-schedule', schedBtn],
    ['stops-list-scroll', listScroll],
    ['stops-schematic-scroll', schematicScroll],
    ['stops-schedule-scroll', schedScroll],
    ['stop-search-input', searchInput]
  ]);

  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    Map,
    Set,
    WeakMap,
    Intl,
    localStorage: { getItem: () => null, setItem() {} },
    ArriboI18n: { lang: 'en', t: (k) => k },
    TransitUtils: { esc: (s) => String(s ?? ''), t: (k, v, fb) => (sandbox.ArriboI18n ? sandbox.ArriboI18n.t(k, v) : (fb ?? k)) },
    addEventListener() {},
    document: {
      hidden: false,
      getElementById: (id) => elements.get(id) || null,
      querySelector: (sel) => (sel === '.stops-search-wrapper' ? searchWrapper : null),
      querySelectorAll: () => [],
      addEventListener() {}
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.loadMainApp(ctx);

  let scheduleLoads = 0;
  const app = Object.assign(Object.create(ctx.TransitApp.prototype), {
    stopsViewMode: 'schematic',
    activeLineId: 'L1',
    activeLineData: null,
    setupPageVisibility() {},
    renderSchematicThermometer() {},
    renderStopsBrowser() {},
    loadLineSchedule() { scheduleLoads++; }
  });

  app.setupEventListeners();
  app.setStopsViewMode('schematic');

  assert.equal(schematicBtn.getAttribute('tabindex'), '0');
  assert.equal(schematicBtn.getAttribute('aria-selected'), 'true');
  assert.equal(listBtn.getAttribute('tabindex'), '-1');
  assert.equal(listBtn.getAttribute('aria-selected'), 'false');
  assert.equal(schedBtn.getAttribute('tabindex'), '-1');
  assert.equal(schedBtn.getAttribute('aria-selected'), 'false');

  const pressKey = (targetBtn, key) => {
    schematicBtn.focused = false;
    listBtn.focused = false;
    schedBtn.focused = false;
    let prevented = false;
    modePills.dispatchEvent('keydown', {
      key,
      target: targetBtn,
      preventDefault() { prevented = true; }
    });
    return prevented;
  };

  // With schedule tab hidden, ArrowRight moves schematic -> list and wraps back to schematic
  assert.equal(pressKey(schematicBtn, 'ArrowRight'), true, 'ArrowRight must preventDefault');
  assert.equal(app.stopsViewMode, 'list');
  assert.equal(listBtn.focused, true);
  assert.equal(listBtn.getAttribute('tabindex'), '0');
  assert.equal(listBtn.getAttribute('aria-selected'), 'true');
  assert.equal(schematicBtn.getAttribute('tabindex'), '-1');
  assert.equal(schematicBtn.getAttribute('aria-selected'), 'false');

  assert.equal(pressKey(listBtn, 'ArrowRight'), true, 'ArrowRight wrap must skip hidden schedule tab');
  assert.equal(app.stopsViewMode, 'schematic');
  assert.equal(schematicBtn.focused, true);
  assert.equal(schedBtn.focused, false, 'hidden schedule tab must not receive focus');
  assert.equal(schematicBtn.getAttribute('tabindex'), '0');
  assert.equal(listBtn.getAttribute('tabindex'), '-1');

  // ArrowLeft wraps backward from schematic -> list (skipping hidden schedule tab)
  assert.equal(pressKey(schematicBtn, 'ArrowLeft'), true);
  assert.equal(app.stopsViewMode, 'list');
  assert.equal(listBtn.focused, true);
  assert.equal(schedBtn.focused, false);

  // Home moves to first visible tab (schematic), End moves to last visible tab (list)
  assert.equal(pressKey(listBtn, 'Home'), true);
  assert.equal(app.stopsViewMode, 'schematic');
  assert.equal(schematicBtn.focused, true);
  assert.equal(schematicBtn.getAttribute('tabindex'), '0');
  assert.equal(listBtn.getAttribute('tabindex'), '-1');

  assert.equal(pressKey(schematicBtn, 'End'), true);
  assert.equal(app.stopsViewMode, 'list');
  assert.equal(listBtn.focused, true);
  assert.equal(schedBtn.focused, false);
  assert.equal(listBtn.getAttribute('tabindex'), '0');
  assert.equal(schematicBtn.getAttribute('tabindex'), '-1');

  // When schedule tab becomes visible, keyboard navigation includes all 3 tabs
  schedBtn.hidden = false;
  assert.equal(pressKey(listBtn, 'ArrowRight'), true);
  assert.equal(app.stopsViewMode, 'schedule');
  assert.equal(schedBtn.focused, true);
  assert.equal(schedBtn.getAttribute('tabindex'), '0');
  assert.equal(schedBtn.getAttribute('aria-selected'), 'true');
  assert.equal(listBtn.getAttribute('tabindex'), '-1');
  assert.equal(listBtn.getAttribute('aria-selected'), 'false');
  assert.equal(scheduleLoads, 1, 'activating schedule tab must load schedule');

  assert.equal(pressKey(schedBtn, 'ArrowRight'), true);
  assert.equal(app.stopsViewMode, 'schematic');
  assert.equal(schematicBtn.focused, true);

  assert.equal(pressKey(schematicBtn, 'ArrowLeft'), true);
  assert.equal(app.stopsViewMode, 'schedule');
  assert.equal(schedBtn.focused, true);

  assert.equal(pressKey(schedBtn, 'Home'), true);
  assert.equal(app.stopsViewMode, 'schematic');
  assert.equal(schematicBtn.focused, true);

  assert.equal(pressKey(schematicBtn, 'End'), true);
  assert.equal(app.stopsViewMode, 'schedule');
  assert.equal(schedBtn.focused, true);
  assert.equal(schedBtn.getAttribute('tabindex'), '0');
  assert.equal(schematicBtn.getAttribute('tabindex'), '-1');

  console.log('  ✓ Stop-view real modules (network-controls + stops-browser): ArrowLeft/ArrowRight/Home/End, hidden-tab skipping, and roving tabindex verified');
}

(async () => {
  console.log('Running UI browser-review fixes regression tests...');
  await testObservatoriMonthlyLifecycleAndErrors();
  testZeroInlineScriptsOrHandlers();
  testStopListViewControlsAndCss();
  testStopsViewKeyboardNavigationAndRovingTabindex();
  console.log('All UI browser-review fixes regression tests passed.');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
