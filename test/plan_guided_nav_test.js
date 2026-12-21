'use strict';

/**
 * test/plan_guided_nav_test.js
 *
 * Offline vm.runInContext tests for PlannerPageApp in public/js/screens/planner/:
 *  - Guided navigation: buildGuideSteps, startGuidedNavigation,
 *    renderCurrentGuideStep, nextGuideStep, prevGuideStep, closeGuidedNavigation
 *  - URL hydration: checkUrlParams
 *  - Map pick mode & markers: setMapPickMode, placePickMarker
 *  - GPS lookup: handleGpsLocation
 *  - Fare & value formatters: fmtMeters, fmtEuro, fareHtml, fmtKm, fmtClock,
 *    fmtCo2, fmtDepartureTime
 *  - URL sanitization: safeUrl
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createFakeTimers() {
  let now = 0;
  let nextId = 1;
  const timers = new Map();

  function setTimeoutFake(fn, delay = 0) {
    const id = nextId++;
    timers.set(id, { id, fn, delay: Number(delay) || 0, fireAt: now + (Number(delay) || 0), cleared: false });
    return id;
  }

  function clearTimeoutFake(id) {
    const entry = timers.get(id);
    if (entry) {
      entry.cleared = true;
      timers.delete(id);
    }
  }

  function advanceBy(ms) {
    now += ms;
    while (true) {
      let earliest = null;
      for (const entry of timers.values()) {
        if (!entry.cleared && entry.fireAt <= now) {
          if (!earliest || entry.fireAt < earliest.fireAt || (entry.fireAt === earliest.fireAt && entry.id < earliest.id)) {
            earliest = entry;
          }
        }
      }
      if (!earliest) break;
      timers.delete(earliest.id);
      earliest.fn();
    }
  }

  return {
    setTimeout: setTimeoutFake,
    clearTimeout: clearTimeoutFake,
    advanceBy,
    pendingCount: () => timers.size
  };
}

function createDeferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function flushMicrotasks(turns = 8) {
  let p = Promise.resolve();
  for (let i = 0; i < turns; i++) p = p.then(() => {});
  return p;
}

function createPlannerDom() {
  const byId = new Map();
  const allElements = [];
  const queryMap = new Map();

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
      checked: false,
      hidden: false,
      style: {},
      dataset: {},
      children: [],
      parentNode: null,
      classList: {
        add(...cs) { cs.forEach((c) => classes.add(c)); },
        remove(...cs) { cs.forEach((c) => classes.delete(c)); },
        toggle(c, force) {
          const on = force === undefined ? !classes.has(c) : Boolean(force);
          if (on) classes.add(c);
          else classes.delete(c);
          return on;
        },
        contains(c) { return classes.has(c); }
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      hasAttribute(k) { return attrs.has(k); },
      removeAttribute(k) { attrs.delete(k); },
      appendChild(child) {
        child.parentNode = this;
        this.children.push(child);
        if (child.id) byId.set(child.id, child);
        return child;
      },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      removeEventListener(type, fn) {
        if (!listeners.has(type)) return;
        listeners.set(type, listeners.get(type).filter((f) => f !== fn));
      },
      dispatchEvent(ev) {
        const event = { target: this, ...ev };
        for (const fn of listeners.get(event.type) || []) fn(event);
      },
      querySelector() { return null; }
    };
    if (id) byId.set(id, el);
    allElements.push(el);
    return el;
  }

  const doc = {
    hidden: false,
    body: makeEl('body'),
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return byId.get(id) || null; },
    querySelector(selector) {
      return queryMap.has(selector) ? queryMap.get(selector) : null;
    },
    querySelectorAll() { return []; },
    addEventListener() {}
  };

  return {
    doc,
    makeEl,
    byId,
    setQueryResult(selector, el) { queryMap.set(selector, el); }
  };
}

function createPlannerHarness({
  fetchImpl,
  geolocation,
  withModalFocusManager = true,
  withLeaflet = true,
  reducedMotion = false,
  search = '',
  innerWidth = 1280,
  lang = 'en'
} = {}) {
  const dom = createPlannerDom();
  const timers = createFakeTimers();
  const alerts = [];
  const modalOpenCalls = [];
  const modalCloseCalls = [];
  const panToCalls = [];
  const removedLayers = [];
  const createdMarkers = [];
  const createdDivIcons = [];
  const invalidateCalls = [];
  const renderItineraryCalls = [];

  // Core planner DOM nodes
  const originInput = dom.makeEl('input', 'page-planner-origin');
  const destInput = dom.makeEl('input', 'page-planner-dest');
  const originErr = dom.makeEl('p', 'page-planner-origin-error');
  originErr.hidden = true;
  const destErr = dom.makeEl('p', 'page-planner-dest-error');
  destErr.hidden = true;
  const resultsEl = dom.makeEl('div', 'page-planner-results');

  // Guided navigation modal nodes
  const navGuideModal = dom.makeEl('div', 'nav-guide-modal');
  const navCloseBtn = dom.makeEl('button', 'btn-close-nav-guide');
  const navCounter = dom.makeEl('span', 'nav-guide-step-counter');
  const navFill = dom.makeEl('div', 'nav-guide-progress-fill');
  const navBody = dom.makeEl('div', 'nav-guide-body');
  const navPrevBtn = dom.makeEl('button', 'btn-nav-prev');
  const navNextBtn = dom.makeEl('button', 'btn-nav-next');

  // Map pick mode & sidebar nodes
  const pickOriginBtn = dom.makeEl('button', 'btn-page-planner-pick-origin');
  const pickDestBtn = dom.makeEl('button', 'btn-page-planner-pick-dest');
  const planMapEl = dom.makeEl('div', 'plan-map');
  const pickBanner = dom.makeEl('div', 'plan-map-pick-banner');
  pickBanner.hidden = true;
  const pickDot = dom.makeEl('span', 'plan-map-pick-dot');
  const pickText = dom.makeEl('span', 'plan-map-pick-text');
  const sidebarEl = dom.makeEl('aside', 'plan-sidebar');
  const btnSheetMap = dom.makeEl('button', 'btn-sheet-map');
  const btnSheetSplit = dom.makeEl('button', 'btn-sheet-split');
  const btnSheetRoutes = dom.makeEl('button', 'btn-sheet-routes');
  const floatBtn = dom.makeEl('button', 'btn-floating-routes');

  // GPS button
  const gpsBtn = dom.makeEl('button', 'btn-page-planner-gps');
  gpsBtn.innerHTML = '<span>GPS</span>';

  const i18nDict = {
    'plan.originFallback': 'Origin point',
    'plan.destFallback': 'Destination point',
    'plan.guideSoon': 'Soon',
    'plan.guideWalkFirstTitle': 'Walk to first stop',
    'plan.guideWalkFirstDesc': 'Walk from {from} to {stop}',
    'plan.guideWalkFirstDetails': '{dist} ({min} min)',
    'plan.guideWalkFirstDetailsApprox': '~{dist} ({min} min approx.)',
    'plan.guideBoardTitle': 'Board {line}',
    'plan.guideBoardDesc': 'Take {badge} at {stop} towards {dest}',
    'plan.guideDeparture': 'Departs {time} ({source})',
    'plan.guideSourceRt': 'Live',
    'plan.guideSourceOfficial': 'Schedule',
    'plan.guideRideTitleOne': 'Ride {n} stop',
    'plan.guideRideTitleMany': 'Ride {n} stops',
    'plan.guideRideDescOne': '{n} stop ({min} min)',
    'plan.guideRideDescMany': '{n} stops ({min} min)',
    'plan.guideAlightPrep': 'Get off at {stop}',
    'plan.guideTransferTitle': 'Transfer walk',
    'plan.guideTransferDesc': 'Walk {dist} ({min} min) from {from} to {to}',
    'plan.guideTransferDescApprox': 'Walk ~{dist} ({min} min approx.) from {from} to {to}',
    'plan.guideTransferDetails': 'Continue on {line}',
    'plan.guideDestTitle': 'Walk to destination',
    'plan.guideDestDesc': 'Walk {dist} ({min} min) from {from} to {to}',
    'plan.guideDestDescApprox': 'Walk ~{dist} ({min} min approx.) from {from} to {to}',
    'plan.guideDestDetails': 'You have arrived',
    'plan.guideStepCounter': 'Step {cur} of {total}',
    'plan.guideNext': 'Next',
    'plan.guideFinish': 'Finish',
    'plan.pickOriginBanner': 'Tap map to pick origin',
    'plan.pickDestBanner': 'Tap map to pick destination',
    'plan.geoUnavailable': 'Geolocation is not available.',
    'plan.geoError': 'Could not determine your location.',
    'plan.fareSingle': 'Single {price}',
    'plan.farePerTrip': 'T-casual {price}/trip',
    'plan.fareZones': '{n} zone(s)',
    'plan.fareNote': 'Tariff valid from {date}',
    'plan.fareRevalidate': '(Revalidation required)'
  };

  let isReducedMotion = Boolean(reducedMotion);

  const mockMap = {
    panTo(latlng, opts) {
      panToCalls.push({ latlng: [...latlng], opts: { ...opts } });
    },
    removeLayer(layer) {
      removedLayers.push(layer);
    },
    invalidateSize() {
      invalidateCalls.push(true);
    }
  };

  const mockL = {
    divIcon(opts) {
      const icon = { ...opts };
      createdDivIcons.push(icon);
      return icon;
    },
    marker(latlng, opts = {}) {
      const marker = {
        latlng: [...latlng],
        opts: { ...opts },
        addedTo: null,
        addTo(targetMap) {
          this.addedTo = targetMap;
          return this;
        }
      };
      createdMarkers.push(marker);
      return marker;
    }
  };

  const navObj = { onLine: true };
  if (geolocation !== undefined) {
    navObj.geolocation = geolocation;
  }

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    document: dom.doc,
    navigator: navObj,
    location: { pathname: '/plan', search, protocol: 'https:' },
    history: { replaceState() {} },
    innerWidth,
    alert(msg) { alerts.push(String(msg)); },
    AbortController,
    DOMException,
    URLSearchParams,
    Intl,
    Error,
    TypeError,
    RegExp,
    isNaN,
    parseInt,
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    setInterval: timers.setTimeout,
    clearInterval: timers.clearTimeout,
    encodeURIComponent,
    decodeURIComponent,
    Map,
    Set,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    JSON,
    fetch: fetchImpl || (async () => ({ ok: true, status: 200, json: async () => ({}) })),
    TransitUtils: {
      esc: (v) => String(v ?? '')
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;'),
      safeCssColor: (c) => {
        const s = String(c ?? '').trim();
        return /^#[0-9a-fA-F]{3,8}$|^rgba?\([0-9,.\s%]+\)$/.test(s) ? s : 'var(--c10-primary)';
      },
      prefersReducedMotion: () => isReducedMotion,
      announceStatus() {}
    },
    ArriboI18n: {
      lang,
      t(key, vars) {
        let out = Object.prototype.hasOwnProperty.call(i18nDict, key) ? i18nDict[key] : key;
        if (vars) {
          for (const [k, v] of Object.entries(vars)) {
            out = out.replaceAll(`{${k}}`, String(v));
          }
        }
        return out;
      }
    }
  };

  if (withModalFocusManager) {
    sandbox.TransitUtils.ModalFocusManager = {
      open(modal, opts) {
        modalOpenCalls.push({ modal, opts });
        modal.classList.add('active');
      },
      close(modal) {
        modalCloseCalls.push(modal);
        modal.classList.remove('active');
      }
    };
  }

  if (withLeaflet) {
    sandbox.L = mockL;
  }

  sandbox.window = sandbox;
  sandbox.self = sandbox;

  vm.createContext(sandbox);
  fl.loadPlanner(sandbox);

  const PlannerPageApp = vm.runInContext('PlannerPageApp', sandbox);
  const app = Object.create(PlannerPageApp.prototype);
  app.mapController = {
    map: mockMap,
    renderItinerary(it) { renderItineraryCalls.push(it); },
    clearItinerary() {}
  };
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

  return {
    app,
    sandbox,
    dom,
    timers,
    alerts,
    modalOpenCalls,
    modalCloseCalls,
    panToCalls,
    removedLayers,
    createdMarkers,
    createdDivIcons,
    invalidateCalls,
    renderItineraryCalls,
    mockMap,
    setReducedMotion(val) { isReducedMotion = Boolean(val); },
    els: {
      originInput,
      destInput,
      originErr,
      destErr,
      resultsEl,
      navGuideModal,
      navCloseBtn,
      navCounter,
      navFill,
      navBody,
      navPrevBtn,
      navNextBtn,
      pickOriginBtn,
      pickDestBtn,
      planMapEl,
      pickBanner,
      pickDot,
      pickText,
      sidebarEl,
      btnSheetMap,
      btnSheetSplit,
      btnSheetRoutes,
      floatBtn,
      gpsBtn
    }
  };
}

function makeMultiLegItinerary({ approxWalks = false, includeShortWalksOnly = false } = {}) {
  return {
    id: 'it-multi',
    totalDurationMins: 28,
    legs: [
      {
        lineId: 'L1',
        lineCode: 'L1',
        lineColor: 'javascript:alert(1)',
        destination: 'Hospital <North>',
        departureTime: 'En breu',
        isRealTime: true,
        stopsCount: 1,
        travelTimeMins: 5,
        fromStop: { id: 'S1', name: 'Origin Plaza & Co', lat: 41.535, lon: 2.441 },
        toStop: { id: 'S2', name: 'Central Hub', lat: 41.540, lon: 2.445 }
      },
      {
        lineId: 'L2',
        lineCode: 'L2',
        lineColor: '#0ea5e9',
        departureTime: '14:35',
        isRealTime: false,
        stopCount: 4,
        durationMinutes: 12,
        fromStop: { id: 'S3', name: 'Central Avenue', lat: 41.541, lon: 2.446 },
        toStop: { id: 'S4', name: 'Harbor Terminal', lat: 41.548, lon: 2.452 }
      }
    ],
    walkToFirstStop: includeShortWalksOnly
      ? { distanceMeters: 15, walkingMinutes: 1, fromName: 'Home', to: [41.535, 2.441] }
      : {
          distanceMeters: 210,
          walkingMinutes: 3,
          approximate: approxWalks,
          fromName: 'Start <Street>',
          to: [41.535, 2.441]
        },
    transferWalk: includeShortWalksOnly
      ? { distanceMeters: 10, walkingMinutes: 1, to: [41.541, 2.446] }
      : {
          distanceMeters: 140,
          walkingMinutes: 2,
          approximate: approxWalks,
          to: [41.541, 2.446]
        },
    walkFromLastStop: includeShortWalksOnly
      ? { distanceMeters: 12, walkingMinutes: 1, fromName: 'Harbor Terminal', toName: 'Pier', to: [41.549, 2.453] }
      : {
          distanceMeters: 320,
          walkingMinutes: 4,
          approximate: approxWalks,
          fromName: 'Harbor Terminal',
          toName: 'Pier <4>',
          to: [41.549, 2.453]
        }
  };
}

async function testBuildGuideSteps() {
  const h = createPlannerHarness();
  const itin = makeMultiLegItinerary({ approxWalks: false });
  const steps = h.app.buildGuideSteps(itin);

  // walk + board1 + ride1 + transfer_walk + board2 + ride2 + walk_dest = 7 steps
  assert.equal(steps.length, 7);
  assert.deepEqual(
    Array.from(steps, (s) => s.type),
    ['walk', 'bus_board', 'bus_ride', 'transfer_walk', 'bus_board', 'bus_ride', 'walk_dest']
  );

  // Step 0: origin walk with escaped fromName
  assert.equal(steps[0].title, 'Walk to first stop');
  assert.ok(steps[0].desc.includes('<strong>Start &lt;Street&gt;</strong>'));
  assert.ok(steps[0].desc.includes('<strong>Origin Plaza &amp; Co</strong>'));
  assert.equal(steps[0].details, '210 m (3 min)');
  assert.deepEqual([...steps[0].coord], [41.535, 2.441]);

  // Step 1: board L1 (unsafe color sanitized, 'En breu' -> 'Soon', RT source, escaped dest)
  assert.equal(steps[1].lineColor, 'var(--c10-primary)');
  assert.ok(steps[1].desc.includes('background:var(--c10-primary)'));
  assert.ok(steps[1].desc.includes('Hospital &lt;North&gt;'));
  assert.equal(steps[1].details, 'Departs Soon (Live)');

  // Step 2: singular ride (1 stop)
  assert.equal(steps[2].title, 'Ride 1 stop');
  assert.equal(steps[2].desc, '1 stop (5 min)');
  assert.ok(steps[2].details.includes('<strong>Central Hub</strong>'));

  // Step 3: transfer walk
  assert.equal(steps[3].title, 'Transfer walk');
  assert.ok(steps[3].desc.includes('140 m (2 min)'));
  assert.equal(steps[3].details, 'Continue on L2');

  // Step 4: board L2 (safe color, timetable source, destination falls back to toStop.name)
  assert.equal(steps[4].lineColor, '#0ea5e9');
  assert.ok(steps[4].desc.includes('<strong>Harbor Terminal</strong>'));
  assert.equal(steps[4].details, 'Departs 14:35 (Schedule)');

  // Step 5: plural ride (4 stops)
  assert.equal(steps[5].title, 'Ride 4 stops');
  assert.equal(steps[5].desc, '4 stops (12 min)');

  // Step 6: destination walk with escaped toName
  assert.equal(steps[6].title, 'Walk to destination');
  assert.ok(steps[6].desc.includes('<strong>Pier &lt;4&gt;</strong>'));
  assert.equal(steps[6].details, 'You have arrived');

  // Approximate walk labels + input fallbacks when walk fromName/toName omitted
  const approxItin = makeMultiLegItinerary({ approxWalks: true });
  delete approxItin.walkToFirstStop.fromName;
  delete approxItin.walkFromLastStop.toName;
  h.els.originInput.value = 'Typed Origin';
  h.els.destInput.value = 'Typed Dest';
  const approxSteps = h.app.buildGuideSteps(approxItin);
  assert.ok(approxSteps[0].desc.includes('<strong>Typed Origin</strong>'));
  assert.ok(approxSteps[0].details.includes('approx.'));
  assert.ok(approxSteps[3].desc.includes('approx.'));
  assert.ok(approxSteps[6].desc.includes('<strong>Typed Dest</strong>'));
  assert.ok(approxSteps[6].desc.includes('approx.'));

  // Short walks at/below threshold (<=15m origin/dest, <=10m transfer) are omitted
  const shortItin = makeMultiLegItinerary({ includeShortWalksOnly: true });
  const shortSteps = h.app.buildGuideSteps(shortItin);
  assert.deepEqual(
    Array.from(shortSteps, (s) => s.type),
    ['bus_board', 'bus_ride', 'bus_board', 'bus_ride']
  );

  // Three-leg, two-transfer itinerary reads transferWalks[lIdx] for each leg gap
  const threeLegItin = {
    legs: [
      { lineCode: 'R1', lineColor: '#00a0e3', fromStop: { name: 'Mataró', lat: 41.533, lon: 2.445 }, toStop: { name: 'Clot', lat: 41.409, lon: 2.187 }, stopsCount: 6, travelTimeMins: 28, departureTime: '08:10', isRealTime: true },
      { lineCode: 'L1', lineColor: '#e2001a', fromStop: { name: 'Clot L1', lat: 41.409, lon: 2.187 }, toStop: { name: 'Urquinaona', lat: 41.389, lon: 2.173 }, stopsCount: 4, travelTimeMins: 8, departureTime: '08:42', isRealTime: false },
      { lineCode: 'L2', lineColor: '#9b358b', fromStop: { name: 'Tetuan', lat: 41.394, lon: 2.175 }, toStop: { name: 'Universitat', lat: 41.385, lon: 2.163 }, stopsCount: 2, travelTimeMins: 5, departureTime: '08:55', isRealTime: false }
    ],
    transferWalk: { distanceMeters: 80, walkingMinutes: 1, to: [41.409, 2.187] },
    transferWalks: [
      { distanceMeters: 80, walkingMinutes: 1, to: [41.409, 2.187] },
      { distanceMeters: 260, walkingMinutes: 4, to: [41.394, 2.175] }
    ]
  };
  const threeLegSteps = h.app.buildGuideSteps(threeLegItin);
  const transferSteps = threeLegSteps.filter(s => s.type === 'transfer_walk');
  assert.equal(transferSteps.length, 2, 'renders 2 distinct transfer steps');
  assert.ok(transferSteps[0].desc.includes('80 m (1 min)') && transferSteps[0].desc.includes('Clot') && transferSteps[0].desc.includes('Clot L1'));
  assert.ok(transferSteps[1].desc.includes('260 m (4 min)') && transferSteps[1].desc.includes('Urquinaona') && transferSteps[1].desc.includes('Tetuan'));
  assert.deepEqual([...transferSteps[1].coord], [41.394, 2.175]);

  ok('buildGuideSteps handles multi-leg walks, transferWalks[], thresholds, singular/plural stops, escaping, and color sanitization');
}

async function testGuidedNavigationLifecycle() {
  const h = createPlannerHarness({ withModalFocusManager: true, reducedMotion: false });
  const fallbackBtn = h.dom.makeEl('button');
  h.dom.setQueryResult('.itinerary-card.active .btn-start-guided-nav, .btn-start-guided-nav', fallbackBtn);

  const itin = makeMultiLegItinerary({ includeShortWalksOnly: true }); // 4 steps
  h.app.currentItineraries = [itin];

  // Out-of-bounds index is a no-op
  h.app.startGuidedNavigation(5);
  assert.equal(h.modalOpenCalls.length, 0);
  assert.equal(h.app.guideSteps.length, 0);

  // Empty guideSteps renderCurrentGuideStep is a no-op
  h.app.renderCurrentGuideStep();
  assert.equal(h.panToCalls.length, 0);

  // Start guided navigation on index 0
  h.app.startGuidedNavigation(0);
  assert.equal(h.renderItineraryCalls.length, 1);
  assert.equal(h.app.currentGuideStepIdx, 0);
  assert.equal(h.app.guideSteps.length, 4);
  assert.equal(h.els.navCounter.textContent, 'Step 1 of 4');
  assert.equal(h.els.navFill.style.width, '25%');
  assert.equal(h.els.navPrevBtn.disabled, true);
  assert.ok(h.els.navNextBtn.innerHTML.includes('Next'));
  assert.ok(h.els.navBody.innerHTML.includes('nav-step-card'));
  assert.ok(h.els.navBody.innerHTML.includes('Board L1'));

  // Animated panTo when reduced motion is false
  assert.equal(h.panToCalls.length, 1);
  assert.deepEqual(h.panToCalls[0].latlng, [41.535, 2.441]);
  assert.deepEqual(h.panToCalls[0].opts, { animate: true, duration: 0.6 });

  // ModalFocusManager.open wired with initialFocus, onClose, fallbackFocus
  assert.equal(h.modalOpenCalls.length, 1);
  assert.equal(h.modalOpenCalls[0].modal, h.els.navGuideModal);
  assert.equal(h.modalOpenCalls[0].opts.initialFocus, h.els.navCloseBtn);
  assert.equal(h.modalOpenCalls[0].opts.fallbackFocus(), fallbackBtn);
  assert.equal(h.els.navGuideModal.classList.contains('active'), true);

  // prevGuideStep at index 0 is a no-op
  h.app.prevGuideStep();
  assert.equal(h.app.currentGuideStepIdx, 0);
  assert.equal(h.panToCalls.length, 1);

  // Enable reduced motion and advance through steps
  h.setReducedMotion(true);
  h.app.nextGuideStep();
  assert.equal(h.app.currentGuideStepIdx, 1);
  assert.equal(h.els.navCounter.textContent, 'Step 2 of 4');
  assert.equal(h.els.navFill.style.width, '50%');
  assert.equal(h.els.navPrevBtn.disabled, false);
  assert.equal(h.panToCalls.length, 2);
  assert.deepEqual(h.panToCalls[1].opts, { animate: false });

  // renderCurrentGuideStep(false) skips map panning
  h.app.renderCurrentGuideStep(false);
  assert.equal(h.panToCalls.length, 2);

  // prevGuideStep moves back to step 0
  h.app.prevGuideStep();
  assert.equal(h.app.currentGuideStepIdx, 0);
  assert.equal(h.els.navPrevBtn.disabled, true);

  // Advance to final step (index 3)
  h.app.nextGuideStep(); // 1
  h.app.nextGuideStep(); // 2
  h.app.nextGuideStep(); // 3 (last)
  assert.equal(h.app.currentGuideStepIdx, 3);
  assert.equal(h.els.navCounter.textContent, 'Step 4 of 4');
  assert.equal(h.els.navFill.style.width, '100%');
  assert.ok(h.els.navNextBtn.innerHTML.includes('Finish'));
  assert.equal(h.modalCloseCalls.length, 0);

  // Calling nextGuideStep on final step closes modal via ModalFocusManager.close
  h.app.nextGuideStep();
  assert.equal(h.modalCloseCalls.length, 1);
  assert.equal(h.modalCloseCalls[0], h.els.navGuideModal);
  assert.equal(h.els.navGuideModal.classList.contains('active'), false);

  // Triggering onClose hook from ModalFocusManager.open also calls closeGuidedNavigation
  h.modalOpenCalls[0].opts.onClose();
  assert.equal(h.modalCloseCalls.length, 2);

  // Fallback path when ModalFocusManager is absent
  const hNoFocus = createPlannerHarness({ withModalFocusManager: false });
  hNoFocus.app.currentItineraries = [itin];
  hNoFocus.app.startGuidedNavigation(0);
  assert.equal(hNoFocus.els.navGuideModal.classList.contains('active'), true);
  hNoFocus.app.closeGuidedNavigation();
  assert.equal(hNoFocus.els.navGuideModal.classList.contains('active'), false);

  ok('startGuidedNavigation, renderCurrentGuideStep, next/prevGuideStep, and closeGuidedNavigation cover focus hooks, reduced motion, and final-step close');
}

async function testCheckUrlParams() {
  // 1. Primary params with valid itin index
  const h1 = createPlannerHarness({ search: '?from=Station%20A&to=Hospital%20B&itin=2' });
  const calls1 = [];
  h1.app.runSearch = (idx) => calls1.push(idx);
  h1.app.checkUrlParams();
  assert.equal(h1.els.originInput.value, 'Station A');
  assert.equal(h1.els.destInput.value, 'Hospital B');
  assert.deepEqual(calls1, [2]);

  // 2. Alias params (origin/destination) and non-numeric itin -> defaults to 0
  const h2 = createPlannerHarness({ search: '?origin=Port&destination=Market&itin=abc' });
  const calls2 = [];
  h2.app.runSearch = (idx) => calls2.push(idx);
  h2.app.checkUrlParams();
  assert.equal(h2.els.originInput.value, 'Port');
  assert.equal(h2.els.destInput.value, 'Market');
  assert.deepEqual(calls2, [0]);

  // 3. Alias dest with missing itin
  const h3 = createPlannerHarness({ search: '?from=North&dest=South' });
  const calls3 = [];
  h3.app.runSearch = (idx) => calls3.push(idx);
  h3.app.checkUrlParams();
  assert.equal(h3.els.originInput.value, 'North');
  assert.equal(h3.els.destInput.value, 'South');
  assert.deepEqual(calls3, [0]);

  // 4. Partial params hydrate input without running search
  const h4 = createPlannerHarness({ search: '?from=OnlyOrigin' });
  const calls4 = [];
  h4.app.runSearch = (idx) => calls4.push(idx);
  h4.app.checkUrlParams();
  assert.equal(h4.els.originInput.value, 'OnlyOrigin');
  assert.equal(h4.els.destInput.value, '');
  assert.deepEqual(calls4, []);

  ok('checkUrlParams hydrates aliases, parses itin index, and skips search on partial params');
}

async function testMapPickModeAndMarkers() {
  const h = createPlannerHarness({ innerWidth: 640 }); // mobile width

  h.app.setMapPickMode('origin');
  assert.equal(h.app.mapPickMode, 'origin');
  assert.equal(h.els.pickOriginBtn.classList.contains('is-picking'), true);
  assert.equal(h.els.pickOriginBtn.getAttribute('aria-pressed'), 'true');
  assert.equal(h.els.pickDestBtn.classList.contains('is-picking'), false);
  assert.equal(h.els.pickDestBtn.getAttribute('aria-pressed'), 'false');
  assert.equal(h.els.planMapEl.classList.contains('is-map-picking'), true);
  assert.equal(h.els.pickBanner.hidden, false);
  assert.equal(h.els.pickDot.classList.contains('is-dest'), false);
  assert.equal(h.els.pickText.textContent, 'Tap map to pick origin');
  assert.equal(h.app.currentSheetState, 'peek');
  assert.equal(h.els.sidebarEl.classList.contains('sheet-peek'), true);
  h.timers.advanceBy(320);
  assert.equal(h.invalidateCalls.length, 1);

  h.app.setMapPickMode('dest');
  assert.equal(h.app.mapPickMode, 'dest');
  assert.equal(h.els.pickOriginBtn.classList.contains('is-picking'), false);
  assert.equal(h.els.pickDestBtn.classList.contains('is-picking'), true);
  assert.equal(h.els.pickDestBtn.getAttribute('aria-pressed'), 'true');
  assert.equal(h.els.pickDot.classList.contains('is-dest'), true);
  assert.equal(h.els.pickText.textContent, 'Tap map to pick destination');

  h.app.setMapPickMode(null);
  assert.equal(h.app.mapPickMode, null);
  assert.equal(h.els.pickDestBtn.classList.contains('is-picking'), false);
  assert.equal(h.els.planMapEl.classList.contains('is-map-picking'), false);
  assert.equal(h.els.pickBanner.hidden, true);

  // placePickMarker creates A/B pins and replaces old marker via removeLayer
  h.app.placePickMarker('origin', 41.531, 2.441);
  assert.equal(h.createdMarkers.length, 1);
  assert.deepEqual(h.createdMarkers[0].latlng, [41.531, 2.441]);
  assert.equal(h.createdMarkers[0].opts.zIndexOffset, 600);
  assert.ok(h.createdDivIcons[0].html.includes('>A<'));
  assert.equal(h.createdMarkers[0].addedTo, h.mockMap);
  const firstOriginMarker = h.app.mapPickMarkers.origin;

  h.app.placePickMarker('origin', 41.532, 2.442);
  assert.equal(h.removedLayers.length, 1);
  assert.equal(h.removedLayers[0], firstOriginMarker);
  assert.equal(h.createdMarkers.length, 2);

  h.app.placePickMarker('dest', 41.545, 2.455);
  assert.equal(h.createdMarkers.length, 3);
  assert.ok(h.createdDivIcons[2].html.includes('>B<'));

  // No-op when Leaflet is unavailable
  const hNoL = createPlannerHarness({ withLeaflet: false });
  hNoL.app.placePickMarker('origin', 41.531, 2.441);
  assert.equal(hNoL.app.mapPickMarkers.origin, null);

  ok('setMapPickMode and placePickMarker manage ARIA/banner/mobile sheet state and A/B pin replacement');
}

async function testHandleGpsLocation() {
  // 1. Missing navigator.geolocation shows inline field error (no blocking alert)
  const hNoGeo = createPlannerHarness({ geolocation: undefined });
  hNoGeo.app.handleGpsLocation();
  assert.deepEqual(hNoGeo.alerts, []);
  assert.equal(hNoGeo.els.originErr.hidden, false);
  assert.equal(hNoGeo.els.originErr.textContent, 'Geolocation is not available.');
  assert.equal(hNoGeo.els.originInput.getAttribute('aria-invalid'), 'true');

  // 2. Success path with nearby stop hydration and error clearing
  let geoSuccessCb = null;
  let geoOpts = null;
  const fetchDeferred = createDeferred();
  const requestedUrls = [];
  const hOk = createPlannerHarness({
    geolocation: {
      getCurrentPosition(onSuccess, _onErr, opts) {
        geoSuccessCb = onSuccess;
        geoOpts = opts;
      }
    },
    fetchImpl: (url) => {
      requestedUrls.push(url);
      return fetchDeferred.promise;
    }
  });
  hOk.app.setFieldError('page-planner-origin', 'page-planner-origin-error', 'Required');
  assert.equal(hOk.els.originErr.hidden, false);

  hOk.app.handleGpsLocation();
  assert.equal(hOk.els.gpsBtn.disabled, true);
  assert.ok(hOk.els.gpsBtn.innerHTML.includes('⏳'));
  assert.deepEqual({ ...geoOpts }, { timeout: 8000, enableHighAccuracy: true });

  // Re-clicking while disabled is ignored
  let secondCall = false;
  hOk.sandbox.navigator.geolocation.getCurrentPosition = () => { secondCall = true; };
  hOk.app.handleGpsLocation();
  assert.equal(secondCall, false);

  // Resolve geolocation then nearby stop fetch
  const geoPromise = geoSuccessCb({ coords: { latitude: 41.536, longitude: 2.442 } });
  assert.equal(hOk.els.originInput.dataset.lat, '41.536');
  assert.equal(hOk.els.originInput.dataset.lon, '2.442');
  assert.equal(requestedUrls[0], '/api/stops/nearby?lat=41.536&lon=2.442&departures=false&limit=1');

  fetchDeferred.resolve({
    ok: true,
    json: async () => ({ data: { stops: [{ id: 'STOP_12', name: 'Central Plaza' }] } })
  });
  await geoPromise;
  await flushMicrotasks();

  assert.equal(hOk.els.originInput.value, 'Central Plaza');
  assert.equal(hOk.els.originInput.dataset.stopId, 'STOP_12');
  assert.equal(hOk.els.originErr.hidden, true);
  assert.equal(hOk.els.originInput.getAttribute('aria-invalid'), null);
  assert.equal(hOk.els.gpsBtn.disabled, false);
  assert.equal(hOk.els.gpsBtn.innerHTML, '<span>GPS</span>');

  // 3. Stale-input guard: user edits origin while nearby fetch is pending
  let staleSuccessCb = null;
  const staleDeferred = createDeferred();
  const hStale = createPlannerHarness({
    geolocation: {
      getCurrentPosition(onSuccess) { staleSuccessCb = onSuccess; }
    },
    fetchImpl: () => staleDeferred.promise
  });
  hStale.els.originInput.value = 'Initial';
  hStale.app.handleGpsLocation();
  const staleRun = staleSuccessCb({ coords: { latitude: 41.537, longitude: 2.443 } });
  // User edits input before fetch resolves
  hStale.els.originInput.value = 'User Typed Stop';
  staleDeferred.resolve({
    ok: true,
    json: async () => ({ stops: [{ id: 'STOP_99', name: 'Should Not Overwrite' }] })
  });
  await staleRun;
  await flushMicrotasks();

  assert.equal(hStale.els.originInput.value, 'User Typed Stop');
  assert.equal(hStale.els.originInput.dataset.stopId, undefined);
  assert.equal(hStale.els.gpsBtn.disabled, false);

  // 4. Geolocation error callback shows inline field error and restores button
  let geoErrCb = null;
  const hErr = createPlannerHarness({
    geolocation: {
      getCurrentPosition(_onSuccess, onErr) { geoErrCb = onErr; }
    }
  });
  hErr.app.handleGpsLocation();
  assert.equal(hErr.els.gpsBtn.disabled, true);
  geoErrCb(new Error('denied'));
  assert.deepEqual(hErr.alerts, []);
  assert.equal(hErr.els.originErr.hidden, false);
  assert.equal(hErr.els.originErr.textContent, 'Could not determine your location.');
  assert.equal(hErr.els.originInput.getAttribute('aria-invalid'), 'true');
  assert.equal(hErr.els.gpsBtn.disabled, false);
  assert.equal(hErr.els.gpsBtn.innerHTML, '<span>GPS</span>');

  // 5. Fetch network error restores button cleanly
  let netSuccessCb = null;
  const hNet = createPlannerHarness({
    geolocation: {
      getCurrentPosition(onSuccess) { netSuccessCb = onSuccess; }
    },
    fetchImpl: async () => { throw new Error('offline'); }
  });
  hNet.app.handleGpsLocation();
  await netSuccessCb({ coords: { latitude: 41.538, longitude: 2.444 } });
  await flushMicrotasks();
  assert.equal(hNet.els.gpsBtn.disabled, false);

  ok('handleGpsLocation covers unavailable geolocation, nearby hydration, stale-input guard, and error recovery');
}

async function testFormattersAndFareHtml() {
  const h = createPlannerHarness({ lang: 'en' });

  // fmtMeters
  assert.equal(h.app.fmtMeters(123.6), '124 m');
  assert.equal(h.app.fmtMeters(0), '0 m');
  assert.equal(h.app.fmtMeters(null), '0 m');

  // fmtEuro
  const euroStr = h.app.fmtEuro(2.55);
  assert.ok(euroStr.includes('2.55') && euroStr.includes('€'));

  // fareHtml: empty when fare or cheapestSingle missing
  assert.equal(h.app.fareHtml(null), '');
  assert.equal(h.app.fareHtml({}), '');
  assert.equal(h.app.fareHtml({ fare: {} }), '');

  // fareHtml: full fare with perTripWithTen, zones, validFrom, needsRevalidation
  const fullFare = h.app.fareHtml({
    fare: {
      cheapestSingle: { price: 2.65 },
      perTripWithTen: { price: 1.25 },
      zones: { count: 1 },
      validFrom: '2026-01-15',
      needsRevalidation: true
    }
  });
  assert.ok(fullFare.includes('Single'));
  assert.ok(fullFare.includes('2.65'));
  assert.ok(fullFare.includes('T-casual'));
  assert.ok(fullFare.includes('1.25'));
  assert.ok(fullFare.includes('1 zone(s)'));
  assert.ok(fullFare.includes('15/01/2026'));
  assert.ok(fullFare.includes('(Revalidation required)'));

  // fareHtml: minimal fare without perTripWithTen/zones/revalidation
  const minFare = h.app.fareHtml({
    fare: {
      cheapestSingle: { price: 2.0 },
      validFrom: '2026-03-01',
      needsRevalidation: false
    }
  });
  assert.ok(minFare.includes('01/03/2026'));
  assert.ok(!minFare.includes('T-casual'));
  assert.ok(!minFare.includes('Revalidation'));

  // fmtKm
  assert.equal(h.app.fmtKm(4.26), '4.3');
  assert.equal(h.app.fmtKm(NaN), '3.5');
  assert.equal(h.app.fmtKm('unknown'), 'unknown');

  // fmtClock (Europe/Madrid timezone: 2026-06-15T12:05:00Z = 14:05 CEST)
  assert.equal(h.app.fmtClock(null), '--:--');
  assert.equal(h.app.fmtClock(''), '--:--');
  assert.equal(h.app.fmtClock('2026-06-15T12:05:00Z'), '14:05');

  // fmtCo2
  assert.equal(h.app.fmtCo2({ co2SavedGrams: 450.4 }), '~450 g');
  assert.equal(h.app.fmtCo2({ co2SavedGrams: 1540 }), '~1.5 kg');
  assert.equal(h.app.fmtCo2({ co2SavedGrams: 0, co2Formatted: '~220 g' }), '~220 g');
  assert.equal(h.app.fmtCo2({}), '~350 g');

  // fmtDepartureTime
  assert.equal(h.app.fmtDepartureTime(''), 'Soon');
  assert.equal(h.app.fmtDepartureTime(null), 'Soon');
  assert.equal(h.app.fmtDepartureTime('En breu'), 'Soon');
  assert.equal(h.app.fmtDepartureTime('14:20'), '14:20');

  ok('fareHtml and distance/currency/clock/CO2/departure formatters cover all branches');
}

async function testSafeUrl() {
  const h = createPlannerHarness();

  assert.equal(h.app.safeUrl('https://example.org/notice?a=1&b=2'), 'https://example.org/notice?a=1&amp;b=2');
  assert.equal(h.app.safeUrl('  http://example.org/info  '), 'http://example.org/info');
  assert.equal(h.app.safeUrl('/notices/line-1?q="x"'), '/notices/line-1?q=&quot;x&quot;');

  // Blocked schemes and protocol-relative URLs
  assert.equal(h.app.safeUrl('javascript:alert(1)'), '#');
  assert.equal(h.app.safeUrl('  JAVASCRIPT:void(0)'), '#');
  assert.equal(h.app.safeUrl('data:text/html,<script>alert(1)</script>'), '#');
  assert.equal(h.app.safeUrl('//evil.example/phish'), '#');
  assert.equal(h.app.safeUrl('relative/path'), '#');
  assert.equal(h.app.safeUrl(''), '#');
  assert.equal(h.app.safeUrl(null), '#');

  ok('safeUrl allows http(s) and same-site paths while blocking javascript:, data:, and protocol-relative URLs');
}

(async () => {
  console.log('🧪 Running offline PlannerPageApp guided navigation, hydration, GPS, and formatter tests...');
  await testBuildGuideSteps();
  await testGuidedNavigationLifecycle();
  await testCheckUrlParams();
  await testMapPickModeAndMarkers();
  await testHandleGpsLocation();
  await testFormattersAndFareHtml();
  await testSafeUrl();
  console.log('✅ All planner guided navigation and helper tests passed!');
})().catch((err) => {
  console.error('❌ Test failure:', err);
  process.exit(1);
});
