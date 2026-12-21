/**
 * test/plan_state_transitions_test.js
 *
 * Offline vm.runInContext tests for:
 *  - public/js/journeyControls.js (JourneyControls.record & JourneyControls.handle)
 *  - public/js/screens/planner/ (PlannerPageApp: setupAutocomplete, handleMapPickClick,
 *    runSearch, renderResultErrorView, refreshLiveDepartures, closeGuidedNavigation)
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
    pendingCount: () => timers.size,
    pendingDelays: () => Array.from(timers.values()).map((t) => t.delay)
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
      checked: false,
      hidden: false,
      scrollTop: 0,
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
      prepend(child) {
        child.parentNode = this;
        this.children.unshift(child);
        if (child.id) byId.set(child.id, child);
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
      click() {
        this.dispatchEvent({ type: 'click' });
      },
      closest() { return null; }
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
    querySelector() { return null; },
    querySelectorAll(selector) {
      if (selector === '[data-pref]') {
        return allElements.filter((el) => Object.prototype.hasOwnProperty.call(el.dataset, 'pref'));
      }
      return [];
    },
    addEventListener() {}
  };

  return { doc, makeEl, byId };
}

function createPlannerHarness({ fetchImpl, onLine = true, confirmImpl, promptImpl, withCombobox = true } = {}) {
  const dom = createPlannerDom();
  const timers = createFakeTimers();
  const announcements = [];
  const historyCalls = [];
  const consoleErrors = [];
  const storageMap = new Map();

  // Standard planner DOM elements
  const originInput = dom.makeEl('input', 'page-planner-origin');
  const destInput = dom.makeEl('input', 'page-planner-dest');
  const originErr = dom.makeEl('p', 'page-planner-origin-error');
  originErr.hidden = true;
  const destErr = dom.makeEl('p', 'page-planner-dest-error');
  destErr.hidden = true;
  const originDropdown = dom.makeEl('div', 'page-planner-origin-dropdown');
  const resultsEl = dom.makeEl('div', 'page-planner-results');
  const scrollHint = dom.makeEl('div', 'plan-scroll-hint');
  const searchBox = dom.makeEl('div', 'plan-search-box');
  const journeyRoot = dom.makeEl('section', 'journey-library');
  const keepTimeCheckbox = dom.makeEl('input', 'journey-keep-time');
  const walkSpeedInput = dom.makeEl('input', 'plan-walking-speed');
  walkSpeedInput.value = '80';
  const maxWalkInput = dom.makeEl('input', 'plan-max-walk');
  maxWalkInput.value = '2000';
  const dateInput = dom.makeEl('input', 'plan-date-val');
  const timeInput = dom.makeEl('input', 'plan-time-val');
  const btnTimeNow = dom.makeEl('button', 'btn-time-now');
  const btnTimeFuture = dom.makeEl('button', 'btn-time-future');
  const navGuideModal = dom.makeEl('div', 'nav-guide-modal');

  const prefFastest = dom.makeEl('button');
  prefFastest.dataset.pref = 'fastest';
  const prefLeastWalk = dom.makeEl('button');
  prefLeastWalk.dataset.pref = 'least_walking';
  const prefDirect = dom.makeEl('button');
  prefDirect.dataset.pref = 'direct_only';

  const comboboxEvents = [];
  const modalCloseCalls = [];

  const localStorage = {
    getItem: (k) => (storageMap.has(k) ? storageMap.get(k) : null),
    setItem: (k, v) => { storageMap.set(k, String(v)); },
    removeItem: (k) => { storageMap.delete(k); }
  };

  const i18nDict = {
    'plan.enterBothStops': 'Enter both origin and destination.',
    'plan.originRequired': 'Origin is required.',
    'plan.destRequired': 'Destination is required.',
    'plan.calculating': 'Calculating routes...',
    'plan.notFoundTitle': 'Stop not found',
    'plan.notFoundFallback': 'Could not match the requested stop.',
    'plan.notFoundHint': 'Try another stop name.',
    'plan.noRoutesTitle': 'No routes found',
    'plan.noRoutesFallback': 'No route available for this trip.',
    'plan.connectErrTitle': 'Connection error',
    'plan.connectErrDesc': 'Could not reach the planner.',
    'plan.offlineErrTitle': 'You are offline',
    'plan.offlineErrDesc': 'Reconnect to plan a route.',
    'plan.serverUnavailableTitle': 'Server unavailable',
    'plan.serverUnavailableDesc': 'The planner server did not respond.',
    'plan.httpError': 'HTTP error {status}',
    'plan.retryConn': 'Retry',
    'plan.announceResultsOne': 'Found {n} route.',
    'plan.announceResultsMany': 'Found {n} routes.',
    'plan.routesCount': '{n} routes',
    'plan.noStopsOrStreets': 'No matching stops or streets.',
    'plan.streetInCity': 'Street in {city}',
    'plan.streetBadge': 'Street',
    'plan.connectionLostAlert': 'Selected connection is no longer available.'
  };

  const sandbox = {
    console: {
      log() {},
      warn() {},
      error(...args) { consoleErrors.push(args.map(String).join(' ')); }
    },
    document: dom.doc,
    localStorage,
    navigator: { onLine },
    location: { pathname: '/plan', search: '', protocol: 'https:' },
    history: {
      replaceState(_state, _title, url) { historyCalls.push(url); }
    },
    innerWidth: 1280,
    confirm: confirmImpl || (() => true),
    prompt: promptImpl || (() => 'Renamed Trip'),
    AbortController,
    DOMException,
    Error,
    TypeError,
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
    fetch: fetchImpl || (async () => ({ ok: true, status: 200, json: async () => ({ success: true, itineraries: [] }) })),
    TransitUtils: {
      esc: (v) => String(v ?? '')
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;'),
      announceStatus(msg, priority) { announcements.push({ msg, priority }); },
      ModalFocusManager: {
        close(modal) {
          modalCloseCalls.push(modal);
          modal.classList.remove('active');
        }
      },
      attachCombobox: withCombobox
        ? ({ listbox }) => ({
            open(opts) {
              listbox.style.display = 'block';
              comboboxEvents.push({ type: 'open', opts });
            },
            close(opts) {
              listbox.style.display = 'none';
              comboboxEvents.push({ type: 'close', opts });
            }
          })
        : undefined
    },
    ArriboI18n: {
      lang: 'en',
      t(key, vars) {
        let str = i18nDict[key] || key;
        if (vars) {
          for (const [k, v] of Object.entries(vars)) str = str.replace(`{${k}}`, String(v));
        }
        return str;
      }
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);

  fl.runFilesInContext([fl.STORAGE_FILE, fl.JOURNEYS_FILE, fl.JOURNEY_CONTROLS_FILE], sandbox);
  fl.loadPlanner(sandbox);
  vm.runInContext('window.PlannerPageApp = PlannerPageApp;', sandbox);

  const clearItineraryCalls = [];
  const renderItinerariesCalls = [];
  const selectItineraryCalls = [];

  const app = Object.create(sandbox.PlannerPageApp.prototype);
  app.currentItineraries = [];
  app.activeItineraryIndex = 0;
  app.selectedPreference = 'fastest';
  app.timeMode = 'now';
  app.searchAbortController = null;
  app.searchGeneration = 0;
  app.pollTimer = null;
  app.lastSearchUrl = null;
  app.lastOriginStop = null;
  app.lastDestStop = null;
  app.lastResultView = null;
  app.currentSheetState = 'split';
  app.mapPickMode = null;
  app.mapPickMarkers = { origin: null, dest: null };
  app.mapController = {
    clearItinerary() { clearItineraryCalls.push(true); }
  };
  app.setSecondaryOptionsVisibility = () => {};
  app.toggleSearchForm = () => {};
  app.clearPickMarkers = () => {};
  app.startPolling = () => {};
  app.renderItineraries = (itins, orig, dest) => {
    renderItinerariesCalls.push({ itins, orig, dest });
    resultsEl.innerHTML = `<div class="itineraries-rendered">${itins.map((i) => i.id).join(',')}</div>`;
  };
  app.selectItinerary = (idx, fit) => {
    selectItineraryCalls.push({ idx, fit });
  };

  return {
    sandbox,
    dom,
    timers,
    app,
    announcements,
    historyCalls,
    consoleErrors,
    comboboxEvents,
    modalCloseCalls,
    clearItineraryCalls,
    renderItinerariesCalls,
    selectItineraryCalls,
    els: {
      originInput,
      destInput,
      originErr,
      destErr,
      originDropdown,
      resultsEl,
      scrollHint,
      searchBox,
      journeyRoot,
      keepTimeCheckbox,
      walkSpeedInput,
      maxWalkInput,
      dateInput,
      timeInput,
      btnTimeNow,
      btnTimeFuture,
      navGuideModal,
      prefFastest,
      prefLeastWalk,
      prefDirect
    }
  };
}

function clickButton(jc, btn) {
  jc.handle({ target: { closest: (sel) => (sel === 'button' ? btn : null) } });
}

function testJourneyControls() {
  console.log('\n1. JourneyControls (public/js/journeyControls.js)');

  let confirmAnswer = false;
  let confirmCount = 0;
  let promptAnswer = 'Commute Home';
  const h = createPlannerHarness({
    confirmImpl: () => { confirmCount++; return confirmAnswer; },
    promptImpl: () => promptAnswer
  });
  const { sandbox, dom, app, els } = h;

  let runSearchCount = 0;
  app.runSearch = () => { runSearchCount++; };

  // Wire planner-bindings.js-style time tab click handlers that trigger runSearch when both endpoints are filled
  const clickedTabs = [];
  for (const [btn, mode] of [[els.btnTimeNow, 'now'], [els.btnTimeFuture, 'future']]) {
    btn.addEventListener('click', () => {
      clickedTabs.push(mode);
      app.timeMode = mode;
      if (els.originInput.value.trim() && els.destInput.value.trim()) {
        app.runSearch();
      }
    });
  }

  const jc = new sandbox.JourneyControls(app);

  // 1a. Save with journey-keep-time OFF -> departureDate/departureTime are null
  els.originInput.value = 'Estacio Nord';
  els.originInput.dataset = { stopId: 'S10', lat: '41.531', lon: '2.441' };
  els.destInput.value = 'Hospital Central';
  els.destInput.dataset = { stopId: 'S20', lat: '41.551', lon: '2.431' };
  els.walkSpeedInput.value = '95';
  els.maxWalkInput.value = '1500';
  app.selectedPreference = 'least_walking';
  els.dateInput.value = '2026-12-20';
  els.timeInput.value = '09:15';
  els.keepTimeCheckbox.checked = false;

  const saveBtn = dom.makeEl('button');
  saveBtn.setAttribute('data-save', '');
  clickButton(jc, saveBtn);

  let saved = sandbox.TransitJourneys.listSaved();
  assert.equal(saved.length, 1);
  assert.equal(saved[0].departureDate, null, 'keep-time OFF omits departureDate');
  assert.equal(saved[0].departureTime, null, 'keep-time OFF omits departureTime');
  assert.equal(saved[0].walkingSpeed, 95);
  assert.equal(saved[0].maxWalkingDistance, 1500);
  assert.equal(saved[0].preference, 'least_walking');

  // 1b. Save with journey-keep-time ON -> captures departureDate & departureTime
  els.originInput.value = 'Parc Sud';
  els.originInput.dataset = { stopId: 'S30', lat: '41.520', lon: '2.450' };
  els.destInput.value = 'Campus Tech';
  els.destInput.dataset = { stopId: 'S40', lat: '41.535', lon: '2.460' };
  els.walkSpeedInput.value = '60';
  els.maxWalkInput.value = '900';
  app.selectedPreference = 'direct_only';
  els.keepTimeCheckbox.checked = true;
  clickButton(jc, saveBtn);
  assert.match(els.journeyRoot.innerHTML, /<div class="journey-library-actions\b[^>]*>.*id="journey-keep-time" checked.*<\/div>/, 'wraps journey controls in flex container and preserves keep-time checked state');

  saved = sandbox.TransitJourneys.listSaved();
  assert.equal(saved.length, 2);
  const futureJourney = saved[0];
  const nowJourney = saved[1];
  assert.equal(futureJourney.departureDate, '2026-12-20', 'keep-time ON captures departureDate');
  assert.equal(futureJourney.departureTime, '09:15', 'keep-time ON captures departureTime');

  // 1c. record() adds recent entry
  jc.record();
  assert.equal(sandbox.TransitJourneys.listRecent().length, 1);

  // 1d. Restore saved journey (with date/time) -> clears stale dataset, restores fields, clicks btn-time-future, triggers runSearch ONCE
  els.originInput.dataset = { stopId: 'STALE', direction: 'OldDir', customKey: 'removeMe' };
  els.destInput.dataset = { stopId: 'STALE2', extra: 'gone' };
  els.originInput.setAttribute('aria-invalid', 'true');
  els.originErr.hidden = false;
  els.dateInput.value = '';
  els.timeInput.value = '';
  runSearchCount = 0;
  clickedTabs.length = 0;

  const restoreFutureBtn = dom.makeEl('button');
  restoreFutureBtn.dataset.journey = futureJourney.id;
  restoreFutureBtn.dataset.saved = 'true';
  clickButton(jc, restoreFutureBtn);

  assert.equal(els.originInput.value, 'Parc Sud');
  assert.equal(els.originInput.dataset.stopId, 'S30');
  assert.equal(els.originInput.dataset.customKey, undefined, 'stale dataset attribute deleted');
  assert.equal(els.originInput.dataset.direction, undefined, 'stale direction attribute deleted');
  assert.equal(els.originInput.getAttribute('aria-invalid'), null, 'field error cleared on restore');
  assert.equal(els.originErr.hidden, true);
  assert.equal(els.destInput.value, 'Campus Tech');
  assert.equal(els.destInput.dataset.stopId, 'S40');
  assert.equal(els.destInput.dataset.extra, undefined);
  assert.equal(els.walkSpeedInput.value, 60);
  assert.equal(els.maxWalkInput.value, 900);
  assert.equal(app.selectedPreference, 'direct_only');
  assert.equal(els.prefDirect.classList.contains('active'), true);
  assert.equal(els.prefFastest.classList.contains('active'), false);
  assert.equal(els.dateInput.value, '2026-12-20');
  assert.equal(els.timeInput.value, '09:15');
  assert.deepEqual(clickedTabs, ['future'], 'clicks btn-time-future when departureDate/Time present');
  assert.equal(runSearchCount, 1, 'triggers runSearch exactly once (no double-trigger)');

  // 1e. Restore saved journey without date/time -> clicks btn-time-now, triggers runSearch ONCE
  runSearchCount = 0;
  clickedTabs.length = 0;
  const restoreNowBtn = dom.makeEl('button');
  restoreNowBtn.dataset.journey = nowJourney.id;
  restoreNowBtn.dataset.saved = 'true';
  clickButton(jc, restoreNowBtn);

  assert.equal(els.originInput.value, 'Estacio Nord');
  assert.equal(els.destInput.value, 'Hospital Central');
  assert.equal(app.selectedPreference, 'least_walking');
  assert.equal(els.prefLeastWalk.classList.contains('active'), true);
  assert.equal(els.prefDirect.classList.contains('active'), false);
  assert.deepEqual(clickedTabs, ['now'], 'clicks btn-time-now when departureDate/Time absent');
  assert.equal(runSearchCount, 1, 'triggers runSearch exactly once for now-mode restore');

  // 1f. Rename and remove
  const renameBtn = dom.makeEl('button');
  renameBtn.dataset.rename = nowJourney.id;
  promptAnswer = 'Morning Commute';
  clickButton(jc, renameBtn);
  assert.equal(
    sandbox.TransitJourneys.listSaved().find((j) => j.id === nowJourney.id).label,
    'Morning Commute'
  );

  const removeBtn = dom.makeEl('button');
  removeBtn.dataset.remove = nowJourney.id;
  clickButton(jc, removeBtn);
  assert.equal(sandbox.TransitJourneys.listSaved().length, 1);

  // 1g. data-clear cancelled vs confirmed
  const clearBtn = dom.makeEl('button');
  clearBtn.setAttribute('data-clear', '');
  confirmAnswer = false;
  clickButton(jc, clearBtn);
  assert.equal(confirmCount, 1);
  assert.equal(sandbox.TransitJourneys.listSaved().length, 1, 'cancelled clear preserves saved');
  assert.equal(sandbox.TransitJourneys.listRecent().length, 1, 'cancelled clear preserves recent');

  confirmAnswer = true;
  clickButton(jc, clearBtn);
  assert.equal(confirmCount, 2);
  assert.equal(sandbox.TransitJourneys.listSaved().length, 0, 'confirmed clear wipes saved');
  assert.equal(sandbox.TransitJourneys.listRecent().length, 0, 'confirmed clear wipes recent');

  ok('handles save (keep-time on/off), restore without double-search, rename, remove, and clear confirm');
}

async function testSetupAutocomplete() {
  console.log('\n2. PlannerPageApp.setupAutocomplete (public/js/screens/planner/planner-form.js)');

  const fetches = [];
  const h = createPlannerHarness({
    fetchImpl: (url, opts) => {
      const deferred = createDeferred();
      fetches.push({ url, signal: opts.signal, deferred });
      return deferred.promise;
    }
  });
  const { app, timers, els, comboboxEvents } = h;
  const input = els.originInput;
  const dropdown = els.originDropdown;

  app.setupAutocomplete(input, dropdown);

  // 2a. Short query (< 2 chars) clears dataset, empties dropdown, closes dropdown, schedules no fetch
  input.dataset = { stopId: 'S1', direction: 'North', lat: '41.5', lon: '2.4' };
  dropdown.innerHTML = '<div>stale</div>';
  input.value = 'M';
  input.dispatchEvent({ type: 'input' });

  assert.equal(input.dataset.stopId, undefined);
  assert.equal(input.dataset.direction, undefined);
  assert.equal(input.dataset.lat, undefined);
  assert.equal(input.dataset.lon, undefined);
  assert.equal(dropdown.innerHTML, '');
  assert.equal(dropdown.style.display, 'none');
  assert.equal(timers.pendingCount(), 0);
  assert.equal(fetches.length, 0);

  // 2b. 180 ms debounce cancellation on rapid typing
  input.value = 'Ma';
  input.dispatchEvent({ type: 'input' });
  assert.deepEqual(timers.pendingDelays(), [180]);
  timers.advanceBy(100);
  assert.equal(fetches.length, 0, 'no fetch at 100ms');

  input.value = 'Mat';
  input.dispatchEvent({ type: 'input' });
  timers.advanceBy(100);
  assert.equal(fetches.length, 0, 'previous 180ms debounce timer was cancelled');

  timers.advanceBy(80);
  assert.equal(fetches.length, 1, 'fetches once 180ms after latest keystroke');
  assert.equal(fetches[0].url, '/api/search/stops?q=Mat');
  assert.equal(fetches[0].signal.aborted, false);

  // 2c. Typing while fetch is in-flight aborts previous controller and suppresses stale response
  input.value = 'Mataro';
  input.dispatchEvent({ type: 'input' });
  assert.equal(fetches[0].signal.aborted, true, 'in-flight autocomplete request aborted on new input');

  // Even if the first fetch resolves anyway (stale response), it must be ignored
  fetches[0].deferred.resolve({
    ok: true,
    json: async () => ({ stops: [{ id: 'OLD', name: 'Stale Stop' }], streets: [] })
  });
  await flushMicrotasks();
  assert.equal(dropdown.innerHTML, '', 'stale query response suppressed by input value check');

  // Advance 180ms for 'Mataro' and resolve with stops + streets
  timers.advanceBy(180);
  assert.equal(fetches.length, 2);
  assert.equal(fetches[1].url, '/api/search/stops?q=Mataro');
  fetches[1].deferred.resolve({
    ok: true,
    json: async () => ({
      stops: [{ id: 'ST1', code: '101', name: 'Pl. Tereses', directionText: 'Centre', lat: 41.54, lon: 2.44 }],
      streets: [{ name: 'Carrer Synthetic 10', lat: 41.541, lon: 2.442, nearestStop: { id: 'ST1' } }]
    })
  });
  await flushMicrotasks();
  assert.match(dropdown.innerHTML, /Pl\. Tereses/);
  assert.match(dropdown.innerHTML, /Carrer Synthetic 10/);
  assert.equal(dropdown.style.display, 'block');
  assert.equal(comboboxEvents.at(-1).type, 'open');

  // 2d. Empty results render empty state message
  input.value = 'UnknownPlace';
  input.dispatchEvent({ type: 'input' });
  timers.advanceBy(180);
  fetches[2].deferred.resolve({
    ok: true,
    json: async () => ({ stops: [], streets: [] })
  });
  await flushMicrotasks();
  assert.match(dropdown.innerHTML, /No matching stops or streets\./);
  assert.equal(comboboxEvents.at(-1).opts.emptyMessage, 'No matching stops or streets.');

  // 2e. Non-AbortError closes dropdown; AbortError does not
  input.value = 'ErrQuery';
  input.dispatchEvent({ type: 'input' });
  timers.advanceBy(180);
  fetches[3].deferred.reject(new Error('network glitch'));
  await flushMicrotasks();
  assert.equal(dropdown.style.display, 'none', 'closes dropdown on non-AbortError');

  ok('debounces 180ms, aborts in-flight requests, and suppresses stale autocomplete responses');
}

async function testHandleMapPickClick() {
  console.log('\n3. PlannerPageApp.handleMapPickClick (public/js/screens/planner/planner-form.js)');

  const fetches = [];
  const h = createPlannerHarness({
    fetchImpl: (url) => {
      const deferred = createDeferred();
      fetches.push({ url, deferred });
      return deferred.promise;
    }
  });
  const { app, els } = h;
  let runSearchCount = 0;
  app.runSearch = () => { runSearchCount++; };

  // 3a. Ignored when mapPickMode is null
  app.mapPickMode = null;
  await app.handleMapPickClick({ latlng: { lat: 41.54, lng: 2.44 } });
  assert.equal(fetches.length, 0);

  // 3b. 60-meter stopId snapping: <= 60m snaps stopId
  app.mapPickMode = 'origin';
  const pickNear = app.handleMapPickClick({ latlng: { lat: 41.540001, lng: 2.440001 } });
  assert.equal(app.mapPickMode, null, 'exits mapPickMode immediately');
  assert.equal(els.originInput.dataset.lat, '41.540001');
  assert.equal(els.originInput.dataset.lon, '2.440001');
  assert.equal(fetches.length, 1);
  fetches[0].deferred.resolve({
    ok: true,
    json: async () => ({ stops: [{ id: 'SNAP_60', name: 'Stop Within 60m', distanceMeters: 60 }] })
  });
  await pickNear;
  assert.equal(els.originInput.value, 'Stop Within 60m');
  assert.equal(els.originInput.dataset.stopId, 'SNAP_60', 'snaps stopId when distanceMeters <= 60');
  assert.equal(runSearchCount, 0, 'does not runSearch while destination is empty');

  // 3c. > 60m updates name but does NOT snap stopId; triggers runSearch when both endpoints filled
  app.mapPickMode = 'dest';
  const pickFar = app.handleMapPickClick({ latlng: { lat: 41.550002, lng: 2.450002 } });
  fetches[1].deferred.resolve({
    ok: true,
    json: async () => ({ data: { stops: [{ id: 'NO_SNAP_61', name: 'Stop At 61m', distanceMeters: 61 }] } })
  });
  await pickFar;
  assert.equal(els.destInput.value, 'Stop At 61m');
  assert.equal(els.destInput.dataset.stopId, undefined, 'does not snap stopId when distanceMeters > 60');
  assert.equal(runSearchCount, 1, 'triggers runSearch once both endpoints are populated');

  // 3d. Reverse-lookup coordinate race guard: older lookup must not overwrite newer pick
  app.mapPickMode = 'origin';
  const pickOld = app.handleMapPickClick({ latlng: { lat: 41.541, lng: 2.441 } });
  app.mapPickMode = 'origin';
  const pickNew = app.handleMapPickClick({ latlng: { lat: 41.549, lng: 2.449 } });

  // Newer pick resolves first
  fetches[3].deferred.resolve({
    ok: true,
    json: async () => ({ stops: [{ id: 'NEW_STOP', name: 'Newer Stop', distanceMeters: 25 }] })
  });
  await pickNew;
  assert.equal(els.originInput.value, 'Newer Stop');
  assert.equal(els.originInput.dataset.stopId, 'NEW_STOP');

  // Older pick resolves late -> coordinate guard discards it
  fetches[2].deferred.resolve({
    ok: true,
    json: async () => ({ stops: [{ id: 'OLD_STOP', name: 'Stale Stop', distanceMeters: 10 }] })
  });
  await pickOld;
  assert.equal(els.originInput.value, 'Newer Stop', 'stale reverse-lookup did not overwrite value');
  assert.equal(els.originInput.dataset.stopId, 'NEW_STOP', 'stale reverse-lookup did not overwrite stopId');

  ok('enforces 60m stopId snapping and reverse-lookup coordinate race guard');
}

async function testRunSearchAndErrorViews() {
  console.log('\n4. PlannerPageApp.runSearch & renderResultErrorView (public/js/screens/planner/planner-results.js)');

  // 4a. searchGeneration race suppression & AbortController abort
  {
    const fetches = [];
    const h = createPlannerHarness({
      fetchImpl: (url, opts) => {
        const deferred = createDeferred();
        fetches.push({ url, signal: opts.signal, deferred });
        return deferred.promise;
      }
    });
    const { app, els, renderItinerariesCalls, selectItineraryCalls, historyCalls } = h;
    els.originInput.value = 'Origin A';
    els.destInput.value = 'Dest B';

    const p1 = app.runSearch(0);
    els.destInput.value = 'Dest C';
    const p2 = app.runSearch(0);

    assert.equal(fetches.length, 2);
    assert.equal(fetches[0].signal.aborted, true, 'first search AbortController aborted');
    assert.equal(app.searchGeneration, 2);

    // Resolve second search first
    fetches[1].deferred.resolve({
      ok: true,
      status: 200,
      json: async () => ({
        success: true,
        originStop: { name: 'Origin A' },
        destStop: { name: 'Dest C' },
        itineraries: [{ id: 'itin-latest' }]
      })
    });
    await p2;
    assert.deepEqual(app.currentItineraries, [{ id: 'itin-latest' }]);
    assert.equal(renderItinerariesCalls.length, 1);
    assert.equal(selectItineraryCalls.length, 1);
    assert.match(historyCalls.at(-1), /to=Dest%20C/);

    // Resolve first search late (bypassing abort) -> suppressed by searchGeneration
    fetches[0].deferred.resolve({
      ok: true,
      status: 200,
      json: async () => ({
        success: true,
        originStop: { name: 'Origin A' },
        destStop: { name: 'Dest B' },
        itineraries: [{ id: 'itin-stale' }]
      })
    });
    await p1;
    assert.deepEqual(app.currentItineraries, [{ id: 'itin-latest' }], 'stale search response discarded');
    assert.equal(renderItinerariesCalls.length, 1, 'renderItineraries not re-invoked for stale response');
    ok('aborts previous search and suppresses stale searchGeneration responses');
  }

  // 4b. not_found and no_routes views + mapController.clearItinerary cleanup
  {
    let responsePayload = null;
    const h = createPlannerHarness({
      fetchImpl: async () => ({
        ok: true,
        status: 200,
        json: async () => responsePayload
      })
    });
    const { app, els, clearItineraryCalls, announcements } = h;
    let recordedCount = 0;
    app.journeyControls = { record: () => { recordedCount++; } };
    els.originInput.value = 'Unknown Stop';
    els.destInput.value = 'Hospital';
    els.searchBox.classList.add('has-results');

    // not_found (success: false)
    responsePayload = { success: false, error: 'Origin stop could not be resolved' };
    await app.runSearch();
    assert.equal(app.lastResultView.kind, 'not_found');
    assert.equal(app.lastResultView.serverMessage, 'Origin stop could not be resolved');
    assert.match(els.resultsEl.innerHTML, /Stop not found/);
    assert.match(els.resultsEl.innerHTML, /Origin stop could not be resolved/);
    assert.equal(els.searchBox.classList.contains('has-results'), false);
    assert.equal(els.scrollHint.classList.contains('is-visible'), false);
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), false);
    assert.equal(els.scrollHint.style.display, undefined);
    assert.ok(clearItineraryCalls.length >= 2, 'clears map itinerary on start and not_found');
    assert.equal(recordedCount, 0, 'not_found does not record recent journey');
    assert.match(announcements.at(-1).msg, /Stop not found/);

    // no_routes (success: true, itineraries: [])
    clearItineraryCalls.length = 0;
    responsePayload = { success: true, itineraries: [], message: 'No buses running at this hour.' };
    await app.runSearch();
    assert.equal(app.lastResultView.kind, 'no_routes');
    assert.equal(els.scrollHint.classList.contains('is-visible'), false);
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), false);
    assert.match(els.resultsEl.innerHTML, /No routes found/);
    assert.match(els.resultsEl.innerHTML, /No buses running at this hour\./);
    assert.equal(recordedCount, 1, 'records recent journey before empty check');
    assert.ok(clearItineraryCalls.length >= 2, 'clears map itinerary on start and no_routes');
    ok('renders not_found and no_routes views and clears map itinerary');
  }

  // 4c. HTTP error payload parsing (JSON error vs raw HTTP status)
  {
    let nextRes = null;
    const h = createPlannerHarness({ fetchImpl: async () => nextRes });
    const { app, els, clearItineraryCalls } = h;
    els.originInput.value = 'Origin A';
    els.destInput.value = 'Dest B';

    // Non-OK with JSON { error }
    nextRes = { ok: false, status: 400, json: async () => ({ error: 'Invalid departure time' }) };
    await app.runSearch();
    assert.equal(app.lastResultView.kind, 'network_error');
    assert.equal(app.lastResultView.errKind, 'connect');
    assert.equal(app.lastResultView.httpStatus, null);
    assert.equal(app.lastResultView.serverMessage, 'Invalid departure time');
    assert.match(els.resultsEl.innerHTML, /Invalid departure time/);
    assert.match(els.resultsEl.innerHTML, /plan-retry-btn/);
    assert.ok(clearItineraryCalls.length >= 2);

    // Non-OK without JSON error (e.g. 502)
    nextRes = { ok: false, status: 502, json: async () => { throw new Error('not json'); } };
    await app.runSearch();
    assert.equal(app.lastResultView.errKind, 'http');
    assert.equal(app.lastResultView.httpStatus, 502);
    assert.match(els.resultsEl.innerHTML, /HTTP error 502/);
    ok('parses HTTP JSON error payloads and falls back to HTTP status view');
  }

  // 4d. Network error classification: offline and unavailable
  {
    let nextErr = null;
    const h = createPlannerHarness({
      fetchImpl: async () => { throw nextErr; }
    });
    const { sandbox, app, els, announcements, clearItineraryCalls } = h;
    els.originInput.value = 'Origin A';
    els.destInput.value = 'Dest B';

    // Offline
    sandbox.navigator.onLine = false;
    nextErr = new Error('network down');
    await app.runSearch();
    assert.equal(app.lastResultView.errKind, 'offline');
    assert.match(els.resultsEl.innerHTML, /You are offline/);
    assert.equal(announcements.at(-1).priority, 'assertive');
    assert.match(announcements.at(-1).msg, /You are offline/);
    assert.ok(clearItineraryCalls.length >= 2);

    // Server unavailable (online + TypeError mentioning fetch)
    sandbox.navigator.onLine = true;
    nextErr = new sandbox.TypeError('Failed to fetch');
    await app.runSearch();
    assert.equal(app.lastResultView.errKind, 'unavailable');
    assert.match(els.resultsEl.innerHTML, /Server unavailable/);
    assert.match(announcements.at(-1).msg, /Server unavailable/);
    assert.equal(els.scrollHint.classList.contains('is-visible'), false);
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), false);
    ok('classifies offline and server unavailable network errors with real error views');
  }

  // 4e. Scroll hint CSS state classes across multi-route, scroll-dismiss, re-search, single-route, and error states
  {
    let responseMode = 'multi';
    const h = createPlannerHarness({
      fetchImpl: async () => {
        if (responseMode === 'error') {
          throw new Error('boom');
        }
        if (responseMode === 'empty') {
          return { ok: true, status: 200, json: async () => ({ success: true, itineraries: [] }) };
        }
        const itineraries = responseMode === 'multi'
          ? [{ id: 'itin-1' }, { id: 'itin-2' }]
          : [{ id: 'itin-1' }];
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            originStop: { name: 'Rodalies' },
            destStop: { name: 'Hospital' },
            itineraries
          })
        };
      }
    });
    const { app, els } = h;
    app.bindEvents();
    els.originInput.value = 'Rodalies';
    els.destInput.value = 'Hospital';

    // Multi-route search shows scroll hint via class only
    responseMode = 'multi';
    await app.runSearch();
    assert.equal(els.scrollHint.classList.contains('is-visible'), true);
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), false);
    assert.equal(els.scrollHint.style.display, undefined);
    assert.equal(els.scrollHint.style.opacity, undefined);

    // Scrolling past 30px dismisses hint via class only
    els.resultsEl.scrollTop = 45;
    els.resultsEl.dispatchEvent({ type: 'scroll' });
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), true);
    assert.equal(els.scrollHint.style.opacity, undefined);

    // Subsequent multi-route search resets is-dismissed and keeps is-visible
    await app.runSearch();
    assert.equal(els.scrollHint.classList.contains('is-visible'), true);
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), false);

    // Single-route search hides scroll hint
    responseMode = 'single';
    await app.runSearch();
    assert.equal(els.scrollHint.classList.contains('is-visible'), false);
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), false);

    // Empty result hides scroll hint
    responseMode = 'empty';
    await app.runSearch();
    assert.equal(els.scrollHint.classList.contains('is-visible'), false);
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), false);

    // Network error hides scroll hint
    els.scrollHint.classList.add('is-visible', 'is-dismissed');
    responseMode = 'error';
    await app.runSearch();
    assert.equal(els.scrollHint.classList.contains('is-visible'), false);
    assert.equal(els.scrollHint.classList.contains('is-dismissed'), false);

    ok('toggles #plan-scroll-hint CSS classes across multi-route, scroll, single-route, empty, and error states');
  }
}

async function testRefreshLiveDepartures() {
  console.log('\n5. PlannerPageApp.refreshLiveDepartures (public/js/screens/planner/planner-polling.js)');

  const fetches = [];
  const h = createPlannerHarness({
    fetchImpl: (url, opts) => {
      const deferred = createDeferred();
      opts.signal.addEventListener('abort', () => {
        deferred.reject(new DOMException('Aborted', 'AbortError'));
      });
      fetches.push({ url, signal: opts.signal, deferred });
      return deferred.promise;
    }
  });
  const { sandbox, app, timers, els, renderItinerariesCalls, selectItineraryCalls, modalCloseCalls } = h;

  app.lastSearchUrl = '/api/mataro/plan?from=A&to=B';
  app.searchGeneration = 1;
  app.timeMode = 'now';
  app.currentItineraries = [{ id: 'trip-1' }, { id: 'trip-2' }];
  app.activeItineraryIndex = 1; // trip-2 selected

  // 5a. _pollInFlight re-entrancy blocking + normal refresh preserving selection
  const p1 = app.refreshLiveDepartures();
  assert.equal(app._pollInFlight, true);
  assert.equal(fetches.length, 1);

  // Second overlapping call must be blocked by _pollInFlight
  await app.refreshLiveDepartures();
  assert.equal(fetches.length, 1, 're-entrant poll blocked while _pollInFlight is true');

  fetches[0].deferred.resolve({
    ok: true,
    json: async () => ({
      success: true,
      itineraries: [{ id: 'trip-2' }, { id: 'trip-3' }]
    })
  });
  await p1;
  assert.equal(app._pollInFlight, false, '_pollInFlight reset in finally');
  assert.equal(timers.pendingCount(), 0, '10s abort timer cleared on completion');
  assert.equal(app.activeItineraryIndex, 0, 'tracks trip-2 to its new index');
  assert.equal(modalCloseCalls.length, 0, 'does not close guided navigation when trip still exists');
  assert.equal(els.resultsEl.children.length, 0, 'no connectionLost banner when trip still exists');
  assert.deepEqual(selectItineraryCalls.at(-1), { idx: 0, fit: false });

  // 5b. searchGeneration mismatch guard drops stale poll response
  const p2 = app.refreshLiveDepartures();
  assert.equal(fetches.length, 2);
  app.searchGeneration = 2; // Simulate a new search starting while poll is in-flight
  const rendersBefore = renderItinerariesCalls.length;
  fetches[1].deferred.resolve({
    ok: true,
    json: async () => ({
      success: true,
      itineraries: [{ id: 'stale-poll-trip' }]
    })
  });
  await p2;
  assert.equal(renderItinerariesCalls.length, rendersBefore, 'stale poll ignored on searchGeneration mismatch');
  assert.deepEqual(app.currentItineraries.map((i) => i.id), ['trip-2', 'trip-3']);

  // 5c. 10-second abort timeout cleanup
  const p3 = app.refreshLiveDepartures();
  assert.equal(fetches.length, 3);
  assert.deepEqual(timers.pendingDelays(), [10000], 'schedules 10000ms abort timeout');
  timers.advanceBy(9999);
  assert.equal(fetches[2].signal.aborted, false, 'does not abort before 10000ms');
  timers.advanceBy(1);
  assert.equal(fetches[2].signal.aborted, true, 'aborts poll at 10000ms');
  await p3;
  assert.equal(app._pollInFlight, false, '_pollInFlight reset after 10s abort');
  assert.equal(timers.pendingCount(), 0);

  // 5d. connectionLost tears down guided navigation and prepends plan-refresh-notice banner
  els.navGuideModal.classList.add('active');
  app.activeItineraryIndex = 0; // trip-2 selected
  const p4 = app.refreshLiveDepartures();
  assert.equal(fetches.length, 4);
  fetches[3].deferred.resolve({
    ok: true,
    json: async () => ({
      success: true,
      itineraries: [{ id: 'trip-99' }]
    })
  });
  await p4;
  assert.equal(modalCloseCalls.length, 1, 'closeGuidedNavigation invoked on connectionLost');
  assert.equal(els.navGuideModal.classList.contains('active'), false, 'nav-guide-modal closed');
  assert.equal(app.activeItineraryIndex, 0, 'resets activeItineraryIndex to 0');
  assert.equal(els.resultsEl.children.length, 1, 'prepends notice element to results');
  const notice = els.resultsEl.children[0];
  assert.equal(notice.className, 'plan-refresh-notice');
  assert.equal(notice.getAttribute('role'), 'status');
  assert.equal(notice.textContent, 'Selected connection is no longer available.');
  assert.deepEqual(selectItineraryCalls.at(-1), { idx: 0, fit: false });

  // 5e. Guard skips polling in future mode or offline
  app.timeMode = 'future';
  await app.refreshLiveDepartures();
  assert.equal(fetches.length, 4, 'skips poll when timeMode is future');

  app.timeMode = 'now';
  sandbox.navigator.onLine = false;
  await app.refreshLiveDepartures();
  assert.equal(fetches.length, 4, 'skips poll when offline');

  ok('blocks re-entrancy, guards searchGeneration, enforces 10s timeout, and tears down on connectionLost');
}

async function testInitSecondaryOptionsSync() {
  console.log('\n6. PlannerPageApp.init secondary options state synchronization');
  const h = createPlannerHarness();
  const { dom, sandbox } = h;

  const secondary = dom.makeEl('div', 'planner-secondary-options');
  secondary.classList.add('is-collapsed');
  const toggleBtn = dom.makeEl('button', 'btn-toggle-secondary-options');
  toggleBtn.classList.add('is-open');
  toggleBtn.setAttribute('aria-expanded', 'true');
  const toggleLabel = dom.makeEl('span', 'label-secondary-toggle');
  toggleLabel.textContent = 'Stale label';

  const locales = {
    en: {
      'plan.moreOptions': 'More options (Time, walking, trips)',
      'plan.lessOptions': 'Hide options'
    },
    ca: {
      'plan.moreOptions': 'Més opcions (Horari, a peu, trajectes)',
      'plan.lessOptions': 'Amagar opcions'
    }
  };
  let activeLang = 'en';
  sandbox.window.ArriboI18n = {
    get lang() { return activeLang; },
    t(key) { return (locales[activeLang] && locales[activeLang][key]) || key; }
  };
  sandbox.ArriboI18n = sandbox.window.ArriboI18n;
  sandbox.JourneyControls = function JourneyControls() {};
  sandbox.window.JourneyControls = sandbox.JourneyControls;
  sandbox.window.addEventListener = () => {};

  const app = Object.create(sandbox.PlannerPageApp.prototype);
  app.initTheme = () => {};
  app.initMap = () => {};
  app.bindEvents = () => {};
  app.checkUrlParams = () => {};
  app.handleVisibilityChange = () => {};

  // 6a. Collapsed initial markup syncs toggle button and English label
  await app.init();
  assert.equal(secondary.classList.contains('is-collapsed'), true, 'keeps is-collapsed');
  assert.equal(toggleBtn.classList.contains('is-open'), false, 'removes stale is-open on init');
  assert.equal(toggleBtn.getAttribute('aria-expanded'), 'false', 'sets aria-expanded="false" on init');
  assert.equal(toggleLabel.textContent, locales.en['plan.moreOptions'], 'sets English moreOptions label on init');

  // 6b. Catalan locale syncs Catalan label on init
  activeLang = 'ca';
  await app.init();
  assert.equal(toggleBtn.getAttribute('aria-expanded'), 'false', 'keeps aria-expanded="false" in Catalan');
  assert.equal(toggleLabel.textContent, locales.ca['plan.moreOptions'], 'sets Catalan moreOptions label on init');

  // 6c. Expanded markup syncs is-open, aria-expanded="true", and lessOptions label
  secondary.classList.remove('is-collapsed');
  await app.init();
  assert.equal(toggleBtn.classList.contains('is-open'), true, 'adds is-open when expanded');
  assert.equal(toggleBtn.getAttribute('aria-expanded'), 'true', 'sets aria-expanded="true" when expanded');
  assert.equal(toggleLabel.textContent, locales.ca['plan.lessOptions'], 'sets lessOptions label when expanded');

  ok('PlannerPageApp.init syncs aria-expanded, is-open, and localized toggle label');
}

async function testMobileOverlayCoordination() {
  console.log('\n6. Mobile overlay coordination (setMapPickMode, peek auto-expand, setSheetState refit)');

  const h = createPlannerHarness();
  const { sandbox, dom, timers, app, els } = h;
  sandbox.innerWidth = 360;
  const sessionMap = new Map();
  sandbox.sessionStorage = {
    getItem: (k) => (sessionMap.has(k) ? sessionMap.get(k) : null),
    setItem: (k, v) => { sessionMap.set(k, String(v)); },
    removeItem: (k) => { sessionMap.delete(k); }
  };

  const mapEl = dom.makeEl('div', 'plan-map');
  const banner = dom.makeEl('div', 'plan-map-pick-banner');
  banner.hidden = true;
  const locBadge = dom.makeEl('div', 'user-location-badge');
  locBadge.style.display = 'flex';

  let invalidateCount = 0;
  let fitCount = 0;
  let layoutCount = 0;
  app.mapController = {
    isItineraryMode: true,
    _lastLocHintState: 'denied',
    map: { invalidateSize() { invalidateCount++; } },
    fitItineraryBounds() { fitCount++; },
    layoutItineraryBadges() { layoutCount++; },
    clearItinerary() {}
  };

  // 6a. setMapPickMode suspends #user-location-badge and restores on exit if not dismissed
  app.setMapPickMode('origin');
  assert.equal(banner.hidden, false, 'map-pick banner visible');
  assert.equal(mapEl.classList.contains('is-map-picking'), true);
  assert.equal(locBadge.style.display, 'none', 'location badge suspended while picking origin');
  assert.equal(app.currentSheetState, 'peek', 'switches mobile sheet to peek while picking');

  // Switching directly to dest preserves restore flag
  app.setMapPickMode('dest');
  assert.equal(locBadge.style.display, 'none', 'location badge stays suspended when switching to dest');

  app.setMapPickMode(null);
  assert.equal(banner.hidden, true, 'map-pick banner hidden on cancel');
  assert.equal(locBadge.style.display, 'flex', 'location badge restored when map-pick ends');

  // If user dismissed location hint, do not restore it after map-pick
  sessionMap.set('arribo_loc_hint_dismissed', '1');
  app.setMapPickMode('origin');
  app.setMapPickMode(null);
  assert.equal(locBadge.style.display, 'none', 'location badge stays hidden when dismissed in sessionStorage');

  // 6b. Focusing origin input in peek mode on mobile auto-expands sheet to split
  app.setupAutocomplete(els.originInput, els.originDropdown);
  app.setSheetState('peek');
  assert.equal(app.currentSheetState, 'peek');
  els.originInput.dispatchEvent({ type: 'focus' });
  assert.equal(app.currentSheetState, 'split', 'focusing origin input in peek mode expands sheet to split');

  // 6c. setSheetState refits itinerary bounds and lays out badges after 320ms
  invalidateCount = 0;
  fitCount = 0;
  layoutCount = 0;
  app.setSheetState('peek');
  timers.advanceBy(320);
  assert.equal(invalidateCount, 1, 'invalidateSize called after 320ms');
  assert.equal(fitCount, 1, 'fitItineraryBounds called after invalidateSize');
  assert.equal(layoutCount, 1, 'layoutItineraryBadges called after invalidateSize');

  ok('coordinates location badge suspension, peek-to-split auto-expand, and sheet transition refit');
}

async function testArriveByModesAndLiveDelayCards() {
  console.log('\n7. Arrive-by scheduling, mode filters, saved strip visibility, stepper, live delays & multi-transfer cards');
  const fs = require('node:fs');
  const path = require('node:path');
  const planHtml = fs.readFileSync(path.join(__dirname, '..', 'public', 'plan.html'), 'utf8');
  const secStart = planHtml.indexOf('id="planner-secondary-options"');
  const secEnd = planHtml.indexOf('id="journey-library"');
  assert.ok(secStart > 0 && secEnd > secStart, 'planner-secondary-options precedes journey-library');
  const beforeSec = planHtml.slice(0, secStart);
  const insideSec = planHtml.slice(secStart, secEnd);
  assert.ok(beforeSec.includes('id="planner-time-tabs"'), 'scheduling bar is above #planner-secondary-options');
  assert.ok(beforeSec.includes('id="btn-time-arrive"'), 'Arrive by tab is in always-visible scheduling bar');
  assert.ok(beforeSec.includes('id="planner-modes-group"'), 'mode filter pills are above #planner-secondary-options');
  assert.ok(insideSec.includes('id="plan-walking-speed"') && insideSec.includes('id="plan-max-walk"'), 'walking settings remain inside #planner-secondary-options');
  assert.ok(!insideSec.includes('id="journey-library"'), '#journey-library is outside #planner-secondary-options');

  const h = createPlannerHarness();
  const { dom, app, els } = h;
  delete app.renderItineraries;
  h.sandbox.window.TransitUtils.safeCssColor = (c, fb = '#0055a5') => c || fb;
  h.sandbox.window.TransitUtils.isLightColor = () => false;
  const origT = h.sandbox.window.ArriboI18n.t;
  const extraI18n = {
    'plan.leaveInMins': 'Leave in {n} min',
    'plan.delayMins': '{sign}{n} min',
    'plan.transferWalkTo': 'Walk to {stop} ({min} min · {dist})'
  };
  h.sandbox.window.ArriboI18n.t = (key, vars) => {
    if (extraI18n[key]) {
      let str = extraI18n[key];
      if (vars) {
        for (const [k, v] of Object.entries(vars)) str = str.replace(`{${k}}`, String(v));
      }
      return str;
    }
    return origT(key, vars);
  };
  const timeVal = dom.makeEl('input', 'plan-time-val');
  timeVal.value = '09:00';
  const dateVal = dom.makeEl('input', 'plan-date-val');
  dateVal.value = '2026-05-12';
  const timeInputs = dom.makeEl('div', 'planner-time-inputs');

  let secondaryHideCalls = 0;
  app.setSecondaryOptionsVisibility = (v) => { if (!v) secondaryHideCalls++; };
  els.originInput.value = 'Mataró';
  els.destInput.value = 'Barcelona';
  app.timeMode = 'arrive_by';
  app.selectedModes = new Set(['bus', 'rail']);

  const fetchedUrls = [];
  h.sandbox.window.TransitRequest = class {
    cancel() {}
    async json(url) {
      fetchedUrls.push(url);
      if (fetchedUrls.length === 1) {
        return { success: true, itineraries: [], message: 'Cap ruta' };
      }
      return {
        success: true,
        originStop: { name: 'Mataró' },
        destStop: { name: 'Universitat' },
        itineraries: [{
          id: 'r1',
          type: 'transfer',
          totalDurationMins: 48,
          arrivalAt: '2026-05-12T06:55:00.000Z',
          requestedDepartureAt: '2026-05-12T06:07:00.000Z',
          walkingMinutes: 6,
          waitMinutes: 4,
          rideMinutes: 38,
          isRealTime: true,
          isFutureSchedule: false,
          nextDepartureMins: 14,
          walkToFirstStop: { walkingMinutes: 4, distanceMeters: 300, fromName: 'Casa' },
          transferWalk: { distanceMeters: 90, walkingMinutes: 2 },
          transferWalks: [null, { distanceMeters: 260, walkingMinutes: 4, fromName: 'Urquinaona', toName: 'Tetuan' }],
          legs: [
            { lineCode: 'R1', lineColor: '#00a0e3', fromStop: { name: 'Mataró' }, toStop: { name: 'Clot' }, departureTime: '08:14', scheduledDepartureTime: '08:10', delayMinutes: 4, isRealTime: true, nextDepartureMins: 14, boardAt: '2026-05-12T06:14:00.000Z', stopsCount: 6, travelTimeMins: 28 },
            { lineCode: 'L1', lineColor: '#e2001a', fromStop: { name: 'Clot L1' }, toStop: { name: 'Urquinaona' }, departureTime: '08:44', isRealTime: false, stopsCount: 4, travelTimeMins: 6 },
            { lineCode: 'L2', lineColor: '#9b358b', fromStop: { name: 'Tetuan' }, toStop: { name: 'Universitat' }, departureTime: '08:52', isRealTime: false, stopsCount: 2, travelTimeMins: 4 }
          ]
        }]
      };
    }
  };
  h.sandbox.TransitRequest = h.sandbox.window.TransitRequest;

  // 7a. no_routes does not collapse secondary options and passes arrive_by + modes
  await app.runSearch();
  assert.equal(secondaryHideCalls, 0, 'runSearch never collapses secondary options on start or no_routes');
  assert.ok(fetchedUrls[0].includes('timeMode=arrive_by'), 'sends timeMode=arrive_by');
  assert.ok(fetchedUrls[0].includes('arrivalTime=09%3A00'), 'sends arrivalTime');
  assert.ok(fetchedUrls[0].includes('arrivalDate=2026-05-12'), 'sends arrivalDate');
  assert.ok(fetchedUrls[0].includes('modes=bus%2Crail'), 'sends filtered modes');

  // 7b. Live itinerary card renders Earlier/Later buttons, Leave-in-X-min, delayMinutes + scheduledDepartureTime, and transferWalks[lIdx-1]
  app.timeMode = 'now';
  await app.runSearch();
  assert.equal(secondaryHideCalls, 0, 'runSearch never collapses secondary options on success');
  const html = h.sandbox.document.getElementById('page-planner-results').innerHTML;
  assert.ok(html.includes('id="btn-plan-earlier"') && html.includes('id="btn-plan-later"'), 'renders Earlier and Later buttons');
  assert.ok(html.includes('planner-leave-countdown') && html.includes('10'), 'renders Leave-in-10-min countdown (14 wait - 4 walk)');
  assert.ok(html.includes('planner-delay-badge is-delayed') && html.includes('+4'), 'renders +4 min live delay badge');
  assert.ok(html.includes('planner-sched-compare') && html.includes('08:10'), 'renders scheduledDepartureTime comparison');
  assert.ok(html.includes('260 m') && !html.includes('90 m'), 'uses transferWalks[1] (260 m) and skips null transferWalks[0] instead of repeating transferWalk (90 m)');

  // 7c. stepTimeWindow shifts time inputs and triggers a fresh search
  const beforeStepCount = fetchedUrls.length;
  app.stepTimeWindow('later');
  assert.equal(app.timeMode, 'future', 'stepping later from now switches to future depart_at');
  assert.equal(timeInputs.style.display, 'block', 'shows time inputs after stepping');
  assert.equal(fetchedUrls.length, beforeStepCount + 1, 'triggers a fresh search on Later click');

  ok('verifies top-level scheduling/modes/saved strip, arrive-by & modes query params, stepper, live delays, leave-in countdown, and transferWalks[]');
}

(async () => {
  console.log('🧪 Testing journeyControls.js and public/js/screens/planner/ state transitions offline...');
  testJourneyControls();
  await testSetupAutocomplete();
  await testHandleMapPickClick();
  await testRunSearchAndErrorViews();
  await testRefreshLiveDepartures();
  await testInitSecondaryOptionsSync();

  await testMobileOverlayCoordination();
  await testArriveByModesAndLiveDelayCards();
  console.log('\n✅ All planner state transition tests passed.');
})().catch((err) => {
  console.error('\n❌ plan_state_transitions_test failed:', err);
  process.exitCode = 1;
});
