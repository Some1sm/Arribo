'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...cs) { cs.forEach((c) => set.add(c)); },
    remove(...cs) { cs.forEach((c) => set.delete(c)); },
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
  let _retryBtn = null;
  let _noticeSlot = null;

  const el = {
    id,
    tagName: extra.tagName || 'DIV',
    value: '',
    options: [],
    className: (extra.classes || []).join(' '),
    children: [],
    parentNode: null,
    get firstChild() { return this.children[0] || null; },
    get innerHTML() { return _innerHTML; },
    set innerHTML(v) {
      _innerHTML = String(v ?? '');
      if (_innerHTML === '') {
        this.children = [];
        _noticeSlot = null;
      }
      _retryBtn = _innerHTML.includes('data-error-retry') ? makeEl(`${id}-retry-btn`, { tagName: 'BUTTON' }) : null;
    },
    get textContent() { return this._textContent; },
    set textContent(v) {
      this._textContent = String(v ?? '');
      _innerHTML = this._textContent;
      this.children = [];
      _retryBtn = null;
      _noticeSlot = null;
    },
    _textContent: '',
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
      const event = ev && ev.target ? ev : { type: ev?.type, target: this, preventDefault() {}, stopPropagation() {} };
      for (const fn of listeners.get(event.type) || []) fn(event);
    },
    click() {
      this.dispatchEvent({ type: 'click', preventDefault() {}, stopPropagation() {} });
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    prepend(child) {
      child.parentNode = this;
      this.children.unshift(child);
      if (child.getAttribute('data-error-notice') === '1') _noticeSlot = child;
      return child;
    },
    insertBefore(child, ref) {
      child.parentNode = this;
      const idx = ref ? this.children.indexOf(ref) : -1;
      if (idx >= 0) this.children.splice(idx, 0, child);
      else this.children.push(child);
      if (child.getAttribute('data-error-notice') === '1') _noticeSlot = child;
      return child;
    },
    appendChild(child) {
      child.parentNode = this;
      this.children.push(child);
      if (child.getAttribute('data-error-notice') === '1') _noticeSlot = child;
      return child;
    },
    remove() {
      if (!this.parentNode) return;
      const idx = this.parentNode.children.indexOf(this);
      if (idx >= 0) this.parentNode.children.splice(idx, 1);
      this.parentNode._onChildRemoved?.(this);
      this.parentNode = null;
    },
    _onChildRemoved(child) {
      if (_noticeSlot === child) _noticeSlot = null;
    },
    querySelector(sel) {
      if (sel === '[data-error-retry]') {
        if (_retryBtn) return _retryBtn;
        if (_noticeSlot) return _noticeSlot.querySelector(sel);
        return null;
      }
      if (sel === '[data-error-notice]') {
        return _noticeSlot || this.children.find((c) => c.getAttribute?.('data-error-notice') === '1') || null;
      }
      return null;
    },
    querySelectorAll() { return []; },
    replaceChildren() { _innerHTML = ''; this.children = []; _retryBtn = null; _noticeSlot = null; },
    insertAdjacentHTML(_pos, html) { _innerHTML += String(html || ''); },
    focus() {},
    contains() { return false; }
  };
  return el;
}

