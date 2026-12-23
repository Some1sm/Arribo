/**
 * scripts/ld_rail_shapes.js
 *
 * Renfe publishes no paths for its long-distance trains. This finds the way
 * along the railway between each pair of stations they call at one after the
 * other, for the trains that serve Catalonia, and writes
 * src/data/renfe_ld_shapes.json, which the server reads (app/roadshapes.go).
 *
 * The tracks are OpenStreetMap's (ODbL), read through Overpass in 2 degree
 * squares, one request every 5 seconds. AVE, Avant and Euromed take the
 * high-speed track where there is one; the other trains keep off it.
 *
 * USAGE
 *   node scripts/ld_rail_shapes.js [--zip google_transit.zip] [--cache dir]
 */

'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { dataFileText } = require('./lib/dataJson');
const { zipEntries, readCsv } = require('./lib/gtfsZipCsv');
const { encode, meters, simplify } = require('./road_shapes');

const OUT = path.join(__dirname, '..', 'src', 'data', 'renfe_ld_shapes.json');
const ZIP = 'https://ssl.renfe.com/gtransit/Fichero_AV_LD/google_transit.zip';
const OVERPASS = process.env.OVERPASS_URL || 'https://overpass-api.de/api/interpreter';
const TILE = 2; // degrees
const AROUND = 0.4; // a track strays this far from the straight line
const STATION_M = 600; // the platforms are this near a station's point
const SIMPLIFY_M = 25;
const GAP_M = 15; // a loose end this near another track joins it
const PAUSE_MS = 5000;
const CATALONIA = { minLat: 40.5, maxLat: 42.9, minLon: 0.15, maxLon: 3.4 };
const ARAGON = new Set(['78301', '78302', '71207', '71208']); // inside that box (app/renfeldprep.go)
// How much longer a metre of the other kind of track counts.
const PENALTY = { fast: { high: 1, other: 2.5 }, classic: { high: 4, other: 1 }, any: { high: 1, other: 1 } };

const keyOf = (a, b) => (a < b ? `${a}|${b}` : `${b}|${a}`);
const inCatalonia = (s) => !ARAGON.has(s.id) && s.lat >= CATALONIA.minLat && s.lat <= CATALONIA.maxLat
  && s.lon >= CATALONIA.minLon && s.lon <= CATALONIA.maxLon;

/** The pairs of stations to join: { from, to, profile }. `rows` are the GTFS tables. */
function stationPairs({ routes, trips, stops, stopTimes }) {
  const place = new Map(stops.map((s) => [s.stop_id, {
    id: s.stop_id, lat: Math.round(Number(s.stop_lat) * 1e5) / 1e5, lon: Math.round(Number(s.stop_lon) * 1e5) / 1e5,
  }]));
  const product = new Map(routes.map((r) => [r.route_id, r.route_short_name]));
  const calls = new Map();
  for (const t of stopTimes) {
    if (!calls.has(t.trip_id)) calls.set(t.trip_id, []);
    calls.get(t.trip_id).push(t);
  }
  const pairs = new Map();
  for (const trip of trips) {
    const at = (calls.get(trip.trip_id) || []).sort((a, b) => a.stop_sequence - b.stop_sequence)
      .map((t) => place.get(t.stop_id)).filter(Boolean);
    if (!at.some(inCatalonia)) continue;
    const fast = /^(AVE|AVANT|AVLO)/i.test(product.get(trip.route_id) || '');
    for (let i = 1; i < at.length; i += 1) {
      const key = keyOf(at[i - 1].id, at[i].id);
      const [from, to] = at[i - 1].id < at[i].id ? [at[i - 1], at[i]] : [at[i], at[i - 1]];
      if (!pairs.has(key)) pairs.set(key, { from, to, profile: 'classic' });
      if (fast) pairs.get(key).profile = 'fast';
    }
  }
  return [...pairs.values()];
}

