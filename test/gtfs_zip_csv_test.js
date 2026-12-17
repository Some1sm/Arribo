'use strict';

/**
 * test/gtfs_zip_csv_test.js
 *
 * Unit tests for scripts/lib/gtfsZipCsv.js (shared ZIP central-directory reader
 * and GTFS CSV parser) and the preserved re-exports on the import scripts.
 */

const assert = require('node:assert/strict');
const zlib = require('node:zlib');
const { zipEntries, splitCsvLine, eachRow, readCsv } = require('../scripts/lib/gtfsZipCsv');
const gencatImporter = require('../scripts/import_gencat_moventis');
const gtfsImporter = require('../scripts/gtfs_import');

/**
 * Builds a minimal synthetic ZIP archive from an array of entries:
 * `{ name: string, content: string | Buffer, method?: number }`.
 */
function buildZip(entries) {
  const localParts = [];
  const cdParts = [];
  let offset = 0;

  for (const entry of entries) {
    const method = entry.method === undefined ? 0 : entry.method;
    const raw = Buffer.isBuffer(entry.content) ? entry.content : Buffer.from(entry.content, 'utf8');
    const data = method === 8 ? zlib.deflateRawSync(raw) : raw;
    const nameBuf = Buffer.from(entry.name, 'utf8');

    const lh = Buffer.alloc(30);
    lh.writeUInt32LE(0x04034b50, 0);
    lh.writeUInt16LE(method, 8);
    lh.writeUInt32LE(data.length, 18);
    lh.writeUInt32LE(raw.length, 22);
    lh.writeUInt16LE(nameBuf.length, 26);

    const ch = Buffer.alloc(46);
    ch.writeUInt32LE(0x02014b50, 0);
    ch.writeUInt16LE(method, 10);
    ch.writeUInt32LE(data.length, 20);
    ch.writeUInt32LE(raw.length, 24);
    ch.writeUInt16LE(nameBuf.length, 28);
    ch.writeUInt32LE(offset, 42);

    const localChunk = Buffer.concat([lh, nameBuf, data]);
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

// 1. ZIP reading: stored (0) and deflated (8) entries, names list, missing entries
{
  const archive = buildZip([
    { name: 'stored.txt', content: 'plain stored payload', method: 0 },
    { name: 'deflated.txt', content: 'compressed payload repeated '.repeat(20), method: 8 },
  ]);
  const zip = zipEntries(archive);
  assert.deepEqual(zip.names, ['stored.txt', 'deflated.txt'], 'zipEntries exposes entry names');
  assert.equal(zip.read('stored.txt').toString('utf8'), 'plain stored payload', 'reads stored entry');
  assert.equal(
    zip.read('deflated.txt').toString('utf8'),
    'compressed payload repeated '.repeat(20),
    'reads deflated entry'
  );
  assert.equal(zip.read('missing.txt'), null, 'returns null for absent entry');
}

// 2. ZIP error handling: invalid EOCD, corrupt central directory, unsupported method
{
  assert.throws(
    () => zipEntries(Buffer.from('not a zip file at all')),
    /not a ZIP file/i,
    'throws on missing EOCD record'
  );

  const badCd = buildZip([{ name: 'a.txt', content: 'hi', method: 0 }]);
  const cdOffset = badCd.readUInt32LE(badCd.length - 6);
  badCd.writeUInt32LE(0xdeadbeef, cdOffset);
  assert.throws(
    () => zipEntries(badCd),
    /bad ZIP central directory/i,
    'throws on corrupt central directory signature'
  );

  const unsupported = buildZip([{ name: 'b.txt', content: 'hi', method: 12 }]);
  const zip = zipEntries(unsupported);
  assert.throws(
    () => zip.read('b.txt'),
    /b\.txt: unsupported ZIP compression method 12/,
    'throws on unsupported ZIP compression method'
  );
}

// 3. splitCsvLine: fast path, trimming, quoted commas, escaped quotes, empty cells
{
  assert.deepEqual(splitCsvLine('a, b ,c'), ['a', 'b', 'c'], 'unquoted fast path trims cells');
  assert.deepEqual(splitCsvLine('a,,c,'), ['a', '', 'c', ''], 'preserves empty and trailing cells');
  assert.deepEqual(
    splitCsvLine('1,"Mataró, Centre","Pl. ""Les Tereses""", 41.54 '),
    ['1', 'Mataró, Centre', 'Pl. "Les Tereses"', '41.54'],
    'handles quoted commas and escaped quotes'
  );
  assert.deepEqual(
    splitCsvLine('"  spaced  ","" , , "x,y"'),
    ['spaced', '', '', 'x,y'],
    'trims quoted cells and empty quoted cells'
  );
  assert.deepEqual(splitCsvLine(''), [''], 'empty line returns single empty cell');
}

// 4. eachRow & readCsv: UTF-8 BOM, CRLF, blank lines, short rows, missing entry error
{
  const csvText =
    '\ufeff stop_id , stop_name , stop_desc \r\n' +
    '\r\n' +
    'S1,"Pl. Santa Anna, 1","Note ""A"""\r\n' +
    'S2,Rodalies\r\n' +
    '\n' +
    'S3,Port,Extra,Ignored\n';
  const buf = Buffer.from(csvText, 'utf8');

  const expected = [
    { stop_id: 'S1', stop_name: 'Pl. Santa Anna, 1', stop_desc: 'Note "A"' },
    { stop_id: 'S2', stop_name: 'Rodalies', stop_desc: '' },
    { stop_id: 'S3', stop_name: 'Port', stop_desc: 'Extra' },
  ];

  const collected = [];
  eachRow(buf, (row) => collected.push(row));
  assert.deepEqual(collected, expected, 'eachRow strips BOM, trims CRLF/headers/values, skips blanks, defaults short rows');

  const zip = zipEntries(buildZip([{ name: 'stops.txt', content: buf, method: 8 }]));
  assert.deepEqual(readCsv(zip, 'stops.txt'), expected, 'readCsv parses named ZIP entry via eachRow');
  assert.throws(
    () => readCsv(zip, 'routes.txt'),
    /missing routes\.txt in GTFS zip/,
    'readCsv throws missing <name> in GTFS zip when absent'
  );
}

// 5. Preserved re-exports on existing import scripts
{
  assert.equal(gencatImporter.zipEntries, zipEntries, 'import_gencat_moventis re-exports shared zipEntries');
  assert.equal(gencatImporter.eachRow, eachRow, 'import_gencat_moventis re-exports shared eachRow');
  assert.equal(gtfsImporter.parseCsvLine, splitCsvLine, 'gtfs_import re-exports shared splitCsvLine as parseCsvLine');
}

console.log('  ✓ gtfsZipCsv: ZIP reader, CSV line/row parsers, and script re-exports');