function createBaseSandbox(opts = {}) {
  const elements = new Map();
  const storageMap = new Map();
  const locale = opts.locale || 'ca';

  const getOrCreateEl = (id) => {
    if (!elements.has(id)) elements.set(id, makeEl(id));
    return elements.get(id);
  };

  const doc = {
    documentElement: { lang: locale, dataset: {} },
    body: makeEl('body'),
    getElementById(id) { return getOrCreateEl(id); },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    createElement(tag) { return makeEl(`dyn-${tag}-${Math.random().toString(36).slice(2, 6)}`, { tagName: tag.toUpperCase() }); },
    addEventListener() {}
  };

  const nav = {
    onLine: opts.onLine !== undefined ? opts.onLine : true,
    language: locale
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    Date,
    Math,
    JSON,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Map,
    Set,
    Promise,
    Error,
    TypeError,
    DOMException,
    AbortController,
    AbortSignal,
    Event: globalThis.Event,
    URL,
    URLSearchParams,
    encodeURIComponent,
    decodeURIComponent,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    requestAnimationFrame: (fn) => setTimeout(fn, 0),
    document: doc,
    navigator: nav,
    localStorage: {
      getItem: (k) => (storageMap.has(k) ? storageMap.get(k) : null),
      setItem: (k, v) => storageMap.set(k, String(v)),
      removeItem: (k) => storageMap.delete(k)
    },
    location: { href: 'http://localhost/', pathname: '/', search: '', hash: '', origin: 'http://localhost' },
    history: { replaceState() {}, pushState() {} },
    fetch: opts.fetch || (async () => ({ ok: true, status: 200, json: async () => ({}) }))
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);

  fl.runFilesInContext([
    ...fl.SHARED_UTILS_FILES,
    ...fl.I18N_LOCALE_FILES(locale, ['common', 'main']),
    fl.I18N_ENGINE_FILE,
    fl.REQUESTS_FILE,
    fl.ERROR_STATE_FILE
  ], sandbox);

  if (sandbox.TransitI18n && typeof sandbox.TransitI18n.setLanguage === 'function') {
    sandbox.TransitI18n.setLanguage(locale);
  }

  return { sandbox, elements, getOrCreateEl, doc, nav };
}

test('TransitRequest.classifyError maps abort, offline, timeout, server, and network without altering thrown errors', async () => {
  const { sandbox, nav } = createBaseSandbox({
    fetch: async (url) => {
      if (url.includes('/err-500')) return { ok: false, status: 500, json: async () => ({}) };
      if (url.includes('/err-404')) return { ok: false, status: 404, json: async () => ({}) };
      throw new TypeError('Failed to fetch');
    }
  });
  const TR = sandbox.TransitRequest;
  assert.equal(typeof TR.classifyError, 'function');
  assert.equal(typeof TR.isAbortError, 'function');

  // AbortError
  const abortErr = new DOMException('Aborted', 'AbortError');
  assert.deepEqual({ ...TR.classifyError(abortErr) }, { kind: 'abort', status: null, retryable: false, isAbort: true });
  assert.equal(TR.isAbortError(abortErr), true);

  // TimeoutError
  const timeoutErr = new DOMException('Timed out', 'TimeoutError');
  assert.deepEqual({ ...TR.classifyError(timeoutErr) }, { kind: 'timeout', status: null, retryable: true, isAbort: false });

  // Offline via explicit option and via navigator.onLine
  assert.deepEqual({ ...TR.classifyError(new TypeError('Failed to fetch'), { online: false }) }, {
    kind: 'offline',
    status: null,
    retryable: true,
    isAbort: false
  });
  nav.onLine = false;
  assert.deepEqual({ ...TR.classifyError(new TypeError('Failed to fetch')) }, {
    kind: 'offline',
    status: null,
    retryable: true,
    isAbort: false
  });
  nav.onLine = true;

  // HTTP 500 & 404 via real json() (verify thrown Error shape unchanged)
  const req = new TR();
  await assert.rejects(
    () => req.json('/err-500'),
    (err) => {
      assert.equal(err.message, 'HTTP 500');
      assert.equal(err.status, 500);
      assert.deepEqual({ ...TR.classifyError(err) }, { kind: 'server', status: 500, retryable: true, isAbort: false });
      return true;
    }
  );
  await assert.rejects(
    () => req.json('/err-404'),
    (err) => {
      assert.equal(err.message, 'HTTP 404');
      assert.equal(err.status, 404);
      assert.deepEqual({ ...TR.classifyError(err) }, { kind: 'server', status: 404, retryable: true, isAbort: false });
      return true;
    }
  );

  // Network error
  await assert.rejects(
    () => req.json('/err-net'),
    (err) => {
      assert.ok(err instanceof TypeError);
      assert.deepEqual({ ...TR.classifyError(err) }, { kind: 'network', status: null, retryable: true, isAbort: false });
      return true;
    }
  );
});

