'use strict';

/**
 * test/vehicle_provenance_test.js
 *
 * Verifies the shared window.VehicleProvenance classifier and its integration
 * across network-vehicles.js, map-helpers.js, map-vehicles.js, map-core.js,
 * telemetry-timeline.js, and fleet-realtime.js for every backend positionSource
 * and flag combination.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

const ALL_PREDICTION_SOURCES = [
  'stop_predictions',
  'girona_stop_predictions',
  'reus_stop_predictions',
  'tmb_stop_predictions',
  'moventis_lleida_predictions',
  'moventis_sarfa_predictions',
  'moventis_costa_predictions',
  'moventis_tcc_predictions',
  'moventis_sarbus_predictions',
  'moventis_valles_predictions',
  'metro_predictions',
  'tram_predictions'
];

function createBaseSandbox({ skipProvenance = false, lang = 'ca' } = {}) {
  const elements = new Map();
  const makeEl = (id) => ({
    id,
    innerHTML: '',
    textContent: '',
    className: '',
    style: {},
    dataset: {},
    attributes: {},
    setAttribute(k, v) { this.attributes[k] = String(v); },
    getAttribute(k) { return this.attributes[k] ?? null; },
    removeAttribute(k) { delete this.attributes[k]; },
    addEventListener() {}
  });
  const doc = {
    documentElement: {
      lang,
      getAttribute: () => 'dark',
      setAttribute() {}
    },
    body: { classList: { contains: () => false } },
    addEventListener() {},
    removeEventListener() {},
    querySelectorAll: () => [],
    querySelector: () => null,
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    createElement(tag) { return makeEl(tag); },
    dispatchEvent() {}
  };
  const sandbox = {
    console,
    Math,
    Date,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Set,
    Map,
    RegExp,
    JSON,
    Intl,
    URL,
    setTimeout,
    clearTimeout,
    document: doc,
    navigator: {},
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    CustomEvent: function CustomEvent(type, init) { this.type = type; this.detail = init?.detail; },
    __skipVehicleProvenance: skipProvenance
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  sandbox.self = sandbox;
  vm.createContext(sandbox);
  return { sandbox, elements };
}

function loadI18n(sandbox, lang = 'ca') {
  fl.runFilesInContext([
    ...fl.I18N_LOCALE_FILES(lang, ['common', 'main']),
    fl.I18N_ENGINE_FILE
  ], sandbox);
  if (sandbox.ArriboI18n && typeof sandbox.ArriboI18n.setLang === 'function') {
    sandbox.ArriboI18n.setLang(lang, { silent: true });
  }
}

console.log('🧪 Testing centralized vehicle provenance classification...');

// ---------------------------------------------------------------------------
// 1. Pure window.VehicleProvenance contract for every backend positionSource
// ---------------------------------------------------------------------------
{
  const { sandbox } = createBaseSandbox();
  fl.runFilesInContext([fl.VEHICLE_PROVENANCE_FILE], sandbox);
  const vp = sandbox.VehicleProvenance;
  assert.ok(vp && Object.isFrozen(vp), 'window.VehicleProvenance must be exposed and frozen');

  for (const src of [...ALL_PREDICTION_SOURCES, 'tarragona_stop_predictions']) {
    const estIdBus = { vehicleId: 'EST_L1_001', isEstimated: true, isTheoretical: false, isGhostVehicle: false, positionSource: src };
    const namedBus = { vehicleId: '1825', isEstimated: true, isTheoretical: false, isGhostVehicle: false, positionSource: src };
    const implicitTheoBus = { vehicleId: 'EST_L1_002', isEstimated: true, positionSource: src };

    assert.equal(vp.isPredictionSource(src), true, `${src} must be a prediction source`);
    assert.equal(vp.isPredictionSource(estIdBus), true, `${src} object must be a prediction source`);
    assert.equal(vp.isTimetableGhost(estIdBus), false, `${src} EST_ bus must not be timetable ghost`);
    assert.equal(vp.isTimetableGhost(namedBus), false, `${src} named bus must not be timetable ghost`);
    assert.equal(vp.isTimetableGhost(implicitTheoBus), false, `${src} EST_ bus without isTheoretical must not be timetable ghost`);
    assert.equal(vp.isPredictionEstimated(estIdBus), true, `${src} EST_ bus must be prediction-estimated`);
    assert.equal(vp.isEstimated(estIdBus), true, `${src} EST_ bus must be estimated`);
    assert.equal(vp.isLiveGps(estIdBus), false, `${src} bus must not be live GPS`);
    assert.equal(vp.classify(estIdBus), 'prediction_estimated', `${src} EST_ bus must classify as prediction_estimated`);
    assert.equal(vp.classify(namedBus), 'prediction_estimated', `${src} named bus must classify as prediction_estimated`);
  }

  // gps_extrapolated: extrapolated GPS, not dead-reckoning and not timetable ghost
  const extrapEstId = { vehicleId: 'EST_AMB_1', isEstimated: true, isTheoretical: false, positionSource: 'gps_extrapolated' };
  const extrapNamed = { vehicleId: '4120', isEstimated: true, positionSource: 'gps_extrapolated' };
  assert.equal(vp.isExtrapolatedGps(extrapEstId), true);
  assert.equal(vp.isGpsSource(extrapEstId), true);
  assert.equal(vp.isTimetableGhost(extrapEstId), false);
  assert.equal(vp.isEstimated(extrapEstId), true);
  assert.equal(vp.isLiveGps(extrapEstId), false);
  assert.equal(vp.classify(extrapEstId), 'gps_extrapolated');
  assert.equal(vp.classify(extrapNamed), 'gps_extrapolated');

  // Operator live GPS: operator_gps (AMB) and sagales_gps_unofficial (Sagalés)
  const ambLive = { vehicleId: '4121', isRealTime: true, isEstimated: false, positionSource: 'operator_gps' };
  const sagalesLive = { vehicleId: '801', isRealTime: true, isEstimated: false, positionSource: 'sagales_gps_unofficial' };
  const sagalesEstId = { vehicleId: 'EST_SAG_1', isRealTime: true, isEstimated: false, positionSource: 'sagales_gps_unofficial' };
  for (const liveBus of [ambLive, sagalesLive, sagalesEstId]) {
    assert.equal(vp.isOperatorGps(liveBus), true);
    assert.equal(vp.isLiveGpsSource(liveBus), true);
    assert.equal(vp.isTimetableGhost(liveBus), false);
    assert.equal(vp.isEstimated(liveBus), false);
    assert.equal(vp.isLiveGps(liveBus), true);
    assert.equal(vp.classify(liveBus), 'operator_gps');
  }

  // Rail live sources
  const gtfsrt = { id: 'R1-1', isRealTime: true, isEstimated: false, positionSource: 'gtfsrt', ageSec: 12, stale: false };
  const renfeVisor = { id: 'R2-1', isRealTime: true, isEstimated: false, positionSource: 'renfe_visor_unofficial', ageSec: 8, stale: false };
  assert.equal(vp.classify(gtfsrt), 'rail_live');
  assert.equal(vp.classify(renfeVisor), 'rail_live');
  assert.equal(vp.classifyTrain(gtfsrt).status, 'live');
  assert.equal(vp.classifyTrain(renfeVisor).status, 'live');

  // Lost-GPS dead-reckoning (Mataró SIRI bus with isEstimated: true and no prediction/extrapolated source)
  const deadReckon = { vehicleId: '25', isEstimated: true, isGhostVehicle: false, isTheoretical: false };
  assert.equal(vp.isTimetableGhost(deadReckon), false);
  assert.equal(vp.isEstimated(deadReckon), true);
  assert.equal(vp.classify(deadReckon), 'dead_reckoning');

  // Mataró SIRI live GPS (omitted positionSource)
  const siriLive = { vehicleId: '26', isRealTime: true, isEstimated: false };
  assert.equal(vp.isTimetableGhost(siriLive), false);
  assert.equal(vp.isEstimated(siriLive), false);
  assert.equal(vp.classify(siriLive), 'siri_gps');

  // Timetable ghost combinations
  assert.equal(vp.isTimetableGhost({ vehicleId: '27', isGhostVehicle: true }), true);
  assert.equal(vp.isTimetableGhost({ vehicleId: '28', isTheoretical: true }), true);
  assert.equal(vp.isTimetableGhost({ vehicleId: 'EST_L1_0900' }), true);
  assert.equal(vp.isTimetableGhost({ vehicleId: 'EST_L1_0900', isTheoretical: false }), false);
  assert.equal(vp.classify({ vehicleId: 'EST_L1_0900' }), 'timetable_ghost');
  assert.equal(vp.classify({ vehicleId: '29', isGhostVehicle: true, positionSource: 'stop_predictions' }), 'timetable_ghost');
  assert.equal(vp.classify({ vehicleId: '30', isTheoretical: true, positionSource: 'girona_stop_predictions' }), 'timetable_ghost');

  // classifyTrain combinations
  assert.equal(vp.classifyTrain({ ageSec: 15, stale: false, isEstimated: true, positionSource: 'metro_predictions' }).status, 'estimated');
  assert.equal(vp.classifyTrain({ ageSec: 15, stale: false, isEstimated: true, positionSource: 'tram_predictions' }).status, 'estimated');
  assert.equal(vp.classifyTrain({ ageSec: 15, stale: false, isEstimated: false, positionSource: 'metro_predictions' }).status, 'estimated');
  assert.equal(vp.classifyTrain({ ageSec: 500, stale: true, isEstimated: true, positionSource: 'tram_predictions' }).status, 'stale');
  assert.equal(vp.classifyTrain({ ageSec: null, stale: false, isEstimated: true, positionSource: 'metro_predictions' }).status, 'unknown');

  ok('window.VehicleProvenance classifies all backend positionSource values and flag combinations');
}

// ---------------------------------------------------------------------------
// 2. network-vehicles.js: buildTrainPopupHtml & buildMoventisPopupHtml
// ---------------------------------------------------------------------------
for (const lang of ['ca', 'es', 'en']) {
  const { sandbox } = createBaseSandbox({ lang });
  fl.loadSharedUtils(sandbox);
  loadI18n(sandbox, lang);
  sandbox.NetworkMap = function NetworkMap() {};
  sandbox.NetworkMapHelpers = { canonicalLineCode: c => c, networkBusMarkerKey: b => b.vehicleId || b.id };
  sandbox.CANONICAL_BUS_ICON_INNER_SVG = '<svg/>';
  sandbox.TRAIN_ICON_INNER_SVG = '<svg/>';
  fl.runFilesInContext(['public/js/features/map/network-vehicles.js'], sandbox);

  const expectedEstBadge = lang === 'ca' ? 'Estimació' : (lang === 'es' ? 'Estimación' : 'Estimated');
  const expectedLiveBadge = lang === 'ca' ? 'En directe' : (lang === 'es' ? 'En directo' : 'Live');

  // TMB Metro estimated train
  const metroHtml = sandbox.buildTrainPopupHtml(
    { agencyId: 'tmb', lineCode: 'L1', mode: 'metro', ageSec: 20, stale: false, isRealTime: false, isEstimated: true, positionSource: 'metro_predictions' },
    { name: 'TMB Metro', attribution: 'TMB' },
    'tmb:L1'
  );
  assert.ok(metroHtml.includes('map-popup-status-badge estimated'), `[${lang}] TMB Metro must use estimated badge class`);
  assert.ok(metroHtml.includes(`<span>${expectedEstBadge}</span>`), `[${lang}] TMB Metro must show localized estimated badge`);
  assert.equal(metroHtml.includes('map-popup-status-badge live'), false, `[${lang}] TMB Metro must not show live badge`);

  // TRAM estimated train
  const tramHtml = sandbox.buildTrainPopupHtml(
    { agencyId: 'tram', lineCode: 'T4', mode: 'tram', ageSec: 18, stale: false, isRealTime: false, isEstimated: true, positionSource: 'tram_predictions' },
    { name: 'TRAM', attribution: 'TRAM' },
    'tram:T4'
  );
  assert.ok(tramHtml.includes('map-popup-status-badge estimated'), `[${lang}] TRAM must use estimated badge class`);
  assert.ok(tramHtml.includes(`<span>${expectedEstBadge}</span>`), `[${lang}] TRAM must show localized estimated badge`);
  assert.equal(tramHtml.includes('map-popup-status-badge live'), false, `[${lang}] TRAM must not show live badge`);

  // Live GTFS-RT train still shows live badge
  const liveRailHtml = sandbox.buildTrainPopupHtml(
    { agencyId: 'renfe_rodalies', lineCode: 'R1', mode: 'rail', ageSec: 12, stale: false, isRealTime: true, isEstimated: false, positionSource: 'gtfsrt' },
    { name: 'Rodalies', attribution: 'Renfe' },
    'renfe_rodalies:R1'
  );
  assert.ok(liveRailHtml.includes('map-popup-status-badge live'), `[${lang}] Rodalies live train must use live badge class`);
  assert.ok(liveRailHtml.includes(`<span>${expectedLiveBadge}</span>`), `[${lang}] Rodalies live train must show live badge`);

  // buildMoventisPopupHtml attributes Girona TMG and Reus Transport honestly
  const buildMov = vm.runInContext('buildMoventisPopupHtml', sandbox);
  const gironaHtml = buildMov({
    agencyId: 'girona_tmg',
    agency: 'Girona TMG',
    lineCode: 'L1',
    isRealTime: false,
    isEstimated: true,
    positionSource: 'girona_stop_predictions',
    nextStopEtaSec: 120,
    predictionAgeSec: 30
  }, null);
  assert.ok(gironaHtml.includes('Girona TMG'), `[${lang}] Girona popup must credit Girona TMG`);
  assert.equal(gironaHtml.includes('Moventis'), false, `[${lang}] Girona popup must not mention Moventis`);

  const reusHtml = buildMov({
    agencyId: 'reus_transport',
    agency: 'Reus Transport',
    lineCode: 'L10',
    isRealTime: false,
    isEstimated: true,
    positionSource: 'reus_stop_predictions',
    nextStopEtaSec: 180,
    predictionAgeSec: 40
  }, null);
  assert.ok(reusHtml.includes('Reus Transport'), `[${lang}] Reus popup must credit Reus Transport`);
  assert.equal(reusHtml.includes('Moventis'), false, `[${lang}] Reus popup must not mention Moventis`);

  // Missing agency falls back to generic operator copy (no hardcoded Moventis in note)
  const genericHtml = buildMov({
    agencyId: 'other',
    lineCode: 'L9',
    isRealTime: false,
    isEstimated: true,
    positionSource: 'other_predictions'
  }, null);
  const noteMatch = genericHtml.match(/<div class="train-popup-note">([^<]+)<\/div>/);
  assert.ok(noteMatch && !noteMatch[1].includes('Moventis'), `[${lang}] missing agency note must use generic operator copy`);
}
ok('buildTrainPopupHtml and buildMoventisPopupHtml render truthful badges and agency notes across ca/es/en');

// ---------------------------------------------------------------------------
// 3. map-helpers.js, map-vehicles.js, map-core.js
// ---------------------------------------------------------------------------
{
  const { sandbox } = createBaseSandbox({ lang: 'ca' });
  fl.loadSharedUtils(sandbox);
  loadI18n(sandbox, 'ca');
  fl.loadMap(sandbox);

  const mapProto = sandbox.TransitMap.prototype;
  const resolveSourceInfo = sandbox.TransitMapHelpers.resolveSourceInfo;
  const fakeMap = Object.create(mapProto);
  fakeMap.currentLineId = 'L1';

  const regionalPredBuses = [
    { name: 'Girona TMG EST_', vehicleId: 'EST_GIR_1', isEstimated: true, isTheoretical: false, isGhostVehicle: false, positionSource: 'girona_stop_predictions', lat: 41.98, lon: 2.82, lineCode: 'L1' },
    { name: 'Lleida EST_', vehicleId: 'EST_LLE_1', isEstimated: true, isTheoretical: false, isGhostVehicle: false, positionSource: 'moventis_lleida_predictions', lat: 41.61, lon: 0.62, lineCode: 'L1' },
    { name: 'Reus EST_', vehicleId: 'EST_REU_1', isEstimated: true, isTheoretical: false, isGhostVehicle: false, positionSource: 'reus_stop_predictions', lat: 41.15, lon: 1.10, lineCode: 'L10' },
    { name: 'Moventis SARFA EST_', vehicleId: 'EST_SAR_1', isEstimated: true, isTheoretical: false, isGhostVehicle: false, positionSource: 'moventis_sarfa_predictions', lat: 41.80, lon: 3.00, lineCode: 'e2' },
    { name: 'TMB EST_', vehicleId: 'EST_TMB_1', isEstimated: true, isTheoretical: false, isGhostVehicle: false, positionSource: 'tmb_stop_predictions', lat: 41.39, lon: 2.17, lineCode: 'H6' },
    { name: 'TMB named', vehicleId: '1825', isEstimated: true, isTheoretical: false, isGhostVehicle: false, positionSource: 'tmb_stop_predictions', lat: 41.39, lon: 2.17, lineCode: 'H6' }
  ];

  for (const bus of regionalPredBuses) {
    const popupHtml = fakeMap.buildBusPopupHtml(bus, { isGhost: true, isEst: true, busColor: '#007a5a' });
    assert.ok(popupHtml.includes('map-popup-status-badge estimated'), `${bus.name}: popup must use estimated badge`);
    assert.equal(popupHtml.includes('Sense GPS'), false, `${bus.name}: popup must not show Sense GPS ghost badge`);
    assert.ok(popupHtml.includes('Posició estimada (previsions)'), `${bus.name}: popup source tag must be stop predictions`);
    assert.equal(popupHtml.includes('GPS perdut'), false, `${bus.name}: popup must not say GPS perdut`);

    const aria = fakeMap.buildVehicleAriaLabel(bus, { isGhost: true, isEst: true });
    assert.ok(aria.includes('posició estimada'), `${bus.name}: ARIA label must say posició estimada`);
    assert.equal(aria.includes('horari programat'), false, `${bus.name}: ARIA label must not say horari programat`);
  }

  // gps_extrapolated is explicitly extrapolated GPS, not dead-reckoning
  const extrapBus = { vehicleId: '4120', isEstimated: true, isTheoretical: false, positionSource: 'gps_extrapolated', lat: 41.39, lon: 2.17, lineCode: 'C-10' };
  const extrapInfo = resolveSourceInfo(extrapBus, true, false);
  assert.equal(extrapInfo.shortText, 'GPS extrapolat');
  assert.equal(extrapInfo.shortText.includes('GPS perdut'), false);

  // Lost-GPS dead-reckoning still renders dead-reckoning
  const lostGpsBus = { vehicleId: '25', isEstimated: true, isTheoretical: false, lat: 41.54, lon: 2.44, lineCode: 'L1' };
  const lostInfo = resolveSourceInfo(lostGpsBus, true, false);
  assert.equal(lostInfo.shortText, 'Càlcul per estima (GPS perdut)');

  // Sagalés live GPS renders non-SIRI operator GPS tag
  const sagalesBus = { vehicleId: '801', isRealTime: true, isEstimated: false, positionSource: 'sagales_gps_unofficial', lat: 41.54, lon: 2.44, lineCode: 'e11.1' };
  const sagalesPopup = fakeMap.buildBusPopupHtml(sagalesBus, { isGhost: false, isEst: false });
  assert.ok(sagalesPopup.includes('GPS en directe (operador)'), 'Sagalés popup must show operator GPS source tag');
  assert.equal(sagalesPopup.includes('SIRI'), false, 'Sagalés popup must not show SIRI');

  // AMB live GPS keeps AMB tag; Mataró SIRI keeps SIRI tag
  assert.equal(resolveSourceInfo({ vehicleId: '4121', isRealTime: true, positionSource: 'operator_gps' }, false, false).shortText, 'GPS en directe (AMB)');
  assert.equal(resolveSourceInfo({ vehicleId: '26', isRealTime: true }, false, false).shortText, 'GPS Directe (SIRI)');

  // Timetable ghost still renders ghost badge and ARIA status
  const ghostBus = { vehicleId: 'EST_L1_0900', isGhostVehicle: true, isTheoretical: true, lat: 41.54, lon: 2.44, lineCode: 'L1' };
  const ghostPopup = fakeMap.buildBusPopupHtml(ghostBus, { isGhost: true, isEst: false });
  assert.ok(ghostPopup.includes('Sense GPS'), 'Timetable ghost popup must render Sense GPS');
  assert.ok(fakeMap.buildVehicleAriaLabel(ghostBus, { isGhost: true }).includes('horari programat'));

  ok('map-helpers.js, map-vehicles.js, and map-core.js classify predictions, extrapolated GPS, Sagalés GPS, and ghosts consistently');
}

// ---------------------------------------------------------------------------
// 4. telemetry-timeline.js & fleet-realtime.js
// ---------------------------------------------------------------------------
{
  const { sandbox, elements } = createBaseSandbox({ lang: 'ca' });
  fl.loadSharedUtils(sandbox);
  loadI18n(sandbox, 'ca');
  sandbox.TransitApp = function TransitApp() {};
  fl.runFilesInContext([
    'public/js/screens/main/telemetry-timeline.js',
    'public/js/screens/main/fleet-realtime.js'
  ], sandbox);

  const app = Object.create(sandbox.TransitApp.prototype);
  app.esc = sandbox.TransitUtils.esc;
  app.catalogOperators = () => [];

  // Prediction bus with EST_ ID in telemetry cockpit must NOT be a ghost
  const tmbEstBus = {
    tripId: 'tmb-trip-1',
    vehicleId: 'EST_TMB_H6_1',
    isEstimated: true,
    isTheoretical: false,
    isGhostVehicle: false,
    positionSource: 'tmb_stop_predictions',
    lat: 41.39,
    lon: 2.17,
    toStop: 'Zona Universitària'
  };
  app.selectedVehicleId = tmbEstBus.tripId;
  app.renderTelemetryCockpit({ activeBuses: [tmbEstBus] });

  const chipsHtml = elements.get('telemetry-vehicles-chips').innerHTML;
  assert.equal(chipsHtml.includes('ghost-chip'), false, 'TMB EST_ prediction bus chip must not have ghost-chip');
  assert.equal(chipsHtml.includes('⚡'), false, 'TMB EST_ prediction bus chip must not show ghost lightning icon');
  assert.equal(elements.get('telemetry-ghost-notice').style.display, 'none', 'ghost notice must be hidden for prediction bus');
  assert.equal(elements.get('telemetry-status-badge').className, 'telemetry-status-badge estimated', 'status badge must be estimated');

  // True timetable ghost in telemetry cockpit MUST remain a ghost
  const mataroGhost = {
    tripId: 'ghost-1',
    vehicleId: 'EST_L1_0900',
    isGhostVehicle: true,
    isTheoretical: true,
    lat: 41.54,
    lon: 2.44,
    departureTime: '09:00'
  };
  app.selectedVehicleId = mataroGhost.tripId;
  app.renderTelemetryCockpit({ activeBuses: [mataroGhost] });
  assert.ok(elements.get('telemetry-vehicles-chips').innerHTML.includes('ghost-chip'), 'true ghost chip must have ghost-chip');
  assert.equal(elements.get('telemetry-ghost-notice').style.display, 'flex', 'ghost notice must be shown for timetable ghost');
  assert.equal(elements.get('telemetry-status-badge').className, 'telemetry-status-badge ghost');

  // fleet-realtime.js updateActiveBusesCount uses prediction copy for Girona, Lleida, Reus, Moventis NAP, TMB
  const predTagOne = sandbox.TransitUtils.t('map.estPredOne', { n: 1 });
  const ghostTagOne = sandbox.TransitUtils.t('map.estOne', { n: 1 });
  assert.notEqual(predTagOne, ghostTagOne, 'prediction counter copy must differ from timetable ghost copy');

  for (const [agencyId, src] of [
    ['girona_tmg', 'girona_stop_predictions'],
    ['lleida', 'moventis_lleida_predictions'],
    ['reus_transport', 'reus_stop_predictions'],
    ['moventis_sarfa', 'moventis_sarfa_predictions'],
    ['tmb', 'tmb_stop_predictions']
  ]) {
    const bus = { vehicleId: `EST_${agencyId}_1`, isEstimated: true, isTheoretical: false, positionSource: src };
    app.updateActiveBusesCount(1, { agencyId, activeBuses: [bus] });
    assert.equal(elements.get('map-bus-counter-tag').innerHTML, sandbox.TransitUtils.esc(predTagOne), `${agencyId} (${src}) must use prediction counter copy`);
  }

  // Timetable ghost line still uses timetable-only counter copy
  app.updateActiveBusesCount(1, { agencyId: 'mataro', activeBuses: [mataroGhost] });
  assert.equal(elements.get('map-bus-counter-tag').innerHTML, sandbox.TransitUtils.esc(ghostTagOne), 'timetable ghost must use timetable counter copy');

  ok('telemetry-timeline.js and fleet-realtime.js classify prediction buses and timetable ghosts accurately');
}

// ---------------------------------------------------------------------------
// 5. Graceful fallback when window.VehicleProvenance is omitted in isolated tests
// ---------------------------------------------------------------------------
{
  const { sandbox } = createBaseSandbox({ skipProvenance: true, lang: 'ca' });
  fl.loadSharedUtils(sandbox);
  loadI18n(sandbox, 'ca');
  assert.equal(sandbox.VehicleProvenance, undefined, 'precondition: VehicleProvenance not loaded');

  sandbox.NetworkMap = function NetworkMap() {};
  sandbox.NetworkMapHelpers = { canonicalLineCode: c => c, networkBusMarkerKey: b => b.vehicleId || b.id };
  sandbox.CANONICAL_BUS_ICON_INNER_SVG = '<svg/>';
  sandbox.TRAIN_ICON_INNER_SVG = '<svg/>';
  fl.loadMap(sandbox);
  fl.runFilesInContext(['public/js/features/map/network-vehicles.js'], sandbox);

  const estTrainHtml = sandbox.buildTrainPopupHtml(
    { agencyId: 'tmb', lineCode: 'L3', mode: 'metro', ageSec: 10, stale: false, isEstimated: true },
    { name: 'TMB Metro' },
    'tmb:L3'
  );
  assert.ok(estTrainHtml.includes('map-popup-status-badge estimated'), 'fallback train popup still marks isEstimated train as estimated');

  const sagInfo = sandbox.TransitMapHelpers.resolveSourceInfo(
    { vehicleId: '801', isRealTime: true, positionSource: 'sagales_gps_unofficial' },
    false,
    false
  );
  assert.equal(sagInfo.shortText, 'GPS en directe (operador)', 'fallback resolveSourceInfo still avoids SIRI for Sagalés');
  ok('consumers preserve safe fallback behavior when window.VehicleProvenance is not injected');
}

console.log('🎉 ALL VEHICLE PROVENANCE ASSERTIONS PASSED!');
