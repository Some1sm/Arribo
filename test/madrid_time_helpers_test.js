/**
 * test/madrid_time_helpers_test.js
 *
 * Regression suite verifying Europe/Madrid time helpers in TransitUtils
 * (public/js/utils.js) and their integration across public/js/app.js and
 * public/js/plan.js under TZ=America/New_York, TZ=Asia/Tokyo, and
 * TZ=Europe/Madrid.
 */
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { spawnSync } = require('node:child_process');

const ROOT = path.join(__dirname, '..');
const read = rel => fs.readFileSync(path.join(ROOT, rel), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

function createBaseSandbox(fixedNowMs) {
  const RealDate = Date;
  let currentNowMs = fixedNowMs;

  function MockDate(...args) {
    if (!(this instanceof MockDate)) {
      return new RealDate(currentNowMs).toString();
    }
    if (args.length === 0) {
      return new RealDate(currentNowMs);
    }
    return new RealDate(...args);
  }
  MockDate.prototype = RealDate.prototype;
  MockDate.now = () => currentNowMs;
  MockDate.parse = RealDate.parse;
  MockDate.UTC = RealDate.UTC;

  const elements = new Map();
  function makeEl(id) {
    const attrs = new Map();
    const classes = new Set();
    return {
      id,
      value: '',
      href: '',
      title: '',
      textContent: '',
      innerHTML: '',
      style: {},
      dataset: {},
      className: '',
      classList: {
        add(...cs) { cs.forEach(c => classes.add(c)); },
        remove(...cs) { cs.forEach(c => classes.delete(c)); },
        toggle(c, force) {
          if (force === undefined) {
            if (classes.has(c)) classes.delete(c);
            else classes.add(c);
          } else if (force) classes.add(c);
          else classes.delete(c);
        },
        contains(c) { return classes.has(c); }
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      addEventListener() {},
      querySelector() { return null; },
      querySelectorAll() { return []; }
    };
  }

  const documentObj = {
    readyState: 'complete',
    documentElement: { lang: 'ca', setAttribute() {}, getAttribute() { return null; } },
    body: { appendChild() {}, classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } } },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    createElement(tag) { return makeEl(tag); },
    addEventListener() {}
  };

  const sandbox = {
    console,
    Math,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Map,
    Set,
    RegExp,
    JSON,
    Error,
    Promise,
    Intl,
    parseInt,
    parseFloat,
    isNaN,
    encodeURIComponent,
    decodeURIComponent,
    setTimeout,
    clearTimeout,
    Date: fixedNowMs !== undefined ? MockDate : RealDate,
    document: documentObj,
    navigator: { onLine: true, language: 'ca' },
    localStorage: { getItem() { return null; }, setItem() {} },
    location: { search: '', pathname: '/', origin: 'https://arribo.cat' },
    ArriboI18n: { t: (k, v) => (v ? `${k}:${JSON.stringify(v)}` : k), getLang: () => 'ca' }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  sandbox.self = sandbox;
  vm.createContext(sandbox);

  vm.runInContext(read('public/js/utils.js'), sandbox, { filename: 'public/js/utils.js' });

  return {
    sandbox,
    elements,
    setNow(ms) { currentNowMs = ms; }
  };
}

function loadAppClass(sandbox) {
  const src = read('public/js/app.js').replace(/window\.addEventListener\('DOMContentLoaded'[\s\S]*?\}\);\s*$/, '');
  vm.runInContext(`${src}\nwindow.TransitApp = TransitApp;`, sandbox, { filename: 'public/js/app.js' });
  return sandbox.TransitApp;
}

function loadPlanClass(sandbox) {
  const src = read('public/js/plan.js').replace(/document\.addEventListener\('DOMContentLoaded'[\s\S]*?\}\);\s*$/, '');
  vm.runInContext(`${src}\nwindow.PlannerPageApp = PlannerPageApp;`, sandbox, { filename: 'public/js/plan.js' });
  return sandbox.PlannerPageApp;
}

