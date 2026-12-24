#!/usr/bin/env node
/**
 * scripts/stop_access.js
 *
 * Which stops and stations one can use without steps, for the operators whose
 * timetable does not say it (today all but Renfe): src/data/stop_access.json, read
 * by the planner (app/stepfree.go).
 *
 * It is what people wrote on OpenStreetMap (ODbL, `wheelchair=yes|limited|no`), from
 * the open files of Overture Maps. A station takes it from the station with the same
 * name; a bus stop from the stop at the same place. What nobody wrote stays unknown.
 *
 * USAGE
 *   node scripts/stop_access.js --release 2026-12-16.0 --map /tmp/transit.json   # the map's stops, once
 *   node scripts/stop_access.js --gtfs data/gtfs --map /tmp/transit.json
 *   (DUCKDB=path/to/duckdb when it is not in PATH; nix shell nixpkgs#duckdb)
 */

'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const { DatabaseSync } = require('node:sqlite');
const { dataFileText } = require('./lib/dataJson');

const OUT = path.join(__dirname, '..', 'src', 'data', 'stop_access.json');
const STATION_M = 300; // between a platform and the middle of its station, on the map
const PLATFORM_M = 80;
const BUS_M = 12; // further it may be the stop across the street
const BUS_STATION_M = 120;
const SAYS = { yes: 'yes', designated: 'yes', limited: 'partly', no: 'no' };

const metres = (a, b) => Math.hypot((b.lon - a.lon) * Math.cos((a.lat * Math.PI) / 180), b.lat - a.lat) * 111195;

/** Takes the stops and stations of Catalonia out of a release of Overture Maps. */
function fetchMap(release, out) {
  if (!/^\d{4}-\d\d-\d\d\.\d+$/.test(release)) throw new Error(`${release} is no release of Overture Maps`);
  const sql = `INSTALL httpfs; LOAD httpfs; INSTALL spatial; LOAD spatial; SET s3_region = 'us-west-2';
    COPY (SELECT class, names.primary AS name, round(ST_Y(ST_Centroid(geometry)), 6) AS lat, round(ST_X(ST_Centroid(geometry)), 6) AS lon, source_tags['wheelchair'] AS wheelchair,
        coalesce(source_tags['operator'], '') LIKE 'Transports Metropolitans%' AS tmb
      FROM read_parquet('s3://overturemaps-us-west-2/release/${release}/theme=base/type=infrastructure/*', hive_partitioning = 0)
      WHERE bbox.xmin > 0.1 AND bbox.xmax < 3.4 AND bbox.ymin > 40.4 AND bbox.ymax < 42.95 AND subtype = 'transit' AND sources[1].dataset = 'OpenStreetMap'
        AND class IN ('subway_station', 'railway_station', 'railway_halt', 'platform', 'stop_position', 'bus_stop', 'bus_station')
      ORDER BY lat, lon) TO '${out.replace(/'/g, "''")}' (FORMAT json, ARRAY true);`;
  execFileSync(process.env.DUCKDB || 'duckdb', ['-c', sql], { stdio: ['ignore', 'inherit', 'inherit'] });
}

const LITTLE = new Set(['de', 'la', 'el', 'l', 'd', 'les', 'els', 'del', 'i', 'placa', 'pl', 'estacio', 'metro', 'fgc', 'tram', 'barcelona', 'rodalies']);
/** The words of a name that tell it from others. */
function words(name) {
  const all = String(name || '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  const telling = all.filter((w) => !LITTLE.has(w));
  return new Set(telling.length ? telling : all);
}
/** Whether two names are of the same place: all the words of the shorter one are in the other. */
function same(a, b) {
  const [few, many] = a.size <= b.size ? [a, b] : [b, a];
  return few.size > 0 && [...few].every((w) => many.has(w));
}

const [TRAM, TRAIN] = [1, 2];
/** The stops whose operator says nothing, and whether trams (1), or trains and the metro (2) call there. */
function readStops(dir) {
  const stops = [];
  for (const file of fs.readdirSync(dir).filter((f) => f.endsWith('.db')).sort()) {
    const db = new DatabaseSync(path.join(dir, file), { readOnly: true });
    for (const s of db.prepare(`SELECT s.stop_id AS id, s.name, s.lat, s.lon, MAX(CASE r.route_type WHEN 3 THEN 0 WHEN 0 THEN 1 ELSE 2 END) AS rail FROM stops s
      JOIN stop_times st ON st.stop_id = s.stop_id JOIN trips t ON t.trip_id = st.trip_id JOIN routes r ON r.route_id = t.route_id
      WHERE s.wheelchair IS NULL OR s.wheelchair = 0 GROUP BY s.stop_id`).all()) stops.push({ ...s, agency: file.slice(0, -3) });
    db.close();
  }
  const seasons = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'src', 'data', 'mataro_schedules.seasons.json'), 'utf8'));
  const city = new Map();
  for (const line of Object.values(seasons.seasons.winter)) {
    for (const direction of Object.values(line.directions)) for (const s of direction.stops) city.set(s.id, { ...s, id: String(s.id), agency: 'mataro', rail: 0 });
  }
  return [...stops, ...city.values()].filter((s) => s.lat && s.lon);
}

