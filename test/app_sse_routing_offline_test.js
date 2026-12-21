'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function plain(v) {
  return JSON.parse(JSON.stringify(v));
}

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...cs) { cs.forEach(c => set.add(c)); },
    remove(...cs) { cs.forEach(c => set.delete(c)); },
    toggle(c, force) {
      if (force === undefined) {
        if (set.has(c)) set.delete(c);
        else set.add(c);
        return set.has(c);
      }
      if (force) set.add(c);
      else set.delete(c);
      return set.has(c);
    },
    contains(c) { return set.has(c); }
  };
}

function createAppHarness(opts = {}) {
  const elements = new Map();
  const docListeners = new Map();
  const winListeners = new Map();
  const pendingFetches = [];
  const consoleErrors = [];
  const announcements = [];
  const eventSources = [];
  const historyCalls = { replaceState: [], pushState: [] };
  const cancelledFrames = [];

  let now = 1700000000000;
  let nextTimerId = 1;
  let nextFrameId = 1;
  const timers = new Map();
  const intervals = new Map();

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + Math.max(0, Number(delay) || 0) });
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

  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(now);
      else super(...args);
    }
    static now() {
      return now;
    }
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

  function makeEl(id, extra = {}) {
    const listeners = new Map();
    const attrs = new Map();
    const subElements = new Map();
    let html = '';
    const el = {
      id,
      tagName: extra.tagName || 'DIV',
      value: '',
      textContent: extra.textContent || '',
      hidden: Boolean(extra.hidden),
      disabled: false,
      focused: false,
      removed: false,
      style: { cssText: '' },
      dataset: {},
      classList: makeClassList(extra.classes || []),
      get innerHTML() { return html; },
      set innerHTML(v) {
        html = String(v ?? '');
        // Extract button id="#line-not-found-back" so querySelector works cleanly
        if (html.includes('id="line-not-found-back"') && !subElements.has('#line-not-found-back')) {
          subElements.set('#line-not-found-back', makeEl('line-not-found-back', { tagName: 'BUTTON' }));
        }
      },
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
      dispatchEvent(ev) {
        const event = {
          defaultPrevented: false,
          preventDefault() { this.defaultPrevented = true; },
          stopPropagation() {},
          target: el,
          ...ev
        };
        for (const fn of [...(listeners.get(event.type) || [])]) fn(event);
        return event;
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      querySelector(sel) { return subElements.get(sel) || null; },
      querySelectorAll() { return []; },
      focus() { el.focused = true; },
      scrollIntoView() {},
      remove() {
        el.removed = true;
        if (el.id && elements.get(el.id) === el) elements.delete(el.id);
        const idx = bodyChildren.indexOf(el);
        if (idx >= 0) bodyChildren.splice(idx, 1);
      }
    };
    return el;
  }

  function ensureEl(id, extra = {}) {
    if (!elements.has(id)) elements.set(id, makeEl(id, extra));
    return elements.get(id);
  }

  const bodyChildren = [];
  const documentObj = {
    title: '',
    hidden: false,
    documentElement: { setAttribute() {}, getAttribute() { return null; } },
    body: {
      children: bodyChildren,
      appendChild(el) {
        bodyChildren.push(el);
        if (el.id) elements.set(el.id, el);
        return el;
      }
    },
    getElementById(id) {
      return elements.has(id) ? elements.get(id) : null;
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = docListeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(ev) {
      const event = typeof ev === 'string' ? { type: ev } : ev;
      for (const fn of [...(docListeners.get(event.type) || [])]) fn(event);
    },
    createElement(tag) {
      return makeEl('', { tagName: tag.toUpperCase() });
    }
  };

  let eventSourceThrow = false;
  class FakeEventSource {
    constructor(url) {
      if (eventSourceThrow) throw new Error('EventSource blocked');
      this.url = url;
      this.closed = false;
      this.readyState = 1;
      this.onerror = null;
      this._listeners = new Map();
      eventSources.push(this);
    }
    addEventListener(type, fn) {
      if (!this._listeners.has(type)) this._listeners.set(type, []);
      this._listeners.get(type).push(fn);
    }
    emit(type, data) {
      const ev = { type, data };
      for (const fn of [...(this._listeners.get(type) || [])]) fn(ev);
    }
    triggerError(err) {
      if (typeof this.onerror === 'function') this.onerror(err || new Error('SSE error'));
    }
    close() {
      this.closed = true;
      this.readyState = 2;
    }
  }

  function fakeFetch(url) {
    const d = deferred();
    const record = {
      url: String(url),
      settled: false,
      resolveJson(body, { ok = true, status = 200 } = {}) {
        if (record.settled) return;
        record.settled = true;
        d.resolve({ ok, status, json: async () => body });
      },
      rejectWith(err) {
        if (record.settled) return;
        record.settled = true;
        d.reject(err);
      }
    };
    pendingFetches.push(record);
    return d.promise;
  }

  const storageMap = new Map();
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
    requestAnimationFrame() { return nextFrameId++; },
    cancelAnimationFrame(id) { cancelledFrames.push(id); },
    AbortController,
    DOMException,
    URLSearchParams,
    Map,
    Set,
    Date: FakeDate,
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
    localStorage: {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); }
    },
    navigator: { language: opts.language || 'ca', onLine: true },
    history: {
      replaceState(state, title, url) { historyCalls.replaceState.push({ state, title, url }); },
      pushState(state, title, url) { historyCalls.pushState.push({ state, title, url }); }
    },
    location: { hash: '', search: '', pathname: '/index.html' },
    document: documentObj,
    EventSource: opts.disableEventSource ? undefined : FakeEventSource,
    window: null
  };
  const transitUtilsOverrides = {
    isRailLineId(id) {
      return /^[a-z_]+:[^:]+$/i.test(String(id ?? ''));
    },
    announceStatus(msg, politeness) {
      announcements.push({ msg, politeness });
    },
    esc(v) {
      return String(v ?? '')
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;');
    },
    ModalFocusManager: (() => {
      const openModals = new Map();
      return {
        open(backdrop, cfg = {}) {
          backdrop.classList.add('active');
          if (cfg.initialFocus && typeof cfg.initialFocus.focus === 'function') {
            cfg.initialFocus.focus();
          }
          const onKey = (e) => {
            if (e.key === 'Escape' && typeof cfg.onClose === 'function') cfg.onClose();
          };
          documentObj.addEventListener('keydown', onKey);
          openModals.set(backdrop, onKey);
        },
        close(backdrop) {
          backdrop.classList.remove('active');
          const onKey = openModals.get(backdrop);
          if (onKey) {
            documentObj.removeEventListener('keydown', onKey);
            openModals.delete(backdrop);
          }
        }
      };
    })()
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = (type, fn) => {
    if (!winListeners.has(type)) winListeners.set(type, []);
    winListeners.get(type).push(fn);
  };
  sandbox.removeEventListener = (type, fn) => {
    const list = winListeners.get(type);
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx >= 0) list.splice(idx, 1);
  };
  sandbox.dispatchEvent = (ev) => {
    const event = typeof ev === 'string' ? { type: ev } : ev;
    for (const fn of [...(winListeners.get(event.type) || [])]) fn(event);
  };
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  for (const el of [...bodyChildren]) el.remove();
  sandbox.TransitUtils = { ...sandbox.TransitUtils, ...transitUtilsOverrides };
  fl.runFilesInContext([fl.REQUESTS_FILE, fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  function createApp(overrides = {}) {
    const app = Object.create(sandbox.__TransitApp.prototype);
    const calls = {
      updateBusMarkers: [],
      updateActiveBusesCount: [],
      refreshAllData: [],
      startAnimationLoop: 0,
      stopNetworkMapTimer: 0,
      startNetworkMapTimer: 0,
      refreshNetworkMap: [],
      networkMapSnapshots: [],
      updateNetworkMapBadge: 0,
      showActiveLineView: 0,
      showLandingView: 0,
      renderLandingLines: 0,
      updateActiveLineFavButton: 0,
      syncSchedulePlacement: 0,
      loadLineSchedule: 0
    };
    Object.assign(app, {
      activeLineId: '1',
      activeDirection: '0',
      availableLines: [
        { id: '1', code: 'L1', name: 'Circular 1', color: '#ff00ff' },
        { id: '2', code: 'L2', name: 'Circular 2', color: '#804000' },
        { id: 'c10', code: 'C10', name: 'Casas', color: '#009485' }
      ],
      railLines: [
        { id: 'fgc:L6', lineRef: 'fgc:L6', code: 'L6', name: 'Sarrià' },
        { id: 'rodalies:R1', lineRef: 'rodalies:R1', code: 'R1', name: 'Maresme' }
      ],
      activeLineData: { id: '1', color: '#ff00ff', activeBuses: [] },
      activeBuses: [],
      selectedVehicleId: null,
      pollInterval: 20,
      pollTimer: null,
      fleetPollTimer: null,
      fleetSource: null,
      fleetStreamOk: false,
      isTabVisible: true,
      animFrameId: null,
      stopsViewMode: 'schematic',
      networkMap: null,
      networkMapInView: false,
      mapController: {
        updateBusMarkers(buses, color, accent, sel, extra, lineId) {
          calls.updateBusMarkers.push({ buses, color, accent, sel, extra, lineId });
        }
      },
      railCatalogLine(raw) {
        const low = String(raw || '').toLowerCase();
        return app.railLines.find(l => l.lineRef.toLowerCase() === low || l.id.toLowerCase() === low) || null;
      },
      updateActiveBusesCount(count, lineData) {
        calls.updateActiveBusesCount.push({ count, lineData });
      },
      refreshAllData(force, optsArg) {
        calls.refreshAllData.push({ force, opts: optsArg });
      },
      startAnimationLoop() {
        calls.startAnimationLoop++;
        app.animFrameId = nextFrameId++;
      },
      stopNetworkMapTimer() { calls.stopNetworkMapTimer++; },
      startNetworkMapTimer() { calls.startNetworkMapTimer++; },
      refreshNetworkMap(force) { calls.refreshNetworkMap.push(force); },
      updateNetworkMapBadge() { calls.updateNetworkMapBadge++; },
      showActiveLineView() { calls.showActiveLineView++; },
      showLandingView() { calls.showLandingView++; },
      renderLandingLines() { calls.renderLandingLines++; },
      updateActiveLineFavButton() { calls.updateActiveLineFavButton++; },
      syncSchedulePlacement() { calls.syncSchedulePlacement++; },
      isMapWidthExpanded() { return false; },
      loadLineSchedule() { calls.loadLineSchedule++; },
      setupGlobalSearch() {},
      setupLinePicker() {},
      setupMapResizeControls() {},
      setupWorkspaceCardOrder() {},
      setupDisruptionsModal() {},
      setupTrafficEvents() {},
      setupProximityAlarmEvents() {},
      setTelemetryExpanded() {}
    }, overrides);
    app._calls = calls;
    return app;
  }

  return {
    sandbox,
    elements,
    docListeners,
    winListeners,
    documentObj,
    pendingFetches,
    consoleErrors,
    announcements,
    eventSources,
    historyCalls,
    cancelledFrames,
    intervals,
    ensureEl,
    createApp,
    advance,
    flushMicrotasks,
    getNow: () => now,
    setNow(v) { now = v; },
    setEventSourceThrow(v) { eventSourceThrow = Boolean(v); }
  };
}

// ============================================================================
// 1. SSE setupFleetStream, malformed JSON, waiting, onerror fallback, close
// ============================================================================
async function testFleetStreamLifecycleAndFallback() {
  // Missing EventSource -> graceful no-op
  {
    const hNoEs = createAppHarness({ disableEventSource: true });
    const app = hNoEs.createApp();
    app.setupFleetStream();
    assert.equal(app.fleetSource, null);
    assert.equal(app.fleetStreamOk, false);
  }

  // Throwing EventSource constructor -> graceful recovery
  {
    const h = createAppHarness();
    h.setEventSourceThrow(true);
    const app = h.createApp();
    app.setupFleetStream();
    assert.equal(app.fleetSource, null);
    h.setEventSourceThrow(false);
  }

  // Full lifecycle: connect, idempotency, malformed JSON, waiting, fleet, onerror, polling, close
  const h = createAppHarness();
  const app = h.createApp({ activeLineId: '1', activeDirection: '0', pollInterval: 15 });

  app.setupFleetStream();
  assert.equal(h.eventSources.length, 1);
  assert.equal(h.eventSources[0].url, '/api/fleet/events');
  // Calling setupFleetStream again while open is idempotent
  app.setupFleetStream();
  assert.equal(h.eventSources.length, 1);

  const es = h.eventSources[0];

  // Malformed JSON is ignored silently
  es.emit('fleet', '{not-json');
  assert.equal(app.fleetStreamOk, false);
  assert.equal(app._calls.updateBusMarkers.length, 0);

  // Valid JSON without vehicles array is ignored
  es.emit('fleet', JSON.stringify({ vehicles: null }));
  assert.equal(app.fleetStreamOk, false);

  // 'waiting' event marks stream OK without touching buses
  es.emit('waiting', '');
  assert.equal(app.fleetStreamOk, true);
  assert.equal(app._calls.updateBusMarkers.length, 0);

  // onerror marks stream down and starts fallback fleet polling when pollTimer is absent
  es.triggerError();
  assert.equal(app.fleetStreamOk, false);
  assert.ok(app.fleetPollTimer !== null, 'onerror must start fallback fleet polling when pollTimer is unset');

  // Polling fires every pollInterval seconds while tab is visible
  await h.advance(15000);
  assert.equal(app._calls.refreshAllData.length, 1);
  assert.deepEqual(plain(app._calls.refreshAllData[0]), { force: false, opts: { background: true } });

  // Polling skips tick while tab is hidden
  app.isTabVisible = false;
  await h.advance(15000);
  assert.equal(app._calls.refreshAllData.length, 1, 'fleet polling must pause when tab is hidden');
  app.isTabVisible = true;

  // Receiving a valid 'fleet' snapshot restores fleetStreamOk and stops fallback polling
  es.emit('fleet', JSON.stringify({
    vehicles: [{ vehicleId: '2675', lineId: '1', direction: '0', lat: 41.54, lon: 2.44 }]
  }));
  assert.equal(app.fleetStreamOk, true);
  assert.equal(app.fleetPollTimer, null, 'valid fleet event must stop fallback polling');
  assert.equal(app.activeBuses.length, 1);
  assert.equal(app.activeBuses[0].vehicleId, '2675');

  // If main pollTimer is already active, onerror must NOT start a second fleetPollTimer
  app.pollTimer = 999;
  es.triggerError();
  assert.equal(app.fleetStreamOk, false);
  assert.equal(app.fleetPollTimer, null, 'onerror must avoid double polling when pollTimer is active');
  app.pollTimer = null;

  // closeFleetStream closes EventSource and clears state
  app.closeFleetStream();
  assert.equal(es.closed, true);
  assert.equal(app.fleetSource, null);
  assert.equal(app.fleetStreamOk, false);

  console.log('  ✓ SSE setupFleetStream, malformed JSON, waiting, onerror fallback, polling, & closeFleetStream');
}

// ============================================================================
// 2. applyFleetSnapshot 150s GHOST_TTL_MS merge, rail exclusion, direction filter
// ============================================================================
async function testApplyFleetSnapshotAndGhostMerge() {
  const h = createAppHarness();
  const baseTime = 1700000000000;
  h.setNow(baseTime);

  const banner = h.ensureEl('upstream-outage-banner');
  banner.style.display = 'none';

  const app = h.createApp({
    activeLineId: '1',
    activeDirection: '0',
    activeLineData: {
      id: '1',
      color: '#ff00ff',
      activeBuses: [
        // Valid ghost within 150s TTL
        { vehicleId: 'EST_1_0_1000', lineId: '1', direction: '0', isGhostVehicle: true, lastUpdate: baseTime - 100000 },
        // Expired ghost (> 150s TTL)
        { vehicleId: 'EST_1_0_0900', lineId: '1', direction: '0', isGhostVehicle: true, lastUpdate: baseTime - 150001 },
        // Ghost with unparseable timestamp -> kept by hold budget
        { vehicleId: 'EST_1_0_NO_TS', lineId: '1', direction: '0', isTheoretical: true, lastUpdate: 'not-a-date' },
        // Ghost matching incoming physical vehicleId -> deduplicated
        { vehicleId: '2675', lineId: '1', direction: '0', isTheoretical: true, lastUpdate: baseTime - 5000 },
        // Ghost on opposite direction -> filtered out when activeDirection === '0'
        { vehicleId: 'EST_1_1_1005', lineId: '1', direction: '1', isGhostVehicle: true, lastUpdate: baseTime - 10000 },
        // Old physical vehicle -> NOT carried over (only theoretical/ghost entries carry over)
        { vehicleId: '2600', lineId: '1', direction: '0', isGhostVehicle: false, lastUpdate: baseTime - 5000 }
      ]
    }
  });

  app.applyFleetSnapshot({
    vehicles: [
      { vehicleId: '2675', lineId: '1', direction: '0' },
      { vehicleId: '2676', lineId: '1' }, // undefined direction matches any direction
      { vehicleId: '2677', lineId: '1', direction: '1' }, // wrong direction
      { vehicleId: '2680', lineId: '2', direction: '0' } // wrong line
    ]
  });

  const ids = app.activeBuses.map(b => b.vehicleId).sort();
  assert.deepEqual(plain(ids), ['2675', '2676', 'EST_1_0_1000', 'EST_1_0_NO_TS'],
    'must merge physical buses with valid non-expired ghosts and filter by line/direction');
  assert.equal(app.activeLineData.activeBuses.length, 4);
  assert.equal(app._calls.updateBusMarkers.length, 1);
  assert.equal(app._calls.updateActiveBusesCount[0].count, 4);

  // Advance clock by 50001ms -> EST_1_0_1000 is now 150001ms old and expires
  h.setNow(baseTime + 50001);
  app.applyFleetSnapshot({
    vehicles: [{ vehicleId: '2675', lineId: '1', direction: '0' }]
  });
  const idsAfterExpiry = app.activeBuses.map(b => b.vehicleId).sort();
  assert.deepEqual(plain(idsAfterExpiry), ['2675', 'EST_1_0_NO_TS'], 'ghost older than 150s GHOST_TTL_MS must expire');

  // activeDirection === 'both' keeps both directions
  app.activeDirection = 'both';
  app.applyFleetSnapshot({
    vehicles: [
      { vehicleId: '2675', lineId: '1', direction: '0' },
      { vehicleId: '2677', lineId: '1', direction: '1' }
    ]
  });
  assert.ok(app.activeBuses.some(b => b.vehicleId === '2675'));
  assert.ok(app.activeBuses.some(b => b.vehicleId === '2677'));

  // Rail line exclusion: SSE Mataró bus snapshot must not overwrite rail trains
  app.activeLineId = 'fgc:L6';
  const railTrains = [{ vehicleId: 'FGC-1', lineId: 'fgc:L6' }];
  app.activeBuses = railTrains;
  const markerCallsBeforeRail = app._calls.updateBusMarkers.length;
  app.applyFleetSnapshot({
    vehicles: [{ vehicleId: '2675', lineId: '1', direction: '0' }]
  });
  assert.strictEqual(app.activeBuses, railTrains, 'rail line activeBuses must not be overwritten by Mataró SSE');
  assert.equal(app._calls.updateBusMarkers.length, markerCallsBeforeRail);

  // Hidden tab ignores snapshot completely
  app.activeLineId = '1';
  app.isTabVisible = false;
  app.applyFleetSnapshot({
    anomaly: 'no_vehicles_during_service',
    vehicles: [{ vehicleId: '2699', lineId: '1', direction: '0' }]
  });
  assert.equal(banner.style.display, 'none', 'hidden tab must ignore snapshot');

  // Visible landing page with networkMapInView tops up networkMap & updates outage banner
  app.isTabVisible = true;
  app.activeLineId = null;
  app.networkMapInView = true;
  app.networkMap = {
    applyVehicleSnapshot(v) { app._calls.networkMapSnapshots.push(v); }
  };
  app.applyFleetSnapshot({
    anomaly: 'no_vehicles_during_service',
    vehicles: [{ vehicleId: '2675', lineId: '1', direction: '0' }]
  });
  assert.equal(app._calls.networkMapSnapshots.length, 1);
  assert.equal(app._calls.updateNetworkMapBadge, 1);
  assert.equal(banner.style.display, 'flex');

  console.log('  ✓ applyFleetSnapshot 150s GHOST_TTL_MS merge/expiry, direction filter, rail exclusion, & network map');
}

// ============================================================================
// 3. setupPageVisibility tab suspend & resume
// ============================================================================
async function testSetupPageVisibility() {
  const h = createAppHarness();
  const app = h.createApp({ activeLineId: '1' });

  app.setupPageVisibility();
  app.setupFleetStream();
  app.animFrameId = 42;
  assert.equal(h.eventSources.length, 1);
  assert.equal(h.eventSources[0].closed, false);

  // Tab hidden -> cancels RAF, closes SSE, stops network map timer
  h.documentObj.hidden = true;
  h.documentObj.dispatchEvent('visibilitychange');
  assert.equal(app.isTabVisible, false);
  assert.equal(app.animFrameId, null);
  assert.deepEqual(h.cancelledFrames, [42]);
  assert.equal(h.eventSources[0].closed, true);
  assert.equal(app.fleetSource, null);
  assert.equal(app._calls.stopNetworkMapTimer, 1);

  // Tab visible -> resumes animation, reopens SSE, refreshes active line
  h.documentObj.hidden = false;
  h.documentObj.dispatchEvent('visibilitychange');
  assert.equal(app.isTabVisible, true);
  assert.equal(app._calls.startAnimationLoop, 1);
  assert.equal(h.eventSources.length, 2);
  assert.equal(app._calls.refreshAllData.length, 1);
  assert.equal(app._calls.refreshAllData[0].force, false);

  // Landing page with networkMapInView: hide then return refreshes networkMap
  app.activeLineId = null;
  app.networkMap = {};
  app.networkMapInView = true;
  h.documentObj.hidden = true;
  h.documentObj.dispatchEvent('visibilitychange');
  h.documentObj.hidden = false;
  h.documentObj.dispatchEvent('visibilitychange');
  assert.deepEqual(app._calls.refreshNetworkMap, [false]);
  assert.equal(app._calls.startNetworkMapTimer, 1);

  console.log('  ✓ setupPageVisibility suspends RAF/SSE on hide and resumes stream/refresh on return');
}

// ============================================================================
// 4. renderUpstreamOutageBanner & checkUpstreamStatus
// ============================================================================
async function testUpstreamOutageBannerAndReadyCheck() {
  const h = createAppHarness();
  const banner = h.ensureEl('upstream-outage-banner');
  banner.style.display = 'none';
  h.ensureEl('upstream-outage-banner-title', { textContent: 'Servei en directe afectat' });
  h.ensureEl('upstream-outage-banner-desc', { textContent: 'Mostrant horaris previstos' });

  const app = h.createApp({ activeLineId: '1' });

  // Hidden -> visible announces once assertively
  app.renderUpstreamOutageBanner(true);
  assert.equal(banner.style.display, 'flex');
  assert.equal(h.announcements.length, 1);
  assert.equal(h.announcements[0].politeness, 'assertive');
  assert.equal(h.announcements[0].msg, 'Servei en directe afectat. Mostrant horaris previstos');

  // Calling again while already visible does NOT duplicate assertive announcement
  app.renderUpstreamOutageBanner(true);
  assert.equal(h.announcements.length, 1, 'repeated outage render while visible must not re-announce');

  // Rail line suppresses banner and emits zero announcements
  app.activeLineId = 'rodalies:R1';
  app.renderUpstreamOutageBanner(true);
  assert.equal(banner.style.display, 'none', 'outage banner must be suppressed on rail lines');
  assert.equal(h.announcements.length, 1);

  // Returning to Mataró bus line and showing outage re-announces (hidden -> visible transition)
  app.activeLineId = '1';
  app.renderUpstreamOutageBanner(true);
  assert.equal(banner.style.display, 'flex');
  assert.equal(h.announcements.length, 2);

  // checkUpstreamStatus: /api/ready degraded + no_vehicles_during_service -> shows banner
  app.renderUpstreamOutageBanner(false);
  assert.equal(banner.style.display, 'none');

  const p1 = app.checkUpstreamStatus();
  assert.equal(h.pendingFetches[0].url, '/api/ready');
  h.pendingFetches[0].resolveJson({ status: 'degraded', fleet: { anomaly: 'no_vehicles_during_service' } });
  await p1;
  assert.equal(banner.style.display, 'flex');

  // /api/ready ok -> hides banner
  const p2 = app.checkUpstreamStatus();
  h.pendingFetches[1].resolveJson({ status: 'ok', fleet: { anomaly: null }, upstream: { canaryOk: true } });
  await p2;
  assert.equal(banner.style.display, 'none');

  // /api/ready degraded + canaryOk: false -> shows banner
  const p3 = app.checkUpstreamStatus();
  h.pendingFetches[2].resolveJson({ status: 'degraded', upstream: { canaryOk: false } });
  await p3;
  assert.equal(banner.style.display, 'flex');

  // /api/ready degraded without outage signal -> hides banner
  const p4 = app.checkUpstreamStatus();
  h.pendingFetches[3].resolveJson({ status: 'degraded', fleet: { anomaly: 'minor_lag' }, upstream: { canaryOk: true } });
  await p4;
  assert.equal(banner.style.display, 'none');

  // Network error is caught silently without throwing or altering banner
  const p5 = app.checkUpstreamStatus();
  h.pendingFetches[4].rejectWith(new Error('offline'));
  await p5;
  assert.equal(banner.style.display, 'none');

  console.log('  ✓ renderUpstreamOutageBanner (rail suppression, single assertive announce) & checkUpstreamStatus');
}

// ============================================================================
// 5. parseUrlHash, showLineNotFoundModal, & handleRouteNav (hashchange/popstate)
// ============================================================================
async function testUrlRoutingAndLineNotFoundModal() {
  const h = createAppHarness({ language: 'ca' });
  const app = h.createApp();

  // Hash query extraction with '?'
  h.sandbox.location.hash = '#l1?bus=2675&stop=101&dir=1&q=Riera';
  h.sandbox.location.search = '';
  app.parseUrlHash();
  assert.equal(app.activeLineId, '1');
  assert.equal(app.pendingFocusBusId, '2675');
  assert.equal(app.pendingFocusStopId, '101');
  assert.equal(app.pendingDirection, '1');
  assert.equal(app.pendingSearchQuery, 'Riera');

  // Hash query extraction with '&' and alias params
  h.sandbox.location.hash = '#mataro-l2&vehicle=2680&stopId=202&direction=0&cerca=Centre';
  app.parseUrlHash();
  assert.equal(app.activeLineId, '2');
  assert.equal(app.pendingFocusBusId, '2680');
  assert.equal(app.pendingFocusStopId, '202');
  assert.equal(app.pendingDirection, '0');
  assert.equal(app.pendingSearchQuery, 'Centre');

  // Query string fallback when hash is empty
  h.sandbox.location.hash = '';
  h.sandbox.location.search = '?line=5';
  app.parseUrlHash();
  assert.equal(app.activeLineId, '5');

  // Home aliases -> activeLineId = null
  h.sandbox.location.search = '';
  for (const alias of ['', '#home', '#inici', '#lines', '#linies', '#totes', '#index']) {
    h.sandbox.location.hash = alias;
    app.parseUrlHash();
    assert.equal(app.activeLineId, null, `home alias "${alias}" must resolve to null`);
  }

  // Mataró numeric and prefixed forms
  h.sandbox.location.hash = '#mataro-4';
  app.parseUrlHash();
  assert.equal(app.activeLineId, '4');

  h.sandbox.location.hash = '#7';
  app.parseUrlHash();
  assert.equal(app.activeLineId, '7');

  // Rail line '#lfgc:L6' resolves to catalog lineRef 'fgc:L6'
  h.sandbox.location.hash = '#lfgc:L6';
  app.parseUrlHash();
  assert.equal(app.activeLineId, 'fgc:L6');

  // Unknown rail line falls back to cleanHash
  h.sandbox.location.hash = '#lfgc:S9';
  app.parseUrlHash();
  assert.equal(app.activeLineId, 'fgc:s9');

  // showLineNotFoundModal: renders, focuses button, Escape dismisses and cleans up listener
  app.showLineNotFoundModal('999');
  const overlay1 = h.documentObj.getElementById('line-not-found-overlay');
  assert.ok(overlay1, 'modal overlay must be appended to document.body');
  assert.ok(overlay1.innerHTML.includes('Línia no trobada'));
  assert.ok(overlay1.innerHTML.includes('999'));
  const backBtn1 = overlay1.querySelector('#line-not-found-back');
  assert.equal(backBtn1.focused, true);

  // Calling again while open is a no-op
  app.showLineNotFoundModal('888');
  assert.equal(h.documentObj.body.children.length, 1);

  // Escape dismisses modal and removes keydown listener
  const keydownCountBefore = (h.docListeners.get('keydown') || []).length;
  h.documentObj.dispatchEvent({ type: 'keydown', key: 'Escape' });
  assert.equal(h.documentObj.getElementById('line-not-found-overlay'), null);
  assert.equal((h.docListeners.get('keydown') || []).length, keydownCountBefore - 1);

  // Clicking back-to-catalog button clears hash, calls history.replaceState, and shows landing view
  h.sandbox.location.hash = '#l999';
  app.showLineNotFoundModal('999');
  const overlay2 = h.documentObj.getElementById('line-not-found-overlay');
  const backBtn2 = overlay2.querySelector('#line-not-found-back');
  backBtn2.dispatchEvent({ type: 'click' });
  assert.equal(h.documentObj.getElementById('line-not-found-overlay'), null);
  assert.equal(h.sandbox.location.hash, '');
  assert.deepEqual(h.historyCalls.replaceState, [{ state: null, title: '', url: '/index.html' }]);
  assert.equal(app._calls.showLandingView, 1);
  assert.equal(app._calls.renderLandingLines, 1);

  // handleRouteNav via setupEventListeners (hashchange + popstate)
  app.setupEventListeners();
  h.sandbox.location.hash = '#l2';
  h.sandbox.dispatchEvent('hashchange');
  assert.equal(app.activeLineId, '2');
  assert.equal(app._calls.showActiveLineView, 1);
  assert.equal(app._calls.updateActiveLineFavButton, 1);
  assert.equal(app._calls.syncSchedulePlacement, 1);
  assert.equal(app._calls.loadLineSchedule, 1);
  assert.equal(app._calls.refreshAllData.length, 1);
  assert.equal(app._calls.refreshAllData[0].force, true);

  // popstate back to #home returns to landing view
  h.sandbox.location.hash = '#home';
  h.sandbox.dispatchEvent('popstate');
  assert.equal(app.activeLineId, null);
  assert.equal(app._calls.showLandingView, 2);
  assert.equal(app._calls.renderLandingLines, 2);

  // Deduplication: hashchange + popstate firing together on Back to #l1 runs switchLine once
  let trailCleared = 0;
  let scheduleCancelled = 0;
  app.mapController.clearVehicleTrail = () => { trailCleared++; };
  app._scheduleReq = { cancel() { scheduleCancelled++; } };
  app._scheduleData = { stale: true };
  app.selectedVehicleId = '2675';
  app.activeDirection = '1';
  app.availableLines[0].directions = [{ dirId: '0', name: 'Anada' }, { dirId: '1', name: 'Tornada' }];
  const pushBeforeBack = h.historyCalls.pushState.length;
  const refreshBeforeBack = app._calls.refreshAllData.length;
  const schedBeforeBack = app._calls.loadLineSchedule;
  const animBeforeBack = app._calls.startAnimationLoop;

  h.sandbox.location.hash = '#l1';
  h.sandbox.dispatchEvent('popstate');
  h.sandbox.dispatchEvent('hashchange');

  assert.equal(app.activeLineId, '1');
  assert.equal(app.activeDirection, '0', 'Back navigation resets activeDirection to line default');
  assert.equal(app.selectedVehicleId, null, 'Back navigation clears selectedVehicleId');
  assert.equal(app._scheduleData, null, 'Back navigation resets schedule state');
  assert.equal(trailCleared, 1, 'Back navigation clears vehicle trail once');
  assert.equal(scheduleCancelled, 1, 'Back navigation cancels in-flight schedule fetch');
  assert.equal(app._calls.refreshAllData.length - refreshBeforeBack, 1, 'popstate + hashchange triggers at most 1 status fetch');
  assert.equal(app._calls.loadLineSchedule - schedBeforeBack, 1, 'popstate + hashchange triggers at most 1 schedule fetch');
  assert.equal(app._calls.startAnimationLoop - animBeforeBack, 1, 'Forward/Back from landing restarts animation loop');
  assert.equal(h.historyCalls.pushState.length, pushBeforeBack, 'fromHistory navigation does not push duplicate history entries');

  // Unknown line hash via history navigation opens showLineNotFoundModal and falls back to landing
  const landingBeforeInvalid = app._calls.showLandingView;
  h.sandbox.location.hash = '#l999';
  h.sandbox.dispatchEvent('hashchange');
  assert.ok(h.documentObj.getElementById('line-not-found-overlay'), 'unknown hash opens line-not-found modal');
  assert.equal(app.activeLineId, null, 'unknown hash falls back to landing activeLineId = null');
  assert.equal(app._calls.showLandingView, landingBeforeInvalid + 1);
  h.documentObj.dispatchEvent({ type: 'keydown', key: 'Escape' });

  // Deep link ?line=1&stop=10 restores stop and switchLine('2') clears window.location.search
  app.targetStopsByLine = {};
  app.allStops = [{ id: '10', code: '10', name: 'Pl. Tereses' }, { id: '101', code: '101', name: 'Hospital' }];
  app.lineCache = new Map();
  app.targetEtaCache = new Map();
  h.sandbox.location.search = '?line=1&stop=10';
  h.sandbox.location.hash = '';
  h.sandbox.dispatchEvent('popstate');
  assert.equal(app.activeLineId, '1');
  assert.equal(app.targetStopsByLine['1_0'], '10', 'deep link stop applied on switchLine');
  assert.equal(app.pendingFocusStopId, null, 'pendingFocusStopId consumed');

  const pushBeforeL2 = h.historyCalls.pushState.length;
  app.switchLine('2');
  assert.equal(h.historyCalls.pushState.length, pushBeforeL2 + 1);
  assert.equal(h.historyCalls.pushState.at(-1).url, '/index.html#l2', 'switchLine clears stale window.location.search');

  // switchDirection and setTargetStop sync URL hash via replaceState (not pushState) and reload restores both
  h.sandbox.location.search = '';
  h.sandbox.location.hash = '#l1';
  app.switchLine('1', '0', { fromHistory: true });
  const pushBeforeSync = h.historyCalls.pushState.length;
  const replaceBeforeSync = h.historyCalls.replaceState.length;
  app.refreshAllData = (force, optsArg) => {
    app._calls.refreshAllData.push({ force, opts: optsArg });
    return Promise.resolve();
  };
  app.switchDirection('1');
  assert.equal(h.historyCalls.pushState.length, pushBeforeSync, 'switchDirection uses replaceState, not pushState');
  assert.equal(h.historyCalls.replaceState.length, replaceBeforeSync + 1);
  assert.equal(h.historyCalls.replaceState.at(-1).url, '/index.html#l1?dir=1');

  app.setTargetStop('101');
  assert.equal(h.historyCalls.pushState.length, pushBeforeSync, 'setTargetStop uses replaceState, not pushState');
  assert.equal(h.historyCalls.replaceState.at(-1).url, '/index.html#l1?dir=1&stop=101');

  // Reload / history restore from #l1?dir=1&stop=101 restores both direction and stop in one cycle
  app.activeLineId = null;
  app.activeDirection = '0';
  app.targetStopsByLine = {};
  app._lastRouteKey = null;
  h.sandbox.location.hash = '#l1?dir=1&stop=101';
  const refreshBeforeRestore = app._calls.refreshAllData.length;
  h.sandbox.dispatchEvent('popstate');
  h.sandbox.dispatchEvent('hashchange');
  assert.equal(app.activeLineId, '1');
  assert.equal(app.activeDirection, '1', 'reload/history restores dir=1');
  assert.equal(app.targetStopsByLine['1_1'], '101', 'reload/history restores stop=101');
  assert.equal(app._calls.refreshAllData.length - refreshBeforeRestore, 1, 'restore triggers single fetch cycle');

  console.log('  ✓ parseUrlHash, showLineNotFoundModal (Escape & replaceState), & handleRouteNav (hashchange/popstate)');
}

// ============================================================================
// 6. pwa.js runtime online and offline window event transitions
// ============================================================================
function createPwaHarness(opts = {}) {
  const winListeners = new Map();
  const docListeners = new Map();
  const bodyChildren = [];
  const docClassList = makeClassList();

  const planCalls = { stopPolling: 0, refreshLiveDepartures: 0, startPolling: 0 };
  const transitCalls = { refreshAllData: [] };

  const planApp = opts.planApp !== undefined ? opts.planApp : {
    lastSearchUrl: '/api/plan?from=A&to=B',
    stopPolling() { planCalls.stopPolling++; },
    refreshLiveDepartures() { planCalls.refreshLiveDepartures++; },
    startPolling() { planCalls.startPolling++; }
  };

  const transitApp = opts.transitApp !== undefined ? opts.transitApp : {
    activeLineId: '1',
    refreshAllData(force) { transitCalls.refreshAllData.push(force); }
  };

  let online = opts.onLine !== undefined ? opts.onLine : true;

  const documentObj = {
    readyState: 'complete',
    hidden: false,
    documentElement: { classList: docClassList },
    body: {
      appendChild(el) {
        bodyChildren.push(el);
        return el;
      }
    },
    createElement(tag) {
      return {
        tagName: tag.toUpperCase(),
        className: '',
        type: '',
        textContent: '',
        hidden: false,
        attrs: {},
        setAttribute(k, v) { this.attrs[k] = String(v); },
        addEventListener() {}
      };
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(type) {
      for (const fn of docListeners.get(type) || []) fn({ type });
    }
  };

  const sandbox = {
    document: documentObj,
    navigator: {
      get onLine() { return online; }
    },
    planApp,
    transitApp,
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    dispatchEvent(type) {
      for (const fn of winListeners.get(type) || []) fn({ type });
    },
    window: null
  };
  sandbox.window = sandbox;

  vm.createContext(sandbox);
  fl.runFilesInContext([fl.PWA_FILE], sandbox);
  sandbox.TransitPwa.init();

  const banner = bodyChildren.find(el => el.className === 'connection-banner');
  return {
    sandbox,
    banner,
    docClassList,
    planCalls,
    transitCalls,
    setOnline(v) { online = Boolean(v); }
  };
}

async function testPwaOnlineOfflineTransitions() {
  // Start online with active planner search and active transit line
  const pwa = createPwaHarness({ onLine: true });
  assert.equal(pwa.docClassList.contains('is-offline'), false);
  assert.equal(pwa.banner.hidden, true);
  // Initial state() call when online triggers initial refresh hooks
  const initialPlanRefresh = pwa.planCalls.refreshLiveDepartures;
  const initialPlanStart = pwa.planCalls.startPolling;
  const initialTransitRefresh = pwa.transitCalls.refreshAllData.length;

  // Transition to offline -> adds is-offline, shows banner, pauses planApp polling
  pwa.setOnline(false);
  pwa.sandbox.dispatchEvent('offline');
  assert.equal(pwa.docClassList.contains('is-offline'), true, 'offline event must add is-offline class');
  assert.equal(pwa.banner.hidden, false, 'offline event must show connection banner');
  assert.equal(pwa.planCalls.stopPolling, 1, 'offline event must stop planApp polling');
  assert.equal(pwa.transitCalls.refreshAllData.length, initialTransitRefresh, 'offline event must not refresh transitApp');

  // Transition back to online -> removes is-offline, hides banner, resumes planApp & refreshes transitApp(false)
  pwa.setOnline(true);
  pwa.sandbox.dispatchEvent('online');
  assert.equal(pwa.docClassList.contains('is-offline'), false, 'online event must remove is-offline class');
  assert.equal(pwa.banner.hidden, true, 'online event must hide connection banner');
  assert.equal(pwa.planCalls.refreshLiveDepartures, initialPlanRefresh + 1, 'online event must refresh planApp live departures');
  assert.equal(pwa.planCalls.startPolling, initialPlanStart + 1, 'online event must resume planApp polling');
  assert.equal(pwa.transitCalls.refreshAllData.length, initialTransitRefresh + 1);
  assert.equal(pwa.transitCalls.refreshAllData[pwa.transitCalls.refreshAllData.length - 1], false,
    'online recovery must call transitApp.refreshAllData(false)');

  // When planApp has no lastSearchUrl and transitApp has no activeLineId, online event does not trigger refreshes
  const pwaIdle = createPwaHarness({
    onLine: false,
    planApp: {
      lastSearchUrl: '',
      stopPolling() { this.stopped = (this.stopped || 0) + 1; },
      refreshLiveDepartures() { this.refreshed = (this.refreshed || 0) + 1; },
      startPolling() { this.started = (this.started || 0) + 1; }
    },
    transitApp: {
      activeLineId: null,
      refreshAllData() { this.refreshed = (this.refreshed || 0) + 1; }
    }
  });
  assert.equal(pwaIdle.docClassList.contains('is-offline'), true);
  assert.equal(pwaIdle.banner.hidden, false);
  pwaIdle.setOnline(true);
  pwaIdle.sandbox.dispatchEvent('online');
  assert.equal(pwaIdle.docClassList.contains('is-offline'), false);
  assert.equal(pwaIdle.banner.hidden, true);
  assert.equal(pwaIdle.sandbox.planApp.refreshed, undefined);
  assert.equal(pwaIdle.sandbox.planApp.started, undefined);
  assert.equal(pwaIdle.sandbox.transitApp.refreshed, undefined);

  console.log('  ✓ pwa.js online/offline events toggle is-offline, banner.hidden, planApp polling, & transitApp recovery');
}

(async () => {
  console.log('Running public/js/screens/main/ SSE/routing/outage & public/js/shared/pwa.js offline VM tests...');
  await testFleetStreamLifecycleAndFallback();
  await testApplyFleetSnapshotAndGhostMerge();
  await testSetupPageVisibility();
  await testUpstreamOutageBannerAndReadyCheck();
  await testUrlRoutingAndLineNotFoundModal();
  await testPwaOnlineOfflineTransitions();
  console.log('All public/js/screens/main/ SSE/routing/outage & public/js/shared/pwa.js offline VM tests passed.');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