function runWorkerAssertions() {
  const tz = process.env.TZ || Intl.DateTimeFormat().resolvedOptions().timeZone;
  console.log(`  [TZ=${tz}] running Europe/Madrid helper assertions...`);

  const { sandbox, elements, setNow } = createBaseSandbox(Date.parse('2026-06-15T12:00:00Z'));
  const TU = sandbox.TransitUtils;
  const TransitApp = loadAppClass(sandbox);
  const PlannerPageApp = loadPlanClass(sandbox);

  // 1. formatMadridHHMM across CET, CEST, midnight, and invalid values
  assert.equal(TU.formatMadridHHMM('2026-01-15T10:05:00Z'), '11:05', 'CET +01:00');
  assert.equal(TU.formatMadridHHMM('2026-07-15T10:05:00Z'), '12:05', 'CEST +02:00');
  assert.equal(TU.formatMadridHHMM('2026-01-15T23:00:00Z'), '00:00', 'CET midnight is 00:00 not 24:00');
  assert.equal(TU.formatMadridHHMM('2026-07-15T22:00:00Z'), '00:00', 'CEST midnight is 00:00 not 24:00');
  assert.equal(TU.formatMadridHHMM('2026-01-15T23:15:00Z'), '00:15', 'CET 00:15');
  assert.equal(TU.formatMadridHHMM(Date.parse('2026-07-15T22:15:00Z')), '00:15', 'CEST epoch ms 00:15');
  assert.equal(TU.formatMadridHHMM(null), null);
  assert.equal(TU.formatMadridHHMM(''), null);
  assert.equal(TU.formatMadridHHMM('not-a-date'), null);

  // 2. app.js departure renderers: on-time expectedIso === aimedIso produces identical HH:MM and isDiff === false
  const app = Object.create(TransitApp.prototype);
  app.esc = v => TU.esc(v);
  app.formatTimeHHMM = v => TU.formatTimeHHMM(v);
  app.resolveBusForDeparture = () => null;
  app.activeLineData = { stops: [], targetStop: null };
  app.isMapWidthExpanded = () => false;

  const onTimeDep = {
    expectedIso: '2026-07-15T10:30:00Z', // 12:30 Europe/Madrid
    aimedIso: '2026-07-15T10:30:00Z',    // 12:30 Europe/Madrid
    scheduledTime: '12:30',
    departureTime: '12:30',
    minutesAway: 5,
    isRealTime: true,
    isEstimated: false,
    isToday: true,
    delayMins: 0,
    delayStatus: 'on_time'
  };

  // 2a. renderEtaDisplay on-time (no false delay diff)
  const etaBig = elements.get('eta-big') || sandbox.document.getElementById('eta-big');
  const etaClock = elements.get('eta-clock') || sandbox.document.getElementById('eta-clock');
  const etaPill = elements.get('eta-pill') || sandbox.document.getElementById('eta-pill');
  const etaStatus = elements.get('eta-status') || sandbox.document.getElementById('eta-status');
  app.renderEtaDisplay(onTimeDep, etaBig, etaClock, etaPill, etaStatus);
  assert.ok(etaClock.textContent.includes('12:30'), `ETA banner formats Madrid 12:30 (got: ${etaClock.textContent})`);
  assert.equal(etaClock.innerHTML, '', 'ETA banner must not render .eta-sched-tag diff for on-time trip');

  // 2b. renderEtaDisplay genuinely delayed (renders diff with Madrid times)
  const delayedDep = {
    ...onTimeDep,
    expectedIso: '2026-07-15T10:37:00Z', // 12:37 Europe/Madrid
    delayMins: 7,
    delayStatus: 'delayed'
  };
  app.renderEtaDisplay(delayedDep, etaBig, etaClock, etaPill, etaStatus);
  assert.ok(etaClock.innerHTML.includes('12:37') && etaClock.innerHTML.includes('12:30') && etaClock.innerHTML.includes('eta-sched-tag'),
    `ETA banner shows real delay diff 12:37 vs 12:30 (got: ${etaClock.innerHTML})`);

  // 2c. renderDeparturesInto on-time (no false diff)
  app.renderDeparturesInto('dep-list', 'dep-badge', [onTimeDep]);
  const depHtml = sandbox.document.getElementById('dep-list').innerHTML;
  assert.ok(depHtml.includes('12:30'), 'renderDeparturesInto shows 12:30 Madrid time');
  assert.ok(!depHtml.includes('text-decoration:line-through') && !depHtml.includes('eta-sched-tag') && !depHtml.includes('stop.official'),
    'renderDeparturesInto must not show false diff markup for on-time trip');

  // 2d. renderModalDepartures on-time (no false diff)
  app.renderModalDepartures({ departures: [onTimeDep], stop: { lat: 41.54, lon: 2.44 } }, 'S1', 0, []);
  const modalHtml = sandbox.document.getElementById('modal-departures-list').innerHTML;
  assert.ok(modalHtml.includes('12:30'), 'renderModalDepartures shows 12:30 Madrid time');
  assert.ok(!modalHtml.includes('text-decoration:line-through') && !modalHtml.includes('stop.official'),
    'renderModalDepartures must not show false diff markup for on-time trip');

  // 3. getMadridDateTimeParts & plan.js planner defaults across midnight and DST
  const winterParts = TU.getMadridDateTimeParts(Date.parse('2026-01-15T23:30:00Z'));
  assert.deepEqual({ ...winterParts }, {
    year: 2026,
    month: 1,
    day: 16,
    hour: 0,
    minute: 30,
    second: 0,
    dateStr: '2026-01-16',
    timeStr: '00:30',
    minutesOfDay: 30
  }, 'Winter 23:30 UTC -> next day 00:30 CET');

  const summerParts = TU.getMadridDateTimeParts(Date.parse('2026-07-15T23:30:00Z'));
  assert.deepEqual({ ...summerParts }, {
    year: 2026,
    month: 7,
    day: 16,
    hour: 1,
    minute: 30,
    second: 0,
    dateStr: '2026-07-16',
    timeStr: '01:30',
    minutesOfDay: 90
  }, 'Summer 23:30 UTC -> next day 01:30 CEST');

  // DST spring-forward (2026-03-29: 01:59 CET -> 03:00 CEST)
  const beforeSpring = TU.getMadridDateTimeParts(Date.parse('2026-03-29T00:59:00Z'));
  const afterSpring = TU.getMadridDateTimeParts(Date.parse('2026-03-29T01:00:00Z'));
  assert.equal(beforeSpring.timeStr, '01:59', 'DST spring-forward 00:59 UTC = 01:59 CET');
  assert.equal(afterSpring.timeStr, '03:00', 'DST spring-forward 01:00 UTC = 03:00 CEST');

  // DST fall-back (2026-10-25: 02:30 CEST -> 02:30 CET -> 03:30 CET)
  assert.equal(TU.getMadridDateTimeParts(Date.parse('2026-10-25T00:30:00Z')).timeStr, '02:30', 'DST fall-back 00:30 UTC = 02:30 CEST');
  assert.equal(TU.getMadridDateTimeParts(Date.parse('2026-10-25T01:30:00Z')).timeStr, '02:30', 'DST fall-back 01:30 UTC = 02:30 CET');
  assert.equal(TU.getMadridDateTimeParts(Date.parse('2026-10-25T02:30:00Z')).timeStr, '03:30', 'DST fall-back 02:30 UTC = 03:30 CET');

  // PlannerPageApp.bindEvents() initializes #plan-date-val and #plan-time-val in Europe/Madrid
  for (const [iso, expectedDate, expectedTime] of [
    ['2026-01-15T23:30:00Z', '2026-01-16', '00:30'],
    ['2026-07-15T23:30:00Z', '2026-07-16', '01:30']
  ]) {
    setNow(Date.parse(iso));
    const timeEl = sandbox.document.getElementById('plan-time-val');
    const dateEl = sandbox.document.getElementById('plan-date-val');
    timeEl.value = '';
    dateEl.value = '';
    const planner = Object.create(PlannerPageApp.prototype);
    planner.setupAutocomplete = () => {};
    planner.bindEvents();
    assert.equal(dateEl.value, expectedDate, `planner #plan-date-val at ${iso}`);
    assert.equal(timeEl.value, expectedTime, `planner #plan-time-val at ${iso}`);
  }

  // 4. compareMadridWallClock & isDisruptionActive (Catalan/Spanish ranges, standalone dates, clock times, CET/CEST, NYE rollover)
  assert.equal(TU.compareMadridWallClock({ year: 2026, month: 9, day: 5, hour: 22, minute: 30, second: 0 }, Date.parse('2026-09-05T20:29:59Z')), 1);
  assert.equal(TU.compareMadridWallClock({ year: 2026, month: 9, day: 5, hour: 22, minute: 30, second: 0 }, Date.parse('2026-09-05T20:30:00Z')), 0);
  assert.equal(TU.compareMadridWallClock({ year: 2026, month: 9, day: 5, hour: 22, minute: 30, second: 0 }, Date.parse('2026-09-05T20:30:01Z')), -1);

  // 4a. Catalan date range in CEST (02/09/2026 23:59:59 CEST = 2026-09-02T21:59:59Z)
  const catRange = { title: 'Afectació L1', description: 'Desviament del 01/09 al 02/09 per obres.' };
  assert.equal(app.isDisruptionActive(catRange, Date.parse('2026-09-02T21:59:58Z')), true, 'Catalan range active 1s before Madrid midnight');
  assert.equal(app.isDisruptionActive(catRange, Date.parse('2026-09-02T22:00:00Z')), false, 'Catalan range expired at Madrid midnight');

  // 4b. Spanish date range in CET (15/01/2026 23:59:59 CET = 2026-01-15T22:59:59Z)
  const esRange = { title: 'Corte L2', description: 'Desvío del 14/01 hasta el 15/01 por obras.' };
  assert.equal(app.isDisruptionActive(esRange, Date.parse('2026-01-15T22:59:58Z')), true, 'Spanish CET range active 1s before Madrid midnight');
  assert.equal(app.isDisruptionActive(esRange, Date.parse('2026-01-15T23:00:00Z')), false, 'Spanish CET range expired at Madrid midnight');

  // 4c. Standalone date + 'a 22.30 hores' in CEST (22:30 CEST = 20:30 UTC)
  const withClockCest = { title: 'Tall 05/09/2026', description: 'Afectació fins a 22.30 hores.' };
  assert.equal(app.isDisruptionActive(withClockCest, Date.parse('2026-09-05T20:29:59Z')), true, 'CEST 22:30 notice active at 22:29:59 Madrid');
  assert.equal(app.isDisruptionActive(withClockCest, Date.parse('2026-09-05T20:30:01Z')), false, 'CEST 22:30 notice expired at 22:30:01 Madrid');

  // 4d. Standalone date + 'a 22.30 hores' in CET (22:30 CET = 21:30 UTC)
  const withClockCet = { title: 'Tall 15/01/2026', description: 'Servei alterat a 22.30 hores.' };
  assert.equal(app.isDisruptionActive(withClockCet, Date.parse('2026-01-15T21:29:59Z')), true, 'CET 22:30 notice active at 22:29:59 Madrid');
  assert.equal(app.isDisruptionActive(withClockCet, Date.parse('2026-01-15T21:30:01Z')), false, 'CET 22:30 notice expired at 22:30:01 Madrid');

  // 4e. New Year's Eve rollover: 2026-12-31T23:30:00Z is already 2027-01-01 00:30 CET in Madrid
  const nyeRange = { title: 'Cap d\'Any', description: 'Servei especial del 01/01 al 02/01.' };
  assert.equal(app.isDisruptionActive(nyeRange, Date.parse('2026-12-31T23:30:00Z')), true, 'NYE rollover resolves currentYear in Europe/Madrid (2027)');

  // 4f. DST transition day expiry (29/03/2026 23:59:59 CEST = 2026-03-29T21:59:59Z)
  const dstNotice = { title: 'Tall 29/03/2026', description: 'Obres el 29/03/2026.' };
  assert.equal(app.isDisruptionActive(dstNotice, Date.parse('2026-03-29T21:59:58Z')), true, 'DST spring-forward day active before Madrid midnight');
  assert.equal(app.isDisruptionActive(dstNotice, Date.parse('2026-03-29T22:00:00Z')), false, 'DST spring-forward day expired at Madrid midnight');

  // 5. findNextScheduleIndex & renderLineSchedule across midnight and daytime-only schedules
  const lateNightTimes = ['05:30', '06:00', '23:30', '00:10', '00:30'];
  // CET (winter, UTC+1)
  assert.equal(TU.findNextScheduleIndex(lateNightTimes, Date.parse('2026-01-15T22:50:00Z')), 3, '23:50 CET highlights 00:10');
  assert.equal(TU.findNextScheduleIndex(lateNightTimes, Date.parse('2026-01-15T23:05:00Z')), 3, '00:05 CET highlights 00:10');
  assert.equal(TU.findNextScheduleIndex(lateNightTimes, Date.parse('2026-01-15T23:40:00Z')), 0, '00:40 CET falls back to first morning trip 05:30');
  // CEST (summer, UTC+2)
  assert.equal(TU.findNextScheduleIndex(lateNightTimes, Date.parse('2026-07-15T21:50:00Z')), 3, '23:50 CEST highlights 00:10');
  assert.equal(TU.findNextScheduleIndex(lateNightTimes, Date.parse('2026-07-15T22:05:00Z')), 3, '00:05 CEST highlights 00:10');
  assert.equal(TU.findNextScheduleIndex(lateNightTimes, Date.parse('2026-07-15T22:40:00Z')), 0, '00:40 CEST falls back to first morning trip 05:30');

  // Daytime-only schedule
  const daytimeTimes = ['05:30', '06:00', '22:30'];
  assert.equal(TU.findNextScheduleIndex(daytimeTimes, Date.parse('2026-01-15T23:05:00Z')), 0, '00:05 CET daytime-only highlights 05:30');
  assert.equal(TU.findNextScheduleIndex(daytimeTimes, Date.parse('2026-01-15T11:00:00Z')), 2, '12:00 CET daytime-only highlights 22:30');
  assert.equal(TU.findNextScheduleIndex(daytimeTimes, Date.parse('2026-01-15T22:00:00Z')), -1, '23:00 CET daytime-only returns -1');

  // renderLineSchedule integration at 00:05 CET
  setNow(Date.parse('2026-01-15T23:05:00Z'));
  const schedBody = sandbox.document.getElementById('line-schedule-body');
  app.getActiveScheduleContainer = () => schedBody;
  app.localizeDirName = s => String(s || '');
  app._scheduleData = {
    todayDayType: 'weekday',
    directions: [{
      direction: 0,
      name: 'Anada',
      stops: [{ id: '1', name: 'Centre' }],
      days: {
        weekday: { times: lateNightTimes, count: 5, first: '05:30', last: '00:30', avgHeadwayMin: 30 },
        saturday: { times: lateNightTimes, count: 5, first: '05:30', last: '00:30', avgHeadwayMin: 30 }
      }
    }]
  };
  app._scheduleDir = 0;
  app._scheduleDayType = 'weekday';
  app.renderLineSchedule();
  assert.ok(/class="sched-time-chip is-next"[^>]*>00:10<\/span>/.test(schedBody.innerHTML),
    `renderLineSchedule highlights 00:10 at 00:05 Madrid time (got: ${schedBody.innerHTML})`);

  app._scheduleDayType = 'saturday';
  app.renderLineSchedule();
  assert.ok(!schedBody.innerHTML.includes('is-next'), 'renderLineSchedule does not highlight when dayKey !== todayDayType');

  ok(`all runtime assertions passed under TZ=${tz}`);
}

