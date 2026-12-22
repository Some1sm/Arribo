// scripts/rail_shapes.js: which stations have no path, and the way along the tracks.
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { alongTracks, missingPairs } = require('../scripts/rail_shapes');
const { decode, meters } = require('../scripts/road_shapes');

const [a, b, c, d] = [[41, 1], [41, 1.1], [41, 1.2], [41, 1.3]];
assert.deepEqual(missingPairs([a, b, c, d], [b, c]), [[a, b], [c, d]]);
assert.deepEqual(missingPairs([a, b, c], [a, c]), []);
assert.deepEqual(missingPairs([a, b], [[42, 1], [42, 1.1]]), [], 'a path that is somewhere else');
console.log('  ✓ stations beyond either end of a path');

const bend = [41.02, 1.05];
const tracks = [[a, bend], [bend, b], [a, [41.06, 1.05], b], [[41.5, 1], [41.5, 1.1]]];
assert.deepEqual(alongTracks(tracks, a, b), [a, bend, b]);
assert.equal(alongTracks(tracks, a, c), null, 'no track near the station');
assert.equal(alongTracks([[a, bend], [b, c]], a, b), null, 'tracks that do not meet');
console.log('  ✓ the shortest way along the tracks');

const file = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'src/data/rail_shapes.json'), 'utf8'));
assert.equal(file.license, 'ODbL-1.0');
assert.match(file.attribution, /OpenStreetMap/);
for (const s of file.segments) {
  const track = decode(s.path);
  assert.ok(meters(track[0], s.from) < 2 && meters(track.at(-1), s.to) < 2, `${s.from} - ${s.to} starts and ends at its stations`);
  assert.ok(file.segments.some((o) => `${o.from}|${o.to}` === `${s.to}|${s.from}`), `${s.from} - ${s.to} has the way back`);
}
console.log(`  ✓ src/data/rail_shapes.json: ${file.segments.length} stretches`);
