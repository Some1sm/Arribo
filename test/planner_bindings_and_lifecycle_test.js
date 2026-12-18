/**
 * test/planner_bindings_and_lifecycle_test.js
 *
 * Offline Node vm unit suite covering:
 *  - PlannerPageApp.prototype.bindEvents in public/js/screens/planner/planner-bindings.js
 *    (inputs, Enter, swap dataset transfer, GPS, map-pick & Escape, presets,
 *     preferences, time tabs & change listeners, secondary options toggle,
 *     guided nav modal, results delegation, trip edit/expand, scroll hint,
 *     mobile bottom-sheet buttons & pointer drag state machine).
 *  - PlannerPageApp lifecycle methods in public/js/screens/planner/planner-core.js
 *    (constructor, init arribo:lang & visibilitychange listeners, onLangChange
 *     branches, initTheme with/without TransitUtils.initThemeToggle, initMap
 *     success & catch, setSecondaryOptionsVisibility).
 */
'use strict';

const assert = require('node:assert/strict');
const { createPlannerDomHarness } = require('./helpers/plannerDomHarness.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function createAppWithSpies(options = {}) {
  const harness = createPlannerDomHarness(options);
  const { PlannerPageApp } = harness;

  const calls = {
    setupAutocomplete: [],
    clearFieldError: [],
    runSearch: [],
    handleGpsLocation: [],
    setMapPickMode: [],
    setSecondaryOptionsVisibility: [],
    setSheetState: [],
    closeGuidedNavigation: [],
    prevGuideStep: [],
    nextGuideStep: [],
    startGuidedNavigation: [],
    selectItinerary: [],
    toggleSearchForm: [],
    handleVisibilityChange: [],
    handleMapPickClick: [],
    renderItineraries: [],
    buildGuideSteps: [],
    renderCurrentGuideStep: [],
    renderResultErrorView: []
  };

  const app = Object.create(PlannerPageApp.prototype);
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

  app.setupAutocomplete = (input, dropdown) => calls.setupAutocomplete.push([input, dropdown]);
  app.clearFieldError = (inputId, errId) => calls.clearFieldError.push([inputId, errId]);
  app.runSearch = (...args) => calls.runSearch.push(args);
  app.handleGpsLocation = () => calls.handleGpsLocation.push(true);
  app.setMapPickMode = (mode) => {
    calls.setMapPickMode.push(mode);
    app.mapPickMode = mode;
  };
  app.setSecondaryOptionsVisibility = (visible) => {
    calls.setSecondaryOptionsVisibility.push(visible);
    PlannerPageApp.prototype.setSecondaryOptionsVisibility.call(app, visible);
  };
  app.setSheetState = (state) => {
    calls.setSheetState.push(state);
    app.currentSheetState = state;
  };
  app.closeGuidedNavigation = () => calls.closeGuidedNavigation.push(true);
  app.prevGuideStep = () => calls.prevGuideStep.push(true);
  app.nextGuideStep = () => calls.nextGuideStep.push(true);
  app.startGuidedNavigation = (idx) => calls.startGuidedNavigation.push(idx);
  app.selectItinerary = (...args) => calls.selectItinerary.push(args);
  app.toggleSearchForm = (expand) => calls.toggleSearchForm.push(expand);
  app.handleVisibilityChange = () => calls.handleVisibilityChange.push(true);
  app.handleMapPickClick = (e) => calls.handleMapPickClick.push(e);
  app.renderItineraries = (...args) => calls.renderItineraries.push(args);
  app.buildGuideSteps = (it) => {
    calls.buildGuideSteps.push(it);
    return [{ title: 'Step 1' }];
  };
  app.renderCurrentGuideStep = (...args) => calls.renderCurrentGuideStep.push(args);
  app.renderResultErrorView = (view) => calls.renderResultErrorView.push(view);

  app.bindEvents();
  return { harness, app, calls };
}

console.log('Planner Bindings & Lifecycle Suite');

