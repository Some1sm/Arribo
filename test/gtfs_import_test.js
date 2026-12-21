'use strict';

/**
 * test/gtfs_import_test.js
 *
 * Offline unit tests for scripts/gtfs_import.js (timeToSec, dateToDayType, and
 * streaming importGtfs): agency filtering, missing/unknown agency errors,
 * calendar and calendar_dates day-type mapping, readline stop_times streaming,
 * stop_sequence sorting, and temporary-directory JSON export.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { importGtfs, timeToSec, dateToDayType } = require('../scripts/gtfs_import');
const { withTempGtfsDir } = require('./helpers/importerFixtures.cjs');

// ---------------------------------------------------------------------------
// 1. timeToSec
// ---------------------------------------------------------------------------
{
  assert.equal(timeToSec('00:00:00'), 0);
  assert.equal(timeToSec('07:30:15'), 7 * 3600 + 30 * 60 + 15);
  assert.equal(timeToSec('08:05'), 8 * 3600 + 5 * 60, 'defaults missing seconds to 0');
  assert.equal(timeToSec('25:10:00'), 25 * 3600 + 10 * 60, 'supports post-midnight GTFS hours');
  assert.equal(timeToSec(''), null);
  assert.equal(timeToSec(null), null);
  assert.equal(timeToSec('invalid'), null);
  assert.equal(timeToSec('ab:cd:ef'), null);
}

// ---------------------------------------------------------------------------
// 2. dateToDayType
// ---------------------------------------------------------------------------
{
  assert.equal(dateToDayType('20260406'), 'weekday', 'Monday -> weekday');
  assert.equal(dateToDayType('20260410'), 'weekday', 'Friday -> weekday');
  assert.equal(dateToDayType('20260411'), 'saturday', 'Saturday -> saturday');
  assert.equal(dateToDayType('20260412'), 'sunday', 'Sunday -> sunday');
}

// ---------------------------------------------------------------------------
// Synthetic GTFS directory fixture builder
// ---------------------------------------------------------------------------
function makeBaseGtfsFiles(overrides = {}) {
  return {
    'agency.txt': [
      'agency_id,agency_name,agency_url,agency_timezone',
      'MAT_1,Mataró Bus,https://example.invalid,Europe/Madrid',
      'OTHER_1,Other Operator,https://example.invalid,Europe/Madrid',
    ].join('\n'),
    'routes.txt': [
      'route_id,agency_id,route_short_name,route_long_name,route_color',
      'MAT_L1,MAT_1,L1,Circular 1,E53935',
      'MAT_L2,MAT_1,L2,Circular 2,',
      'OTH_R1,OTHER_1,R1,Ignored Route,123456',
    ].join('\n'),
    'calendar.txt': [
      'service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date',
      'SVC_WKD,1,1,1,1,1,0,0,20260101,20261231',
      'SVC_SAT,0,0,0,0,0,1,0,20260101,20261231',
      'SVC_SUN,0,0,0,0,0,0,1,20260101,20261231',
    ].join('\n'),
    'calendar_dates.txt': [
      'service_id,date,exception_type',
      // Exception type 1 adds new service_ids mapped via dateToDayType
      'SVC_CD_SAT,20260411,1',
      'SVC_CD_SUN,20260412,1',
      // Exception type 2 is ignored; existing calendar.txt service is not overwritten
      'SVC_CD_REM,20260412,2',
      'SVC_WKD,20260412,1',
    ].join('\n'),
    'stops.txt': [
      'stop_id,stop_name,stop_lat,stop_lon',
      'MAT_S1,Rodalies,41.5331,2.4445',
      'MAT_S2,Plaça Tereses,41.5382,2.4451',
      'MAT_S3,Hospital,41.5510,2.4390',
    ].join('\n'),
    'trips.txt': [
      'route_id,service_id,trip_id,trip_headsign,trip_short_name,direction_id',
      // Later departure listed first to verify sorting by first departure time
      'MAT_L1,SVC_WKD,MAT_T2,Hospital,,0',
      'MAT_L1,SVC_WKD,MAT_T1,,ShortHeadsign,0',
      'MAT_L1,SVC_SAT,MAT_T_SAT,Hospital,,0',
      'MAT_L1,SVC_CD_SUN,CUSTOM_T_SUN,Hospital,,0',
      // Empty direction_id defaults to '0'; unknown service defaults to 'weekday'
      'MAT_L2,SVC_UNKNOWN,MAT_L2_T1,L2 Center,,',
      // Trip with zero stop_times is skipped
      'MAT_L1,SVC_WKD,MAT_T_EMPTY,Empty,,0',
      // Foreign agency trip is ignored
      'OTH_R1,SVC_WKD,OTH_T1,Other,,0',
    ].join('\n'),
    'stop_times.txt': [
      'trip_id,arrival_time,departure_time,stop_id,stop_sequence',
      // Out-of-order stop_sequence rows for MAT_T2; empty departure falls back to arrival
      'MAT_T2,08:15:00,,MAT_S3,3',
      'MAT_T2,08:00:00,08:00:00,MAT_S1,1',
      'MAT_T2,08:07:00,08:08:00,MAT_S2,2',
      // Earlier trip MAT_T1
      'MAT_T1,07:00:00,07:00:00,MAT_S1,1',
      'MAT_T1,07:06:00,07:06:00,MAT_S2,2',
      'MAT_T1,07:14:00,07:14:00,MAT_S3,3',
      // Saturday trip
      'MAT_T_SAT,09:00:00,09:00:00,MAT_S1,1',
      'MAT_T_SAT,09:10:00,09:10:00,MAT_S3,2',
      // Non-MAT_ prefixed trip belonging to MAT_1 (tests fast-path fallback on line 214)
      'CUSTOM_T_SUN,10:00:00,10:00:00,MAT_S1,1',
      'CUSTOM_T_SUN,10:05:00,10:05:00,MAT_S2,2',
      // MAT_L2 with missing stop in stops.txt and non-numeric sequence
      'MAT_L2_T1,06:30:00,06:30:00,MAT_S1,1',
      'MAT_L2_T1,06:40:00,06:40:00,MAT_UNKNOWN,badseq',
      // Foreign trip that must be filtered out
      'OTH_T1,05:00:00,05:00:00,MAT_S1,1',
    ].join('\n'),
    ...overrides,
  };
}

async function run() {
  // 3. Full streaming importGtfs happy path
  await withTempGtfsDir(makeBaseGtfsFiles(), async (gtfsDir) => {
    const outFile = path.join(gtfsDir, 'nested', 'out.json');
    const result = await importGtfs(gtfsDir, 'MAT_1', outFile);

    assert.ok(fs.existsSync(outFile), 'writes output JSON file into nested directory');
    const disk = JSON.parse(fs.readFileSync(outFile, 'utf8'));
    assert.deepEqual(disk, result, 'written JSON matches returned object');

    assert.equal(result._meta.agency, 'MAT_1');
    assert.equal(result._meta.routesCount, 2, 'filters out foreign agency routes');
    assert.equal(result._meta.tripsCount, 6);
    assert.equal(result._meta.stopTimesCount, 12, 'excludes foreign agency stop_times');

    assert.deepEqual(Object.keys(result.routes).sort(), ['MAT_L1', 'MAT_L2']);
    assert.equal(result.routes.MAT_L1.color, '#E53935');
    assert.equal(result.routes.MAT_L2.color, '#009485', 'defaults missing route_color to #009485');

    const l1Dir0 = result.routes.MAT_L1.directions['0'];
    assert.equal(l1Dir0.headsign, 'Hospital');
    assert.deepEqual(
      l1Dir0.stops.map((s) => ({ id: s.id, cleanId: s.cleanId, name: s.name })),
      [
        { id: 'MAT_S1', cleanId: 'S1', name: 'Rodalies' },
        { id: 'MAT_S2', cleanId: 'S2', name: 'Plaça Tereses' },
        { id: 'MAT_S3', cleanId: 'S3', name: 'Hospital' },
      ],
      'sorts stop_sequence ascending and strips MAT_ prefix for cleanId'
    );

    // Weekday trips sorted by first departure time (MAT_T1 07:00 before MAT_T2 08:00)
    assert.deepEqual(l1Dir0.dayTrips.weekday, [
      { tripId: 'MAT_T1', s: [7 * 3600, 7 * 3600 + 360, 7 * 3600 + 840] },
      { tripId: 'MAT_T2', s: [8 * 3600, 8 * 3600 + 480, 8 * 3600 + 900] },
    ]);
    // Saturday trip (skips middle stop MAT_S2 -> null slot)
    assert.deepEqual(l1Dir0.dayTrips.saturday, [
      { tripId: 'MAT_T_SAT', s: [9 * 3600, null, 9 * 3600 + 600] },
    ]);
    // Sunday trip mapped via calendar_dates.txt and non-MAT_ trip_id
    assert.deepEqual(l1Dir0.dayTrips.sunday, [
      { tripId: 'CUSTOM_T_SUN', s: [10 * 3600, 10 * 3600 + 300, null] },
    ]);

    // MAT_L2: default direction '0', unknown service -> weekday, missing stop fallback
    const l2Dir0 = result.routes.MAT_L2.directions['0'];
    assert.equal(l2Dir0.stops[1].id, 'MAT_UNKNOWN');
    assert.equal(l2Dir0.stops[1].name, 'MAT_UNKNOWN');
    assert.equal(l2Dir0.stops[1].lat, null);
    assert.equal(l2Dir0.dayTrips.weekday.length, 1);
  });

  // 4. Error paths: missing agency.txt, unknown agency, missing stop_times.txt
  await withTempGtfsDir(makeBaseGtfsFiles({ 'agency.txt': null }), async (gtfsDir) => {
    await assert.rejects(
      () => importGtfs(gtfsDir, 'MAT_1', path.join(gtfsDir, 'out.json')),
      /agency\.txt not found/
    );
  });

  await withTempGtfsDir(makeBaseGtfsFiles(), async (gtfsDir) => {
    await assert.rejects(
      () => importGtfs(gtfsDir, 'NO_SUCH_AGENCY', path.join(gtfsDir, 'out.json')),
      /Agency NO_SUCH_AGENCY not found in agency\.txt/
    );
  });

  await withTempGtfsDir(makeBaseGtfsFiles({ 'stop_times.txt': null }), async (gtfsDir) => {
    await assert.rejects(
      () => importGtfs(gtfsDir, 'MAT_1', path.join(gtfsDir, 'out.json')),
      /stop_times\.txt not found/
    );
  });

  console.log('  ✓ gtfs_import: timeToSec, dateToDayType, streaming importGtfs, and error paths');
}

run().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
