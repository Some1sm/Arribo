'use strict';

/**
 * test/import_gencat_moventis_test.js
 *
 * Offline unit tests for scripts/import_gencat_moventis.js:
 * parseArgs, feedYears, cutLines, buildLines, buildServices, and buildCrosswalk.
 */

const assert = require('node:assert/strict');
const path = require('node:path');
const {
  zipEntries,
  parseArgs,
  cutLines,
  feedYears,
  buildLines,
  buildServices,
  buildCrosswalk,
} = require('../scripts/import_gencat_moventis');
const { buildZipFromFiles } = require('./helpers/importerFixtures.cjs');

// All 24 Empresa Casas (Moventis) Maresme lines expected by cutLines/buildLines.
const ALL_24_LINES = [
  ['0498', 'C10'],
  ['0501', 'C20'],
  ['0495', 'C30'],
  ['0496', 'e11.1'],
  ['0497', 'e11.2'],
  ['0502', '865'],
  ['0109', 'N80'],
  ['0832', 'C12'],
  ['0273', '845'],
  ['0642', 'C22'],
  ['1498', 'C16'],
  ['0575', 'C14'],
  ['0704', 'C21'],
  ['1497', 'C13'],
  ['1711', '848'],
  ['1803', 'C18'],
  ['1887', '862'],
  ['2214', '847'],
  ['0831', '803 804 805'],
  ['0147', 'N81'],
  ['1525', '808'],
  ['1683', '806'],
  ['1868', '849'],
  ['1875', '807 C9'],
];

// ---------------------------------------------------------------------------
// 1. parseArgs
// ---------------------------------------------------------------------------
{
  const defaults = parseArgs([]);
  assert.equal(defaults.tolerance, 5);
  assert.ok(defaults.out.endsWith(path.join('src', 'data', 'gencat_casas.json')));

  const parsed = parseArgs([
    '--zip', 'feed.zip',
    '--last-modified', 'Mon, 01 Jun 2026 10:00:00 GMT',
    '--out', 'tmp/out.json',
    '--tolerance', '12',
    '--moventis-cache', 'tmp/cache',
    '--skip-moventis',
  ]);
  assert.equal(parsed.zip, 'feed.zip');
  assert.equal(parsed.lastModified, 'Mon, 01 Jun 2026 10:00:00 GMT');
  assert.equal(parsed.out, path.resolve('tmp/out.json'));
  assert.equal(parsed.tolerance, 12);
  assert.equal(parsed.cache, path.resolve('tmp/cache'));
  assert.equal(parsed.skipMoventis, true);

  assert.throws(() => parseArgs(['--bogus']), /unknown option --bogus/);
}

// ---------------------------------------------------------------------------
// 2. feedYears
// ---------------------------------------------------------------------------
{
  assert.deepEqual(feedYears('20251201', '20270115'), [2025, 2026, 2027]);
  assert.deepEqual(feedYears('20260101', '20261231'), [2026]);
  assert.deepEqual(feedYears('20260601', '20250101'), [2026], 'falls back to start year when end < start');
  assert.deepEqual(feedYears('', '20261231'), []);
  assert.deepEqual(feedYears('19990101', '20261231'), []);
}