// ============================================================================
// 1. Origin/Dest Inputs, Search, Swap, GPS, and Map-Pick
// ============================================================================
{
  const { harness, app, calls } = createAppWithSpies();
  const {
    originInput, originDropdown, destInput, destDropdown,
    searchBtn, swapBtn, gpsBtn, pickOriginBtn, pickDestBtn, pickCancelBtn
  } = harness.elements;

  assert.equal(calls.setupAutocomplete.length, 2, 'setupAutocomplete called for origin and dest');
  assert.equal(calls.setupAutocomplete[0][0], originInput);
  assert.equal(calls.setupAutocomplete[0][1], originDropdown);
  assert.equal(calls.setupAutocomplete[1][0], destInput);
  assert.equal(calls.setupAutocomplete[1][1], destDropdown);

  // Input error clearing
  originInput.value = '   ';
  harness.dispatch(originInput, 'input');
  assert.equal(calls.clearFieldError.length, 0, 'whitespace-only origin input does not clear error');

  originInput.value = 'Plaça Nord';
  harness.dispatch(originInput, 'input');
  assert.deepEqual(calls.clearFieldError, [['page-planner-origin', 'page-planner-origin-error']]);

  destInput.value = '  ';
  harness.dispatch(destInput, 'input');
  assert.equal(calls.clearFieldError.length, 1, 'whitespace-only dest input does not clear error');

  destInput.value = 'Mercat Municipal';
  harness.dispatch(destInput, 'input');
  assert.deepEqual(calls.clearFieldError[1], ['page-planner-dest', 'page-planner-dest-error']);

  // Enter submission with/without defaultPrevented
  harness.dispatch(originInput, 'keydown', { key: 'Escape' });
  harness.dispatch(originInput, 'keydown', { key: 'Enter', defaultPrevented: true });
  assert.equal(calls.runSearch.length, 0, 'origin keydown ignores non-Enter and defaultPrevented Enter');
  harness.dispatch(originInput, 'keydown', { key: 'Enter', defaultPrevented: false });
  assert.equal(calls.runSearch.length, 1, 'origin Enter triggers runSearch');

  harness.dispatch(destInput, 'keydown', { key: 'Enter', defaultPrevented: true });
  assert.equal(calls.runSearch.length, 1, 'dest keydown ignores defaultPrevented Enter');
  harness.dispatch(destInput, 'keydown', { key: 'Enter', defaultPrevented: false });
  assert.equal(calls.runSearch.length, 2, 'dest Enter triggers runSearch');

  // Search button
  harness.dispatch(searchBtn, 'click');
  assert.equal(calls.runSearch.length, 3, 'search button click triggers runSearch');

  // Swap button: full value + dataset swap including deletion of absent keys
  calls.clearFieldError.length = 0;
  calls.runSearch.length = 0;
  originInput.value = 'Parada A';
  originInput.dataset.stopId = 'STOP_A';
  originInput.dataset.lat = '41.5001';
  originInput.dataset.lon = '2.4001';
  // direction intentionally absent on origin
  delete originInput.dataset.direction;

  destInput.value = 'Parada B';
  destInput.dataset.stopId = 'STOP_B';
  destInput.dataset.direction = 'Nord';
  // lat & lon intentionally absent on dest
  delete destInput.dataset.lat;
  delete destInput.dataset.lon;

  harness.dispatch(swapBtn, 'click');
  assert.equal(originInput.value, 'Parada B');
  assert.equal(destInput.value, 'Parada A');
  assert.equal(originInput.dataset.stopId, 'STOP_B');
  assert.equal(originInput.dataset.direction, 'Nord');
  assert.equal(originInput.dataset.lat, undefined, 'absent dest lat deleted on origin after swap');
  assert.equal(originInput.dataset.lon, undefined, 'absent dest lon deleted on origin after swap');
  assert.equal(destInput.dataset.stopId, 'STOP_A');
  assert.equal(destInput.dataset.lat, '41.5001');
  assert.equal(destInput.dataset.lon, '2.4001');
  assert.equal(destInput.dataset.direction, undefined, 'absent origin direction deleted on dest after swap');
  assert.deepEqual(calls.clearFieldError, [
    ['page-planner-origin', 'page-planner-origin-error'],
    ['page-planner-dest', 'page-planner-dest-error']
  ]);
  assert.equal(calls.runSearch.length, 1, 'swap triggers runSearch when both values are non-empty');

  // Swap when one side is empty does not trigger runSearch
  calls.runSearch.length = 0;
  calls.clearFieldError.length = 0;
  originInput.value = 'Parada B';
  destInput.value = '';
  harness.dispatch(swapBtn, 'click');
  assert.equal(originInput.value, '');
  assert.equal(destInput.value, 'Parada B');
  assert.deepEqual(calls.clearFieldError, [['page-planner-dest', 'page-planner-dest-error']]);
  assert.equal(calls.runSearch.length, 0, 'swap does not trigger runSearch when one field is empty');

  // GPS button
  harness.dispatch(gpsBtn, 'click');
  assert.equal(calls.handleGpsLocation.length, 1, 'GPS click calls handleGpsLocation');

  // Map-pick buttons & Escape cancellation guarded by ModalFocusManager.isOpen()
  harness.dispatch(pickOriginBtn, 'click');
  assert.equal(app.mapPickMode, 'origin');
  harness.dispatch(pickOriginBtn, 'click');
  assert.equal(app.mapPickMode, null, 'clicking active pick-origin toggles off');

  harness.dispatch(pickDestBtn, 'click');
  assert.equal(app.mapPickMode, 'dest');
  harness.dispatch(pickDestBtn, 'click');
  assert.equal(app.mapPickMode, null, 'clicking active pick-dest toggles off');

  harness.dispatch(pickOriginBtn, 'click');
  assert.equal(app.mapPickMode, 'origin');
  harness.dispatch(pickCancelBtn, 'click');
  assert.equal(app.mapPickMode, null, 'cancel button clears mapPickMode');

  // Escape while modal is open -> ignored
  harness.dispatch(pickDestBtn, 'click');
  assert.equal(app.mapPickMode, 'dest');
  harness.setModalOpen(true);
  harness.dispatch(harness.document, 'keydown', { key: 'Escape' });
  assert.equal(app.mapPickMode, 'dest', 'Escape ignored while ModalFocusManager.isOpen() is true');

  // Escape while modal is closed -> cancels mapPickMode
  harness.setModalOpen(false);
  harness.dispatch(harness.document, 'keydown', { key: 'Escape' });
  assert.equal(app.mapPickMode, null, 'Escape clears mapPickMode when no modal is open');

  // Escape when mapPickMode is already null -> no extra setMapPickMode call
  const countBefore = calls.setMapPickMode.length;
  harness.dispatch(harness.document, 'keydown', { key: 'Escape' });
  assert.equal(calls.setMapPickMode.length, countBefore);

  ok('origin/dest inputs, Enter, swap dataset transfer, GPS, and map-pick Escape bindings');
}

