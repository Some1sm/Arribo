'use strict';
/** The timetables that come with Arribo, and the script that cuts them out of a bigger file. */
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const { bundle, pack } = require('../scripts/bundle_timetable');
const { zipEntries, readCsv } = require('../scripts/lib/gtfsZipCsv');

const source = pack([
  ['agency.txt', '\uFEFFagency_id,agency_name\nA_1,"One, Two"\nB_1,Other\n'],
  ['routes.txt', 'agency_id,route_id,route_short_name\r\nA_1,A_24,L1\r\nB_1,B_24,L1\r\n'],
  ['trips.txt', 'route_id,trip_id,service_id,shape_id\nA_24,A_t,A_s,A_p\nB_24,B_t,B_s,B_p\n'],
  ['stops.txt', 'stop_id,stop_name\nA_9,"Pl. ""Gran"", 1"\nA_8,Never served\nB_9,Other\n'],
  ['stop_times.txt', 'trip_id,arrival_time,departure_time,stop_id,stop_sequence\nA_t,08:00:00,08:00:00,A_9,1\nB_t,08:00:00,08:00:00,B_9,1\n'],
  ['calendar_dates.txt', 'service_id,date,exception_type\nA_s,20261224,1\nB_s,20261224,1\n'],
  ['shapes.txt', 'shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\nA_p,41.5,2.1,1\nB_p,41.5,2.1,1\n'],
]);

const cut = zipEntries(pack(bundle(source, 'A_')));
assert.deepStrictEqual(cut.names, ['agency.txt', 'routes.txt', 'trips.txt', 'stops.txt', 'stop_times.txt', 'calendar_dates.txt', 'shapes.txt']);
assert.deepStrictEqual(readCsv(cut, 'agency.txt'), [{ agency_id: 'A_1', agency_name: 'One, Two' }]);
assert.deepStrictEqual(readCsv(cut, 'stops.txt'), [{ stop_id: 'A_9', stop_name: 'Pl. "Gran", 1' }]);
for (const [file, column] of [['routes.txt', 'route_id'], ['trips.txt', 'trip_id'], ['stop_times.txt', 'trip_id'], ['calendar_dates.txt', 'service_id'], ['shapes.txt', 'shape_id']]) {
  const rows = readCsv(cut, file);
  assert.strictEqual(rows.length, 1, file);
  assert.ok(rows[0][column].startsWith('A_'), file);
}
assert.throws(() => bundle(source, 'C_'), /no route starts with C_/);

// Every bundled file is whole: what it points to is in it.
const dir = path.join(__dirname, '../src/data/gtfs');
for (const name of fs.readdirSync(dir)) {
  const zip = zipEntries(fs.readFileSync(path.join(dir, name)));
  const ids = (file, column) => new Set(readCsv(zip, file).map((row) => row[column]));
  const within = (file, column, among) => {
    for (const id of ids(file, column)) assert.ok(!id || among.has(id), `${name}: ${file} ${column} ${id}`);
  };
  const trips = ids('trips.txt', 'trip_id');
  within('routes.txt', 'agency_id', ids('agency.txt', 'agency_id'));
  within('trips.txt', 'route_id', ids('routes.txt', 'route_id'));
  within('trips.txt', 'service_id', new Set([...ids('calendar.txt', 'service_id'), ...ids('calendar_dates.txt', 'service_id')]));
  within('trips.txt', 'shape_id', ids('shapes.txt', 'shape_id'));
  within('stop_times.txt', 'trip_id', trips);
  within('stop_times.txt', 'stop_id', ids('stops.txt', 'stop_id'));
  assert.strictEqual(ids('stop_times.txt', 'trip_id').size, trips.size, `${name}: a trip without times`);
}

console.log('bundled timetables: the cut keeps one operator whole, and what is bundled is complete');
