'use strict';

/**
 * test/plan_live_guide_test.js
 *
 * Offline behavioral tests for the client-side live GPS trip assistant:
 *  - GPS watchPosition tracking, user location marker updates, permission denial fallback
 *  - Haversine distance math & hysteresis step auto-advance (walk, board, ride, transfer, dest)
 *  - Configurable alighting alerts (vibration, Web Audio chime, visual banner, Web Notification) once per leg
 *  - Screen Wake Lock acquisition, visibilitychange re-acquire, and release on close / pagehide
 *  - Filtered live vehicle markers in isItineraryMode via /api/fleet/events SSE & /api/fleet/live fallback
 *  - Inline disruption rerouting (accept best route & reroute from current GPS)
 *  - localStorage persistence via window.TransitStore with TTL recovery and cleanup on close/finish
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createDom() {
  const byId = new Map();
  function makeEl(tag, id = '') {
    const attrs = new Map();
    const listeners = new Map();
    const classes = new Set();
    const el = {
      tagName: tag.toUpperCase(),
      _id: id,
      get id() { return this._id; },
      set id(v) {
        if (this._id) byId.delete(this._id);
        this._id = String(v);
        if (this._id) byId.set(this._id, this);
      },
      className: '',
      textContent: '',
      innerHTML: '',
      value: '',
      disabled: false,
      hidden: false,
      style: {},
      dataset: {},
      children: [],
      parentNode: null,
      classList: {
        add(...cs) { cs.forEach(c => classes.add(c)); },
        remove(...cs) { cs.forEach(c => classes.delete(c)); },
        toggle(c, force) {
          const on = force === undefined ? !classes.has(c) : Boolean(force);
          if (on) classes.add(c); else classes.delete(c);
          return on;
        },
        contains(c) { return classes.has(c); }
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      prepend(child) {
        child.parentNode = this;
        this.children.unshift(child);
        if (child.id) byId.set(child.id, child);
      },
      appendChild(child) {
        child.parentNode = this;
        this.children.push(child);
        if (child.id) byId.set(child.id, child);
        return child;
      },
      remove() {
        if (this.parentNode) {
          this.parentNode.children = this.parentNode.children.filter(c => c !== this);
        }
        if (this._id) byId.delete(this._id);
      },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of listeners.get(ev.type) || []) fn(ev);
      },
      querySelector() { return null; },
      querySelectorAll() { return []; }
    };
    if (id) byId.set(id, el);
    return el;
  }

  const docListeners = new Map();
  const doc = {
    hidden: false,
    documentElement: {
      lang: 'en',
      getAttribute(k) { return k === 'data-i18n-namespaces' ? 'common plan' : null; },
      setAttribute() {}
    },
    body: makeEl('body'),
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return byId.get(id) || null; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    }
  };
  return { doc, makeEl, byId };
}

function makeSampleItinerary(id = 'itin-live-1', lineCode = 'L1') {
  return {
    id,
    totalDurationMins: 22,
    isRealTime: true,
    notices: [],
    walkToFirstStop: {
      distanceMeters: 180,
      walkingMinutes: 2,
      fromName: 'Plaça Santa Anna',
      to: [41.5350, 2.4410]
    },
    legs: [
      {
        lineId: lineCode,
        lineCode,
        lineColor: '#e11d48',
        destination: 'Hospital de Mataró',
        departureTime: '10:05',
        isRealTime: true,
        stopsCount: 4,
        travelTimeMins: 12,
        fromStop: { id: 'S1', name: 'Estació Rodalies', lat: 41.5350, lon: 2.4410 },
        toStop: { id: 'S2', name: 'Hospital de Mataró', lat: 41.5520, lon: 2.4310 }
      }
    ],
    walkFromLastStop: {
      distanceMeters: 120,
      walkingMinutes: 2,
      fromName: 'Hospital de Mataró',
      toName: 'Urgències',
      to: [41.5530, 2.4305]
    }
  };
}

function createHarness(opts = {}) {
  const dom = createDom();
  const storageMap = new Map(opts.initialStorage || []);
  const watchCallbacks = [];
  const clearedWatches = [];
  const userMarkerUpdates = [];
  const busMarkerCalls = [];
  const vibrateCalls = [];
  const notifCalls = [];
  const wakeLockRequests = [];
  const wakeLockReleases = [];
  const audioOscStarts = [];
  const sseInstances = [];
  const fetchCalls = [];
  const pagehideListeners = [];
  let now = opts.startNow ?? 1_750_000_000_000;
  let nextTimerId = 1;
  const timers = new Map();
  let nextWatchId = 100;

  // Core DOM nodes
  const originInput = dom.makeEl('input', 'page-planner-origin');
  originInput.value = 'Plaça Santa Anna';
  const destInput = dom.makeEl('input', 'page-planner-dest');
  destInput.value = 'Urgències';
  const resultsEl = dom.makeEl('div', 'page-planner-results');
  const navModal = dom.makeEl('div', 'nav-guide-modal');
  dom.makeEl('button', 'btn-close-nav-guide');
  dom.makeEl('span', 'nav-guide-step-counter');
  const liveBadge = dom.makeEl('span', 'nav-guide-live-status');
  dom.makeEl('div', 'nav-guide-progress-fill');
  const navBody = dom.makeEl('div', 'nav-guide-body');
  dom.makeEl('button', 'btn-nav-prev');
  dom.makeEl('button', 'btn-nav-next');

  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(now);
      else super(...args);
    }
    static now() { return now; }
  }

  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.closed = false;
      this._listeners = new Map();
      this.onerror = null;
      sseInstances.push(this);
    }
    addEventListener(type, fn) {
      if (!this._listeners.has(type)) this._listeners.set(type, []);
      this._listeners.get(type).push(fn);
    }
    emit(type, data) {
      const ev = { type, data: typeof data === 'string' ? data : JSON.stringify(data) };
      for (const fn of this._listeners.get(type) || []) fn(ev);
    }
    triggerError() {
      if (typeof this.onerror === 'function') this.onerror(new Error('SSE down'));
    }
    close() {
      this.closed = true;
    }
  }

  class FakeNotification {
    constructor(title, options) {
      notifCalls.push({ title, options });
    }
    static permission = opts.notificationPermission ?? 'granted';
    static requestPermission() {
      return Promise.resolve(FakeNotification.permission);
    }
  }

  class FakeAudioContext {
    constructor() { this.currentTime = 0; this.destination = {}; }
    createOscillator() {
      return {
        type: 'sine',
        frequency: { setValueAtTime() {}, exponentialRampToValueAtTime() {} },
        connect() {},
        start() { audioOscStarts.push(true); },
        stop() {}
      };
    }
    createGain() {
      return {
        gain: { setValueAtTime() {}, exponentialRampToValueAtTime() {} },
        connect() {}
      };
    }
  }

  const navObj = {
    onLine: true,
    vibrate(pattern) { vibrateCalls.push(pattern); }
  };

  if (opts.geolocation !== null) {
    navObj.geolocation = opts.geolocation || {
      watchPosition(success, error) {
        const id = nextWatchId++;
        watchCallbacks.push({ id, success, error });
        return id;
      },
      clearWatch(id) {
        clearedWatches.push(id);
      },
      getCurrentPosition(success) {
        success({ coords: { latitude: 41.540, longitude: 2.442, accuracy: 12 } });
      }
    };
  }

  if (opts.wakeLock !== false) {
    navObj.wakeLock = {
      async request(type) {
        wakeLockRequests.push(type);
        const sentinel = {
          released: false,
          _listeners: [],
          addEventListener(ev, fn) { if (ev === 'release') this._listeners.push(fn); },
          async release() {
            if (this.released) return;
            this.released = true;
            wakeLockReleases.push(true);
            for (const fn of this._listeners) fn();
          }
        };
        return sentinel;
      }
    };
  }

  const localStorageObj = {
    getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
    setItem(k, v) { storageMap.set(k, String(v)); },
    removeItem(k) { storageMap.delete(k); }
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    document: dom.doc,
    navigator: navObj,
    localStorage: localStorageObj,
    location: { pathname: '/plan.html', search: '', protocol: 'https:' },
    history: { replaceState() {} },
    innerWidth: 1280,
    EventSource: opts.withoutEventSource ? undefined : FakeEventSource,
    Notification: FakeNotification,
    AudioContext: FakeAudioContext,
    AbortController,
    DOMException,
    URLSearchParams,
    Intl,
    Date: FakeDate,
    Math,
    Number,
    String,
    Array,
    Object,
    JSON,
    Map,
    Set,
    RegExp,
    Promise,
    encodeURIComponent,
    decodeURIComponent,
    setTimeout(fn, delay = 0) {
      const id = nextTimerId++;
      timers.set(id, { fn, delay });
      return id;
    },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame() { return 1; },
    cancelAnimationFrame() {},
    addEventListener(type, fn) {
      if (type === 'pagehide') pagehideListeners.push(fn);
    },
    fetch: async (url) => {
      fetchCalls.push(String(url));
      if (opts.fetchResponder) return opts.fetchResponder(String(url));
      return {
        ok: true,
        status: 200,
        json: async () => ({
          success: true,
          vehicles: [
            { vehicleId: '2675', lineId: 'L1', lineCode: 'L1', lat: 41.536, lon: 2.441 },
            { vehicleId: '2699', lineId: 'L5', lineCode: 'L5', lat: 41.545, lon: 2.449 }
          ]
        })
      };
    },
    TransitUtils: {
      esc: (v) => String(v ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;'),
      safeCssColor: (c) => /^#[0-9a-fA-F]{3,8}$/.test(String(c || '')) ? c : 'var(--c10-primary)',
      prefersReducedMotion: () => false,
      announceStatus() {}
    }
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;

  vm.createContext(sandbox);
  fl.runFilesInContext([fl.STORAGE_FILE], sandbox);
  fl.runFilesInContext(fl.I18N_LOCALE_FILES('en', ['common', 'plan']), sandbox);
  fl.runFilesInContext([fl.I18N_ENGINE_FILE], sandbox);
  fl.loadPlanner(sandbox);

  const PlannerPageApp = vm.runInContext('PlannerPageApp', sandbox);
  const app = Object.create(PlannerPageApp.prototype);
  app.initGuideLiveState();
  app.currentItineraries = [];
  app.activeItineraryIndex = 0;
  app.selectedPreference = 'fastest';
  app.timeMode = 'now';
  app.guideSteps = [];
  app.currentGuideStepIdx = 0;
  app.mapController = {
    isItineraryMode: true,
    itineraryVehicleLines: null,
    map: { panTo() {} },
    renderItinerary() { this.isItineraryMode = true; },
    clearItinerary() { this.isItineraryMode = false; this.itineraryVehicleLines = null; },
    renderUserLocationMarker(lat, lon, acc) { userMarkerUpdates.push({ lat, lon, acc }); },
    updateBusMarkers(buses, color) { busMarkerCalls.push({ buses: buses.map(b => ({ ...b })), color }); },
    clearAllBusMarkers() { busMarkerCalls.push({ cleared: true }); },
    animateBuses() { return false; }
  };

  return {
    app,
    sandbox,
    dom,
    storageMap,
    watchCallbacks,
    clearedWatches,
    userMarkerUpdates,
    busMarkerCalls,
    vibrateCalls,
    notifCalls,
    wakeLockRequests,
    wakeLockReleases,
    audioOscStarts,
    sseInstances,
    fetchCalls,
    timers,
    pagehideListeners,
    setNow(ts) { now = ts; },
    els: { originInput, destInput, resultsEl, navModal, liveBadge, navBody }
  };
}

async function flush() {
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
}

async function run() {
  console.log('🧪 Running live GPS trip assistant, alerts, SSE vehicles, rerouting, and recovery tests...');

  // 1. GPS watchPosition, user marker, Wake Lock, hysteresis step progression, and single-fire alighting alert
  {
    const h = createHarness();
    const itin = makeSampleItinerary();
    h.app.currentItineraries = [itin];
    h.app.lastSearchUrl = '/api/mataro/plan?from=A&to=B';
    h.app.startGuidedNavigation(0);
    await flush();

    assert.equal(h.watchCallbacks.length, 1, 'startGuidedNavigation starts watchPosition');
    assert.deepEqual(h.wakeLockRequests, ['screen'], 'startGuidedNavigation requests Screen Wake Lock');
    assert.equal(h.sseInstances.length, 1, 'startGuidedNavigation opens /api/fleet/events SSE');
    assert.equal(h.sseInstances[0].url, '/api/fleet/events');

    const sendPos = (lat, lon, accuracy = 15) => h.watchCallbacks[0].success({ coords: { latitude: lat, longitude: lon, accuracy } });

    // Step 0 is walk to [41.5350, 2.4410]. A single fix at 40m with poor accuracy (50m) must NOT advance (hysteresis).
    sendPos(41.53536, 2.4410, 50); // ~40m away
    assert.equal(h.app.currentGuideStepIdx, 0, 'single noisy fix inside walk radius must wait for hysteresis confirmation');
    assert.equal(h.userMarkerUpdates.length, 1, 'user location marker updated on GPS fix');
    assert.ok(h.els.liveBadge.classList.contains('is-tracking'), 'live tracking badge shows active tracking');

    // Second consecutive fix inside 45m advances walk -> bus_board (step 1)
    sendPos(41.53535, 2.4410, 50);
    assert.equal(h.app.currentGuideStepIdx, 1, 'second consecutive fix inside walk radius advances to bus_board');

    // Step 1 is bus_board at [41.5350, 2.4410]. Enter boarding zone, then depart >= 130m twice.
    sendPos(41.5351, 2.4410, 10); // ~11m -> boarding zone entered
    assert.equal(h.app.currentGuideStepIdx, 1);
    sendPos(41.5370, 2.4410, 10); // ~222m away (1st fix) -> hysteresis holds
    assert.equal(h.app.currentGuideStepIdx, 1, 'single departure fix must not jump out of bus_board');
    sendPos(41.5375, 2.4410, 10); // ~278m away (2nd fix) -> advances to bus_ride (step 2)
    assert.equal(h.app.currentGuideStepIdx, 2, 'two consecutive departed fixes advance to bus_ride');

    // Step 2 is bus_ride to [41.5520, 2.4310]. Enter default 350m alighting radius (~250m away)
    sendPos(41.5498, 2.4310, 15);
    assert.equal(h.vibrateCalls.length, 1, 'alighting alert vibrates once');
    assert.equal(h.audioOscStarts.length, 1, 'alighting alert plays chime once');
    assert.equal(h.notifCalls.length, 1, 'alighting alert fires Web Notification once');
    assert.ok(h.els.navBody.innerHTML.includes('nav-guide-alight-banner'), 'alighting visual banner shown');

    // Second fix still inside 350m must NOT duplicate alert
    sendPos(41.5505, 2.4310, 15);
    assert.equal(h.vibrateCalls.length, 1, 'no duplicate vibration on same leg');
    assert.equal(h.audioOscStarts.length, 1, 'no duplicate chime on same leg');
    assert.equal(h.notifCalls.length, 1, 'no duplicate notification on same leg');

    // Reaching alighting stop (<= 30m accurate) advances to walk_dest (step 3)
    sendPos(41.5520, 2.4310, 10);
    assert.equal(h.app.currentGuideStepIdx, 3, 'reaching alighting stop advances to walk_dest');

    // Wake Lock re-acquires on visibilitychange when returning to visible tab
    h.dom.doc.hidden = true;
    h.app.handleVisibilityChange();
    await h.app._guideWakeLockSentinel.release();
    assert.equal(h.wakeLockReleases.length, 1);
    h.dom.doc.hidden = false;
    h.app.handleVisibilityChange();
    await flush();
    assert.equal(h.wakeLockRequests.length, 2, 'Wake Lock re-acquired on visibilitychange');

    // Closing guide tears down GPS, Wake Lock, SSE, and clears localStorage
    h.app.closeGuidedNavigation();
    assert.deepEqual(h.clearedWatches, [100], 'closeGuidedNavigation clears watchPosition');
    assert.equal(h.sseInstances[0].closed, true, 'closeGuidedNavigation closes EventSource');
    assert.equal(h.storageMap.size, 0, 'closeGuidedNavigation clears persisted trip storage');
    ok('GPS tracking, Wake Lock, hysteresis auto-advance, single-fire alighting alert, and teardown work end-to-end');
  }

  // 2. Permission denied falls back gracefully while manual prev/next buttons remain functional
  {
    const h = createHarness();
    h.app.currentItineraries = [makeSampleItinerary()];
    h.app.startGuidedNavigation(0);
    h.watchCallbacks[0].error({ code: 1 }); // PERMISSION_DENIED
    assert.equal(h.app._guideGpsStatus, 'denied');
    assert.ok(h.els.liveBadge.classList.contains('is-off'));
    h.app.nextGuideStep();
    assert.equal(h.app.currentGuideStepIdx, 1, 'manual nextGuideStep works when GPS denied');
    h.app.prevGuideStep();
    assert.equal(h.app.currentGuideStepIdx, 0, 'manual prevGuideStep works when GPS denied');
    h.app.closeGuidedNavigation();
    ok('permission denied updates badge and preserves manual step controls');
  }

  // 3. Filtered live vehicles in isItineraryMode (SSE + REST fallback) hide unrelated lines
  {
    const h = createHarness();
    h.app.currentItineraries = [makeSampleItinerary('itin-1', 'L1')];
    h.app.startGuidedNavigation(0);
    h.sseInstances[0].emit('fleet', {
      vehicles: [
        { vehicleId: '2675', lineId: 'L1', lineCode: 'L1', lat: 41.536, lon: 2.441 },
        { vehicleId: '2699', lineId: 'L5', lineCode: 'L5', lat: 41.545, lon: 2.449 }
      ]
    });
    const updates = () => h.busMarkerCalls.filter(c => Array.isArray(c.buses));
    assert.equal(updates().length, 1);
    assert.equal(updates()[0].buses.length, 1, 'unrelated line L5 is filtered out');
    assert.equal(updates()[0].buses[0].vehicleId, '2675');

    // SSE error falls back to /api/fleet/live REST poll
    h.sseInstances[0].triggerError();
    assert.equal(h.timers.size, 1, 'SSE error schedules REST fallback timer');
    for (const t of [...h.timers.values()]) t.fn();
    await flush();
    assert.ok(h.fetchCalls.includes('/api/fleet/live'), 'REST fallback fetches /api/fleet/live');
    assert.equal(updates().length, 2);
    assert.equal(updates()[1].buses.length, 1);
    h.app.closeGuidedNavigation();
    ok('SSE and REST fallback render only active itinerary line vehicles');
  }

  // 4. Inline rerouting on connectionLost (accept best route & reroute from GPS)
  {
    const h = createHarness();
    const itinOld = makeSampleItinerary('itin-old', 'L1');
    const itinNew = makeSampleItinerary('itin-new', 'L2');
    h.app.currentItineraries = [itinOld];
    h.app.startGuidedNavigation(0);
    h.app.nextGuideStep();

    h.app.currentItineraries = [itinNew];
    h.app.showGuideConnectionLost([itinNew]);
    assert.equal(h.app.isGuideOpen(), true);
    assert.ok(h.els.navBody.innerHTML.includes('accept-reroute'));
    assert.ok(h.els.navBody.innerHTML.includes('reroute-gps'));

    h.app.acceptReroutedItinerary();
    assert.equal(h.app.currentGuideItinerary.id, 'itin-new');
    assert.equal(h.app.currentGuideStepIdx, 0);
    assert.equal(h.app._guideDisruption, null);
    assert.ok(h.app.mapController.itineraryVehicleLines.has('L2'), 'live vehicle filter updated to rerouted line L2');

    // Reroute from current GPS updates origin input and triggers search
    let ranSearch = false;
    h.app._guideLastCoords = { lat: 41.541, lon: 2.443, accuracy: 10 };
    h.app.runSearch = async () => {
      ranSearch = true;
      h.app.currentItineraries = [makeSampleItinerary('itin-gps', 'L3')];
    };
    await h.app.rerouteFromCurrentGps();
    assert.equal(ranSearch, true);
    assert.equal(h.els.originInput.dataset.lat, '41.541');
    assert.equal(h.els.originInput.dataset.lon, '2.443');
    assert.equal(h.app.currentGuideItinerary.id, 'itin-gps');
    h.app.closeGuidedNavigation();
    ok('inline disruption banner switches to best route or reroutes from current GPS');
  }

  // 5. localStorage recovery via TransitStore across reload, expiry check, and pagehide preservation
  {
    const h1 = createHarness({ startNow: 1_750_000_000_000 });
    h1.app.currentItineraries = [makeSampleItinerary('itin-persist', 'L1')];
    h1.app.lastSearchUrl = '/api/mataro/plan?from=A&to=B';
    h1.app.startGuidedNavigation(0);
    h1.app.nextGuideStep();
    h1.app.nextGuideStep(); // step 2
    assert.equal(h1.app.currentGuideStepIdx, 2);

    // Simulate browser tab reload (pagehide tears down live services WITHOUT clearing storage)
    h1.app.teardownGuideLiveServices({ clearStorage: false });
    assert.equal(h1.sseInstances[0].closed, true, 'pagehide closes SSE');
    assert.equal(h1.clearedWatches.length, 1, 'pagehide clears GPS watch');
    assert.ok(h1.storageMap.size > 0, 'pagehide preserves persisted trip in localStorage');

    // Reload within TTL restores trip state & renders resume banner
    const h2 = createHarness({
      startNow: 1_750_000_000_000 + 10 * 60 * 1000, // 10 min later
      initialStorage: [...h1.storageMap.entries()]
    });
    const restored = h2.app.restoreSavedGuideTrip();
    assert.ok(restored, 'saved trip restored within TTL');
    assert.equal(h2.app.currentGuideStepIdx, 2, 'restored step index matches saved step');
    assert.ok(h2.dom.doc.getElementById('plan-resume-trip-banner'), 'resume banner rendered');

    h2.app.resumeSavedGuideTrip();
    assert.equal(h2.app.isGuideOpen(), true, 'resumeSavedGuideTrip opens guide modal');
    assert.equal(h2.app.currentGuideStepIdx, 2, 'resumed at saved step index');
    h2.app.closeGuidedNavigation();
    assert.equal(h2.storageMap.size, 0, 'closing resumed trip clears storage');

    // Expired trip (> 2h) is discarded cleanly
    const h3 = createHarness({
      startNow: 1_750_000_000_000 + 3 * 60 * 60 * 1000, // 3 hours later
      initialStorage: [...h1.storageMap.entries()]
    });
    assert.equal(h3.app.restoreSavedGuideTrip(), null, 'expired saved trip is not restored');
    assert.equal(h3.storageMap.size, 0, 'expired saved trip is cleared from storage');
    ok('TransitStore persists active trip across reload, rejects expired entries, and clears on close');
  }

  console.log('🎉 ALL LIVE GPS TRIP ASSISTANT TESTS PASSED!');
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
