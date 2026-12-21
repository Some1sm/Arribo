'use strict';

/**
 * test/fares_data_test.js
 *
 * Invariants of src/data/fares.json, the table behind the planner's
 * "preu orientatiu" (app/fares.go).
 */

const assert = require('node:assert/strict');
const fares = require('../src/data/fares.json');
const { parseAtmFaresZip } = require('../scripts/import_atm_fares');

assert.match(fares.validFrom, /^\d{4}-\d{2}-\d{2}$/);
assert.equal(fares.currency, 'EUR');
assert.ok(fares.sources.length >= 3, 'source lines present');

const monotonic = (a) => a.every((v, i) => i === 0 || v > a[i - 1]);
for (const k of ['single', 'tCasual', 'tUsual']) {
  assert.equal(fares.atm[k].length, 7, `${k} has 7 zones`);
  assert.ok(monotonic(fares.atm[k]), `${k} grows with the zones`);
}
assert.ok(monotonic(fares.atm.transfer.windowSeconds), 'transfer window grows with the zones');
assert.equal(fares.atm.transfer.windowSeconds[0], 4500);
assert.equal(fares.atm.single[0], 2.9);
assert.equal(fares.atm.tCasual[2], 34.7);
assert.equal(fares.atm.tUsual[2], 42.7);
assert.equal(fares.atm.tJove, 45.5);
for (let i = 0; i < 7; i++) {
  assert.ok(fares.atm.tCasual[i] / fares.atm.tCasualTrips < fares.atm.single[i], `T-casual trip is cheaper than a single, zone ${i + 1}`);
}
assert.equal(fares.mataroBus.single, 1.7);
assert.equal(fares.mataroBus.t10, 4.85);
assert.equal(fares.mataroBus.sector, '3E');
assert.equal(fares.mataroBus.zone, 3);

for (const [from, row] of Object.entries(fares.sectorZones)) {
  assert.equal(row[from], 1, `${from} to itself is 1 zone`);
  for (const [to, n] of Object.entries(row)) {
    assert.ok(Number.isInteger(n) && n >= 1 && n <= 7);
    assert.ok(
      to in fares.sectorZones && from in fares.sectorZones[to],
      `${from} -> ${to} has reverse entry ${to} -> ${from}`
    );
    assert.equal(
      fares.sectorZones[from][to],
      fares.sectorZones[to][from],
      `${from} -> ${to} (${n}) matches ${to} -> ${from} (${fares.sectorZones[to][from]})`
    );
  }
}
assert.ok(Object.keys(fares.sectorZones).length >= 40, 'full ATM sector matrix imported');
assert.ok(Object.keys(fares.stopSectors).length >= 300, 'Rodalies and FGC stop sectors imported');
assert.ok(Array.isArray(fares.boundaryPairs) && fares.boundaryPairs.length >= 50, 'ROD_Z1/FGC_Z1 boundary pairs imported');
assert.equal(fares.overrides.aerobus.single, 7.75);
assert.equal(fares.overrides.airportMetro.single, 5.9);
assert.ok(fares.overrides.nonIntegratedRoutes.fgc.includes('L1'), 'Cremallera de Núria excluded from ATM');
for (const [name, sector] of Object.entries(fares.stations)) {
  assert.equal(name, name.toLowerCase(), `${name} is folded`);
  assert.ok(!/[^a-z0-9 ]/.test(name), `${name} has no accents or punctuation`);
  assert.ok(sector in fares.sectorZones['3E'], `${name}: sector ${sector} has a known zone count from Mataró`);
}
for (const [stopKey, sector] of Object.entries(fares.stopSectors)) {
  assert.ok(sector in fares.sectorZones, `${stopKey}: sector ${sector} exists in matrix`);
}