test('TransitErrorState escapes HTML, sets ARIA roles, binds retry, ignores AbortError, and localizes in ca/es/en', () => {
  for (const locale of ['ca', 'es', 'en']) {
    const { sandbox } = createBaseSandbox({ locale });
    const ES = sandbox.TransitErrorState;
    const t = sandbox.TransitUtils.t;

    const timeoutDesc = ES.describe(new DOMException('timeout', 'TimeoutError'));
    assert.equal(timeoutDesc.kind, 'timeout');
    assert.equal(timeoutDesc.hint, t('error.timeoutHint'));
    assert.equal(timeoutDesc.statusLabel, t('error.statusTimeout'));

    const offlineDesc = ES.describe(new TypeError('offline'), { online: false });
    assert.equal(offlineDesc.kind, 'offline');
    assert.equal(offlineDesc.hint, t('error.offlineHint'));
    assert.equal(offlineDesc.statusLabel, t('error.statusOffline'));
  }

  const { sandbox } = createBaseSandbox({ locale: 'en' });
  const ES = sandbox.TransitErrorState;
  const container = makeEl('box');

  // AbortError is ignored without mutating container
  container.innerHTML = '<div class="existing">keep</div>';
  assert.equal(ES.render(container, new DOMException('Aborted', 'AbortError')), false);
  assert.equal(container.innerHTML, '<div class="existing">keep</div>');

  // Card variant: role="alert", HTML escaping, retry click
  let retried = 0;
  const rendered = ES.render(container, Object.assign(new Error('HTTP 500'), { status: 500 }), {
    title: '<img src=x onerror=alert(1)>',
    hint: '<b>bad</b>',
    retryLabel: 'Try <again>',
    onRetry: () => { retried++; }
  });
  assert.equal(rendered, true);
  assert.ok(container.innerHTML.includes('role="alert"'));
  assert.ok(container.innerHTML.includes('error-state--card'));
  assert.ok(!container.innerHTML.includes('<img src=x'));
  assert.ok(container.innerHTML.includes('&lt;img src=x onerror=alert(1)&gt;'));
  assert.ok(container.innerHTML.includes('&lt;b&gt;bad&lt;/b&gt;'));
  assert.ok(container.innerHTML.includes('Try &lt;again&gt;'));

  const btn = container.querySelector('[data-error-retry]');
  assert.ok(btn, 'retry button must be wired');
  btn.click();
  assert.equal(retried, 1);

  // Notice variant: role="status" aria-live="polite" and preserves existing content
  const noticeBox = makeEl('notice-box');
  noticeBox.innerHTML = '<div class="valid-data">5 min</div>';
  let noticeRetried = 0;
  assert.equal(ES.renderNotice(noticeBox, new TypeError('Failed to fetch'), { onRetry: () => { noticeRetried++; } }), true);
  assert.ok(noticeBox.innerHTML.includes('valid-data'), 'existing content preserved');
  const slot = noticeBox.querySelector('[data-error-notice]');
  assert.ok(slot, 'notice slot prepended');
  assert.ok(slot.innerHTML.includes('role="status" aria-live="polite"'));
  assert.ok(slot.innerHTML.includes('error-state--notice'));
  slot.querySelector('[data-error-retry]').click();
  assert.equal(noticeRetried, 1);
  ES.clearNotice(noticeBox);
  assert.equal(noticeBox.querySelector('[data-error-notice]'), null);
});

