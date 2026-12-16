/**
 * test/dades_frontend_audit_test.js
 *
 * Unit & structural tests for the /dades frontend audit fixes (#13-#18):
 *  - #13: Incidents & Inspect race guards (seq + AbortController) + clearable retry timer
 *  - #14: Stop-hour drilldown modal focus save/restore & Tab trap
 *  - #15: ARIA tablists (aria-controls, role="tabpanel", Arrow/Home/End nav),
 *         incident drilldown panel close button/Escape/focus, aria-live & aria-busy
 *  - #16: CSV export href sync with selected timeframe (24/48/168)
 *  - #17: Print CSS scoping via body.dades-monthly-active
 *  - #18: sanitizeColor, Moventis poller AbortController, hotspot passes per-box seq guard,
 *         lazy Leaflet loading with SRI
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
const css = read('public/css/base.css') + '\n' + read('public/css/dades.css');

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

function makeEl(extra = {}) {
  const attrs = new Map();
  const classes = new Set();
  return {
    innerHTML: '',
    style: {},
    dataset: {},
    isConnected: true,
    focused: 0,
    clicked: 0,
    focus() { this.focused++; },
    click() { this.clicked++; },
    scrollIntoView() {},
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      toggle(c, f) { if (f === undefined) { if (classes.has(c)) classes.delete(c); else classes.add(c); } else if (f) classes.add(c); else classes.delete(c); },
      contains(c) { return classes.has(c); }
    },
    ...extra
  };
}

(async () => {
  console.log('🧪 Testing /dades frontend audit fixes (#13-#18)...');

  // ── #13: Incidents & Inspect race guards + clearable retry timer ──────
  {
    const container = makeEl();
    const pending = [];
    const fetchStub = (url, opts) => new Promise((resolve, reject) => {
      pending.push({ url, signal: opts?.signal, resolve, reject });
    });
    const { ObservatoriApp } = loadObservatori({
      fetch: fetchStub,
      document: {
        activeElement: null,
        body: { dataset: {}, style: {} },
        getElementById: id => (id === 'journalism-incidents-container' ? container : null),
        querySelector: () => null,
        querySelectorAll: () => []
      }
    });
    const app = Object.create(ObservatoriApp.prototype);
    app._incidentCache = new Map();
    const renders = [];
    app.renderDelayIncidentsView = (data, line, hours, mode) => renders.push({ data, line, hours, mode });
    app.renderIncidentErrorState = () => renders.push({ error: true });

    const p1 = app.openDelayIncidentsView('L1', 24, 'top');
    assert.equal(container.getAttribute('aria-busy'), 'true', 'incidents sets aria-busy=true while fetching');
    const p2 = app.openDelayIncidentsView('L2', 48, 'top');
    assert.equal(pending.length, 2);
    assert.equal(pending[0].signal.aborted, true, 'first incidents fetch is aborted by second');
    assert.equal(pending[1].signal.aborted, false, 'second incidents fetch remains active');

    // Resolve stale first request after second started: must be ignored
    pending[0].resolve({ json: async () => ({ success: true, tag: 'stale-L1' }) });
    await p1;
    assert.equal(renders.length, 0, 'stale incidents response does not render');
    assert.equal(app._incidentCache.has('L1:24'), false, 'stale incidents response does not pollute cache');

    // Resolve latest second request
    pending[1].resolve({ json: async () => ({ success: true, tag: 'fresh-L2' }) });
    await p2;
    assert.equal(renders.length, 1);
    assert.equal(renders[0].data.tag, 'fresh-L2');
    assert.equal(container.getAttribute('aria-busy'), 'false', 'incidents clears aria-busy after finish');

    // Retry timer is stored and cleared on a subsequent call
    const timers = [];
    const cleared = [];
    const { ObservatoriApp: ObsRetry } = loadObservatori({
      fetch: async () => ({ json: async () => ({ success: false }) }),
      setTimeout: (fn, ms) => { const id = timers.length + 1; timers.push({ id, fn, ms }); return id; },
      clearTimeout: (id) => { cleared.push(id); },
      document: {
        activeElement: null,
        body: { dataset: {}, style: {} },
        getElementById: id => (id === 'journalism-incidents-container' ? container : null),
        querySelector: () => null,
        querySelectorAll: () => []
      }
    });
    const appR = Object.create(ObsRetry.prototype);
    appR._incidentCache = new Map();
    appR.renderIncidentErrorState = () => {};
    await appR.openDelayIncidentsView('L3', 24, 'top', 0, true);
    assert.equal(appR._incidentRetryTimer, 1, 'retry timer handle is stored');
    await appR.openDelayIncidentsView('L4', 24, 'top', 0, true);
    assert.ok(cleared.includes(1), 'previous retry timer is cleared when starting a new load');

    // Comment explaining cache key excludes viewMode
    assert.ok(/excludes viewMode/i.test(obsSrc), 'cache key comment explains why viewMode is excluded');

    // openIncidentDrilldown race guard + AbortController
    const panel = makeEl({ style: { display: 'none' } });
    const content = makeEl();
    const summary = makeEl();
    const heading = makeEl();
    const inspectPending = [];
    const { ObservatoriApp: ObsInsp } = loadObservatori({
      fetch: (url, opts) => new Promise((resolve, reject) => {
        inspectPending.push({ url, signal: opts?.signal, resolve, reject });
      }),
      document: {
        activeElement: null,
        body: { dataset: {}, style: {} },
        getElementById: id => ({
          'incident-drilldown-panel': panel,
          'drilldown-content': content,
          'drilldown-summary': summary,
          'incident-drilldown-title': heading
        }[id] || null),
        querySelector: () => null,
        querySelectorAll: () => []
      }
    });
    const appI = Object.create(ObsInsp.prototype);
    const inspRenders = [];
    appI._renderIncidentDrilldown = (data, line, stop) => inspRenders.push({ data, line, stop });
    const ip1 = appI.openIncidentDrilldown('L1', 'Stop A', 1000, '2601');
    assert.equal(heading.focused, 1, 'opening incident drilldown focuses the panel heading');
    const ip2 = appI.openIncidentDrilldown('L2', 'Stop B', 2000, '2602');
    assert.equal(inspectPending[0].signal.aborted, true, 'first inspect fetch is aborted by second');
    inspectPending[0].resolve({ json: async () => ({ found: true, tag: 'old' }) });
    await ip1;
    assert.equal(inspRenders.length, 0, 'stale inspect response is ignored');
    assert.equal(appI._lastIncidentInspect, null, 'stale inspect does not overwrite _lastIncidentInspect');
    inspectPending[1].resolve({ json: async () => ({ found: true, tag: 'new' }) });
    await ip2;
    assert.equal(inspRenders.length, 1);
    assert.equal(inspRenders[0].data.tag, 'new');
    assert.equal(appI._lastIncidentInspect.data.tag, 'new');
    ok('#13: incidents & inspect race guards, AbortController, and clearable retry timer work');
  }

  // ── #14: Stop-hour drilldown modal focus management & Tab trap ────────
  {
    const triggerBtn = makeEl({ isConnected: true });
    const closeBtn = makeEl();
    const lastRow = makeEl();
    const backdrop = makeEl({ style: { display: 'none' } });
    const modalContent = makeEl({
      querySelectorAll: () => [closeBtn, lastRow],
      contains: el => el === closeBtn || el === lastRow
    });
    const doc = {
      activeElement: triggerBtn,
      body: { dataset: {}, style: {} },
      getElementById: id => ({
        'stop-drilldown-modal-backdrop': backdrop,
        'stop-drilldown-modal-content': modalContent,
        'stop-drilldown-close-btn': closeBtn
      }[id] || null),
      querySelector: sel => (sel === '.stop-drilldown-modal' ? modalContent : null),
      querySelectorAll: () => []
    };
    const { ObservatoriApp } = loadObservatori({ document: doc });
    const app = Object.create(ObservatoriApp.prototype);
    app._heatmapStops = [{
      stopName: 'Pl. Tereses', lineCode: 'L1', agencyId: 'mataro', arrivalCount: 10, avgDelay: 4, maxDelay: 8,
      hourly: Array.from({ length: 24 }, (_, h) => ({ hour: String(h).padStart(2, '0'), sampleCount: 5, avgDelay: 4, maxDelay: 8, severeLatePct: 10 }))
    }];
    app._heatmapVisibleHours = [8, 9];
    app.availableLines = [];

    app.openStopHourlyDrilldown(0, 8);
    assert.equal(app._modalTriggerEl, triggerBtn, 'trigger element saved before opening modal');
    assert.equal(closeBtn.focused, 1, 'focus moves to #stop-drilldown-close-btn on open');

    // Tab on last element wraps to first (closeBtn)
    doc.activeElement = lastRow;
    let prevented = false;
    app._handleModalTabTrap({ key: 'Tab', shiftKey: false, preventDefault() { prevented = true; } });
    assert.equal(prevented, true);
    assert.equal(closeBtn.focused, 2, 'Tab on last focusable wraps to first');

    // Shift+Tab on first element wraps to last
    doc.activeElement = closeBtn;
    prevented = false;
    app._handleModalTabTrap({ key: 'Tab', shiftKey: true, preventDefault() { prevented = true; } });
    assert.equal(prevented, true);
    assert.equal(lastRow.focused, 1, 'Shift+Tab on first focusable wraps to last');

    // Closing modal restores focus to trigger
    app.closeStopHourlyDrilldown();
    assert.equal(triggerBtn.focused, 1, 'closing modal restores focus to trigger element');
    assert.equal(app._modalTriggerEl, null, 'trigger reference cleared after close');
    ok('#14: modal saves/restores focus and traps Tab / Shift+Tab');
  }

  // ── #15: ARIA tablists, incident panel close & live regions ───────────
  {
    // HTML structure checks
    for (const attr of [
      'aria-controls="journalism-content-container"',
      'aria-controls="gps-gaps-section"',
      'aria-controls="journalism-termometre-container"',
      'aria-controls="journalism-incidents-container"',
      'aria-controls="journalism-monthly-container"'
    ]) {
      assert.ok(dadesHtml.includes(attr), `dades.html wires ${attr}`);
    }
    for (const id of [
      'data-health-grid',
      'journalism-termometre-container',
      'journalism-incidents-container',
      'journalism-monthly-container'
    ]) {
      assert.ok(new RegExp(`id="${id}"[^>]*aria-live="polite"`).test(dadesHtml), `#${id} has aria-live="polite"`);
    }
    for (const id of [
      'journalism-termometre-container',
      'journalism-incidents-container',
      'journalism-monthly-container',
      'journalism-content-container'
    ]) {
      assert.ok(new RegExp(`id="${id}"[^>]*role="tabpanel"`).test(dadesHtml), `#${id} has role="tabpanel"`);
    }
    assert.ok(obsSrc.includes('aria-controls="incident-tab-panel"'), 'incident sub-tabs declare aria-controls');
    assert.ok(obsSrc.includes('<div id="incident-tab-panel" role="tabpanel">'), 'incident sub-tab panel has role="tabpanel"');
    assert.ok(obsSrc.includes('id="btn-close-incident-drilldown"'), 'incident drilldown panel has a close button');
    assert.ok(obsSrc.includes('id="incident-drilldown-title" tabindex="-1"'), 'incident drilldown heading is programmatically focusable');

    // Keyboard navigation on [role="tablist"]
    const tab1 = makeEl({ offsetParent: {} });
    const tab2 = makeEl({ offsetParent: null }); // hidden tab must be skipped
    const tab3 = makeEl({ offsetParent: {} });
    const tablist = { querySelectorAll: () => [tab1, tab2, tab3] };
    for (const t of [tab1, tab2, tab3]) {
      t.closest = sel => (sel === '[role="tablist"]' ? tablist : (sel === '[role="tablist"] [role="tab"]' ? t : null));
    }
    const { ObservatoriApp } = loadObservatori();
    const app = Object.create(ObservatoriApp.prototype);

    let prev = false;
    assert.equal(app._handleTablistKeydown({ key: 'ArrowRight', target: tab1, preventDefault() { prev = true; } }), true);
    assert.equal(prev, true);
    assert.equal(tab3.focused, 1, 'ArrowRight skips hidden tab and focuses next visible tab');
    assert.equal(tab3.clicked, 1, 'ArrowRight activates next visible tab');

    app._handleTablistKeydown({ key: 'ArrowRight', target: tab3, preventDefault() {} });
    assert.equal(tab1.focused, 1, 'ArrowRight wraps from last tab to first');

    app._handleTablistKeydown({ key: 'End', target: tab1, preventDefault() {} });
    assert.equal(tab3.focused, 2, 'End jumps to last visible tab');

    app._handleTablistKeydown({ key: 'Home', target: tab3, preventDefault() {} });
    assert.equal(tab1.focused, 2, 'Home jumps to first visible tab');
    ok('#15: ARIA tablists, keyboard nav, incident panel dismissal, and live regions work');
  }

  // ── #16: CSV export href sync ─────────────────────────────────────────
  {
    const link1 = makeEl();
    link1.setAttribute('href', '/api/analytics/export/visits.csv');
    const link2 = makeEl();
    link2.setAttribute('href', '/api/analytics/export/csv');
    const { ObservatoriApp } = loadObservatori({
      document: {
        body: { dataset: {}, classList: { toggle() {} } },
        querySelectorAll: sel => (sel === '.btn-csv-export' ? [link1, link2] : [])
      }
    });
    const app = Object.create(ObservatoriApp.prototype);
    app.currentHours = 24;
    app.syncCsvExportLinks();
    assert.equal(link1.getAttribute('href'), '/api/analytics/export/visits.csv?hours=24');
    assert.equal(link2.getAttribute('href'), '/api/analytics/export/csv?hours=24');

    app.currentHours = 168;
    app.syncCsvExportLinks();
    assert.equal(link1.getAttribute('href'), '/api/analytics/export/visits.csv?hours=168');
    assert.equal(link2.getAttribute('href'), '/api/analytics/export/csv?hours=168');
    ok('#16: CSV export hrefs stay in sync with selected timeframe');
  }

  // ── #17: Print CSS scoping ────────────────────────────────────────────
  {
    const printIdx = css.indexOf('@media print {');
    assert.ok(printIdx > 0, '@media print block exists');
    const printBlock = css.slice(printIdx, css.indexOf('\n}\n', css.indexOf('.monthly-methodology-box {', printIdx)) + 3);
    assert.ok(printBlock.includes('body.dades-monthly-active #journalism-content-container'), 'non-monthly containers hidden only when body.dades-monthly-active');
    assert.ok(printBlock.includes('body.dades-monthly-active #journalism-monthly-container'), 'monthly container forced visible only when body.dades-monthly-active');
    assert.ok(!/^\s*#journalism-content-container,/m.test(printBlock), 'unscoped #journalism-content-container hiding is removed from @media print');

    const bodyClasses = new Set();
    const { ObservatoriApp } = loadObservatori({
      document: {
        body: {
          dataset: {},
          classList: { toggle(c, v) { if (v) bodyClasses.add(c); else bodyClasses.delete(c); } }
        },
        querySelectorAll: () => []
      }
    });
    const app = Object.create(ObservatoriApp.prototype);
    app.currentView = 'monthly';
    app.currentHours = 24;
    app.syncToolbarUi();
    assert.equal(bodyClasses.has('dades-monthly-active'), true, 'monthly view sets dades-monthly-active on body');
    app.currentView = 'overview';
    app.syncToolbarUi();
    assert.equal(bodyClasses.has('dades-monthly-active'), false, 'overview view removes dades-monthly-active from body');
    ok('#17: print CSS is scoped to body.dades-monthly-active');
  }

  // ── #18: Frontend hardening ───────────────────────────────────────────
  {
    const { ObservatoriApp } = loadObservatori();
    const app = Object.create(ObservatoriApp.prototype);

    assert.equal(app.sanitizeColor('#1976d2'), '#1976d2');
    assert.equal(app.sanitizeColor(' #fff '), '#fff');
    assert.equal(app.sanitizeColor('#112233aa'), '#112233aa');
    assert.equal(app.sanitizeColor('var(--brand-primary)'), 'var(--brand-primary)');
    assert.equal(app.sanitizeColor('red; background-image: url(evil)'), 'var(--brand-primary)');
    assert.equal(app.sanitizeColor('javascript:alert(1)', '#000'), '#000');
    assert.equal(app.sanitizeColor(null), 'var(--brand-primary)');

    app.availableLines = [{ agencyId: 'mataro', code: 'L1', color: '#ff0000; position:fixed' }];
    assert.equal(app.getLineColor('L1'), 'var(--brand-primary)', 'getLineColor sanitizes malicious color values');

    // Per-box sequence guard on hotspot passes fetch
    const box = makeEl();
    const detail = { querySelector: () => box };
    const passPending = [];
    const { ObservatoriApp: ObsPass } = loadObservatori({
      fetch: url => new Promise(resolve => passPending.push({ url, resolve }))
    });
    const appP = Object.create(ObsPass.prototype);
    appP.gpsGapDays = 1;
    appP.gpsGapPassCache = new Map();
    const gp1 = appP.showGpsGapPasses({ gapIds: [1], count: 1 }, detail);
    const gp2 = appP.showGpsGapPasses({ gapIds: [2], count: 1 }, detail);
    assert.equal(passPending.length, 2);
    passPending[0].resolve({ json: async () => ({ success: true, totals: { buses: 1, lost: 1, gpsPasses: 0, lossBuses: 1, cleanBuses: 0 }, buses: [{ vehicleId: 'OLD', lost: 1, gpsPasses: 0, lines: ['L1'] }] }) });
    await gp1;
    assert.equal(box.innerHTML, '', 'stale hotspot passes response does not write into box');
    passPending[1].resolve({ json: async () => ({ success: true, totals: { buses: 1, lost: 1, gpsPasses: 0, lossBuses: 1, cleanBuses: 0 }, buses: [{ vehicleId: 'NEW', lost: 1, gpsPasses: 0, lines: ['L1'] }] }) });
    await gp2;
    assert.ok(box.innerHTML.includes('NEW'), 'latest hotspot passes response writes into box');

    // Moventis poller AbortController + lazy Leaflet loading
    assert.ok(obsSrc.includes('this._moventisAbort = new AbortController()'), 'Moventis poller uses AbortController');
    assert.ok(obsSrc.includes('this._moventisAbort?.abort()'), 'Moventis poller aborts on scope change / teardown');
    assert.ok(!dadesHtml.includes('unpkg.com/leaflet'), 'dades.html does not eagerly load Leaflet');
    assert.ok(obsSrc.includes('ensureLeafletLoaded()') && obsSrc.includes('sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo='), 'Leaflet is lazy-loaded with SRI in observatori.js');
    ok('#18: sanitizeColor, hotspot passes seq guard, Moventis AbortController, and lazy Leaflet work');
  }

  console.log('🎉 ALL DADES FRONTEND AUDIT TESTS PASSED!');
})().catch(err => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
