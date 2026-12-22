'use strict';

/**
 * test/catalogue_gaps_test.js
 *
 * scripts/catalogue_gaps.js on a small saved timetable (test/fixtures/catalogue_gaps/),
 * and the explained list it reads. No network.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zlib = require('node:zlib');
const gaps = require('../scripts/catalogue_gaps');

const feed = path.join(__dirname, 'fixtures', 'catalogue_gaps', 'feed');

assert.deepEqual(gaps.splitCsv('a,"b, ""c""",'), ['a', 'b, "c"', '']);

const routes = gaps.readSource(`demo=${feed}`, '2026-12-23').routes;
// OUT has no stop in Catalonia and EMPTY no trips.
assert.deepEqual(routes.map((r) => [r.code, r.from, r.to, r.thisWeek]), [
  ['L1', 'Port', 'Centre', true],
  ['L2', 'Port', 'Centre', false],
  ['r3', 'Lluny', 'Port', true],
]);
assert.equal(routes[0].name, 'Port - "Centre"');
assert.equal(routes[0].agency, 'Bus, SA');

// An exception that removes every day of the week.
const tables = gaps.gtfsTables(gaps.folder(feed));
for (let d = 23; d < 30; d += 1) tables.dates.push({ service_id: 'daily', date: `202612${d}`, exception_type: '2' });
assert.deepEqual([...gaps.activeServices(tables, '2026-12-23')], ['extra']);

// The same files read from a zip.
function zip(entries) {
  const parts = [];
  const central = [];
  let at = 0;
  for (const [name, text] of entries) {
    const data = zlib.deflateRawSync(text);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(8, 8);
    local.writeUInt32LE(data.length, 18);
    local.writeUInt16LE(name.length, 26);
    const entry = Buffer.alloc(46);
    entry.writeUInt32LE(0x02014b50, 0);
    entry.writeUInt16LE(8, 10);
    entry.writeUInt32LE(data.length, 20);
    entry.writeUInt16LE(name.length, 28);
    entry.writeUInt32LE(at, 42);
    parts.push(local, Buffer.from(name), data);
    central.push(entry, Buffer.from(name));
    at += 30 + name.length + data.length;
  }
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(at, 16);
  return Buffer.concat([...parts, ...central, end]);
}
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'gaps-'));
const zipFile = path.join(tmp, 'feed.zip');
fs.writeFileSync(zipFile, zip(fs.readdirSync(feed).map((n) => [n, fs.readFileSync(path.join(feed, n))])));
assert.deepEqual(gaps.readSource(`demo=${zipFile}`, '2026-12-23').routes, routes);

const lines = [{ agencyId: 'demo', id: 'l1', code: 'L1' }, { agencyId: 'other', id: 'L2', code: 'L2' }];
const source = [{ provider: 'demo', routes }];
const first = gaps.compare(lines, source, []);
assert.deepEqual(first.fresh.map((r) => r.code), ['L2', 'r3'], 'the same code of another provider does not count');
assert.equal(first.counts[0].listed, 1);

const explained = [
  { provider: 'demo', codes: ['L2'], group: 'season', why: 'summer' },
  { provider: 'demo', routeIds: ['gone'], group: 'ended', why: 'old' },
  { provider: 'elsewhere', codes: ['*'], group: 'same', why: 'its source was not given' },
];
const second = gaps.compare(lines, source, gaps.checkExplained(explained));
assert.deepEqual(second.fresh.map((r) => r.code), ['r3']);
assert.deepEqual(second.stale.map((e) => e.why), ['old']);
assert.match(gaps.report(second), /demo r3 \[r3\] Lluny - Port/);
assert.throws(() => gaps.checkExplained([{ provider: 'demo', codes: ['L2'], group: 'maybe', why: 'x' }]), /bad explanation/);

// A variant with no trips this week does not make its code idle.
const variants = [{ code: 'L1', routeId: 'a', thisWeek: false }, { code: 'L1', routeId: 'b', thisWeek: true }];
assert.deepEqual(gaps.compare(lines, [{ provider: 'demo', routes: variants }], []).counts[0].idle, []);

gaps.checkExplained(JSON.parse(fs.readFileSync(path.join(__dirname, '..', gaps.EXPLAINED), 'utf8')));

(async () => {
  const linesFile = path.join(tmp, 'lines.json');
  const explainedFile = path.join(tmp, 'explained.json');
  fs.writeFileSync(linesFile, JSON.stringify({ lines }));
  fs.writeFileSync(explainedFile, JSON.stringify(explained));
  const log = console.log;
  console.log = () => {};
  const args = ['--lines', linesFile, '--source', `demo=${feed}`, '--date', '2026-12-23', '--explained', explainedFile];
  const withNew = await gaps.main(args);
  explained.push({ provider: 'demo', codes: ['r3'], group: 'add', why: 'known' });
  fs.writeFileSync(explainedFile, JSON.stringify(explained));
  const without = await gaps.main(args);
  console.log = log;
  assert.deepEqual([withNew, without], [1, 0]);
  await assert.rejects(gaps.main(['--lines', linesFile]), /usage/);
  fs.rmSync(tmp, { recursive: true, force: true });
  console.log('catalogue gaps: ok');
})().catch((err) => { console.error(err); process.exitCode = 1; });
