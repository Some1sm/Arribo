'use strict';

/**
 * test/scrape_maresme_timetables_test.js
 *
 * Offline unit tests for scripts/scrape_maresme_timetables.js:
 * decodeEntities, parseSlotArrays, parseColumnNames, parseFirstOriginName,
 * medianOffsetSec, resolveBlocks, buildSeason, diffAgainstCurrent,
 * diffAgainstShipped, and scrapeSeasons (with injected offline fetch).
 */

const assert = require('node:assert/strict');
const {
  decodeEntities,
  parseSlotArrays,
  parseColumnNames,
  parseFirstOriginName,
  medianOffsetSec,
  resolveBlocks,
  buildSeason,
  diffAgainstCurrent,
  diffAgainstShipped,
  scrapeSeasons,
  toSec,
  isTime,
  pad2,
  normName,
  realDirectionKeys,
} = require('../scripts/scrape_maresme_timetables');
const { buildMaresmeHtml } = require('./helpers/importerFixtures.cjs');

// ---------------------------------------------------------------------------
// 1. decodeEntities & small utilities
// ---------------------------------------------------------------------------
{
  assert.equal(decodeEntities('Pla&ccedil;a d&apos;Espanya'), "Plaça d&apos;Espanya");
  assert.equal(decodeEntities('Matar&oacute; &middot; Estaci&oacute;&nbsp;&amp; &quot;Sud&quot;'), 'Mataró · Estació & "Sud"');
  assert.equal(decodeEntities('Caf&eacute; &agrave; &egrave; &iacute; &ograve; &uacute; &ntilde; &ocute;'), 'Café à è í ò ú ñ ó');
  assert.equal(decodeEntities('&#65;&#243;'), 'Aó', 'decodes numeric character references');
  assert.equal(decodeEntities('&unknownEntity;'), '&unknownEntity;', 'leaves unknown named entities intact');

  assert.equal(isTime('07:05'), true);
  assert.equal(isTime('7:05'), true);
  assert.equal(isTime('-----'), false);
  assert.equal(toSec('07:05'), 7 * 3600 + 5 * 60);
  assert.ok(Number.isNaN(toSec('-----')));
  assert.equal(pad2(3), '03');
  assert.equal(normName('Plaça Dr. Fleming'), 'placadrfleming');
}

// ---------------------------------------------------------------------------
// 2. parseSlotArrays, parseColumnNames (nl + nr), parseFirstOriginName
// ---------------------------------------------------------------------------
{
  const html = buildMaresmeHtml({
    firstOriginName: 'Estaci&oacute; Rodalies',
    columns: [
      { col: '00', name: '<b>Estaci&oacute; Rodalies</b>', side: 'l', a: ['07:00', '-----', '08:00'], b: ['09:00'], c: ['10:00'] },
      { col: '01', name: 'Pla&ccedil;a Tereses', side: 'r', a: ['07:05', '07:35', '08:05'], b: ['09:05'], c: ['10:05'] },
    ],
    extraRowsHtml: '<tr><td><select name="s02"></select></td><td class="nl">Col L</td><td class="nr">Col R</td><td><select name="s03"></select></td></tr>',
  });

  assert.equal(parseFirstOriginName(html), 'Estació Rodalies');
  assert.equal(parseFirstOriginName('<table></table>'), null);

  const slots = parseSlotArrays(html);
  assert.deepEqual(slots['00'].a, ['07:00', '-----', '08:00'], 'keeps ----- placeholders in place');
  assert.deepEqual(slots['01'].a, ['07:05', '07:35', '08:05']);

  const colNames = parseColumnNames(html);
  assert.deepEqual(colNames, {
    '00': 'Estació Rodalies',
    '01': 'Plaça Tereses',
    '02': 'Col L',
    '03': 'Col R',
  });
}