// ============================================================================
// 2. Presets, Preferences, and Departure Time Controls
// ============================================================================
{
  const fixedClock = new Date(2026, 4, 15, 9, 7, 0).getTime(); // 2026-05-15 09:07 local
  const { harness, app, calls } = createAppWithSpies({ nowMs: fixedClock });
  const {
    originInput, destInput, presetsContainer, presetChipStationLabel, presetChipHospital,
    prefsGroup, prefFastest, prefLeastWalk, prefLeastWalkLabel, prefDefaultFallback,
    timeTabs, btnTimeNow, btnTimeFuture, btnTimeFutureLabel, btnTimeFallback,
    timeInputs, timeInputVal, dateInputVal
  } = harness.elements;

  // Default time and date inputs populated from fixed clock
  assert.equal(timeInputVal.value, '09:07', 'default #plan-time-val filled from fixed Date');
  assert.equal(dateInputVal.value, '2026-05-15', 'default #plan-date-val filled from fixed Date');

  // Preset click outside chip is ignored
  harness.dispatch(presetsContainer, 'click');
  assert.equal(destInput.value, '');

  // Preset click when origin is empty: clears dest dataset, clears error, focuses origin, no search
  originInput.value = '   ';
  destInput.dataset.stopId = 'OLD_ID';
  destInput.dataset.lat = '41.5';
  destInput.dataset.lon = '2.4';
  destInput.dataset.direction = 'Sud';
  harness.dispatch(presetChipStationLabel, 'click');
  assert.equal(destInput.value, 'Estació Central');
  assert.equal(destInput.dataset.stopId, undefined);
  assert.equal(destInput.dataset.lat, undefined);
  assert.equal(destInput.dataset.lon, undefined);
  assert.equal(destInput.dataset.direction, undefined);
  assert.deepEqual(calls.clearFieldError, [['page-planner-dest', 'page-planner-dest-error']]);
  assert.equal(originInput.focusCount, 1, 'preset focuses empty origin input');
  assert.equal(calls.runSearch.length, 0, 'preset does not run search when origin is empty');

  // Preset click when origin is populated: runs search
  originInput.value = 'Plaça Nord';
  harness.dispatch(presetChipHospital, 'click');
  assert.equal(destInput.value, 'Hospital Comarcal');
  assert.equal(calls.runSearch.length, 1, 'preset runs search when origin is populated');

  // Preferences pills delegation
  calls.runSearch.length = 0;
  harness.dispatch(prefsGroup, 'click'); // outside pill -> ignored
  assert.equal(app.selectedPreference, 'fastest');

  harness.dispatch(prefLeastWalkLabel, 'click');
  assert.equal(prefFastest.classList.contains('active'), false);
  assert.equal(prefLeastWalk.classList.contains('active'), true);
  assert.equal(app.selectedPreference, 'least_walking');
  assert.equal(calls.runSearch.length, 1, 'pref pill triggers runSearch when both fields are filled');

  // Pill without data-pref falls back to 'fastest' and skips search when dest empty
  calls.runSearch.length = 0;
  destInput.value = '  ';
  harness.dispatch(prefDefaultFallback, 'click');
  assert.equal(app.selectedPreference, 'fastest');
  assert.equal(prefDefaultFallback.classList.contains('active'), true);
  assert.equal(calls.runSearch.length, 0, 'pref pill skips runSearch when dest is empty');

  // Time tabs delegation & change listeners
  destInput.value = 'Hospital Comarcal';
  calls.runSearch.length = 0;

  // Click outside tab -> ignored
  harness.dispatch(timeTabs, 'click');
  assert.equal(app.timeMode, 'now');

  // Change on time/date while in 'now' mode -> ignored
  harness.dispatch(timeInputVal, 'change');
  harness.dispatch(dateInputVal, 'change');
  assert.equal(calls.runSearch.length, 0, 'time/date change ignored while timeMode is now');

  // Switch to 'future' mode
  harness.dispatch(btnTimeFutureLabel, 'click');
  assert.equal(app.timeMode, 'future');
  assert.equal(btnTimeNow.classList.contains('active'), false);
  assert.equal(btnTimeFuture.classList.contains('active'), true);
  assert.equal(timeInputs.style.display, 'block');
  assert.equal(calls.runSearch.length, 1, 'switching to future tab runs search when both fields filled');

  // Change on time/date while in 'future' mode -> runs search
  harness.dispatch(timeInputVal, 'change');
  harness.dispatch(dateInputVal, 'change');
  assert.equal(calls.runSearch.length, 3, 'time and date change events trigger runSearch in future mode');

  // Tab without data-time-mode falls back to 'now' and hides time inputs
  originInput.value = '';
  calls.runSearch.length = 0;
  harness.dispatch(btnTimeFallback, 'click');
  assert.equal(app.timeMode, 'now');
  assert.equal(timeInputs.style.display, 'none');
  assert.equal(calls.runSearch.length, 0, 'time tab skips search when origin is empty');

  // Pre-filled time/date values are preserved on bindEvents
  const prefilled = createAppWithSpies({
    nowMs: fixedClock,
    initialTimeVal: '14:30',
    initialDateVal: '2026-06-01'
  });
  assert.equal(prefilled.harness.elements.timeInputVal.value, '14:30');
  assert.equal(prefilled.harness.elements.dateInputVal.value, '2026-06-01');

  ok('presets, preference pills, departure time tabs, default clock fill, and change listeners');
}

