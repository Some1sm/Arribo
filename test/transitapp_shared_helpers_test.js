const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function createHarness() {
  const elements = new Map();

  function makeEl(id) {
    const set = new Set();
    return {
      id,
      value: '',
      textContent: '',
      innerHTML: '',
      hidden: false,
      style: {},
      dataset: {},
      classList: {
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
      },
      addEventListener() {},
      setAttribute() {},
      getAttribute() { return null; },
      removeAttribute() {},
      querySelector() { return null; },
      querySelectorAll() { return []; },
      appendChild() {},
      insertBefore() {},
      focus() {},
      contains() { return false; }
    };
  }

  const documentObj = {
    title: '',
    hidden: false,
    documentElement: { setAttribute() {} },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener() {},
    createElement(tag) { return makeEl(`el-${tag}`); }
  };

  const i18n = {
    lang: 'ca',
    t(k, vars) {
      if (!vars) return k;
      const suffix = Object.entries(vars).map(([vk, vv]) => `${vk}=${vv}`).join(',');
      return `${k}:${suffix}`;
    }
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    Map,
    Set,
    Date,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    RegExp,
    Promise,
    encodeURIComponent,
    localStorage: {
      getItem() { return null; },
      setItem() {}
    },
    navigator: { language: 'ca' },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/', origin: 'http://localhost' },
    document: documentObj,
    window: null,
    ArriboI18n: i18n
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = () => {};
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext([fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.activeLineId = 'L1';
  app.activeDirection = '1';
  app.stopsViewMode = 'list';
  app.targetStopsByLine = {};
  app.allStops = [];
  app.activeBuses = [];
  app.availableLines = [];
  app.favoriteLines = [];
  app.expandedGroups = new Set();
  app.showTrainsInUI = true;
  app.LANDING_SEARCH_CAP = 60;
  app.lineAttr = () => '';
  app.catalogLine = () => null;
  app.loadLineSchedule = () => {};

  return {
    app,
    sandbox,
    getEl(id) { return documentObj.getElementById(id); }
  };
}

// 1. renderStopsBrowser single-direction mode: restriction chips, escaped data-stop-id on all 3 attributes, no data-dir-id
{
  const h = createHarness();
  h.app.stopsViewMode = 'list';
  h.app.activeDirection = '1';
  const rawId = 'S"1<x>&\'';
  const escapedId = h.sandbox.window.TransitUtils.esc(rawId);
  h.app.targetStopsByLine = { L1: rawId };

  const singleLineData = {
    id: 'L1',
    code: 'L1',
    direction: '1',
    stops: [
      { id: rawId, code: '100', name: 'Pl. Tereses', zone: 'Centre', boardOnly: true },
      { id: 'S2', code: '101', name: 'Hospital', zone: 'Nord', alightOnly: true, isCancelled: true, divertedBy: 'obres' }
    ]
  };

  h.app.renderStopsBrowser(singleLineData, 'L1');
  const html = h.getEl('stops-list-scroll').innerHTML;

  // Restriction chips rendered in single-direction mode
  assert.ok(html.includes('stop-restriction-badge is-board-only'), 'single-direction stop row must render boardOnly restriction chip');
  assert.ok(html.includes('stop.boardOnly'), 'single-direction stop row must render boardOnly label');
  assert.ok(html.includes('stop-restriction-badge is-alight-only'), 'single-direction stop row must render alightOnly restriction chip');
  assert.ok(html.includes('stop.alightOnly'), 'single-direction stop row must render alightOnly label');

  // All three data-stop-id attributes escaped (.stop-row-item, .stop-row-main, .btn-inspect-stop)
  const escapedAttrMatches = html.match(new RegExp(`data-stop-id="${escapedId.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}"`, 'g')) || [];
  assert.equal(escapedAttrMatches.length, 3, 'single-direction stop row must escape data-stop-id on all 3 elements');
  assert.ok(!html.includes(`data-stop-id="${rawId}"`), 'single-direction stop row must not contain unescaped data-stop-id');

  // Single-direction stop rows must omit data-dir-id
  assert.ok(!html.includes('data-dir-id='), 'single-direction stop rows must not include data-dir-id');

  // Target and diverted indicators preserved
  assert.ok(html.includes('target-stop'), 'target stop class preserved');
  assert.ok(html.includes('stops.diverted'), 'diverted stop status badge preserved');
  console.log('PASS 1: renderStopsBrowser single-direction renders restriction chips, escapes all 3 data-stop-id attrs, omits data-dir-id');
}

// 2. renderStopsBrowser both-directions mode: restriction chips, escaped data-stop-id on all 3 attributes, data-dir-id present (including "0")
{
  const h = createHarness();
  h.app.stopsViewMode = 'list';
  h.app.activeDirection = 'both';
  const rawId = 'ST"A<1>&2';
  const escapedId = h.sandbox.window.TransitUtils.esc(rawId);

  const bothLineData = {
    id: 'L2',
    code: 'L2',
    direction: 'both',
    allDirections: [
      {
        dirId: '0',
        name: 'Anada',
        stops: [
          { id: rawId, code: '201', name: 'Stop A', zone: 'Z1', boardOnly: true }
        ]
      },
      {
        dirId: '1',
        name: 'Tornada',
        stops: [
          { id: 'STB', code: '202', name: 'Stop B', zone: 'Z2', alightOnly: true }
        ]
      }
    ]
  };

  h.app.renderStopsBrowser(bothLineData, 'L2');
  const html = h.getEl('stops-list-scroll').innerHTML;

  assert.ok(html.includes('stop-restriction-badge is-board-only'), 'both-directions stop row must render boardOnly chip');
  assert.ok(html.includes('stop-restriction-badge is-alight-only'), 'both-directions stop row must render alightOnly chip');

  const escapedAttrMatches = html.match(new RegExp(`data-stop-id="${escapedId.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}"`, 'g')) || [];
  assert.equal(escapedAttrMatches.length, 3, 'both-directions stop row must escape data-stop-id on all 3 elements including .btn-inspect-stop');
  assert.ok(!html.includes(`data-stop-id="${rawId}"`), 'both-directions stop row must not contain unescaped data-stop-id');

  // data-dir-id="0" must be emitted on .stop-row-item and .stop-row-main even though "0" is falsy-like
  assert.match(html, /class="stop-row-item[^"]*"[^>]*data-dir-id="0"/, 'both-directions row item must emit data-dir-id="0"');
  assert.match(html, /class="stop-row-main[^"]*"[^>]*data-dir-id="0"/, 'both-directions row main button must emit data-dir-id="0"');
  assert.match(html, /class="stop-row-item[^"]*"[^>]*data-dir-id="1"/, 'both-directions second direction must emit data-dir-id="1"');
  console.log('PASS 2: renderStopsBrowser both-directions renders restriction chips, escapes all 3 data-stop-id attrs, preserves data-dir-id');
}

// 3. renderSchematicThermometer headers: both-directions and single-direction modes
{
  const h = createHarness();
  h.app.activeDirection = 'both';
  h.app.activeBuses = [
    { vehicleId: '2670', latitude: 41.54, longitude: 2.445, direction: '0', isRealTime: true }
  ];

  const bothData = {
    id: 'L1',
    code: 'L1',
    direction: 'both',
    lineColor: '#facc15', // light yellow -> dark ink expected from contrastInk
    secondaryColor: '#38bdf8',
    allDirections: [
      { dirId: '0', name: 'Hospital', stops: [{ id: 'A1', name: 'S1', lat: 41.54, lon: 2.445 }] },
      { dirId: '1', name: 'Rodalies', stops: [{ id: 'B1', name: 'S2', lat: 41.55, lon: 2.446 }, { id: 'B2', name: 'S3', lat: 41.56, lon: 2.447 }] }
    ]
  };

  h.app.renderSchematicThermometer(bothData, 'L1');
  const bothHtml = h.getEl('stops-schematic-scroll').innerHTML;
  const expectedInk = h.sandbox.window.TransitUtils.contrastInk('#facc15');

  assert.ok(bothHtml.includes('class="schematic-header-summary"'), 'both-directions schematic must render .schematic-header-summary');
  assert.ok(bothHtml.includes(`style="background:#facc15; color:${expectedInk};"`), 'both-directions header must apply contrastInk');
  assert.ok(bothHtml.includes('timeline.bothSummary:dirs=2,stops=3'), 'both-directions header must render bothSummary title');
  assert.ok(bothHtml.includes('timeline.activeOne:n=1'), '1 active vehicle must use timeline.activeOne');

  // Single-direction mode with 2 vehicles -> timeline.activeMany and explicit directionName + textColor
  h.app.activeDirection = '1';
  h.app.activeBuses = [
    { vehicleId: '2670', latitude: 41.54, longitude: 2.445, isRealTime: true },
    { vehicleId: '2671', latitude: 41.545, longitude: 2.446, isRealTime: true }
  ];
  const singleData = {
    id: 'L3',
    code: 'L3',
    direction: '1',
    directionName: 'Camí de la Serra',
    lineColor: '#009485',
    textColor: '#ffffff',
    stops: [
      { id: 'C1', name: 'Stop C1', lat: 41.54, lon: 2.445 },
      { id: 'C2', name: 'Stop C2', lat: 41.545, lon: 2.446 }
    ]
  };
  h.app.renderSchematicThermometer(singleData, 'L3');
  const singleHtml = h.getEl('stops-schematic-scroll').innerHTML;
  const singleExpectedInk = h.sandbox.window.TransitUtils.contrastInk('#009485', '#ffffff');

  assert.ok(singleHtml.includes('class="schematic-header-summary"'), 'single-direction schematic must render .schematic-header-summary');
  assert.ok(singleHtml.includes(`style="background:#009485; color:${singleExpectedInk};"`), 'single-direction header must honor contrastInk with textColor');
  assert.ok(singleHtml.includes('<span class="schematic-dir-title">Camí de la Serra</span>'), 'single-direction header must render directionName');
  assert.ok(singleHtml.includes('timeline.activeMany:n=2'), '2 active vehicles must use timeline.activeMany');
  console.log('PASS 3: renderSchematicThermometer headers work identically across both-directions and single-direction modes');
}

// 4. renderSingleSchematicTrack bus chips: docked vs in-transit markup, delay classes, eco badge, zero coords
{
  const h = createHarness();
  const html = h.app.renderSingleSchematicTrack({
    stops: [
      { id: 'ST1', name: 'Stop 1', seq: 1, lat: 41.2, lon: 0 },
      { id: 'ST2', name: 'Stop 2', seq: 2, lat: 0, lon: 2.4 }
    ],
    dirName: 'Anada',
    dirId: '0',
    lineColor: '#009485',
    lineCode: 'L1',
    activeVehicles: [
      { vehicleId: 'B1', vehicleRef: '2670', delayMins: 5, isHybrid: true, isRealTime: true, lat: 41.2, lon: 0 },
      { vehicleId: 'B2', delayMins: 0, speedKmh: 27.6, propulsionBadge: 'Híbrid', isRealTime: true, latitude: 0, longitude: 2.405 },
      { vehicleId: 'B3', delayMins: 2, speedKmh: 0, isRealTime: false, latitude: 0, longitude: 0 }
    ],
    currentTargetId: '',
    isHubStop: () => false,
    isBoth: false,
    dirIndex: 0
  });

  // Docked chip: docked + delay-late + pulse dot + #2670 + +5 min + hybrid eco + zero lon, no speed span inside docked container
  assert.ok(html.includes('schematic-bus-chip docked delay-late'), 'docked bus must have docked and delay-late classes');
  assert.ok(html.includes('<span class="schematic-bus-pulse-dot"></span>'), 'docked bus must render pulse dot');
  assert.ok(html.includes('#2670'), 'docked bus must prefer vehicleRef');
  assert.ok(html.includes('+5 min'), 'docked bus must render positive delay badge');
  assert.ok(html.includes('timeline.hybridEco'), 'docked hybrid bus must render eco badge');
  assert.ok(html.includes('data-vehicle-id="B1" data-lat="41.2" data-lon="0"'), 'docked bus must preserve 0 longitude');

  // In-transit chips: in-transit + delay-on-time/delay-warning + transit arrow + speed span + zero coords
  assert.ok(html.includes('schematic-bus-chip in-transit delay-on-time'), 'in-transit on-time bus must have in-transit and delay-on-time classes');
  assert.ok(html.includes('schematic-bus-chip in-transit delay-warning'), 'in-transit warning bus must have delay-warning class');
  assert.ok(html.includes('<span class="schematic-transit-arrow">↓</span>'), 'in-transit bus must render transit arrow');
  assert.ok(html.includes('<span class="schematic-bus-speed">28 km/h</span>'), 'in-transit bus with speed must render rounded km/h');
  assert.ok(html.includes('<span class="schematic-bus-speed">timeline.inTransit</span>'), 'in-transit bus without speed must fallback to timeline.inTransit');
  assert.ok(html.includes('<span class="schematic-bus-eco is-hybrid">Híbrid</span>'), 'in-transit bus must render custom propulsionBadge');
  assert.ok(html.includes('data-vehicle-id="B2" data-lat="0" data-lon="2.405"'), 'in-transit bus must preserve 0 latitude');
  assert.ok(html.includes('data-vehicle-id="B3" data-lat="0" data-lon="0"'), 'in-transit bus must preserve 0,0 coordinates');
  console.log('PASS 4: renderSingleSchematicTrack bus chips preserve docked/in-transit differences and zero coords');
}

// 5. Shared line search matcher in renderLandingLines and renderLinePicker
{
  const h = createHarness();
  const catalog = [
    { id: '1', code: 'L1', name: 'Circular Mataró', agency: 'Mataró Bus', agencyId: 'mataro' },
    { id: 'fgc:L6', lineRef: 'fgc:L6', code: 'L6', name: 'Sarrià — Pl. Catalunya', agency: 'FGC', agencyId: 'fgc' },
    { id: 'rod:R1', lineRef: 'rod:R1', code: 'R1', name: 'Molins de Rei - Maçanet', agency: 'Rodalies', agencyId: 'rodalies' }
  ];
  h.app.pickerLines = () => catalog;
  h.app.linesByOperator = (lines) => [{ op: { id: 'all', name: 'All' }, lines }];

  // Empty query fast path
  h.app.landingSearch = '   ';
  h.app.renderLandingLines();
  const allLandingHtml = h.getEl('landing-lines-container').innerHTML;
  assert.ok(allLandingHtml.includes('Circular Mataró') && allLandingHtml.includes('Sarrià') && allLandingHtml.includes('Maçanet'), 'empty query must return all lines');

  // Diacritic folding + 'linia ' prefix in renderLandingLines
  h.app.landingSearch = 'línia r1';
  h.app.renderLandingLines();
  const liniaHtml = h.getEl('landing-lines-container').innerHTML;
  assert.ok(liniaHtml.includes('data-line-id="rod:R1"'), 'folded "linia " prefix must match R1');
  assert.ok(!liniaHtml.includes('data-line-id="fgc:L6"'), 'non-matching lines must be excluded');

  // Compact query match in renderLinePicker + cityFilter precedence
  h.app.linePickerSearch = 'l 6';
  h.app.linePickerFilter = 'op:mataro';
  h.app.renderLinePicker();
  const filteredOutHtml = h.getEl('line-picker-container').innerHTML;
  assert.ok(filteredOutHtml.includes('picker.noLines'), 'cityFilter must take precedence over query match in renderLinePicker');

  h.app.linePickerFilter = 'op:fgc';
  h.app.renderLinePicker();
  const fgcHtml = h.getEl('line-picker-container').innerHTML;
  assert.ok(fgcHtml.includes('data-line-id="fgc:L6"'), 'op:fgc + compact query "l 6" must match fgc:L6');
  console.log('PASS 5: shared line search matcher works across renderLandingLines and renderLinePicker with cityFilter precedence');
}

// 6. Contrast ink consolidation across all 8 Mataró line colors (getContrastColor, #active-line-badge, .fav-line-chip)
{
  const h = createHarness();
  const contrastRatio = (hexA, hexB) => {
    const parse = (hex) => {
      const clean = hex.replace('#', '');
      const full = clean.length === 3 ? clean.split('').map(c => c + c).join('') : clean;
      return [0, 2, 4].map(i => parseInt(full.slice(i, i + 2), 16) / 255);
    };
    const lum = (rgb) => {
      const [r, g, b] = rgb.map(v => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const la = lum(parse(hexA));
    const lb = lum(parse(hexB));
    return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
  };

  const mataroLines = [
    { id: '1', code: 'L1', color: '#ff00ff', expectedInk: '#111315' },
    { id: '2', code: 'L2', color: '#804000', expectedInk: '#ffffff' },
    { id: '3', code: 'L3', color: '#808080', expectedInk: '#111315' },
    { id: '4', code: 'L4', color: '#ff0000', expectedInk: '#111315' },
    { id: '5', code: 'L5', color: '#00ea00', expectedInk: '#111315' },
    { id: '6', code: 'L6', color: '#febf01', expectedInk: '#111315' },
    { id: '7', code: 'L7', color: '#80ffff', expectedInk: '#111315' },
    { id: '8', code: 'L8', color: '#008040', expectedInk: '#ffffff' }
  ];

  h.app.availableLines = mataroLines;

  for (const line of mataroLines) {
    const viaHelper = h.app.getContrastColor(line.color);
    const viaUtils = h.sandbox.window.TransitUtils.contrastInk(line.color);
    assert.equal(viaHelper, viaUtils, `getContrastColor(${line.color}) must delegate to TransitUtils.contrastInk`);
    assert.equal(viaHelper, line.expectedInk, `${line.code} (${line.color}) must resolve to ${line.expectedInk}`);
    assert.ok(contrastRatio(line.color, viaHelper) >= 4.5, `${line.code} (${line.color}) with ${viaHelper} must meet 4.5:1`);

    h.app.renderLineBanner({ id: line.id, code: line.code, color: line.color, name: `Line ${line.code}` });
    const badge = h.getEl('active-line-badge');
    assert.equal(badge.style.background, line.color, `#active-line-badge background for ${line.code}`);
    assert.equal(badge.style.color, line.expectedInk, `#active-line-badge ink for ${line.code}`);

    h.app.renderFavArrivals('S1', {
      status: 'ok',
      departures: [{ lineId: line.id, lineColor: line.color, destination: 'Centre', minutesAway: 3, isRealTime: true }]
    });
    const favHtml = h.getEl('fav-arrivals-S1').innerHTML;
    assert.ok(
      favHtml.includes(`style="background:${line.color}; color:${line.expectedInk};"`),
      `.fav-line-chip for ${line.code} must pair ${line.color} with ${line.expectedInk}`
    );
  }

  // Respects operator textColor when >= 4.5:1, rejects it when < 4.5:1
  assert.equal(h.app.getContrastColor('#00ea00', '#000000'), '#000000', 'getContrastColor must honor passing preferredHex');
  assert.equal(h.app.getContrastColor('#00ea00', '#ffffff'), '#111315', 'getContrastColor must reject failing preferredHex');

  h.app.renderLineBanner({ id: '5', code: 'L5', color: '#00ea00', textColor: '#000000', name: 'L5' });
  assert.equal(h.getEl('active-line-badge').style.color, '#000000', '#active-line-badge must honor passing operator textColor');

  h.app.availableLines = [{ id: '5', code: 'L5', color: '#00ea00', textColor: '#000000' }];
  h.app.renderFavArrivals('S2', {
    status: 'ok',
    departures: [{ lineId: '5', destination: 'Centre', minutesAway: 2, isRealTime: true }]
  });
  assert.ok(
    h.getEl('fav-arrivals-S2').innerHTML.includes('style="background:#00ea00; color:#000000;"'),
    '.fav-line-chip must honor passing operator textColor'
  );

  console.log('PASS 6: all 8 Mataró line colors meet >= 4.5:1 across getContrastColor, #active-line-badge, and .fav-line-chip');
}

// 6. Canonical window.TransitUtils.t with and without ArriboI18n
{
  const h = createHarness();
  const tu = h.sandbox.window.TransitUtils;
  assert.equal(typeof tu.t, 'function', 'TransitUtils must expose canonical t');
  assert.equal(tu.t('stops.count', { n: 4 }, '{n} parades'), 'stops.count:n=4', 'TransitUtils.t delegates to ArriboI18n.t when available');

  // Without ArriboI18n: fallback with interpolation, 0 values, empty fallback, and key fallback
  const noI18nCtx = { window: null, document: { addEventListener() {} } };
  noI18nCtx.window = noI18nCtx;
  vm.createContext(noI18nCtx);
  fl.loadSharedUtils(noI18nCtx);
  const tFallback = noI18nCtx.TransitUtils.t;
  assert.equal(tFallback('util.fresh.agoSec', { n: 0 }, 'fa {n} s'), 'fa 0 s', 'TransitUtils.t interpolates 0 in fallback');
  assert.equal(tFallback('util.fresh.live', null, 'En directe'), 'En directe', 'TransitUtils.t returns fallback string without vars');
  assert.equal(tFallback('custom.empty', null, ''), '', 'TransitUtils.t preserves empty-string fallback');
  assert.equal(tFallback('timeline.dir1'), 'timeline.dir1', 'TransitUtils.t falls back to key when fallback is omitted');
  assert.equal(tFallback('timeline.title', { code: 'L1' }), 'timeline.title', 'TransitUtils.t does not throw when vars provided without fallback');
  console.log('PASS 6: TransitUtils.t handles ArriboI18n delegation, fallback interpolation, and missing fallback');
}

// 7. TransitUtils.formatSignedDelay and ObservatoriApp.prototype.formatSignedDelay delegation
{
  const obsCtx = {
    console: { log() {}, warn() {}, error() {} },
    document: {
      documentElement: { setAttribute() {}, getAttribute() { return 'dark'; } },
      addEventListener() {},
      getElementById() { return null; },
      querySelectorAll() { return []; }
    },
    localStorage: { getItem() { return null; }, setItem() {}, removeItem() {} },
    ArriboI18n: { lang: 'ca', t: (k) => k },
    window: null
  };
  obsCtx.window = obsCtx;
  vm.createContext(obsCtx);
  fl.loadSharedUtils(obsCtx);
  fl.runFilesInContext(['public/js/screens/observatori/obs-core.js'], obsCtx);
  vm.runInContext('this.__ObservatoriApp = ObservatoriApp;', obsCtx);

  const obs = Object.create(obsCtx.__ObservatoriApp.prototype);
  assert.equal(obs.formatSignedDelay(null), '—');
  assert.equal(obs.formatSignedDelay(-0), '0 min');
  assert.equal(obs.formatSignedDelay(2.4, ' min', { fixed: 1, dec: true }), '+2,4 min');
  obs.lang = () => 'en';
  assert.equal(obs.formatSignedDelay(2.4, ' min', { fixed: 1, dec: true }), '+2.4 min');
  assert.equal(obs.formatSignedDelay(-1.5, ' min', { fixed: 1, dec: true }), '-1.5 min');
  console.log('PASS 7: ObservatoriApp.prototype.formatSignedDelay delegates to TransitUtils.formatSignedDelay');
}

// 8. TransitUtils.resolveDirection handles allDirections, secondaryStops, single-dir, and custom dirIds
{
  const h = createHarness();
  const resolveDirection = h.sandbox.window.TransitUtils.resolveDirection;
  assert.equal(typeof resolveDirection, 'function', 'TransitUtils must expose resolveDirection');

  assert.equal(resolveDirection(null, 'both'), null, 'null lineData returns null');
  assert.equal(resolveDirection({ direction: '1', stops: [{ id: 'A' }], secondaryStops: [{ id: 'B' }] }, '1'), null, 'single direction returns null');

  const explicitDirs = [{ dirId: '0', name: 'A', stops: [] }, { dirId: '1', name: 'B', stops: [] }];
  assert.equal(resolveDirection({ direction: 'both', allDirections: explicitDirs }, 'both'), explicitDirs, 'returns allDirections when >1 entries');

  const synth = JSON.parse(JSON.stringify(resolveDirection({
    direction: 'both',
    directionName: 'Hospital',
    stops: [{ id: 'S1' }],
    secondaryStops: [{ id: 'S2' }]
  }, 'both')));
  assert.deepEqual(synth, [
    { dirId: '1', name: 'Hospital', stops: [{ id: 'S1' }] },
    { dirId: '0', name: 'timeline.dir2', stops: [{ id: 'S2' }] }
  ], 'synthesizes default dirId 1/0 from secondaryStops');

  const synthCustom = JSON.parse(JSON.stringify(resolveDirection({
    stops: [{ id: 'S1' }],
    secondaryStops: [{ id: 'S2' }]
  }, 'both', { primaryDirId: '0', secondaryDirId: '1' })));
  assert.deepEqual(synthCustom, [
    { dirId: '0', name: 'timeline.dir1', stops: [{ id: 'S1' }] },
    { dirId: '1', name: 'timeline.dir2', stops: [{ id: 'S2' }] }
  ], 'supports custom primaryDirId/secondaryDirId');
  console.log('PASS 8: TransitUtils.resolveDirection handles allDirections, secondaryStops, and custom dirIds');
}

// 9. TransitUtils.bindMapPopupHandlers binds shareLiveBus, extraHandler, and guards double binding
{
  const h = createHarness();
  const bind = h.sandbox.window.TransitUtils.bindMapPopupHandlers;
  assert.equal(typeof bind, 'function', 'TransitUtils must expose bindMapPopupHandlers');

  const shareCalls = [];
  const extraCalls = [];
  h.sandbox.window.transitApp = {
    shareLiveBus(v, l) { shareCalls.push([v, l]); }
  };

  let clickHandler = null;
  let listenerCount = 0;
  const root = {
    addEventListener(type, fn) {
      if (type === 'click') {
        listenerCount++;
        clickHandler = fn;
      }
    }
  };
  const popup = { getElement: () => root };

  assert.equal(bind(popup, (ev) => extraCalls.push(ev.tag)), true, 'first bind returns true');
  assert.equal(bind(popup, (ev) => extraCalls.push(ev.tag)), false, 'second bind is idempotent and returns false');
  assert.equal(listenerCount, 1, 'click listener attached only once');

  clickHandler({
    tag: 'share',
    target: {
      closest(sel) {
        return sel === '[data-share-vehicle]' ? { dataset: { shareVehicle: '2670', shareLine: 'L1' } } : null;
      }
    }
  });
  assert.deepEqual(shareCalls, [['2670', 'L1']], 'share click invokes transitApp.shareLiveBus');
  assert.deepEqual(extraCalls, [], 'share click does not fall through to extraHandler');

  clickHandler({
    tag: 'other',
    target: { closest: () => null }
  });
  assert.deepEqual(extraCalls, ['other'], 'non-share click delegates to extraHandler');
  console.log('PASS 9: TransitUtils.bindMapPopupHandlers handles share clicks, extraHandler, and idempotent binding');
}

// 10. TransitUtils.initStaticPageShell wires theme toggle, PWA init, /api/lines, footer sources, and error callback
async function testInitStaticPageShell() {
  async function runShell(fetchImpl) {
    let domReadyFn = null;
    let pwaInits = 0;
    const themeAttrs = [];
    const footerEl = { id: 'footer-sources', textContent: '' };
    const themeBtn = { id: 'btn-page-theme-toggle', addEventListener() {} };
    const onLinesData = [];
    const onLinesErrors = [];

    const ctx = {
      console: { log() {}, warn() {}, error() {} },
      Promise,
      Date,
      Map,
      Set,
      WeakSet,
      localStorage: { getItem: () => 'light', setItem() {}, removeItem() {} },
      document: {
        documentElement: {
          setAttribute(k, v) { if (k === 'data-theme') themeAttrs.push(v); },
          getAttribute() { return themeAttrs.at(-1) || 'dark'; }
        },
        getElementById(id) {
          if (id === 'footer-sources') return footerEl;
          if (id === 'btn-page-theme-toggle') return themeBtn;
          return null;
        },
        querySelectorAll: () => [],
        addEventListener(type, fn) { if (type === 'DOMContentLoaded') domReadyFn = fn; }
      },
      fetch: fetchImpl,
      TransitPwa: { init() { pwaInits++; } },
      window: null
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    fl.loadSharedUtils(ctx);
    assert.equal(typeof ctx.TransitUtils.initStaticPageShell, 'function', 'TransitUtils must expose initStaticPageShell');

    ctx.TransitUtils.initStaticPageShell({
      onLines(data) { onLinesData.push(data); },
      onLinesError(err) { onLinesErrors.push(err); }
    });
    assert.equal(typeof domReadyFn, 'function', 'initStaticPageShell registers DOMContentLoaded listener');
    domReadyFn();
    await new Promise((r) => setTimeout(r, 10));
    return { pwaInits, themeAttrs, footerText: footerEl.textContent, onLinesData, onLinesErrors };
  }

  const okRes = await runShell(async () => ({
    ok: true,
    json: async () => ({ operators: [{ id: 'mataro' }, { id: 'fgc' }], lines: [] })
  }));
  assert.equal(okRes.pwaInits, 1, 'initStaticPageShell calls TransitPwa.init()');
  assert.equal(okRes.themeAttrs.at(-1), 'light', 'initStaticPageShell initializes theme toggle');
  assert.equal(okRes.onLinesData.length, 1, 'initStaticPageShell calls onLines with payload');
  assert.ok(okRes.footerText.includes('(2)'), 'initStaticPageShell renders footer sources count');
  assert.equal(okRes.onLinesErrors.length, 0, 'successful load does not call onLinesError');

  const errRes = await runShell(async () => ({ ok: false, status: 503 }));
  assert.equal(errRes.onLinesData.length, 0, 'failed load does not call onLines');
  assert.equal(errRes.onLinesErrors.length, 1, 'failed load calls onLinesError');
  console.log('PASS 10: TransitUtils.initStaticPageShell wires theme, PWA, lines load, footer sources, and error handling');
}

// 11. Static regression check: zero duplicate `const t` translation wrappers or `const esc` wrappers in public/js/
{
  const jsFiles = fl.listJsFiles();
  const dupT = [];
  const dupEsc = [];
  for (const rel of jsFiles) {
    const src = fl.read(rel);
    const lines = src.split('\n');
    lines.forEach((line, idx) => {
      if (/\bconst\s+t\s*=\s*\([^)]*\)\s*=>\s*(?:\{\s*$|[^\n]*(?:ArriboI18n|i18n))/.test(line)) {
        // Allow only the specialized operator/bus suffix resolver in line-rail-panel.js if present
        if (!(rel === 'public/js/screens/main/line-rail-panel.js' && /const\s+t\s*=\s*\(k,\s*v\)\s*=>\s*\{/.test(line))) {
          dupT.push(`${rel}:${idx + 1}`);
        }
      }
      if (/\bconst\s+esc\s*=\s*(?:(?:\(\w+\)\s*=>\s*)?(?:window|global)\.TransitUtils\.esc)/.test(line)) {
        dupEsc.push(`${rel}:${idx + 1}`);
      }
    });
  }
  assert.deepEqual(dupT, [], `Duplicate const t translation wrappers found in public/js/: ${dupT.join(', ')}`);
  assert.deepEqual(dupEsc, [], `Duplicate const esc wrappers found in public/js/: ${dupEsc.join(', ')}`);
  console.log('PASS 11: zero duplicate const t or const esc wrappers remain across public/js/');
}

testInitStaticPageShell().then(() => {
  console.log('ALL TRANSITAPP SHARED HELPERS TESTS PASSED');
}).catch((err) => {
  console.error(err);
  process.exit(1);
});
