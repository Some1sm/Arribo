'use strict';

/**
 * test/import_atm_fares_test.js
 *
 * Offline unit tests for scripts/import_atm_fares.js (foldStationName and
 * parseAtmFaresZip): 7-zone fare products, rider-category precedence, transfer
 * windows, sector zone matrix, ROD_Z1/FGC_Z1 boundary pairs, station alias
 * folding, STI route classification, and validation error paths.
 */

const assert = require('node:assert/strict');
const { parseAtmFaresZip, foldStationName } = require('../scripts/import_atm_fares');
const { buildZipFromFiles } = require('./helpers/importerFixtures.cjs');

// ---------------------------------------------------------------------------
// 1. foldStationName
// ---------------------------------------------------------------------------
{
  assert.equal(foldStationName('Mataró'), 'mataro');
  assert.equal(foldStationName('Barcelona - Plaça de Catalunya'), 'barcelona placa de catalunya');
  assert.equal(foldStationName('  Estació   de França (R2S) '), 'estacio de franca r2s');
  assert.equal(foldStationName(''), '');
  assert.equal(foldStationName(null), '');
  assert.equal(foldStationName(undefined), '');
}

// ---------------------------------------------------------------------------
// Synthetic ATM GTFS-Fares v2 fixture builder
// ---------------------------------------------------------------------------
function makeBaseAtmFiles(overrides = {}) {
  const fareProducts = [
    'fare_product_id,rider_category_id,amount',
    // BS1: rider-category row appears first, empty rider_category_id must win,
    // and duplicate empty row after it must be ignored.
    'BS1,youth,1.00',
    'BS1,,2.6546',
    'BS1,,9.99',
    'BS2,,3.80',
    'BS3,,5.00',
    'BS4,,6.45',
    'BS5,,7.40',
    'BS6,,8.55',
    'BS7,,9.65',
    'TC1,,12.55',
    'TC2,,24.65',
    'TC3,,33.55',
    'TC4,,43.10',
    'TC5,,49.55',
    'TC6,,52.70',
    'TC7,,56.00',
    'TU1,,22.00',
    'TU2,,29.65',
    'TU3,,41.60',
    'TU4,,50.90',
    'TU5,,58.35',
    'TU6,,62.55',
    // TU7 only has a rider_category_id row -> falls back to prodPriceAny
    'TU7,general,66.00',
    'TJ,youth,44.00',
  ].join('\n');

  const fareTransferRules = [
    'from_leg_group_id,duration_limit,transfer_count',
    'IGNORED_GROUP,999,1',
    'Z1_MV,4500,3',
    'Z2_MV,5400,3',
    'Z3_MV,6300,3',
    'Z4_MV,7200,3',
    'Z5_MV,8100,3',
    'Z6_MV,9000,4',
    'Z7_MV,9900,',
  ].join('\n');

  const areas = [
    'area_id,area_name',
    'A_1,1',
    'A_2B,2B',
    'A_3E,3E',
  ].join('\n');

  const fareLegRules = [
    'leg_group_id,from_area_id,to_area_id,fare_product_id,rule_priority',
    // Sector x sector matrix (unsorted input to verify deterministic sorting)
    'ATM,A_3E,A_1,TC3,0',
    'ATM,A_3E,A_3E,TC1,0',
    'ATM,A_1,A_3E,TC3,0',
    'ATM,A_1,A_1,TC1,0',
    'ATM,A_1,A_2B,TC2,0',
    'ATM,A_2B,A_1,TC2,0',
    'ATM,A_2B,A_2B,TC1,0',
    // Non-TC product at priority 0 is ignored for sectorZones
    'ATM,A_1,A_3E,BS3,0',
    // Boundary pairs (priority 1, TC1, ROD_Z1 / FGC_Z1)
    'ROD_Z1,ROD_79601,ROD_79600,TC1,1',
    'ROD_Z1,ROD_79600,ROD_79601,TC1,1', // reversed duplicate -> deduped
    'ROD_Z1,ROD_79600,ROD_79600,TC1,1', // self-pair -> ignored
    'FGC_Z1,FGC_GR,FGC_PC,TC1,1',
    'ROD_Z1,BUS_1,BUS_2,TC1,1',         // non-ROD/FGC -> ignored
    'OTHER_Z1,ROD_79600,ROD_79601,TC1,1', // wrong leg_group_id -> ignored
  ].join('\n');

  const stops = [
    'stop_id,stop_name',
    'ROD_79600,Mataró',
    'ROD_79601,Cabrera de Mar - Vilassar de Mar',
    'FGC_PC,Plaça de Catalunya',
    'FGC_GR,Gràcia',
    'ROD_AMB,Estació Comuna',
    'FGC_AMB,Estació Comuna',
    'BUS_99,Parada Bus Ignorada',
    'ROD_NOAREA,Sense Àrea',
  ].join('\n');

  const stopAreas = [
    'area_id,stop_id',
    'A_3E,ROD_79600',
    'A_2B,ROD_79601',
    'A_1,FGC_PC',
    'A_1,FGC_GR',
    'A_1,ROD_AMB',
    'A_2B,FGC_AMB',       // same folded name in 2 sectors -> omitted from stations
    'A_1,BUS_99',         // non-ROD/FGC -> ignored
    'A_UNKNOWN,ROD_NOAREA', // unknown area -> ignored
  ].join('\n');

  const routeNetworks = [
    'network_id,route_id',
    'STI_Barcelona,ROD_R1',
    'STI_Barcelona,ROD_R1_DUP',
    'STI_Barcelona,ROD_R2S',
    'STI_Barcelona,FGC_S1',
    'STI_Barcelona,FGC_MM', // MM is explicitly forced to nonIntegratedRoutes
    'OTHER_NET,ROD_R11',
  ].join('\n');

  const routes = [
    'route_id,route_short_name',
    'ROD_R1,R1',
    'ROD_R1_DUP,R1', // duplicate code -> deduped
    'ROD_R2S,R2S',
    'ROD_R11,R11',
    'ROD_EMPTY,',    // empty short name -> ignored
    'FGC_S1,S1',
    'FGC_MM,MM',
    'FGC_R50,R50',
    'BUS_L1,L1',     // neither ROD_ nor FGC_ -> ignored
  ].join('\n');

  return {
    'fare_products.txt': fareProducts,
    'fare_transfer_rules.txt': fareTransferRules,
    'areas.txt': areas,
    'fare_leg_rules.txt': fareLegRules,
    'stops.txt': stops,
    'stop_areas.txt': stopAreas,
    'route_networks.txt': routeNetworks,
    'routes.txt': routes,
    ...overrides,
  };
}