const STATIONS = new Set(['subway_station', 'railway_station', 'railway_halt']);

function match(stop, near) {
  const name = words(stop.name);
  const at = near.map((p) => ({ p, m: metres(stop, p) })).sort((a, b) => a.m - b.m);
  const named = (classes, within) => at.filter(({ p, m }) => classes.has(p.class) && m <= within && same(name, p.words));
  if (!stop.rail) {
    const here = at.find(({ p, m }) => p.class === 'bus_stop' && m <= BUS_M);
    const station = named(new Set(['bus_station']), BUS_STATION_M)[0];
    return SAYS[here?.p.wheelchair] ?? SAYS[station?.p.wheelchair];
  }
  // Trams stop in the street, and two operators have stations with one name side by side.
  const station = stop.rail === TRAIN ? named(STATIONS, STATION_M).find(({ p }) => p.class !== 'subway_station' || p.tmb === (stop.agency === 'tmb')) : null;
  if (SAYS[station?.p.wheelchair]) return SAYS[station.p.wheelchair];
  if (station) return undefined; // its platforms may be level and the way to them not
  const said = new Set(named(new Set(['platform', 'stop_position']), PLATFORM_M).map(({ p }) => SAYS[p.wheelchair]).filter(Boolean));
  return said.size === 1 ? [...said][0] : undefined;
}

function main() {
  const arg = (name) => { const i = process.argv.indexOf(`--${name}`); return i < 0 ? null : process.argv[i + 1]; };
  if (!arg('map') || !(arg('gtfs') || arg('release'))) throw new Error('--map <file> is needed, and --release <name> or --gtfs <folder with the imported timetables>');
  if (arg('release')) fetchMap(arg('release'), path.resolve(arg('map')));
  if (!arg('gtfs')) return;
  const cells = new Map();
  const cell = (lat, lon) => `${Math.floor(lat * 200)},${Math.floor(lon * 200)}`;
  for (const p of JSON.parse(fs.readFileSync(arg('map'), 'utf8'))) {
    p.words = words(p.name);
    const key = cell(p.lat, p.lon);
    if (!cells.has(key)) cells.set(key, []);
    cells.get(key).push(p);
  }
  const found = {};
  const count = {};
  for (const s of readStops(arg('gtfs'))) {
    const near = [];
    for (const y of [-1, 0, 1]) for (const x of [-1, 0, 1]) near.push(...(cells.get(cell(s.lat + y / 200, s.lon + x / 200)) ?? []));
    const says = match(s, near) ?? 'unknown';
    const c = (count[`${s.agency} ${s.rail === TRAIN ? 'train' : s.rail === TRAM ? 'tram' : 'bus'}`] ??= { yes: 0, partly: 0, no: 0, unknown: 0 });
    c[says]++;
    if (says !== 'unknown') ((found[s.agency] ??= { yes: [], partly: [], no: [] })[says]).push(s.id);
  }
  for (const agency of Object.values(found)) for (const list of Object.values(agency)) list.sort();
  fs.writeFileSync(OUT, dataFileText({
    about: 'Stops and stations that can be used without steps, partly or not, by operator and stop id, where the operator\'s timetable does not say it',
    source: 'OpenStreetMap contributors (ODbL), by way of the Overture Maps Foundation',
    stops: found,
  }));
  console.table(count);
}

try {
  main();
} catch (err) {
  console.error(err.message);
  process.exitCode = 1;
}
