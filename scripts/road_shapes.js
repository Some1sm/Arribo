/**
 * scripts/road_shapes.js
 *
 * Works out the road between stops for the bus lines whose operator publishes
 * no path, so the maps do not join them with straight lines. The result is
 * src/data/road_shapes.json, which the server reads (app/roadshapes.go); it
 * never asks a routing service itself.
 *
 * It asks a running Arribo server which lines are still drawn from stop to stop
 * (`fromStops` in /api/network/rail-routes) and adds what is missing. With
 * --gtfs it also looks for jumps inside the published paths of the imported
 * timetables, and with --off-path for the stops that a published path misses
 * (app/pathfill.go leads it there). What the file already holds stays.
 *
 * The roads are OpenStreetMap's (ODbL), routed for a car by OSRM: the way a bus
 * most likely takes, not one the operator has confirmed. The site says so.
 *
 * USAGE
 *   node scripts/road_shapes.js --server http://localhost:3000 [--gtfs data/gtfs]
 *   node scripts/road_shapes.js --server http://localhost:3000 --off-path [--lines cache.json]
 *     (asks for every line; --lines keeps the answers. --dry only lists the stops)
 *   OSRM_URL=http://localhost:5000 node scripts/road_shapes.js ...   # own router
 */

'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { dataFileText } = require('./lib/dataJson');
const { cachedServerLines } = require('./lib/serverLines');

const OUT = path.join(__dirname, '..', 'src', 'data', 'road_shapes.json');
const OSRM = (process.env.OSRM_URL || 'https://router.project-osrm.org').replace(/\/$/, '');
// Walkers may use bus lanes, bus streets and one-way streets both ways: the way
// between two stops where a car would have to go round the block.
const OSRM_FOOT = (process.env.OSRM_FOOT_URL || 'https://routing.openstreetmap.de/routed-foot').replace(/\/$/, '');
const PAUSE_MS = process.env.OSRM_URL ? 0 : 1100; // the public server allows one request a second
const MAX_POINTS = 90;
const SIMPLIFY_M = 8;
const MISS_M = 150; // fillMissM in app/pathfill.go
const JUMP_M = 1500; // two consecutive points of a published path this far apart
const RAD = Math.PI / 180;

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const round5 = (n) => Math.round(n * 1e5) / 1e5;
const point = (p) => [round5(p[0]), round5(p[1])];
const keyOf = (a, b) => `${a}|${b}`;

function meters(a, b) {
  const x = (b[1] - a[1]) * Math.cos(((a[0] + b[0]) / 2) * RAD);
  return Math.hypot(x, b[0] - a[0]) * 111195;
}

/** How far p is from the segment a-b. */
function offLine(p, a, b) {
  const k = Math.cos(a[0] * RAD);
  const dx = (b[1] - a[1]) * k;
  const dy = b[0] - a[0];
  const len = dx * dx + dy * dy;
  const px = (p[1] - a[1]) * k;
  const py = p[0] - a[0];
  const t = len ? Math.max(0, Math.min(1, (px * dx + py * dy) / len)) : 0;
  return Math.hypot(px - t * dx, py - t * dy) * 111195;
}

function simplify(pts, tolerance) {
  if (pts.length < 3) return pts;
  const keep = new Set([0, pts.length - 1]);
  const stack = [[0, pts.length - 1]];
  while (stack.length) {
    const [a, b] = stack.pop();
    let far = tolerance;
    let at = -1;
    for (let i = a + 1; i < b; i++) {
      const d = offLine(pts[i], pts[a], pts[b]);
      if (d > far) [far, at] = [d, i];
    }
    if (at > 0) {
      keep.add(at);
      stack.push([a, at], [at, b]);
    }
  }
  return pts.filter((_, i) => keep.has(i));
}

/** Google's encoded polyline, 5 decimals. */
function encode(pts) {
  let out = '';
  let last = [0, 0];
  for (const p of pts) {
    const now = [Math.round(p[0] * 1e5), Math.round(p[1] * 1e5)];
    for (const i of [0, 1]) {
      let v = (now[i] - last[i]) * 2;
      if (v < 0) v = -v - 1;
      for (; v >= 0x20; v = Math.floor(v / 32)) out += String.fromCharCode((0x20 | (v % 32)) + 63);
      out += String.fromCharCode(v + 63);
    }
    last = now;
  }
  return out;
}