// Verify parseAtmFaresZip reconciles asymmetric pairs to max and fills missing reverse cells.
function buildStoredZip(entries) {
  const localParts = [];
  const cdParts = [];
  let offset = 0;
  for (const { name, content } of entries) {
    const raw = Buffer.from(content, 'utf8');
    const nameBuf = Buffer.from(name, 'utf8');
    const lh = Buffer.alloc(30);
    lh.writeUInt32LE(0x04034b50, 0);
    lh.writeUInt32LE(raw.length, 18);
    lh.writeUInt32LE(raw.length, 22);
    lh.writeUInt16LE(nameBuf.length, 26);
    const ch = Buffer.alloc(46);
    ch.writeUInt32LE(0x02014b50, 0);
    ch.writeUInt32LE(raw.length, 20);
    ch.writeUInt32LE(raw.length, 24);
    ch.writeUInt16LE(nameBuf.length, 28);
    ch.writeUInt32LE(offset, 42);
    const localChunk = Buffer.concat([lh, nameBuf, raw]);
    localParts.push(localChunk);
    cdParts.push(Buffer.concat([ch, nameBuf]));
    offset += localChunk.length;
  }
  const body = Buffer.concat(localParts);
  const cd = Buffer.concat(cdParts);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(entries.length, 8);
  eocd.writeUInt16LE(entries.length, 10);
  eocd.writeUInt32LE(cd.length, 12);
  eocd.writeUInt32LE(body.length, 16);
  return Buffer.concat([body, cd, eocd]);
}

{
  const fareProducts = [
    'fare_product_id,amount,rider_category_id',
    ...[1, 2, 3, 4, 5, 6, 7].map((z) => `BS${z},${z + 1},`),
    ...[1, 2, 3, 4, 5, 6, 7].map((z) => `TC${z},${z * 10},`),
    ...[1, 2, 3, 4, 5, 6, 7].map((z) => `TU${z},${z * 20},`),
    'TJ,45.5,jove',
  ].join('\n');
  const transferRules = [
    'from_leg_group_id,duration_limit,transfer_count',
    ...[1, 2, 3, 4, 5, 6, 7].map((z) => `Z${z}_MV,${4500 + (z - 1) * 900},3`),
  ].join('\n');
  const areas = [
    'area_id,area_name',
    'A1,1',
    'A4H,4H',
    'A7G,7G',
  ].join('\n');
  const fareLegRules = [
    'from_area_id,to_area_id,rule_priority,fare_product_id,leg_group_id',
    'A1,A1,0,TC1,',
    'A4H,A4H,0,TC1,',
    'A7G,A7G,0,TC1,',
    'A4H,A7G,0,TC7,',
    'A7G,A4H,0,TC1,',
    'A1,A4H,0,TC4,',
  ].join('\n');
  const syntheticZip = buildStoredZip([
    { name: 'fare_products.txt', content: fareProducts },
    { name: 'fare_transfer_rules.txt', content: transferRules },
    { name: 'areas.txt', content: areas },
    { name: 'fare_leg_rules.txt', content: fareLegRules },
    { name: 'stops.txt', content: 'stop_id,stop_name\n' },
    { name: 'stop_areas.txt', content: 'stop_id,area_id\n' },
    { name: 'route_networks.txt', content: 'network_id,route_id\n' },
    { name: 'routes.txt', content: 'route_id,route_short_name\n' },
  ]);
  const parsed = parseAtmFaresZip(syntheticZip, { checkedOn: '2026-11-24' });
  assert.equal(parsed.sectorZones['4H']['7G'], 7, 'asymmetric pair keeps max (4H -> 7G)');
  assert.equal(parsed.sectorZones['7G']['4H'], 7, 'asymmetric pair reconciled to max (7G -> 4H)');
  assert.equal(parsed.sectorZones['1']['4H'], 4, 'one-sided pair keeps present value (1 -> 4H)');
  assert.equal(parsed.sectorZones['4H']['1'], 4, 'one-sided pair copies value to missing reverse cell (4H -> 1)');
  assert.equal(parsed.sectorZones['1']['7G'], undefined, 'absent pair stays undefined');
}
console.log('  ✓ fares.json invariants');
