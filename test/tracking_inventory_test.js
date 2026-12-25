'use strict';

/**
 * test/tracking_inventory_test.js
 *
 * docs/TRACKING.md and docs/tracking/ must match docs/tracking/lines.json, and every provider in
 * docs/DATA_SOURCES.md must be described there.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { PROVIDERS, LEVELS, FORGET_DAYS, levelOf, stoppedAt, seenPositions, readData, stale } = require('../scripts/tracking_inventory');

const data = readData();
assert.deepEqual(stale(data), [], 'run: node scripts/tracking_inventory.js --render');

// Every provider and line is there once.
const described = new Set(Object.keys(PROVIDERS));
assert.deepEqual(data.providers.map((p) => p.id).filter((id) => !described.has(id)), []);
assert.equal(new Set(data.lines.map((l) => `${l.agency}:${l.id}`)).size, data.lines.length, 'no line twice');
for (const p of data.providers) assert.ok(data.lines.some((l) => l.agency === p.id), `${p.id} has lines`);
const sources = fs.readFileSync(path.join(__dirname, '..', 'docs/DATA_SOURCES.md'), 'utf8').split('## 1.')[1].split('\n## ')[0];
const listed = sources.split('\n').filter((l) => l.startsWith('| **')).flatMap((l) => [...l.split(' | ')[0].split('**').at(-1).matchAll(/`([^`]+)`/g)].map((m) => m[1]));
// moventis_valles only has lines while the feed that replaced it is off.
assert.deepEqual(listed.filter((id) => id !== 'moventis_valles' && !described.has(id)), [], 'in DATA_SOURCES.md but not in PROVIDERS');
assert.deepEqual([...described].filter((id) => id !== 'moventis_valles' && !listed.includes(id)), [], 'in PROVIDERS but not in DATA_SOURCES.md');

// Levels: the best thing seen counts, for FORGET_DAYS.
const line = (more) => ({ agency: 'fgc', id: 'S1', code: 'S1', gps: '', estimated: '', delays: 0, delaysOn: '', ...more });
const today = '2026-12-22';
assert.equal(levelOf(line({ gps: today, delays: 5, delaysOn: today }), today), 'gps+delays');
assert.equal(levelOf(line({ gps: today, delays: 5, delaysOn: today }), today, true), 'gps', 'delays that stopped do not count');
assert.equal(levelOf(line({ gps: today, estimated: today }), today), 'gps');
assert.equal(levelOf(line({ estimated: today }), today), 'estimated');
assert.equal(levelOf(line({ delays: 5, delaysOn: today }), today), 'delays');
assert.equal(levelOf(line(), today), 'polled');
assert.equal(levelOf(line({ gps: '2026-11-22' }), today), 'gps', `${FORGET_DAYS} days ago still counts`);
assert.equal(levelOf(line({ gps: '2026-11-21' }), today), 'polled');
assert.equal(levelOf(line({ agency: 'gencat_bus', id: 'L9999' }), today), 'timetable');
assert.equal(levelOf(line({ agency: 'emt_tarragona' }), today), 'asked');
assert.equal(levelOf(line({ agency: 'tus_sabadell' }), today), 'asked');
assert.equal(levelOf(line({ agency: 'tmesa_terrassa' }), today), 'polled');
const names = new Set(LEVELS.map(([id]) => id));
for (const l of data.lines) assert.ok(names.has(levelOf(l, data.checkedOn)), `${l.agency}:${l.id}`);

assert.equal(stoppedAt({ delaysTo: '2026-12-18T12:58:00Z' }, '2026-12-22T13:00:00Z'), true);
assert.equal(stoppedAt({ delaysTo: '2026-12-22T01:00:00Z' }, '2026-12-22T13:00:00Z'), false);
assert.equal(stoppedAt({}, '2026-12-22T13:00:00Z'), false);

// Vehicles are matched by line reference, then by code; the rest is reported.
const { seen, unknown } = seenPositions(new Map([['fgc:S1', 'fgc:S1']]), new Map([['amb:B30', 'amb:12'], ['mataro:L1', 'mataro:1']]), {
  mataro: { lines: [{ code: 'L1', activeBuses: [{ isRealTime: true }, { isEstimated: true }] }] },
  trains: { trains: [{ agencyId: 'fgc', lineRef: 'fgc:S1', lineCode: 'S1' }] },
  buses: { vehicles: [{ agencyId: 'amb', lineCode: 'B30' }, { agencyId: 'amb', lineCode: 'L63' }] },
});
assert.deepEqual(Object.fromEntries(seen), { 'mataro:1': { gps: true, estimated: true }, 'fgc:S1': { gps: true }, 'amb:12': { gps: true } });
assert.deepEqual([...unknown.amb], ['L63']);

console.log(`tracking docs: ${data.lines.length} lines of ${data.providers.length} providers ok`);