function decode(text) {
  const out = [];
  const at = [0, 0];
  for (let i = 0, axis = 0; i < text.length; axis ^= 1) {
    let v = 0;
    let shift = 1;
    let b;
    do {
      b = text.charCodeAt(i++) - 63;
      v += (b % 32) * shift;
      shift *= 32;
    } while (b >= 0x20);
    at[axis] += v % 2 ? -(v + 1) / 2 : v / 2;
    if (axis) out.push([at[0] / 1e5, at[1] / 1e5]);
  }
  return out;
}

/** The road for each pair of consecutive points; null where there is no sensible one. */
async function roads(points, router = OSRM) {
  const coords = points.map((p) => `${p[1]},${p[0]}`).join(';');
  const url = `${router}/route/v1/driving/${coords}?overview=false&steps=true&geometries=polyline&continue_straight=false`;
  const res = await fetch(url, { headers: { 'user-agent': 'road-shapes-script' }, signal: AbortSignal.timeout(30000) });
  const body = await res.json().catch(() => null);
  if (!res.ok || body?.code !== 'Ok') throw new Error(`the router answered ${res.status} ${body?.code || ''}`);
  return body.routes[0].legs.map((leg, i) => plausible(points[i], points[i + 1], leg));
}

function plausible(from, to, leg) {
  const straight = meters(from, to);
  // A stop beside a one-way street or a closed road sends a car round the
  // block, or the town: a bus does not go there.
  // Between far villages, a mountain road may well be three times as long.
  if (leg.distance > (straight > 1000 ? straight * 3.5 : straight * 2 + 400)) return null;
  const line = leg.steps.flatMap((s) => decode(s.geometry));
  if (!line.length || meters(from, line[0]) > 150 || meters(to, line.at(-1)) > 150) return null;
  return simplify([from, ...line, to], SIMPLIFY_M);
}

async function getJson(url) {
  const res = await fetch(url, { signal: AbortSignal.timeout(30000) });
  if (!res.ok) throw new Error(`${url} answered ${res.status}`);
  return res.json();
}

/** The stops, in order, of every direction still drawn from stop to stop. */
async function lineChains(server) {
  const chains = [];
  const { lines } = await getJson(`${server}/api/network/rail-routes`);
  for (const line of lines.filter((l) => l.fromStops && l.mode === 'bus')) {
    for (const direction of [0, 1]) {
      const { data } = await getJson(`${server}/api/line/${encodeURIComponent(line.lineRef)}?direction=${direction}`);
      const stops = (data?.stops || []).map((s) => point([s.lat, s.lon]));
      if (stops.length > 1) chains.push({ name: `${line.lineRef} ${direction}`, points: stops });
    }
  }
  return chains;
}

/** The jumps in the published paths of the timetables in a folder. */
function jumpChains(dir) {
  const { DatabaseSync } = require('node:sqlite');
  const chains = [];
  for (const file of fs.readdirSync(dir).filter((f) => f.endsWith('.db'))) {
    const db = new DatabaseSync(path.join(dir, file), { readOnly: true });
    // Only buses: a train does not follow the road.
    const rows = db.prepare(`SELECT shape_id, lat, lon FROM shapes WHERE shape_id IN (
      SELECT DISTINCT t.shape_id FROM trips t JOIN routes r ON r.route_id = t.route_id WHERE r.route_type = 3 OR r.route_type BETWEEN 700 AND 799
    ) ORDER BY shape_id, seq`).iterate();
    let last = null;
    for (const r of rows) {
      if (last?.shape_id === r.shape_id && meters([last.lat, last.lon], [r.lat, r.lon]) > JUMP_M) {
        chains.push({ name: `${file} ${r.shape_id}`, jump: true, points: [point([last.lat, last.lon]), point([r.lat, r.lon])] });
      }
      last = r;
    }
    db.close();
  }
  return chains;
}