// ============================================================================
// 3. Secondary Options, Guided Nav Modal, Results Delegation, Trip Edit, Scroll
// ============================================================================
{
  const { harness, calls } = createAppWithSpies();
  const {
    toggleSecondaryBtn, secondaryOptions, labelSecondaryToggle,
    guideModal, guideSheet, btnCloseGuide, btnNavPrev, btnNavNext,
    resultsArea, scrollHint, btnTripEdit, btnExpandSearch
  } = harness.elements;

  // Secondary options starts collapsed -> click expands, sets sheet expanded, schedules 60ms scrollIntoView
  assert.equal(secondaryOptions.classList.contains('is-collapsed'), true);
  harness.dispatch(toggleSecondaryBtn, 'click');
  assert.deepEqual(calls.setSecondaryOptionsVisibility, [true]);
  assert.equal(secondaryOptions.classList.contains('is-collapsed'), false);
  assert.equal(toggleSecondaryBtn.getAttribute('aria-expanded'), 'true');
  assert.equal(labelSecondaryToggle.textContent, 't:plan.lessOptions');
  assert.deepEqual(calls.setSheetState, ['expanded']);
  assert.equal(secondaryOptions.scrollIntoViewCalls.length, 0, 'scrollIntoView waits for 60ms timer');

  harness.advanceTimersByTime(59);
  assert.equal(secondaryOptions.scrollIntoViewCalls.length, 0, 'scrollIntoView not fired at 59ms');
  harness.advanceTimersByTime(1);
  assert.equal(secondaryOptions.scrollIntoViewCalls.length, 1, 'scrollIntoView fires at 60ms');
  assert.deepEqual(secondaryOptions.scrollIntoViewCalls[0], { behavior: 'smooth', block: 'nearest' });

  // Clicking again collapses without expanding sheet or scrolling
  harness.dispatch(toggleSecondaryBtn, 'click');
  assert.deepEqual(calls.setSecondaryOptionsVisibility, [true, false]);
  assert.equal(secondaryOptions.classList.contains('is-collapsed'), true);
  assert.equal(toggleSecondaryBtn.getAttribute('aria-expanded'), 'false');
  assert.equal(labelSecondaryToggle.textContent, 't:plan.moreOptions');
  assert.equal(calls.setSheetState.length, 1, 'collapsing secondary options does not call setSheetState');

  // Guided navigation modal controls & backdrop
  harness.dispatch(btnCloseGuide, 'click');
  harness.dispatch(btnNavPrev, 'click');
  harness.dispatch(btnNavNext, 'click');
  assert.equal(calls.closeGuidedNavigation.length, 1);
  assert.equal(calls.prevGuideStep.length, 1);
  assert.equal(calls.nextGuideStep.length, 1);

  // Clicking inner sheet does not close modal; clicking backdrop directly closes it
  harness.dispatch(guideSheet, 'click');
  assert.equal(calls.closeGuidedNavigation.length, 1, 'inner sheet click does not close modal');
  harness.dispatch(guideModal, 'click');
  assert.equal(calls.closeGuidedNavigation.length, 2, 'backdrop click closes modal');

  // Results container delegation
  const retryBtn = harness.createElement('button', { classes: ['plan-retry-btn'] });
  const cardValid = harness.createElement('div', {
    classes: ['planner-itinerary-card'],
    attrs: { 'data-itinerary-index': '2' }
  });
  const cardLink = harness.createElement('a', { attrs: { href: '/info' } });
  const cardLinkSpan = harness.createElement('span', { textContent: 'Detalls' });
  cardLink.appendChild(cardLinkSpan);
  const btnGuideValid = harness.createElement('button', {
    classes: ['btn-start-guided-nav'],
    attrs: { 'data-itinerary-index': '2' }
  });
  const btnGuideNaN = harness.createElement('button', {
    classes: ['btn-start-guided-nav'],
    attrs: { 'data-itinerary-index': 'not-a-number' }
  });
  cardValid.appendChild(cardLink);
  cardValid.appendChild(btnGuideValid);
  cardValid.appendChild(btnGuideNaN);

  const cardNaN = harness.createElement('div', {
    classes: ['planner-itinerary-card'],
    attrs: { 'data-itinerary-index': 'abc' }
  });

  resultsArea.appendChild(retryBtn);
  resultsArea.appendChild(cardValid);
  resultsArea.appendChild(cardNaN);

  // Retry button
  harness.dispatch(retryBtn, 'click');
  assert.equal(calls.runSearch.length, 1, 'retry button triggers runSearch');

  // Anchor click ignored
  harness.dispatch(cardLinkSpan, 'click');
  assert.equal(calls.selectItinerary.length, 0, 'anchor click inside card is ignored');

  // Guided nav button calls stopPropagation + startGuidedNavigation(2), does not selectItinerary
  const guideEv = harness.dispatch(btnGuideValid, 'click');
  assert.equal(guideEv.propagationStopped, true, 'guided nav button calls stopPropagation');
  assert.deepEqual(calls.startGuidedNavigation, [2]);
  assert.equal(calls.selectItinerary.length, 0);

  // Guided nav button with NaN index ignored
  harness.dispatch(btnGuideNaN, 'click');
  assert.deepEqual(calls.startGuidedNavigation, [2], 'NaN guided nav index ignored');

  // Valid itinerary card click selects itinerary
  harness.dispatch(cardValid, 'click');
  assert.deepEqual(calls.selectItinerary, [[2]]);

  // NaN itinerary card click ignored
  harness.dispatch(cardNaN, 'click');
  assert.equal(calls.selectItinerary.length, 1, 'NaN card index ignored');

  // Empty area click ignored
  harness.dispatch(resultsArea, 'click');
  assert.equal(calls.selectItinerary.length, 1);

  // Trip edit and expand search buttons
  harness.dispatch(btnTripEdit, 'click');
  harness.dispatch(btnExpandSearch, 'click');
  assert.deepEqual(calls.toggleSearchForm, [true, true]);

  // Scroll hint opacity on scroll
  resultsArea.scrollTop = 30;
  harness.dispatch(resultsArea, 'scroll', { bubbles: false });
  assert.equal(scrollHint.classList.contains('is-dismissed'), false, 'scrollTop === 30 keeps scroll hint visible');

  resultsArea.scrollTop = 31;
  harness.dispatch(resultsArea, 'scroll', { bubbles: false });
  assert.equal(scrollHint.classList.contains('is-dismissed'), true, 'scrollTop > 30 hides scroll hint');

  ok('secondary options toggle, guided nav modal, results delegation, trip edit, and scroll hint');
}

