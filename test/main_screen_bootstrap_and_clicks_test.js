'use strict';

/**
 * test/main_screen_bootstrap_and_clicks_test.js
 *
 * Offline Node `vm` test suite exercising real `new TransitApp()` bootstrap
 * and interactive click/lifecycle handlers across five main-screen modules:
 *  - public/js/screens/main/app-core.js
 *  - public/js/screens/main/landing-search.js
 *  - public/js/screens/main/telemetry-timeline.js
 *  - public/js/screens/main/stop-modal.js
 *  - public/js/screens/main/network-lifecycle.js
 */

const assert = require('node:assert/strict');
const {
  createMockElement,
  createMainScreenHarness,
  bootRealApp,
  flushMicrotasks
} = require('./helpers/mainScreenHarness.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing main-screen bootstrap, routing, clicks, telemetry, stop modal, and network lifecycle...');

async function runBootstrapAndRoutingTests() {
  // 1. Real `new TransitApp()` constructor, theme init, localStorage state, PWA init, landing boot
  {
    let pwaInitCalls = 0;
    const { app, harness, cleanup } = await bootRealApp({
      localStorage: {
        bad_amb_target_stops: JSON.stringify({ '1_0': '101' }),
        c10_sound: 'true'
      },
      mediaQueries: { '(prefers-color-scheme: light)': true },
      setupDom(h) {
        h.window.TransitPwa = { init() { pwaInitCalls++; } };
        h.getOrCreate('view-landing');
        h.getOrCreate('view-active-line');
        h.getOrCreate('header-line-badge');
        h.getOrCreate('header-mode-badge');
        h.getOrCreate('header-subtitle');
        h.getOrCreate('btn-theme-toggle');
      }
    });
    try {
      assert.ok(app instanceof harness.TransitApp, 'bootRealApp creates a real TransitApp instance');
      assert.deepEqual(app.targetStopsByLine, { '1_0': '101' }, 'hydrates targetStopsByLine from localStorage');
      assert.equal(app.soundEnabled, true, 'hydrates c10_sound from localStorage');
      assert.equal(app.currentTheme, 'light', 'resolves initial theme from prefers-color-scheme: light');
      assert.equal(harness.document.documentElement.getAttribute('data-theme'), 'light', 'applies data-theme attribute');
      assert.equal(pwaInitCalls, 1, 'calls TransitPwa.init() during constructor');
      assert.ok(harness.mapCalls.some(([m, id]) => m === 'constructor' && id === 'map-container'), 'constructs TransitMap');
      assert.equal(app.activeLineId, null, 'landing boot has no activeLineId');
      assert.ok(harness.getElement('view-landing').classList.contains('active'), 'landing view is active');
      assert.ok(harness.document.body.classList.contains('is-landing-view'), 'body marked as landing view');

      // Theme change via matchMedia when no theme is saved
      harness.setMediaQuery('(prefers-color-scheme: dark)', true);
      assert.equal(app.currentTheme, 'dark', 'switches theme on matchMedia change when no stored preference');
      ok('TransitApp constructor, theme init, localStorage hydration, and landing boot work');
    } finally {
      cleanup();
    }
  }

  // 2. init() with valid hash (#l1) routes directly to active line view
  {
    const { app, harness, cleanup } = await bootRealApp({
      hash: '#l1',
      setupDom(h) {
        h.getOrCreate('view-landing');
        h.getOrCreate('view-active-line');
      }
    });
    try {
      assert.equal(app.activeLineId, '1', 'hash #l1 resolves activeLineId=1');
      assert.ok(harness.getElement('view-active-line').classList.contains('active'), 'active-line view is shown');
      assert.ok(!harness.getElement('view-landing').classList.contains('active'), 'landing view is hidden');
      assert.ok(harness.document.body.classList.contains('is-active-line-view'), 'body has is-active-line-view');
      assert.ok(harness.fetchCalls.some((c) => c.url.startsWith('/api/line/1')), 'fetches active line data on hash boot');
      ok('init() routes valid hash #l1 directly to active-line workspace');
    } finally {
      cleanup();
    }
  }

  // 3. init() with unknown hash (#l999) shows line-not-found modal and falls back to landing
  {
    const { app, harness, cleanup } = await bootRealApp({
      hash: '#l999',
      setupDom(h) {
        h.getOrCreate('view-landing');
        h.getOrCreate('view-active-line');
        h.getOrCreate('landing-hero-search-input');
      }
    });
    try {
      assert.equal(app.activeLineId, null, 'unknown line resets activeLineId to null');
      assert.ok(harness.getElement('view-landing').classList.contains('active'), 'falls back to landing view');
      const overlay = harness.document.getElementById('line-not-found-overlay');
      assert.ok(overlay, 'line-not-found-overlay is appended to document.body');
      const backBtn = overlay.querySelector('#line-not-found-back');
      assert.ok(backBtn, 'line-not-found-back button exists');
      backBtn.click();
      assert.equal(harness.document.getElementById('line-not-found-overlay'), null, 'clicking back removes overlay');
      assert.equal(harness.window.location.hash, '', 'clears window.location.hash');
      ok('init() shows line-not-found modal for unknown hash and closes cleanly on back click');
    } finally {
      cleanup();
    }
  }

  // 4. setTargetEtaCache() 32-entry LRU eviction + refresh-on-hit
  {
    const harness = createMainScreenHarness();
    const app = harness.createApp({ targetEtaCache: new Map() });
    for (let i = 1; i <= 32; i++) {
      app.setTargetEtaCache(`k${i}`, { n: i });
    }
    assert.equal(app.targetEtaCache.size, 32, 'holds 32 entries at capacity');
    // Touch k1 so k2 becomes the oldest entry
    app.setTargetEtaCache('k1', { n: 100 });
    assert.equal(app.targetEtaCache.size, 32, 'updating existing key keeps size at 32');
    app.setTargetEtaCache('k33', { n: 33 });
    assert.equal(app.targetEtaCache.size, 32, 'evicts oldest when inserting 33rd key');
    assert.equal(app.targetEtaCache.has('k2'), false, 'k2 was evicted as least recently used');
    assert.equal(app.targetEtaCache.has('k1'), true, 'refreshed k1 was retained');
    assert.equal(app.targetEtaCache.get('k1').data.n, 100, 'k1 holds updated payload');
    assert.equal(app.targetEtaCache.has('k33'), true, 'newly inserted k33 is present');
    harness.cleanup();
    ok('setTargetEtaCache() enforces 32-entry LRU eviction and refresh-on-hit ordering');
  }

  // 5. fetchLines(): Mataró emergency fallback, localStorage hydration, and background /api/lines sync
  {
    // 5a. Empty localStorage + failing /api/lines -> Mataró 8-line emergency fallback
    const harness = createMainScreenHarness();
    const app = harness.createApp({
      availableLines: [],
      availableOperators: [],
      applyCatalog() { this._applyCatalogCalls = (this._applyCatalogCalls || 0) + 1; },
      renderLandingLines() { this._renderLandingCalls = (this._renderLandingCalls || 0) + 1; }
    });
    harness.setFetch(async () => { throw new Error('offline'); });
    await app.fetchLines();
    assert.equal(app.availableLines.length, 8, 'falls back to 8 Mataró emergency lines when offline and uncached');
    assert.equal(app.availableLines[0].code, 'L1', 'first emergency line is L1');
    assert.equal(app.availableLines[7].code, 'L8', 'last emergency line is L8');
    assert.ok(harness.warnings.length >= 1, 'logs warning on background sync failure');

    // 5b. Warm localStorage hydration (filters trackable !== false) + successful /api/lines sync
    const cachedLines = [
      { id: 'cached-1', code: 'C1', name: 'Cached 1', trackable: true },
      { id: 'cached-hidden', code: 'CH', name: 'Hidden', trackable: false }
    ];
    harness.storageMap.set('arribo_lines_cache', JSON.stringify(cachedLines));
    harness.storageMap.set('arribo_operators_cache', JSON.stringify([{ id: 'op1', name: 'Op 1' }]));
    const freshLines = [
      { id: '1', code: 'L1', name: 'Fresh L1', trackable: true },
      { id: '2', code: 'L2', name: 'Fresh L2', trackable: true },
      { id: 'ref-only', code: 'R0', name: 'Ref Only', trackable: false }
    ];
    const freshOps = [{ id: 'mataro', name: 'Mataró Bus', mode: 'bus' }];
    let syncObservedHydrated = false;
    harness.setFetch(async (url) => {
      assert.equal(url, '/api/lines');
      // Verify localStorage hydrated synchronously before fetch resolved
      syncObservedHydrated = app.availableLines.length === 1 && app.availableLines[0].id === 'cached-1';
      return {
        ok: true,
        status: 200,
        json: async () => ({ success: true, lines: freshLines, operators: freshOps })
      };
    });
    app.availableLines = [];
    await app.fetchLines();
    assert.equal(syncObservedHydrated, true, 'hydrates trackable lines from localStorage before /api/lines resolves');
    assert.deepEqual(app.availableLines.map((l) => l.id), ['1', '2'], 'background sync filters out non-trackable lines');
    assert.equal(app.catalogAllLines.length, 3, 'catalogAllLines keeps all lines for badge colors');
    assert.deepEqual(JSON.parse(harness.storageMap.get('arribo_lines_cache')).map((l) => l.id), ['1', '2', 'ref-only'], 'persists synced lines to localStorage');
    assert.deepEqual(JSON.parse(harness.storageMap.get('arribo_operators_cache')), freshOps, 'persists synced operators to localStorage');
    harness.cleanup();
    ok('fetchLines() covers Mataró emergency fallback, localStorage hydration, and background /api/lines sync');
  }

  // 6. showLandingView() and switchLine() workspace transitions + renderMapDirectionLegend()
  {
    const { app, harness, cleanup } = await bootRealApp({
      setupDom(h) {
        h.getOrCreate('view-landing');
        h.getOrCreate('view-active-line');
        h.getOrCreate('header-line-badge');
        h.getOrCreate('header-mode-badge');
        h.getOrCreate('header-subtitle');
        h.getOrCreate('map-direction-legend');
      }
    });
    try {
      app.switchLine('2', '0');
      await flushMicrotasks();
      assert.equal(app.activeLineId, '2', 'switchLine sets activeLineId');
      assert.equal(app.activeDirection, '0', 'switchLine sets activeDirection');
      assert.equal(harness.window.location.hash, '#l2', 'switchLine updates hash');
      assert.ok(harness.getElement('view-active-line').classList.contains('active'), 'switchLine activates line view');

      // renderMapDirectionLegend: hidden when single direction
      const legend = harness.getElement('map-direction-legend');
      app.renderMapDirectionLegend({ directions: [{ name: 'Anada' }, { name: 'Tornada' }] }, false, '#ff0000', '#0000ff');
      assert.equal(legend.hidden, true, 'legend hidden when isBoth=false');
      assert.equal(legend.children.length, 0, 'legend cleared when hidden');

      // renderMapDirectionLegend: visible with two chips and custom dot color properties
      app.renderMapDirectionLegend(
        { allDirections: [{ name: 'Cap a Hospital' }, { name: 'Cap a Estació' }] },
        true,
        '#00ea00',
        '#38bdf8'
      );
      assert.equal(legend.hidden, false, 'legend visible when isBoth=true with 2 directions');
      const dots = legend.querySelectorAll('.map-dir-legend-dot');
      assert.equal(dots.length, 2, 'renders 2 direction legend dots');
      assert.equal(dots[0].style.getPropertyValue('--dir-dot-color'), '#00ea00', 'sets primary --dir-dot-color');
      assert.equal(dots[1].style.getPropertyValue('--dir-dot-color'), '#38bdf8', 'sets secondary --dir-dot-color');

      // Transition back to landing view
      app.navigateToLanding();
      assert.equal(app.activeLineId, null, 'navigateToLanding clears activeLineId');
      assert.ok(harness.getElement('view-landing').classList.contains('active'), 'showLandingView activates landing');
      assert.ok(harness.getElement('header-line-badge').innerHTML.includes('<svg'), 'resets header brand icon');
      ok('showLandingView(), switchLine(), navigateToLanding(), and renderMapDirectionLegend() verified');
    } finally {
      cleanup();
    }
  }
}

