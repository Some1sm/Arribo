'use strict';

/**
 * test/active_line_workspace_test.js
 *
 * Offline Node `vm` test suite for the active-line workspace modules and
 * cross-module handoffs:
 *  - public/js/screens/main/line-desktop.js
 *  - public/js/screens/main/line-alerts.js
 *  - public/js/screens/main/line-mobile.js
 *  - public/js/features/map/map-vehicles.js (`popupopen` -> `openVehicleModal`)
 */

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');
const {
  createMockElement,
  createMainScreenHarness
} = require('./helpers/mainScreenHarness.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing active-line desktop/mobile workspace, alerts dismissal, and vehicle modal handoff...');

function buildActiveLineDom(harness) {
  const doc = harness.document;
  const header = createMockElement('', { classes: ['app-header'], ownerDocument: doc, rect: { top: 0, bottom: 56, height: 56, width: 1280 } });
  const viewActive = harness.getOrCreate('view-active-line');
  const selectorSec = createMockElement('', { classes: ['line-selector-section'], ownerDocument: doc });
  const dirBar = createMockElement('', { classes: ['direction-bar'], ownerDocument: doc, rect: { top: 56, bottom: 108, height: 52, width: 1280 } });
  const panel = createMockElement('', { classes: ['line-workspace-panel'], ownerDocument: doc, rect: { top: 108, left: 0, width: 420, height: 600 } });
  const targetCard = createMockElement('', { classes: ['target-card'], ownerDocument: doc, rect: { top: 520, bottom: 780, height: 260, width: 390 } });
  const corridor = createMockElement('', { classes: ['corridor-section'], ownerDocument: doc });
  const footer = createMockElement('', { classes: ['app-footer'], ownerDocument: doc });

  const mapContainer = harness.getOrCreate('map-container', { rect: { top: 56, left: 0, width: 1280, height: 700 } });
  const expandBtn = harness.getOrCreate('btn-map-expand-width', { tagName: 'BUTTON' });
  const expandLabel = harness.getOrCreate('map-expand-label', { tagName: 'SPAN' });
  expandBtn.appendChild(expandLabel);

  const scheduleCard = harness.getOrCreate('line-schedule-card', { rect: { top: 600, height: 140, bottom: 740, width: 600 } });
  const scheduleToggleBtn = harness.getOrCreate('btn-toggle-schedule-dock', { tagName: 'BUTTON' });
  const scheduleHandleBtn = harness.getOrCreate('btn-schedule-dock-handle', { tagName: 'BUTTON' });
  const scheduleToggleLabel = harness.getOrCreate('schedule-dock-toggle-label', { tagName: 'SPAN' });
  const scheduleSummary = harness.getOrCreate('line-schedule-summary', { tagName: 'SPAN' });
  const telemetryCard = harness.getOrCreate('telemetry-card', { rect: { top: 740, height: 90, bottom: 830, width: 600 } });

  const disruptionBanner = harness.getOrCreate('route-disruption-banner', { rect: { top: 56, bottom: 104, height: 48, width: 1280 } });
  const disruptionContent = createMockElement('', { classes: ['disruption-banner-content'], ownerDocument: doc });
  disruptionBanner.appendChild(disruptionContent);
  const disruptionTitle = harness.getOrCreate('disruption-banner-title');
  const disruptionDesc = harness.getOrCreate('disruption-banner-desc');
  const disruptionDetailsBtn = harness.getOrCreate('btn-view-disruption-details', { tagName: 'BUTTON' });
  const disruptionDismissBtn = harness.getOrCreate('btn-dismiss-disruption-banner', { tagName: 'BUTTON' });
  const outageBanner = harness.getOrCreate('upstream-outage-banner', { hidden: true, rect: { top: 56, bottom: 96, height: 40, width: 1280 } });
  const reorderBanner = harness.getOrCreate('reorder-mode-banner', { hidden: true });

  const mobileTabsWrap = harness.getOrCreate('mobile-sheet-tabs');
  const tabDep = createMockElement('', { tagName: 'BUTTON', classes: ['mobile-sheet-tab'], dataset: { sheetTab: 'departures' }, ownerDocument: doc });
  const tabSched = createMockElement('', { tagName: 'BUTTON', classes: ['mobile-sheet-tab'], dataset: { sheetTab: 'schedule' }, ownerDocument: doc });
  const tabStops = createMockElement('', { tagName: 'BUTTON', classes: ['mobile-sheet-tab'], dataset: { sheetTab: 'stops' }, ownerDocument: doc });
  mobileTabsWrap.append(tabDep, tabSched, tabStops);
  const stopsTotalCount = harness.getOrCreate('stops-total-count', { textContent: '12' });
  const mobileStopsCount = harness.getOrCreate('mobile-sheet-stops-count');

  panel.append(targetCard, mobileTabsWrap);
  viewActive.append(selectorSec, dirBar, panel, corridor, mapContainer, expandBtn, scheduleCard, telemetryCard);
  doc.body.append(header, outageBanner, disruptionBanner, reorderBanner, viewActive, footer);

  return {
    header, viewActive, selectorSec, dirBar, panel, targetCard, corridor, footer,
    mapContainer, expandBtn, expandLabel,
    scheduleCard, scheduleToggleBtn, scheduleHandleBtn, scheduleToggleLabel, scheduleSummary, telemetryCard,
    disruptionBanner, disruptionTitle, disruptionDesc, disruptionDetailsBtn, disruptionDismissBtn, outageBanner,
    mobileTabsWrap, tabDep, tabSched, tabStops, stopsTotalCount, mobileStopsCount
  };
}