// ============================================================================
// 4. Mobile Bottom Sheet Buttons & Pointer Drag State Machine
// ============================================================================
{
  const { harness, app, calls } = createAppWithSpies();
  const {
    sidebar, sheetBar, dragPill,
    btnSheetMap, btnSheetSplit, btnSheetRoutes, floatingRoutesBtn
  } = harness.elements;

  // Sheet buttons call stopPropagation and setSheetState without triggering bar click cycle
  const evMap = harness.dispatch(btnSheetMap, 'click');
  assert.equal(evMap.propagationStopped, true);
  assert.equal(app.currentSheetState, 'peek');

  const evSplit = harness.dispatch(btnSheetSplit, 'click');
  assert.equal(evSplit.propagationStopped, true);
  assert.equal(app.currentSheetState, 'split');

  const evRoutes = harness.dispatch(btnSheetRoutes, 'click');
  assert.equal(evRoutes.propagationStopped, true);
  assert.equal(app.currentSheetState, 'expanded');

  harness.dispatch(floatingRoutesBtn, 'click');
  assert.deepEqual(calls.setSheetState, ['peek', 'split', 'expanded', 'expanded']);

  // Click state cycling on sheetBar (outside .sheet-toggle-btn): peek -> split -> expanded -> split
  calls.setSheetState.length = 0;
  app.currentSheetState = 'peek';
  harness.dispatch(dragPill, 'click');
  assert.equal(app.currentSheetState, 'split');
  harness.dispatch(dragPill, 'click');
  assert.equal(app.currentSheetState, 'expanded');
  harness.dispatch(dragPill, 'click');
  assert.equal(app.currentSheetState, 'split');

  // Pointerdown ignored on .sheet-toggle-btn and on non-primary mouse button
  calls.setSheetState.length = 0;
  harness.dispatch(btnSheetMap, 'pointerdown', { clientY: 400, button: 0, pointerId: 10 });
  assert.equal(sheetBar.classList.contains('is-dragging'), false, 'pointerdown on toggle btn ignored');

  harness.dispatch(sheetBar, 'pointerdown', { clientY: 400, button: 2, pointerId: 11 });
  assert.equal(sheetBar.classList.contains('is-dragging'), false, 'non-primary button pointerdown ignored');

  // Pointermove when not dragging is ignored
  harness.dispatch(sheetBar, 'pointermove', { clientY: 200 });
  assert.equal(sidebar.style.height, '');

  // Small move (< 8px): no dragMoved, no setSheetState, no click suppression
  harness.dispatch(sheetBar, 'pointerdown', { clientY: 400, button: 0, pointerId: 12 });
  assert.equal(sheetBar.classList.contains('is-dragging'), true);
  assert.equal(sidebar.style.transition, 'none');
  assert.deepEqual(sheetBar.capturedPointers, [12]);
  harness.dispatch(sheetBar, 'pointermove', { clientY: 394 }); // dy = -6 (< 8)
  assert.equal(sidebar.style.height, '', 'movement under 8px does not resize sidebar');
  harness.dispatch(sheetBar, 'pointerup');
  assert.equal(sheetBar.classList.contains('is-dragging'), false);
  assert.equal(sidebar.style.transition, '');
  assert.equal(calls.setSheetState.length, 0, 'sub-8px move does not snap sheet state');

  // Move >= 8px and < 30px: resizes sidebar and snaps back to current state, suppressing click for 120ms
  app.currentSheetState = 'split';
  harness.dispatch(sheetBar, 'pointerdown', { clientY: 400, button: 0, pointerId: 13 });
  harness.dispatch(sheetBar, 'pointermove', { clientY: 385 }); // dy = -15 -> height = 415px
  assert.equal(sidebar.style.height, '415px');
  harness.dispatch(sheetBar, 'pointerup');
  assert.equal(sidebar.style.height, '', 'pointerup clears inline height');
  assert.deepEqual(calls.setSheetState, ['split'], 'dy between -29 and 29 snaps back to current state');

  // Post-drag click suppression for 120ms
  harness.dispatch(dragPill, 'click');
  assert.equal(calls.setSheetState.length, 1, 'immediate click after drag is suppressed');
  harness.advanceTimersByTime(119);
  harness.dispatch(dragPill, 'click');
  assert.equal(calls.setSheetState.length, 1, 'click still suppressed at 119ms');
  harness.advanceTimersByTime(1);
  harness.dispatch(dragPill, 'click');
  assert.equal(calls.setSheetState.length, 2, 'click works again after 120ms');
  assert.equal(app.currentSheetState, 'expanded');

  // 30px upward drag: peek -> split, split -> expanded
  calls.setSheetState.length = 0;
  app.currentSheetState = 'peek';
  harness.dispatch(sheetBar, 'pointerdown', { clientY: 500, button: 0, pointerId: 14 });
  harness.dispatch(sheetBar, 'pointermove', { clientY: 460 }); // dy = -40
  harness.dispatch(sheetBar, 'pointerup');
  assert.equal(app.currentSheetState, 'split', 'dy <= -30 from peek snaps to split');

  harness.dispatch(sheetBar, 'pointerdown', { clientY: 500, button: 0, pointerId: 15 });
  harness.dispatch(sheetBar, 'pointermove', { clientY: 460 }); // dy = -40
  harness.dispatch(sheetBar, 'pointerup');
  assert.equal(app.currentSheetState, 'expanded', 'dy <= -30 from split snaps to expanded');

  // 30px downward drag: expanded -> split, split -> peek
  harness.dispatch(sheetBar, 'pointerdown', { clientY: 200, button: 0, pointerId: 16 });
  harness.dispatch(sheetBar, 'pointermove', { clientY: 240 }); // dy = +40
  harness.dispatch(sheetBar, 'pointerup');
  assert.equal(app.currentSheetState, 'split', 'dy >= 30 from expanded snaps to split');

  harness.dispatch(sheetBar, 'pointerdown', { clientY: 200, button: 0, pointerId: 17 });
  harness.dispatch(sheetBar, 'pointermove', { clientY: 240 }); // dy = +40
  harness.dispatch(sheetBar, 'pointerup');
  assert.equal(app.currentSheetState, 'peek', 'dy >= 30 from split snaps to peek');

  // 140px fast drag: peek -> expanded directly, expanded -> peek directly
  harness.dispatch(sheetBar, 'pointerdown', { clientY: 600, button: 0, pointerId: 18 });
  harness.dispatch(sheetBar, 'pointermove', { clientY: 450 }); // dy = -150
  harness.dispatch(sheetBar, 'pointerup');
  assert.equal(app.currentSheetState, 'expanded', 'dy <= -140 jumps directly to expanded');

  harness.dispatch(sheetBar, 'pointerdown', { clientY: 100, button: 0, pointerId: 19 });
  harness.dispatch(sheetBar, 'pointermove', { clientY: 250 }); // dy = +150
  harness.dispatch(sheetBar, 'pointercancel'); // also verifies pointercancel cleanup
  assert.equal(sheetBar.classList.contains('is-dragging'), false, 'pointercancel removes is-dragging');
  assert.equal(app.currentSheetState, 'peek', 'dy >= 140 with pointercancel jumps directly to peek');

  ok('mobile bottom sheet buttons, pointer drag thresholds (8/30/140px), pointercancel, and 120ms suppression');
}