// ---------------------------------------------------------------------------
// Synthetic 24-route Generalitat GTFS ZIP builder
// ---------------------------------------------------------------------------
function makeSyntheticGencatFiles(overrides = {}) {
  const routesRows = ['route_id,agency_id,route_short_name,route_long_name'];
  const tripsRows = ['route_id,service_id,trip_id,direction_id,shape_id'];
  const stopTimesRows = ['trip_id,arrival_time,departure_time,stop_id,stop_sequence'];

  let nextTripId = 1000;
  for (const [routeId, gtfsCode] of ALL_24_LINES) {
    routesRows.push(`${routeId},CASAS,INT_${routeId},(${gtfsCode}) Mataró - Barcelona`);
    if (routeId === '0498') {
      // C-10 gets 3 trips on dir 0 with 2 distinct patterns:
      //  - Pattern A (S1 -> S2 -> S3): 2 trips (1001 at 08:00, 1002 at 07:00) -> ranks first
      //  - Pattern B (S1 -> S4): 1 trip (1003 at 07:30, no shape_id) -> ranks second
      // And 1 trip on dir 1 (1004, service 200 without calendar row)
      tripsRows.push('0498,100,1001,0,SHP_A');
      tripsRows.push('0498,100,1002,0,SHP_A_DUP');
      tripsRows.push('0498,100,1003,0,');
      tripsRows.push('0498,200,1004,1,SHP_A');

      // Trip 1001 (out-of-order stop_sequence, non-zero seconds, arrival fallback)
      stopTimesRows.push('1001,08:15:30,,S3,3');
      stopTimesRows.push('1001,08:00:00,08:00:00,S1,1');
      stopTimesRows.push('1001,08:07:15,08:07:15,S2,2');
      // Trip 1002 (earlier departure than 1001)
      stopTimesRows.push('1002,07:00:00,07:00:00,S1,1');
      stopTimesRows.push('1002,07:07:00,07:07:00,S2,2');
      stopTimesRows.push('1002,07:15:00,07:15:00,S3,3');
      // Trip 1003 (secondary pattern using extra stop S4)
      stopTimesRows.push('1003,07:30:00,07:30:00,S1,1');
      stopTimesRows.push('1003,07:40:00,07:40:00,S4,2');
      // Trip 1004 (dir 1)
      stopTimesRows.push('1004,09:00:00,09:00:00,S3,1');
      stopTimesRows.push('1004,09:15:00,09:15:00,S1,2');
      nextTripId = 1010;
    } else {
      const tid = String(nextTripId++);
      tripsRows.push(`${routeId},100,${tid},,SHP_A`);
      stopTimesRows.push(`${tid},06:00:00,06:00:00,S1,1`);
      stopTimesRows.push(`${tid},06:10:00,06:10:00,S3,2`);
    }
  }
  // Foreign route & trip that must be ignored
  routesRows.push('9999,OTHER,INT_9999,(X9) Ignored');
  tripsRows.push('9999,999,9999,0,SHP_IGNORED');
  stopTimesRows.push('9999,05:00:00,05:00:00,S_IGNORED,1');

  const stopsRows = [
    'stop_id,stop_code,stop_name,stop_lat,stop_lon',
    'S1,1001,Mataró Estació,41.533100,2.444500',
    'S2,1002,Camí Ral (Sant Simó),41.539000,2.451000',
    'S3,1003,Barcelona Ronda Universitat,41.385500,2.163500',
    'S4,1004,Cabrera Centre,41.522000,2.393000',
    'S_IGNORED,9999,Ignored Stop,41.500000,2.400000',
  ];

  const shapesRows = [
    'shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon',
    // SHP_A with an intermediate collinear point dropped by Douglas-Peucker
    'SHP_A,1,41.53310,2.44450',
    'SHP_A,2,41.53311,2.44451',
    'SHP_A,3,41.53900,2.45100',
    // SHP_A_DUP simplifies to the exact same points -> deduplicated to shape index 0
    'SHP_A_DUP,1,41.53310,2.44450',
    'SHP_A_DUP,2,41.53900,2.45100',
  ];

  const notaRows = [
    'route_id,trip_id,nota',
    '0498,1001,Excepte festes locals a Barcelona',
    '0498,1001,Parades a la demanda: Cabrera',
    '0498,1002,Els dijous (dies de mercat) no para al centre',
    '0498,1003,I nits de la Revetlla de Sant Joan',
  ];

  const calendarRows = [
    'service_id,name,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date',
    '100,Feiners,1,1,1,1,1,0,0,20260101,20261231',
    '999,Unused,0,0,0,0,0,1,1,20251215,20261231',
  ];

  const calendarDatesRows = [
    'service_id,date,exception_type',
    '100,20260815,2',
    '100,20260106,2',
    '100,20260624,1',
    '200,20260501,1',
    '999,20260101,1',
  ];

  return {
    'routes.txt': routesRows.join('\n'),
    'trips.txt': tripsRows.join('\n'),
    'stop_times.txt': stopTimesRows.join('\n'),
    'stops.txt': stopsRows.join('\n'),
    'shapes.txt': shapesRows.join('\n'),
    'nota.txt': notaRows.join('\n'),
    'calendar.txt': calendarRows.join('\n'),
    'calendar_dates.txt': calendarDatesRows.join('\n'),
    ...overrides,
  };
}

