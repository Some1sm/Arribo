const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function makeItinerary(overrides = {}) {
  const baseLeg = {
    lineCode: 'L1',
    lineColor: '#e11d48',
    destination: 'Hospital de Mataró',
    fromStop: { name: 'Estació Rodalies', lat: 41.534, lon: 2.444 },
    toStop: { name: 'Hospital de Mataró', lat: 41.552, lon: 2.431 },
    stopsCount: 6,
    travelTimeMins: 12,
    departureTime: '10:05',
    nextDepartureMins: 4,
    isRealTime: true
  };
  const legs = overrides.legs
    ? overrides.legs.map(l => ({ ...baseLeg, ...l }))
    : [baseLeg];
  return {
    id: 'itin-1',
    type: 'direct',
    totalDurationMins: 18,
    arrivalAt: '2026-10-01T10:18:00.000Z',
    waitMinutes: 4,
    walkingMinutes: 2,
    rideMinutes: 12,
    isRealTime: true,
    notices: [],
    ...overrides,
    legs
  };
}

function createHarness(opts = {}) {
  const elements = new Map();
  const docListeners = new Map();
  const consoleErrors = [];
  let innerHtmlWrites = 0;

  function makeClassList() {
    const set = new Set();
    return {
      add(c) { set.add(c); },
      remove(c) { set.delete(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (set.has(c)) set.delete(c);
          else set.add(c);
        } else if (force) {
          set.add(c);
        } else {
          set.delete(c);
        }
      },
      contains(c) { return set.has(c); }
    };
  }

  function makeEl(id) {
    const listeners = new Map();
    const attrs = new Map();
    let htmlValue = '';
    const prepended = [];
    const el = {
      id,
      value: '',
      textContent: '',
      hidden: false,
      scrollTop: 0,
      style: {},
      dataset: {},
      className: '',
      prepended,
      classList: makeClassList(),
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
      prepend(node) { prepended.unshift(node); },
      focus() {},
      contains() { return false; }
    };
    Object.defineProperty(el, 'innerHTML', {
      get() { return htmlValue; },
      set(val) {
        htmlValue = String(val);
        if (id === 'page-planner-results') {
          innerHtmlWrites++;
        }
      }
    });
    return el;
  }

  // Deterministic virtual clock synchronized across Date.now and timers
  let now = opts.startNow ?? 1_700_000_000_000;
  let nextTimerId = 1;
  const timers = new Map();
  let setIntervalCalls = 0;

  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(now);
      else super(...args);
    }
    static now() { return now; }
  }

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + Math.max(0, Number(delay) || 0) });
    return id;
  }

  function fakeClearTimeout(id) {
    timers.delete(id);
  }

  function fakeSetInterval() {
    setIntervalCalls++;
    return nextTimerId++;
  }

  function fakeClearInterval() {}

  async function flushMicrotasks(rounds = 6) {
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
          earliest = { id, at: t.at, fn: t.fn };
        }
      }
      if (!earliest) break;
      now = earliest.at;
      timers.delete(earliest.id);
      earliest.fn();
      await flushMicrotasks();
    }
    now = target;
    await flushMicrotasks();
  }

  const fetchLog = [];
  let responder = opts.responder || (() => ({
    ok: true,
    body: {
      success: true,
      originStop: { name: 'Estació Rodalies' },
      destStop: { name: 'Hospital de Mataró' },
      itineraries: [makeItinerary()]
    }
  }));

  function fakeFetch(url, fetchOpts = {}) {
    const entry = {
      url: String(url),
      at: now,
      elapsedFromStart: now - (opts.startNow ?? 1_700_000_000_000)
    };
    fetchLog.push(entry);

    const outcome = responder(entry, fetchLog.length);
    if (outcome instanceof Error) {
      return Promise.reject(outcome);
    }
    if (outcome && outcome.delayMs) {
      return new Promise((resolve, reject) => {
        const sig = fetchOpts.signal;
        let tid = null;
        const onAbort = () => {
          if (tid !== null) fakeClearTimeout(tid);
          const err = new Error('Aborted');
          err.name = 'AbortError';
          reject(err);
        };
        if (sig) sig.addEventListener('abort', onAbort, { once: true });
        tid = fakeSetTimeout(() => {
          if (sig) sig.removeEventListener('abort', onAbort);
          if (outcome.error) return reject(outcome.error);
          resolve({
            ok: outcome.ok !== false,
            status: outcome.status || (outcome.ok === false ? 500 : 200),
            json: async () => outcome.body
          });
        }, outcome.delayMs);
      });
    }
    return Promise.resolve({
      ok: outcome.ok !== false,
      status: outcome.status || (outcome.ok === false ? 500 : 200),
      json: async () => outcome.body
    });
  }

  const documentObj = {
    hidden: false,
    documentElement: { setAttribute() {}, getAttribute() { return 'dark'; } },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    },
    createElement(tag) { return makeEl(`el-${tag}`); }
  };

  const navigatorObj = { language: 'ca', onLine: true };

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
    URLSearchParams,
    Intl,
    Map,
    Set,
    Date: FakeDate,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    Boolean,
    RegExp,
    Promise,
    encodeURIComponent,
    fetch: fakeFetch,
    localStorage: { getItem() { return null; }, setItem() {} },
    navigator: navigatorObj,
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/plan.html' },
    innerWidth: 1280,
    document: documentObj,
    TransitUtils: {
      safeCssColor(c) { return c || '#2563eb'; },
      esc(s) { return String(s ?? ''); },
      announceStatus() {}
    },
    window: null
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = () => {};

  vm.createContext(sandbox);
  fl.loadPlanner(sandbox);
  vm.runInContext('this.__PlannerPageApp = PlannerPageApp;', sandbox);

  const app = Object.create(sandbox.__PlannerPageApp.prototype);
  app.mapController = { clearItinerary() {}, renderItinerary() {} };
  app.currentItineraries = [];
  app.activeItineraryIndex = 0;
  app.selectedPreference = 'fastest';
  app.timeMode = 'now';
  app.guideSteps = [];
  app.currentGuideStepIdx = 0;
  app.searchAbortController = null;
  app.pollTimer = null;
  app._pollBackoffStep = 0;
  app._lastPlanFetchAt = null;
  app._lastInteractionAt = null;
  app._lastRenderedFingerprint = null;
  app.lastSearchUrl = null;
  app.lastOriginStop = null;
  app.lastDestStop = null;
  app.lastResultView = null;
  app.currentSheetState = 'split';
  app.mapPickMode = null;
  app.mapPickMarkers = { origin: null, dest: null };
  app.clearPickMarkers = () => {};
  app.setSecondaryOptionsVisibility = () => {};
  app.toggleSearchForm = () => {};
  app.setSheetState = () => {};

  // Wire visibilitychange exactly as init() does
  documentObj.addEventListener('visibilitychange', () => app.handleVisibilityChange());

  // Pre-populate origin/destination inputs
  documentObj.getElementById('page-planner-origin').value = 'Estació Rodalies';
  documentObj.getElementById('page-planner-dest').value = 'Hospital de Mataró';
  documentObj.getElementById('page-planner-results');

  return {
    app,
    document: documentObj,
    navigator: navigatorObj,
    fetchLog,
    consoleErrors,
    advance,
    flushMicrotasks,
    getNow: () => now,
    getInnerHtmlWrites: () => innerHtmlWrites,
    resetInnerHtmlWrites: () => { innerHtmlWrites = 0; },
    getSetIntervalCalls: () => setIntervalCalls,
    setResponder: (fn) => { responder = fn; }
  };
}