// ============================================================================
// 5. PlannerPageApp Lifecycle: constructor, init, arribo:lang, visibilitychange
// ============================================================================
{
  const harness = createPlannerDomHarness();
  const app = new harness.PlannerPageApp();

  assert.equal(harness.window.planApp, app, 'constructor registers window.planApp');
  assert.equal(app.selectedPreference, 'fastest');
  assert.equal(app.timeMode, 'now');
  assert.equal(app.currentSheetState, 'split');
  assert.equal(app.mapPickMode, null);
  assert.equal(harness.journeyControlInstances.length, 1, 'init creates JourneyControls instance');
  assert.equal(harness.pwaInitCalls.length, 1, 'init calls TransitPwa.init()');
  assert.equal(harness.mapInstances.length, 1, 'init constructs TransitMap("plan-map")');
  assert.equal(harness.mapInstances[0].elementId, 'plan-map');

  // Map click handler wired in initMap forwards to handleMapPickClick
  const mapClickEvents = [];
  app.handleMapPickClick = (e) => mapClickEvents.push(e);
  harness.mapInstances[0].map.emit('click', { latlng: { lat: 41.5001, lng: 2.4001 } });
  assert.equal(mapClickEvents.length, 1, 'initMap wires map click to handleMapPickClick');

  // visibilitychange listener wired in init invokes handleVisibilityChange
  let visibilityCalls = 0;
  app.handleVisibilityChange = () => { visibilityCalls++; };
  harness.setDocumentHidden(true);
  harness.dispatch(harness.document, 'visibilitychange');
  assert.equal(visibilityCalls, 1, 'visibilitychange dispatches to handleVisibilityChange');

  // arribo:lang listener wired in init invokes onLangChange
  let langChangeCalls = 0;
  const realOnLangChange = app.onLangChange.bind(app);
  app.onLangChange = () => {
    langChangeCalls++;
    realOnLangChange();
  };
  harness.dispatch(harness.document, 'arribo:lang');
  assert.equal(langChangeCalls, 1, 'arribo:lang dispatches to onLangChange');
  assert.equal(harness.journeyControlInstances[0].renderCalls, 1, 'onLangChange calls journeyControls.render()');

  ok('new PlannerPageApp() construction, init(), initMap success, arribo:lang, and visibilitychange wiring');
}