function runLineDesktopTests() {
  const harness = createMainScreenHarness({
    mediaQueries: { '(min-width: 1081px)': true, '(max-width: 1080px)': false }
  });
  const dom = buildActiveLineDom(harness);
  const body = harness.document.body;
  let invalidateCount = 0;
  let fitBoundsCount = 0;
  let modalOpenFlag = false;

  harness.window.TransitUtils = Object.assign({}, harness.window.TransitUtils, {
    ModalFocusManager: { isOpen: () => modalOpenFlag }
  });

  const app = harness.createApp({
    mapController: {
      invalidateSize() { invalidateCount++; },
      fitRouteBounds() { fitBoundsCount++; }
    }
  });

  // 1. isDesktopLineView()
  assert.equal(app.isDesktopLineView(), false, 'isDesktopLineView false before entering active line');
  dom.mapContainer.style.height = '520px';
  dom.mapContainer.style.position = 'relative';

  // 2. enterActiveLineDesktop() and syncLineBannerOffset()
  dom.disruptionBanner.style.display = 'flex';
  app.enterActiveLineDesktop();
  assert.equal(app.isDesktopLineView(), true, 'isDesktopLineView true on desktop active line');
  assert.ok(body.classList.contains('is-active-line-view'), 'body has is-active-line-view');
  assert.equal(dom.mapContainer.style.height, '', 'clears inline map-container height on desktop enter');
  assert.equal(dom.mapContainer.style.position, '', 'clears inline map-container position on desktop enter');
  assert.equal(body.style.getPropertyValue('--line-banner-offset'), '48px', 'computes --line-banner-offset from visible disruption banner');

  // Hidden/u-hidden/display:none banners are skipped
  dom.disruptionBanner.classList.add('u-hidden');
  app.syncLineBannerOffset();
  assert.equal(body.style.getPropertyValue('--line-banner-offset'), '0px', 'u-hidden banner yields 0px offset');
  dom.disruptionBanner.classList.remove('u-hidden');
  dom.disruptionBanner.style.display = 'none';
  app.syncLineBannerOffset();
  assert.equal(body.style.getPropertyValue('--line-banner-offset'), '0px', 'display:none banner yields 0px offset');
  dom.disruptionBanner.style.display = 'flex';

  // 3. setLineExploreInert() focus-trap recovery
  const trappedInput = createMockElement('trapped-input', { ownerDocument: harness.document });
  dom.panel.appendChild(trappedInput);
  trappedInput.focus();
  assert.equal(harness.document.activeElement, trappedInput, 'trapped input holds focus before inert');
  app.setLineExploreInert(true, dom.expandBtn);
  assert.equal(dom.panel.inert, true, 'panel marked inert in explore mode');
  assert.equal(dom.footer.inert, true, 'footer marked inert in explore mode');
  assert.equal(harness.document.activeElement, dom.expandBtn, 'focus recovers to expandBtn when activeElement becomes inert');
  app.setLineExploreInert(false);
  assert.equal(dom.panel.inert, false, 'panel inert cleared on exit');

  // 4. setupLineDesktopExplore() wired through setupMapResizeControls() (network-lifecycle.js:L77)
  app.setupMapResizeControls();
  assert.equal(dom.expandBtn.getAttribute('aria-pressed'), 'false', 'initial explore aria-pressed=false');
  assert.equal(dom.expandLabel.textContent, 'map.wide', 'initial explore label is map.wide');

  // Click expand -> enters explore mode, saves scrollY, sets inert, removes banner offset
  harness.window.scrollY = 180;
  dom.expandBtn.click();
  assert.ok(body.classList.contains('is-line-map-explore'), 'click enters is-line-map-explore');
  assert.equal(dom.expandBtn.getAttribute('aria-pressed'), 'true', 'explore aria-pressed=true');
  assert.equal(dom.expandLabel.textContent, 'map.showPanel', 'explore label updates to map.showPanel');
  assert.equal(harness.window.scrollY, 0, 'scrolls to top on explore enter');
  assert.equal(body.style.getPropertyValue('--line-banner-offset'), '', 'removes --line-banner-offset in explore mode');
  assert.ok(invalidateCount >= 1 && fitBoundsCount >= 1, 'invalidates and fits bounds on explore toggle');

  // Escape keydown blocked while ModalFocusManager.isOpen() is true
  modalOpenFlag = true;
  harness.document.dispatchEvent({ type: 'keydown', key: 'Escape' });
  assert.ok(body.classList.contains('is-line-map-explore'), 'Escape ignored while a modal is open');

  // Escape keydown exits explore mode when no modal is open and restores scrollY + focus
  modalOpenFlag = false;
  harness.document.dispatchEvent({ type: 'keydown', key: 'Escape' });
  assert.equal(body.classList.contains('is-line-map-explore'), false, 'Escape exits explore mode');
  assert.equal(harness.window.scrollY, 180, 'restores previous scrollY on Escape exit');
  assert.equal(harness.document.activeElement, dom.expandBtn, 'restores focus to expandBtn on Escape exit');

  // matchMedia change listener clears map container styles and refreshes
  dom.mapContainer.style.height = '444px';
  const prevInv = invalidateCount;
  harness.setMediaQuery('(min-width: 1081px)', true, { dispatch: true });
  assert.equal(dom.mapContainer.style.height, '', 'matchMedia change clears inline map height on desktop');
  assert.equal(invalidateCount, prevInv + 1, 'matchMedia change invalidates map size');

  // 5. setupScheduleDockToggle(), updateScheduleDockSummary(), refreshLineDesktopI18n()
  app.setupScheduleDockToggle();
  assert.equal(dom.scheduleCard.dataset.dockReady, '1', 'marks schedule card dockReady');
  assert.equal(dom.scheduleToggleBtn.getAttribute('aria-expanded'), 'true', 'schedule dock initially expanded');
  assert.equal(dom.scheduleToggleLabel.textContent, 'schedule.hide', 'initial schedule toggle label is schedule.hide');

  dom.scheduleToggleBtn.click();
  assert.equal(dom.scheduleCard.classList.contains('is-collapsed'), true, 'toggle button collapses schedule dock');
  assert.equal(dom.scheduleToggleBtn.getAttribute('aria-expanded'), 'false', 'aria-expanded=false when collapsed');
  assert.equal(dom.scheduleHandleBtn.getAttribute('aria-expanded'), 'false', 'handle aria-expanded synced');
  assert.equal(dom.scheduleToggleLabel.textContent, 'schedule.show', 'label switches to schedule.show');

  dom.scheduleHandleBtn.click();
  assert.equal(dom.scheduleCard.classList.contains('is-collapsed'), false, 'handle button re-expands schedule dock');

  app.updateScheduleDockSummary({ first: '06:00', last: '22:30', avgHeadwayMin: 12 }, '12 min');
  assert.equal(dom.scheduleSummary.textContent, '· 06:00–22:30 · 12 min', 'formats schedule dock summary');
  app.updateScheduleDockSummary({}, '');
  assert.equal(dom.scheduleSummary.textContent, '', 'clears summary when fields missing');

  // refreshLineDesktopI18n invokes both label sync hooks
  dom.expandLabel.textContent = 'stale';
  dom.scheduleToggleLabel.textContent = 'stale';
  app.refreshLineDesktopI18n();
  assert.equal(dom.expandLabel.textContent, 'map.wide', 'refreshLineDesktopI18n refreshes expand label');
  assert.equal(dom.scheduleToggleLabel.textContent, 'schedule.hide', 'refreshLineDesktopI18n refreshes schedule label');

  // 6. window.ArriboLineDesktop.getBoundsOptions() across explore, mobile, narrow, and desktop viewports
  const desktopBounds = harness.window.ArriboLineDesktop.getBoundsOptions({ x: 1280, y: 700 });
  assert.equal(desktopBounds.maxZoom, 15, 'desktop bounds sets maxZoom=15');
  assert.deepEqual(Array.from(desktopBounds.paddingTopLeft), [468, 88], 'desktop paddingTopLeft accounts for workspace panel width');
  assert.deepEqual(Array.from(desktopBounds.paddingBottomRight), [48, 286], 'desktop paddingBottomRight accounts for schedule + telemetry cards');

  // Explore mode -> uniform [35, 35]
  body.classList.add('is-line-map-explore');
  const exploreBounds = harness.window.ArriboLineDesktop.getBoundsOptions({ x: 1280, y: 700 });
  assert.equal(exploreBounds.maxZoom, 15, 'explore mode sets maxZoom=15');
  assert.deepEqual(Array.from(exploreBounds.padding), [35, 35], 'explore mode returns uniform [35, 35] padding');
  body.classList.remove('is-line-map-explore');

  // Mobile narrow viewport (size.y < 140) -> uniform [35, 35]
  harness.setMediaQuery('(min-width: 1081px)', false, { dispatch: false });
  const narrowBounds = harness.window.ArriboLineDesktop.getBoundsOptions({ x: 360, y: 120 });
  assert.equal(narrowBounds.maxZoom, 15, 'narrow mobile viewport sets maxZoom=15');
  assert.deepEqual(Array.from(narrowBounds.padding), [35, 35], 'narrow/short mobile viewport falls back to [35, 35]');

  // Mobile standard viewport + proportional clamping when pt + pb > 65% of height
  dom.dirBar.setRect({ top: 56, bottom: 260, height: 204 });
  dom.targetCard.setRect({ top: 310, bottom: 750, height: 440 });
  const mobileBounds = harness.window.ArriboLineDesktop.getBoundsOptions({ x: 390, y: 500 });
  assert.equal(mobileBounds.paddingTopLeft[0], 32, 'mobile horizontal padding is 32');
  assert.ok(mobileBounds.paddingTopLeft[1] + mobileBounds.paddingBottomRight[1] <= Math.floor(500 * 0.65), 'mobile vertical padding clamped to <= 65% height');

  // 7. exitActiveLineDesktop() cleans classes, offset, inert, and closes vehicle modal
  app.exitActiveLineDesktop();
  assert.ok(body.classList.contains('is-landing-view'), 'exit adds is-landing-view');
  assert.equal(body.classList.contains('is-active-line-view'), false, 'exit removes is-active-line-view');
  assert.equal(body.style.getPropertyValue('--line-banner-offset'), '', 'exit removes --line-banner-offset');

  harness.cleanup();
  ok('line-desktop.js explore, Escape guard, schedule dock, summary, i18n, and getBoundsOptions verified');
}

