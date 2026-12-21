'use strict';

/**
 * test/main_screen_tracking_vm_test.js
 *
 * Dedicated offline Node `vm` test suite for core main-screen tracking modules:
 *  - public/js/screens/main/line-status.js
 *      (resolveBusForDeparture, focusBusOnMap, maybeAutoPickActiveDirection,
 *       getDirectionsForLine, localizeDirName, renderDirectionButtons)
 *  - public/js/screens/main/traffic-overlay.js
 *      (setupTrafficEvents click handler: toggles, rail guard, AbortController,
 *       stale-response discard, segment rendering, error logging)
 *  - public/js/screens/main/departures.js
 *      (getTargetCardElements, applyTargetLineTag, renderTargetCardLoading,
 *       renderTargetCard)
 */

const assert = require('node:assert/strict');
const {
  createDeferred,
  createAbortError,
  createMockElement,
  createMainScreenHarness,
  flushMicrotasks
} = require('./helpers/mainScreenHarness.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing main-screen tracking modules in offline VM suite...');

function runResolveBusForDepartureTests() {
  const { createApp } = createMainScreenHarness();

  // 1. Empty bus list, missing dep, and non-live departure guards
  {
    const app = createApp({ activeLineData: { activeBuses: [] } });
    assert.equal(app.resolveBusForDeparture({ isRealTime: true }), null, 'empty buses returns null');

    app.activeLineData = {
      activeBuses: [{ vehicleId: 'V1', lat: 41.5000, lon: 2.4000, fromSeq: 2 }]
    };
    assert.equal(app.resolveBusForDeparture(null), null, 'null dep returns null');
    assert.equal(
      app.resolveBusForDeparture({ departureTime: '10:00', isRealTime: false, isEstimated: false }),
      null,
      'scheduled-only non-live dep returns null'
    );
    ok('resolveBusForDeparture guards empty buses, null departure, and non-live departures');
  }

  // 2. Tier 1: explicit vehicleId / tripId matching via mapController.isBusSelected
  {
    const buses = [
      { vehicleId: 'VEH_10', tripId: 'TRIP_10', lat: 41.5010, lon: 2.4010, fromSeq: 2 },
      { vehicleId: 'VEH_20', tripId: 'TRIP_20', lat: 41.5020, lon: 2.4020, fromSeq: 4 }
    ];
    const selectedChecks = [];
    const app = createApp({
      activeLineData: { activeBuses: buses },
      mapController: {
        isBusSelected(bus, targetId) {
          selectedChecks.push([bus.vehicleId, targetId]);
          return bus.vehicleId === targetId || bus.tripId === targetId;
        }
      }
    });

    const byVehicle = app.resolveBusForDeparture({ vehicleId: '  VEH_20  ' });
    assert.equal(byVehicle.vehicleId, 'VEH_20', 'matches trimmed vehicleId via mapController.isBusSelected');

    const byTrip = app.resolveBusForDeparture({ tripId: 'TRIP_10' });
    assert.equal(byTrip.vehicleId, 'VEH_10', 'matches tripId via mapController.isBusSelected');

    // Unmatched explicit ID falls through to coordinate tier
    const fallbackByCoord = app.resolveBusForDeparture({
      vehicleId: 'UNKNOWN_VEH',
      busCoords: { lat: 41.5014, lon: 2.4014 }
    });
    assert.equal(fallbackByCoord.vehicleId, 'VEH_10', 'falls through to coordinate tier when explicit ID does not match');
    assert.ok(selectedChecks.some(([, id]) => id === 'UNKNOWN_VEH'), 'explicit matcher was consulted before fallthrough');
    ok('resolveBusForDeparture Tier 1 matches vehicleId/tripId and falls through on miss');
  }

  // 3. Tier 2: 0.001-degree coordinate fallback
  {
    const buses = [
      { vehicleId: 'VEH_A', lat: 41.5100, lon: 2.4100, fromSeq: 1 },
      { vehicleId: 'VEH_B', lat: 41.5200, lon: 2.4200, fromSeq: 2 }
    ];
    const app = createApp({ activeLineData: { activeBuses: buses } });

    const withinTol = app.resolveBusForDeparture({
      busCoords: { lat: 41.5195, lon: 2.4204 }
    });
    assert.equal(withinTol.vehicleId, 'VEH_B', 'matches bus within 0.001 degree in lat and lon');

    const outsideTol = app.resolveBusForDeparture({
      busCoords: { lat: 41.5215, lon: 2.4200 }
    });
    assert.equal(outsideTol, null, 'does not match bus outside 0.001 degree when stopSeq is null');
    ok('resolveBusForDeparture Tier 2 enforces 0.001-degree coordinate matching');
  }

  // 4. Stop-sequence lookup across id, gtfsStopId, code, mouteStopId (explicit seq & index+1 fallback)
  {
    const stops = [
      { id: 'ID_1', seq: 1 },
      { id: 'ID_2', gtfsStopId: 'GTFS_2' }, // no seq -> falls back to sIndex + 1 = 2
      { id: 'ID_3', code: 'CODE_3', seq: 5 },
      { id: 'ID_4', mouteStopId: 'MOUTE_4', seq: 8 }
    ];
    const buses = [
      { vehicleId: 'V_SEQ1', fromSeq: 1 },
      { vehicleId: 'V_SEQ2', currentStopSeq: 2 },
      { vehicleId: 'V_SEQ5', fromSeq: 5 },
      { vehicleId: 'V_SEQ8', currentStopSeq: 8 }
    ];
    const app = createApp({
      activeLineData: { stops, activeBuses: buses }
    });

    assert.equal(app.resolveBusForDeparture({ isRealTime: true }, null, 'ID_1', 0).vehicleId, 'V_SEQ1', 'resolves stop by id');
    assert.equal(app.resolveBusForDeparture({ isRealTime: true }, null, 'GTFS_2', 0).vehicleId, 'V_SEQ2', 'resolves stop by gtfsStopId with sIndex+1 seq fallback');
    assert.equal(app.resolveBusForDeparture({ isRealTime: true }, null, 'CODE_3', 0).vehicleId, 'V_SEQ5', 'resolves stop by code');
    assert.equal(app.resolveBusForDeparture({ isRealTime: true }, null, 'MOUTE_4', 0).vehicleId, 'V_SEQ8', 'resolves stop by mouteStopId');
    assert.equal(app.resolveBusForDeparture({ isRealTime: true }, null, 'NO_SUCH_STOP', 0), null, 'unknown stopId leaves stopSeq null and returns null');
    ok('resolveBusForDeparture resolves stopSeq across id, gtfsStopId, code, and mouteStopId');
  }

  // 5. Tier 3: direction-filtered upstream stopSeq sorting & depIndex selection
  {
    const buses = [
      { vehicleId: 'WRONG_DIR', direction: '0', fromSeq: 5 },
      { vehicleId: 'PAST_STOP', direction: '1', fromSeq: 7 },
      { vehicleId: 'ZERO_SEQ', direction: '1', fromSeq: 0 },
      { vehicleId: 'FAR_UPSTREAM', direction: '1', fromSeq: 2 },
      { vehicleId: 'CLOSEST_UPSTREAM', direction: '1', currentStopSeq: 6 },
      { vehicleId: 'NO_DIR_MID', fromSeq: 4 }
    ];
    const app = createApp({ activeLineData: { activeBuses: buses } });

    const dep = { isEstimated: true, direction: '1' };
    assert.equal(app.resolveBusForDeparture(dep, 6, null, 0).vehicleId, 'CLOSEST_UPSTREAM', 'depIndex 0 picks closest upstream bus (currentStopSeq 6)');
    assert.equal(app.resolveBusForDeparture(dep, 6, null, 1).vehicleId, 'NO_DIR_MID', 'depIndex 1 picks next upstream bus (unspecified direction allowed)');
    assert.equal(app.resolveBusForDeparture(dep, 6, null, 2).vehicleId, 'FAR_UPSTREAM', 'depIndex 2 picks furthest upstream bus');
    assert.equal(app.resolveBusForDeparture(dep, 6, null, 3), null, 'out-of-range depIndex returns null');
    ok('resolveBusForDeparture Tier 3 filters by direction/upstream seq, sorts closest first, and indexes by depIndex');
  }
}