async function runLandingSearchAndClickTests() {
  const harness = createMainScreenHarness();
  const calls = [];

  const btnHeroGeo = harness.getOrCreate('btn-hero-geo');
  const btnHeroZones = harness.getOrCreate('btn-hero-zones');
  const btnNearbyChangeZone = harness.getOrCreate('btn-nearby-change-zone');
  const btnNearbyClose = harness.getOrCreate('btn-nearby-close');
  const nearbySection = harness.getOrCreate('landing-nearby-section');
  const btnHeaderFav = harness.getOrCreate('btn-header-favorites');
  const favLinesSection = harness.getOrCreate('landing-favorite-lines-section');
  const favSection = harness.getOrCreate('landing-favorites-section');
  const btnActiveLineFav = harness.getOrCreate('btn-active-line-fav');
  const favLinesGrid = harness.getOrCreate('landing-favorite-lines-grid');
  const zoneCloseBtn = harness.getOrCreate('zone-picker-close-btn');
  const zoneBackdrop = harness.getOrCreate('zone-picker-modal-backdrop');
  const favGrid = harness.getOrCreate('landing-favorites-grid');
  const nearbyGrid = harness.getOrCreate('landing-nearby-grid');
  const container = harness.getOrCreate('landing-lines-container');
  const dropdown = harness.getOrCreate('landing-search-results-dropdown', { classes: ['active'] });

  const app = harness.createApp({
    activeLineId: null,
    favoriteLines: [],
    favoriteStops: [],
    availableLines: [],
    expandedGroups: new Set(),
    landingGroupLimits: new Map(),
    mapController: {
      focusTargetStop(lat, lon) { calls.push(['focusTargetStop', lat, lon]); }
    },
    handleNearbyStopsRequest() { calls.push(['handleNearbyStopsRequest']); },
    openZonePicker() { calls.push(['openZonePicker']); },
    closeZonePicker() { calls.push(['closeZonePicker']); },
    navigateToLanding() { calls.push(['navigateToLanding']); this.activeLineId = null; },
    toggleFavoriteLine(id) { calls.push(['toggleFavoriteLine', id]); },
    toggleFavoriteStop(id) { calls.push(['toggleFavoriteStop', id]); },
    switchLine(id) { calls.push(['switchLine', id]); },
    setTargetStop(id) { calls.push(['setTargetStop', id]); },
    inspectStop(id, name) { calls.push(['inspectStop', id, name]); },
    renderLandingLines() { calls.push(['renderLandingLines']); },
    renderLandingFilterTabs() {},
    renderLandingHeader() {},
    renderPickerFilterTabs() {},
    renderLinePickerHeader() {},
    renderLinePicker() {},
    renderLandingFavoriteLines() {},
    renderLandingFavorites() {},
    updateActiveLineFavButton() {},
    updateTargetFavButton() {},
    updateCountdownLabel() {},
    renderDirectionButtons() {},
    refreshLineDesktopI18n() { calls.push(['refreshLineDesktopI18n']); }
  });

  app.setupLandingControls();

  // 1. arribo:lang delegates to refreshLineDesktopI18n() when activeLineId is set
  app.activeLineId = '1';
  harness.document.dispatchEvent({ type: 'arribo:lang' });
  assert.ok(calls.some(([fn]) => fn === 'refreshLineDesktopI18n'), 'arribo:lang delegates to refreshLineDesktopI18n()');

  // 2. All 12 landing click listeners
  btnHeroGeo.click();
  btnHeroZones.click();
  btnNearbyChangeZone.click();
  nearbySection.style.display = 'block';
  btnNearbyClose.click();
  assert.equal(nearbySection.style.display, 'none', 'btn-nearby-close hides landing-nearby-section');

  // btn-header-favorites: 3 branches (favoriteLines, favoriteStops, empty -> openZonePicker) + navigateToLanding
  app.activeLineId = '2';
  app.favoriteLines = ['1'];
  btnHeaderFav.click();
  assert.ok(calls.some(([fn]) => fn === 'navigateToLanding'), 'header favorites navigates back to landing from active line');
  assert.equal(favLinesSection.scrollCalls.length, 1, 'scrolls to favorite lines section when favoriteLines non-empty');

  app.favoriteLines = [];
  app.favoriteStops = [{ id: '101' }];
  btnHeaderFav.click();
  assert.equal(favSection.scrollCalls.length, 1, 'scrolls to favorite stops section when favoriteStops non-empty');

  app.favoriteStops = [];
  const prevZoneOpens = calls.filter(([fn]) => fn === 'openZonePicker').length;
  btnHeaderFav.click();
  assert.equal(calls.filter(([fn]) => fn === 'openZonePicker').length, prevZoneOpens + 1, 'falls back to openZonePicker when no favorites');

  // btn-active-line-fav
  app.activeLineId = '5';
  btnActiveLineFav.click();
  assert.ok(calls.some(([fn, id]) => fn === 'toggleFavoriteLine' && id === '5'), 'btn-active-line-fav toggles active line');

  // favLinesGrid: remove button and card click
  const favLineRemove = createMockElement('', { classes: ['btn-fav-line-remove'], attributes: { 'data-fav-line-id': '3' } });
  favLinesGrid.dispatchEvent({ type: 'click', target: favLineRemove });
  assert.ok(calls.some(([fn, id]) => fn === 'toggleFavoriteLine' && id === '3'), 'favLinesGrid remove button toggles favorite line');

  const favLineCard = createMockElement('', { classes: ['landing-fav-line-card'], attributes: { 'data-line-id': '4' } });
  favLinesGrid.dispatchEvent({ type: 'click', target: favLineCard });
  assert.ok(calls.some(([fn, id]) => fn === 'switchLine' && id === '4'), 'favLinesGrid card switches line');

  // zone picker close btn + backdrop click
  zoneCloseBtn.click();
  zoneBackdrop.dispatchEvent({ type: 'click', target: zoneBackdrop });
  assert.equal(calls.filter(([fn]) => fn === 'closeZonePicker').length, 2, 'zone picker closes on close button and backdrop click');

  // favGrid: remove btn, bus stop card, rail stop card (lineId with ':')
  const favStopRemove = createMockElement('', { classes: ['btn-fav-remove'], attributes: { 'data-stop-id': 'S10' } });
  favGrid.dispatchEvent({ type: 'click', target: favStopRemove });
  assert.ok(calls.some(([fn, id]) => fn === 'toggleFavoriteStop' && id === 'S10'), 'favGrid remove button toggles stop favorite');

  const favBusCard = createMockElement('', { classes: ['landing-fav-card'], attributes: { 'data-line-id': '1', 'data-stop-id': 'S11', 'data-stop-name': 'Pl. Tereses' } });
  favGrid.dispatchEvent({ type: 'click', target: favBusCard });
  assert.ok(calls.some(([fn, id, name]) => fn === 'inspectStop' && id === 'S11' && name === 'Pl. Tereses'), 'favGrid bus card inspects stop');

  const favRailCard = createMockElement('', { classes: ['landing-fav-card'], attributes: { 'data-line-id': 'rodalies:R1', 'data-stop-id': 'ST_MAT', 'data-stop-name': 'Mataró' } });
  favGrid.dispatchEvent({ type: 'click', target: favRailCard });
  assert.ok(calls.some(([fn, id]) => fn === 'switchLine' && id === 'rodalies:R1'), 'favGrid rail card switches rail line');
  assert.ok(calls.some(([fn, id]) => fn === 'setTargetStop' && id === 'ST_MAT'), 'favGrid rail card sets target stop');

  // nearbyGrid: line button, bus stop card, rail stop card
  const nearbyLineBtn = createMockElement('', { attributes: { 'data-nearby-line-id': '6' } });
  nearbyGrid.dispatchEvent({ type: 'click', target: nearbyLineBtn });
  assert.ok(calls.some(([fn, id]) => fn === 'switchLine' && id === '6'), 'nearbyGrid line pill switches line');

  const nearbyBusCard = createMockElement('', { classes: ['landing-nearby-card'], attributes: { 'data-line-id': '6', 'data-stop-id': 'N20', 'data-stop-name': 'Hospital' } });
  nearbyGrid.dispatchEvent({ type: 'click', target: nearbyBusCard });
  assert.ok(calls.some(([fn, id, name]) => fn === 'inspectStop' && id === 'N20' && name === 'Hospital'), 'nearbyGrid bus card inspects stop');

  const nearbyRailCard = createMockElement('', { classes: ['landing-nearby-card'], attributes: { 'data-line-id': 'fgc:S1', 'data-stop-id': 'FGC_1', 'data-stop-name': 'Terrassa' } });
  nearbyGrid.dispatchEvent({ type: 'click', target: nearbyRailCard });
  assert.ok(calls.some(([fn, id]) => fn === 'switchLine' && id === 'fgc:S1'), 'nearbyGrid rail card switches rail line');
  assert.ok(calls.some(([fn, id]) => fn === 'setTargetStop' && id === 'FGC_1'), 'nearbyGrid rail card sets target stop');

  // 3. Container delegated clicks: .landing-stop-card, .btn-line-card-fav, .landing-line-card, .btn-expand-landing-group
  const stopCard = createMockElement('', {
    classes: ['landing-stop-card'],
    attributes: { 'data-line-id': '7', 'data-stop-id': 'S77', 'data-stop-name': 'Cerdanyola', 'data-lat': '41.539', 'data-lon': '2.432' }
  });
  container.dispatchEvent({ type: 'click', target: stopCard });
  assert.equal(dropdown.classList.contains('active'), false, '.landing-stop-card closes search dropdown');
  assert.ok(calls.some(([fn, id]) => fn === 'switchLine' && id === '7'), '.landing-stop-card switches line');
  assert.ok(calls.some(([fn, id]) => fn === 'setTargetStop' && id === 'S77'), '.landing-stop-card sets target stop');
  assert.ok(calls.some(([fn, lat, lon]) => fn === 'focusTargetStop' && lat === 41.539 && lon === 2.432), '.landing-stop-card focuses map coordinates');
  assert.ok(calls.some(([fn, id]) => fn === 'inspectStop' && id === 'S77'), '.landing-stop-card inspects stop');

  const lineFavBtn = createMockElement('', { classes: ['btn-line-card-fav'], attributes: { 'data-fav-line-id': '8' } });
  container.dispatchEvent({ type: 'click', target: lineFavBtn });
  assert.ok(calls.some(([fn, id]) => fn === 'toggleFavoriteLine' && id === '8'), '.btn-line-card-fav toggles favorite line');

  dropdown.classList.add('active');
  const lineCard = createMockElement('', { classes: ['landing-line-card'], attributes: { 'data-line-id': '3' } });
  container.dispatchEvent({ type: 'click', target: lineCard });
  assert.equal(dropdown.classList.contains('active'), false, '.landing-line-card closes dropdown');
  assert.ok(calls.some(([fn, id]) => fn === 'switchLine' && id === '3'), '.landing-line-card switches line');

  const expandBtn = createMockElement('', { classes: ['btn-expand-landing-group'], attributes: { 'data-group-id': 'tmb' } });
  container.dispatchEvent({ type: 'click', target: expandBtn });
  assert.ok(app.expandedGroups.has('tmb'), '.btn-expand-landing-group marks group expanded');
  assert.equal(app.landingGroupLimits.get('tmb'), 40, 'first expand sets group batch limit to 40');
  container.dispatchEvent({ type: 'click', target: expandBtn });
  assert.equal(app.landingGroupLimits.get('tmb'), 80, 'second expand increments group batch limit to 80');

  harness.cleanup();
  ok('landing-search.js locale refresh, all 12 landing click listeners, and all 4 container card branches verified');
}