/** The squares of TILE degrees that the straight lines of the pairs come near. */
function tilesFor(pairs) {
  const tiles = new Set();
  for (const { from, to } of pairs) {
    const steps = Math.ceil(Math.max(Math.abs(to.lat - from.lat), Math.abs(to.lon - from.lon)) / 0.2) || 1;
    for (let i = 0; i <= steps; i += 1) {
      const lat = from.lat + ((to.lat - from.lat) * i) / steps;
      const lon = from.lon + ((to.lon - from.lon) * i) / steps;
      for (const dy of [-AROUND, 0, AROUND]) {
        for (const dx of [-AROUND, 0, AROUND]) tiles.add(`${Math.floor((lat + dy) / TILE) * TILE},${Math.floor((lon + dx) / TILE) * TILE}`);
      }
    }
  }
  return [...tiles].sort();
}

/** The tracks as a graph; ways are { high, line: [[lat, lon], ...] }. */
function railGraph(ways) {
  const ids = new Map();
  const points = [];
  const next = [];
  const node = (p) => {
    const k = `${p[0]},${p[1]}`;
    let id = ids.get(k);
    if (id === undefined) {
      id = points.push(p) - 1;
      ids.set(k, id);
      next.push([]);
    }
    return id;
  };
  for (const { high, line } of ways) {
    for (let i = 1; i < line.length; i += 1) {
      const [a, b] = [node(line[i - 1]), node(line[i])];
      const m = meters(line[i - 1], line[i]);
      next[a].push([b, m, high]);
      next[b].push([a, m, high]);
    }
  }
  joinLooseEnds(points, next);
  return { points, next };
}

// Tracks that meet through a way the query leaves out stop a few metres short.
function joinLooseEnds(points, next) {
  const cellOf = (p, dy = 0, dx = 0) => `${Math.round(p[0] * 1000) + dy},${Math.round(p[1] * 1000) + dx}`;
  const near = new Map();
  points.forEach((p, id) => {
    const k = cellOf(p);
    if (!near.has(k)) near.set(k, []);
    near.get(k).push(id);
  });
  const loose = points.map((_, id) => id).filter((id) => next[id].length === 1);
  for (const id of loose) {
    for (const dy of [-1, 0, 1]) {
      for (const dx of [-1, 0, 1]) {
        for (const other of near.get(cellOf(points[id], dy, dx)) || []) {
          const m = meters(points[id], points[other]);
          if (other === id || m > GAP_M || next[id].some(([n]) => n === other)) continue;
          next[id].push([other, m, false]);
          next[other].push([id, m, false]);
        }
      }
    }
  }
}

function push(heap, item) {
  let i = heap.push(item) - 1;
  while (i > 0) {
    const up = (i - 1) >> 1;
    if (heap[up][0] <= item[0]) break;
    heap[i] = heap[up];
    i = up;
  }
  heap[i] = item;
}

function pop(heap) {
  const top = heap[0];
  const last = heap.pop();
  let i = 0;
  while (heap.length) {
    let child = 2 * i + 1;
    if (child >= heap.length) break;
    if (child + 1 < heap.length && heap[child + 1][0] < heap[child][0]) child += 1;
    if (heap[child][0] >= last[0]) break;
    heap[i] = heap[child];
    i = child;
  }
  if (heap.length) heap[i] = last;
  return top;
}

/**
 * The way along the tracks from one station to another, null without a sensible
 * one. Where keeping to the preferred kind of track means a way round the
 * country, any track will do.
 */
function alongRails(graph, from, to, profile) {
  return search(graph, from, to, profile) || search(graph, from, to, 'any');
}

function search({ points, next }, from, to, profile) {
  const cost = new Float64Array(points.length).fill(Infinity);
  const before = new Int32Array(points.length).fill(-1);
  const heap = [];
  const goals = new Set();
  const [a, b] = [[from.lat, from.lon], [to.lat, to.lon]];
  for (let id = 0; id < points.length; id += 1) {
    if (Math.abs(points[id][0] - a[0]) < 0.01 && meters(points[id], a) <= STATION_M) {
      cost[id] = meters(points[id], a) * 3;
      push(heap, [cost[id], id]);
    }
    if (Math.abs(points[id][0] - b[0]) < 0.01 && meters(points[id], b) <= STATION_M) goals.add(id);
  }
  let end = -1;
  while (heap.length && goals.size) {
    const [d, id] = pop(heap);
    if (d > cost[id]) continue;
    if (goals.has(id)) {
      end = id;
      break;
    }
    for (const [other, m, high] of next[id]) {
      const to2 = d + m * PENALTY[profile][high ? 'high' : 'other'];
      if (to2 < cost[other]) {
        cost[other] = to2;
        before[other] = id;
        push(heap, [to2, other]);
      }
    }
  }
  if (end < 0) return null;
  const line = [];
  for (let id = end; id >= 0; id = before[id]) line.unshift(points[id]);
  const long = line.reduce((sum, p, i) => (i ? sum + meters(line[i - 1], p) : 0), 0);
  if (long > meters(a, b) * 1.8 + 5000) return null; // a way round the country is not the way
  return simplify([a, ...line, b], SIMPLIFY_M);
}

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function download(url, options = {}) {
  const res = await fetch(url, { headers: { 'user-agent': 'rail-shapes-script' }, signal: AbortSignal.timeout(300000), ...options });
  if (!res.ok) throw Object.assign(new Error(`${url} answered ${res.status}`), { status: res.status });
  return Buffer.from(await res.arrayBuffer());
}

