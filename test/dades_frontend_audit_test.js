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
const fl = require('./helpers/frontendLoader.cjs');

const read = f => fl.read(f).replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const obsSrc = fl.readConcat([...fl.OBSERVATORI_CORE_FILES, fl.OBSERVATORI_BOOT_FILE]).replace(/\r\n/g, '\n');
const dadesHtml = read('public/dades.html');
const css = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/dades.css');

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
    const retryTimerId = appR._incidentRetryTimer;
    assert.ok(retryTimerId > 0, 'retry timer handle is stored');
    await appR.openDelayIncidentsView('L4', 24, 'top', 0, true);
    assert.ok(cleared.includes(retryTimerId), 'previous retry timer is cleared when starting a new load');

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
    const docListeners = new Map();
    const triggerBtn = makeEl({ isConnected: true, tagName: 'BUTTON', id: 'trigger-btn' });
    const closeBtn = makeEl({ tagName: 'BUTTON', id: 'stop-drilldown-close-btn' });
    const lastRow = makeEl({ tagName: 'BUTTON', id: 'last-row-btn' });
    const modalContent = makeEl({
      tagName: 'DIV',
      id: 'stop-drilldown-modal-content',
      querySelectorAll: () => [closeBtn, lastRow],
      querySelector: sel => (sel === '#stop-drilldown-close-btn' ? closeBtn : null),
      contains: el => el === closeBtn || el === lastRow
    });
    const backdrop = makeEl({
      tagName: 'DIV',
      id: 'stop-drilldown-modal-backdrop',
      querySelectorAll: () => [closeBtn, lastRow],
      querySelector: sel => (sel === '#stop-drilldown-close-btn' ? closeBtn : null),
      contains: el => el === backdrop || el === modalContent || el === closeBtn || el === lastRow
    });
    let activeEl = triggerBtn;
    const trackFocus = (el) => {
      const orig = el.focus.bind(el);
      el.focus = () => { orig(); activeEl = el; };
    };
    const doc = {
      get activeElement() { return activeEl; },
      set activeElement(v) { activeEl = v; },
      body: { dataset: {}, style: {}, children: [backdrop] },
      addEventListener(type, fn) {
        if (!docListeners.has(type)) docListeners.set(type, new Set());
        docListeners.get(type).add(fn);
      },
      removeEventListener(type, fn) { docListeners.get(type)?.delete(fn); },
      dispatchKey(ev) {
        for (const fn of [...(docListeners.get('keydown') || [])]) fn(ev);
      },
      getElementById: id => ({
        'stop-drilldown-modal-backdrop': backdrop,
        'stop-drilldown-modal-content': modalContent,
        'stop-drilldown-close-btn': closeBtn
      }[id] || null),
      querySelector: sel => (sel === '.stop-drilldown-modal' ? modalContent : null),
      querySelectorAll: () => []
    };
    trackFocus(triggerBtn);
    trackFocus(closeBtn);
    trackFocus(lastRow);

    const win = { addEventListener() {}, location: { search: '' }, document: doc, requestAnimationFrame: fn => fn() };
    const { ObservatoriApp, sandbox } = loadObservatori({ window: win, document: doc });
    const mfm = sandbox.window.TransitUtils.ModalFocusManager;
    const app = Object.create(ObservatoriApp.prototype);
    app._heatmapStops = [{
      stopName: 'Pl. Tereses', lineCode: 'L1', agencyId: 'mataro', arrivalCount: 10, avgDelay: 4, maxDelay: 8,
      hourly: Array.from({ length: 24 }, (_, h) => ({ hour: String(h).padStart(2, '0'), sampleCount: 5, avgDelay: 4, maxDelay: 8, severeLatePct: 10 }))
    }];
    app._heatmapVisibleHours = [8, 9];
    app.availableLines = [];

    app.openStopHourlyDrilldown(0, 8);
    assert.equal(mfm.isOpen(backdrop), true, 'ModalFocusManager opens drilldown modal');
    assert.equal(closeBtn.focused, 1, 'focus moves to #stop-drilldown-close-btn on open');

    // Tab on last element wraps to first (closeBtn)
    doc.activeElement = lastRow;
    let prevented = false;
    doc.dispatchKey({ key: 'Tab', shiftKey: false, preventDefault() { prevented = true; } });
    assert.equal(prevented, true);
    assert.equal(closeBtn.focused, 2, 'Tab on last focusable wraps to first');

    // Shift+Tab on first element wraps to last
    doc.activeElement = closeBtn;
    prevented = false;
    doc.dispatchKey({ key: 'Tab', shiftKey: true, preventDefault() { prevented = true; } });
    assert.equal(prevented, true);
    assert.equal(lastRow.focused, 1, 'Shift+Tab on first focusable wraps to last');

    // Closing modal restores focus to trigger
    app.closeStopHourlyDrilldown();
    assert.equal(triggerBtn.focused, 1, 'closing modal restores focus to trigger element');
    assert.equal(mfm.isOpen(backdrop), false, 'ModalFocusManager closes drilldown modal');

    // Missing stop index returns early without opening modal
    const missingTrigger = makeEl({ isConnected: true, tagName: 'BUTTON', id: 'missing-trigger' });
    trackFocus(missingTrigger);
    doc.activeElement = missingTrigger;
    app.openStopHourlyDrilldown(99, 8);
    assert.equal(app._activeModal, null, 'missing stop leaves _activeModal null');
    assert.equal(mfm.isOpen(backdrop), false, 'missing stop does not open ModalFocusManager');

    // Switching from hour summary modal to stop drilldown modal preserves original trigger
    const hourTriggerBtn = makeEl({ isConnected: true, tagName: 'BUTTON', id: 'hour-trigger' });
    const innerStopBtn = makeEl({ isConnected: true, tagName: 'BUTTON', id: 'inner-stop' });
    trackFocus(hourTriggerBtn);
    trackFocus(innerStopBtn);
    doc.activeElement = hourTriggerBtn;
    app.openHourSummaryDrilldown(8);
    assert.equal(mfm.isOpen(backdrop), true, 'hour summary opens ModalFocusManager');
    assert.equal(app._activeModal.type, 'hour');

    doc.activeElement = innerStopBtn;
    app.openStopHourlyDrilldown(0, 8);
    assert.equal(app._activeModal.type, 'stop');

    app.closeStopHourlyDrilldown();
    assert.equal(hourTriggerBtn.focused, 1, 'closing after modal switch restores focus to original trigger');
    assert.equal(innerStopBtn.focused, 0, 'inner modal button does not receive restored focus');
    ok('#14: modal saves/restores focus, preserves trigger across modal switches, and traps Tab / Shift+Tab');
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
      'dades-tab-status'
    ]) {
      assert.ok(new RegExp(`id="${id}"[^>]*aria-live="polite"`).test(dadesHtml), `#${id} has aria-live="polite"`);
    }
    for (const id of [
      'journalism-termometre-container',
      'journalism-incidents-container',
      'journalism-monthly-container',
      'journalism-content-container',
      'gps-gaps-section'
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

    // Moventis poller TransitRequest + lazy Leaflet loading
    assert.ok(obsSrc.includes('this._moventisReq = new window.TransitRequest()'), 'Moventis poller uses TransitRequest');
    assert.ok(obsSrc.includes('this._moventisReq?.cancel()'), 'Moventis poller cancels on scope change / teardown');
    const fetchCacheSrc = fl.read('public/js/shared/fetchCache.js');
    assert.ok(!dadesHtml.includes('unpkg.com/leaflet'), 'dades.html does not eagerly load Leaflet');
    assert.ok(
      fetchCacheSrc.includes('function ensureLeafletLoaded()') && fetchCacheSrc.includes('sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo='),
      'Leaflet is lazy-loaded with SRI in public/js/shared/fetchCache.js'
    );
    assert.ok(
      obsSrc.includes('window.TransitUtils?.ensureLeafletLoaded?.()') && !obsSrc.includes('_leafletPromise'),
      'public/js/screens/observatori/ delegates Leaflet lazy loading to window.TransitUtils.ensureLeafletLoaded() without _leafletPromise duplicate'
    );
    ok('#18: sanitizeColor, hotspot passes seq guard, Moventis AbortController, and lazy Leaflet work');
  }

  // ── #19: Shared incident table & drill-down helpers across top/investigation tabs ──
  {
    const container = makeEl();
    const { ObservatoriApp } = loadObservatori({
      document: {
        activeElement: null,
        body: { dataset: {}, style: {} },
        getElementById: id => (id === 'journalism-incidents-container' ? container : null),
        querySelector: () => null,
        querySelectorAll: () => []
      }
    });
    const app = Object.create(ObservatoriApp.prototype);
    app.availableLines = [{ agencyId: 'mataro', code: 'L1', color: '#1976d2' }];
    app.t = (key, vars = {}) => {
      const suffix = Object.keys(vars).length ? `:${JSON.stringify(vars)}` : '';
      return `${key}${suffix}`;
    };

    const sampleData = {
      summary: {
        maxDelayMins: 32,
        maxCommercialDelayMins: 18,
        minDelayThreshold: 5,
        totalRecordedIncidents: 12,
        worstStop: 'Pl. Tereses',
        worstStopCount: 4,
        worstHour: '08:00'
      },
      topIncidents: [{
        rank: 1,
        delayMins: 18,
        lineCode: 'L1',
        vehicleId: 'mataro_bus_2601',
        stopName: 'Pl. Tereses',
        stopId: '101',
        formattedDate: '12/10 08:15',
        trafficTag: 'Hora punta',
        isRealTime: true,
        timestamp: 1760256900000
      }],
      investigationIncidents: [{
        rank: 1,
        delayMins: 32,
        lineCode: 'L1',
        vehicleId: 'mataro_bus_2672',
        stopName: 'Hospital',
        stopId: '202',
        formattedDate: '12/10 08:40',
        isRealTime: true,
        timestamp: 1760258400000
      }],
      telemetryAnomalies: [
        {
          rank: 1,
          delayMins: 45,
          lineCode: 'L1',
          vehicleId: 'mataro_bus_2680',
          stopName: 'Depot',
          stopId: '303',
          formattedDate: '12/10 05:30',
          anomalyType: 'maintenance',
          diagnosticBadge: 'Manteniment',
          isRealTime: false,
          timestamp: 1760247000000
        },
        {
          rank: 2,
          delayMins: 28,
          lineCode: 'L1',
          vehicleId: 'mataro_bus_2681',
          stopName: 'Rodalies',
          stopId: '304',
          formattedDate: '12/10 09:10',
          anomalyType: 'trip_relink',
          diagnosticBadge: 'Relink',
          isRealTime: true,
          timestamp: 1760260200000
        }
      ],
      incidentTrips: [],
      edgeCases: []
    };

    const extractInvSection = html => {
      const start = html.indexOf('id="section-investigation-incidents"');
      assert.ok(start >= 0, 'renders #section-investigation-incidents');
      const tableStart = html.indexOf('<table class="observatori-table">', start);
      const tableEnd = html.indexOf('</table>', tableStart);
      assert.ok(tableStart > start && tableEnd > tableStart, 'investigation section contains table.observatori-table');
      return {
        sectionHead: html.slice(start, tableStart),
        tableHtml: html.slice(tableStart, tableEnd + '</table>'.length)
      };
    };

    const extractThHeaders = tableHtml =>
      [...tableHtml.matchAll(/<th[^>]*>([\s\S]*?)<\/th>/g)].map(m => m[1].trim());

    app.renderDelayIncidentsView(sampleData, 'all', 168, 'top');
    const topHtml = container.innerHTML;
    const topInv = extractInvSection(topHtml);
    const topInvHeaders = extractThHeaders(topInv.tableHtml);

    app.renderDelayIncidentsView(sampleData, 'all', 168, 'investigation');
    const invHtml = container.innerHTML;
    const standaloneInv = extractInvSection(invHtml);
    const standaloneInvHeaders = extractThHeaders(standaloneInv.tableHtml);

    assert.equal(topInvHeaders.length, 8, 'investigation table in top tab has 8 columns');
    assert.deepEqual(standaloneInvHeaders, topInvHeaders, 'top and investigation tabs emit matching investigation table columns');

    for (const [label, html, inv] of [
      ['top', topHtml, topInv],
      ['investigation', invHtml, standaloneInv]
    ]) {
      assert.ok(inv.sectionHead.includes('class="chip chip-plain chip-danger"'), `${label} tab uses consistent investigation badge`);
      assert.ok(inv.sectionHead.includes('id="btn-copy-investigation-report"'), `${label} tab includes copy investigation report button`);
      assert.ok(inv.tableHtml.includes('data-investigate-vehicle="mataro_bus_2672"'), `${label} tab investigation row carries data-investigate-vehicle`);
      assert.ok(inv.tableHtml.includes('title="dades.incSigTipGps"'), `${label} tab investigation row uses dades.incSigTipGps tooltip`);
      assert.ok(html.includes('id="btn-close-incident-drilldown"'), `${label} tab includes #btn-close-incident-drilldown`);
      assert.ok(html.includes('id="incident-drilldown-title" tabindex="-1"'), `${label} tab includes focusable #incident-drilldown-title`);
    }

    // Maintenance anomaly renders dash instead of stop name and omits action buttons, while relink keeps them
    assert.ok(topHtml.includes('title="dades.incMaintNoStopTip">—</span>'), 'maintenance anomaly renders dash instead of stop name');
    assert.ok(topHtml.includes('title="dades.incMaintNaTip">—</span>'), 'maintenance anomaly renders dash instead of action buttons');
    assert.ok(!topHtml.includes('data-investigate-vehicle="mataro_bus_2680"'), 'maintenance anomaly omits investigate button');
    assert.ok(topHtml.includes('data-investigate-vehicle="mataro_bus_2681"'), 'non-maintenance anomaly keeps investigate button');

    // Empty lists render empty-state messages cleanly
    const emptyData = { summary: {}, topIncidents: [], investigationIncidents: [], telemetryAnomalies: [], incidentTrips: [], edgeCases: [] };
    app.renderDelayIncidentsView(emptyData, 'all', 48, 'top');
    assert.ok(container.innerHTML.includes('dades.incTopEmpty'), 'empty top list renders empty state');
    assert.ok(container.innerHTML.includes('dades.incInvEmpty'), 'empty investigation list in top tab renders empty state');
    assert.ok(container.innerHTML.includes('dades.incAnomEmpty'), 'empty anomalies list renders empty state');

    app.renderDelayIncidentsView(emptyData, 'all', 48, 'investigation');
    assert.ok(container.innerHTML.includes('dades.incInvEmpty'), 'empty investigation list in investigation tab renders empty state');
    assert.ok(container.innerHTML.includes('id="btn-close-incident-drilldown"'), 'empty investigation tab still renders drill-down close control');
    ok('#19: renderDelayIncidentsView shares incident row, investigation table, and drill-down helpers across top and investigation tabs');
  }

  // ── #19: Signed delay formatting, band colors, hourly negatives, null KPIs ─
  {
    const { ObservatoriApp } = loadObservatori();
    const app = Object.create(ObservatoriApp.prototype);

    // formatSignedDelay edge cases
    assert.equal(app.formatSignedDelay(-8), '-8 min');
    assert.equal(app.formatSignedDelay(-0.3), '-0.3 min');
    assert.equal(app.formatSignedDelay(0), '0 min');
    assert.equal(app.formatSignedDelay(-0), '0 min');
    assert.equal(app.formatSignedDelay(2.5), '+2.5 min');
    assert.equal(app.formatSignedDelay(null), '—');
    assert.equal(app.formatSignedDelay(undefined), '—');
    assert.equal(app.formatSignedDelay(NaN), '—');
    assert.equal(app.formatSignedDelay(-0.3, 'm'), '-0.3m');
    assert.equal(app.formatSignedDelay(2.5, 'm'), '+2.5m');
    assert.equal(app.formatSignedDelay(0, 'm'), '0m');
    assert.equal(app.formatSignedDelay(-0.01, ' min', { fixed: 1 }), '0.0 min');
    assert.equal(app.formatSignedDelay(-0.3, ' min', { dec: true }), '-0,3 min');

    // delayColor across -1..onTimeMaxMins band
    assert.equal(app.delayColor(null), 'var(--text-muted)');
    assert.equal(app.delayColor(undefined), 'var(--text-muted)');
    assert.equal(app.delayColor(-8), 'var(--punct-early)');
    assert.equal(app.delayColor(-1.1), 'var(--punct-early)');
    assert.equal(app.delayColor(-1), 'var(--accent-live)');
    assert.equal(app.delayColor(-0.3), 'var(--accent-live)');
    assert.equal(app.delayColor(0), 'var(--accent-live)');
    assert.equal(app.delayColor(2.5), 'var(--accent-live)');
    assert.equal(app.delayColor(3), 'var(--accent-live)');
    assert.equal(app.delayColor(3.1), 'var(--accent-danger)');
    assert.equal(app.delayColor(4.5, 5), 'var(--accent-live)');
    assert.equal(app.delayColor(5.1, 5), 'var(--accent-danger)');

    // renderHourlyCongestionChart with negative hourly averages and unsampled hours
    const serviceHours = [
      { hour: '06', timeWindow: '06:00-06:59', avgDelay: -2.5, latePercentage: 0, sampleCount: 40 },
      { hour: '07', timeWindow: '07:00-07:59', avgDelay: 0, latePercentage: 0, sampleCount: 20 },
      { hour: '08', timeWindow: '08:00-08:59', avgDelay: 5, latePercentage: 50, sampleCount: 100 },
      { hour: '23', timeWindow: '23:00-23:59', avgDelay: 0, latePercentage: 0, sampleCount: 0 }
    ];
    const chartHtml = app.renderHourlyCongestionChart(serviceHours, 5, 'ca-ES');
    assert.ok(chartHtml.includes('<span class="hourly-bar-val">-2,5m</span>'), 'negative hourly bar shows signed -2,5m label');
    assert.ok(chartHtml.includes('<div class="hourly-bar-fill op-fill-good" data-bar-h="50"></div>'), 'negative hourly bar scales height with Math.abs and uses op-fill-good');
    assert.ok(chartHtml.includes('<td>-2,5 min</td>'), 'accessible hourly table preserves negative delay');
    assert.ok(chartHtml.includes('<span class="hourly-bar-val">0m</span>'), 'zero delay with samples shows 0m');
    assert.ok(chartHtml.includes('<span class="hourly-bar-val">-</span>') && chartHtml.includes('op-fill-none'), 'unsampled hour uses - and op-fill-none');
    assert.ok(!chartHtml.includes('+-'), 'hourly chart never produces +- formatting');

    // kpiSummary null-metric exclusion, mostDelayed null vs 0% punctuality, and band colors
    const contentEl = makeEl({ querySelectorAll: () => [] });
    const operatorsEl = makeEl();
    const { ObservatoriApp: ObsReport } = loadObservatori({
      document: {
        activeElement: null,
        body: { dataset: { dadesScope: 'all' }, style: {}, classList: { toggle() {} } },
        getElementById: id => ({
          'journalism-content-container': contentEl,
          'journalism-operators-container': operatorsEl
        }[id] || null),
        querySelector: () => null,
        querySelectorAll: () => []
      }
    });
    const appRep = Object.create(ObsReport.prototype);
    appRep.currentHours = 24;
    appRep.filterText = '';
    appRep.lineCode = '';
    appRep.sorts = {
      mostDelayed: { key: 'avgDelay', asc: false },
      worstStops: { key: 'avgDelay', asc: false },
      agencies: { key: 'totalSamples', asc: false }
    };
    appRep.linesLimit = 15;
    appRep.rankingTierFilter = 'all';
    appRep.minVisitsOnly = false;
    appRep.hourlyOp = 'mataro';
    appRep.worstStopsLimit = 10;
    appRep.groupByLine = false;
    appRep.stopFilterMode = 'bottlenecks';
    appRep.availableLines = [];
    appRep.initObservatoriTableScrolls = () => {};
    appRep.networkReport = {
      operators: [
        {
          agencyId: 'null_op',
          agency: 'Null Metrics Op',
          shortName: 'NullOp',
          tier: 'measured',
          onTimeMaxMins: 3,
          agencyStats: { agency: 'Null Metrics Op', linesCount: 1, totalSamples: 100, totalVisits: 100, avgDelay: null, onTimePct: null },
          rankingMostDelayed: [
            { lineCode: 'N1', name: 'Null Line', agency: 'Null Metrics Op', avgDelay: 1.5, maxDelay: 3, sampleCount: 100, onTimePercentage: null }
          ],
          allStopDelays: []
        },
        {
          agencyId: 'moventis_tcc',
          agency: 'Moventis TCC',
          shortName: 'TCC',
          tier: 'measured',
          onTimeMaxMins: 3,
          agencyStats: { agency: 'Moventis TCC', linesCount: 1, totalSamples: 100, totalVisits: 100, avgDelay: -8, onTimePct: 0 },
          rankingMostDelayed: [
            { lineCode: 'T1', name: 'Early Line', agency: 'Moventis TCC', avgDelay: -8, maxDelay: -5, sampleCount: 100, onTimePercentage: 0, earlyPercentage: 100, latePercentage: 0 }
          ],
          allStopDelays: []
        },
        {
          agencyId: 'rodalies',
          agency: 'Rodalies',
          shortName: 'Rodalies',
          tier: 'measured',
          onTimeMaxMins: 5,
          agencyStats: { agency: 'Rodalies', linesCount: 1, totalSamples: 100, totalVisits: 100, avgDelay: 4, onTimePct: 90 },
          rankingMostDelayed: [
            { lineCode: 'R1', name: 'Rodalies R1', agency: 'Rodalies', avgDelay: 4, maxDelay: 8, sampleCount: 100, onTimePercentage: 90, earlyPercentage: 2, latePercentage: 8 }
          ],
          allStopDelays: []
        }
      ]
    };

    appRep.renderJournalismReport({
      summary: { totalRecordedArrivals: 100, monitoredLinesCount: 1, networkPunctualityPct: 90, networkAvgDelay: 1, networkMaxDelay: 4 },
      agencyStats: [{ agency: 'Mataró Bus', linesCount: 1, totalSamples: 100, totalVisits: 100, avgDelay: 1, onTimePct: 90 }],
      rankingMostDelayed: [
        { lineCode: 'L1', name: 'Mataró L1', agency: 'Mataró Bus', avgDelay: 1, maxDelay: 4, sampleCount: 100, onTimePercentage: 90, earlyPercentage: 5, latePercentage: 5 }
      ],
      allStopDelays: [],
      hourlyDelays: []
    });

    // Weighted averages exclude null_op (100 visits with null metrics):
    // onTimePct: (90*100 + 0*100 + 90*100) / 300 = 60% (NOT 45%)
    // avgDelay: (1*100 + -8*100 + 4*100) / 300 = -1 min (NOT -0.8 min)
    assert.ok(contentEl.innerHTML.includes('>60%</div>'), 'kpiSummary excludes null onTimePct visits from denominator');
    assert.ok(contentEl.innerHTML.includes('>-1 min</div>'), 'kpiSummary excludes null avgDelay visits from denominator');
    assert.ok(!contentEl.innerHTML.includes('+-'), 'rendered report has zero +- delay strings');
    assert.ok(!operatorsEl.innerHTML.includes('+-'), 'rendered operators table has zero +- delay strings');

    // mostDelayed: null punctuality renders — with observatori-cell-null, while genuine 0% still renders 0%
    assert.match(contentEl.innerHTML, /class="u-nowrap observatori-cell-null">\s*—/, 'mostDelayed renders null punctuality as — with observatori-cell-null');
    assert.ok(contentEl.innerHTML.includes('>0%</span>'), 'mostDelayed preserves genuine 0% punctuality');

    // Band coloring in mostDelayed and operators tables:
    // Early (-8) -> var(--punct-early), On-time (+4 with onTimeMaxMins=5, +1 with onTimeMaxMins=3) -> var(--accent-live), Null -> var(--text-muted)
    assert.match(contentEl.innerHTML, /class="observatori-cell-delay" style="color:var\(--punct-early\);">\s*-8 min/, 'mostDelayed colors early -8 min with var(--punct-early)');
    assert.match(contentEl.innerHTML, /class="observatori-cell-delay" style="color:var\(--accent-live\);">\s*\+4 min/, 'mostDelayed colors +4 min within onTimeMaxMins=5 with var(--accent-live)');
    assert.ok(operatorsEl.innerHTML.includes('class="observatori-cell-delay" style="color:var(--punct-early);">-8 min</td>'), 'operators table colors early -8 min with var(--punct-early)');
    assert.ok(operatorsEl.innerHTML.includes('class="observatori-cell-delay" style="color:var(--accent-live);">+4 min</td>'), 'operators table colors +4 min within onTimeMaxMins=5 with var(--accent-live)');
    assert.ok(operatorsEl.innerHTML.includes('class="observatori-cell-delay" style="color:var(--text-muted);">—</td>'), 'operators table colors null avgDelay with var(--text-muted)');

    // All-null agencies produce — instead of 0% / 0 min in kpiSummary
    appRep.networkReport = {
      operators: [
        {
          agencyId: 'only_null',
          agency: 'Only Null',
          shortName: 'OnlyNull',
          tier: 'measured',
          onTimeMaxMins: 3,
          agencyStats: { agency: 'Only Null', linesCount: 1, totalSamples: 50, totalVisits: 50, avgDelay: null, onTimePct: null },
          rankingMostDelayed: [],
          allStopDelays: []
        }
      ]
    };
    appRep.renderJournalismReport({
      summary: { totalRecordedArrivals: 0 },
      agencyStats: [],
      rankingMostDelayed: [],
      allStopDelays: [],
      hourlyDelays: []
    });
    assert.ok(!contentEl.innerHTML.includes('>0%</div>') && !contentEl.innerHTML.includes('>0 min</div>'), 'all-null kpiSummary renders — instead of 0% or 0 min');
    ok('#19: formatSignedDelay, delayColor, negative hourly bars, null KPI denominators, and mostDelayed null punctuality work');
  }

  // 20. Mataró hourly chart uses data-driven service-day hours (04h..03h) with 06..23 fallback
  {
    const contentEl = makeEl({ querySelectorAll: () => [] });
    const operatorsEl = makeEl();
    const { ObservatoriApp } = loadObservatori({
      document: {
        activeElement: null,
        body: { dataset: { dadesScope: 'mataro' }, style: {}, classList: { toggle() {} } },
        getElementById: id => ({
          'journalism-content-container': contentEl,
          'journalism-operators-container': operatorsEl
        }[id] || null),
        querySelector: () => null,
        querySelectorAll: () => []
      }
    });
    const app = Object.create(ObservatoriApp.prototype);
    app.currentHours = 24;
    app.filterText = '';
    app.lineCode = '';
    app.sorts = {
      mostDelayed: { key: 'avgDelay', asc: false },
      worstStops: { key: 'avgDelay', asc: false },
      agencies: { key: 'totalSamples', asc: false }
    };
    app.linesLimit = 15;
    app.rankingTierFilter = 'all';
    app.minVisitsOnly = false;
    app.hourlyOp = 'mataro';
    app.worstStopsLimit = 10;
    app.groupByLine = false;
    app.stopFilterMode = 'bottlenecks';
    app.availableLines = [];
    app.initObservatoriTableScrolls = () => {};

    const make24Hours = overrides => Array.from({ length: 24 }, (_, hr) => {
      const hStr = String(hr).padStart(2, '0');
      const nextStr = String((hr + 1) % 24).padStart(2, '0');
      return {
        hour: hStr,
        timeWindow: `${hStr}:00 - ${nextStr}:00`,
        sampleCount: 0,
        avgDelay: 0,
        latePercentage: 0,
        ...(overrides[hStr] || {})
      };
    });

    // Sampled early-morning (05h) and post-midnight (00h) buckets plus midday and interior 0-sample hours,
    // along with invalid hour entries that must be ignored cleanly.
    const hourlyWithEarlyAndLate = [
      ...make24Hours({
        '05': { sampleCount: 14, avgDelay: 6, latePercentage: 40 },
        '12': { sampleCount: 50, avgDelay: 3, latePercentage: 20 },
        '23': { sampleCount: 18, avgDelay: 1.5, latePercentage: 10 },
        '00': { sampleCount: 9, avgDelay: 4.5, latePercentage: 33 }
      }),
      { hour: null, timeWindow: 'invalid-null', sampleCount: 10, avgDelay: 9, latePercentage: 50 },
      { hour: 'bad', timeWindow: 'invalid-text', sampleCount: 10, avgDelay: 9, latePercentage: 50 },
      { hour: '24', timeWindow: 'invalid-24', sampleCount: 10, avgDelay: 9, latePercentage: 50 }
    ];

    app.renderJournalismReport({
      summary: { totalRecordedArrivals: 91, monitoredLinesCount: 1, networkPunctualityPct: 80, networkAvgDelay: 2, networkMaxDelay: 6 },
      agencyStats: [{ agency: 'Mataró Bus', linesCount: 1, totalSamples: 91, totalVisits: 91, avgDelay: 2, onTimePct: 80 }],
      rankingMostDelayed: [],
      allStopDelays: [],
      hourlyDelays: hourlyWithEarlyAndLate,
      peakHours: []
    });

    const barLabels = [...contentEl.innerHTML.matchAll(/<span class="hourly-bar-label">([^<]+)<\/span>/g)].map(m => m[1]);
    const tableWindows = [...contentEl.innerHTML.matchAll(/<th scope="row">([^<]+)<\/th>/g)].map(m => m[1]);

    const expectedOrder = [
      '05h', '06h', '07h', '08h', '09h', '10h', '11h', '12h', '13h', '14h',
      '15h', '16h', '17h', '18h', '19h', '20h', '21h', '22h', '23h', '00h'
    ];
    assert.deepEqual(barLabels, expectedOrder, 'hourly chart bars render 05h..23h..00h in service-day order, keeping interior 0-sample hours and hiding unsampled overnight hours');
    assert.equal(tableWindows[0], '05:00 - 06:00', 'accessible table starts with 05:00 - 06:00');
    assert.ok(tableWindows.indexOf('05:00 - 06:00') < tableWindows.indexOf('12:00 - 13:00'), '05:00 - 06:00 appears before midday in table');
    assert.ok(tableWindows.indexOf('23:00 - 00:00') < tableWindows.indexOf('00:00 - 01:00'), '00:00 - 01:00 appears after 23:00 - 00:00 in table');
    assert.equal(tableWindows[tableWindows.length - 1], '00:00 - 01:00', 'accessible table ends with 00:00 - 01:00');
    assert.equal(tableWindows.length, expectedOrder.length, 'table row count matches bar count');
    assert.ok(!contentEl.innerHTML.includes('invalid-null') && !contentEl.innerHTML.includes('invalid-text') && !contentEl.innerHTML.includes('invalid-24'), 'invalid hour entries are ignored');
    assert.ok(!barLabels.includes('04h') && !barLabels.includes('01h') && !barLabels.includes('02h') && !barLabels.includes('03h'), 'unsampled overnight hours stay hidden');

    // maxHDelay includes early-morning peak (6m => 100%, 3m => 50%, 4.5m => 75%)
    const barHeights = [...contentEl.innerHTML.matchAll(/data-bar-h="(\d+)"/g)].map(m => Number(m[1]));
    assert.equal(barHeights[0], 100, '05h peak delay scales to 100% bar height');
    assert.equal(barHeights[expectedOrder.indexOf('12h')], 50, '12h bar scales relative to 05h peak');
    assert.equal(barHeights[expectedOrder.indexOf('00h')], 75, '00h bar scales relative to 05h peak');

    // All-zero payload falls back to 06h..23h
    app.renderJournalismReport({
      summary: { totalRecordedArrivals: 0, monitoredLinesCount: 1, networkPunctualityPct: null, networkAvgDelay: null, networkMaxDelay: null },
      agencyStats: [],
      rankingMostDelayed: [],
      allStopDelays: [],
      hourlyDelays: make24Hours({}),
      peakHours: []
    });

    const fallbackBars = [...contentEl.innerHTML.matchAll(/<span class="hourly-bar-label">([^<]+)<\/span>/g)].map(m => m[1]);
    const fallbackExpected = Array.from({ length: 18 }, (_, i) => `${String(i + 6).padStart(2, '0')}h`);
    assert.deepEqual(fallbackBars, fallbackExpected, 'all-zero hourlyDelays falls back to 06h..23h');
    ok('#20: Mataró hourly chart renders data-driven service-day hours (05h..00h) and falls back to 06h..23h when empty');
  }

  // ── #21: Tooltip & drilldown signed delay formatting and per-operator onTimeMaxMins ──
  {
    const locales = ['ca', 'es', 'en'];

    for (const lang of locales) {
      const backdrop = makeEl({ style: { display: 'none' } });
      const modalContent = makeEl();
      const closeBtn = makeEl();
      const doc = {
        activeElement: null,
        body: { dataset: {}, style: {} },
        documentElement: { lang },
        dispatchEvent() {},
        getElementById: id => ({
          'stop-drilldown-modal-backdrop': backdrop,
          'stop-drilldown-modal-content': modalContent,
          'stop-drilldown-close-btn': closeBtn
        }[id] || null),
        querySelector: sel => (sel === '.stop-drilldown-modal' ? modalContent : null),
        querySelectorAll: () => []
      };
      const win = { addEventListener() {}, dispatchEvent() {}, location: { search: '' }, document: doc };
      const { ObservatoriApp, sandbox } = loadObservatori({ window: win, document: doc, CustomEvent });
      sandbox.localStorage = { getItem: () => lang, setItem() {} };
      fl.runFilesInContext([...fl.I18N_LOCALE_FILES(lang, ['common', 'dades']), fl.I18N_ENGINE_FILE], sandbox);
      sandbox.window.ArriboI18n.setLang(lang);

      const app = Object.create(ObservatoriApp.prototype);
      app.availableLines = [];
      app.initObservatoriTableScrolls = () => {};

      // Hourly congestion chart: early (-4.5), zero (0), late (+2.5), and empty (sampleCount 0)
      const chartHtml = app.renderHourlyCongestionChart([
        { hour: '08', timeWindow: '08:00 - 09:00', sampleCount: 12, avgDelay: -4.5, latePercentage: 0 },
        { hour: '09', timeWindow: '09:00 - 10:00', sampleCount: 10, avgDelay: 0, latePercentage: 0 },
        { hour: '10', timeWindow: '10:00 - 11:00', sampleCount: 15, avgDelay: 2.5, latePercentage: 10 },
        { hour: '11', timeWindow: '11:00 - 12:00', sampleCount: 0, avgDelay: null, latePercentage: 0 }
      ], 5, app.locale());
      assert.ok(!chartHtml.includes('+-'), `${lang}: hourly chart tooltip never renders +-`);
      assert.ok(!chartHtml.includes('+0 min'), `${lang}: hourly chart tooltip never renders +0 min`);
      assert.ok(chartHtml.includes(lang === 'en' ? '-4.5 min' : '-4,5 min'), `${lang}: negative hourly delay renders signed localized decimal`);
      assert.ok(chartHtml.includes('0 min'), `${lang}: zero hourly delay renders 0 min`);
      assert.ok(chartHtml.includes(lang === 'en' ? '+2.5 min' : '+2,5 min'), `${lang}: positive hourly delay renders signed localized decimal`);
      assert.match(chartHtml, /11:00 - 12:00[^"]*—/, `${lang}: empty hour tooltip renders em-dash`);

      // Rail hourly chart: negative (-1.2), zero (0), positive (+4.5)
      const railHtml = app.renderRailHourly({
        agency: 'Rodalies',
        shortName: 'Rodalies',
        onTimeMaxMins: 5,
        hourlyDelays: [
          { hour: '08', timeWindow: '08:00 - 09:00', visitCount: 20, avgDelay: -1.2, latePercentage: 0 },
          { hour: '09', timeWindow: '09:00 - 10:00', visitCount: 20, avgDelay: 0, latePercentage: 0 },
          { hour: '10', timeWindow: '10:00 - 11:00', visitCount: 20, avgDelay: 4.5, latePercentage: 10 }
        ]
      }, true);
      assert.ok(!railHtml.includes('+-'), `${lang}: rail hourly tooltip never renders +-`);
      assert.ok(!railHtml.includes('+0 min'), `${lang}: rail hourly tooltip never renders +0 min`);
      assert.ok(railHtml.includes('-1.2 min'), `${lang}: negative rail hour tooltip renders -1.2 min`);
      assert.ok(railHtml.includes('0 min'), `${lang}: zero rail hour tooltip renders 0 min`);
      assert.ok(railHtml.includes('+4.5 min'), `${lang}: positive rail hour tooltip renders +4.5 min`);

      // Stop drilldown modal subtitle: negative delays and null metrics
      const makeHourly = overrides => Array.from({ length: 24 }, (_, h) => ({
        hour: String(h).padStart(2, '0'),
        sampleCount: 0,
        avgDelay: null,
        maxDelay: null,
        severeLatePct: null,
        ...(overrides[h] || {})
      }));

      app._heatmapStops = [
        {
          stopName: 'Estació Early',
          lineCode: 'R1',
          agencyId: 'rodalies',
          onTimeMaxMins: 5,
          arrivalCount: 25,
          avgDelay: -1.2,
          maxDelay: -0.5,
          hourly: makeHourly({
            8: { sampleCount: 10, avgDelay: 4.5, maxDelay: 6, severeLatePct: 10 },
            9: { sampleCount: 10, avgDelay: 5.0, maxDelay: 7, severeLatePct: 15 },
            10: { sampleCount: 10, avgDelay: 5.5, maxDelay: 9, severeLatePct: 25 },
            11: { sampleCount: 10, avgDelay: -1.5, maxDelay: -0.5, severeLatePct: 0 },
            12: { sampleCount: 0, avgDelay: null, maxDelay: null, severeLatePct: null }
          })
        },
        {
          stopName: 'Estació Null',
          lineCode: 'R2',
          agencyId: 'rodalies',
          arrivalCount: 0,
          avgDelay: null,
          maxDelay: null,
          hourly: makeHourly({
            8: { sampleCount: 6, avgDelay: 4.5, maxDelay: 6, severeLatePct: 0 }
          })
        }
      ];
      app._heatmapVisibleHours = [8, 9, 10, 11, 12];

      // Rail stop with onTimeMaxMins=5: +4.5 and +5.0 are on-time (--accent-live), +5.5 is late (--accent-danger), -1.5 is early (--punct-early)
      app.openStopHourlyDrilldown(0, 8);
      assert.ok(!modalContent.innerHTML.includes('+-'), `${lang}: modal subtitle never renders +-`);
      assert.ok(modalContent.innerHTML.includes('<strong>-1.2 min</strong>'), `${lang}: negative stop avgDelay renders -1.2 min`);
      assert.ok(modalContent.innerHTML.includes('<strong>-0.5 min</strong>'), `${lang}: negative stop maxDelay renders -0.5 min`);
      assert.match(modalContent.innerHTML, /class="drilldown-kpi-val" style="color:var\(--accent-live\);">\s*\+4\.5 min/, `${lang}: rail highlight KPI uses --accent-live at +4.5 min with onTimeMaxMins=5`);
      assert.match(modalContent.innerHTML, /style="font-weight:600; color:var\(--accent-live\);">\s*\+5 min/, `${lang}: rail drilldown cell uses --accent-live at +5 min`);
      assert.match(modalContent.innerHTML, /style="font-weight:600; color:var\(--accent-danger\);">\s*\+5\.5 min/, `${lang}: rail drilldown cell uses --accent-danger at +5.5 min`);
      assert.match(modalContent.innerHTML, /style="font-weight:600; color:var\(--punct-early\);">\s*-1\.5 min/, `${lang}: rail drilldown cell uses --punct-early at -1.5 min`);
      assert.match(modalContent.innerHTML, /style="font-weight:600; color:var\(--text-muted\);">\s*—/, `${lang}: empty drilldown cell uses --text-muted`);

      // Empty selected hour highlight KPI uses --text-muted
      app.openStopHourlyDrilldown(0, 12);
      assert.match(modalContent.innerHTML, /class="drilldown-kpi-val" style="color:var\(--text-muted\);">/, `${lang}: empty selected hour KPI uses --text-muted`);

      // Null stop metrics render em-dash without + or 0 coercion; fallback onTimeMaxMins=3 marks +4.5 as danger
      app.openStopHourlyDrilldown(1, 8);
      assert.ok(!modalContent.innerHTML.includes('+0 min'), `${lang}: null maxDelay never coerces to +0 min`);
      assert.ok(!modalContent.innerHTML.includes('+ min'), `${lang}: null avgDelay never renders + min`);
      assert.equal((modalContent.innerHTML.match(/<strong>—<\/strong>/g) || []).length, 2, `${lang}: null avgDelay and maxDelay both render <strong>—</strong>`);
      assert.match(modalContent.innerHTML, /class="drilldown-kpi-val" style="color:var\(--accent-danger\);">\s*\+4\.5 min/, `${lang}: stop without onTimeMaxMins or rail scope falls back to 3 min threshold`);

      // Hour summary drilldown applies per-stop onTimeMaxMins (stop 0: 5 -> live, stop 1 without prop: falls back to railOpInScope=5 when in rail scope, else 3)
      app.openHourSummaryDrilldown(8);
      assert.match(modalContent.innerHTML, /Estació Early[\s\S]*?style="font-weight:700; color:var\(--accent-live\);">\s*\+4\.5 min/, `${lang}: hour summary uses stop.onTimeMaxMins=5 for Estació Early`);
      assert.match(modalContent.innerHTML, /Estació Null[\s\S]*?style="font-weight:700; color:var\(--accent-danger\);">\s*\+4\.5 min/, `${lang}: hour summary falls back to 3 min when stop.onTimeMaxMins and rail scope are absent`);

      doc.body.dataset.dadesScope = 'rail';
      win.location.search = '?xarxa=rodalies';
      app.networkReport = { operators: [{ agencyId: 'rodalies', onTimeMaxMins: 5 }] };
      app.openHourSummaryDrilldown(8);
      assert.match(modalContent.innerHTML, /Estació Null[\s\S]*?style="font-weight:700; color:var\(--accent-live\);">\s*\+4\.5 min/, `${lang}: hour summary falls back to railOpInScope().onTimeMaxMins=5 in rail scope`);
    }
    ok('#21: tooltips, drilldown subtitles, and highlight/cell delayColor handle negative, zero, null, and rail onTimeMaxMins=5 across ca/es/en');
  }

  // ── #22: In-place incident sub-tab switching, cached _stampOf & single-pass edge-case counts ──
  {
    const tabTop = makeEl({ dataset: { incidentTab: 'top' } });
    tabTop.setAttribute('data-incident-tab', 'top');
    tabTop.classList.add('active');
    tabTop.setAttribute('aria-selected', 'true');
    tabTop.setAttribute('tabindex', '0');

    const tabInv = makeEl({ dataset: { incidentTab: 'investigation' } });
    tabInv.setAttribute('data-incident-tab', 'investigation');
    tabInv.setAttribute('aria-selected', 'false');
    tabInv.setAttribute('tabindex', '-1');

    const tabTrips = makeEl({ dataset: { incidentTab: 'trips' } });
    tabTrips.setAttribute('data-incident-tab', 'trips');
    tabTrips.setAttribute('aria-selected', 'false');
    tabTrips.setAttribute('tabindex', '-1');

    const tabButtons = [tabTop, tabInv, tabTrips];
    let containerWrites = 0;
    let containerHtml = '<section id="edge-cases-table">preserved-edge-cases</section>';
    const container = makeEl({
      querySelectorAll: sel => (sel === '.incident-view-mode-tab' ? tabButtons : [])
    });
    Object.defineProperty(container, 'innerHTML', {
      get() { return containerHtml; },
      set(v) { containerWrites++; containerHtml = v; }
    });

    let panelPresent = true;
    let drilldownPanelPresent = true;
    const panel = makeEl();
    const drilldownPanel = makeEl({ style: { display: 'block' } });

    const docListeners = new Map();
    const mainListeners = new Map();
    const mainContainer = {
      addEventListener(type, fn) {
        if (!mainListeners.has(type)) mainListeners.set(type, []);
        mainListeners.get(type).push(fn);
      }
    };

    const intlCalls = [];
    const RealDTF = Intl.DateTimeFormat;
    const SpyIntl = {
      ...Intl,
      DateTimeFormat: function SpyDateTimeFormat(locale, options) {
        intlCalls.push({ locale, options });
        return new RealDTF(locale, options);
      }
    };

    let activeLang = 'ca';
    const { ObservatoriApp } = loadObservatori({
      Intl: SpyIntl,
      window: {
        addEventListener() {},
        location: { search: '' },
        ArriboI18n: {
          get lang() { return activeLang; },
          t: (key, vars) => (vars ? `${key}:${JSON.stringify(vars)}` : key)
        }
      },
      document: {
        activeElement: null,
        hidden: false,
        body: { dataset: {}, style: {}, classList: { toggle() {} } },
        addEventListener(type, fn) {
          if (!docListeners.has(type)) docListeners.set(type, []);
          docListeners.get(type).push(fn);
        },
        getElementById: id => {
          if (id === 'journalism-incidents-container') return container;
          if (id === 'incident-tab-panel') return panelPresent ? panel : null;
          if (id === 'incident-drilldown-panel') return drilldownPanelPresent ? drilldownPanel : null;
          return null;
        },
        querySelector: sel => (sel === '.observatori-page-container' ? mainContainer : null),
        querySelectorAll: sel => (sel === '.incident-view-mode-tab' ? tabButtons : [])
      }
    }, { includeBoot: true });

    const app = Object.create(ObservatoriApp.prototype);
    app.getLineColor = () => '#2563eb';
    app.chipInk = () => '#ffffff';
    app._currentIncidentLine = 'all';
    app._currentIncidentHours = 168;
    app._currentIncidentMode = 'top';
    const scrollRoots = [];
    app.initObservatoriTableScrolls = root => scrollRoots.push(root);
    app.bindEvents();

    const samplePayload = {
      summary: { maxDelayMins: 28, maxCommercialDelayMins: 14, minDelayThreshold: 5 },
      topIncidents: [{ lineCode: 'L1', stopName: 'Pl. Tereses', delayMins: 14, timestamp: Date.parse('2026-10-02T16:23:00Z'), vehicleId: '2672', isRealTime: true }],
      investigationIncidents: [{ lineCode: 'L2', stopName: 'Mataró Parc', delayMins: 28, timestamp: Date.parse('2026-10-02T16:23:00Z'), vehicleId: '2679', isRealTime: true }],
      telemetryAnomalies: [],
      incidentTrips: [{
        lineCode: 'L1', vehicleId: '2672', startTime: '18:23', durationMinutes: 12,
        incidentType: 'delay', incidentTypeLabel: 'Retard', isMovingTraffic: true, stopsCount: 2,
        maxDelayMins: 14, endReason: 'recovered', sampleCount: 4, firstStop: 'Pl. Tereses',
        stopProgression: [{ stopName: 'Pl. Tereses', delayMins: 14, isRecovered: false }]
      }],
      edgeCases: []
    };
    app.lastIncidentData = samplePayload;

    let fullRenderCalls = 0;
    const origRender = app.renderDelayIncidentsView.bind(app);
    app.renderDelayIncidentsView = (...args) => {
      fullRenderCalls++;
      return origRender(...args);
    };

    // Click investigation sub-tab via delegated click handler
    const inspectAbort = new AbortController();
    app._inspectAbort = inspectAbort;
    app._lastIncidentInspect = { data: {}, lineCode: 'L1', stopName: 'Pl. Tereses' };
    for (const fn of (mainListeners.get('click') || [])) {
      fn({ preventDefault() {}, target: { closest: sel => (sel === '[data-incident-tab]' ? tabInv : null) } });
    }
    assert.equal(fullRenderCalls, 0, 'in-place sub-tab switch does not call renderDelayIncidentsView');
    assert.equal(containerWrites, 0, 'in-place sub-tab switch preserves #journalism-incidents-container DOM');
    assert.ok(container.innerHTML.includes('id="edge-cases-table"'), 'edge-cases table remains untouched in container');
    assert.equal(inspectAbort.signal.aborted, true, 'sub-tab switch aborts in-flight inspect request');
    assert.equal(app._lastIncidentInspect, null, 'sub-tab switch clears stale _lastIncidentInspect');
    assert.equal(tabTop.classList.contains('active'), false);
    assert.equal(tabTop.getAttribute('aria-selected'), 'false');
    assert.equal(tabTop.getAttribute('tabindex'), '-1');
    assert.equal(tabInv.classList.contains('active'), true);
    assert.equal(tabInv.getAttribute('aria-selected'), 'true');
    assert.equal(tabInv.getAttribute('tabindex'), '0');
    assert.ok(panel.innerHTML.includes('section-investigation-incidents'), 'panel renders investigation markup');
    assert.equal(scrollRoots.at(-1), panel, 'initObservatoriTableScrolls is scoped to #incident-tab-panel');

    // Click data-incident-tab="trips" button from inside the forensic drilldown panel
    const drilldownTripsBtn = makeEl({ dataset: { incidentTab: 'trips' } });
    for (const fn of (mainListeners.get('click') || [])) {
      fn({ preventDefault() {}, target: { closest: sel => (sel === '[data-incident-tab]' ? drilldownTripsBtn : null) } });
    }
    drilldownPanelPresent = false;
    assert.equal(fullRenderCalls, 0, 'drilldown trips button switches in place without full rebuild');
    assert.equal(containerWrites, 0, 'container remains preserved when switching from drilldown');
    assert.equal(tabTrips.classList.contains('active'), true, 'trips tablist button becomes active');
    assert.equal(tabTrips.getAttribute('aria-selected'), 'true', 'trips tablist button sets aria-selected=true');
    assert.equal(tabTrips.getAttribute('tabindex'), '0', 'trips tablist button sets tabindex=0');
    assert.equal(tabInv.getAttribute('aria-selected'), 'false', 'previous tablist button clears aria-selected');
    assert.equal(tabInv.getAttribute('tabindex'), '-1', 'previous tablist button sets tabindex=-1');
    assert.ok(panel.innerHTML.includes('trip-card'), 'panel renders trips markup');
    assert.ok(!panel.innerHTML.includes('incident-drilldown-panel'), 'trips panel omits drilldown panel');

    // Escape keydown remains safe when #incident-drilldown-panel is absent
    assert.doesNotThrow(() => {
      for (const fn of (docListeners.get('keydown') || [])) {
        fn({ key: 'Escape' });
      }
    }, 'Escape handler is safe when #incident-drilldown-panel is absent');

    // Missing #incident-tab-panel falls back to full renderDelayIncidentsView
    panelPresent = false;
    app.switchIncidentSubTab('top');
    assert.equal(fullRenderCalls, 1, 'missing #incident-tab-panel falls back to renderDelayIncidentsView');
    assert.equal(containerWrites, 1, 'fallback writes #journalism-incidents-container');

    // Missing lastIncidentData falls back to openDelayIncidentsView
    let openViewArgs = null;
    app.lastIncidentData = null;
    app.openDelayIncidentsView = (...args) => { openViewArgs = args; };
    for (const fn of (mainListeners.get('click') || [])) {
      fn({ preventDefault() {}, target: { closest: sel => (sel === '[data-incident-tab]' ? tabInv : null) } });
    }
    assert.deepEqual(openViewArgs, ['all', 168, 'investigation'], 'missing lastIncidentData falls back to openDelayIncidentsView');

    // _stampOf caches Intl.DateTimeFormat per locale and matches toLocaleString().replace(',', '')
    const ts1 = Date.parse('2026-10-02T16:23:00Z');
    const ts2 = Date.parse('2026-10-03T07:05:00Z');
    const opts = { timeZone: 'Europe/Madrid', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' };

    assert.equal(app._stampOf(0), '', '_stampOf returns empty string for 0');
    assert.equal(app._stampOf(null), '', '_stampOf returns empty string for null');
    assert.equal(intlCalls.length, 0, 'invalid timestamps do not allocate Intl.DateTimeFormat');

    activeLang = 'ca';
    assert.equal(app._stampOf(ts1), new Date(ts1).toLocaleString('ca-ES', opts).replace(',', ''));
    assert.equal(app._stampOf(ts2), new Date(ts2).toLocaleString('ca-ES', opts).replace(',', ''));
    assert.equal(intlCalls.length, 1, 'ca-ES formatter is constructed once and reused');

    activeLang = 'es';
    assert.equal(app._stampOf(ts1), new Date(ts1).toLocaleString('es-ES', opts).replace(',', ''));
    assert.equal(app._stampOf(ts2), new Date(ts2).toLocaleString('es-ES', opts).replace(',', ''));
    assert.equal(intlCalls.length, 2, 'switching to es-ES caches a second formatter');

    activeLang = 'en';
    assert.equal(app._stampOf(ts1), new Date(ts1).toLocaleString('en-GB', opts).replace(',', ''));
    activeLang = 'ca';
    assert.equal(app._stampOf(ts1), new Date(ts1).toLocaleString('ca-ES', opts).replace(',', ''));
    assert.equal(intlCalls.length, 3, 'returning to cached ca-ES reuses existing formatter');

    // _renderEdgeCaseTable counts all 5 edge-case kinds accurately in a single pass
    const ecHtml = app._renderEdgeCaseTable({
      snapshotRetentionHours: 6,
      edgeCases: [
        { kind: 'relink', lineCode: 'L1', vehicleId: '2671', fromTs: ts1, toTs: ts2, delayBefore: 12, delayAfter: 0 },
        { kind: 'relink', lineCode: 'L2', vehicleId: '2672', fromTs: ts1, toTs: ts2, delayBefore: 15, delayAfter: 1 },
        { kind: 'deadhead_return', lineCode: 'L3', vehicleId: '2673', fromTs: ts1, toTs: ts2, delayBefore: 20, delayAfter: 2 },
        { kind: 'delay_jump', lineCode: 'L4', vehicleId: '2674', fromTs: ts1, toTs: ts2, delayBefore: 5, delayAfter: 25 },
        { kind: 'delay_jump', lineCode: 'L5', vehicleId: '2675', fromTs: ts1, toTs: ts2, delayBefore: 4, delayAfter: 20 },
        { kind: 'delay_jump', lineCode: 'L6', vehicleId: '2676', fromTs: ts1, toTs: ts2, delayBefore: 6, delayAfter: 22 },
        { kind: 'backward_leg', lineCode: 'L7', vehicleId: '2677', fromTs: ts1, toTs: ts2, delayBefore: 18, delayAfter: 18 },
        { kind: 'trip_change', lineCode: 'L8', vehicleId: '2678', fromTs: ts1, toTs: ts2, delayBefore: 10, delayAfter: 0 },
        { kind: 'trip_change', lineCode: 'L1', vehicleId: '2679', fromTs: ts1, toTs: ts2, delayBefore: 11, delayAfter: 1 },
        { kind: 'unknown_kind', lineCode: 'L1', vehicleId: '2680', fromTs: ts1, toTs: ts2, delayBefore: 8, delayAfter: 0 }
      ]
    });
    assert.match(ecHtml, /edge-kind-relink[^>]*>[^<]*<strong>2<\/strong>/, 'relink chip shows count 2');
    assert.match(ecHtml, /edge-kind-deadhead_return[^>]*>[^<]*<strong>1<\/strong>/, 'deadhead_return chip shows count 1');
    assert.match(ecHtml, /edge-kind-delay_jump[^>]*>[^<]*<strong>3<\/strong>/, 'delay_jump chip shows count 3');
    assert.match(ecHtml, /edge-kind-backward_leg[^>]*>[^<]*<strong>1<\/strong>/, 'backward_leg chip shows count 1');
    assert.match(ecHtml, /edge-kind-trip_change[^>]*>[^<]*<strong>2<\/strong>/, 'trip_change chip shows count 2');

    if (app._moventisTimer) clearInterval(app._moventisTimer);
    ok('#22: incident sub-tabs update in place, preserve edge-cases table, cache _stampOf per locale, and tally all 5 edge-case kinds');
  }

  // ── #23: Stop heatmap operator thresholds, scope-aware legends, and undefined severeLatePct KPI guard ──
  {
    const makeHourly = overrides => Array.from({ length: 24 }, (_, h) => ({
      hour: String(h).padStart(2, '0'),
      sampleCount: 0,
      avgDelay: null,
      maxDelay: null,
      severeLatePct: null,
      ...(overrides[h] || {})
    }));

    const extractCellLevel = (html, stopIdx, hour) => {
      const m = html.match(new RegExp(`<td class="stop-heat-cell heat-([a-z]+)">[^<]*<button[^>]*data-stop-idx="${stopIdx}" data-hour="${hour}"`));
      return m ? m[1] : null;
    };

    const extractLegend = html => {
      const m = html.match(/<p class="stop-heat-legend">([\s\S]*?)<\/p>/);
      return m ? m[1] : '';
    };

    const expectedLegend = {
      ca: {
        bus: ['Fins a 3 min', '&gt;3–5 min', 'Més de 5 min'],
        rail: ['Fins a 5 min', '&gt;5–15 min', 'Més de 15 min'],
        mixed: ['Puntual (segons operador)', 'Retard moderat', 'Retard greu']
      },
      es: {
        bus: ['Hasta 3 min', '&gt;3–5 min', 'Más de 5 min'],
        rail: ['Hasta 5 min', '&gt;5–15 min', 'Más de 15 min'],
        mixed: ['Puntual (según operador)', 'Retraso moderado', 'Retraso grave']
      },
      en: {
        bus: ['Up to 3 min', '&gt;3–5 min', 'Over 5 min'],
        rail: ['Up to 5 min', '&gt;5–15 min', 'Over 15 min'],
        mixed: ['On time (by operator)', 'Moderate delay', 'Severe delay']
      }
    };

    for (const lang of ['ca', 'es', 'en']) {
      const backdrop = makeEl({ style: { display: 'none' } });
      const modalContent = makeEl();
      const closeBtn = makeEl();
      const doc = {
        activeElement: null,
        body: { dataset: { dadesScope: 'mataro' }, style: {} },
        documentElement: { lang },
        dispatchEvent() {},
        getElementById: id => ({
          'stop-drilldown-modal-backdrop': backdrop,
          'stop-drilldown-modal-content': modalContent,
          'stop-drilldown-close-btn': closeBtn
        }[id] || null),
        querySelector: sel => (sel === '.stop-drilldown-modal' ? modalContent : null),
        querySelectorAll: () => []
      };
      const win = { addEventListener() {}, dispatchEvent() {}, location: { search: '' }, document: doc };
      const { ObservatoriApp, sandbox } = loadObservatori({ window: win, document: doc, CustomEvent });
      sandbox.localStorage = { getItem: () => lang, setItem() {} };
      fl.runFilesInContext([...fl.I18N_LOCALE_FILES(lang, ['common', 'dades']), fl.I18N_ENGINE_FILE], sandbox);
      sandbox.window.ArriboI18n.setLang(lang);

      const app = Object.create(ObservatoriApp.prototype);
      app.availableLines = [];
      app.initObservatoriTableScrolls = () => {};

      // 1. Bus scope: strict >3 and >5 bounds, plus non-finite avgDelay/onTimeMaxMins fallbacks
      const busHtml = app.renderStopHeatmap([{
        stopName: 'Pl. Tereses',
        lineCode: 'L1',
        agencyId: 'mataro',
        onTimeMaxMins: Number.NaN, // must fall back to 3
        hourly: makeHourly({
          8: { sampleCount: 10, avgDelay: 3.0, maxDelay: 4.0, severeLatePct: 0 },
          9: { sampleCount: 10, avgDelay: 3.1, maxDelay: 5.0, severeLatePct: 10 },
          10: { sampleCount: 10, avgDelay: 5.0, maxDelay: 6.0, severeLatePct: 20 },
          11: { sampleCount: 10, avgDelay: 5.1, maxDelay: 8.0, severeLatePct: 35 },
          12: { sampleCount: 4, avgDelay: Number.NaN, maxDelay: null, severeLatePct: undefined },
          13: { sampleCount: 4, avgDelay: null, maxDelay: null, severeLatePct: null }
        })
      }]);
      assert.equal(extractCellLevel(busHtml, 0, 8), 'regular', `${lang}: bus +3.0m is regular (matches delayColor)`);
      assert.equal(extractCellLevel(busHtml, 0, 9), 'moderate', `${lang}: bus +3.1m is moderate`);
      assert.equal(extractCellLevel(busHtml, 0, 10), 'moderate', `${lang}: bus +5.0m is moderate`);
      assert.equal(extractCellLevel(busHtml, 0, 11), 'late', `${lang}: bus +5.1m is late`);
      assert.equal(extractCellLevel(busHtml, 0, 12), 'empty', `${lang}: NaN avgDelay falls back to empty`);
      assert.equal(extractCellLevel(busHtml, 0, 13), 'empty', `${lang}: null avgDelay falls back to empty`);
      const busLegend = extractLegend(busHtml);
      for (const token of expectedLegend[lang].bus) {
        assert.ok(busLegend.includes(token), `${lang}: bus legend includes "${token}"`);
      }

      // 2. Rail scope (Rodalies): onTimeMaxMins=5, severeLateMins=15 -> +3.5 and +5.0 regular, +5.1 and +15.0 moderate, +15.1 late
      doc.body.dataset.dadesScope = 'rail';
      win.location.search = '?xarxa=rodalies';
      app.networkReport = { operators: [{ agencyId: 'rodalies', onTimeMaxMins: 5, severeLateMins: 15 }] };
      const railHtml = app.renderStopHeatmap([{
        stopName: 'Mataró',
        lineCode: 'R1',
        agencyId: 'rodalies',
        onTimeMaxMins: 5,
        hourly: makeHourly({
          8: { sampleCount: 12, avgDelay: 3.5, maxDelay: 5.0, severeLatePct: 0 },
          9: { sampleCount: 12, avgDelay: 5.0, maxDelay: 7.0, severeLatePct: 5 },
          10: { sampleCount: 12, avgDelay: 5.1, maxDelay: 10.0, severeLatePct: 10 },
          11: { sampleCount: 12, avgDelay: 15.0, maxDelay: 18.0, severeLatePct: 25 },
          12: { sampleCount: 12, avgDelay: 15.1, maxDelay: 22.0, severeLatePct: 40 }
        })
      }]);
      assert.equal(extractCellLevel(railHtml, 0, 8), 'regular', `${lang}: rail +3.5m is regular`);
      assert.equal(extractCellLevel(railHtml, 0, 9), 'regular', `${lang}: rail +5.0m is regular`);
      assert.equal(extractCellLevel(railHtml, 0, 10), 'moderate', `${lang}: rail +5.1m is moderate`);
      assert.equal(extractCellLevel(railHtml, 0, 11), 'moderate', `${lang}: rail +15.0m is moderate`);
      assert.equal(extractCellLevel(railHtml, 0, 12), 'late', `${lang}: rail +15.1m is late`);
      const railLegend = extractLegend(railHtml);
      for (const token of expectedLegend[lang].rail) {
        assert.ok(railLegend.includes(token), `${lang}: rail legend includes "${token}"`);
      }

      // 3. Combined "Tot" scope mixing bus (3/5) and rail (5/15) rows
      doc.body.dataset.dadesScope = 'all';
      win.location.search = '';
      const mixedHtml = app.renderStopHeatmap([
        {
          stopName: 'Pl. Tereses',
          lineCode: 'L1',
          agencyId: 'mataro',
          onTimeMaxMins: 3,
          hourly: makeHourly({
            8: { sampleCount: 10, avgDelay: 3.5, maxDelay: 5.0, severeLatePct: 10 },
            9: { sampleCount: 10, avgDelay: 5.5, maxDelay: 8.0, severeLatePct: 30 }
          })
        },
        {
          stopName: 'Mataró',
          lineCode: 'R1',
          agencyId: 'rodalies',
          onTimeMaxMins: 5,
          hourly: makeHourly({
            8: { sampleCount: 10, avgDelay: 3.5, maxDelay: 5.0, severeLatePct: 0 },
            9: { sampleCount: 10, avgDelay: 5.5, maxDelay: 9.0, severeLatePct: 10 }
          })
        }
      ]);
      assert.equal(extractCellLevel(mixedHtml, 0, 8), 'moderate', `${lang}: mixed scope classifies bus +3.5m as moderate`);
      assert.equal(extractCellLevel(mixedHtml, 0, 9), 'late', `${lang}: mixed scope classifies bus +5.5m as late`);
      assert.equal(extractCellLevel(mixedHtml, 1, 8), 'regular', `${lang}: mixed scope classifies rail +3.5m as regular`);
      assert.equal(extractCellLevel(mixedHtml, 1, 9), 'moderate', `${lang}: mixed scope classifies rail +5.5m as moderate`);
      const mixedLegend = extractLegend(mixedHtml);
      for (const token of expectedLegend[lang].mixed) {
        assert.ok(mixedLegend.includes(token), `${lang}: mixed legend includes "${token}"`);
      }
      assert.ok(!mixedLegend.includes('3–5 min') && !mixedLegend.includes('5–15 min'), `${lang}: mixed legend avoids single misleading numeric cutoff`);

      // 4. openStopHourlyDrilldown guards undefined and null severeLatePct
      app._heatmapStops = [{
        stopName: 'Mataró',
        lineCode: 'R1',
        agencyId: 'rodalies',
        onTimeMaxMins: 5,
        arrivalCount: 15,
        avgDelay: 3.5,
        maxDelay: 6.0,
        hourly: makeHourly({
          8: { sampleCount: 10, avgDelay: 3.5, maxDelay: 6.0, severeLatePct: undefined },
          9: { sampleCount: 10, avgDelay: 4.0, maxDelay: 7.0, severeLatePct: null },
          10: { sampleCount: 10, avgDelay: 4.0, maxDelay: 7.0, severeLatePct: 0 },
          11: { sampleCount: 10, avgDelay: 6.0, maxDelay: 12.0, severeLatePct: 18 },
          12: { sampleCount: 10, avgDelay: 16.0, maxDelay: 22.0, severeLatePct: 35 }
        })
      }];
      app._heatmapVisibleHours = [8, 9, 10, 11, 12];

      app.openStopHourlyDrilldown(0, 8);
      assert.ok(!modalContent.innerHTML.includes('undefined%'), `${lang}: undefined severeLatePct never renders undefined%`);
      assert.match(modalContent.innerHTML, /class="drilldown-kpi-val ok">\s*—\s*<\/strong>/, `${lang}: undefined severeLatePct renders em-dash with ok class`);

      app.openStopHourlyDrilldown(0, 9);
      assert.match(modalContent.innerHTML, /class="drilldown-kpi-val ok">\s*—\s*<\/strong>/, `${lang}: null severeLatePct renders em-dash with ok class`);

      app.openStopHourlyDrilldown(0, 10);
      assert.match(modalContent.innerHTML, /class="drilldown-kpi-val ok">\s*0%\s*<\/strong>/, `${lang}: 0 severeLatePct renders 0% with ok class`);

      app.openStopHourlyDrilldown(0, 11);
      assert.match(modalContent.innerHTML, /class="drilldown-kpi-val warning">\s*18%\s*<\/strong>/, `${lang}: 18 severeLatePct renders 18% with warning class`);

      app.openStopHourlyDrilldown(0, 12);
      assert.match(modalContent.innerHTML, /class="drilldown-kpi-val severe">\s*35%\s*<\/strong>/, `${lang}: 35 severeLatePct renders 35% with severe class`);
    }
    ok('#23: stop heatmap applies per-stop thresholds, scope-aware legends, mixed-scope classification, and guards undefined severeLatePct');
  }

  console.log('🎉 ALL DADES FRONTEND AUDIT TESTS PASSED!');
})().catch(err => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
