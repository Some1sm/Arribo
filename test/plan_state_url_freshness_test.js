'use strict';

/**
 * test/plan_state_url_freshness_test.js
 *
 * Offline VM unit tests for public/js/screens/planner/planner-state.js and its
 * integration with planner-core, planner-results, planner-polling, and planner-guide:
 *  1. Full URL round-trip serialization & hydration (coords incl. 0, pref, timeMode, walk, itin)
 *  2. Stop handoff hydration (?from&fromId&fromLat&fromLon) focusing #page-planner-dest
 *  3. selectItinerary syncing active itin index to history.replaceState
 *  4. Live-tracking deep-link generation on itinerary legs and guided bus_board steps,
 *     plus non-interference with card selection delegation
 *  5. Freshness state transitions: future mode omits .planner-live-dot; poll failure marks
 *     header and per-card badges .is-stale with timestamp; offline marks .is-offline;
 *     subsequent successful poll restores live state; AbortError does not mark stale.
 */

const assert = require('node:assert/strict');
const { createPlannerDomHarness } = require('./helpers/plannerDomHarness.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function makeTestItinerary(id = 'it-1', overrides = {}) {
  return {
    id,
    type: 'direct',
    totalDurationMins: 16,
    arrivalAt: '2026-05-15T09:23:00.000Z',
    waitMinutes: 4,
    walkingMinutes: 2,
    rideMinutes: 10,
    isRealTime: true,
    notices: [],
    legs: [
      {
        lineId: '1',
        lineCode: 'L1',
        lineColor: '#e11d48',
        direction: 0,
        destination: 'Hospital de Mataró',
        fromStop: { id: 'STOP_101', name: 'Estació Rodalies', lat: 41.534, lon: 2.444 },
        toStop: { id: 'STOP_205', name: 'Hospital de Mataró', lat: 41.552, lon: 2.431 },
        stopsCount: 5,
        travelTimeMins: 10,
        departureTime: '09:11',
        nextDepartureMins: 4,
        isRealTime: true
      }
    ],
    ...overrides
  };
}

