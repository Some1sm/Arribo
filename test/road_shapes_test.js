// scripts/road_shapes.js: the encoding the server reads, and which roads it refuses.
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { decode, encode, simplify, plausible, meters, offPath } = require('../scripts/road_shapes');

const line = [[41.38506, 2.17341], [41.4, -0.5], [-12.3, 2.2], [42.50478, 1.52139]];
assert.deepEqual(decode(encode(line)), line);
assert.equal(encode([[38.5, -120.2], [40.7, -120.95], [43.252, -126.453]]), '_p~iF~ps|U_ulLnnqC_mqNvxq`@', "Google's own example");
console.log('  ✓ encoded polylines');

assert.deepEqual(simplify([[41, 2], [41.05, 2], [41.1, 2]], 8), [[41, 2], [41.1, 2]]);
assert.equal(simplify([[41, 2], [41.05, 2.01], [41.1, 2]], 8).length, 3);
console.log('  ✓ straight pieces lose their middle points');

const leg = (distance, pts) => ({ distance, steps: [{ geometry: encode(pts) }] });
const [a, b] = [[41.5, 2], [41.503, 2]]; // 330 m
assert.ok(plausible(a, b, leg(500, [a, [41.501, 2.001], b])));
assert.equal(plausible(a, b, leg(1500, [a, [41.501, 2.007], b])), null, 'round the block');
assert.equal(plausible(a, b, leg(500, [[41.51, 2], b])), null, 'starts somewhere else');
const far = [41.55, 2]; // 5.5 km: a mountain road
assert.ok(plausible(a, far, leg(15000, [a, [41.52, 2.05], far])));
console.log('  ✓ detours no bus would make are refused');

const way = [[41, 2], [41, 2.1]];
assert.deepEqual(offPath([[41, 2], [41, 2.05], [41, 2.1]], way), []);
assert.deepEqual(offPath([[41, 2], [41.01, 2.05], [41, 2.1]], way).map(([i, j]) => [i, j]), [[0, 1], [1, 2]]);
console.log('  ✓ stops that a published path misses');

const file = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'src/data/road_shapes.json'), 'utf8'));
assert.equal(file.license, 'ODbL-1.0');
assert.match(file.attribution, /OpenStreetMap/);
const pairs = new Set();
for (const s of file.segments) {
  const road = decode(s.path);
  assert.ok(road.length >= 2, `${s.from} - ${s.to} has a path`);
  assert.ok(meters(road[0], s.from) < 2 && meters(road.at(-1), s.to) < 2, `${s.from} - ${s.to} starts and ends at its stops`);
  pairs.add(`${s.from}|${s.to}`);
}
assert.equal(pairs.size, file.segments.length, 'each pair of stops once');
console.log(`  ✓ src/data/road_shapes.json: ${file.segments.length} roads`);
