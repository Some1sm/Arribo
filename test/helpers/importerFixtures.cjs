'use strict';

/**
 * test/helpers/importerFixtures.cjs
 *
 * Shared zero-dependency offline fixture builders for importer unit tests:
 *  - buildZip: minimal synthetic ZIP archive builder (stored or raw-deflated)
 *  - createTempGtfsDir / withTempGtfsDir: temporary GTFS feed directory helpers
 *  - buildMaresmeHtml: synthetic maresme.net timetable HTML page builder
 */

const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zlib = require('node:zlib');

/**
 * Builds a minimal synthetic ZIP archive from an array of entries:
 * `{ name: string, content: string | Buffer, method?: number }`.
 * Method defaults to 0 (stored); pass 8 for raw deflate.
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

/**
 * Convenience wrapper around buildZip taking a plain `{ [filename]: content }` map.
 * Entries with `null` or `undefined` content are omitted so tests can easily
 * drop individual files via `{ ...baseFiles, 'fare_products.txt': null }`.
 */
function buildZipFromFiles(files, method = 0) {
  const entries = [];
  for (const [name, content] of Object.entries(files)) {
    if (content === null || content === undefined) continue;
    entries.push({ name, content, method });
  }
  return buildZip(entries);
}

/**
 * Creates a temporary directory under os.tmpdir() populated with the given
 * `{ [relativeName]: string | Buffer }` map. Entries with `null` or `undefined`
 * values are skipped. Returns `{ dir, cleanup }`; callers should invoke
 * `cleanup()` in a `finally` block.
 */
function createTempGtfsDir(files = {}, prefix = 'arribo-gtfs-test-') {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  for (const [name, content] of Object.entries(files)) {
    if (content === null || content === undefined) continue;
    const target = path.join(dir, name);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    if (Buffer.isBuffer(content)) fs.writeFileSync(target, content);
    else fs.writeFileSync(target, String(content), 'utf8');
  }
  const cleanup = () => {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 3, retryDelay: 100 });
  };
  return { dir, cleanup };
}

/**
 * Async helper that creates a temporary GTFS feed directory, runs `fn(dir)`,
 * and always removes the directory in a `finally` block.
 */
async function withTempGtfsDir(files, fn, prefix = 'arribo-gtfs-test-') {
  const { dir, cleanup } = createTempGtfsDir(files, prefix);
  try {
    return await fn(dir);
  } finally {
    cleanup();
  }
}

/**
 * Builds a synthetic maresme.net timetable HTML page compatible with
 * scripts/scrape_maresme_timetables.js.
 *
 * @param {object} opts
 * @param {string|null} [opts.firstOriginName] - Origin stop name in the table header cell.
 * @param {Array<{
 *   col?: string,
 *   name?: string,
 *   side?: 'l'|'r',
 *   a?: string[],
 *   b?: string[],
 *   c?: string[]
 * }>} [opts.columns] - Ordered stop columns (0-based index padded to 2 digits if `col` omitted).
 * @param {string} [opts.extraRowsHtml] - Optional raw `<tr>...</tr>` HTML appended to the table.
 * @returns {string}
 */
function buildMaresmeHtml({ firstOriginName = null, columns = [], extraRowsHtml = '' } = {}) {
  const headerHtml = firstOriginName !== null
    ? `<tr><td colspan="2" class="tc"><select name="dia"><option>Feiners</option></select></td><td colspan="4">${firstOriginName}</td></tr>`
    : '';

  const rowsHtml = columns.map((col, idx) => {
    const colId = col.col !== undefined ? String(col.col).padStart(2, '0') : String(idx).padStart(2, '0');
    const selectTag = `<select name="s${colId}"><option>--</option></select>`;
    if (!col.name) {
      return `<tr><td>${selectTag}</td></tr>`;
    }
    if (col.side === 'r') {
      return `<tr><td class="nr">${col.name}</td><td>${selectTag}</td></tr>`;
    }
    return `<tr><td>${selectTag}</td><td class="nl">${col.name}</td></tr>`;
  }).join('\n');

  const scriptLines = [];
  columns.forEach((col, idx) => {
    const colId = col.col !== undefined ? String(col.col).padStart(2, '0') : String(idx).padStart(2, '0');
    for (const slot of ['a', 'b', 'c']) {
      if (Array.isArray(col[slot])) {
        const items = col[slot].map((v) => `'${v}'`).join(',');
        scriptLines.push(`s${colId}${slot} = new Array(${items});`);
      }
    }
  });

  return [
    '<!DOCTYPE html>',
    '<html><head><meta charset="iso-8859-1"><script>',
    ...scriptLines,
    '</script></head><body><table>',
    headerHtml,
    rowsHtml,
    extraRowsHtml,
    '</table></body></html>',
  ].join('\n');
}

module.exports = {
  buildZip,
  buildZipFromFiles,
  createTempGtfsDir,
  withTempGtfsDir,
  buildMaresmeHtml,
};