function runStructuralAssertions() {
  const swJs = read('public/sw.js');
  const versionMatch = /const VERSION = '([^']+)';/.exec(swJs);
  const cacheMatch = /const CACHE_NAME = 'arribo-mataro-cache-v(\d+)';/.exec(swJs);
  assert.ok(versionMatch, 'public/sw.js defines VERSION');
  assert.ok(cacheMatch, 'public/sw.js defines CACHE_NAME');
  const version = versionMatch[1];
  const cacheNum = cacheMatch[1];
  assert.equal(version.split('.').pop(), cacheNum, `CACHE_NAME v${cacheNum} matches VERSION ${version}`);
  assert.ok(swJs.includes("'utils'"), 'public/sw.js precaches utils.js');

  const htmlFiles = ['public/index.html', 'public/plan.html', 'public/dades.html', 'public/fonts.html'];
  for (const rel of htmlFiles) {
    const html = read(rel);
    const vMatches = [...html.matchAll(/\?v=([0-9.]+)/g)].map(m => m[1]);
    assert.ok(vMatches.length > 0, `${rel} has versioned shell assets`);
    for (const v of vMatches) {
      assert.equal(v, version, `${rel} asset version ${v} matches sw.js VERSION ${version}`);
    }
    const appScripts = [...html.matchAll(/<script[^>]+src="(\/js\/[^"]+)"/g)].map(m => m[1]);
    assert.ok(appScripts.length > 0 && appScripts[0].startsWith('/js/utils.js?v='), `${rel} loads /js/utils.js first among app scripts`);
  }

  // Verify public/js/plan.js preserves existing Europe/Madrid fmtClock
  const planJs = read('public/js/plan.js');
  assert.ok(/fmtClock\(isoOrMs\)\s*\{[\s\S]*?timeZone:\s*'Europe\/Madrid'/.test(planJs),
    'plan.js preserves existing Europe/Madrid fmtClock helper');

  ok(`shell asset versions (${version} / v${cacheNum}) and utils.js load order aligned across all 4 HTML pages and sw.js`);
}

if (process.argv.includes('--worker')) {
  runWorkerAssertions();
} else {
  console.log('🧪 Testing centralized Europe/Madrid time helpers across timezones...');
  runStructuralAssertions();
  for (const tz of ['America/New_York', 'Asia/Tokyo', 'Europe/Madrid']) {
    const res = spawnSync(process.execPath, [__filename, '--worker'], {
      cwd: ROOT,
      env: { ...process.env, TZ: tz },
      encoding: 'utf8'
    });
    if (res.stdout) process.stdout.write(res.stdout);
    if (res.stderr) process.stderr.write(res.stderr);
    assert.equal(res.status, 0, `worker failed under TZ=${tz} (exit ${res.status})`);
  }
  console.log('🎉 ALL EUROPE/MADRID TIME HELPER TESTS PASSED!');
}
