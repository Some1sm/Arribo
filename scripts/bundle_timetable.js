#!/usr/bin/env node
/**
 * Cuts one operator out of a GTFS file, by the prefix of its ids, into a small
 * zip that the server falls back on when the operator's own file comes without
 * its lines (`bundle` of a source, app/timetableguard.go).
 *
 *   node scripts/bundle_timetable.js atm.zip SAB_ src/data/gtfs/moventis_sarbus.zip
 *
 * stop_times and shapes are read line by line as text: the ATM's file has
 * 250 MB of them.
 */
'use strict';
const fs = require('node:fs');
const zlib = require('node:zlib');
const { zipEntries, splitCsvLine: cells } = require('./lib/gtfsZipCsv');

/** A zip with every date at 1980-01-01, so that the same data gives the same bytes. */
function pack(files) {
  const local = [], central = [];
  let offset = 0;
  for (const [name, text] of files) {
    const raw = Buffer.from(text), data = zlib.deflateRawSync(raw, { level: 9 }), id = Buffer.from(name);
    const head = Buffer.alloc(26);
    head.writeUInt16LE(20, 0);
    head.writeUInt16LE(0x0800, 2); // names in UTF-8
    head.writeUInt16LE(8, 4);
    head.writeUInt16LE(0x21, 8);
    head.writeUInt32LE(zlib.crc32(raw), 10);
    head.writeUInt32LE(data.length, 14);
    head.writeUInt32LE(raw.length, 18);
    head.writeUInt16LE(id.length, 22);
    const tail = Buffer.alloc(14);
    tail.writeUInt32LE(offset, 10);
    local.push(Buffer.from('PK\x03\x04'), head, id, data);
    central.push(Buffer.from('PK\x01\x02\x14\x00'), head, tail, id);
    offset += 30 + id.length + data.length;
  }
  const list = Buffer.concat(central), end = Buffer.alloc(22);
  end.write('PK\x05\x06', 0, 'latin1');
  end.writeUInt16LE(files.length, 8);
  end.writeUInt16LE(files.length, 10);
  end.writeUInt32LE(list.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...local, list, end]);
}

/** The header and the lines that have one of the ids in the given column. */
function pick(buffer, column, wanted) {
  const nl = buffer.indexOf(10);
  const header = buffer.toString('utf8', 0, nl).replace(/^\uFEFF/, '').trim();
  const index = cells(header).indexOf(column);
  if (index < 0) throw new Error(`no column ${column}`);
  const out = [header];
  for (let at = nl + 1; at < buffer.length;) {
    let stop = buffer.indexOf(10, at);
    if (stop < 0) stop = buffer.length;
    const line = buffer.toString('utf8', at, stop).trimEnd();
    if (line && wanted(cells(line)[index] ?? '')) out.push(line);
    at = stop + 1;
  }
  return out;
}

function values(lines, column) {
  const index = cells(lines[0]).indexOf(column);
  return new Set(index < 0 ? [] : lines.slice(1).map((l) => cells(l)[index]).filter(Boolean));
}

function bundle(source, prefix) {
  const files = zipEntries(source);
  const has = (name) => files.names.includes(name);
  const read = (name) => files.read(name);
  const mine = (id) => id.startsWith(prefix);
  const routes = pick(read('routes.txt'), 'route_id', mine);
  if (routes.length < 2) throw new Error(`no route starts with ${prefix}`);
  const routeIds = values(routes, 'route_id'), agencies = values(routes, 'agency_id');
  const trips = pick(read('trips.txt'), 'route_id', (id) => routeIds.has(id));
  const tripIds = values(trips, 'trip_id'), services = values(trips, 'service_id'), shapes = values(trips, 'shape_id');
  const times = pick(read('stop_times.txt'), 'trip_id', (id) => tripIds.has(id));
  const stopIds = values(times, 'stop_id');
  const out = [
    ['agency.txt', pick(read('agency.txt'), 'agency_id', (id) => agencies.has(id))],
    ['routes.txt', routes],
    ['trips.txt', trips],
    ['stops.txt', pick(read('stops.txt'), 'stop_id', (id) => stopIds.has(id))],
    ['stop_times.txt', times],
  ];
  for (const name of ['calendar.txt', 'calendar_dates.txt']) {
    if (has(name)) out.push([name, pick(read(name), 'service_id', (id) => services.has(id))]);
  }
  if (has('frequencies.txt')) out.push(['frequencies.txt', pick(read('frequencies.txt'), 'trip_id', (id) => tripIds.has(id))]);
  if (has('shapes.txt') && shapes.size) out.push(['shapes.txt', pick(read('shapes.txt'), 'shape_id', (id) => shapes.has(id))]);
  return out.map(([name, lines]) => [name, lines.join('\n') + '\n']);
}

module.exports = { bundle, pack };

if (require.main === module) {
  const [from, prefix, to] = process.argv.slice(2);
  if (!from || !prefix || !to) {
    console.error('usage: bundle_timetable.js <gtfs.zip> <id prefix> <out.zip>');
    process.exit(2);
  }
  const files = bundle(fs.readFileSync(from), prefix);
  const zip = pack(files);
  fs.writeFileSync(to, zip);
  console.log(files.map(([name, text]) => `${name} ${text.split('\n').length - 2}`).join(', '), `-> ${to}, ${zip.length} bytes`);
}