// ---------------------------------------------------------------------------
// 2. Happy path: full parseAtmFaresZip output
// ---------------------------------------------------------------------------
{
  const zipBuf = buildZipFromFiles(makeBaseAtmFiles(), 8);
  const out = parseAtmFaresZip(zipBuf, { validFrom: '2026-02-01', checkedOn: '2026-03-15' });

  assert.equal(out.validFrom, '2026-02-01');
  assert.equal(out.checkedOn, '2026-03-15');
  assert.equal(out.currency, 'EUR');

  // 7-zone products + rider-category precedence + rounding to 3 decimals
  assert.deepEqual(out.atm.zones, [1, 2, 3, 4, 5, 6, 7]);
  assert.deepEqual(out.atm.single, [2.655, 3.8, 5, 6.45, 7.4, 8.55, 9.65]);
  assert.deepEqual(out.atm.tCasual, [12.55, 24.65, 33.55, 43.1, 49.55, 52.7, 56]);
  assert.deepEqual(out.atm.tUsual, [22, 29.65, 41.6, 50.9, 58.35, 62.55, 66]);
  assert.equal(out.atm.tJove, 44);

  // Transfer windows & maxTransfers (Z6_MV set transfer_count=4, Z7_MV had empty transfer_count)
  assert.deepEqual(out.atm.transfer.windowSeconds, [4500, 5400, 6300, 7200, 8100, 9000, 9900]);
  assert.equal(out.atm.transfer.maxTransfers, 4);
  assert.equal(out.atm.transfer.appliesTo, 'tCasual');
  assert.equal(out.atm.transfer.singleHasTransfers, false);

  // Deterministic sector zone matrix
  assert.deepEqual(Object.keys(out.sectorZones), ['1', '2B', '3E']);
  assert.deepEqual(out.sectorZones['1'], { '1': 1, '2B': 2, '3E': 3 });
  assert.deepEqual(out.sectorZones['3E'], { '1': 3, '3E': 1 });

  // Boundary pairs (canonical keys and folded names, sorted and deduped)
  assert.deepEqual(out.boundaryPairs, [
    ['fgc:GR', 'fgc:PC'],
    ['rodalies:79600', 'rodalies:79601'],
  ]);
  assert.deepEqual(out.boundaryNamePairs, [
    ['cabrera de mar vilassar de mar', 'mataro'],
    ['gracia', 'placa de catalunya'],
  ]);

  // Stop sectors (sorted, ROD_/FGC_ only)
  assert.deepEqual(out.stopSectors, {
    'fgc:AMB': '2B',
    'fgc:GR': '1',
    'fgc:PC': '1',
    'rodalies:79600': '3E',
    'rodalies:79601': '2B',
    'rodalies:AMB': '1',
  });

  // Station name folding + ambiguity exclusion + Barcelona aliases
  assert.equal(out.stations['mataro'], '3E');
  assert.equal(out.stations['cabrera de mar vilassar de mar'], '2B');
  assert.equal(out.stations['gracia'], '1');
  assert.equal(out.stations['placa de catalunya'], '1');
  assert.equal(out.stations['estacio comuna'], undefined, 'ambiguous multi-sector station name is omitted');
  assert.equal(out.stations['barcelona sants'], '1', 'standard Barcelona alias is populated');
  assert.equal(out.stations['barcelona placa de catalunya'], '1');

  // STI vs non-integrated route classification
  assert.deepEqual(out.overrides.stiRoutes, {
    rodalies: ['R1', 'R2S'],
    fgc: ['S1'],
  });
  assert.deepEqual(out.overrides.nonIntegratedRoutes.rodalies, ['R11', 'RL3', 'RL4', 'RT1']);
  assert.deepEqual(out.overrides.nonIntegratedRoutes.fgc, ['BusBV', 'L1', 'MM', 'R50', 'RL1', 'RL2']);
  assert.deepEqual(out.overrides.nonIntegratedRoutes.amb, ['A1', 'A2']);
}