// ---------------------------------------------------------------------------
// 3. medianOffsetSec (odd, even, placeholders, midnight rollover, empty)
// ---------------------------------------------------------------------------
{
  assert.equal(medianOffsetSec(['07:00', '08:00', '09:00'], ['07:05', '08:07', '09:06']), 360, 'odd count median');
  assert.equal(medianOffsetSec(['07:00', '08:00'], ['07:05', '08:06']), 330, 'even count rounded median');
  assert.equal(medianOffsetSec(['-----', '08:00'], ['07:05', '08:04']), 240, 'ignores ----- slots');
  assert.equal(medianOffsetSec(['23:55', '23:58'], ['00:05', '00:08']), 600, 'handles midnight rollover');
  assert.equal(medianOffsetSec(['-----'], ['08:00']), null, 'returns null with no overlapping times');
}

// ---------------------------------------------------------------------------
// Synthetic line geometry helper
// ---------------------------------------------------------------------------
function makeLine(lineId, opts = {}) {
  const dir11Stops = opts.dir11Stops || [
    { id: 101, name: 'Estació Rodalies' },
    { id: 102, name: 'Plaça Tereses' },
    { id: 103, name: 'Hospital' },
  ];
  const dir12Stops = opts.dir12Stops || [
    { id: 201, name: 'Hospital' },
    { id: 202, name: 'Estació Rodalies' },
  ];
  return {
    lineId,
    code: `L${lineId}`,
    lineName: `Línia ${lineId}`,
    color: '#009485',
    agency: 'Mataró Bus',
    operator: 'Avanza',
    mode: 'bus',
    directionIndexOrder: ['11', '12'],
    directions: {
      11: {
        originStop: dir11Stops[0],
        stops: dir11Stops,
        totalTravelSec: 600,
      },
      12: {
        originStop: dir12Stops[0],
        stops: dir12Stops,
        totalTravelSec: 480,
      },
      21: { originStop: { id: 999, name: 'Ignored' }, stops: [] },
      99: { _invalid: true, originStop: { id: 998, name: 'Invalid' }, stops: [] },
    },
  };
}

// ---------------------------------------------------------------------------
// 4. realDirectionKeys & resolveBlocks
// ---------------------------------------------------------------------------
{
  const line = makeLine(1);
  assert.deepEqual(realDirectionKeys(line), ['11', '12']);

  assert.deepEqual(resolveBlocks(line, 5, 'Estació Rodalies'), {
    offsets: { 11: 0, 12: 3 },
    order: ['11', '12'],
  });
  // Reversed table order (like L8 where direction 12 comes first)
  assert.deepEqual(resolveBlocks(line, 5, 'Hospital'), {
    offsets: { 12: 0, 11: 2 },
    order: ['12', '11'],
  });

  // Error cases
  assert.match(resolveBlocks(line, 4, 'Estació Rodalies').error, /column count 4 != 3 \+ 2 stops/);
  assert.match(resolveBlocks(line, 5, 'Unknown Stop').error, /matches neither direction/);
  const oneDirLine = makeLine(1);
  delete oneDirLine.directions['12'];
  assert.match(resolveBlocks(oneDirLine, 3, 'Estació Rodalies').error, /expected 2 real directions, found 1/);
}