/** The stretches between stops that a published path does not follow: [from, to] indexes. */
function offPath(stops, coords) {
  const off = stops.map((s) => coords.slice(1).reduce((best, c, i) => Math.min(best, offLine(s, coords[i], c)), Infinity));
  return off.slice(1).map((d, i) => [i, i + 1, Math.max(d, off[i])]).filter(([, , d]) => d > MISS_M);
}

async function offPathChains(server, cache) {
  const chains = [];
  for (const line of await cachedServerLines(server, cache)) {
    if (/^(renfe|fgc|tram)/.test(line.ref)) continue; // rail_shapes.js
    for (const [i, j, off] of offPath(line.stops, line.coords)) {
      console.log(`  ${line.ref} ${line.direction}: stop ${i + 1} to ${j + 1} of ${line.stops.length}, ${Math.round(off)} m off its path`);
      chains.push({ name: `${line.ref} ${line.direction}`, points: [point(line.stops[i]), point(line.stops[j])] });
    }
  }
  return chains;
}

async function main() {
  const arg = (name) => (process.argv.includes(name) ? process.argv[process.argv.indexOf(name) + 1] : null);
  const server = arg('--server');
  const gtfs = arg('--gtfs');
  if (!server && !gtfs) throw new Error('say where to look: --server <url> and/or --gtfs <folder>');
  const old = fs.existsSync(OUT) ? JSON.parse(fs.readFileSync(OUT, 'utf8')).segments : [];
  const known = new Map(old.map((s) => [keyOf(s.from, s.to), s]));
  const base = server?.replace(/\/$/, '');
  const stops = process.argv.includes('--off-path') ? offPathChains(base, arg('--lines')) : base ? lineChains(base) : [];
  const chains = [...await stops, ...(gtfs ? jumpChains(gtfs) : [])];
  if (process.argv.includes('--dry')) return;
  const asked = new Set(known.keys());
  let added = 0;
  let refused = 0;
  for (const { name, points, jump } of chains) {
    for (let at = 0; at + 1 < points.length; at += MAX_POINTS - 1) {
      const part = points.slice(at, at + MAX_POINTS);
      const fresh = part.slice(1).some((p, i) => `${p}` !== `${part[i]}` && !asked.has(keyOf(part[i], p)));
      if (!fresh) continue;
      const found = await roads(part);
      for (let i = 0; i < found.length; i++) {
        const [from, to] = [part[i], part[i + 1]];
        if (asked.has(keyOf(from, to)) || `${from}` === `${to}`) continue;
        asked.add(keyOf(from, to));
        let road = found[i];
        if (!road && meters(from, to) < 1000) {
          await sleep(PAUSE_MS);
          [road] = await roads([from, to], OSRM_FOOT);
        }
        if (!road) {
          refused += 1;
          console.log(`  ${name}: no sensible road from ${from} to ${to}`);
          continue;
        }
        // A published path that jumps along a straight road is right as it is.
        if (jump && Math.max(...road.map((p) => offLine(p, from, to))) < 60) continue;
        known.set(keyOf(from, to), { from, to, path: encode(road) });
        added += 1;
      }
      await sleep(PAUSE_MS);
    }
  }
  const segments = [...known.values()].sort((a, b) => a.from[0] - b.from[0] || a.from[1] - b.from[1] || a.to[0] - b.to[0] || a.to[1] - b.to[1]);
  fs.writeFileSync(OUT, dataFileText({
    _comment: 'Roads between stops for bus lines without a published path, and across jumps in published ones. Computed by scripts/road_shapes.js (OSRM), not confirmed by any operator. `path` is an encoded polyline of [lat, lon].',
    attribution: '© OpenStreetMap contributors',
    license: 'ODbL-1.0',
    segments,
  }));
  console.log(`${chains.length} directions and jumps looked at, ${added} roads added, ${refused} left straight, ${segments.length} in the file`);
}

module.exports = { decode, encode, simplify, plausible, meters, offLine, offPath };

if (require.main === module) {
  main().catch((err) => {
    console.error(err.message);
    process.exit(1);
  });
}
