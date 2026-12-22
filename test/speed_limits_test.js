// scripts/speed_limits.js: which limit a road has for a bus, and which road a path is on.
'use strict';

const assert = require('node:assert/strict');
const { Ways, cellOf, measure, placeStops, roadLimit, sectionsOf, summary } = require('../scripts/speed_limits');

const limit = (tags, town = false, way = 1) => roadLimit(tags, way, town);
assert.deepEqual(limit({ highway: 'motorway', maxspeed: '120' }), { kmh: 100, known: true }, 'a bus may not do 120');
assert.deepEqual(limit({ highway: 'primary', maxspeed: '100' }), { kmh: 90, known: true });
assert.deepEqual(limit({ highway: 'primary', maxspeed: '70', 'maxspeed:backward': '50' }, false, -1), { kmh: 50, known: true });
assert.deepEqual(limit({ highway: 'secondary' }), { kmh: 90, known: false }, 'out of town');
assert.equal(limit({ highway: 'secondary', lanes: '4' }, true).kmh, 50, 'two lanes each way');
assert.equal(limit({ highway: 'secondary', lanes: '2' }, true).kmh, 30, 'one lane each way');
assert.equal(limit({ highway: 'secondary', lanes: '2', oneway: 'yes' }, true).kmh, 50);
assert.equal(limit({ highway: 'tertiary', 'maxspeed:type': 'ES:rural' }, true).kmh, 90, 'a road that says it is not in town');
assert.equal(limit({ highway: 'residential' }).kmh, 30);
assert.equal(limit({ highway: 'living_street' }).kmh, 20);
console.log('  ✓ limits of a road for a bus');

// A road along a parallel, a service road 11 m beside it and a railway on top.
const row = (lat, tags) => [tags, Array.from({ length: 21 }, (_, i) => [2 + i * 0.001, lat])];
const coords = [[41.5, 2], [41.5, 2.02]];
const wanted = new Set();
for (let i = -2; i < 24; i++) for (const y of [-1, 0, 1]) wanted.add(cellOf(41.5 + y * 0.001, 2 + i * 0.001));
const ways = new Ways(wanted);
ways.add({ highway: 'primary', maxspeed: '80' }, row(41.50005)[1].slice(0, 11));
ways.add({ highway: 'primary', maxspeed: '40' }, row(41.50005)[1].slice(10));
ways.add({ highway: 'service' }, row(41.5)[1]);
ways.add({ railway: 'rail', maxspeed: '160' }, row(41.5)[1]);
ways.add({ highway: 'residential' }, [[2.005, 41.49], [2.005, 41.51]]);
const stops = [[41.5, 2.0], [41.5001, 2.01], [41.5, 2.02]];
const line = { ref: 'x:1', rail: false, stops, coords };
const got = sectionsOf(line, ways);
assert.deepEqual(got.map((s) => [s.average, s.low, s.high, s.known]), [[80, 80, 80, 100], [40, 40, 40, 100]]);
assert.ok(Math.abs(got[0].metres - 833) < 5);
assert.equal(sectionsOf({ ...line, rail: true }, ways)[0].average, 160);
console.log('  ✓ the road under a path');

const there = [[41.5, 2], [41.5, 2.02], [41.5, 2]]; // out and back along one street
assert.deepEqual(placeStops([[41.5, 2.005], [41.5, 2.02], [41.5, 2.005]], there, measure(there), 50).map((m) => Math.round(m / 100)), [4, 17, 29]);
assert.equal(placeStops([[41.5, 2.005], [41.6, 2.01], [41.5, 2.015]], coords, measure(coords), 50)[1], null, 'a stop away from the path');
console.log('  ✓ stops along a path');

assert.equal(summary([null, null, { kmh: 50, known: true }], 45), null, 'most of the way unknown');
const mixed = summary([...Array(50).fill({ kmh: 100, known: true }), ...Array(45).fill({ kmh: 50, known: false }), ...Array(5).fill({ kmh: 20, known: true })], 1500);
assert.deepEqual([mixed.low, mixed.high, mixed.known], [50, 100, 55], 'a short piece does not set the range');
console.log('  ✓ limits of a section');