function runTelemetryTimelineTests() {
  const harness = createMainScreenHarness();
  const bar = harness.getOrCreate('telemetry-vehicles-bar');
  const chips = harness.getOrCreate('telemetry-vehicles-chips');
  const coordsEl = harness.getOrCreate('telemetry-coords');
  const statusBadge = harness.getOrCreate('telemetry-status-badge');
  const ghostNotice = harness.getOrCreate('telemetry-ghost-notice');
  const highlighted = [];

  const app = harness.createApp({
    mapController: {
      highlightBus(id, openPopup) { highlighted.push([id, openPopup]); }
    }
  });

  // 1. Active buses (live + ghost + layover) + delegated chip click
  const lineData = {
    activeBuses: [
      { vehicleId: '2601', tripId: 'T1', lat: 41.535, lon: 2.444, toStop: 'Hospital', speedKmh: 28, totalProgress: 42 },
      { vehicleId: 'EST_2', tripId: 'T2', isGhostVehicle: true, lat: 41.540, lon: 2.449, departureTime: '08:15', toStop: 'Estació' },
      { vehicleId: '2603', tripId: 'T3', isTerminalLayover: true, lat: 41.531, lon: 2.441, destination: 'Cirera' }
    ]
  };
  app.renderTelemetryCockpit(lineData);
  assert.equal(bar.style.display, 'flex', 'shows telemetry vehicles bar when buses active');
  assert.equal(app.selectedVehicleId, 'T1', 'defaults selectedVehicleId to first bus');
  assert.ok(chips.innerHTML.includes('Bus #2601'), 'renders live bus chip');
  assert.ok(chips.innerHTML.includes('ghost-chip'), 'renders ghost bus chip');
  assert.ok(chips.innerHTML.includes('🅿️'), 'renders layover icon');
  assert.equal(ghostNotice.style.display, 'none', 'hides ghost notice for live bus');

  // Click second chip via delegation
  const chip2 = chips.querySelectorAll('.telemetry-bus-chip')[1];
  assert.ok(chip2, 'parsed second bus chip button');
  chips.dispatchEvent({ type: 'click', target: chip2 });
  assert.equal(app.selectedVehicleId, 'T2', 'clicking chip selects T2');
  assert.equal(ghostNotice.style.display, 'flex', 're-render shows ghost notice for ghost bus');
  assert.deepEqual(highlighted, [['T2', true]], 'highlights selected bus on map');

  // 2. Empty buses -> hides bar and shows out-of-hours night state
  app.renderTelemetryCockpit({ activeBuses: [], serviceStatus: { firstServiceTomorrow: '06:30' } });
  assert.equal(bar.style.display, 'none', 'hides telemetry bar when no active buses');
  assert.equal(coordsEl.textContent, 'veh.noBuses', 'renders no-buses message');
  assert.equal(statusBadge.className, 'telemetry-status-badge night', 'renders night status badge');

  // 3. updateTimelineScrollButtons() across start, middle, end, and non-scrollable
  const wrapper = createMockElement('', { classes: ['corridor-timeline-wrapper'] });
  const leftBtn = createMockElement('', { classes: ['btn-timeline-scroll-left'] });
  const rightBtn = createMockElement('', { classes: ['btn-timeline-scroll-right'] });
  const track = createMockElement('', { classes: ['corridor-timeline-track'], scrollWidth: 600, clientWidth: 200, scrollLeft: 0 });
  wrapper.append(leftBtn, track, rightBtn);

  app.updateTimelineScrollButtons(track);
  assert.equal(leftBtn.classList.contains('is-disabled'), true, 'left disabled at start');
  assert.equal(rightBtn.classList.contains('is-disabled'), false, 'right enabled at start');

  track.scrollLeft = 150;
  app.updateTimelineScrollButtons(track);
  assert.equal(leftBtn.classList.contains('is-disabled'), false, 'left enabled in middle');
  assert.equal(rightBtn.classList.contains('is-disabled'), false, 'right enabled in middle');

  track.scrollLeft = 400;
  app.updateTimelineScrollButtons(track);
  assert.equal(leftBtn.classList.contains('is-disabled'), false, 'left enabled at end');
  assert.equal(rightBtn.classList.contains('is-disabled'), true, 'right disabled at end');

  track.scrollWidth = 180;
  track.scrollLeft = 0;
  app.updateTimelineScrollButtons(track);
  assert.equal(leftBtn.classList.contains('is-disabled'), true, 'left disabled when non-scrollable');
  assert.equal(rightBtn.classList.contains('is-disabled'), true, 'right disabled when non-scrollable');

  harness.cleanup();
  ok('telemetry-timeline.js renderTelemetryCockpit() and updateTimelineScrollButtons() verified');
}