async function runFocusBusOnMapTests() {
  // 1. Trail fetch success, line color fallback, stale-response discard, and error suppression
  {
    const h = createMainScreenHarness();
    const mapContainer = h.getOrCreate('map-container');
    const stopModal = h.getOrCreate('stop-modal-backdrop', { classes: ['active'] });

    const renderedTrails = [];
    const highlighted = [];
    const popups = [];
    let modalClosed = 0;
    let cockpitRenders = 0;

    const app = h.createApp({
      activeLineId: 'L1',
      activeLineData: {
        color: '#22c55e',
        activeBuses: [
          { vehicleId: 'BUS_1', lat: 41.5000, lon: 2.4000, fromSeq: 3 },
          { vehicleId: 'BUS_2', lat: 41.5050, lon: 2.4050, fromSeq: 4 }
        ]
      },
      mapController: {
        isBusSelected(bus, targetId) { return bus.vehicleId === targetId; },
        highlightBus(id, zoom, coords) { highlighted.push({ id, zoom, coords }); },
        openBusPopup(id) { popups.push(id); },
        renderVehicleTrail(trail, color) { renderedTrails.push({ trail: JSON.parse(JSON.stringify(trail)), color }); }
      },
      closeStopModal() {
        modalClosed++;
        stopModal.classList.remove('active');
      },
      renderTelemetryCockpit() {
        cockpitRenders++;
      }
    });

    // 1a. Successful trail fetch renders with activeLineData.color
    const trailDef1 = createDeferred();
    h.setFetch(() => trailDef1.promise);

    app.focusBusOnMap('BUS_1');
    assert.equal(modalClosed, 1, 'closes active stop modal before focusing bus');
    assert.equal(app.selectedVehicleId, 'BUS_1', 'updates selectedVehicleId');
    assert.equal(highlighted.length, 1, 'highlights bus on map');
    assert.equal(popups[0], 'BUS_1', 'opens bus popup');
    assert.equal(mapContainer.scrollCalls.length, 1, 'scrolls map container into view');
    assert.equal(cockpitRenders, 1, 'refreshes telemetry cockpit');
    assert.equal(h.fetchCalls[0].url, '/api/vehicle/BUS_1/trail', 'requests vehicle trail endpoint');

    trailDef1.resolve({
      async json() {
        return { success: true, trail: [[41.500, 2.400], [41.501, 2.401]] };
      }
    });
    await flushMicrotasks();
    assert.equal(renderedTrails.length, 1, 'renders trail when length > 1');
    assert.equal(renderedTrails[0].color, '#22c55e', 'passes active line color to renderVehicleTrail');

    // 1b. Stale trail response discarded if selectedVehicleId changed in flight
    const trailDef2 = createDeferred();
    h.setFetch(() => trailDef2.promise);
    app.focusBusOnMap('BUS_2');
    app.selectedVehicleId = 'BUS_1';
    trailDef2.resolve({
      async json() {
        return { success: true, trail: [[41.505, 2.405], [41.506, 2.406]] };
      }
    });
    await flushMicrotasks();
    assert.equal(renderedTrails.length, 1, 'discards stale trail response after switching vehicle');

    // 1c. Trail fetch rejection is caught cleanly without unhandled rejection or warnings
    h.setFetch(() => Promise.reject(new Error('offline network error')));
    app.focusBusOnMap('BUS_1');
    await flushMicrotasks();
    assert.equal(renderedTrails.length, 1, 'failed trail fetch does not render trail');
    assert.equal(h.warnings.length, 0, 'trail fetch error is swallowed quietly');
    assert.equal(h.errors.length, 0, 'trail fetch error produces no console.error');

    // 1d. Fallback to buses[0] when no vehicleId/coords provided, and default color #38bdf8
    app.activeLineData.color = '';
    h.setFetch(async () => ({
      async json() {
        return { success: true, trail: [[41.500, 2.400], [41.502, 2.402]] };
      }
    }));
    app.focusBusOnMap(null, null);
    await flushMicrotasks();
    assert.equal(app.selectedVehicleId, 'BUS_1', 'falls back to first active bus');
    assert.equal(renderedTrails.length, 2, 'renders trail for fallback bus');
    assert.equal(renderedTrails[1].color, '#38bdf8', 'falls back to default trail color #38bdf8');
  }

  // 2. No-bus fallback focuses target stop or fits route bounds and scrolls .explorer-grid
  {
    const h = createMainScreenHarness();
    const gridEl = createMockElement('explorer-grid');
    h.setQuerySelector((sel) => (sel === '.explorer-grid' ? gridEl : null));

    const focusedStops = [];
    let fitBoundsCount = 0;
    const app = h.createApp({
      activeLineData: { activeBuses: [] },
      allStops: [{ id: 'S99', lat: 41.5300, lon: 2.4300 }],
      mapController: {
        focusTargetStop(lat, lon) { focusedStops.push([lat, lon]); },
        fitRouteBounds() { fitBoundsCount++; }
      }
    });

    app.focusBusOnMap(null, null, null, 'S99');
    assert.equal(focusedStops.length, 1, 'focuses target stop when no bus is available');
    assert.deepEqual(focusedStops[0], [41.5300, 2.4300]);
    assert.equal(gridEl.scrollCalls.length, 1, 'scrolls .explorer-grid when #map-container is absent');

    app.focusBusOnMap(null, null, null, null);
    assert.equal(fitBoundsCount, 1, 'fits route bounds when neither bus nor stopId is available');
    ok('focusBusOnMap handles modal close, trail rendering, stale discard, error catch, and no-bus fallbacks');
  }
}