// ---------------------------------------------------------------------------
// 3. Default options (validFrom / checkedOn omitted)
// ---------------------------------------------------------------------------
{
  const zipBuf = buildZipFromFiles(makeBaseAtmFiles());
  const out = parseAtmFaresZip(zipBuf);
  assert.equal(out.validFrom, '2026-01-15');
  assert.match(out.checkedOn, /^\d{4}-\d{2}-\d{2}$/);
}

// ---------------------------------------------------------------------------
// 4. Error paths: missing products, invalid price, missing transfer window, missing file
// ---------------------------------------------------------------------------
{
  const dropProduct = (id) => {
    const lines = makeBaseAtmFiles()['fare_products.txt']
      .split('\n')
      .filter((l) => !l.startsWith(`${id},`));
    return buildZipFromFiles(makeBaseAtmFiles({ 'fare_products.txt': lines.join('\n') }));
  };

  assert.throws(() => parseAtmFaresZip(dropProduct('BS7')), /missing fare product BS7/);
  assert.throws(() => parseAtmFaresZip(dropProduct('TC3')), /missing fare product TC3/);
  assert.throws(() => parseAtmFaresZip(dropProduct('TU2')), /missing fare product TU2/);
  assert.throws(() => parseAtmFaresZip(dropProduct('TJ')), /missing fare product TJ/);

  const badPrice = makeBaseAtmFiles()['fare_products.txt'].replace('BS2,,3.80', 'BS2,,not-a-number');
  assert.throws(
    () => parseAtmFaresZip(buildZipFromFiles(makeBaseAtmFiles({ 'fare_products.txt': badPrice }))),
    /invalid price: not-a-number/
  );

  const missingTransfer = makeBaseAtmFiles()['fare_transfer_rules.txt']
    .split('\n')
    .filter((l) => !l.startsWith('Z7_MV,'))
    .join('\n');
  assert.throws(
    () => parseAtmFaresZip(buildZipFromFiles(makeBaseAtmFiles({ 'fare_transfer_rules.txt': missingTransfer }))),
    /missing transfer window for Z7_MV/
  );

  assert.throws(
    () => parseAtmFaresZip(buildZipFromFiles(makeBaseAtmFiles({ 'areas.txt': null }))),
    /missing areas\.txt in GTFS zip/
  );
}

console.log('  ✓ import_atm_fares: foldStationName, 7-zone fares, matrix, boundary pairs, STI routes, and errors');
