'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeAbortError(msg = 'The operation was aborted.') {
  return new DOMException(msg, 'AbortError');
}

function createHarness() {
  const elements = new Map();
  const docListeners = new Map();
  const consoleErrors = [];
  const storageMap = new Map();
  const pendingFetches = [];

  function makeClassList(initial = []) {
    const set = new Set(initial);
    return {
      add(...cs) { cs.forEach(c => set.add(c)); },
      remove(...cs) { cs.forEach(c => set.delete(c)); },
      toggle(c, force) {
        if (force === undefined) {
          if (set.has(c)) set.delete(c);
          else set.add(c);
        } else if (force) {
          set.add(c);
        } else {
          set.delete(c);
        }
        return set.has(c);
      },
      contains(c) { return set.has(c); }
    };
  }

  function makeEl(id, extra = {}) {
    const listeners = new Map();
    const attrs = new Map();
    let _innerHTML = '';
    return {
      id,
      tagName: extra.tagName || 'DIV',
      value: '',
      children: [],
      get innerHTML() { return _innerHTML; },
      set innerHTML(v) {
        _innerHTML = String(v ?? '');
        if (_innerHTML === '') this.children = [];
      },
      textContent: '',
      hidden: false,
      disabled: false,
      style: {},
      dataset: {},
      classList: makeClassList(extra.classes || []),
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of listeners.get(ev.type) || []) fn(ev);
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      replaceChildren() { _innerHTML = ''; this.children = []; },
      appendChild(child) { this.children.push(child); return child; },
      insertAdjacentHTML(_pos, html) { _innerHTML += String(html || ''); },
      focus() {},
      contains() { return false; }
    };
  }

  // Deterministic virtual clock
  let now = 0;
  let nextTimerId = 1;
  const timers = new Map();
  const intervals = new Map();

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + (Number(delay) || 0) });
    return id;
  }

  function fakeClearTimeout(id) {
    timers.delete(id);
  }

  function fakeSetInterval(fn, period) {
    const id = nextTimerId++;
    const p = Math.max(1, Number(period) || 1);
    intervals.set(id, { fn, period: p, nextAt: now + p });
    return id;
  }

  function fakeClearInterval(id) {
    intervals.delete(id);
  }

  async function flushMicrotasks(rounds = 8) {
    for (let i = 0; i < rounds; i++) {
      await new Promise(resolve => setImmediate(resolve));
    }
  }

  async function advance(ms) {
    const target = now + ms;
    while (true) {
      let earliest = null;
      for (const [id, t] of timers) {
        if (t.at <= target && (!earliest || t.at < earliest.at)) {
          earliest = { kind: 'timeout', id, at: t.at, fn: t.fn };
        }
      }
      for (const [id, it] of intervals) {
        if (it.nextAt <= target && (!earliest || it.nextAt < earliest.at)) {
          earliest = { kind: 'interval', id, at: it.nextAt, fn: it.fn, it };
        }
      }
      if (!earliest) break;
      now = earliest.at;
      if (earliest.kind === 'timeout') {
        timers.delete(earliest.id);
      } else {
        earliest.it.nextAt += earliest.it.period;
      }
      earliest.fn();
      await flushMicrotasks();
    }
    now = target;
    await flushMicrotasks();
  }

  // Controllable deferred fetch
  let ignoreAbortInFetch = false;

  function fakeFetch(url, fetchOpts = {}) {
    const d = deferred();
    const sig = fetchOpts.signal || null;
    const record = {
      url: String(url),
      signal: sig,
      aborted: false,
      settled: false,
      resolveJson(body, { ok = true, status = 200 } = {}) {
        if (record.settled) return;
        record.settled = true;
        d.resolve({
          ok,
          status,
          json: async () => body
        });
      },
      rejectWith(err) {
        if (record.settled) return;
        record.settled = true;
        d.reject(err);
      }
    };
    pendingFetches.push(record);

    const onAbort = () => {
      record.aborted = true;
      if (!ignoreAbortInFetch && !record.settled) {
        record.settled = true;
        d.reject(makeAbortError());
      }
    };
    if (sig) {
      if (sig.aborted) {
        onAbort();
      } else {
        sig.addEventListener('abort', onAbort, { once: true });
      }
    }
    return d.promise;
  }

  let dirButtonEls = [];

  const documentObj = {
    title: '',
    hidden: false,
    documentElement: { setAttribute() {} },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    querySelector() { return null; },
    querySelectorAll(sel) {
      if (sel.includes('.btn-direction')) {
        if (sel.includes('.loading')) {
          return dirButtonEls.filter(b => b.classList.contains('loading'));
        }
        return dirButtonEls;
      }
      return [];
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    },
    createElement(tag) { return makeEl(`el-${tag}`, { tagName: tag.toUpperCase() }); }
  };

  let comboboxHooks = [];

  const sandbox = {
    console: {
      log() {},
      warn() {},
      error(...args) { consoleErrors.push(args.map(String).join(' ')); }
    },
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    setInterval: fakeSetInterval,
    clearInterval: fakeClearInterval,
    AbortController,
    DOMException,
    URLSearchParams,
    Map,
    Set,
    Date,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    RegExp,
    Promise,
    Error,
    TypeError,
    encodeURIComponent,
    fetch: fakeFetch,
    alert() {},
    localStorage: {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); }
    },
    navigator: { language: 'ca', onLine: true },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/' },
    scrollTo() {},
    requestAnimationFrame() { return 1; },
    cancelAnimationFrame() {},
    document: documentObj,
    window: null
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = () => {};
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  sandbox.TransitUtils = {
    ...sandbox.TransitUtils,
    isRailLineId: (id) => typeof id === 'string' && id.includes(':'),
    contrastInk: () => '#ffffff',
    attachCombobox: (cfg) => {
      const hook = {
        cfg,
        opened: false,
        open() { hook.opened = true; cfg.listbox.style.display = 'block'; },
        close() { hook.opened = false; cfg.listbox.style.display = 'none'; }
      };
      comboboxHooks.push(hook);
      return hook;
    }
  };
  fl.runFilesInContext([fl.REQUESTS_FILE, fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  function createApp() {
    const app = Object.create(sandbox.__TransitApp.prototype);
    app.activeLineId = '1';
    app.activeDirection = '0';
    app.availableLines = [
      { id: '1', code: 'L1', name: 'Línia 1', color: '#ff00ff', directions: [{ dirId: '0', name: 'Anada' }, { dirId: '1', name: 'Tornada' }] },
      { id: '2', code: 'L2', name: 'Línia 2', color: '#804000', directions: [{ dirId: '0', name: 'Anada' }, { dirId: '1', name: 'Tornada' }] }
    ];
    app.catalogAllLines = app.availableLines;
    app.activeLineData = null;
    app.targetStopsByLine = {};
    app.favoriteStops = [];
    app.favoriteLines = [];
    app.lineCache = new Map();
    app.stopDeparturesCache = new Map();
    app.targetEtaCache = new Map();
    app.TARGET_ETA_TTL_MS = 60000;
    app.activeRequestSeq = 0;
    app.allStops = [];
    app.activeBuses = [];
    app.selectedVehicleId = null;
    app.pollInterval = 20;
    app.sseRestRefreshSec = 30;
    app.secondsRemaining = 20;
    app.fleetStreamOk = false;
    app.isTabVisible = true;
    app.stopsViewMode = 'schematic';
    app.mapController = {
      clearAll() {},
      clearVehicleTrail() {},
      renderStops() {},
      updateBusMarkers() {},
      highlightBus() {},
      invalidateSize() {},
      fitRouteBounds() {},
      focusTargetStop() {},
      toggleTrafficHeatmap() {}
    };

    // Spy-friendly no-op renderers that record calls
    app._calls = {
      renderLineBanner: [],
      renderTargetCard: [],
      renderTelemetryCockpit: [],
      checkArrivalAlerts: [],
      renderModalDepartures: [],
      renderLineSchedule: [],
      renderPlannerResults: []
    };
    app.ensureViewModeControlsExist = () => {};
    app.pauseNetworkMap = () => {};
    app.resumeNetworkMap = () => {};
    app.startAnimationLoop = () => {};
    app.setupFleetStream = () => {};
    app.closeFleetStream = () => {};
    app.stopNetworkMapTimer = () => {};
    app.updateActiveLineFavButton = () => {};
    app.syncSchedulePlacement = () => {};
    app.isMapWidthExpanded = () => false;
    app.updateHeaderBrand = () => {};
    app.renderLineBanner = (d) => { app._calls.renderLineBanner.push(d); };
    app.renderDisruptionsBanner = () => {};
    app.renderDirectionButtons = () => {};
    app.populateSelect = () => {};
    app.renderTelemetryCockpit = (l, eta) => { app._calls.renderTelemetryCockpit.push({ l, eta }); };
    app.renderRouteTimeline = () => {};
    app.renderStopsBrowser = () => {};
    app.updateActiveBusesCount = () => {};
    app.renderMapDirectionLegend = () => {};
    app.processPendingSharedFocus = () => {};
    app.maybeAutoPickActiveDirection = () => {};
    app.renderTargetCard = (eta, line) => { app._calls.renderTargetCard.push({ eta, line }); };
    app.renderTargetCardLoading = () => {};
    app.checkArrivalAlerts = (line, stopId) => { app._calls.checkArrivalAlerts.push({ line, stopId }); };
    app.renderLandingHeader = () => {};
    app.renderLandingFavoriteLines = () => {};
    app.renderLandingLines = () => {};
    app.updateHeaderFavoritesBadge = () => {};
    app.loadModalHubConnections = () => {};
    app.checkUpstreamStatus = () => {};
    app.renderModalDepartures = (data, stopId) => { app._calls.renderModalDepartures.push({ data, stopId }); };
    app.renderLineSchedule = () => { app._calls.renderLineSchedule.push(app._scheduleData); };
    app.renderPlannerResults = (itins, o, d) => { app._calls.renderPlannerResults.push({ itins, o, d }); };
    app._openModalBackdrop = (backdrop) => { if (backdrop) backdrop.classList.add('active'); };
    app._closeModalBackdrop = (backdrop) => { if (backdrop) backdrop.classList.remove('active'); };
    app.railCatalogLine = () => null;
    app.catalogLine = (id) => app.availableLines.find(l => String(l.id) === String(id)) || null;
    app.setLineCache = (k, v) => app.lineCache.set(k, v);
    app.setTargetEtaCache = (k, v) => app.targetEtaCache.set(k, { ts: Date.now(), data: v });
    return app;
  }

  return {
    sandbox,
    elements,
    documentObj,
    pendingFetches,
    consoleErrors,
    comboboxHooks,
    createApp,
    flushMicrotasks,
    advance,
    makeEl,
    setDirButtons(btns) { dirButtonEls = btns; },
    setIgnoreAbortInFetch(v) { ignoreAbortInFetch = Boolean(v); }
  };
}

async function testTransitRequestExtensions() {
  const h = createHarness();
  const { TransitRequest } = h.sandbox;

  // 1. Backwards-compatible json(url)
  const req = new TransitRequest();
  const p1 = req.json('/api/test-ok');
  assert.equal(h.pendingFetches.length, 1);
  h.pendingFetches[0].resolveJson({ ok: true, value: 42 });
  assert.deepEqual(await p1, { ok: true, value: 42 });

  // 2. Custom timeoutMs rejects with TimeoutError
  const pTimeout = req.json('/api/slow', { timeoutMs: 250 });
  const pTimeoutCheck = assert.rejects(pTimeout, (err) => err && err.name === 'TimeoutError');
  await h.advance(250);
  await pTimeoutCheck;
  assert.equal(h.pendingFetches[1].aborted, true, 'timed-out request aborts signal');

  // 3. parseErrorBody surfaces JSON error message and status on non-2xx
  const pErrBody = req.json('/api/mataro/plan', { parseErrorBody: true });
  const pErrBodyCheck = assert.rejects(pErrBody, (err) => err.message === 'Parada desconeguda' && err.status === 400 && err.body?.error === 'Parada desconeguda');
  h.pendingFetches[2].resolveJson({ error: 'Parada desconeguda' }, { ok: false, status: 400 });
  await pErrBodyCheck;

  // 4. Default (parseErrorBody omitted) throws HTTP <status> for stopFeatures.js compatibility
  const pDefaultErr = req.json('/api/geocode?q=test');
  const pDefaultErrCheck = assert.rejects(pDefaultErr, (err) => err.message === 'HTTP 503' && err.status === 503);
  h.pendingFetches[3].resolveJson({ error: 'ignored' }, { ok: false, status: 503 });
  await pDefaultErrCheck;

  // 5. Superseded request resolves as AbortError even if fetch ignores abort signal
  h.setIgnoreAbortInFetch(true);
  const pStale = req.json('/api/first');
  const pStaleCheck = assert.rejects(pStale, (err) => err && err.name === 'AbortError');
  const pFresh = req.json('/api/second');
  assert.equal(h.pendingFetches[4].aborted, true, 'first request aborted by second');
  h.pendingFetches[4].resolveJson({ stale: true });
  h.pendingFetches[5].resolveJson({ fresh: true });
  await pStaleCheck;
  assert.deepEqual(await pFresh, { fresh: true });
  h.setIgnoreAbortInFetch(false);

  console.log('  ✓ TransitRequest supports options (timeoutMs, parseErrorBody), AbortError, and backwards-compatible json(url)');
}

async function testFlow1RefreshAllDataAndNavigation() {
  const h = createHarness();
  const app = h.createApp();

  // 1a. Rapid switchLine L1 -> L2 aborts L1, starts L2 immediately, never renders L1
  app.switchLine('1', '0');
  const line1Sched = h.pendingFetches.find(f => f.url.includes('/api/line/1/schedule'));
  const line1Details = h.pendingFetches.find(f => f.url.includes('/api/line/1?'));
  const line1Eta = h.pendingFetches.find(f => f.url.includes('/api/line/1/target-eta'));
  assert.ok(line1Sched && line1Details && line1Eta, 'L1 starts schedule, line details, and target-eta fetches');

  app.switchLine('2', '0');
  assert.equal(line1Sched.aborted, true, 'L1 schedule aborted on switch to L2');
  assert.equal(line1Details.aborted, true, 'L1 line details aborted on switch to L2');
  assert.equal(line1Eta.aborted, true, 'L1 target-eta aborted on switch to L2');

  const line2Details = h.pendingFetches.find(f => f.url.includes('/api/line/2?'));
  const line2Eta = h.pendingFetches.find(f => f.url.includes('/api/line/2/target-eta'));
  assert.ok(line2Details && line2Eta, 'L2 starts immediately without being dropped by _isRefreshingData');

  line2Details.resolveJson({ success: true, data: { id: '2', code: 'L2', stops: [{ id: '201', name: 'Stop 201' }], activeBuses: [] } });
  line2Eta.resolveJson({ success: true, data: { targetStop: { id: '201' }, nextBus: { minutes: 3 } } });
  await h.flushMicrotasks();

  assert.equal(app.activeLineData.id, '2', 'activeLineData reflects L2');
  assert.equal(app._calls.renderLineBanner.filter(d => d.id === '1' && d.stops).length, 0, 'L1 response never rendered');
  assert.equal(app._calls.renderTargetCard.at(-1).eta.targetStop.id, '201', 'L2 target card rendered');
  assert.equal(h.consoleErrors.length, 0, 'no AbortError console noise on line switch');

  // 1b. Rapid switchDirection keeps loading spinner until latest activeRequestSeq finishes
  const btnDir0 = h.makeEl('btn-dir-0');
  btnDir0.setAttribute('data-dir-id', '0');
  const btnDir1 = h.makeEl('btn-dir-1');
  btnDir1.setAttribute('data-dir-id', '1');
  h.setDirButtons([btnDir0, btnDir1]);

  app.switchDirection('1');
  assert.equal(btnDir1.classList.contains('loading'), true, 'dir 1 button gets loading class');
  const dir1LineFetch = h.pendingFetches.at(-2);
  app.switchDirection('0');
  assert.equal(dir1LineFetch.aborted, true, 'dir 1 fetch aborted when switching back to dir 0');
  await h.flushMicrotasks();
  assert.equal(btnDir0.classList.contains('loading'), true, 'aborted dir 1 finally does NOT clear dir 0 spinner');

  const dir0LineFetch = h.pendingFetches.at(-2);
  const dir0EtaFetch = h.pendingFetches.at(-1);
  dir0LineFetch.resolveJson({ success: true, data: { id: '2', code: 'L2', stops: [{ id: '201', name: 'Stop 201' }, { id: '202', name: 'Stop 202' }], activeBuses: [] } });
  dir0EtaFetch.resolveJson({ success: true, data: { targetStop: { id: '201' }, nextBus: { minutes: 5 } } });
  await h.flushMicrotasks();
  assert.equal(btnDir0.classList.contains('loading'), false, 'spinner clears when latest direction refresh finishes');

  // 1c. Changing target stop on same line & direction aborts old /target-eta and rejects stale ETA even if fetch ignores abort
  h.setIgnoreAbortInFetch(true);
  app.targetEtaCache.clear();
  app._calls.renderTargetCard.length = 0;
  app._calls.checkArrivalAlerts.length = 0;
  app.setTargetStop('201');
  const stop201Line = h.pendingFetches.at(-2);
  const stop201Eta = h.pendingFetches.at(-1);
  stop201Line.resolveJson({ success: true, data: { id: '2', code: 'L2', stops: [{ id: '201', name: 'Stop 201' }, { id: '202', name: 'Stop 202' }], activeBuses: [] } });
  await h.flushMicrotasks();

  app.setTargetStop('202');
  assert.equal(stop201Eta.aborted, true, 'old stop 201 target-eta aborted when switching to 202');
  const stop202Line = h.pendingFetches.at(-2);
  const stop202Eta = h.pendingFetches.at(-1);
  stop202Line.resolveJson({ success: true, data: { id: '2', code: 'L2', stops: [{ id: '201', name: 'Stop 201' }, { id: '202', name: 'Stop 202' }], activeBuses: [] } });
  stop202Eta.resolveJson({ success: true, data: { targetStop: { id: '202' }, nextBus: { minutes: 2 } } });
  await h.flushMicrotasks();

  // Late response for stop 201 arrives after stop 202 already rendered
  stop201Eta.resolveJson({ success: true, data: { targetStop: { id: '201' }, nextBus: { minutes: 99 } } });
  await h.flushMicrotasks();

  assert.equal(app._calls.renderTargetCard.length, 1, 'stale stop 201 ETA never overwrites stop 202');
  assert.equal(app._calls.renderTargetCard[0].eta.targetStop.id, '202');
  assert.equal(app._calls.checkArrivalAlerts.length, 1);
  assert.equal(app._calls.checkArrivalAlerts[0].stopId, '202');
  h.setIgnoreAbortInFetch(false);

  // 1d. Background poll tick skips duplicate work when identical refresh is in flight; user refresh & tab resume cancel and restart
  const countBefore = h.pendingFetches.length;
  app.refreshAllData(false, { background: true });
  assert.equal(h.pendingFetches.length, countBefore + 2, 'first background poll starts refresh');
  app.refreshAllData(false, { background: true });
  assert.equal(h.pendingFetches.length, countBefore + 2, 'duplicate background poll skipped while identical refresh is in flight');

  const inFlightLine = h.pendingFetches.at(-2);
  const inFlightEta = h.pendingFetches.at(-1);
  app.refreshAllData(false); // user-triggered / tab resume
  assert.equal(inFlightLine.aborted, true, 'user/resume refresh cancels in-flight background line fetch');
  assert.equal(inFlightEta.aborted, true, 'user/resume refresh cancels in-flight background eta fetch');
  assert.equal(h.pendingFetches.length, countBefore + 4, 'user/resume refresh starts immediately');

  // 1e. Leaving line view for landing cancels active line & ETA requests
  const activeLineFetch = h.pendingFetches.at(-2);
  const activeEtaFetch = h.pendingFetches.at(-1);
  app.navigateToLanding();
  assert.equal(activeLineFetch.aborted, true, 'leaving to landing aborts line details fetch');
  assert.equal(activeEtaFetch.aborted, true, 'leaving to landing aborts target ETA fetch');
  await h.flushMicrotasks();
  assert.equal(h.consoleErrors.length, 0, 'no AbortError noise across all flow 1 cancellations');

  console.log('  ✓ Flow 1 (refreshAllData): line/dir/stop switches, spinner seq guard, poll dedup, and landing cancel pass');
}

async function testFlow2InspectStop() {
  const h = createHarness();
  const app = h.createApp();
  app.allStops = [
    { id: '1016', code: '1016', name: 'Estació Rodalies' },
    { id: '10', code: '10', name: 'Plaça Tereses' }
  ];

  // 2a. Opening #10 then #1016 (substring trap: "#1016".includes("10") === true)
  h.setIgnoreAbortInFetch(true);
  app.inspectStop('10', 'Plaça Tereses');
  const fetch10 = h.pendingFetches.at(-1);

  app.inspectStop('1016', 'Estació Rodalies');
  assert.equal(fetch10.aborted, true, 'stop #10 fetch aborted when opening stop #1016');
  const fetch1016 = h.pendingFetches.at(-1);

  // Resolve #1016 first, then late #10 arrives
  fetch1016.resolveJson({ success: true, data: { departures: [{ lineId: '1', minutesAway: 2 }] } });
  await h.flushMicrotasks();
  fetch10.resolveJson({ success: true, data: { departures: [{ lineId: '8', minutesAway: 99 }] } });
  await h.flushMicrotasks();

  assert.equal(app._calls.renderModalDepartures.length, 1, 'late stop #10 never false-matches #1016');
  assert.equal(app._calls.renderModalDepartures[0].stopId, '1016');

  // 2b. Reverse order: #1016 then #10, and late error on #1016 must not overwrite #10
  app.inspectStop('1016', 'Estació Rodalies');
  const fetch1016Err = h.pendingFetches.at(-1);
  app.inspectStop('10', 'Plaça Tereses');
  const fetch10Ok = h.pendingFetches.at(-1);
  fetch10Ok.resolveJson({ success: true, data: { departures: [{ lineId: '2', minutesAway: 4 }] } });
  await h.flushMicrotasks();

  fetch1016Err.rejectWith(new Error('Network fail'));
  await h.flushMicrotasks();
  const listEl = h.documentObj.getElementById('modal-departures-list');
  assert.equal(listEl.innerHTML.includes('inspect.fetchError'), false, 'late error from #1016 never overwrites #10');
  assert.equal(h.consoleErrors.length, 0, 'aborted/superseded error does not log');

  // 2c. Closing modal cancels request and blocks late rail-error and late catch error
  h.setIgnoreAbortInFetch(false);
  app.activeLineId = 'rodalies:R1';
  app.inspectStop('1016', 'Estació Rodalies');
  const railFetch = h.pendingFetches.at(-1);
  app.closeStopModal();
  assert.equal(railFetch.aborted, true, 'closeStopModal aborts in-flight departures request');
  await h.flushMicrotasks();
  assert.equal(listEl.innerHTML.includes('rail-departures-note'), false, 'closed modal never renders rail error');

  // 2d. Real TimeoutError on active open stop still renders error UI
  app.activeLineId = '1';
  app.stopDeparturesCache.clear();
  app.inspectStop('10', 'Plaça Tereses');
  await h.advance(15000);
  assert.equal(listEl.innerHTML.includes('inspect.fetchError'), true, 'real TimeoutError still renders error UI');

  console.log('  ✓ Flow 2 (inspectStop): exact stop ID/seq guards, #10 vs #1016, modal close abort, and TimeoutError UI pass');
}

async function testFlow3LoadLineSchedule() {
  const h = createHarness();
  const app = h.createApp();
  app.activeLineId = '1';

  // 3a. Switching schedule stops aborts prior request and blocks out-of-order _scheduleData overwrite
  h.setIgnoreAbortInFetch(true);
  app.loadLineSchedule('101');
  const sched101 = h.pendingFetches.at(-1);

  app.loadLineSchedule('102');
  assert.equal(sched101.aborted, true, 'stop 101 schedule fetch aborted when switching to 102');
  const sched102 = h.pendingFetches.at(-1);

  sched102.resolveJson({ success: true, data: { stopId: '102', directions: [{ direction: '0', days: { weekday: { times: ['08:00'], count: 1 } } }] } });
  await h.flushMicrotasks();
  sched101.resolveJson({ success: true, data: { stopId: '101', directions: [{ direction: '0', days: { weekday: { times: ['07:00'], count: 1 } } }] } });
  await h.flushMicrotasks();

  assert.equal(app._scheduleData.stopId, '102', 'out-of-order stop 101 schedule never overwrites stop 102');

  // 3b. Switching line cancels pending schedule fetch
  h.setIgnoreAbortInFetch(false);
  app.loadLineSchedule('103');
  const sched103 = h.pendingFetches.at(-1);
  app.switchLine('2', '0');
  assert.equal(sched103.aborted, true, 'switchLine cancels pending schedule fetch');
  await h.flushMicrotasks();

  // 3c. Real error on active schedule stop shows schedule.unavailable
  app.loadLineSchedule('201');
  const schedErr = h.pendingFetches.at(-1);
  schedErr.rejectWith(new Error('500'));
  await h.flushMicrotasks();
  const box = h.documentObj.getElementById('line-schedule-under-map');
  assert.equal(box.innerHTML.includes('schedule.unavailable'), true, 'real schedule error renders unavailable state');

  console.log('  ✓ Flow 3 (loadLineSchedule): stop switch abort, out-of-order guard, and line-switch cancel pass');
}

async function testFlow4PlannerModal() {
  const h = createHarness();
  const app = h.createApp();
  app.setupPlannerEvents();

  const modal = h.documentObj.getElementById('planner-modal-backdrop');
  modal.classList.add('active');
  const originInput = h.documentObj.getElementById('planner-origin-input');
  const destInput = h.documentObj.getElementById('planner-dest-input');
  const submitBtn = h.documentObj.getElementById('btn-planner-submit');
  const resultsContainer = h.documentObj.getElementById('planner-results-container');
  const originDropdown = h.documentObj.getElementById('planner-origin-dropdown');

  // 4a. Rapid route resubmission aborts first request and renders only second
  originInput.value = 'Hospital';
  destInput.value = 'Estació';
  submitBtn.dispatchEvent({ type: 'click', preventDefault() {} });
  const plan1 = h.pendingFetches.at(-1);
  assert.ok(plan1.url.includes('/api/mataro/plan'));

  destInput.value = 'Parc Central';
  submitBtn.dispatchEvent({ type: 'click', preventDefault() {} });
  assert.equal(plan1.aborted, true, 'first planner route request aborted on resubmit');
  const plan2 = h.pendingFetches.at(-1);
  plan2.resolveJson({ success: true, itineraries: [{ id: 'itin-2' }], originStop: { name: 'Hospital' }, destStop: { name: 'Parc Central' } });
  await h.flushMicrotasks();

  assert.equal(app._calls.renderPlannerResults.length, 1);
  assert.equal(app._calls.renderPlannerResults[0].itins[0].id, 'itin-2');

  // 4b. Non-2xx response preserves server JSON error message
  submitBtn.dispatchEvent({ type: 'click', preventDefault() {} });
  const planErr = h.pendingFetches.at(-1);
  planErr.resolveJson({ error: 'No hi ha servei nocturn disponible' }, { ok: false, status: 422 });
  await h.flushMicrotasks();
  assert.ok(resultsContainer.innerHTML.includes('No hi ha servei nocturn disponible'), 'server JSON error message preserved');

  // 4c. Rapid typing in autocomplete aborts prior request and checks input equality
  h.setIgnoreAbortInFetch(true);
  originInput.value = 'ho';
  originInput.dispatchEvent({ type: 'input' });
  await h.advance(120);
  const ac1 = h.pendingFetches.at(-1);
  assert.ok(ac1.url.includes('/api/search/stops?q=ho'));

  originInput.value = 'hosp';
  originInput.dispatchEvent({ type: 'input' });
  assert.equal(ac1.aborted, true, 'prior autocomplete request aborted on new keystroke');
  await h.advance(120);
  const ac2 = h.pendingFetches.at(-1);
  assert.ok(ac2.url.includes('/api/search/stops?q=hosp'));

  ac2.resolveJson({ stops: [{ id: '1001', name: 'Hospital de Mataró' }] });
  await h.flushMicrotasks();
  // Stale ac1 arrives late with different stop
  ac1.resolveJson({ stops: [{ id: '9999', name: 'STALE STOP' }] });
  await h.flushMicrotasks();
  assert.ok(originDropdown.innerHTML.includes('Hospital de Mataró'), 'latest autocomplete rendered');
  assert.equal(originDropdown.innerHTML.includes('STALE STOP'), false, 'stale autocomplete ignored');

  // 4d. Input clear and item selection cancel pending autocomplete
  h.setIgnoreAbortInFetch(false);
  originInput.value = 'parc';
  originInput.dispatchEvent({ type: 'input' });
  await h.advance(120);
  const acClear = h.pendingFetches.at(-1);
  originInput.value = '';
  originInput.dispatchEvent({ type: 'input' });
  assert.equal(acClear.aborted, true, 'clearing input aborts in-flight autocomplete');

  originInput.value = 'tereses';
  originInput.dispatchEvent({ type: 'input' });
  await h.advance(120);
  const acSelect = h.pendingFetches.at(-1);
  const fakeItem = h.makeEl('opt-1');
  fakeItem.setAttribute('data-id', '1060');
  fakeItem.setAttribute('data-name', 'Plaça de les Tereses');
  h.comboboxHooks[0].cfg.onSelect(fakeItem);
  assert.equal(acSelect.aborted, true, 'selecting autocomplete item aborts in-flight request');

  // 4e. Closing planner modal aborts both route search and autocomplete
  originInput.value = 'roca';
  originInput.dispatchEvent({ type: 'input' });
  await h.advance(120);
  const acClose = h.pendingFetches.at(-1);
  originInput.value = 'Hospital';
  destInput.value = 'Estació';
  submitBtn.dispatchEvent({ type: 'click', preventDefault() {} });
  const planClose = h.pendingFetches.at(-1);
  app.closePlannerModal();
  assert.equal(acClose.aborted, true, 'closing modal aborts autocomplete');
  assert.equal(planClose.aborted, true, 'closing modal aborts route search');
  assert.equal(h.consoleErrors.length, 0, 'no AbortError noise in planner modal');

  console.log('  ✓ Flow 4 (Planner modal): route resubmit/error body, autocomplete abort/equality, clear/select/close pass');
}

async function testFlow5FavoriteArrivals() {
  const h = createHarness();
  const app = h.createApp();
  app.favoriteStops = [
    { id: '101', code: '101', name: 'Stop 101', lines: ['1'] },
    { id: '102', code: '102', name: 'Stop 102', lines: ['2'] }
  ];

  // 5a. Batched landing favorites fetch uses /api/mataro/stops/departures and overlapping refresh cancels prior batch
  app.renderLandingFavorites();
  const batchFetches1 = h.pendingFetches.filter(f => f.url.includes('/api/mataro/stops/departures?stopIds='));
  assert.equal(batchFetches1.length, 1, 'initial render issues 1 batched request for 2 stops');
  assert.equal(
    decodeURIComponent(batchFetches1[0].url.split('stopIds=')[1]),
    '101,102',
    'batched URL includes both favorite stop IDs'
  );

  // Simulate DOM replacement of fav-arrivals-101 during re-render
  const detachedEl = h.documentObj.getElementById('fav-arrivals-101');
  const liveEl = h.makeEl('fav-arrivals-101');
  h.elements.set('fav-arrivals-101', liveEl);

  app.fetchAndRenderFavArrivalsBatch(['101', '102']);
  assert.equal(batchFetches1[0].aborted, true, 'overlapping batch refresh cancels prior batch request');
  const batchSecond = h.pendingFetches.at(-1);
  batchSecond.resolveJson({
    success: true,
    data: {
      '101': { departures: [{ lineId: '1', minutesAway: 3, destination: 'Hospital', isRealTime: true }] },
      '102': { departures: [{ lineId: '2', minutesAway: 7, destination: 'Cirera', isRealTime: true }] }
    }
  });
  await h.flushMicrotasks();

  assert.equal(detachedEl.innerHTML, '', 'detached pre-await DOM element is not written');
  assert.ok(liveEl.innerHTML.includes('3 min'), 'live DOM element receives latest arrival data');

  // 5b. Mid-flight stop removal ignores removed stop when response arrives
  app.renderLandingFavorites();
  const batchMidFlight = h.pendingFetches.at(-1);
  app.favoriteStops = [{ id: '101', code: '101', name: 'Stop 101', lines: ['1'] }];
  batchMidFlight.resolveJson({
    success: true,
    data: {
      '101': { departures: [{ lineId: '1', minutesAway: 2, destination: 'Hospital', isRealTime: true }] },
      '102': { departures: [{ lineId: '2', minutesAway: 8, destination: 'Cirera', isRealTime: true }] }
    }
  });
  await h.flushMicrotasks();
  assert.equal(app._favArrivalsCache.has('102'), true, 'cache still holds prior entry until re-render');
  assert.equal(app._favArrivalsCache.get('102').departures[0].minutesAway, 7, 'removed stop 102 is not overwritten mid-flight');

  // 5c. Removing all favorite stops cancels remaining active batch requests
  app.renderLandingFavorites();
  const batchBeforeClear = h.pendingFetches.at(-1);
  app.favoriteStops = [];
  app.renderLandingFavorites();
  assert.equal(batchBeforeClear.aborted, true, 'clearing all favorites cancels active batch requests');

  // 5d. Chunking > 50 stops into ceil(K/50) requests with per-chunk failure isolation
  app.favoriteStops = Array.from({ length: 60 }, (_, i) => ({
    id: String(200 + i),
    code: String(200 + i),
    name: `Stop ${200 + i}`,
    lines: ['1']
  }));
  const beforeChunkCount = h.pendingFetches.length;
  app.renderLandingFavorites();
  const chunkReqs = h.pendingFetches.slice(beforeChunkCount);
  assert.equal(chunkReqs.length, 2, '60 favorite stops chunk into 2 batch requests (50 + 10)');
  const chunk1Ids = decodeURIComponent(chunkReqs[0].url.split('stopIds=')[1]).split(',');
  const chunk2Ids = decodeURIComponent(chunkReqs[1].url.split('stopIds=')[1]).split(',');
  assert.equal(chunk1Ids.length, 50, 'first chunk has 50 stop IDs');
  assert.equal(chunk2Ids.length, 10, 'second chunk has 10 stop IDs');

  // Chunk 1 succeeds, chunk 2 fails -> only chunk 2 stops marked error
  const chunk1Data = {};
  for (const id of chunk1Ids) {
    chunk1Data[id] = { departures: [{ lineId: '1', minutesAway: 5, destination: 'Centre', isRealTime: true }] };
  }
  chunkReqs[0].resolveJson({ success: true, data: chunk1Data });
  chunkReqs[1].rejectWith(new Error('HTTP 502'));
  await h.flushMicrotasks();

  assert.equal(app._favArrivalsCache.get('200').status, 'ok', 'successful chunk stop is marked ok');
  assert.equal(app._favArrivalsCache.get('255').status, 'error', 'failed chunk stop is marked error');
  assert.equal(h.consoleErrors.length, 0, 'no AbortError noise in favorite arrivals');

  console.log('  ✓ Flow 5 (Favorite arrivals): batched URLs, cancel, chunking (50+10), isolation, and live DOM re-query pass');
}

async function testFlow6RailPanelDepartures() {
  const h = createHarness();
  const app = h.createApp();
  const etaBigEl = h.documentObj.getElementById('eta-big-display');
  const etaClockEl = h.documentObj.getElementById('eta-clock-display');
  const containerEl = h.documentObj.getElementById('departures-list-container');
  const titleEl = h.documentObj.getElementById('departures-card-title');
  const railLineData = {
    id: 'rodalies:R1',
    code: 'R1',
    directions: [
      { dirId: '0', name: 'Cap a Maçanet' },
      { dirId: '1', name: 'Cap a Molins de Rei' }
    ],
    activeBuses: []
  };
  const staleRailPayload = {
    success: true,
    data: {
      departures: [
        { minutesAway: 9, departureTime: '12:09', destination: 'Maçanet-Massanes', isRealTime: true }
      ]
    }
  };

  // 6a. Switching from rail line to Mataró bus line aborts /departures and blocks stale DOM overwrites even if fetch ignores abort
  h.setIgnoreAbortInFetch(true);
  app.activeLineId = 'rodalies:R1';
  app.activeDirection = '0';
  app.currentTargetStop = { id: '79600', code: '79600', name: 'Mataró' };
  app.renderRailPanel(railLineData);
  const r1Fetch = h.pendingFetches.find(f => f.url.includes('/api/line/rodalies%3AR1/stop/79600/departures'));
  assert.ok(r1Fetch, 'renderRailPanel starts rail station departures fetch');

  app.switchLine('1', '0');
  assert.equal(r1Fetch.aborted, true, 'switchLine to Mataró bus aborts in-flight rail departures fetch');
  etaBigEl.textContent = '4 min';
  titleEl.textContent = 'dep.nextTitle';
  containerEl.innerHTML = '<div class="bus-row">L1 4 min</div>';

  r1Fetch.resolveJson(staleRailPayload);
  await h.flushMicrotasks();

  assert.equal(etaBigEl.textContent, '4 min', 'stale rail response must not overwrite Mataró bus ETA');
  assert.equal(titleEl.textContent, 'dep.nextTitle', 'stale rail response must not overwrite Mataró departures title');
  assert.equal(containerEl.innerHTML, '<div class="bus-row">L1 4 min</div>', 'stale rail response must not overwrite Mataró departures list');

  // 6b. Navigating to landing view aborts in-flight catalog departures and blocks stale DOM overwrites
  app.activeLineId = 'fgc:S1';
  app.activeDirection = '0';
  app.currentTargetStop = { id: 'PC', code: 'PC', name: 'Pl. Catalunya' };
  app.renderRailPanel({ ...railLineData, id: 'fgc:S1', code: 'S1' });
  const fgcFetch = h.pendingFetches.at(-1);
  assert.ok(fgcFetch.url.includes('/api/line/fgc%3AS1/stop/PC/departures'));

  app.showLandingView();
  assert.equal(fgcFetch.aborted, true, 'showLandingView aborts in-flight catalog departures fetch');
  etaBigEl.textContent = 'LANDING';
  containerEl.innerHTML = '';

  fgcFetch.resolveJson(staleRailPayload);
  await h.flushMicrotasks();
  assert.equal(etaBigEl.textContent, 'LANDING', 'stale catalog response must not mutate DOM after showLandingView');
  assert.equal(containerEl.innerHTML, '', 'stale catalog response must not inject rows after showLandingView');

  // 6c. Switching direction aborts in-flight rail departures and blocks stale DOM overwrites
  app.activeLineId = 'rodalies:R1';
  app.activeDirection = '0';
  app.currentTargetStop = { id: '79600', code: '79600', name: 'Mataró' };
  app.renderRailPanel(railLineData);
  const dir0RailFetch = h.pendingFetches.at(-1);
  assert.ok(dir0RailFetch.url.includes('direction=0'));

  app.switchDirection('1');
  assert.equal(dir0RailFetch.aborted, true, 'switchDirection aborts in-flight rail departures fetch');
  etaBigEl.textContent = 'DIR1';
  containerEl.innerHTML = 'dir1-list';

  dir0RailFetch.resolveJson(staleRailPayload);
  await h.flushMicrotasks();
  assert.equal(etaBigEl.textContent, 'DIR1', 'stale dir 0 rail response must not overwrite dir 1 ETA');
  assert.equal(containerEl.innerHTML, 'dir1-list', 'stale dir 0 rail response must not overwrite dir 1 list');

  // 6d. Switching target stop aborts in-flight rail departures and blocks stale DOM overwrites
  app.activeLineId = 'rodalies:R1';
  app.activeDirection = '0';
  app.allStops = [
    { id: '79600', code: '79600', name: 'Mataró' },
    { id: '79601', code: '79601', name: 'Cabrera de Mar' }
  ];
  app.currentTargetStop = app.allStops[0];
  app.renderRailPanel(railLineData);
  const stopAFetch = h.pendingFetches.at(-1);
  assert.ok(stopAFetch.url.includes('/stop/79600/departures'));

  app.setTargetStop('79601');
  assert.equal(stopAFetch.aborted, true, 'setTargetStop aborts in-flight rail departures fetch');
  etaBigEl.textContent = 'STOP_B';
  containerEl.innerHTML = 'stop-b-list';

  stopAFetch.resolveJson(staleRailPayload);
  await h.flushMicrotasks();
  assert.equal(etaBigEl.textContent, 'STOP_B', 'stale stop A rail response must not overwrite stop B ETA');
  assert.equal(containerEl.innerHTML, 'stop-b-list', 'stale stop A rail response must not overwrite stop B list');

  // 6e. Early return in renderRailPanel (!rail and !stopId) cancels in-flight rail departures
  app.activeLineId = 'rodalies:R1';
  app.activeDirection = '0';
  app.currentTargetStop = { id: '79600', code: '79600', name: 'Mataró' };
  app.renderRailPanel(railLineData);
  const beforeNonRailFetch = h.pendingFetches.at(-1);
  app.activeLineId = '1';
  app.renderRailPanel({ id: '1', code: 'L1', activeBuses: [] });
  assert.equal(beforeNonRailFetch.aborted, true, 'renderRailPanel early return for non-rail line aborts in-flight rail fetch');

  app.activeLineId = 'rodalies:R1';
  app.currentTargetStop = { id: '79600', code: '79600', name: 'Mataró' };
  app.renderRailPanel(railLineData);
  const beforeNoStopFetch = h.pendingFetches.at(-1);
  app.currentTargetStop = {};
  app.renderRailPanel(railLineData);
  assert.equal(beforeNoStopFetch.aborted, true, 'renderRailPanel early return for missing stopId aborts in-flight rail fetch');

  // 6f. Non-abort HTTP error and TimeoutError preserve error UI when uncached, and keep cached departures when cached
  h.setIgnoreAbortInFetch(false);
  app._lineDetailsReq?.cancel();
  app._targetEtaReq?.cancel();
  app._railStationCache = null;
  app.activeLineId = 'rodalies:R1';
  app.activeDirection = '0';
  app.currentTargetStop = { id: '79600', code: '79600', name: 'Mataró' };
  app.renderRailPanel(railLineData);
  const httpErrFetch = h.pendingFetches.at(-1);
  httpErrFetch.resolveJson({ error: 'Upstream unavailable' }, { ok: false, status: 503 });
  await h.flushMicrotasks();
  assert.equal(etaBigEl.textContent, '--', 'non-abort HTTP error renders -- when uncached');
  assert.ok(etaClockEl.innerHTML.includes('rail.departuresError'), 'non-abort HTTP error renders departuresError notice when uncached');
  assert.ok(containerEl.innerHTML.includes('rail.departuresError'), 'non-abort HTTP error renders departuresError note when uncached');

  // Real TimeoutError when uncached also renders error UI
  etaBigEl.textContent = '';
  etaClockEl.innerHTML = '';
  containerEl.innerHTML = '';
  app.renderRailPanel(railLineData);
  await h.advance(15000);
  assert.equal(etaBigEl.textContent, '--', 'real TimeoutError renders -- when uncached');
  assert.ok(containerEl.innerHTML.includes('rail.departuresError'), 'real TimeoutError renders departuresError note when uncached');

  // When cached departures exist, a non-abort error preserves cached UI instead of overwriting with error banner
  app.renderRailPanel(railLineData);
  const okFetch = h.pendingFetches.at(-1);
  okFetch.resolveJson({
    success: true,
    data: { departures: [{ minutesAway: 6, departureTime: '12:06', destination: 'Mataró', isRealTime: true }] }
  });
  await h.flushMicrotasks();
  assert.equal(etaBigEl.textContent, '6 min', 'successful rail fetch renders ETA and populates cache');

  app.renderRailPanel(railLineData);
  const errAfterCacheFetch = h.pendingFetches.at(-1);
  errAfterCacheFetch.resolveJson({ error: 'Temporary 502' }, { ok: false, status: 502 });
  await h.flushMicrotasks();
  assert.equal(etaBigEl.textContent, '6 min', 'non-abort error preserves cached departures instead of error banner');
  assert.equal(h.consoleErrors.length, 0, 'no console errors from rail departure aborts or cancellations');

  console.log('  ✓ Flow 6 (renderRailPanel): navigation aborts, abort-ignoring guards, early-return cancels, and error/cache fallback pass');
}

async function testFlow7HubConnections() {
  const h = createHarness();
  const app = h.createApp();
  // Restore real loadModalHubConnections (createApp stubs it for Flows 1-5)
  delete app.loadModalHubConnections;
  app.activeLineId = '1';
  const box = h.documentObj.getElementById('modal-hub-connections');

  // 7a. closeStopModal aborts /api/hub/connections and blocks late DOM writes even if fetch ignores abort
  h.setIgnoreAbortInFetch(true);
  const pClose = app.loadModalHubConnections({ lat: 41.5381, lon: 2.4447 }, '101');
  const hubFetch1 = h.pendingFetches.at(-1);
  assert.ok(hubFetch1.url.includes('/api/hub/connections?lat=41.538100&lon=2.444700'));

  app.closeStopModal();
  assert.equal(hubFetch1.aborted, true, 'closeStopModal aborts in-flight /api/hub/connections request');

  hubFetch1.resolveJson({
    connections: [{ lineId: 'rodalies:R1', code: 'R1', agency: 'Rodalies', stopName: 'Mataró', distanceMeters: 45 }]
  });
  await pClose;
  await h.flushMicrotasks();
  assert.equal(box.hidden, true, 'closed stop modal hub connections box stays hidden on late response');
  assert.equal(box.children.length, 0, 'closed stop modal hub connections box receives no stale DOM nodes');

  // 7b. Invalid coordinates cancel any prior in-flight hub connections request
  const pPrior = app.loadModalHubConnections({ lat: 41.5381, lon: 2.4447 }, '101');
  const hubFetch2 = h.pendingFetches.at(-1);
  await app.loadModalHubConnections({ lat: 0, lon: 0 }, '102');
  assert.equal(hubFetch2.aborted, true, 'invalid coordinates cancel prior in-flight /api/hub/connections request');
  hubFetch2.resolveJson({
    connections: [{ lineId: 'rodalies:R1', code: 'R1', agency: 'Rodalies', stopName: 'Mataró', distanceMeters: 45 }]
  });
  await pPrior;
  await h.flushMicrotasks();
  assert.equal(box.hidden, true, 'stale hub response ignored after invalid-coordinate stop');
  assert.equal(box.children.length, 0, 'no stale hub pills rendered after invalid-coordinate stop');

  // 7c. Switching stop in modal aborts prior hub request and renders only latest stop connections
  const pStopA = app.loadModalHubConnections({ lat: 41.5381, lon: 2.4447 }, '101');
  const hubFetchA = h.pendingFetches.at(-1);
  const pStopB = app.loadModalHubConnections({ lat: 41.5400, lon: 2.4500 }, '102');
  assert.equal(hubFetchA.aborted, true, 'new loadModalHubConnections aborts prior request');
  const hubFetchB = h.pendingFetches.at(-1);

  hubFetchB.resolveJson({
    connections: [{ lineId: 'fgc:S1', code: 'S1', agency: 'FGC', stopName: 'Stop B', distanceMeters: 80 }]
  });
  await pStopB;
  hubFetchA.resolveJson({
    connections: [{ lineId: 'rodalies:R1', code: 'R1', agency: 'Rodalies', stopName: 'Stop A', distanceMeters: 30 }]
  });
  await pStopA;
  await h.flushMicrotasks();

  assert.equal(box.hidden, false, 'latest hub connections box is shown');
  assert.equal(box.children.length, 2, 'heading and pills rendered for latest stop');
  const pillsEl = box.children[1];
  assert.equal(pillsEl.children.length, 1, 'only latest stop hub pill rendered');
  assert.equal(pillsEl.children[0].children[0].textContent, 'S1', 'rendered pill belongs to latest stop B');

  // 7d. Network failure and abort stay silent
  h.setIgnoreAbortInFetch(false);
  const pErr = app.loadModalHubConnections({ lat: 41.5381, lon: 2.4447 }, '101');
  const hubErrFetch = h.pendingFetches.at(-1);
  hubErrFetch.rejectWith(new Error('Network down'));
  await pErr;
  await h.flushMicrotasks();
  assert.equal(box.hidden, true, 'failed hub connections keeps box hidden');
  assert.equal(h.consoleErrors.length, 0, 'no console errors on hub connection aborts or network errors');

  // 7e. Overflowing hub connections (>3) render accessible toggle with dynamic aria-label and i18n parity
  const pOverflow = app.loadModalHubConnections({ lat: 41.5381, lon: 2.4447 }, '101');
  const hubOverflowFetch = h.pendingFetches.at(-1);
  hubOverflowFetch.resolveJson({
    connections: [
      { lineId: 'rodalies:R1', code: 'R1', agency: 'Rodalies', stopName: 'Mataró', distanceMeters: 45 },
      { lineId: '2', code: 'L2', agency: 'Mataró Bus', stopName: 'Rodalies', distanceMeters: 20 },
      { lineId: '3', code: 'L3', agency: 'Mataró Bus', stopName: 'Rodalies', distanceMeters: 25 },
      { lineId: '5', code: 'L5', agency: 'Mataró Bus', stopName: 'Rodalies', distanceMeters: 30 },
      { lineId: '7', code: 'L7', agency: 'Mataró Bus', stopName: 'Rodalies', distanceMeters: 35 }
    ]
  });
  await pOverflow;
  await h.flushMicrotasks();
  assert.equal(box.hidden, false, 'overflowing hub connections box is shown');
  const headerEl = box.children[0];
  const toggleBtn = headerEl.children[1];
  assert.ok(toggleBtn, 'overflowing hub connections render .modal-hub-toggle button');
  assert.equal(toggleBtn.className, 'modal-hub-toggle');
  assert.equal(toggleBtn.getAttribute('aria-expanded'), 'false', 'hub toggle starts collapsed');
  assert.equal(toggleBtn.getAttribute('aria-label'), 'modal.hubToggleExpand', 'hub toggle starts with modal.hubShowMore aria-label');
  const countSpan = toggleBtn.children[0];
  assert.ok(countSpan && countSpan.className === 'modal-hub-toggle-count', 'hub toggle contains .modal-hub-toggle-count span');
  assert.equal(countSpan.textContent, '+2', 'hub toggle count displays +extraCount');
  assert.equal(countSpan.hidden, false, 'hub toggle count is visible while collapsed');

  toggleBtn.dispatchEvent({ type: 'click' });
  assert.equal(box.classList.contains('is-expanded'), true, 'clicking hub toggle expands connections');
  assert.equal(toggleBtn.getAttribute('aria-expanded'), 'true', 'hub toggle updates aria-expanded to true');
  assert.equal(toggleBtn.getAttribute('aria-label'), 'modal.hubToggleCollapse', 'hub toggle updates aria-label to modal.hubShowLess when expanded');
  assert.equal(countSpan.hidden, true, 'hub toggle hides count span when expanded');

  toggleBtn.dispatchEvent({ type: 'click' });
  assert.equal(box.classList.contains('is-expanded'), false, 'clicking hub toggle again collapses connections');
  assert.equal(toggleBtn.getAttribute('aria-expanded'), 'false', 'hub toggle restores aria-expanded to false');
  assert.equal(toggleBtn.getAttribute('aria-label'), 'modal.hubToggleExpand', 'hub toggle restores aria-label to modal.hubShowMore when collapsed');
  assert.equal(countSpan.hidden, false, 'hub toggle shows count span again when collapsed');

  // Verify i18n key parity for modal.hubShowMore and modal.hubShowLess across ca, es, en
  for (const localeFile of ['public/js/i18n/ca.js', 'public/js/i18n/es.js', 'public/js/i18n/en.js']) {
    const src = fl.read(localeFile);
    assert.match(src, /'modal\.hubShowMore'\s*:\s*'[^']*\{count\}[^']*'/, `${localeFile} defines modal.hubShowMore with {count}`);
    assert.match(src, /'modal\.hubShowLess'\s*:\s*'[^']+'/, `${localeFile} defines non-empty modal.hubShowLess`);
  }

  console.log('  ✓ Flow 7 (loadModalHubConnections): closeStopModal abort, invalid-coords cancel, latest-only render, and accessible overflow toggle pass');
}

(async () => {
  console.log('🧪 Testing TransitRequest standardization and concurrency guards across all 7 flows...');
  await testTransitRequestExtensions();
  await testFlow1RefreshAllDataAndNavigation();
  await testFlow2InspectStop();
  await testFlow3LoadLineSchedule();
  await testFlow4PlannerModal();
  await testFlow5FavoriteArrivals();
  await testFlow6RailPanelDepartures();
  await testFlow7HubConnections();
  console.log('🎉 ALL TRANSIT REQUEST CONCURRENCY TESTS PASSED!');
})().catch((err) => {
  console.error('FAIL:', err);
  process.exitCode = 1;
});
