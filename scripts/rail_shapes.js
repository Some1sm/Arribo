/**
 * scripts/rail_shapes.js
 *
 * Works out the track between stations that no published path of the operator
 * reaches (the R15 beyond Riba-roja d'Ebre), so the maps do not end a line
 * halfway. The result is src/data/rail_shapes.json, which the server reads
 * (app/pathfill.go); it never asks a map service itself.
 *
 * It asks a running Arribo server for the rail lines whose last stations lie
 * off their path and adds what is missing. What the file already holds stays.
 *
 * The tracks are OpenStreetMap's (ODbL), read through Overpass: the shortest
 * way along them, both ways of a pair.
 *
 * USAGE
 *   node scripts/rail_shapes.js --server http://localhost:3000
 */

'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { dataFileText } = require('./lib/dataJson');
const { encode, meters, offLine, simplify } = require('./road_shapes');

const OUT = path.join(__dirname, '..', 'src', 'data', 'rail_shapes.json');
const OVERPASS = process.env.OVERPASS_URL || 'https://overpass-api.de/api/interpreter';
const MISS_M = 700; // fillMissM in app/pathfill.go
const STATION_M = 400; // the platform is this near a track
const SIMPLIFY_M = 8;
const MARGIN_DEG = 0.12;

const keyOf = (a, b) => `${a}|${b}`;
const point = (s) => [s.lat, s.lon].map((n) => Math.round(n * 1e5) / 1e5);

/** The pairs of stations beyond either end of a path. */
function missingPairs(stops, coords) {
  const off = stops.map((s) => coords.slice(1).reduce((best, c, i) => Math.min(best, offLine(s, coords[i], c)), Infinity) > MISS_M);
  const first = off.indexOf(false);
  if (first < 0) return [];
  const last = off.lastIndexOf(false);
  return stops.slice(1).map((s, i) => [stops[i], s]).filter((_, i) => i < first || i >= last);
}

/** The shortest way along the tracks ([[lat, lon], ...] each), null without a sensible one. */
function alongTracks(ways, from, to) {
  const at = new Map();
  const next = new Map();
  const join = (a, b) => {
    for (const p of [a, b]) if (!at.has(`${p}`)) { at.set(`${p}`, p); next.set(`${p}`, []); }
    const m = meters(a, b);
    next.get(`${a}`).push([`${b}`, m]);
    next.get(`${b}`).push([`${a}`, m]);
  };
  for (const way of ways) for (let i = 1; i < way.length; i++) join(way[i - 1], way[i]);
  const nearest = (p) => {
    let best = null;
    let off = STATION_M;
    for (const [k, q] of at) if (meters(p, q) < off) [best, off] = [k, meters(p, q)];
    return best;
  };
  const [start, end] = [nearest(from), nearest(to)];
  if (!start || !end) return null;
  const limit = meters(from, to) * 2 + 1000;
  const dist = new Map([[start, 0]]);
  const before = new Map();
  const open = new Set([start]);
  while (open.size) {
    let here = null;
    for (const k of open) if (here === null || dist.get(k) < dist.get(here)) here = k;
    if (here === end) break;
    open.delete(here);
    for (const [k, m] of next.get(here)) {
      const d = dist.get(here) + m;
      if (d <= limit && d < (dist.get(k) ?? Infinity)) {
        dist.set(k, d);
        before.set(k, here);
        open.add(k);
      }
    }
  }
  if (!dist.has(end)) return null;
  const line = [];
  for (let k = end; k; k = before.get(k)) line.unshift(at.get(k));
  return simplify([from, ...line, to], SIMPLIFY_M);
}

async function getJson(url, options = {}) {
  const res = await fetch(url, { headers: { 'user-agent': 'rail-shapes-script' }, signal: AbortSignal.timeout(170000), ...options });
  if (!res.ok) throw new Error(`${url} answered ${res.status}`);
  return res.json();
}

async function tracksAround(points) {
  const [lats, lons] = [0, 1].map((i) => points.map((p) => p[i]));
  const box = [Math.min(...lats) - MARGIN_DEG, Math.min(...lons) - MARGIN_DEG, Math.max(...lats) + MARGIN_DEG, Math.max(...lons) + MARGIN_DEG];
  const query = `[out:json][timeout:150];way["railway"~"^(rail|narrow_gauge)$"][!"service"](${box.map((n) => n.toFixed(3))});out geom;`;
  const { elements } = await getJson(OVERPASS, { method: 'POST', body: new URLSearchParams({ data: query }) });
  return elements.map((w) => w.geometry.map((p) => [p.lat, p.lon]));
}

async function main() {
  const server = process.argv[process.argv.indexOf('--server') + 1];
  if (!process.argv.includes('--server') || !server) throw new Error('say where to look: --server <url>');
  const old = fs.existsSync(OUT) ? JSON.parse(fs.readFileSync(OUT, 'utf8')).segments : [];
  const known = new Map(old.map((s) => [keyOf(s.from, s.to), s]));
  const { lines } = await getJson(`${server}/api/network/rail-routes`);
  let added = 0;
  for (const ref of new Set(lines.filter((l) => l.mode !== 'bus' && l.lineRef && !l.fromStops).map((l) => l.lineRef))) {
    const missing = [];
    for (const direction of [0, 1]) {
      const { data } = await getJson(`${server}/api/line/${encodeURIComponent(ref)}?direction=${direction}`);
      if (data?.stops?.length && data.coords?.length > 1) missing.push(...missingPairs(data.stops.map(point), data.coords));
    }
    const pairs = missing.flatMap(([a, b]) => [[a, b], [b, a]]).filter(([a, b]) => !known.has(keyOf(a, b)));
    if (!pairs.length) continue;
    const ways = await tracksAround(pairs.flat());
    for (const [from, to] of pairs) {
      if (known.has(keyOf(from, to))) continue;
      const track = alongTracks(ways, from, to);
      if (!track) {
        console.log(`  ${ref}: no track from ${from} to ${to}`);
        continue;
      }
      known.set(keyOf(from, to), { from, to, path: encode(track) });
      added += 1;
    }
  }
  const segments = [...known.values()].sort((a, b) => a.from[0] - b.from[0] || a.from[1] - b.from[1] || a.to[0] - b.to[0] || a.to[1] - b.to[1]);
  fs.writeFileSync(OUT, dataFileText({
    _comment: 'Railway between stations that no published path of the operator reaches. Computed by scripts/rail_shapes.js (Overpass). `path` is an encoded polyline of [lat, lon].',
    attribution: '© OpenStreetMap contributors',
    license: 'ODbL-1.0',
    segments,
  }));
  console.log(`${added} stretches added, ${segments.length} in the file`);
}

module.exports = { alongTracks, missingPairs };

if (require.main === module) {
  main().catch((err) => {
    console.error(err.message);
    process.exit(1);
  });
}