test('Main views: line-status & departures clear spinners on /api/line and /api/line/target-eta errors, never show No bus, preserve data on background poll, and retry recovers', async () => {
  let lineMode = '500';
  let etaMode = '500';
  let lineCalls = 0;
  let etaCalls = 0;

  const { sandbox, getOrCreateEl } = createBaseSandbox({
    locale: 'en',
    fetch: async (url) => {
      if (url.includes('/target-eta')) {
        etaCalls++;
        if (etaMode === '500') return { ok: false, status: 500, json: async () => ({}) };
        if (etaMode === 'abort') throw new DOMException('Aborted', 'AbortError');
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            data: {
              targetStop: { id: '101', name: 'Plaça Tereses', code: '101' },
              stopName: 'Plaça Tereses',
              nextBus: { minutes: 4, mins: 4, formatted: '4 min', arrivalTime: '12:04', status: 'live', destination: 'Centre', minsExact: 4 },
              upcomingDepartures: [{ minutes: 4, mins: 4, formatted: '4 min', arrivalTime: '12:04', status: 'live', destination: 'Centre' }],
              allDepartures: [{ minutes: 4, mins: 4, formatted: '4 min', arrivalTime: '12:04', status: 'live', destination: 'Centre' }]
            }
          })
        };
      }
      if (url.includes('/api/line/1')) {
        lineCalls++;
        if (lineMode === '500') return { ok: false, status: 500, json: async () => ({}) };
        if (lineMode === 'timeout') throw new DOMException('Timed out', 'TimeoutError');
        if (lineMode === 'abort') throw new DOMException('Aborted', 'AbortError');
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            data: {
              id: '1',
              name: 'Line 1',
              color: '#2563eb',
              stops: [{ id: '101', name: 'Plaça Tereses', lat: 41.54, lon: 2.44 }],
              activeBuses: [],
              directions: [{ id: '0', name: 'Centre' }]
            }
          })
        };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });

  sandbox.TransitApp = function TransitApp() {};

  fl.runFilesInContext([
    'public/js/screens/main/departures.js',
    'public/js/screens/main/line-status.js'
  ], sandbox);

  const etaBig = getOrCreateEl('eta-big-display');
  const etaClock = getOrCreateEl('eta-clock-display');
  const etaStatus = getOrCreateEl('eta-status-text');
  const etaPill = getOrCreateEl('eta-status-pill');
  const depList = getOrCreateEl('departures-list-container');
  const depBadge = getOrCreateEl('dep-count-badge');

  const app = new sandbox.TransitApp();
  Object.assign(app, {
    activeLineId: '1',
    activeDirection: '0',
    activeLineData: null,
    targetStopsByLine: { '1_0': '101', '1': '101' },
    lineCache: new Map(),
    targetEtaCache: new Map(),
    availableLines: [{ id: '1', name: 'Line 1', directions: [{ id: '0', name: 'Centre' }] }],
    allStops: [],
    activeBuses: [],
    esc: (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c])),
    _createRequest: () => new sandbox.TransitRequest(),
    updateCountdownLabel: () => {},
    setLineCache(k, v) { this.lineCache.set(k, { data: v, ts: Date.now() }); },
    setTargetEtaCache(k, v) { this.targetEtaCache.set(k, { data: v, ts: Date.now() }); },
    updateHeaderBrand: () => {},
    renderLineBanner: () => {},
    renderDisruptionsBanner: () => {},
    renderDirectionButtons: () => {},
    populateSelect: () => {},
    renderTelemetryCockpit: () => {},
    renderRouteTimeline: () => {},
    renderStopsBrowser: () => {},
    updateActiveBusesCount: () => {},
    renderMapDirectionLegend: () => {},
    updateSyncStatus: () => {},
    updateProximityAlarm: () => {},
    checkArrivalAlerts: () => {},
    renderRailPanel: () => {},
    wakeAnimationLoop: () => {},
    processPendingSharedFocus: () => {},
    renderMobileHeroCard: () => {},
    syncFavoriteStopButton: () => {},
    isFavoriteStop: () => false,
    formatTimeHHMM: (s) => String(s || '--:--'),
    timeStringToSeconds: () => 0,
    resolveBusForDeparture: () => null,
    rtSourceKey: (k) => k,
    platformChip: () => '',
    accessibleChip: () => '',
    turnaroundDelayChip: () => '',
    mapController: {
      renderStops: () => {},
      updateBusMarkers: () => {},
      toggleTrafficHeatmap: () => {}
    }
  });

  // Seed all 4 inline spinners like switchLine() does
  etaBig.innerHTML = '<span class="loading-spinner-inline"></span>';
  etaClock.innerHTML = '<span class="loading-spinner-inline"></span>';
  etaStatus.innerHTML = '<span class="loading-spinner-inline"></span>';
  depList.innerHTML = '<span class="loading-spinner-inline"></span>';

  // 1) /api/line/1 HTTP 500 -> clears all spinners, shows error state with retry, NEVER "No bus"
  await app.refreshAllData();
  assert.equal(lineCalls, 1);
  for (const el of [etaBig, etaClock, etaStatus, depList]) {
    assert.ok(!el.innerHTML.includes('loading-spinner-inline'), `${el.id} must not have stuck spinner`);
  }
  assert.ok(depList.innerHTML.includes('error-state--card'));
  assert.ok(depList.innerHTML.includes('data-error-kind="server"'));
  assert.ok(!depList.innerHTML.includes(sandbox.TransitUtils.t('stop.noBus')));
  assert.ok(!depList.innerHTML.includes(sandbox.TransitUtils.t('stop.noService90')));
  assert.equal(etaPill.className, 'eta-status-pill is-error');

  // 2) Clicking retry when /api/line/1 succeeds but /target-eta returns HTTP 500 -> renders ETA error, NEVER "No bus"
  lineMode = 'ok';
  etaMode = '500';
  depList.querySelector('[data-error-retry]').click();
  await new Promise((r) => setTimeout(r, 25));
  assert.equal(lineCalls, 2);
  assert.equal(etaCalls, 2);
  assert.ok(depList.innerHTML.includes('error-state--card'));
  assert.ok(depList.innerHTML.includes(app.esc(sandbox.TransitUtils.t('error.etaLoad'))), `got depList: ${depList.innerHTML}`);
  assert.ok(!depList.innerHTML.includes(sandbox.TransitUtils.t('stop.noBus')));
  assert.ok(!depList.innerHTML.includes(sandbox.TransitUtils.t('stop.noService90')));

  // 3) Clicking retry when both succeed -> renders live ETA & departures
  etaMode = 'ok';
  depList.querySelector('[data-error-retry]').click();
  await new Promise((r) => setTimeout(r, 25));
  assert.ok(depList.innerHTML.includes('departure-item') && !depList.innerHTML.includes('error-state'), `live ETA restored (etaBig=${etaBig.innerHTML}, depList=${depList.innerHTML})`);
  const validDepsHtml = depList.innerHTML;
  const validEtaHtml = etaBig.innerHTML;

  // 4) Background poll fails with HTTP 500 -> preserves existing ETA & departures + adds non-destructive notice
  lineMode = '500';
  await app.refreshAllData(false, { background: true });
  assert.equal(etaBig.innerHTML, validEtaHtml, 'existing ETA preserved on background failure');
  assert.equal(depList.innerHTML, validDepsHtml, 'existing departures HTML preserved on background failure');
  const notice = depList.querySelector('[data-error-notice]');
  assert.ok(notice, 'non-destructive error notice attached');
  assert.ok(notice.innerHTML.includes('error-state--notice'));
  assert.ok(notice.innerHTML.includes('aria-live="polite"'));

  // 5) AbortError does not overwrite UI
  lineMode = 'abort';
  await app.refreshAllData(false);
  assert.equal(etaBig.innerHTML, validEtaHtml, 'AbortError must not overwrite ETA');
  assert.ok(depBadge, 'badge element checked');
});