async function run() {
  console.log('🧪 Testing trip planner adaptive polling, backoff, idle cap, visibility cooldown, and DOM diffing...');

  // 1. Real-time vs timetable-only cadences & no setInterval
  {
    const hRt = createHarness();
    await hRt.app.runSearch();
    assert.equal(hRt.getSetIntervalCalls(), 0, 'polling must use setTimeout, never setInterval');
    assert.equal(hRt.app.hasRealTimeItineraries(), true, 'real-time itinerary should be detected');
    assert.equal(hRt.fetchLog.length, 1);

    await hRt.advance(29999);
    assert.equal(hRt.fetchLog.length, 1, 'real-time itinerary must not poll before 30s');
    await hRt.advance(1);
    assert.equal(hRt.fetchLog.length, 2, 'real-time itinerary should poll at 30s');

    const timetablePayload = () => ({
      ok: true,
      body: {
        success: true,
        originStop: { name: 'Estació Rodalies' },
        destStop: { name: 'Hospital de Mataró' },
        itineraries: [makeItinerary({
          isRealTime: false,
          legs: [{ isRealTime: false, departureTime: '10:15', nextDepartureMins: 10 }]
        })]
      }
    });
    const hTt = createHarness({ responder: timetablePayload });
    await hTt.app.runSearch();
    assert.equal(hTt.app.hasRealTimeItineraries(), false, 'timetable-only itinerary must not report real-time');
    assert.equal(hTt.fetchLog.length, 1);

    await hTt.advance(119999);
    assert.equal(hTt.fetchLog.length, 1, 'timetable-only itinerary must not poll before 120s');
    await hTt.advance(1);
    assert.equal(hTt.fetchLog.length, 2, 'timetable-only itinerary should poll at 120s');
    assert.equal(hTt.getSetIntervalCalls(), 0);
    console.log('  ✓ real-time starts at 30s, timetable-only starts at 120s, and 0 setInterval calls');
  }

  // 2. Unchanged responses step backoff 30s -> 60s -> 120s -> 120s and skip DOM rebuilds
  {
    const h = createHarness();
    await h.app.runSearch();
    h.resetInnerHtmlWrites();

    let selectCalls = 0;
    const origSelect = h.app.selectItinerary.bind(h.app);
    h.app.selectItinerary = (...args) => {
      selectCalls++;
      return origSelect(...args);
    };

    // Poll 1 at 30s
    await h.advance(30000);
    assert.equal(h.fetchLog.length, 2);
    assert.equal(h.getInnerHtmlWrites(), 0, 'unchanged poll #1 must skip #page-planner-results innerHTML write');
    assert.equal(selectCalls, 0, 'unchanged poll #1 must skip selectItinerary()');

    // Poll 2 at +60s (total 90s)
    await h.advance(59999);
    assert.equal(h.fetchLog.length, 2, 'poll #2 must wait 60s after first unchanged response');
    await h.advance(1);
    assert.equal(h.fetchLog.length, 3);
    assert.equal(h.getInnerHtmlWrites(), 0, 'unchanged poll #2 must skip DOM rebuild');

    // Poll 3 at +120s (total 210s)
    await h.advance(119999);
    assert.equal(h.fetchLog.length, 3, 'poll #3 must wait 120s after second unchanged response');
    await h.advance(1);
    assert.equal(h.fetchLog.length, 4);
    assert.equal(h.getInnerHtmlWrites(), 0, 'unchanged poll #3 must skip DOM rebuild');

    // Poll 4 at +120s (capped at 120s)
    await h.advance(120000);
    assert.equal(h.fetchLog.length, 5);
    assert.equal(h.getInnerHtmlWrites(), 0, 'unchanged poll #4 must stay capped at 120s with 0 DOM rebuilds');
    assert.equal(selectCalls, 0);
    console.log('  ✓ unchanged responses step backoff 30s -> 60s -> 120s with 0 innerHTML writes');
  }

  // 3. Changed response rebuilds DOM and resets backoff to 30s
  {
    let depMins = 4;
    const h = createHarness({
      responder: () => ({
        ok: true,
        body: {
          success: true,
          originStop: { name: 'Estació Rodalies' },
          destStop: { name: 'Hospital de Mataró' },
          itineraries: [makeItinerary({
            waitMinutes: depMins,
            legs: [{ nextDepartureMins: depMins, departureTime: `10:0${depMins}`, isRealTime: true }]
          })]
        }
      })
    });
    await h.app.runSearch();
    h.resetInnerHtmlWrites();

    // Back off to 60s then 120s
    await h.advance(30000); // poll 1 unchanged -> next 60s
    await h.advance(60000); // poll 2 unchanged -> next 120s
    assert.equal(h.fetchLog.length, 3);
    assert.equal(h.getInnerHtmlWrites(), 0);

    // Next poll returns updated departure time
    depMins = 3;
    await h.advance(120000); // poll 3 changed -> rebuild DOM & reset backoff to 30s
    assert.equal(h.fetchLog.length, 4);
    assert.equal(h.getInnerHtmlWrites(), 1, 'changed departure must rebuild #page-planner-results once');

    // Verify backoff reset to 30s
    await h.advance(30000);
    assert.equal(h.fetchLog.length, 5, 'changed response must reset backoff back to 30s');
    console.log('  ✓ changed itinerary rebuilds DOM and resets backoff to 30s');
  }

  // 4. Fetch errors and non-OK responses step up backoff 30s -> 60s -> 120s
  {
    let mode = 'ok';
    const h = createHarness({
      responder: () => {
        if (mode === 'http500') return { ok: false, status: 500, body: { error: 'boom' } };
        if (mode === 'network') return new Error('Network down');
        return {
          ok: true,
          body: {
            success: true,
            originStop: { name: 'Estació Rodalies' },
            destStop: { name: 'Hospital de Mataró' },
            itineraries: [makeItinerary()]
          }
        };
      }
    });
    await h.app.runSearch();
    assert.equal(h.fetchLog.length, 1);

    mode = 'http500';
    await h.advance(30000); // poll 1 fails -> backoff to 60s
    assert.equal(h.fetchLog.length, 2);

    mode = 'network';
    await h.advance(59999);
    assert.equal(h.fetchLog.length, 2, 'HTTP 500 must back off to 60s');
    await h.advance(1); // poll 2 fails -> backoff to 120s
    assert.equal(h.fetchLog.length, 3);

    await h.advance(119999);
    assert.equal(h.fetchLog.length, 3, 'network error must back off to 120s');
    await h.advance(1);
    assert.equal(h.fetchLog.length, 4);
    console.log('  ✓ HTTP 500 and network errors step backoff 30s -> 60s -> 120s cleanly');
  }

  // 5. 15-minute idle cutoff (benchmark check) + reset on card selection, new search, and stale-tab resume
  {
    const twoItins = () => ({
      ok: true,
      body: {
        success: true,
        originStop: { name: 'Estació Rodalies' },
        destStop: { name: 'Hospital de Mataró' },
        itineraries: [
          makeItinerary({ id: 'itin-1' }),
          makeItinerary({ id: 'itin-2', totalDurationMins: 22 })
        ]
      }
    });
    const h = createHarness({ responder: twoItins });
    await h.app.runSearch();
    h.resetInnerHtmlWrites();

    // Advance 15 minutes (900,000 ms) without user interaction
    await h.advance(15 * 60 * 1000);
    const pollsIn15Min = h.fetchLog.length - 1; // excluding initial runSearch
    // 30s, 90s, 210s, 330s, 450s, 570s, 690s, 810s => 8 polls (down from 60 polls at fixed 15s)
    assert.equal(pollsIn15Min, 8, '15 minutes of unchanged real-time polling should perform 8 polls (down from 60)');
    assert.equal(h.getInnerHtmlWrites(), 0, '0 redundant DOM rebuilds over 15 minutes of unchanged polls');
    assert.equal(h.app.pollTimer, null, 'polling timer must stop at 15-minute idle cap');

    // Advance another 10 minutes: must stay completely idle
    await h.advance(10 * 60 * 1000);
    assert.equal(h.fetchLog.length - 1, 8, '0 polls allowed after 15-minute idle cap');

    // Card selection resets backoff and idle timer and resumes polling at 30s
    h.app.selectItinerary(1);
    assert.notEqual(h.app.pollTimer, null, 'card selection must resume polling');
    await h.advance(30000);
    assert.equal(h.fetchLog.length - 1, 9, 'poll should resume at 30s cadence after card selection');

    // Let it hit idle cap again, then test stale-tab visibilitychange resume
    await h.advance(20 * 60 * 1000);
    const beforeResume = h.fetchLog.length;
    assert.equal(h.app.pollTimer, null, 'should stop again after another 15-minute idle window');

    h.document.hidden = true;
    h.document.dispatchEvent({ type: 'visibilitychange' });
    h.document.hidden = false;
    h.document.dispatchEvent({ type: 'visibilitychange' });
    await h.flushMicrotasks();
    assert.equal(h.fetchLog.length, beforeResume + 1, 'returning to a stale tab after idle cap must fetch immediately');
    assert.notEqual(h.app.pollTimer, null, 'returning to a stale tab must resume polling cleanly');
    // Resume reset backoff from 120s to 0, then the unchanged resume response stepped it to 60s
    await h.advance(59999);
    assert.equal(h.fetchLog.length, beforeResume + 1, 'unchanged resume fetch should step backoff to 60s');
    await h.advance(1);
    assert.equal(h.fetchLog.length, beforeResume + 2, 'polling after stale-tab resume should fire at 60s (reset from 120s)');

    // New search also resets timers and resumes cleanly
    await h.advance(20 * 60 * 1000);
    assert.equal(h.app.pollTimer, null);
    await h.app.runSearch();
    const afterNewSearch = h.fetchLog.length;
    await h.advance(30000);
    assert.equal(h.fetchLog.length, afterNewSearch + 1, 'runSearch() must reset idle timer and resume at 30s');
    console.log('  ✓ 15-minute idle cutoff (8 polls vs 60, 0 DOM rebuilds) and recovery via card selection, stale tab, and new search');
  }

  // 6. visibilitychange 30-second cooldown
  {
    const h = createHarness();
    await h.app.runSearch();
    assert.equal(h.fetchLog.length, 1);

    // Hide at 5s, return at 12s (< 30s cooldown)
    await h.advance(5000);
    h.document.hidden = true;
    h.document.dispatchEvent({ type: 'visibilitychange' });
    assert.equal(h.app.pollTimer, null, 'hiding tab must clear pending poll timer');

    await h.advance(7000); // t = 12s
    h.document.hidden = false;
    h.document.dispatchEvent({ type: 'visibilitychange' });
    await h.flushMicrotasks();
    assert.equal(h.fetchLog.length, 1, 'returning within 30s of last fetch must NOT fetch immediately');

    // Remaining delay should be 18s (fires at t = 30s)
    await h.advance(17999);
    assert.equal(h.fetchLog.length, 1, 'must wait remaining cooldown before polling');
    await h.advance(1);
    assert.equal(h.fetchLog.length, 2, 'scheduled remaining-delay tick should fire at t = 30s');

    // Hide at t = 40s, return at t = 65s (35s since last fetch at t = 30s >= 30s)
    await h.advance(10000);
    h.document.hidden = true;
    h.document.dispatchEvent({ type: 'visibilitychange' });
    await h.advance(25000);
    h.document.hidden = false;
    h.document.dispatchEvent({ type: 'visibilitychange' });
    await h.flushMicrotasks();
    assert.equal(h.fetchLog.length, 3, 'returning after >= 30s must fetch immediately');
    console.log('  ✓ visibilitychange enforces 30s cooldown and schedules remaining delay');
  }

  // 7. connectionLost keeps open guide open with inline rerouting banner, and live updates refresh #nav-guide-body in place
  {
    let currentId = 'itin-1';
    let depTime = '10:05';
    let notices = [];
    const h = createHarness({
      responder: () => ({
        ok: true,
        body: {
          success: true,
          originStop: { name: 'Estació Rodalies' },
          destStop: { name: 'Hospital de Mataró' },
          itineraries: [makeItinerary({
            id: currentId,
            notices,
            legs: [{ departureTime: depTime, nextDepartureMins: 4, isRealTime: true }]
          })]
        }
      })
    });
    await h.app.runSearch();
    h.app.startGuidedNavigation(0);
    h.app.nextGuideStep(); // advance to step 1 (bus_ride)
    assert.equal(h.app.currentGuideStepIdx, 1);
    h.resetInnerHtmlWrites();

    // Updated departure time & notice refreshes #nav-guide-body in place without resetting step index
    depTime = '10:09';
    notices = [{ title: 'Desviament temporal L1' }];
    await h.advance(30000);
    assert.equal(h.app.currentGuideStepIdx, 1, 'live polling refresh must preserve currentGuideStepIdx');
    const navBody = h.document.getElementById('nav-guide-body');
    assert.ok(navBody.innerHTML.includes('Desviament temporal L1'), 'live polling refresh must update notices in #nav-guide-body');

    let closedGuide = 0;
    const origClose = h.app.closeGuidedNavigation.bind(h.app);
    h.app.closeGuidedNavigation = () => { closedGuide++; return origClose(); };

    // Selected ID disappears on poll -> guide stays open with inline rerouting banner
    currentId = 'itin-replacement';
    await h.advance(30000);
    assert.equal(closedGuide, 0, 'connectionLost must NOT auto-close an open guided navigation modal');
    assert.equal(h.app.isGuideOpen(), true, 'guide modal must remain open on connectionLost');
    assert.ok(navBody.innerHTML.includes('nav-guide-disruption'), 'connectionLost must render inline rerouting banner inside #nav-guide-body');
    assert.equal(h.getInnerHtmlWrites(), 2, 'connectionLost must rebuild results DOM');
    const resultsEl = h.document.getElementById('page-planner-results');
    assert.equal(resultsEl.prepended.length, 1, 'connectionLost must prepend notice banner');
    assert.equal(resultsEl.prepended[0].className, 'plan-refresh-notice');
    assert.equal(resultsEl.prepended[0].textContent, 'plan.connectionLostAlert');
    origClose();
    console.log('  ✓ live polling refreshes open guide in place and connectionLost keeps guide open with inline rerouting banner');
  }

  // 8. Future-time mode and offline mode stay disabled
  {
    const hFuture = createHarness();
    hFuture.app.timeMode = 'future';
    await hFuture.app.runSearch();
    assert.equal(hFuture.app.pollTimer, null, 'future mode must not schedule polling');
    await hFuture.advance(300000);
    assert.equal(hFuture.fetchLog.length, 1, 'future mode must never poll');
    hFuture.document.hidden = true;
    hFuture.document.dispatchEvent({ type: 'visibilitychange' });
    hFuture.document.hidden = false;
    hFuture.document.dispatchEvent({ type: 'visibilitychange' });
    await hFuture.flushMicrotasks();
    assert.equal(hFuture.fetchLog.length, 1, 'future mode must not fetch on visibilitychange');

    const hOffline = createHarness();
    await hOffline.app.runSearch();
    hOffline.navigator.onLine = false;
    await hOffline.advance(300000);
    assert.equal(hOffline.fetchLog.length, 1, 'offline mode must not poll');
    hOffline.document.hidden = true;
    hOffline.document.dispatchEvent({ type: 'visibilitychange' });
    hOffline.document.hidden = false;
    hOffline.document.dispatchEvent({ type: 'visibilitychange' });
    await hOffline.flushMicrotasks();
    assert.equal(hOffline.fetchLog.length, 1, 'offline mode must not fetch on visibilitychange');
    console.log('  ✓ future-time mode and offline mode never poll or fetch on visibilitychange');
  }

  console.log('🎉 ALL PLANNER POLLING THROTTLE & DIFFING TESTS PASSED!');
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