async function runStopModalTests() {
  const harness = createMainScreenHarness();
  const modal = harness.getOrCreate('stop-modal-backdrop');
  harness.getOrCreate('modal-stop-title');
  harness.getOrCreate('modal-stop-subtitle');
  harness.getOrCreate('modal-departures-list');
  harness.getOrCreate('modal-departures-count-badge');
  harness.getOrCreate('modal-stop-seq-badge');
  const prevBtn = harness.getOrCreate('modal-prev-stop-btn');
  const prevName = harness.getOrCreate('modal-prev-stop-name');
  const nextBtn = harness.getOrCreate('modal-next-stop-btn');
  const nextName = harness.getOrCreate('modal-next-stop-name');
  const setTargetBtn = harness.getOrCreate('modal-set-target-btn');

  const favBtn = harness.getOrCreate('modal-toggle-fav-btn');
  const starIcon = createMockElement('modal-star-icon', { classes: ['star-icon'] });
  const starLabel = createMockElement('modal-star-label', { classes: ['star-label'] });
  favBtn.append(starIcon, starLabel);

  const footerFavBtn = harness.getOrCreate('modal-footer-fav-btn');
  const footerIcon = createMockElement('modal-footer-fav-icon', { classes: ['fav-action-icon'] });
  const footerText = createMockElement('modal-footer-fav-text');
  footerFavBtn.append(footerIcon, footerText);

  const focusCalls = [];
  const targetCalls = [];
  let closeCalls = 0;

  harness.setFetch(async () => ({
    ok: true,
    status: 200,
    json: async () => ({ success: true, data: { departures: [] } })
  }));

  const stops = [
    { id: 'S1', name: 'Estació', lat: 41.534, lon: 2.444 },
    { id: 'S2', name: 'Centre', lat: 41.538, lon: 2.446 },
    { id: 'S3', name: 'Hospital', lat: 41.545, lon: 2.435 }
  ];

  const app = harness.createApp({
    activeLineId: '1',
    activeDirection: '0',
    allStops: stops,
    favoriteStops: [],
    stopDeparturesCache: new Map(),
    mapController: {
      focusTargetStop(lat, lon) { focusCalls.push([lat, lon]); }
    },
    _openModalBackdrop(el) { el.classList.add('active'); },
    loadModalHubConnections() {},
    setTargetStop(id) { targetCalls.push(id); },
    closeStopModal() { closeCalls++; modal.classList.remove('active'); }
  });

  await app.inspectStop('S2', 'Centre', 2);
  assert.equal(prevBtn.disabled, false, 'prev button enabled for middle stop');
  assert.equal(prevName.textContent, 'Estació', 'prev button displays previous stop name');
  assert.equal(nextBtn.disabled, false, 'next button enabled for middle stop');
  assert.equal(nextName.textContent, 'Hospital', 'next button displays next stop name');

  // Navigate to next stop -> S3 + map focus
  nextBtn.click();
  await flushMicrotasks();
  assert.deepEqual(focusCalls[0], [41.545, 2.435], 'nextBtn focuses map on next stop coordinates');
  assert.equal(harness.getElement('modal-stop-title').textContent, 'Hospital', 'nextBtn navigates modal to S3');

  // Navigate to prev stop -> S2 + map focus
  prevBtn.click();
  await flushMicrotasks();
  assert.deepEqual(focusCalls[1], [41.538, 2.446], 'prevBtn focuses map on previous stop coordinates');
  assert.equal(harness.getElement('modal-stop-title').textContent, 'Centre', 'prevBtn navigates modal back to S2');

  // Header favorite toggle adds favorite, footer favorite toggle removes it
  assert.equal(favBtn.classList.contains('is-favorite'), false, 'initially not favorite');
  assert.equal(starIcon.textContent, '☆', 'initial star icon is outline');
  favBtn.click();
  assert.equal(favBtn.classList.contains('is-favorite'), true, 'header fav click marks favorite');
  assert.equal(footerFavBtn.classList.contains('is-favorite'), true, 'footer fav button synced');
  assert.equal(starIcon.textContent, '⭐', 'header star icon updated to filled');
  assert.equal(footerIcon.textContent, '⭐', 'footer star icon updated to filled');

  footerFavBtn.click();
  assert.equal(favBtn.classList.contains('is-favorite'), false, 'footer fav click removes favorite');
  assert.equal(footerFavBtn.classList.contains('is-favorite'), false, 'footer fav state cleared');

  // setTargetBtn sets target stop and closes modal
  setTargetBtn.click();
  assert.deepEqual(targetCalls, ['S2'], 'setTargetBtn sets current stop as target');
  assert.equal(closeCalls, 1, 'setTargetBtn closes stop modal');

  // Single-stop route disables prev/next buttons
  app.allStops = [{ id: 'ONLY', name: 'Única', lat: 41.53, lon: 2.44 }];
  await app.inspectStop('ONLY', 'Única', 1);
  assert.equal(prevBtn.disabled, true, 'prevBtn disabled for single stop');
  assert.equal(nextBtn.disabled, true, 'nextBtn disabled for single stop');

  harness.cleanup();
  ok('stop-modal.js prev/next stop navigation, map focus, setTargetBtn, and favorite toggles verified');
}

