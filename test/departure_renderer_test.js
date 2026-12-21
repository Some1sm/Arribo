/**
 * test/departure_renderer_test.js
 *
 * Verifies the shared departure row renderer (TransitApp.prototype.buildDepartureRowsHtml)
 * and its callers (renderDeparturesInto and renderModalDepartures) in public/js/screens/main/departures.js:
 *  - Shared field parity between the main board and stop modal
 *  - Explicit view differences (cancelledBanner, line-badge-sm, linePrefix fallback,
 *    empty states, mapsLink, scroll footer, proximity alarm handler)
 *  - Consistent sanitization (this.esc and safePillClass) for schedTime, stopSeq,
 *    depTime, pillClass, and lineId in both surfaces
 *  - Edge cases (midnight rollover layover, dSec < aSec clamping, missing lineId)
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing shared departure row renderer...');

function createMockElement(id = '') {
  const classes = new Set();
  return {
    id,
    innerHTML: '',
    textContent: '',
    href: '',
    onclick: null,
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (classes.has(c)) classes.delete(c);
          else classes.add(c);
        } else if (force) {
          classes.add(c);
        } else {
          classes.delete(c);
        }
      },
      contains(c) { return classes.has(c); }
    }
  };
}

function loadTransitApp() {
  const elements = new Map();
  const getOrCreate = (id) => {
    if (!elements.has(id)) elements.set(id, createMockElement(id));
    return elements.get(id);
  };

  const i18nMock = {
    t(key, vars) {
      if (!vars) return key;
      const serialized = Object.keys(vars)
        .sort()
        .map((k) => `${k}=${vars[k]}`)
        .join(',');
      return `${key}[${serialized}]`;
    }
  };

  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Boolean,
    Array,
    Object,
    RegExp,
    Map,
    Set,
    JSON,
    URL,
    isNaN,
    parseInt,
    parseFloat,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    window: null,
    document: {
      getElementById(id) {
        return elements.has(id) ? elements.get(id) : null;
      },
      addEventListener() {},
      querySelector() { return null; },
      querySelectorAll() { return []; }
    },
    navigator: {},
    localStorage: { getItem() { return null; }, setItem() {}, removeItem() {} }
  };

  sandbox.window = {
    ArriboI18n: i18nMock,
    addEventListener() {},
    removeEventListener() {},
    location: { search: '', pathname: '/', hash: '' },
    history: { replaceState() {} }
  };
  sandbox.globalThis = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const TransitApp = sandbox.__TransitApp;
  assert.equal(typeof TransitApp, 'function', 'TransitApp class loaded from public/js/screens/main/');

  function makeApp(overrides = {}) {
    const app = Object.create(TransitApp.prototype);
    app.activeLineId = 'L1';
    app.targetStopId = 'S100';
    app.activeLineData = {
      targetStop: { id: 'S100', seq: 4, isCancelled: false },
      stops: [{ id: 'S100', seq: 4, name: 'Pl. Tereses', isCancelled: false }]
    };
    app.activeProximityAlarm = null;
    app.resolveBusForDeparture = (dep) => {
      if (dep.vehicleId === 'BUS_42') {
        return { vehicleId: 'BUS_42', lat: 41.54, lon: 2.44 };
      }
      return null;
    };
    app.toggleProximityAlarm = (stop) => {
      app._lastAlarmToggle = stop;
    };
    return Object.assign(app, overrides);
  }

  return { TransitApp, makeApp, elements, getOrCreate };
}

// 1. Shared field parity between renderDeparturesInto (both directions) and renderModalDepartures
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const app = makeApp({ activeDirection: 'both' });
  const boardContainer = getOrCreate('departures-list-container');
  const boardBadge = getOrCreate('dep-count-badge');
  const modalContainer = getOrCreate('modal-departures-list');
  const modalBadge = getOrCreate('modal-departures-count-badge');

  const departures = [
    {
      lineId: 'L1',
      departureTime: '12:05',
      scheduledTime: '12:00',
      minutesAway: 3,
      delayMins: 5,
      delayStatus: 'delayed',
      isRealTime: true,
      vehicleId: 'BUS_42',
      destination: 'Cap a Hospital de Mataró'
    },
    {
      lineId: 'L1',
      departureTime: '12:20',
      scheduledTime: '12:18',
      minutesAway: 18,
      delayMins: 2,
      isEstimated: true,
      delaySource: 'upstream_propagated',
      destination: 'Cirera'
    },
    {
      lineId: 'L1',
      departureTime: '12:40',
      minutesAway: 38,
      isCancelled: true,
      destination: 'Parc Central'
    }
  ];

  app.renderDeparturesInto('departures-list-container', 'dep-count-badge', departures);
  assert.ok(boardContainer.innerHTML.includes('class="dep-dest"'), 'both-directions board shows per-row destination');

  // Single direction omits redundant per-row destination on the main board
  const singleDirApp = makeApp({ activeDirection: '0' });
  const singleContainer = getOrCreate('departures-list-single');
  const singleBadge = getOrCreate('dep-count-badge-single');
  singleDirApp.renderDeparturesInto('departures-list-single', 'dep-count-badge-single', departures);
  assert.equal(singleBadge.textContent, 'dep.count[n=3]');
  assert.ok(!singleContainer.innerHTML.includes('class="dep-dest"'), 'single-direction board omits redundant per-row destination');

  app.renderModalDepartures(
    { departures, stop: { lat: 41.54, lon: 2.44, name: 'Pl. Tereses' } },
    'S100',
    3,
    [{ seq: 1 }, { seq: 2 }, { seq: 3 }, { seq: 4, name: 'Pl. Tereses' }]
  );

  assert.equal(boardBadge.textContent, 'dep.count[n=3]');
  assert.equal(modalBadge.textContent, 'dep.count[n=3]');

  // Strip only the intentional line-badge-sm span from modal HTML and compare
  const strippedModalHtml = modalContainer.innerHTML.replace(
    /<span class="line-badge-sm"[^>]*>L1<\/span>/g,
    ''
  );
  assert.equal(
    strippedModalHtml,
    boardContainer.innerHTML,
    'main board and stop modal produce identical markup for all shared fields'
  );
  assert.ok(
    modalContainer.innerHTML.includes('<span class="line-badge-sm"'),
    'modal renders line-badge-sm when lineId is present'
  );
  assert.ok(
    !boardContainer.innerHTML.includes('line-badge-sm'),
    'main board does not render line-badge-sm'
  );
  ok('renderDeparturesInto and renderModalDepartures produce identical markup for shared fields');
}

// 2. Intentional view differences: cancelledBanner, line-badge-sm, linePrefix, empty states, mapsLink, alarm handler, scroll footer
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const app = makeApp({
    activeLineId: 'L3',
    targetStopId: 'S200',
    activeLineData: {
      targetStop: { id: 'S200', seq: 2, isCancelled: true },
      stops: [{ id: 'S200', seq: 2, name: 'Rodalies', isCancelled: true }]
    }
  });

  const boardContainer = getOrCreate('departures-list-container');
  const boardBadge = getOrCreate('dep-count-badge');
  const modalContainer = getOrCreate('modal-departures-list');
  const modalBadge = getOrCreate('modal-departures-count-badge');
  const mapsLink = getOrCreate('modal-maps-link');
  const alarmBtn = getOrCreate('modal-proximity-alarm-btn');
  const alarmBtnText = getOrCreate('modal-alarm-btn-text');

  // Departure without lineId tests linePrefix fallback and omitted line-badge-sm
  const noLineDep = [
    {
      departureTime: '14:10',
      minutesAway: 5,
      delayMins: 0,
      isRealTime: false,
      destination: 'Cerdanyola'
    }
  ];

  app.renderDeparturesInto('departures-list-container', 'dep-count-badge', noLineDep);
  app.renderModalDepartures(
    { departures: noLineDep, stop: { lat: 41.533, lon: 2.445, name: 'Rodalies' } },
    'S200',
    1,
    [{ seq: 1 }, { seq: 2, name: 'Rodalies', lat: 41.533, lon: 2.445 }]
  );

  // cancelledBanner in main board only
  assert.ok(boardContainer.innerHTML.includes('dep.cancelledTitle'), 'main board includes cancelledBanner');
  assert.ok(!modalContainer.innerHTML.includes('dep.cancelledTitle'), 'modal omits cancelledBanner');

  // linePrefix fallback in aria-label
  assert.ok(
    boardContainer.innerHTML.includes('prefix=dep.linePrefix[id=L3]'),
    'main board falls back to activeLineId for aria-label linePrefix'
  );
  assert.ok(
    modalContainer.innerHTML.includes('prefix=,time=14:10'),
    'modal omits linePrefix fallback when dep.lineId is missing'
  );

  // Missing lineId when showLineBadge: true omits line-badge-sm
  assert.ok(
    !modalContainer.innerHTML.includes('line-badge-sm'),
    'modal omits line-badge-sm when dep.lineId is missing'
  );

  // Badge singular count, mapsLink, and alarm button handler
  assert.equal(boardBadge.textContent, 'dep.countOne[n=1]');
  assert.equal(modalBadge.textContent, 'dep.countOne[n=1]');
  assert.equal(mapsLink.href, 'https://www.google.com/maps/dir/?api=1&destination=41.533,2.445&travelmode=walking');
  assert.equal(alarmBtnText.textContent, 'modal.alarmOff');
  assert.equal(alarmBtn.classList.contains('active'), false);
  assert.equal(typeof alarmBtn.onclick, 'function');

  let prevented = false;
  alarmBtn.onclick({ preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.deepEqual({ ...app._lastAlarmToggle }, {
    id: 'S200',
    name: 'Rodalies',
    lat: 41.533,
    lon: 2.445
  });

  // Empty states
  app.renderDeparturesInto('departures-list-container', 'dep-count-badge', []);
  assert.ok(boardContainer.innerHTML.includes('dep.none'));
  app.renderModalDepartures({ departures: [], stop: {} }, 'S200', 1, []);
  assert.ok(modalContainer.innerHTML.includes('modal.none'));

  // Scroll footer removed and page board capped at 5 departures
  const sixDeps = Array.from({ length: 6 }, (_, i) => ({
    departureTime: `15:0${i}`,
    minutesAway: i + 1,
    destination: 'Dest'
  }));
  assert.ok(!app.buildDepartureRowsHtml(sixDeps).includes('dep-scroll-footer'), 'scroll footer omitted even for >5 rows');
  const depBadge = getOrCreate('dep-count-badge');
  app.renderDeparturesInto('departures-list-container', 'dep-count-badge', sixDeps);
  assert.equal((boardContainer.innerHTML.match(/class="departure-item /g) || []).length, 5, 'page board caps departures at 5 rows');
  assert.ok(depBadge.textContent.includes('5'), 'page board badge reflects capped count of 5');
  ok('intentional view differences, empty states, mapsLink, alarm handler, no scroll footer, and 5-row cap preserved');
}

// 3. Sanitization of malicious schedTime, stopSeq, depTime, pillClass, and lineId in BOTH surfaces
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const maliciousStopSeq = '4" onclick="alert(2)';
  const app = makeApp({
    activeLineId: 'L1',
    targetStopId: 'S"bad',
    activeLineData: {
      targetStop: { id: 'S"bad', seq: maliciousStopSeq, isCancelled: false },
      stops: [{ id: 'S"bad', seq: maliciousStopSeq, isCancelled: false }]
    }
  });

  const boardContainer = getOrCreate('departures-list-container');
  const modalContainer = getOrCreate('modal-departures-list');
  getOrCreate('dep-count-badge');
  getOrCreate('modal-departures-count-badge');

  const maliciousDeps = [
    {
      lineId: 'L1<svg onload=alert(5)>',
      departureTime: '12:05<script>alert(3)</script>',
      scheduledTime: '12:00<img src=x onerror=alert(1)>',
      minutesAway: 4,
      delayMins: 0,
      delayStatus: 'delayed" onclick="alert(4)',
      isRealTime: true,
      destination: 'Mataró <b>Parc</b>'
    }
  ];

  app.renderDeparturesInto('departures-list-container', 'dep-count-badge', maliciousDeps);
  app.renderModalDepartures(
    { departures: maliciousDeps, stop: {} },
    'S"bad',
    0,
    [{ seq: maliciousStopSeq }]
  );

  for (const [surface, html] of [
    ['renderDeparturesInto', boardContainer.innerHTML],
    ['renderModalDepartures', modalContainer.innerHTML]
  ]) {
    assert.ok(!html.includes('<img src=x'), `${surface} escapes schedTime HTML`);
    assert.ok(html.includes('&lt;img src=x onerror=alert(1)&gt;'), `${surface} preserves escaped schedTime`);
    assert.ok(!html.includes('onclick="alert(2)'), `${surface} escapes stopSeq attribute`);
    assert.ok(html.includes('data-stop-seq="4&quot; onclick=&quot;alert(2)"'), `${surface} preserves escaped stopSeq`);
    assert.ok(!html.includes('<script>alert(3)</script>'), `${surface} escapes depTime HTML`);
    assert.ok(html.includes('&lt;script&gt;alert(3)&lt;/script&gt;'), `${surface} preserves escaped depTime`);
    assert.ok(!html.includes('onclick="alert(4)'), `${surface} sanitizes invalid pillClass`);
    assert.ok(html.includes('class="dep-delay-pill scheduled"'), `${surface} falls back invalid pillClass to scheduled`);
    assert.ok(!html.includes('<svg onload=alert(5)>'), `${surface} escapes lineId`);
  }
  assert.ok(
    modalContainer.innerHTML.includes('L1&lt;svg onload=alert(5)&gt;'),
    'renderModalDepartures escapes lineId inside line-badge-sm'
  );
  ok('malicious schedTime, stopSeq, depTime, pillClass, and lineId are sanitized in both surfaces');
}

// 4. Edge cases: midnight rollover layover & dSec < aSec clamping & pillClass validation
{
  const { makeApp } = loadTransitApp();
  const app = makeApp();

  // Midnight rollover: arrives 23:55, departs 00:05 -> valid 10-minute layover, depTime stays 00:05
  const rolloverHtml = app.buildDepartureRowsHtml([
    {
      arrivalTime: '23:55',
      departureTime: '00:05',
      minutesAway: 15,
      isRegulating: true,
      destination: 'Rodalies'
    }
  ]);
  assert.ok(rolloverHtml.includes('<span class="dep-clock">00:05</span>'), 'midnight rollover keeps 00:05 departure');
  assert.ok(rolloverHtml.includes('dep.regMins[n=10]'), 'midnight rollover computes 10-min layover');

  // Non-rollover inversion (dSec < aSec): arrives 10:15, departs 10:10 -> depTime clamped to 10:15
  const clampedHtml = app.buildDepartureRowsHtml([
    {
      arrivalTime: '10:15',
      departureTime: '10:10',
      minutesAway: 8,
      isRegulating: true,
      destination: 'Rodalies'
    }
  ]);
  assert.ok(clampedHtml.includes('<span class="dep-clock">10:15</span>'), 'dSec < aSec clamps depTime to arrTime');
  assert.ok(!clampedHtml.includes('dep.regMins'), 'clamped invalid layover emits no layover minutes');

  // Valid pillClass values are preserved; empty/invalid fall back to scheduled
  const validPillHtml = app.buildDepartureRowsHtml([
    { departureTime: '11:00', minutesAway: 2, delayMins: 4, delayStatus: 'delayed', isRealTime: true, destination: 'X' }
  ]);
  assert.ok(validPillHtml.includes('class="dep-delay-pill delayed"'), 'valid pillClass preserved');

  const invalidPillHtml = app.buildDepartureRowsHtml([
    { departureTime: '11:00', minutesAway: 2, delayMins: 0, delayStatus: 'bad class!', isRealTime: true, destination: 'X' }
  ]);
  assert.ok(invalidPillHtml.includes('class="dep-delay-pill scheduled"'), 'invalid pillClass falls back to scheduled');

  // Scheduled-only departure carrying backend delayMins: 0 must NEVER claim "dep.onTime"
  const schedZeroDelayHtml = app.buildDepartureRowsHtml([
    {
      departureTime: '18:19',
      scheduledTime: '18:19',
      minutesAway: 8,
      delayMins: 0,
      delayStatus: 'scheduled',
      delayBadgeText: 'Horari teòric',
      isToday: true,
      isRealTime: false,
      isEstimated: false,
      destination: 'Hospital - Rodalies'
    }
  ]);
  assert.ok(schedZeroDelayHtml.includes('class="dep-delay-pill scheduled"'), 'scheduled-only row uses scheduled pill class');
  assert.ok(schedZeroDelayHtml.includes('dep.scheduled'), 'scheduled-only row with delayMins: 0 renders dep.scheduled');
  assert.ok(!schedZeroDelayHtml.includes('dep.onTime'), 'scheduled-only row with delayMins: 0 must never render dep.onTime');
  ok('midnight rollover layover, dSec < aSec clamping, pillClass fallback, and scheduled delayMins: 0 guard work as expected');
}

// 5. Cancelled departures: danger pill styling, cancelled subtext, omitted scheduled tags, and precedence
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const app = makeApp({ activeDirection: 'both' });
  const boardContainer = getOrCreate('departures-list-container');
  const modalContainer = getOrCreate('modal-departures-list');
  getOrCreate('dep-count-badge');
  getOrCreate('modal-departures-count-badge');

  const cancelledRailDep = [
    {
      lineId: 'R1',
      departureTime: '12:40',
      scheduledTime: '12:40',
      minutesAway: 38,
      isCancelled: true,
      isRealTime: false,
      isTheoretical: false,
      delayStatus: 'cancelled',
      delayBadgeText: 'Cancel·lat',
      destination: 'Mataró'
    }
  ];

  app.renderDeparturesInto('departures-list-container', 'dep-count-badge', cancelledRailDep);
  app.renderModalDepartures(
    { departures: cancelledRailDep, stop: { lat: 41.533, lon: 2.445, name: 'Mataró' } },
    'S100',
    0,
    [{ seq: 1, name: 'Mataró' }]
  );

  for (const [surface, html] of [
    ['renderDeparturesInto', boardContainer.innerHTML],
    ['renderModalDepartures', modalContainer.innerHTML]
  ]) {
    assert.ok(html.includes('class="dep-delay-pill cancelled"'), `${surface} renders cancelled pill class`);
    assert.ok(!html.includes('class="dep-delay-pill scheduled"'), `${surface} omits scheduled pill class for cancelled row`);
    assert.ok(html.includes('dep.cancelled'), `${surface} renders dep.cancelled pill label`);
    assert.ok(html.includes('dep.cancelledSub'), `${surface} renders dep.cancelledSub subtext`);
    assert.ok(html.includes('title="dep.cancelledSubTitle"'), `${surface} renders dep.cancelledSubTitle tooltip`);
    assert.ok(!html.includes('dep.scheduled'), `${surface} omits dep.scheduled tag for cancelled row`);
    assert.ok(!html.includes('dep.schedSub'), `${surface} omits dep.schedSub subtext for cancelled row`);
  }

  // Precedence when isCancelled combines with isRealTime: false, delayStatus: 'scheduled',
  // isToday: false (isTomorrow), isFirstOfDay: true, or isRegulating: true
  const precedenceFixtures = [
    {
      name: 'scheduled delayStatus',
      dep: {
        departureTime: '13:00',
        minutesAway: 10,
        isCancelled: true,
        isRealTime: false,
        delayStatus: 'scheduled',
        destination: 'Barcelona'
      }
    },
    {
      name: 'isTomorrow + isFirstOfDay',
      dep: {
        departureTime: '06:00',
        isCancelled: true,
        isRealTime: false,
        isToday: false,
        isFirstOfDay: true,
        destination: 'Barcelona'
      }
    },
    {
      name: 'isToday + isFirstOfDay',
      dep: {
        departureTime: '06:15',
        isCancelled: true,
        isRealTime: false,
        isToday: true,
        isFirstOfDay: true,
        destination: 'Barcelona'
      }
    },
    {
      name: 'isRegulating',
      dep: {
        departureTime: '13:15',
        minutesAway: 20,
        isCancelled: true,
        isRealTime: false,
        isRegulating: true,
        destination: 'Barcelona'
      }
    }
  ];

  for (const { name, dep } of precedenceFixtures) {
    const html = app.buildDepartureRowsHtml([dep]);
    assert.ok(html.includes('class="dep-delay-pill cancelled"'), `cancelled precedence (${name}): pillClass is cancelled`);
    assert.ok(html.includes('dep.cancelledSub'), `cancelled precedence (${name}): subtext is dep.cancelledSub`);
    assert.ok(html.includes('title="dep.cancelledSubTitle"'), `cancelled precedence (${name}): subtextTitle is dep.cancelledSubTitle`);
    assert.ok(!html.includes('dep.scheduled'), `cancelled precedence (${name}): omits dep.scheduled`);
    assert.ok(!html.includes('dep.schedSub'), `cancelled precedence (${name}): omits dep.schedSub`);
    assert.ok(!html.includes('stop.firstService'), `cancelled precedence (${name}): omits stop.firstService`);
    assert.ok(!html.includes('dep.regAtTerminal'), `cancelled precedence (${name}): omits regulating subtext`);
  }

  ok('cancelled departures render with danger pill class, cancelled subtext, and take precedence over scheduled/tomorrow/first/regulating flags');
}

console.log('🎉 ALL DEPARTURE RENDERER ASSERTIONS PASSED!');