async function runDirectionHelperTests() {
  // 1. maybeAutoPickActiveDirection
  {
    const h = createMainScreenHarness();
    const switched = [];
    const app = h.createApp({
      activeLineId: 'L2',
      activeDirection: '1',
      switchDirection(dir, opts) {
        switched.push({ dir, opts: JSON.parse(JSON.stringify(opts)) });
      }
    });

    // 1a. Early exit when current direction already has an active (non-stale) bus
    await app.maybeAutoPickActiveDirection(
      'L2',
      '1',
      { activeBuses: [{ vehicleId: 'V1', stale: false }] },
      { directions: [{ dirId: '1' }, { dirId: '0' }] }
    );
    assert.equal(h.fetchCalls.length, 0, 'does not probe other directions when current direction has active buses');

    // 1b. Early exit when no other directions exist (filters out 'both' and duplicates)
    await app.maybeAutoPickActiveDirection(
      'L2',
      '1',
      { activeBuses: [{ vehicleId: 'V_STALE', stale: true }] },
      { directions: [{ dirId: '1' }, { dirId: 'both' }, { dirId: '1' }] }
    );
    assert.equal(h.fetchCalls.length, 0, 'does not probe when only current direction or both exist');

    // 1c. Single active other direction -> caches response and auto-switches
    const probeData = { id: 'L2', activeBuses: [{ vehicleId: 'V_OTHER', stale: false }] };
    h.setFetch(async (url) => {
      assert.equal(url, '/api/line/L2?direction=0');
      return { async json() { return { success: true, data: probeData }; } };
    });

    await app.maybeAutoPickActiveDirection(
      'L2',
      '1',
      { activeBuses: [{ vehicleId: 'V_STALE', stale: true }] },
      { directions: [{ dirId: '1' }, { dirId: '0' }, { dirId: 'both' }] }
    );
    assert.equal(app.lineCache.get('L2_0'), probeData, 'caches probed direction data via setLineCache');
    assert.equal(switched.length, 1, 'auto-switches when exactly one other direction has active buses');
    assert.deepEqual(switched[0], { dir: '0', opts: { auto: true } });

    // 1d. Stale-line cancellation: if user switches line while probe is in flight, do not switch
    const staleDef = createDeferred();
    h.setFetch(() => staleDef.promise);
    const pendingPromise = app.maybeAutoPickActiveDirection(
      'L2',
      '1',
      { activeBuses: [] },
      { directions: [{ dirId: '1' }, { dirId: '0' }] }
    );
    app.activeLineId = 'L3';
    staleDef.resolve({
      async json() {
        return { success: true, data: { activeBuses: [{ vehicleId: 'V_LATE', stale: false }] } };
      }
    });
    await pendingPromise;
    assert.equal(switched.length, 1, 'cancels auto-switch when activeLineId changed during probe');

    // 1e. Probe error tolerance and no-switch when 0 or 2+ directions are active
    app.activeLineId = 'L2';
    app.activeDirection = '1';
    h.setFetch(async (url) => {
      if (url.endsWith('direction=0')) throw new Error('probe failed');
      return { async json() { return { success: true, data: { activeBuses: [] } }; } };
    });
    await app.maybeAutoPickActiveDirection(
      'L2',
      '1',
      { activeBuses: [] },
      { directions: [{ dirId: '1' }, { dirId: '0' }, { dirId: '2' }] }
    );
    assert.equal(switched.length, 1, 'ignores probe errors and does not switch when no direction is active');

    h.setFetch(async () => ({
      async json() {
        return { success: true, data: { activeBuses: [{ vehicleId: 'V_X', stale: false }] } };
      }
    }));
    await app.maybeAutoPickActiveDirection(
      'L2',
      '1',
      { activeBuses: [] },
      { directions: [{ dirId: '1' }, { dirId: '0' }, { dirId: '2' }] }
    );
    assert.equal(switched.length, 1, 'does not auto-switch when multiple other directions are active');
    ok('maybeAutoPickActiveDirection handles active guards, caching, single-dir switch, errors, and stale-line cancellation');
  }

  // 2. getDirectionsForLine & localizeDirName
  {
    const { createApp } = createMainScreenHarness();
    const app = createApp({
      availableLines: [
        { id: 'L5', directions: [{ dirId: '1', name: 'Cap a Nord' }] }
      ]
    });

    const fromData = app.getDirectionsForLine('L5', { directions: [{ dirId: '0', name: 'Cap a Sud' }] });
    assert.equal(fromData.length, 1);
    assert.equal(fromData[0].dirId, '0', 'prefers lineData.directions when non-empty');

    const fromMeta = app.getDirectionsForLine('L5', { directions: [] });
    assert.equal(fromMeta.length, 1);
    assert.equal(fromMeta[0].name, 'Cap a Nord', 'falls back to availableLines metadata');

    const emptyDirs = app.getDirectionsForLine('UNKNOWN', null);
    assert.equal(Array.isArray(emptyDirs) && emptyDirs.length === 0, true, 'returns empty array when no metadata found');

    assert.equal(app.localizeDirName(''), '', 'empty string returns empty string');
    assert.equal(app.localizeDirName(null), '', 'null returns empty string');
    assert.equal(app.localizeDirName('Cap a Hospital'), 'rail.toward[name=Hospital]', 'localizes "Cap a ..." via TransitUtils.t');
    assert.equal(app.localizeDirName('  cap a Estació Central  '), 'rail.toward[name=Estació Central]', 'handles case-insensitive "cap a"');
    assert.equal(app.localizeDirName('Circular Nord'), 'Circular Nord', 'leaves non-"Cap a" names unchanged');
    ok('getDirectionsForLine and localizeDirName cover metadata fallback and Cap a localization');
  }

  // 3. renderDirectionButtons (single-direction fallback vs multi-direction + toolbar + pills)
  {
    const h = createMainScreenHarness();
    const container = h.getOrCreate('direction-toggle-group');
    const toolbar = h.getOrCreate('stops-card-dir-toolbar');
    const pills = h.getOrCreate('stops-card-dir-pills');
    pills.innerHTML = '<span>stale-pill</span>';

    const app = h.createApp({
      activeLineId: 'L1',
      activeLineData: { directions: [] },
      availableLines: []
    });

    // 3a. Empty directions -> single-direction button, hidden toolbar, cleared pills
    app.renderDirectionButtons([], '1');
    assert.ok(container.innerHTML.includes('data-dir-id="1"'), 'single-direction fallback sets data-dir-id="1"');
    assert.ok(container.innerHTML.includes('line.singleDir'), 'single-direction fallback renders localized label');
    assert.equal(toolbar.style.display, 'none', 'hides toolbar for single-direction line');
    assert.equal(toolbar.innerHTML, '', 'clears toolbar HTML for single-direction line');
    assert.equal(pills.innerHTML, '', 'clears stops-card-dir-pills');

    // 3b. Multi-direction via getDirectionsForLine fallback, with XSS escaping and 'both' active
    app.availableLines = [
      {
        id: 'L1',
        directions: [
          { dirId: '0', name: 'Cap a Centre <A>' },
          { id: '1', name: 'Estació "Nord"' }
        ]
      }
    ];
    app.renderDirectionButtons(null, 'both');
    assert.ok(container.innerHTML.includes('data-dir-id="0"'), 'renders first direction using dirId');
    assert.ok(container.innerHTML.includes('data-dir-id="1"'), 'renders second direction using id fallback');
    assert.ok(container.innerHTML.includes('rail.toward[name=Centre &lt;A&gt;]'), 'escapes localized direction label');
    assert.ok(container.innerHTML.includes('Estació &quot;Nord&quot;'), 'escapes quotes in direction label');
    assert.ok(container.innerHTML.includes('class="btn-direction active" data-dir-id="both"'), 'marks both button active when currentDir is both');
    assert.equal(toolbar.style.display, 'flex', 'shows toolbar for multi-direction line');
    assert.ok(toolbar.innerHTML.includes('➔ '), 'uses forward arrow icon for first direction tab');
    assert.ok(toolbar.innerHTML.includes('⬅ '), 'uses reverse arrow icon for subsequent direction tab');
    assert.ok(toolbar.innerHTML.includes('⇄ line.both'), 'includes both-directions tab in toolbar');

    // 3c. Active state on specific direction
    app.renderDirectionButtons(app.availableLines[0].directions, '0');
    assert.ok(container.innerHTML.includes('class="btn-direction active" data-dir-id="0"'), 'marks matching dirId button active');
    assert.ok(toolbar.innerHTML.includes('class="btn-stops-dir-tab active" data-dir-id="0"'), 'marks matching dirId toolbar tab active');
    ok('renderDirectionButtons renders single-direction fallback and multi-direction DOM output');
  }
}