// ---------------------------------------------------------------------------
// 5. buildSeason: happy path, midnight rollover, short-turn, notes, errors
// ---------------------------------------------------------------------------
{
  const line = makeLine(1);
  const html = buildMaresmeHtml({
    firstOriginName: 'Estaci&oacute; Rodalies',
    columns: [
      // Direction 11 (3 stops): includes short-turn (----- at origin) and midnight rollover (23:55 -> 00:05)
      { name: 'Estaci&oacute; Rodalies', a: ['07:00', '-----', '23:55'], b: ['13:00'], c: ['14:00'] },
      { name: 'Pl. Tereses Abbrev', a: ['07:05', '07:35', '00:01'], b: ['13:05'], c: ['14:05'] },
      { name: 'Hospital', a: ['07:12', '07:42', '00:08'], b: ['13:12'], c: ['14:12'] },
      // Direction 12 (2 stops): missing weekday grid to test fallback to src.totalTravelSec
      { name: 'Hospital', b: ['13:20'], c: ['14:20'] },
      { name: 'Estaci&oacute; Rodalies', b: ['13:28'], c: ['14:28'] },
    ],
  });

  const notes = [];
  const built = buildSeason(html, line, 'winter', notes);
  assert.equal(built.error, undefined);
  assert.deepEqual(built.order, ['11', '12']);

  const d11 = built.data['11'];
  assert.equal(d11._season, 'winter');
  assert.equal(d11._tripsSource, 'maresme.net per-trip grid');
  assert.deepEqual(d11._estimatedStops, []);
  assert.deepEqual(d11.schedules.weekday, ['07:00', '23:55'], 'short-turn without origin time omitted from schedules');
  assert.equal(d11.dayTrips.weekday.length, 3, 'short-turn preserved in dayTrips');
  // Midnight rollover trip: 23:55 (86100) -> 00:01 (86460) -> 00:08 (86880)
  assert.deepEqual(d11.dayTrips.weekday[2].s, [86100, 86460, 86880]);
  assert.deepEqual(d11.dayStopTravelSec.weekday, { '101': 0, '102': 330, '103': 750 });
  assert.equal(d11.dayTravelSec.weekday, 750);
  assert.equal(d11.totalTravelSec, 750);
  assert.equal(d11.totalTravelMinutes, 13);
  assert.equal(d11.afternoonOnly.weekday, false);
  assert.equal(d11.afternoonOnly.saturday, true, 'first departure 13:00 -> afternoonOnly true');
  assert.deepEqual(d11.scheduleStats.weekday, { count: 2, first: '07:00', last: '23:55' });

  // Direction 12 fell back to src.totalTravelSec because weekday slot was absent
  const d12 = built.data['12'];
  assert.equal(d12.totalTravelSec, 480);
  assert.ok(notes.some((n) => n.includes('Pl. Tereses Abbrev')), 'records informational stop name mismatch note');
  assert.ok(notes.some((n) => n.includes('no weekday grid, copying current totals')), 'records missing weekday fallback note');

  // Misaligned column error: median offsets decrease from stop 102 (600s) to stop 103 (300s)
  const misalignedHtml = buildMaresmeHtml({
    firstOriginName: 'Estaci&oacute; Rodalies',
    columns: [
      { name: 'Estaci&oacute; Rodalies', a: ['07:00', '08:00'] },
      { name: 'Pla&ccedil;a Tereses', a: ['07:10', '08:10'] },
      { name: 'Hospital', a: ['07:05', '08:05'] },
      { name: 'Hospital', a: ['07:20', '08:20'] },
      { name: 'Estaci&oacute; Rodalies', a: ['07:30', '08:30'] },
    ],
  });
  const bad = buildSeason(misalignedHtml, line, 'winter', []);
  assert.match(bad.error, /weekday offsets decrease at stop 103.*column block is misaligned/);
}

// ---------------------------------------------------------------------------
// 6. diffAgainstCurrent (legacy tagging: both, winter, SUMMER, NEITHER)
// ---------------------------------------------------------------------------
{
  const mkDir = (wkd, sat, sun) => ({
    originStop: { id: 1, name: 'A' },
    stops: [{ id: 1, name: 'A' }],
    schedules: { weekday: wkd, saturday: sat, sunday: sun },
  });
  const current = {
    '1': {
      directions: {
        11: mkDir(['07:00'], ['08:00'], ['09:00']),
        12: mkDir(['07:30'], [], []),
      },
    },
  };
  const seasons = {
    winter: {
      '1': {
        directions: {
          11: mkDir(['07:00'], ['08:00'], ['09:15']),
          12: mkDir(['07:45'], [], []),
        },
      },
    },
    summer: {
      '1': {
        directions: {
          11: mkDir(['07:00'], ['08:30'], ['09:00']),
          12: mkDir(['07:50'], [], []),
        },
      },
    },
  };
  const rows = diffAgainstCurrent(current, seasons);
  assert.deepEqual(rows, [
    { line: 1, dir: '11', day: 'weekday', n: 1, tag: 'both' },
    { line: 1, dir: '11', day: 'saturday', n: 1, tag: 'winter' },
    { line: 1, dir: '11', day: 'sunday', n: 1, tag: 'SUMMER' },
    { line: 1, dir: '12', day: 'weekday', n: 1, tag: 'NEITHER' },
  ]);
}