function runLineAlertsDismissalTests() {
  const harness = createMainScreenHarness({
    mediaQueries: { '(min-width: 1081px)': true }
  });
  const dom = buildActiveLineDom(harness);
  const body = harness.document.body;
  let invalidated = 0;

  const app = harness.createApp({
    activeLineId: '1',
    mapController: {
      invalidateSize() { invalidated++; }
    },
    openDisruptionsModal() {}
  });
  app.enterActiveLineDesktop();

  // 1. Bus disruptions banner: render -> dismiss -> re-render suppressed -> empty clears
  const busLineData = {
    id: '1',
    disruptions: [{ title: 'Tall Riera', description: 'Desviament temporal', severity: 'warning', linesAffected: ['1'] }]
  };
  app.renderDisruptionsBanner(busLineData);
  assert.equal(dom.disruptionBanner.style.display, 'flex', 'disruption banner displayed');
  assert.equal(body.style.getPropertyValue('--line-banner-offset'), '48px', 'syncLineBannerOffset updated on show');

  // Dismiss via button
  dom.disruptionDismissBtn.click();
  assert.equal(dom.disruptionBanner.style.display, 'none', 'dismiss hides disruption banner');
  assert.ok(dom.disruptionBanner.classList.contains('u-hidden'), 'dismiss adds u-hidden');
  assert.equal(body.style.getPropertyValue('--line-banner-offset'), '0px', 'dismiss recalculates banner offset');
  assert.equal(invalidated, 1, 'dismiss invalidates map size');

  // Re-rendering same disruption signature stays suppressed
  app.renderDisruptionsBanner(busLineData);
  assert.equal(dom.disruptionBanner.style.display, 'none', 'dismissed disruption signature stays hidden on re-render');

  // Empty disruptions hides banner and updates offset
  app.renderDisruptionsBanner({ id: '1', disruptions: [] });
  assert.equal(dom.disruptionBanner.style.display, 'none', 'empty disruptions keeps banner hidden');

  // 2. Rail alerts banner: renders drawer, opens drawer, dismiss closes #rail-alerts-drawer and suppresses re-display
  app.activeLineId = 'rodalies:R1';
  const railLineData = {
    id: 'rodalies:R1',
    railAlerts: [
      { header: 'Demores R1', description: 'Incidència a la infraestructura', stops: [{ name: 'Mataró' }], url: 'https://rodalies.gencat.cat' }
    ]
  };
  app.renderDisruptionsBanner(railLineData);
  assert.equal(dom.disruptionBanner.style.display, 'flex', 'rail alert banner shown');
  const drawer = harness.document.getElementById('rail-alerts-drawer');
  assert.ok(drawer, 'rail-alerts-drawer created');

  // Open rail alerts drawer via details button
  dom.disruptionDetailsBtn.click();
  assert.equal(drawer.classList.contains('is-open'), true, 'details button opens rail-alerts-drawer');
  assert.equal(dom.disruptionDetailsBtn.getAttribute('aria-expanded'), 'true', 'details button aria-expanded=true');

  // Dismiss closes drawer and suppresses re-display
  dom.disruptionDismissBtn.click();
  assert.equal(dom.disruptionBanner.style.display, 'none', 'dismiss hides rail alert banner');
  assert.equal(drawer.classList.contains('is-open'), false, 'dismiss closes #rail-alerts-drawer');
  assert.equal(drawer.getAttribute('aria-hidden'), 'true', 'dismiss sets drawer aria-hidden=true');
  assert.equal(dom.disruptionDetailsBtn.getAttribute('aria-expanded'), 'false', 'dismiss resets details button aria-expanded');

  app.renderDisruptionsBanner(railLineData);
  assert.equal(dom.disruptionBanner.style.display, 'none', 'dismissed rail alert signature stays suppressed');

  // Empty railAlerts removes drawer and syncs offset
  app.renderDisruptionsBanner({ id: 'rodalies:R1', railAlerts: [] });
  assert.equal(harness.document.getElementById('rail-alerts-drawer'), null, 'empty railAlerts removes drawer');

  harness.cleanup();
  ok('line-alerts.js disruption & rail-alert banner dismissal, drawer closing, and offset sync verified');
}