async function runTrafficOverlayTests() {
  // 1. Missing button guard
  {
    const h = createMainScreenHarness();
    const app = h.createApp();
    assert.doesNotThrow(() => app.setupTrafficEvents(), 'setupTrafficEvents is a no-op when toggle button is missing');
  }

  // 2. Full click-handler matrix: toggle-off, no-active-line, rail guard, fetch, abort, stale-response, warning
  {
    const h = createMainScreenHarness();
    const btn = h.getOrCreate('btn-map-toggle-traffic');
    const heatmapCalls = [];
    let dirRenders = 0;
    let scheduleRenders = 0;

    const app = h.createApp({
      isTrafficVisible: false,
      activeLineId: null,
      activeDirection: '1',
      activeLineData: { directions: [{ dirId: '1', name: 'Dir 1' }] },
      _scheduleData: { rows: [] },
      mapController: {
        toggleTrafficHeatmap(visible, segments) {
          heatmapCalls.push({
            visible,
            segments: segments ? JSON.parse(JSON.stringify(segments)) : undefined
          });
        }
      },
      renderDirectionButtons() { dirRenders++; },
      renderLineSchedule() { scheduleRenders++; }
    });

    app.setupTrafficEvents();

    // 2a. No active line -> resets active class & hides heatmap, no fetch
    await Promise.all(btn.click());
    assert.equal(btn.classList.contains('active'), false, 'removes active class when no active line is selected');
    assert.deepEqual(heatmapCalls.at(-1), { visible: false, segments: undefined }, 'hides heatmap when no active line');
    assert.equal(h.fetchCalls.length, 0, 'does not fetch traffic without activeLineId');

    // 2b. Toggle off from visible state -> hides heatmap and exits early
    app.isTrafficVisible = true;
    btn.classList.add('active');
    await Promise.all(btn.click());
    assert.equal(app.isTrafficVisible, false, 'flips isTrafficVisible to false');
    assert.equal(btn.classList.contains('active'), false, 'removes active class on toggle-off');
    assert.deepEqual(heatmapCalls.at(-1), { visible: false, segments: undefined }, 'hides heatmap on toggle-off');
    assert.equal(h.fetchCalls.length, 0, 'does not fetch on toggle-off');

    // 2c. Rail line guard via TransitUtils.isRailLineId
    app.activeLineId = 'rodalies:R1';
    app.isTrafficVisible = false;
    await Promise.all(btn.click());
    assert.equal(btn.classList.contains('active'), false, 'rail line removes active class');
    assert.equal(h.fetchCalls.length, 0, 'rail line does not fetch bus traffic segments');
    assert.equal(dirRenders, 1, 'refreshes direction buttons when activeLineId is present');
    assert.equal(scheduleRenders, 1, 'refreshes schedule when _scheduleData is present');

    // 2d. Valid bus line fetch & segment rendering (with default '0' direction when activeDirection is empty)
    app.activeLineId = 'L1';
    app.activeDirection = '';
    app.isTrafficVisible = false;
    const segments = [{ from: [41.500, 2.400], to: [41.505, 2.405], speedKmh: 18 }];
    h.setFetch(async (url, init) => {
      assert.equal(url, '/api/mataro/line/L1/traffic?direction=0');
      assert.ok(init.signal && typeof init.signal.aborted === 'boolean', 'passes AbortController signal to fetch');
      return { async json() { return { success: true, segments }; } };
    });

    await Promise.all(btn.click());
    assert.equal(btn.classList.contains('active'), true, 'keeps active class on valid bus line');
    assert.deepEqual(heatmapCalls.at(-1), { visible: true, segments }, 'renders valid traffic segments');

    // 2e. Rapid clicks supersede previous AbortController and suppress AbortError without warning
    app.activeLineId = 'L1';
    app.activeDirection = '1';
    app.isTrafficVisible = false;
    const pendingSignals = [];
    const req1 = createDeferred();
    const req2 = createDeferred();
    let reqIdx = 0;
    h.setFetch((_url, init) => {
      pendingSignals.push(init.signal);
      const current = reqIdx++ === 0 ? req1 : req2;
      init.signal.addEventListener('abort', () => {
        current.reject(createAbortError());
      });
      return current.promise;
    });

    const firstClick = Promise.all(btn.click());
    assert.equal(pendingSignals.length, 1);
    assert.equal(pendingSignals[0].aborted, false, 'first request signal starts unaborted');

    // Force a second rapid activation while first is still in flight
    app.isTrafficVisible = false;
    const secondClick = Promise.all(btn.click());
    assert.equal(pendingSignals.length, 2);
    assert.equal(pendingSignals[0].aborted, true, 'second click aborts first AbortController signal');

    const segments2 = [{ from: [41.510, 2.410], to: [41.515, 2.415], speedKmh: 24 }];
    req2.resolve({ async json() { return { success: true, segments: segments2 }; } });
    await Promise.all([firstClick, secondClick]);
    assert.equal(h.warnings.length, 0, 'AbortError is suppressed without console.warn');
    assert.deepEqual(heatmapCalls.at(-1), { visible: true, segments: segments2 }, 'renders segments from winning second request');

    // 2f. Stale-response discard after line change and after direction change
    const beforeStaleCount = heatmapCalls.length;
    app.isTrafficVisible = false;
    const staleLineDef = createDeferred();
    h.setFetch(() => staleLineDef.promise);
    const staleLineClick = Promise.all(btn.click());
    app.activeLineId = 'L2';
    staleLineDef.resolve({ async json() { return { success: true, segments }; } });
    await staleLineClick;
    assert.equal(heatmapCalls.length, beforeStaleCount, 'discards stale traffic response after activeLineId changes');

    app.isTrafficVisible = false;
    app.activeDirection = '0';
    const staleDirDef = createDeferred();
    h.setFetch(() => staleDirDef.promise);
    const staleDirClick = Promise.all(btn.click());
    app.activeDirection = '1';
    staleDirDef.resolve({ async json() { return { success: true, segments }; } });
    await staleDirClick;
    assert.equal(heatmapCalls.length, beforeStaleCount, 'discards stale traffic response after activeDirection changes');

    // 2g. Non-abort network error logs console.warn
    app.isTrafficVisible = false;
    h.setFetch(() => Promise.reject(new Error('network boom')));
    await Promise.all(btn.click());
    assert.equal(h.warnings.length, 1, 'logs warning on non-abort traffic fetch error');
    assert.equal(h.warnings[0][0], 'Traffic fetch error:');
    assert.equal(h.warnings[0][1].message, 'network boom');
    ok('setupTrafficEvents covers missing button, toggle-off, no-line, rail guard, abort superseding, stale discard, and warning logs');
  }
}