async function tile(key, cache) {
  const file = cache && path.join(cache, `rail_${key}.json`);
  if (file && fs.existsSync(file)) return JSON.parse(fs.readFileSync(file, 'utf8'));
  const [lat, lon] = key.split(',').map(Number);
  const query = `[out:json][timeout:240];way["railway"="rail"][!"service"](${lat},${lon},${lat + TILE},${lon + TILE});out geom;`;
  let body;
  for (let attempt = 1; !body; attempt += 1) {
    await pause(PAUSE_MS * attempt);
    try {
      body = JSON.parse(await download(OVERPASS, { method: 'POST', body: new URLSearchParams({ data: query }) }));
      if (body.remark) throw new Error(body.remark);
    } catch (err) {
      body = undefined;
      // Overloaded answers pass; a refusal does not.
      if (attempt >= 4 || err.status === 401 || err.status === 403) throw err;
    }
  }
  const ways = body.elements.map((w) => ({
    id: w.id,
    high: w.tags?.highspeed === 'yes',
    line: w.geometry.map((p) => [p.lat, p.lon]),
  }));
  if (file) fs.writeFileSync(file, JSON.stringify(ways));
  return ways;
}

async function main() {
  const arg = (name) => (process.argv.includes(name) ? process.argv[process.argv.indexOf(name) + 1] : null);
  const zip = zipEntries(arg('--zip') ? fs.readFileSync(arg('--zip')) : await download(ZIP));
  const table = (name) => readCsv(zip, name);
  const pairs = stationPairs({
    routes: table('routes.txt'), trips: table('trips.txt'), stops: table('stops.txt'), stopTimes: table('stop_times.txt'),
  });
  const cache = arg('--cache');
  if (cache) fs.mkdirSync(cache, { recursive: true });
  const keys = tilesFor(pairs);
  console.log(`${pairs.length} pairs of stations, ${keys.length} squares of track`);
  const ways = new Map();
  for (const key of keys) {
    for (const w of await tile(key, cache)) ways.set(w.id, w);
    console.log(`  ${key}: ${ways.size} ways so far`);
  }
  const graph = railGraph([...ways.values()]);
  const segments = [];
  for (const { from, to, profile } of pairs) {
    const line = alongRails(graph, from, to, profile);
    if (line) segments.push({ from: [from.lat, from.lon], to: [to.lat, to.lon], path: encode(line) });
    else console.log(`  no way along the rails: ${from.id} - ${to.id} (${profile})`);
  }
  segments.sort((a, b) => a.from[0] - b.from[0] || a.from[1] - b.from[1] || a.to[0] - b.to[0] || a.to[1] - b.to[1]);
  fs.writeFileSync(OUT, dataFileText({
    _comment: 'Railway between the stations of Renfe\'s long-distance trains, good both ways. Computed by scripts/ld_rail_shapes.js (Overpass), not confirmed by Renfe. `path` is an encoded polyline of [lat, lon].',
    attribution: '© OpenStreetMap contributors',
    license: 'ODbL-1.0',
    segments,
  }));
  console.log(`${segments.length} of ${pairs.length} pairs in ${path.relative(process.cwd(), OUT)}`);
}

module.exports = { alongRails, railGraph, stationPairs, tilesFor };

if (require.main === module) {
  main().catch((err) => {
    console.error(err.message);
    process.exit(1);
  });
}