function runLineMobileTests() {
  const harness = createMainScreenHarness({
    innerWidth: 390,
    innerHeight: 800,
    mediaQueries: { '(min-width: 1081px)': false, '(max-width: 1080px)': true }
  });
  const dom = buildActiveLineDom(harness);
  const body = harness.document.body;
  let invalidated = 0;
  let modalOpenCalls = 0;
  let modalCloseCalls = 0;
  let bindPopupCalls = 0;

  harness.window.TransitUtils = Object.assign({}, harness.window.TransitUtils, {
    bindMapPopupHandlers: () => { bindPopupCalls++; }
  });

  const app = harness.createApp({
    mapController: {
      invalidateSize() { invalidated++; },
      buildBusPopupHtml(bus) { return `<div class="bus-popup-card">Bus #${bus.vehicleId}</div>`; }
    },
    _openModalBackdrop(m) { modalOpenCalls++; m.classList.add('active'); },
    _closeModalBackdrop(m) { modalCloseCalls++; m.classList.remove('active'); }
  });

  // 1. isMobileLineView() & syncMobileLineMetrics()
  assert.equal(app.isMobileLineView(), false, 'isMobileLineView false before active line');
  body.classList.add('is-active-line-view');
  assert.equal(app.isMobileLineView(), true, 'isMobileLineView true on mobile active line');

  app.syncMobileLineMetrics();
  assert.ok(body.classList.contains('is-mobile-line-view'), 'sets is-mobile-line-view body class');
  assert.equal(body.style.getPropertyValue('--mobile-header-h'), '56px', 'sets --mobile-header-h');
  assert.equal(body.style.getPropertyValue('--mobile-map-ctrl-top'), '60px', 'sets --mobile-map-ctrl-top from direction-bar');

  // Explore mode collapses --mobile-map-ctrl-top to 8px
  body.classList.add('is-line-map-explore');
  app.syncMobileLineMetrics();
  assert.equal(body.style.getPropertyValue('--mobile-map-ctrl-top'), '8px', 'explore mode sets --mobile-map-ctrl-top=8px');
  body.classList.remove('is-line-map-explore');

  // 2. setupMobileSheetTabs(): click, roving keyboard, MutationObserver, resize & ResizeObserver
  app.setupMobileSheetTabs();
  assert.equal(body.dataset.mobileSheetTab, 'departures', 'defaults mobileSheetTab to departures');
  assert.equal(dom.mobileStopsCount.textContent, ' (12)', 'syncs initial stop count');

  // Click delegation on tab
  dom.mobileTabsWrap.dispatchEvent({ type: 'click', target: dom.tabSched });
  assert.equal(body.dataset.mobileSheetTab, 'schedule', 'click switches to schedule tab');
  assert.equal(dom.tabSched.getAttribute('aria-selected'), 'true', 'selected tab has aria-selected=true');
  assert.equal(dom.tabDep.getAttribute('tabindex'), '-1', 'unselected tab has tabindex=-1');

  // Roving keyboard: ArrowRight -> stops, ArrowRight wrap -> departures, ArrowLeft -> stops, Home -> departures, End -> stops
  dom.mobileTabsWrap.dispatchEvent({ type: 'keydown', key: 'ArrowRight', target: dom.tabSched });
  assert.equal(body.dataset.mobileSheetTab, 'stops', 'ArrowRight advances to stops');
  assert.equal(harness.document.activeElement, dom.tabStops, 'ArrowRight moves focus to stops tab');

  dom.mobileTabsWrap.dispatchEvent({ type: 'keydown', key: 'ArrowRight', target: dom.tabStops });
  assert.equal(body.dataset.mobileSheetTab, 'departures', 'ArrowRight wraps to departures');

  dom.mobileTabsWrap.dispatchEvent({ type: 'keydown', key: 'ArrowLeft', target: dom.tabDep });
  assert.equal(body.dataset.mobileSheetTab, 'stops', 'ArrowLeft wraps backward to stops');

  dom.mobileTabsWrap.dispatchEvent({ type: 'keydown', key: 'Home', target: dom.tabStops });
  assert.equal(body.dataset.mobileSheetTab, 'departures', 'Home jumps to first tab');

  dom.mobileTabsWrap.dispatchEvent({ type: 'keydown', key: 'End', target: dom.tabDep });
  assert.equal(body.dataset.mobileSheetTab, 'stops', 'End jumps to last tab');

  // Invalid tab falls back to departures
  app.setMobileSheetTab('nonexistent');
  assert.equal(body.dataset.mobileSheetTab, 'departures', 'invalid tab name falls back to departures');

  // MutationObserver updates stop count
  assert.equal(harness.mutationObservers.length, 1, 'attaches MutationObserver to stops-total-count');
  dom.stopsTotalCount.textContent = '24';
  harness.mutationObservers[0].trigger();
  assert.equal(dom.mobileStopsCount.textContent, ' (24)', 'MutationObserver updates mobile stop count');
  dom.stopsTotalCount.textContent = '--';
  harness.mutationObservers[0].trigger();
  assert.equal(dom.mobileStopsCount.textContent, '', 'MutationObserver clears count when placeholder --');

  // window resize & ResizeObserver callbacks sync metrics
  dom.dirBar.setRect({ top: 56, bottom: 130, height: 74 });
  harness.window.dispatchEvent({ type: 'resize' });
  assert.equal(body.style.getPropertyValue('--mobile-map-ctrl-top'), '82px', 'window resize re-syncs mobile metrics');

  dom.dirBar.setRect({ top: 56, bottom: 148, height: 92 });
  assert.equal(harness.resizeObservers.length, 1, 'attaches ResizeObserver to header/dirBar/banners');
  harness.resizeObservers[0].trigger();
  assert.equal(body.style.getPropertyValue('--mobile-map-ctrl-top'), '100px', 'ResizeObserver callback re-syncs mobile metrics');

  // 3. setupMobileSheetDrag(): pointer drag/capture, dblclick reset, keyboard bounds clamping
  const handle = dom.targetCard.querySelector('.mobile-sheet-drag-handle');
  assert.ok(handle, 'setupMobileSheetDrag creates .mobile-sheet-drag-handle');
  assert.equal(handle.getAttribute('role'), 'separator', 'drag handle has role=separator');

  // Right-click mouse pointerdown is ignored
  handle.dispatchEvent({ type: 'pointerdown', pointerType: 'mouse', button: 2, pointerId: 9, clientY: 200 });
  assert.equal(dom.targetCard.classList.contains('is-sheet-dragging'), false, 'ignores non-primary mouse button');

  // Primary pointer drag captures pointer, clamps value, and releases on pointerup
  handle.dispatchEvent({ type: 'pointerdown', pointerType: 'touch', button: 0, pointerId: 7, clientY: 300 });
  assert.deepEqual(handle.capturedPointers, [7], 'captures pointerId on pointerdown');
  assert.equal(dom.targetCard.classList.contains('is-sheet-dragging'), true, 'adds is-sheet-dragging class');

  handle.dispatchEvent({ type: 'pointermove', clientY: 360 });
  assert.equal(body.style.getPropertyValue('--mobile-map-window'), '260px', 'pointermove updates --mobile-map-window');
  assert.equal(handle.getAttribute('aria-valuenow'), '260', 'updates aria-valuenow during drag');

  // Drag past lower bound clamps to min=56
  handle.dispatchEvent({ type: 'pointermove', clientY: -500 });
  assert.equal(body.style.getPropertyValue('--mobile-map-window'), '56px', 'clamps --mobile-map-window to min=56');

  const invBeforeUp = invalidated;
  handle.dispatchEvent({ type: 'pointerup', pointerId: 7 });
  assert.deepEqual(handle.releasedPointers, [7], 'releases pointer capture on pointerup');
  assert.equal(dom.targetCard.classList.contains('is-sheet-dragging'), false, 'removes is-sheet-dragging');
  assert.equal(invalidated, invBeforeUp + 1, 'invalidates map size on pointerup');

  // Keyboard navigation on drag handle
  handle.dispatchEvent({ type: 'keydown', key: 'ArrowDown' });
  assert.equal(body.style.getPropertyValue('--mobile-map-window'), '88px', 'ArrowDown increases window by 32px');
  handle.dispatchEvent({ type: 'keydown', key: 'ArrowUp' });
  assert.equal(body.style.getPropertyValue('--mobile-map-window'), '56px', 'ArrowUp decreases window by 32px');
  handle.dispatchEvent({ type: 'keydown', key: 'End' });
  const maxVal = Number(handle.getAttribute('aria-valuemax'));
  assert.equal(body.style.getPropertyValue('--mobile-map-window'), `${maxVal}px`, 'End jumps to max bound');
  handle.dispatchEvent({ type: 'keydown', key: 'Home' });
  assert.equal(body.style.getPropertyValue('--mobile-map-window'), '56px', 'Home jumps to min bound');

  // dblclick resets --mobile-map-window
  const invBeforeDbl = invalidated;
  handle.dispatchEvent({ type: 'dblclick' });
  assert.equal(body.style.getPropertyValue('--mobile-map-window'), '', 'dblclick removes --mobile-map-window');
  assert.equal(invalidated, invBeforeDbl + 1, 'dblclick invalidates map size');

  // 4. openVehicleModal() & closeVehicleModal()
  app.openVehicleModal({ vehicleId: '2640' }, { lineCode: 'L1' });
  const modalBackdrop = harness.document.getElementById('vehicle-modal-backdrop');
  const modalBody = harness.document.getElementById('vehicle-modal-body');
  const modalCloseBtn = harness.document.getElementById('vehicle-modal-close-btn');
  assert.ok(modalBackdrop && modalBody && modalCloseBtn, 'openVehicleModal builds modal DOM');
  assert.ok(modalBody.innerHTML.includes('Bus #2640'), 'populates modal body from mapController.buildBusPopupHtml');
  assert.equal(bindPopupCalls, 1, 'binds popup handlers on modal body');
  assert.equal(modalOpenCalls, 1, 'opens modal backdrop');

  modalCloseBtn.click();
  assert.equal(modalCloseCalls, 1, 'close button closes vehicle modal');
  modalBackdrop.dispatchEvent({ type: 'click', target: modalBackdrop });
  assert.equal(modalCloseCalls, 2, 'backdrop click closes vehicle modal');

  // Exiting mobile line view clears CSS vars
  body.classList.remove('is-active-line-view');
  app.syncMobileLineMetrics();
  assert.equal(body.classList.contains('is-mobile-line-view'), false, 'removes is-mobile-line-view');
  assert.equal(body.style.getPropertyValue('--mobile-header-h'), '', 'clears --mobile-header-h on exit');

  harness.cleanup();
  ok('line-mobile.js metrics, sheet tabs, observers, pointer/keyboard drag, and vehicle modal verified');
}