// ============================================================================
// 6. onLangChange() exhaustive branch coverage
// ============================================================================
{
  const harness = createPlannerDomHarness();
  const app = new harness.PlannerPageApp();
  const {
    secondaryOptions, labelSecondaryToggle, mapPickText, labelSheetRoutes,
    originError, destError, guideModal
  } = harness.elements;

  const renderItinCalls = [];
  const selectItinCalls = [];
  const buildGuideCalls = [];
  const renderGuideCalls = [];
  const errorViewCalls = [];

  app.renderItineraries = (...args) => renderItinCalls.push(args);
  app.selectItinerary = (...args) => selectItinCalls.push(args);
  app.buildGuideSteps = (it) => {
    buildGuideCalls.push(it);
    return [{ step: 1 }];
  };
  app.renderCurrentGuideStep = (...args) => renderGuideCalls.push(args);
  app.renderResultErrorView = (v) => errorViewCalls.push(v);

  // Case A: collapsed secondary options, origin map-pick, visible validation errors, lastResultView fallback
  secondaryOptions.classList.add('is-collapsed');
  app.mapPickMode = 'origin';
  originError.hidden = false;
  destError.hidden = false;
  app.currentItineraries = [];
  app.lastResultView = { type: 'no_routes' };

  app.onLangChange();
  assert.equal(labelSecondaryToggle.textContent, 't:plan.moreOptions');
  assert.equal(mapPickText.textContent, 't:plan.pickOriginBanner');
  assert.equal(originError.textContent, 't:plan.originRequired');
  assert.equal(destError.textContent, 't:plan.destRequired');
  assert.deepEqual(errorViewCalls, [{ type: 'no_routes' }]);
  assert.equal(renderItinCalls.length, 0);

  // Case B: expanded secondary options, dest map-pick, hidden errors untouched, itineraries + map + active guide modal
  secondaryOptions.classList.remove('is-collapsed');
  app.mapPickMode = 'dest';
  originError.hidden = true;
  originError.textContent = 'UNCHANGED_ORIGIN';
  destError.hidden = true;
  destError.textContent = 'UNCHANGED_DEST';

  const syntheticIt = { id: 'it-1', legs: [] };
  app.currentItineraries = [syntheticIt, { id: 'it-2', legs: [] }];
  app.activeItineraryIndex = 0;
  app.lastOriginStop = { name: 'Plaça Nord' };
  app.lastDestStop = { name: 'Estació Central' };
  app.currentGuideItinerary = syntheticIt;
  guideModal.classList.add('active');

  app.onLangChange();
  assert.equal(labelSecondaryToggle.textContent, 't:plan.lessOptions');
  assert.equal(mapPickText.textContent, 't:plan.pickDestBanner');
  assert.equal(labelSheetRoutes.textContent, 't:plan.routesCount(n=2)');
  assert.equal(originError.textContent, 'UNCHANGED_ORIGIN', 'hidden origin error not overwritten');
  assert.equal(destError.textContent, 'UNCHANGED_DEST', 'hidden dest error not overwritten');
  assert.equal(renderItinCalls.length, 1);
  assert.deepEqual(selectItinCalls, [[0, false]]);
  assert.equal(harness.mapInstances[0].renderedItineraries.length, 1);
  assert.deepEqual(harness.mapInstances[0].renderedItineraries[0], { it: syntheticIt, opts: { fitBounds: false } });
  assert.deepEqual(buildGuideCalls, [syntheticIt]);
  assert.deepEqual(renderGuideCalls, [[false]]);

  ok('onLangChange covers secondary label, journeyControls, map-pick banner, routes count, errors, itineraries, map, guide modal, and lastResultView');
}