function runNetworkLifecycleTests() {
  const harness = createMainScreenHarness();
  const fleetPill = harness.getOrCreate('network-map-fleet-pill');
  const switched = [];
  let refreshCount = 0;
  let animLoopCount = 0;

  // Track interval callback deterministically
  const intervalCallbacks = [];
  const origSetInterval = harness.sandbox.setInterval;
  harness.sandbox.setInterval = (fn, ms) => {
    intervalCallbacks.push({ fn, ms });
    return origSetInterval(fn, ms);
  };

  const app = harness.createApp({
    isTabVisible: true,
    networkMapInView: true,
    activeLineId: null,
    networkRefreshSec: 30,
    networkMap: { map: { invalidateSize() {} } },
    refreshNetworkMap() { refreshCount++; },
    startAnimationLoop() { animLoopCount++; },
    switchLine(id) { switched.push(id); }
  });

  app.setupLandingMapCollapse();

  // 1. Touch overscroll expansion (>= 36px downward pull at top)
  const body = harness.document.body;
  body.classList.add('is-landing-view', 'is-map-collapsed');
  harness.window.scrollY = 0;

  // Guard: blocked when target is inside .modal-backdrop.active
  const modalBackdrop = createMockElement('', { classes: ['modal-backdrop', 'active'] });
  const modalChild = createMockElement('');
  modalBackdrop.appendChild(modalChild);
  harness.window.dispatchEvent({ type: 'touchstart', target: modalChild, touches: [{ clientY: 100 }] });
  harness.window.dispatchEvent({ type: 'touchmove', target: modalChild, touches: [{ clientY: 160 }] });
  assert.equal(body.classList.contains('is-map-collapsed'), true, 'touch overscroll ignored inside active modal');

  // Valid touch pull-down expands collapsed map
  const normalTarget = createMockElement('');
  harness.window.dispatchEvent({ type: 'touchstart', target: normalTarget, touches: [{ clientY: 100 }] });
  harness.window.dispatchEvent({ type: 'touchmove', target: normalTarget, touches: [{ clientY: 140 }] });
  assert.equal(body.classList.contains('is-map-collapsed'), false, 'touch pull >= 36px expands collapsed map');
  harness.window.dispatchEvent({ type: 'touchend' });

  // 2. Wheel overscroll expansion (upward wheel deltaY accumulating >= 40)
  body.classList.add('is-map-collapsed');
  harness.window.dispatchEvent({ type: 'wheel', target: normalTarget, deltaY: -20 });
  assert.equal(body.classList.contains('is-map-collapsed'), true, 'wheel delta -20 alone does not expand yet');
  harness.window.dispatchEvent({ type: 'wheel', target: normalTarget, deltaY: -25 });
  assert.equal(body.classList.contains('is-map-collapsed'), false, 'accumulated wheel delta >= 40 expands map');

  // 3. Mobile fleet pill toggle + desktop matchMedia reset
  harness.setMediaQuery('(min-width: 960px)', false, { dispatch: false });
  fleetPill.click();
  assert.equal(fleetPill.classList.contains('is-expanded'), true, 'fleet pill expands on mobile click');
  assert.equal(fleetPill.getAttribute('aria-expanded'), 'true', 'sets aria-expanded=true');

  // Switching to desktop resets expanded state
  harness.setMediaQuery('(min-width: 960px)', true, { dispatch: true });
  assert.equal(fleetPill.classList.contains('is-expanded'), false, 'desktop matchMedia change collapses fleet pill');
  assert.equal(fleetPill.getAttribute('aria-expanded'), 'false', 'resets aria-expanded=false');

  // Clicking on desktop is a no-op
  fleetPill.click();
  assert.equal(fleetPill.classList.contains('is-expanded'), false, 'fleet pill ignores click on desktop');

  // 4. Network map timer lifecycle: start, tick, pause, resume, stop
  app.networkMapSeq = 1;
  app.startNetworkMapTimer();
  assert.ok(app.networkMapTimer, 'startNetworkMapTimer creates interval');
  assert.equal(intervalCallbacks.length, 1, 'registers one interval');
  // Calling startNetworkMapTimer again is idempotent
  app.startNetworkMapTimer();
  assert.equal(intervalCallbacks.length, 1, 'startNetworkMapTimer is idempotent');

  // Invoke interval callback directly
  intervalCallbacks[0].fn();
  assert.equal(refreshCount, 1, 'interval tick refreshes network map when visible & on landing');

  // Pause stops timer and bumps sequence
  app._isRefreshingNetwork = true;
  app.pauseNetworkMap();
  assert.equal(app.networkMapTimer, null, 'pauseNetworkMap clears timer');
  assert.equal(app.networkMapSeq, 2, 'pauseNetworkMap increments networkMapSeq');
  assert.equal(app._isRefreshingNetwork, false, 'pauseNetworkMap clears in-flight flag');

  // Resume refreshes, restarts timer, and kicks animation loop
  app.resumeNetworkMap();
  assert.equal(refreshCount, 2, 'resumeNetworkMap triggers refreshNetworkMap');
  assert.ok(app.networkMapTimer, 'resumeNetworkMap restarts timer');
  assert.equal(animLoopCount, 1, 'resumeNetworkMap kicks animation loop');

  app.stopNetworkMapTimer();
  assert.equal(app.networkMapTimer, null, 'stopNetworkMapTimer clears timer');

  // 5. openLineFromNetwork() strips leading L and ignores empty codes
  app.openLineFromNetwork('L5');
  app.openLineFromNetwork('l2');
  app.openLineFromNetwork('');
  assert.deepEqual(switched, ['5', '2'], 'openLineFromNetwork strips L prefix and ignores empty string');

  harness.cleanup();
  ok('network-lifecycle.js overscroll, fleet pill, timers, pause/resume, and openLineFromNetwork verified');
}

(async () => {
  await runBootstrapAndRoutingTests();
  await runLandingSearchAndClickTests();
  runTelemetryTimelineTests();
  await runStopModalTests();
  runNetworkLifecycleTests();
  console.log('✅ main_screen_bootstrap_and_clicks_test.js passed!');
})().catch((err) => {
  console.error('❌ main_screen_bootstrap_and_clicks_test.js failed:', err);
  process.exitCode = 1;
});