function attachPlannerExtraControls(harness) {
  const { createElement, elements } = harness;
  const walkSpeed = createElement('select', { id: 'plan-walking-speed', value: '80' });
  const maxWalk = createElement('input', { id: 'plan-max-walk', value: '2000' });
  elements.secondaryOptions.appendChild(walkSpeed);
  elements.secondaryOptions.appendChild(maxWalk);

  const guideBody = createElement('div', { id: 'nav-guide-body' });
  const guideCounter = createElement('span', { id: 'nav-guide-step-counter' });
  const guideFill = createElement('div', { id: 'nav-guide-progress-fill' });
  elements.guideModal.appendChild(guideBody);
  elements.guideModal.appendChild(guideCounter);
  elements.guideModal.appendChild(guideFill);

  const historyUrls = [];
  harness.window.location.pathname = '/plan';
  harness.window.navigator = { onLine: true };
  harness.window.history = {
    replaceState(_state, _title, url) {
      historyUrls.push(String(url));
    }
  };
  harness.window.TransitUtils.esc = s => String(s ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
  harness.window.TransitUtils.safeCssColor = (c, fb = '#3b82f6') => c || fb;

  return { walkSpeed, maxWalk, guideBody, historyUrls };
}

function createApp(harness) {
  const app = Object.create(harness.PlannerPageApp.prototype);
  app.mapController = null;
  app.currentItineraries = [];
  app.activeItineraryIndex = 0;
  app.selectedPreference = 'fastest';
  app.timeMode = 'now';
  app.guideSteps = [];
  app.currentGuideStepIdx = 0;
  app.currentSheetState = 'split';
  app.mapPickMode = null;
  app.lastOriginStop = null;
  app.lastDestStop = null;
  app.lastResultView = null;
  app._lastPlanFetchAt = null;
  app._lastInteractionAt = null;
  app._lastRenderedFingerprint = null;
  app._pollStale = false;
  app.freshnessState = 'live';
  app.searchGeneration = 1;
  return app;
}

console.log('Planner URL State, Deep Links & Freshness Suite');

// ============================================================================
// 1. URL round-trip serialization & hydration (incl. zero coords, future mode)
// ============================================================================
{
  const h1 = createPlannerDomHarness();
  const { walkSpeed, maxWalk, historyUrls } = attachPlannerExtraControls(h1);
  const app1 = createApp(h1);

  h1.elements.originInput.value = 'Estació Rodalies';
  h1.elements.originInput.dataset.stopId = 'STOP_101';
  h1.elements.originInput.dataset.lat = '0';
  h1.elements.originInput.dataset.lon = '2.444';

  h1.elements.destInput.value = 'Hospital de Mataró';
  h1.elements.destInput.dataset.stopId = 'STOP_205';
  h1.elements.destInput.dataset.lat = '41.552';
  h1.elements.destInput.dataset.lon = '0';

  app1.selectedPreference = 'least_walking';
  app1.timeMode = 'future';
  h1.elements.timeInputVal.value = '14:30';
  h1.elements.dateInputVal.value = '2026-06-10';
  walkSpeed.value = '50';
  maxWalk.value = '1200';

  const serialized = app1.syncPlannerUrl(2);
  assert.equal(historyUrls.at(-1), serialized);
  assert.ok(serialized.startsWith('/plan?'), 'serialized URL starts with pathname');
  assert.ok(serialized.includes('from=Estaci%C3%B3%20Rodalies'), 'encodes origin with %20');
  assert.ok(serialized.includes('fromId=STOP_101'));
  assert.ok(serialized.includes('fromLat=0&fromLon=2.444'), 'preserves zero origin latitude');
  assert.ok(serialized.includes('toId=STOP_205'));
  assert.ok(serialized.includes('toLat=41.552&toLon=0'), 'preserves zero dest longitude');
  assert.ok(serialized.includes('pref=least_walking'));
  assert.ok(serialized.includes('timeMode=future'));
  assert.ok(serialized.includes('time=14%3A30'));
  assert.ok(serialized.includes('date=2026-06-10'));
  assert.ok(serialized.includes('walkSpeed=50'));
  assert.ok(serialized.includes('maxWalk=1200'));
  assert.ok(serialized.includes('itin=2'));

  // Reload into a fresh harness using the serialized query string
  const query = serialized.slice(serialized.indexOf('?'));
  const h2 = createPlannerDomHarness({ search: query });
  const { walkSpeed: ws2, maxWalk: mw2 } = attachPlannerExtraControls(h2);
  const app2 = createApp(h2);
  const searchCalls = [];
  app2.runSearch = (idx) => searchCalls.push(idx);

  app2.checkUrlParams();

  assert.equal(h2.elements.originInput.value, 'Estació Rodalies');
  assert.equal(h2.elements.originInput.dataset.stopId, 'STOP_101');
  assert.equal(h2.elements.originInput.dataset.lat, '0');
  assert.equal(h2.elements.originInput.dataset.lon, '2.444');
  assert.equal(h2.elements.destInput.value, 'Hospital de Mataró');
  assert.equal(h2.elements.destInput.dataset.stopId, 'STOP_205');
  assert.equal(h2.elements.destInput.dataset.lat, '41.552');
  assert.equal(h2.elements.destInput.dataset.lon, '0');
  assert.equal(app2.selectedPreference, 'least_walking');
  assert.equal(h2.elements.prefLeastWalk.classList.contains('active'), true);
  assert.equal(h2.elements.prefLeastWalk.getAttribute('aria-pressed'), 'true');
  assert.equal(h2.elements.prefFastest.classList.contains('active'), false);
  assert.equal(app2.timeMode, 'future');
  assert.equal(h2.elements.btnTimeFuture.classList.contains('active'), true);
  assert.equal(h2.elements.btnTimeNow.classList.contains('active'), false);
  assert.equal(h2.elements.timeInputs.style.display, 'block');
  assert.equal(h2.elements.timeInputVal.value, '14:30');
  assert.equal(h2.elements.dateInputVal.value, '2026-06-10');
  assert.equal(ws2.value, '50');
  assert.equal(mw2.value, '1200');
  assert.deepEqual(searchCalls, [2], 'checkUrlParams runs search with restored itin index');

  ok('URL round-trip serialization and hydration restore endpoints, zero coords, pref, schedule, walk limits, and itin');
}

// ============================================================================
// 2. Stop handoff hydration (?from&fromId&fromLat&fromLon) focuses destination
// ============================================================================
{
  const h = createPlannerDomHarness({
    search: '?from=Pla%C3%A7a%20de%20les%20Tereses&fromId=105&fromLat=41.5398&fromLon=2.4442'
  });
  attachPlannerExtraControls(h);
  const app = createApp(h);
  const searchCalls = [];
  app.runSearch = (idx) => searchCalls.push(idx);

  app.checkUrlParams();

  assert.equal(h.elements.originInput.value, 'Plaça de les Tereses');
  assert.equal(h.elements.originInput.dataset.stopId, '105');
  assert.equal(h.elements.originInput.dataset.lat, '41.5398');
  assert.equal(h.elements.originInput.dataset.lon, '2.4442');
  assert.equal(h.elements.destInput.focusCount, 1, 'focuses #page-planner-dest when only origin is set');
  assert.equal(h.document.activeElement, h.elements.destInput);
  assert.deepEqual(searchCalls, [], 'does not run search when destination is missing');

  ok('stop handoff URL hydrates origin metadata and focuses #page-planner-dest');
}

// ============================================================================
// 3. selectItinerary syncs active itin index into history.replaceState
// ============================================================================
{
  const h = createPlannerDomHarness();
  const { historyUrls } = attachPlannerExtraControls(h);
  const app = createApp(h);
  h.elements.originInput.value = 'Origen A';
  h.elements.destInput.value = 'Destí B';
  app.currentItineraries = [makeTestItinerary('it-0'), makeTestItinerary('it-1')];

  app.selectItinerary(1, false);
  assert.equal(app.activeItineraryIndex, 1);
  assert.ok(historyUrls.at(-1).includes('itin=1'), 'selectItinerary persists itin=1 in URL');

  app.selectItinerary(0, false);
  assert.ok(historyUrls.at(-1).includes('itin=0'), 'selectItinerary persists itin=0 in URL');

  ok('selectItinerary syncs active itinerary index to history.replaceState');
}

// ============================================================================
// 4. Live-tracking deep links on itinerary legs and guided bus_board steps
// ============================================================================
{
  const h = createPlannerDomHarness();
  const { guideBody } = attachPlannerExtraControls(h);
  const app = createApp(h);

  const itin = makeTestItinerary('it-deep');
  assert.equal(app.buildLiveTrackerUrl(itin.legs[0]), '/?line=1&dir=0&stop=STOP_101', 'preserves direction 0');
  assert.equal(app.buildLiveTrackerUrl(null), '');

  app.currentItineraries = [itin];
  app.renderItineraries([itin], { name: 'Estació Rodalies' }, { name: 'Hospital de Mataró' });
  const resultsHtml = h.elements.resultsArea.innerHTML;
  assert.ok(
    resultsHtml.includes('href="/?line=1&amp;dir=0&amp;stop=STOP_101"'),
    'renderItineraries renders escaped live-tracking deep link on transit leg'
  );
  assert.ok(resultsHtml.includes('data-planner-live-link'));

  // Guided navigation boarding step includes live-tracking link
  app.guideSteps = app.buildGuideSteps(itin);
  const boardStepIdx = app.guideSteps.findIndex(s => s.type === 'bus_board');
  assert.ok(boardStepIdx >= 0, 'buildGuideSteps creates bus_board step');
  assert.equal(app.guideSteps[boardStepIdx].liveUrl, '/?line=1&dir=0&stop=STOP_101');

  app.currentGuideStepIdx = boardStepIdx;
  app.renderCurrentGuideStep(false);
  assert.ok(
    guideBody.innerHTML.includes('href="/?line=1&amp;dir=0&amp;stop=STOP_101"'),
    'renderCurrentGuideStep renders live-tracking link on bus_board step'
  );

  // Clicking an <a> link inside an itinerary card must not trigger selectItinerary
  const selectCalls = [];
  app.selectItinerary = idx => selectCalls.push(idx);
  app.setupAutocomplete = () => {};
  app.bindEvents();
  const card = h.createElement('div', { classes: ['planner-itinerary-card'], attrs: { 'data-itinerary-index': '0' } });
  const liveLink = h.createElement('a', { classes: ['planner-leg-live-link'], attrs: { href: '/?line=1&dir=0&stop=STOP_101' } });
  card.appendChild(liveLink);
  h.elements.resultsArea.appendChild(card);
  h.dispatch(liveLink, 'click');
  assert.deepEqual(selectCalls, [], 'clicking live-tracking link inside card does not trigger selectItinerary');

  ok('itinerary legs and guided bus_board steps emit live-tracking deep links without hijacking card clicks');
}

// ============================================================================
// 5. Freshness states: future mode, poll failure -> stale, offline, recovery
// ============================================================================
(async () => {
  const h = createPlannerDomHarness();
  attachPlannerExtraControls(h);
  const app = createApp(h);
  const itin = makeTestItinerary('it-live');

  // 5a. Future mode renders ZERO .planner-live-dot in header or cards
  app.timeMode = 'future';
  app.renderItineraries([itin], { name: 'Estació Rodalies' }, { name: 'Hospital de Mataró' });
  assert.equal(
    h.elements.resultsArea.innerHTML.includes('planner-live-dot'),
    false,
    'future mode must render no .planner-live-dot in header or cards'
  );

  // 5b. Live mode renders header dot + card live badge/dot hooks
  app.timeMode = 'now';
  app._lastPlanFetchAt = h.getNowMs();
  app.renderItineraries([itin], { name: 'Estació Rodalies' }, { name: 'Hospital de Mataró' });
  assert.ok(h.elements.resultsArea.innerHTML.includes('data-planner-status-dot'));
  assert.ok(h.elements.resultsArea.innerHTML.includes('data-planner-live-badge'));
  assert.ok(h.elements.resultsArea.innerHTML.includes('data-planner-live-dot'));

  // Build live DOM elements for updateConnectivityStatus assertions
  const statusDot = h.createElement('span', { classes: ['planner-live-dot'], attrs: { 'data-planner-status-dot': '' } });
  const statusLabel = h.createElement('span', { attrs: { 'data-planner-status-label': '' } });
  const statusUpdated = h.createElement('span', { classes: ['planner-status-updated'], attrs: { 'data-planner-status-updated': '' }, hidden: true });
  const cardBadge = h.createElement('span', { classes: ['planner-status-badge', 'is-live'], attrs: { 'data-planner-live-badge': '' } });
  const cardDot = h.createElement('span', { classes: ['planner-live-dot'], attrs: { 'data-planner-live-dot': '' } });
  h.elements.resultsArea.appendChild(statusDot);
  h.elements.resultsArea.appendChild(statusLabel);
  h.elements.resultsArea.appendChild(statusUpdated);
  h.elements.resultsArea.appendChild(cardBadge);
  h.elements.resultsArea.appendChild(cardDot);

  app.currentItineraries = [itin];
  app.lastSearchUrl = '/api/mataro/plan?from=A&to=B';
  app.startPolling = () => {};

  // 5c. Poll AbortError does NOT mark results stale
  app._pollReq = {
    json: async () => {
      const err = new Error('Aborted');
      err.name = 'AbortError';
      throw err;
    }
  };
  await app.refreshLiveDepartures();
  assert.equal(app.getFreshnessState(), 'live', 'AbortError keeps freshness state live');
  assert.equal(statusDot.classList.contains('is-stale'), false);

  // 5d. Poll network failure marks header AND card badges/dots .is-stale with timestamp
  app._pollReq = {
    json: async () => { throw new Error('Network error'); }
  };
  await app.refreshLiveDepartures();
  assert.equal(app.getFreshnessState(), 'stale');
  assert.equal(statusDot.classList.contains('is-stale'), true, 'header dot marked .is-stale on poll failure');
  assert.equal(cardBadge.classList.contains('is-stale'), true, 'card badge marked .is-stale on poll failure');
  assert.equal(cardDot.classList.contains('is-stale'), true, 'card dot marked .is-stale on poll failure');
  assert.ok(statusLabel.textContent.includes('plan.statusStale'), 'header label shows stale status with timestamp');

  // 5e. Offline transition marks header AND card badges/dots .is-offline and reveals updated timestamp
  app.updateConnectivityStatus(true);
  assert.equal(app.getFreshnessState(true), 'offline');
  assert.equal(statusDot.classList.contains('is-offline'), true);
  assert.equal(cardBadge.classList.contains('is-offline'), true);
  assert.equal(cardDot.classList.contains('is-offline'), true);
  assert.equal(statusUpdated.hidden, false, 'offline state reveals last-updated timestamp');

  // 5f. Subsequent successful poll restores live state on header and all card badges/dots
  app._pollReq = {
    json: async () => ({
      success: true,
      originStop: { name: 'Estació Rodalies' },
      destStop: { name: 'Hospital de Mataró' },
      itineraries: [itin]
    })
  };
  app.isOffline = () => false;
  await app.refreshLiveDepartures();
  assert.equal(app.getFreshnessState(), 'live');
  assert.equal(statusDot.classList.contains('is-stale'), false, 'successful poll clears header .is-stale');
  assert.equal(statusDot.classList.contains('is-offline'), false, 'successful poll clears header .is-offline');
  assert.equal(cardBadge.classList.contains('is-stale'), false, 'successful poll clears card badge .is-stale');
  assert.equal(cardBadge.classList.contains('is-offline'), false, 'successful poll clears card badge .is-offline');
  assert.equal(cardDot.classList.contains('is-stale'), false, 'successful poll clears card dot .is-stale');
  assert.equal(cardDot.classList.contains('is-offline'), false, 'successful poll clears card dot .is-offline');
  assert.equal(statusUpdated.hidden, true, 'successful poll hides stale/offline timestamp');

  ok('freshness states cover future mode, poll failure staleness, offline badges, AbortError guard, and live recovery');
  console.log('✅ plan_state_url_freshness_test.js passed!');
})().catch(err => {
  console.error('❌ plan_state_url_freshness_test.js failed:', err);
  process.exit(1);
});