function runTargetCardTests() {
  // 1. renderTargetCardLoading (exercises getTargetCardElements & applyTargetLineTag)
  {
    const h = createMainScreenHarness();
    const titleEl = h.getOrCreate('target-stop-title');
    const codeEl = h.getOrCreate('target-stop-code');
    const dirSubEl = h.getOrCreate('target-direction-sub');
    const etaBigEl = h.getOrCreate('eta-big-display', { classes: ['is-empty-state'] });
    const etaClockEl = h.getOrCreate('eta-clock-display');
    const etaPillEl = h.getOrCreate('eta-status-pill');
    const etaStatusText = h.getOrCreate('eta-status-text');
    const lineTagEl = h.getOrCreate('target-line-tag');
    const destEl = h.getOrCreate('next-bus-dest');
    const opEl = h.getOrCreate('target-operator-name');
    const depContainer = h.getOrCreate('departures-list-container');
    const depBadge = h.getOrCreate('dep-count-badge');

    const app = h.createApp();

    // 1a. Default stopName/stopCode, explicit color with contrastInk styling, fallback agency & direction
    app.renderTargetCardLoading({ id: 'L9', color: '#004488' });
    assert.equal(titleEl.textContent, 'stop.selected', 'uses default localized stopName when undefined');
    assert.equal(codeEl.textContent, '...', 'uses default "..." stopCode');
    assert.equal(dirSubEl.textContent, 'stop.loadSchedules', 'falls back to stop.loadSchedules when directions missing');
    assert.equal(lineTagEl.textContent, 'L9', 'uses lData.id when code is absent');
    assert.equal(lineTagEl.classList.contains('target-line-pill'), true, 'adds target-line-pill class');
    assert.equal(lineTagEl.style.background, '#004488', 'applies line color background');
    assert.equal(lineTagEl.style.color, '#ffffff', 'applies high-contrast ink for dark background');
    assert.equal(destEl.textContent, 'stop.loadSync', 'falls back to stop.loadSync when destName and directions missing');
    assert.equal(opEl.textContent, 'stop.operatorFallback', 'falls back to stop.operatorFallback when agency missing');
    assert.equal(etaBigEl.classList.contains('is-empty-state'), false, 'removes is-empty-state during loading');
    assert.ok(etaBigEl.innerHTML.includes('eta-loading-box') && etaBigEl.innerHTML.includes('stop.loadSync'), 'renders ETA loading box');
    assert.ok(etaClockEl.innerHTML.includes('cockpit-val-loading') && etaClockEl.innerHTML.includes('stop.loadNext'), 'renders clock loading box');
    assert.equal(etaPillEl.className, 'eta-status-pill', 'resets status pill className');
    assert.ok(etaStatusText.innerHTML.includes('stop.loadGps'), 'renders GPS loading status');
    assert.ok(depContainer.innerHTML.includes('departures-loading-placeholder') && depContainer.innerHTML.includes('stop.loadDepartures'), 'renders departures loading placeholder');
    assert.equal(depBadge.textContent, '...', 'sets dep-count-badge to "..."');

    // 1b. Explicit stopName/stopCode/destName, light line color contrast, code & agency fields
    app.renderTargetCardLoading(
      { code: 'C-1', color: '#ffee00', agency: 'Mataró Bus', directions: [{ name: 'Dir A' }] },
      'Plaça Central',
      '402',
      'Hospital'
    );
    assert.equal(titleEl.textContent, 'Plaça Central');
    assert.equal(codeEl.textContent, '402');
    assert.equal(dirSubEl.textContent, 'Dir A');
    assert.equal(destEl.textContent, 'Hospital');
    assert.equal(opEl.textContent, 'Mataró Bus');
    assert.equal(lineTagEl.textContent, 'C-1');
    assert.equal(lineTagEl.style.color, '#111315', 'applies dark contrast ink for bright yellow background');

    // 1c. Fallback 'C-10' when neither code nor id is present on lData
    app.renderTargetCardLoading({}, 'Stop X');
    assert.equal(lineTagEl.textContent, 'C-10', 'falls back to C-10 tag text when code and id are missing');
    ok('renderTargetCardLoading covers default labels, line-tag contrast styling, and loading placeholders');
  }

  // 2. renderTargetCard (populated state, calendar escaping, select sync, links, favs, _railPending, renderRailPanel)
  {
    const h = createMainScreenHarness();
    const titleEl = h.getOrCreate('target-stop-title');
    const codeEl = h.getOrCreate('target-stop-code');
    const dirSubEl = h.getOrCreate('target-direction-sub');
    const etaBigEl = h.getOrCreate('eta-big-display');
    const etaClockEl = h.getOrCreate('eta-clock-display');
    h.getOrCreate('eta-status-pill');
    h.getOrCreate('eta-status-text');
    const lineTagEl = h.getOrCreate('target-line-tag');
    const destEl = h.getOrCreate('next-bus-dest');
    const opEl = h.getOrCreate('target-operator-name');
    const mapsLinkEl = h.getOrCreate('target-maps-link');
    const planAction = h.getOrCreate('btn-target-plan-from');
    const favBtn = h.getOrCreate('btn-target-toggle-fav');
    const favStar = h.getOrCreate('target-fav-star');
    const favText = h.getOrCreate('target-fav-text');
    const targetSelect = h.getOrCreate('target-stop-select', {
      tagName: 'SELECT',
      value: 'OTHER',
      options: [
        { value: 'OTHER' },
        { value: 'S_ID_1' },
        { value: 'S_CODE_2' },
        { value: 'S_MOUTE_3' }
      ]
    });
    h.getOrCreate('departures-list-container');
    h.getOrCreate('dep-count-badge');

    const railPanelCalls = [];
    const etaCalls = [];
    const depCalls = [];

    const app = h.createApp({
      favoriteStops: [{ id: 'S_ID_1' }],
      renderRailPanel(lData) { railPanelCalls.push(lData); },
      renderEtaDisplay(next, big, clock, pill, status) {
        etaCalls.push({ next, big, clock, pill, status });
      },
      renderDeparturesInto(containerId, badgeId, deps) {
        depCalls.push({ containerId, badgeId, count: deps.length });
      }
    });

    // 2a. Populated stop with coordinates, calendarTag (XSS), matching id in select, favorite = true
    const lineData = { code: 'L1', color: '#0ea5e9', agency: 'Mataró Bus', directions: [{ name: 'Dir Fallback' }] };
    const populatedData = {
      targetStop: { id: 'S_ID_1', code: 'C01', name: 'Estació Central', lat: 41.5400, lon: 2.4400 },
      directionName: 'Cap a <Centre>',
      calendarInfo: { calendarTag: 'FEINER <2026>' },
      nextBus: { destination: 'Parc Central', minutesAway: 4 },
      upcomingDepartures: [{ departureTime: '10:05', minutesAway: 4 }]
    };

    app.renderTargetCard(populatedData, lineData);
    assert.equal(titleEl.textContent, 'Estació Central');
    assert.equal(codeEl.textContent, 'C01');
    assert.ok(dirSubEl.innerHTML.includes('Cap a &lt;Centre&gt;'), 'escapes directionName when calendarTag is present');
    assert.ok(dirSubEl.innerHTML.includes('calendar-tag-badge') && dirSubEl.innerHTML.includes('FEINER &lt;2026&gt;'), 'renders escaped calendarTag badge');
    assert.equal(lineTagEl.textContent, 'L1');
    assert.equal(destEl.textContent, 'Parc Central');
    assert.equal(opEl.textContent, 'Mataró Bus');
    assert.equal(targetSelect.value, 'S_ID_1', 'synchronizes target-stop-select by stop.id');
    assert.equal(mapsLinkEl.href, 'https://www.google.com/maps/dir/?api=1&destination=41.54,2.44&travelmode=walking', 'builds coordinate-based Google Maps walking URL');
    assert.equal(planAction.href, '/plan?from=Estaci%C3%B3+Central&fromId=S_ID_1&fromLat=41.54&fromLon=2.44', 'builds quick-plan link with stop name, id, and coordinates');
    assert.equal(planAction.title, 'action.departFromStopTitle[name=Estació Central]', 'sets localized quick-plan title');
    assert.equal(favBtn.classList.contains('is-favorite'), true, 'marks favorite button active');
    assert.equal(favBtn.getAttribute('aria-pressed'), 'true');
    assert.equal(favStar.textContent, '⭐');
    assert.equal(favText.textContent, 'fav.label');
    assert.equal(favBtn.title, 'fav.targetIsFav');
    assert.equal(etaCalls.length, 1, 'delegates to renderEtaDisplay when not _railPending');
    assert.equal(depCalls.length, 1, 'delegates to renderDeparturesInto when not _railPending');
    assert.equal(depCalls[0].count, 1);
    assert.equal(railPanelCalls.length, 1, 'delegates to renderRailPanel(lData)');
    assert.equal(railPanelCalls[0], lineData);

    // 2b. No coordinates -> name-based Google Maps link, no calendarTag -> textContent, select sync by code, non-favorite
    app.renderTargetCard(
      {
        targetStop: { code: 'S_CODE_2', name: 'Plaça Nord' },
        upcomingDepartures: []
      },
      { code: 'L2', directions: [{ name: 'Nord' }] }
    );
    assert.equal(dirSubEl.textContent, 'common.inService', 'falls back to common.inService when directionName and calendarTag are absent');
    assert.equal(targetSelect.value, 'S_CODE_2', 'synchronizes target-stop-select by stop.code');
    assert.equal(
      mapsLinkEl.href,
      `https://www.google.com/maps/dir/?api=1&destination=${encodeURIComponent('Plaça Nord Mataró')}&travelmode=walking`,
      'falls back to name-based Google Maps walking link when coordinates are missing'
    );
    assert.equal(favBtn.classList.contains('is-favorite'), false, 'unmarks non-favorite stop');
    assert.equal(favBtn.getAttribute('aria-pressed'), 'false');
    assert.equal(favStar.textContent, '☆');
    assert.equal(favBtn.title, 'fav.targetAdd');

    // 2c. _railPending state, select sync by mouteStopId, fallback stop name/code, empty plan title
    etaBigEl.classList.add('is-empty-state');
    const etaCallsBeforePending = etaCalls.length;
    const depCallsBeforePending = depCalls.length;
    app.renderTargetCard(
      {
        targetStop: { id: 'UNLISTED', mouteStopId: 'S_MOUTE_3' },
        directionName: 'Cap a Barcelona',
        _railPending: true
      },
      { id: 'rodalies:R1', agency: 'Rodalies' }
    );
    assert.equal(titleEl.textContent, 'stop.fallbackName', 'uses stop.fallbackName when stop.name is absent');
    assert.equal(codeEl.textContent, 'UNLISTED', 'falls back to stop.id when stop.code is absent');
    assert.equal(targetSelect.value, 'S_MOUTE_3', 'synchronizes target-stop-select by stop.mouteStopId');
    assert.equal(planAction.href, '/plan?fromId=UNLISTED', 'passes stopId in quick-plan link when stop name is absent');
    assert.equal(planAction.title, 'stop.planTitle', 'uses generic quick-plan title when stop name is missing');
    assert.equal(etaBigEl.classList.contains('is-empty-state'), false, 'removes is-empty-state during _railPending');
    assert.ok(etaBigEl.innerHTML.includes('loading-spinner-inline--lg'), 'renders large spinner during _railPending');
    assert.equal(etaClockEl.textContent, 'stop.loadDepartures', 'renders stop.loadDepartures clock label during _railPending');
    assert.equal(etaCalls.length, etaCallsBeforePending, 'skips renderEtaDisplay during _railPending');
    assert.equal(depCalls.length, depCallsBeforePending, 'skips renderDeparturesInto during _railPending');
    assert.equal(railPanelCalls.length, 3, 'still delegates to renderRailPanel during _railPending');
    ok('renderTargetCard covers populated card, calendar escaping, select sync, Maps/plan links, favorites, _railPending, and renderRailPanel');
  }
}

(async () => {
  runResolveBusForDepartureTests();
  await runFocusBusOnMapTests();
  await runDirectionHelperTests();
  await runTrafficOverlayTests();
  runTargetCardTests();
  console.log('✅ main_screen_tracking_vm_test.js passed!');
})().catch((err) => {
  console.error('❌ main_screen_tracking_vm_test.js failed:', err);
  process.exitCode = 1;
});
