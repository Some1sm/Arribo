// scripts/ld_rail_shapes.js: which stations are joined, and the track each kind of train takes.
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { alongRails, railGraph, stationPairs, tilesFor } = require('../scripts/ld_rail_shapes');
const { decode, meters } = require('../scripts/road_shapes');

// An old line along the coast and a high-speed one inland, both from A to B.
const A = { lat: 41, lon: 1 };
const B = { lat: 41, lon: 1.2 };
const graph = railGraph([
  { high: false, line: [[41, 1], [40.99, 1.1], [41, 1.2]] },
  { high: true, line: [[41, 1], [41.02, 1.1], [41, 1.2]] },
]);
const middle = (profile) => alongRails(graph, A, B, profile).find((p) => p[1] === 1.1)[0];
assert.equal(middle('fast'), 41.02, 'an AVE takes the high-speed track');
assert.equal(middle('classic'), 40.99, 'a regional train keeps off it');
assert.equal(alongRails(graph, A, { lat: 42, lon: 1 }, 'fast'), null, 'no track, no path');
console.log('  ✓ each kind of train takes its own track');

const stop = (id, lat, lon) => ({ stop_id: id, stop_lat: String(lat), stop_lon: String(lon) });
const pairs = stationPairs({
  routes: [{ route_id: 'a', route_short_name: 'AVE' }, { route_id: 'r', route_short_name: 'Regional' }],
  trips: [{ trip_id: '1', route_id: 'a' }, { trip_id: '2', route_id: 'r' }, { trip_id: '3', route_id: 'r' }],
  stops: [stop('71801', 41.38, 2.14), stop('78400', 41.62, 0.63), stop('04040', 41.65, -0.91), stop('60000', 40.4, -3.69)],
  stopTimes: [['1', '71801', 1], ['1', '04040', 2], ['2', '78400', 2], ['2', '71801', 1], ['3', '04040', 1], ['3', '60000', 2]]
    .map(([trip_id, stop_id, stop_sequence]) => ({ trip_id, stop_id, stop_sequence })),
});
assert.deepEqual(pairs.map((p) => [p.from.id, p.to.id, p.profile]), [['04040', '71801', 'fast'], ['71801', '78400', 'classic']],
  'only trains that serve Catalonia, each pair once');
assert.ok(tilesFor(pairs).includes('40,-2'));
console.log('  ✓ pairs of stations of the trains that serve Catalonia');

const file = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'src/data/renfe_ld_shapes.json'), 'utf8'));
for (const s of file.segments) {
  const line = decode(s.path);
  assert.ok(meters(line[0], s.from) < 5 && meters(line.at(-1), s.to) < 5, `${s.from} - ${s.to} ends at its stations`);
}
console.log(`  ✓ src/data/renfe_ld_shapes.json: ${file.segments.length} stretches`);

// A junction drawn a few metres short, and a preference that would mean a long way round.
const gap = railGraph([{ high: false, line: [[41, 1], [41, 1.1]] }, { high: false, line: [[41, 1.10005], [41, 1.2]] }]);
assert.ok(alongRails(gap, A, B, 'classic'), 'a gap of a few metres is bridged');
const round = railGraph([
  { high: true, line: [[41, 1], [41, 1.2]] },
  { high: false, line: [[41, 1], [42, 1.1], [41, 1.2]] },
]);
assert.ok(alongRails(round, A, B, 'classic').every((p) => p[0] === 41), 'the direct track beats a way round the country');
console.log('  ✓ short gaps and long ways round');