// ---------------------------------------------------------------------------
// 3. cutLines, buildLines, buildServices happy path
// ---------------------------------------------------------------------------
{
  const zip = zipEntries(buildZipFromFiles(makeSyntheticGencatFiles(), 8));
  const g = cutLines(zip);

  assert.equal(g.routes.size, 24, 'extracts all 24 Moventis Maresme routes');
  assert.equal(g.stops.has('S_IGNORED'), false, 'ignores stops not used by the 24 lines');
  assert.equal(g.feedStart, '20251215', 'tracks earliest start_date across calendar.txt');
  assert.equal(g.feedEnd, '20261231');
  assert.equal(g.nonZeroSeconds, 2, 'counts non-zero seconds in stop_times');
  assert.equal(
    g.notes.get('1001'),
    'Excepte festes locals a Barcelona; Parades a la demanda: Cabrera',
    'concatenates multiple nota.txt rows for the same trip'
  );

  const built = buildLines(g, 5);
  assert.equal(built.lines.length, 24);
  assert.ok(built.shapePointsRaw > built.shapePointsKept, 'simplifies and deduplicates shapes');

  const c10 = built.lines.find((l) => l.code === 'C-10');
  assert.equal(c10.routeId, '0498');
  assert.equal(c10.directions.length, 2);

  const dir0 = c10.directions[0];
  assert.equal(dir0.directionId, 0);
  assert.equal(dir0.headsign, 'Mataró Estació - Barcelona Ronda Universitat');
  // Canonical pattern (2 trips: S1,S2,S3) comes first, extra stop S4 appended after
  assert.deepEqual(dir0.stops.map((s) => s.id), ['S1', 'S2', 'S3', 'S4']);
  assert.deepEqual(dir0.patterns, [
    { trips: 2, stops: [0, 1, 2] },
    { trips: 1, stops: [0, 3] },
  ]);
  assert.equal(dir0.shapes.length, 1, 'deduplicates identical simplified shapes');

  // Trips sorted by first departure: 1002 (07:00), 1003 (07:30), 1001 (08:00)
  assert.deepEqual(dir0.trips.map((t) => t.id), [1002, 1003, 1001]);
  const t1002 = dir0.trips[0];
  const t1003 = dir0.trips[1];
  const t1001 = dir0.trips[2];
  assert.equal(t1002.shape, 0);
  assert.deepEqual(t1002.marketWeekdays, [3]);
  assert.ok(t1002.noteTags.includes('market_day'));

  assert.equal(t1003.shape, null, 'trip without shape_id gets shape: null');
  assert.deepEqual(t1003.noteAdded, ['20250623', '20260623'], 'propagates multi-year festive night dates');

  assert.deepEqual(t1001.times, ['08:00:00', '08:07:15', '08:15:30']);
  assert.equal(t1001.requestStop, true);
  assert.ok(t1001.noteRemoved.includes('20260924'));
  assert.deepEqual(t1001.noteTags, ['except_local_holidays', 'on_demand']);

  // buildServices
  const services = buildServices(g, built.usedServices);
  assert.deepEqual(Object.keys(services), ['100', '200'], 'only includes used services in numeric order');
  assert.deepEqual(services['100'], {
    name: 'Feiners',
    days: [1, 1, 1, 1, 1, 0, 0],
    start: '20260101',
    end: '20261231',
    added: ['20260624'],
    removed: ['20260106', '20260815'],
  });
  assert.deepEqual(services['200'], {
    name: '',
    days: [0, 0, 0, 0, 0, 0, 0],
    start: '',
    end: '',
    added: ['20260501'],
    removed: [],
  });

  // 4. buildCrosswalk: stop_code, proximity+name, and unmatched paths
  const movStops = [
    // Exact stop_code match within 300 m, appearing on two lines
    { line: 'C10', id: '501', code: '1001', name: 'Mataró Estació', lat: 41.53315, lon: 2.44455 },
    { line: 'C20', id: '501', code: '1001', name: 'Mataró Estació', lat: 41.53315, lon: 2.44455 },
    // Different stop_code, within 60 m with similar name -> proximity+name
    { line: 'C10', id: '502', code: '9998', name: 'Cami Ral - Sant Simo', lat: 41.53905, lon: 2.45105 },
    // Same stop_code 1003, but > 300 m away and no nearby GTFS stop -> unmatched (nearest: null)
    { line: 'C10', id: '503', code: '1003', name: 'Lluny', lat: 41.60000, lon: 2.50000 },
    // Within 60 m of S4, but dissimilar name (sim < 0.3) -> unmatched with nearest populated
    { line: 'C10', id: '504', code: '8888', name: 'Poligon Industrial Nord', lat: 41.52205, lon: 2.39305 },
  ];

  const cw = buildCrosswalk(movStops, g);
  assert.deepEqual(cw.stats, { total: 4, stop_code: 1, proximity: 1, unmatched: 2 });
  assert.equal(cw.stops['501'].method, 'stop_code');
  assert.equal(cw.stops['501'].gtfs, 'S1');
  assert.deepEqual(cw.stops['501'].lines, ['C10', 'C20']);

  assert.equal(cw.stops['502'].method, 'proximity+name');
  assert.equal(cw.stops['502'].gtfs, 'S2');
  assert.ok(cw.stops['502'].nameSimilarity >= 0.9);

  assert.equal(cw.stops['503'].method, 'unmatched');
  assert.equal(cw.stops['503'].gtfs, null);
  assert.equal(cw.stops['504'].method, 'unmatched');
  assert.equal(cw.stops['504'].gtfs, null);

  const u503 = cw.unmatched.find((u) => u.id === '503');
  const u504 = cw.unmatched.find((u) => u.id === '504');
  assert.equal(u503.nearest, null);
  assert.equal(u504.nearest.gtfs, 'S4');

  assert.deepEqual(cw.perLine['C-10'], { moventisStops: 4, matched: 2 });
  assert.deepEqual(cw.perLine['C-20'], { moventisStops: 1, matched: 1 });
}

