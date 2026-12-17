'use strict';
/**
 * Shared zero-dependency ZIP central-directory reader and GTFS CSV parser
 * for Node import scripts (import_atm_fares.js, import_gencat_moventis.js,
 * gtfs_import.js).
 */

const zlib = require('node:zlib');

// ---- ZIP reader (minimal central-directory reader, zero deps) --------------

/**
 * Parses the central directory of a ZIP buffer and returns `{ names, read }`.
 * Supports stored (method 0) and raw-deflate (method 8) entries.
 *
 * @param {Buffer} buf
 * @returns {{ names: string[], read: (name: string) => Buffer | null }}
 */
function zipEntries(buf) {
  let eocd = -1;
  for (let i = buf.length - 22; i >= Math.max(0, buf.length - 65557); i--) {
    if (buf.readUInt32LE(i) === 0x06054b50) { eocd = i; break; }
  }
  if (eocd < 0) throw new Error('not a ZIP file (no end-of-central-directory record)');
  const count = buf.readUInt16LE(eocd + 10);
  let p = buf.readUInt32LE(eocd + 16);
  const out = new Map();
  for (let n = 0; n < count; n++) {
    if (buf.readUInt32LE(p) !== 0x02014b50) throw new Error('bad ZIP central directory');
    const method = buf.readUInt16LE(p + 10);
    const csize = buf.readUInt32LE(p + 20);
    const nameLen = buf.readUInt16LE(p + 28);
    const extraLen = buf.readUInt16LE(p + 30);
    const commentLen = buf.readUInt16LE(p + 32);
    const local = buf.readUInt32LE(p + 42);
    const name = buf.toString('utf8', p + 46, p + 46 + nameLen);
    out.set(name, { method, csize, local });
    p += 46 + nameLen + extraLen + commentLen;
  }
  return {
    names: [...out.keys()],
    read(name) {
      const e = out.get(name);
      if (!e) return null;
      const nl = buf.readUInt16LE(e.local + 26);
      const el = buf.readUInt16LE(e.local + 28);
      const start = e.local + 30 + nl + el;
      const raw = buf.subarray(start, start + e.csize);
      if (e.method === 0) return Buffer.from(raw);
      if (e.method === 8) return zlib.inflateRawSync(raw);
      throw new Error(`${name}: unsupported ZIP compression method ${e.method}`);
    },
  };
}

// ---- CSV (defensive: trims BOM, header names, and values) ------------------

/**
 * Splits a single CSV line into trimmed cells, handling quoted fields and
 * doubled-quote escapes (`""`) with a fast path for unquoted lines.
 *
 * @param {string} line
 * @returns {string[]}
 */
function splitCsvLine(line) {
  if (!line.includes('"')) return line.split(',').map((s) => s.trim());
  const out = [];
  let cur = '';
  let q = false;
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (q) {
      if (c === '"') {
        if (line[i + 1] === '"') { cur += '"'; i++; } else q = false;
      } else cur += c;
    } else if (c === '"') q = true;
    else if (c === ',') { out.push(cur.trim()); cur = ''; } else cur += c;
  }
  out.push(cur.trim());
  return out;
}

/**
 * Calls `fn(row)` for every data row of a GTFS CSV buffer.
 * Strips a leading UTF-8 BOM, handles CRLF/LF endings, skips blank lines,
 * trims header names and values, and defaults missing trailing cells to `''`.
 *
 * @param {Buffer} buf
 * @param {(row: Record<string, string>) => void} fn
 */
function eachRow(buf, fn) {
  let text = buf.toString('utf8');
  if (text.charCodeAt(0) === 0xfeff) text = text.slice(1);
  let pos = 0;
  let header = null;
  while (pos < text.length) {
    let nl = text.indexOf('\n', pos);
    if (nl < 0) nl = text.length;
    const line = text.slice(pos, nl).replace(/\r$/, '');
    pos = nl + 1;
    if (!line) continue;
    const cells = splitCsvLine(line);
    if (!header) { header = cells; continue; }
    const row = {};
    for (let i = 0; i < header.length; i++) row[header[i]] = cells[i] === undefined ? '' : cells[i];
    fn(row);
  }
}

/**
 * Reads a named CSV entry from a `zipEntries()` reader and returns all rows.
 *
 * @param {{ read: (name: string) => Buffer | null }} zip
 * @param {string} name
 * @returns {Array<Record<string, string>>}
 */
function readCsv(zip, name) {
  const buf = zip.read(name);
  if (!buf) throw new Error(`missing ${name} in GTFS zip`);
  const rows = [];
  eachRow(buf, (row) => rows.push(row));
  return rows;
}

module.exports = { zipEntries, splitCsvLine, eachRow, readCsv };