// ---------------------------------------------------------------------------
// 7. diffAgainstShipped & scrapeSeasons (with injected offline fetch)
// ---------------------------------------------------------------------------
async function run() {
  const current = {};
  for (let L = 1; L <= 8; L++) {
    current[String(L)] = makeLine(L);
  }

  const fetchedUrls = [];
  const fakeFetch = async (url) => {
    fetchedUrls.push(url);
    const isSummer = url.includes('/estiu/');
    const id = Number(new URL(url).searchParams.get('id'));
    const dep = isSummer ? '07:10' : '07:00';
    // Reverse column order on L8 to verify directionIndexOrder is preserved
    const reversed = id === 8;
    const cols11 = [
      { name: 'Estaci&oacute; Rodalies', a: [dep], b: ['09:00'], c: ['10:00'] },
      { name: 'Pla&ccedil;a Tereses', a: [isSummer ? '07:15' : '07:05'], b: ['09:05'], c: ['10:05'] },
      { name: 'Hospital', a: [isSummer ? '07:20' : '07:10'], b: ['09:10'], c: ['10:10'] },
    ];
    const cols12 = [
      { name: 'Hospital', a: ['07:30'], b: ['09:30'], c: ['10:30'] },
      { name: 'Estaci&oacute; Rodalies', a: ['07:38'], b: ['09:38'], c: ['10:38'] },
    ];
    return buildMaresmeHtml({
      firstOriginName: reversed ? 'Hospital' : 'Estaci&oacute; Rodalies',
      columns: reversed ? [...cols12, ...cols11] : [...cols11, ...cols12],
    });
  };

  const scraped = await scrapeSeasons(current, [], fakeFetch);
  assert.equal(scraped.error, undefined);
  assert.equal(fetchedUrls.length, 16, 'fetches 8 lines x 2 seasons');
  assert.deepEqual(scraped.orders['winter L8'], ['12', '11'], 'L8 table order detected as 12 then 11');
  assert.deepEqual(
    scraped.seasons.winter['8'].directionIndexOrder,
    ['11', '12'],
    'preserves existing directionIndexOrder even when table order is reversed'
  );

  // diffAgainstShipped: identical -> empty
  const shippedCopy = JSON.parse(JSON.stringify(scraped.seasons));
  assert.deepEqual(diffAgainstShipped(shippedCopy, scraped.seasons), []);

  // Mutate shippedCopy to exercise every diff branch
  delete shippedCopy.winter['8']; // missing line
  delete shippedCopy.summer['7'].directions['12']; // missing direction
  shippedCopy.winter['1'].directions['11'].schedules.weekday = ['07:00', '07:30']; // schedule diff
  shippedCopy.winter['2'].directions['11'].dayStopTravelSec.weekday['102'] = 999; // offset diff
  shippedCopy.winter['3'].directions['11'].dayTrips.weekday = []; // trip count diff
  shippedCopy.winter['4'].directions['11'].dayTrips.weekday[0].s[1] += 60; // trip time diff

  const diffs = diffAgainstShipped(shippedCopy, scraped.seasons);
  assert.ok(diffs.some((d) => d.season === 'winter' && d.line === 8 && d.field === 'line'));
  assert.ok(diffs.some((d) => d.season === 'summer' && d.line === 7 && d.dir === '12' && d.field === 'direction'));
  assert.ok(diffs.some((d) => d.season === 'winter' && d.line === 1 && d.field === 'schedules'));
  assert.ok(diffs.some((d) => d.season === 'winter' && d.line === 2 && d.field === 'dayStopTravelSec'));
  assert.ok(diffs.some((d) => d.season === 'winter' && d.line === 3 && d.field === 'dayTrips' && d.diff.includes('trip count')));
  assert.ok(diffs.some((d) => d.season === 'winter' && d.line === 4 && d.field === 'dayTrips' && d.diff.includes('trip stop times differ')));

  // scrapeSeasons error propagation on unmappable page
  const failed = await scrapeSeasons(current, [], async () => '<html><body>bad page</body></html>');
  assert.match(failed.error, /^L1 winter:/);

  console.log('  ✓ scrape_maresme_timetables: entities, HTML parsing, buildSeason, diffs, and offline scrapeSeasons');
}

run().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