// ---------------------------------------------------------------------------
// 5. Validation errors in cutLines & buildLines
// ---------------------------------------------------------------------------
{
  // Missing required GTFS file
  const missingRoutes = zipEntries(buildZipFromFiles(makeSyntheticGencatFiles({ 'routes.txt': null })));
  assert.throws(() => cutLines(missingRoutes), /routes\.txt missing from the GTFS zip/);

  // Route long_name does not start with expected (code)
  const badNameFiles = makeSyntheticGencatFiles();
  badNameFiles['routes.txt'] = badNameFiles['routes.txt'].replace('(C10) Mataró - Barcelona', '(WRONG) Mataró');
  assert.throws(
    () => cutLines(zipEntries(buildZipFromFiles(badNameFiles))),
    /route 0498: long name "\(WRONG\) Mataró" does not start with \(C10\)/
  );

  // Missing one of the 24 routes
  const missingOneRoute = makeSyntheticGencatFiles();
  missingOneRoute['routes.txt'] = missingOneRoute['routes.txt']
    .split('\n')
    .filter((l) => !l.startsWith('1875,'))
    .join('\n');
  assert.throws(
    () => cutLines(zipEntries(buildZipFromFiles(missingOneRoute))),
    /found 23 of 24 routes/
  );

  // Unknown stop_id referenced by stop_times in buildLines
  const zip = zipEntries(buildZipFromFiles(makeSyntheticGencatFiles()));
  const g = cutLines(zip);
  g.stops.delete('S2');
  assert.throws(() => buildLines(g, 5), /stop_times references unknown stop_id "S2" in route C10/);
}

console.log('  ✓ import_gencat_moventis: parseArgs, feedYears, cutLines, buildLines, buildServices, buildCrosswalk');