function runMapVehiclesPopupOpenHandoffTest() {
  const harness = createMainScreenHarness();
  const createdMarkers = [];

  // Minimal Leaflet mock sufficient for TransitMap.prototype.renderBuses()
  function createMockMarker(latlng) {
    const handlers = new Map();
    let closePopupCalls = 0;
    const marker = {
      _latlng: { lat: latlng[0], lng: latlng[1] },
      _el: createMockElement('', { ownerDocument: harness.document }),
      addTo() { return this; },
      getElement() { return this._el; },
      getLatLng() { return this._latlng; },
      setLatLng(ll) { this._latlng = { lat: ll[0], lng: ll[1] }; return this; },
      setZIndexOffset() { return this; },
      bindPopup() { return this; },
      closePopup() { closePopupCalls++; },
      getClosePopupCalls() { return closePopupCalls; },
      on(ev, fn) {
        if (!handlers.has(ev)) handlers.set(ev, []);
        handlers.get(ev).push(fn);
        return this;
      },
      trigger(ev, payload) {
        for (const fn of handlers.get(ev) || []) fn(payload);
      }
    };
    createdMarkers.push(marker);
    return marker;
  }

  harness.sandbox.L = {
    divIcon: (opts) => opts,
    marker: (latlng) => createMockMarker(latlng)
  };
  harness.window.L = harness.sandbox.L;

  // Load real map slices via frontendLoader.cjs
  fl.loadMap(harness.sandbox);
  const RealTransitMap = harness.window.TransitMap;
  assert.equal(typeof RealTransitMap, 'function', 'loadMap exposes window.TransitMap');

  const openedModals = [];
  harness.window.transitApp = {
    openVehicleModal(busData, popupCtx) {
      openedModals.push({ busData, popupCtx });
    }
  };

  const map = Object.create(RealTransitMap.prototype);
  map.map = { removeLayer() {} };
  map.busMarkersMap = new Map();
  map.busMarkersByVehicleId = new Map();
  map.busMarkersByTripId = new Map();
  map.activePolylineCoords = [[41.534, 2.444], [41.545, 2.435]];
  map.secondaryRoutePolyline = null;
  map.applyMarkerAccessibleName = () => {};

  const busFixture = {
    vehicleId: '2699',
    tripId: 'TRIP_99',
    lat: 41.538,
    lon: 2.441,
    bearing: 90,
    toStop: 'Hospital'
  };

  map.updateBusMarkers([busFixture], '#00ea00', '#38bdf8', null, null, '5');
  assert.equal(createdMarkers.length, 1, 'updateBusMarkers creates 1 vehicle marker');
  const marker = createdMarkers[0];

  // 1. Without is-active-line-view on body: popupopen does NOT close popup or open modal
  harness.document.body.classList.remove('is-active-line-view');
  marker.trigger('popupopen');
  assert.equal(marker.getClosePopupCalls(), 0, 'does not close popup outside active-line view');
  assert.equal(openedModals.length, 0, 'does not invoke openVehicleModal outside active-line view');

  // 2. With is-active-line-view on body: popupopen closes Leaflet popup and delegates to openVehicleModal
  harness.document.body.classList.add('is-active-line-view');
  marker.trigger('popupopen');
  assert.equal(marker.getClosePopupCalls(), 1, 'closes Leaflet popup in active-line view');
  assert.equal(openedModals.length, 1, 'invokes window.transitApp.openVehicleModal once');
  assert.equal(openedModals[0].busData.vehicleId, '2699', 'passes exact entry.busData to openVehicleModal');
  assert.equal(openedModals[0].popupCtx.lineCode, '5', 'passes exact entry.popupCtx to openVehicleModal');

  harness.cleanup();
  ok('map-vehicles.js popupopen closes Leaflet popup and hands off to openVehicleModal only in active-line view');
}

runLineDesktopTests();
runLineAlertsDismissalTests();
runLineMobileTests();
runMapVehiclesPopupOpenHandoffTest();
console.log('✅ active_line_workspace_test.js passed!');