// ============================================================================
// 7. initTheme (with and without TransitUtils.initThemeToggle), initMap catch, setSecondaryOptionsVisibility
// ============================================================================
{
  // 7a. initTheme with TransitUtils.initThemeToggle
  const initThemeToggleCalls = [];
  const harnessA = createPlannerDomHarness({
    TransitUtils: {
      esc: s => String(s ?? ''),
      attachCombobox: () => ({ open() {}, close() {} }),
      initThemeToggle(selector, onChange) {
        initThemeToggleCalls.push({ selector, onChange });
      }
    }
  });
  const appA = new harnessA.PlannerPageApp();
  assert.equal(initThemeToggleCalls.length, 1);
  assert.equal(initThemeToggleCalls[0].selector, '#btn-page-theme-toggle');
  initThemeToggleCalls[0].onChange('light');
  assert.deepEqual(harnessA.mapInstances[0].themeCalls, ['light'], 'initThemeToggle callback applies theme to mapController');

  // 7b. initTheme fallback without TransitUtils.initThemeToggle (pure localStorage path)
  const harnessB = createPlannerDomHarness({
    TransitUtils: {
      esc: s => String(s ?? ''),
      attachCombobox: () => ({ open() {}, close() {} })
    },
    initialStorage: { arribo_theme: 'light' }
  });
  const appB = new harnessB.PlannerPageApp();
  assert.equal(harnessB.elements.documentElement.getAttribute('data-theme'), 'light');
  assert.equal(harnessB.localStorage.getItem('arribo_theme'), 'light');
  assert.equal(harnessB.localStorage.getItem('transit-theme'), 'light');

  harnessB.dispatch(harnessB.elements.btnTheme, 'click');
  assert.equal(harnessB.elements.documentElement.getAttribute('data-theme'), 'dark');
  assert.equal(harnessB.localStorage.getItem('arribo_theme'), 'dark');
  assert.equal(harnessB.localStorage.getItem('transit-theme'), 'dark');
  assert.deepEqual(harnessB.mapInstances[0].themeCalls, ['dark']);

  harnessB.dispatch(harnessB.elements.btnTheme, 'click');
  assert.equal(harnessB.elements.documentElement.getAttribute('data-theme'), 'light');
  assert.deepEqual(harnessB.mapInstances[0].themeCalls, ['dark', 'light']);

  // 7c. initTheme fallback with TransitUtils.getStoredTheme / setStoredTheme (without initThemeToggle)
  let stored = 'dark';
  const setStoredCalls = [];
  const harnessC = createPlannerDomHarness({
    TransitUtils: {
      esc: s => String(s ?? ''),
      attachCombobox: () => ({ open() {}, close() {} }),
      getStoredTheme: () => stored,
      setStoredTheme: (t) => {
        stored = t;
        setStoredCalls.push(t);
        harnessC.elements.documentElement.setAttribute('data-theme', t);
      }
    }
  });
  new harnessC.PlannerPageApp();
  assert.deepEqual(setStoredCalls, ['dark']);
  harnessC.dispatch(harnessC.elements.btnTheme, 'click');
  assert.deepEqual(setStoredCalls, ['dark', 'light']);

  // 7d. initMap catch path when TransitMap constructor throws
  const harnessD = createPlannerDomHarness({
    TransitMap: class ThrowingTransitMap {
      constructor() {
        throw new Error('Leaflet failed');
      }
    }
  });
  const appD = new harnessD.PlannerPageApp();
  assert.equal(appD.mapController, null, 'initMap leaves mapController null on throw');
  assert.equal(harnessD.consoleErrors.length, 1, 'initMap logs error via console.error');
  assert.match(String(harnessD.consoleErrors[0][0]), /Error initializing map/);

  // 7e. setSecondaryOptionsVisibility true, false, and missing-container guard
  appA.setSecondaryOptionsVisibility(true);
  assert.equal(harnessA.elements.secondaryOptions.classList.contains('is-collapsed'), false);
  assert.equal(harnessA.elements.toggleSecondaryBtn.classList.contains('is-open'), true);
  assert.equal(harnessA.elements.toggleSecondaryBtn.getAttribute('aria-expanded'), 'true');
  assert.equal(harnessA.elements.labelSecondaryToggle.textContent, 't:plan.lessOptions');

  appA.setSecondaryOptionsVisibility(false);
  assert.equal(harnessA.elements.secondaryOptions.classList.contains('is-collapsed'), true);
  assert.equal(harnessA.elements.toggleSecondaryBtn.classList.contains('is-open'), false);
  assert.equal(harnessA.elements.toggleSecondaryBtn.getAttribute('aria-expanded'), 'false');
  assert.equal(harnessA.elements.labelSecondaryToggle.textContent, 't:plan.moreOptions');

  harnessA.elements.secondaryOptions.remove();
  appA.setSecondaryOptionsVisibility(true); // should not throw when element is absent

  // 7f. setSheetState updates classes, floating button visibility, and schedules map.invalidateSize()
  appB.currentItineraries = [{ id: 'it-1' }];
  appB.setSheetState('peek');
  assert.equal(harnessB.elements.sidebar.classList.contains('sheet-peek'), true);
  assert.equal(harnessB.elements.floatingRoutesBtn.style.display, 'flex');
  harnessB.advanceTimersByTime(320);
  assert.equal(harnessB.mapInstances[0].invalidateSizeCalls, 1);

  ok('initTheme (delegate + fallbacks), initMap catch path, setSecondaryOptionsVisibility, and setSheetState');
}

console.log('ALL PLANNER BINDINGS & LIFECYCLE TESTS PASSED');