test('Main views: stops-browser schedule, stop-modal inspectStop, and landing-search render shared error state with retry and ignore AbortError', async () => {
  let schedMode = '500';
  let stopMode = '500';
  let searchMode = '500';

  const { sandbox, getOrCreateEl } = createBaseSandbox({
    locale: 'en',
    fetch: async (url) => {
      if (url.includes('/schedule')) {
        if (schedMode === '500') return { ok: false, status: 500, json: async () => ({}) };
        if (schedMode === 'abort') throw new DOMException('Aborted', 'AbortError');
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            data: {
              todayDayType: 'weekday',
              directions: [{
                direction: '0',
                name: 'Centre',
                stops: [{ id: '101', name: 'Plaça Tereses' }],
                selectedStop: { id: '101', name: 'Plaça Tereses' },
                days: { weekday: { times: ['08:00', '08:15'], count: 2, avgHeadwayMin: 15 } }
              }]
            }
          })
        };
      }
      if (url.includes('/departures')) {
        if (stopMode === '500') return { ok: false, status: 500, json: async () => ({}) };
        if (stopMode === 'abort') throw new DOMException('Aborted', 'AbortError');
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            data: {
              stopId: '101',
              departures: [{ mins: 3, formatted: '3 min', arrivalTime: '12:03', status: 'live', destination: 'Centre' }]
            }
          })
        };
      }
      if (url.includes('/api/search/stops')) {
        if (searchMode === '500') return { ok: false, status: 500, json: async () => ({}) };
        if (searchMode === 'abort') throw new DOMException('Aborted', 'AbortError');
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            results: [{ id: '101', stopId: '101', stopName: 'Plaça Tereses', name: 'Plaça Tereses', lineId: '1', lineCode: '1', lines: ['1'], operator: 'matarobus' }]
          })
        };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });

  sandbox.TransitStorage = {
    getStopDeparturesCache: () => null,
    setStopDeparturesCache: () => {},
    getRecentSearches: () => [],
    addRecentSearch: () => {},
    getFavorites: () => [],
    getFavoriteLines: () => []
  };
  sandbox.TransitCombobox = {
    attachCombobox: () => ({
      setItems() {},
      open() {},
      close() {},
      getActiveIndex: () => -1,
      setActiveIndex() {}
    })
  };
  sandbox.TransitApp = function TransitApp() {};

  fl.runFilesInContext([
    'public/js/screens/main/stop-modal.js',
    'public/js/screens/main/stops-browser.js',
    'public/js/screens/main/landing-search.js'
  ], sandbox);

  const schedContainer = getOrCreateEl('schedule-panel-body');
  const app = new sandbox.TransitApp();
  Object.assign(app, {
    activeLineId: '1',
    activeDirection: '0',
    activeLineData: {
      id: '1',
      name: 'Line 1',
      color: '#2563eb',
      stops: [{ id: '101', name: 'Plaça Tereses', lat: 41.54, lon: 2.44 }]
    },
    allStops: [{ id: '101', name: 'Plaça Tereses', lat: 41.54, lon: 2.44 }],
    stopDeparturesCache: new Map(),
    _landingSearchSeq: 0,
    _globalSearchSeq: 0,
    cancelLandingSearch() {
      if (this.landingSearchDebounceTimer) clearTimeout(this.landingSearchDebounceTimer);
      if (this.landingCatalogDebounceTimer) clearTimeout(this.landingCatalogDebounceTimer);
      this._landingSearchReq?.cancel();
    },
    getLandingStopResultsKey: (arr) => (Array.isArray(arr) ? arr.map((s) => s.id).join(',') : ''),
    esc: (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c])),
    _createRequest: () => new sandbox.TransitRequest(),
    getActiveScheduleContainer: () => schedContainer,
    localizeDirName: (s) => String(s || ''),
    setStopDeparturesCache(k, v) { this.stopDeparturesCache.set(k, { data: v, ts: Date.now() }); },
    renderModalDepartures(data) {
      const list = getOrCreateEl('modal-departures-list');
      const badge = getOrCreateEl('modal-departures-count-badge');
      const deps = data?.departures || [];
      badge.textContent = String(deps.length);
      list.innerHTML = deps.map((d) => `<div class="dep">${d.formatted}</div>`).join('');
    },
    switchLine: () => {},
    renderLandingLines: () => {},
    _openModalBackdrop: (el) => { el?.classList?.add('active'); },
    isFavoriteStop: () => false,
    mapController: { focusTargetStop: () => {} }
  });

  // --- A) stops-browser loadLineSchedule ---
  await app.loadLineSchedule('101');
  assert.ok(schedContainer.innerHTML.includes('error-state--card'));
  assert.ok(!schedContainer.innerHTML.includes(sandbox.TransitUtils.t('schedule.unavailable')));

  // Retry recovers schedule
  schedMode = 'ok';
  schedContainer.querySelector('[data-error-retry]').click();
  await new Promise((r) => setTimeout(r, 25));
  assert.ok(schedContainer.innerHTML.includes('08:00'), 'schedule recovered after retry');

  // AbortError does not overwrite rendered schedule
  const validSched = schedContainer.innerHTML;
  schedMode = 'abort';
  await app.loadLineSchedule('101');
  assert.equal(schedContainer.innerHTML, validSched);

  // --- B) stop-modal inspectStop ---
  const modalBody = getOrCreateEl('modal-departures-list');
  const countBadge = getOrCreateEl('modal-departures-count-badge');
  await app.inspectStop('101', 'Plaça Tereses', 1);
  assert.ok(!countBadge.innerHTML.includes('loading-spinner-inline'), 'countBadge spinner cleared');
  assert.equal(countBadge.textContent, '—');
  assert.ok(modalBody.innerHTML.includes('error-state--card'));
  assert.ok(modalBody.innerHTML.includes(sandbox.TransitUtils.t('inspect.fetchError')));

  // Retry recovers departures
  stopMode = 'ok';
  modalBody.querySelector('[data-error-retry]').click();
  await new Promise((r) => setTimeout(r, 25));
  assert.ok(modalBody.innerHTML.includes('3 min'), 'stop modal departures recovered after retry');

  // Cached revalidation failure preserves cached departures + shows non-destructive notice
  app.stopDeparturesCache.set('1_0_101', {
    ts: Date.now() - 1000,
    data: {
      stopId: '101',
      departures: [{ mins: 7, formatted: '7 min', arrivalTime: '12:07', status: 'live', destination: 'Centre' }]
    }
  });
  stopMode = '500';
  await app.inspectStop('101', 'Plaça Tereses', 1);
  assert.ok(modalBody.innerHTML.includes('7 min'), 'cached departures preserved');
  assert.ok(modalBody.querySelector('[data-error-notice]'), 'non-destructive notice attached over cache');

  // --- C) landing-search (/api/search/stops) ---
  const heroInput = getOrCreateEl('landing-hero-search-input');
  const heroDropdown = getOrCreateEl('landing-search-results-dropdown');
  app.setupLandingControls();
  heroInput.value = 'Tereses';
  heroInput.dispatchEvent({ type: 'input' });
  await new Promise((r) => setTimeout(r, 260));
  assert.ok(heroDropdown.innerHTML.includes('error-state--compact'));
  assert.ok(heroDropdown.classList.contains('active'), 'dropdown stays open to show error + retry');

  // Clicking retry re-runs search and renders results
  searchMode = 'ok';
  heroDropdown.querySelector('[data-error-retry]').click();
  await new Promise((r) => setTimeout(r, 260));
  assert.ok(heroDropdown.innerHTML.includes('Plaça Tereses'), 'search results recovered after retry');
});
