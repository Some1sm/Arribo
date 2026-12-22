/**
 * scripts/speed_limits.js
 *
 * Works out how fast the way between two consecutive stops may be driven, for
 * the lines whose real speed the Observatori measures. The result is
 * src/data/speed_limits.csv, which the server reads (app/speedlimits.go).
 *
 * The limits are OpenStreetMap's (ODbL). Where a road has none, the general one
 * for its kind of road stands in: Spain's Reglamento General de Circulación,
 * arts. 48 and 50, with the limits for buses. `known` says how much of the way
 * has a limit of its own. The stops and paths come from a running Arribo server.
 *
 * USAGE (osmium: nix shell nixpkgs#osmium-tool; the extract is about 280 MB)
 *   curl -LO https://download.geofabrik.de/europe/spain/cataluna-latest.osm.pbf
 *   osmium tags-filter cataluna-latest.osm.pbf w/highway w/railway -o ways.osm.pbf
 *   osmium export ways.osm.pbf -f geojsonseq -x print_record_separator=false --geometry-types=linestring -o ways.geojsonl
 *   node scripts/speed_limits.js --server http://localhost:3000 --ways ways.geojsonl [--lines cache.json]
 *
 * --lines keeps what the server answered, to run again without asking it.
 */

'use strict';

const fs = require('node:fs');
const path = require('node:path');
const readline = require('node:readline');

const OUT = path.join(__dirname, '..', 'src', 'data', 'speed_limits.csv');
const RAD = Math.PI / 180;
const M_PER_DEG = 111195;
// The operators whose speeds are measured: speedAgencies and busSpeedAgencies in app/.
const MEASURED = new Set(['mataro', 'renfe_rodalies', 'fgc', 'moventis', 'moventis_sarbus', 'amb', 'sagales', 'rubibus', 'gencat_bus', 'atm_urban', 'tram_tbx', 'tram_tbs']);
const RAIL = new Set(['renfe_rodalies', 'fgc', 'tram_tbx', 'tram_tbs']);

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function getJson(url) {
  for (let tries = 0; ; tries++) {
    const res = await fetch(url, { signal: AbortSignal.timeout(60000) });
    if (res.ok) return res.json();
    if (res.status === 404 || tries > 8) return null;
    await sleep(8000);
  }
}

/** Every measured direction: { ref, rail, stops, coords }. */
async function linesOf(server) {
  const [list, drawn] = [await getJson(`${server}/api/lines`), await getJson(`${server}/api/network/rail-routes`)];
  const refs = new Set();
  for (const l of [...list.lines, ...drawn.lines]) {
    if (MEASURED.has(l.agencyId)) refs.add(l.agencyId === 'mataro' ? String(l.id ?? l.code).replace(/^L/, '') : l.lineRef);
  }
  const todo = [...refs].filter(Boolean).flatMap((ref) => [0, 1].map((direction) => ({ ref, direction })));
  const out = [];
  const work = async () => {
    for (let job = todo.pop(); job; job = todo.pop()) {
      const data = (await getJson(`${server}/api/line/${encodeURIComponent(job.ref)}?direction=${job.direction}`))?.data;
      if (!data?.stops?.length || !(data.coords?.length > 1) || data.geometrySource === 'gtfs_stops') continue;
      out.push({ ref: job.ref, rail: RAIL.has(job.ref.split(':')[0]), stops: data.stops.map((s) => [s.lat, s.lon]), coords: data.coords.map((c) => (Array.isArray(c) ? c : [c.lat, c.lon])) });
    }
  };
  await Promise.all([work(), work(), work()]);
  return out;
}

// ---- the limit of a way ----

const FORWARD = 1;
const BACKWARD = -1;
const TOWN = /residential|living_street|pedestrian/;

function tagged(value) {
  const n = Number.parseInt(value, 10);
  return n >= 5 && n <= 350 ? n : null;
}

/** What a bus may do on a road in km/h, and whether the road has a limit of its own. */
function roadLimit(tags, heading, town) {
  const kind = tags.highway;
  const fast = kind === 'motorway' || (kind === 'trunk' && tags.oneway === 'yes');
  const cap = fast ? 100 : 90; // art. 48, whatever the sign says to cars
  const own = tagged(tags[heading === FORWARD ? 'maxspeed:forward' : 'maxspeed:backward']) ?? tagged(tags.maxspeed);
  if (own) return { kmh: Math.min(own, cap), known: true };
  const said = `${tags.maxspeed || ''} ${tags['maxspeed:type'] || ''} ${tags['source:maxspeed'] || ''}`;
  const urban = /urban/.test(said) || (town && !/rural|motorway|trunk/.test(said));
  const general = () => {
    if (kind === 'motorway') return 100;
    if (kind === 'motorway_link') return 60;
    if (/_link$/.test(kind)) return 50;
    if (kind === 'living_street' || kind === 'pedestrian' || kind === 'service') return 20;
    if (kind === 'residential') return 30;
    if (/unpaved|gravel|dirt|ground|compacted/.test(tags.surface || '')) return 30;
    if (!urban) return 90;
    const lanes = Number(tags.lanes) / (tags.oneway === 'yes' ? 1 : 2);
    if (lanes) return lanes >= 2 ? 50 : 30; // art. 50
    return /primary|secondary|trunk|busway/.test(kind) ? 50 : 30;
  };
  return { kmh: Math.min(general(), cap), known: false };
}

function railLimit(tags, heading) {
  const own = tagged(tags[heading === FORWARD ? 'maxspeed:forward' : 'maxspeed:backward']) ?? tagged(tags.maxspeed);
  return own ? { kmh: own, known: true } : null;
}

// ---- the ways under a path ----

const CELL = 0.001;
const cellOf = (lat, lon) => Math.floor(lat / CELL) * 1e6 + Math.floor(lon / CELL);

function turn(a, b) {
  const d = Math.abs(a - b) % 360;
  return d > 180 ? 360 - d : d;
}

class Ways {
  constructor(wanted) {
    this.wanted = wanted;
    this.cells = new Map();
    this.town = new Map(); // metres of streets people live in, per cell
    this.tags = [];
  }

  add(tags, line) {
    const id = this.tags.length;
    let used = false;
    for (let i = 1; i < line.length; i++) {
      const [lon1, lat1] = line[i - 1];
      const [lon2, lat2] = line[i];
      const k = Math.cos(lat1 * RAD);
      const metres = Math.hypot((lon2 - lon1) * k, lat2 - lat1) * M_PER_DEG;
      if (TOWN.test(tags.highway || '')) {
        const c = cellOf((lat1 + lat2) / 2, (lon1 + lon2) / 2);
        this.town.set(c, (this.town.get(c) || 0) + metres);
      }
      const seen = new Set();
      const steps = Math.ceil(metres / 40) || 1;
      let segment = null;
      for (let s = 0; s <= steps; s++) {
        const c = cellOf(lat1 + ((lat2 - lat1) * s) / steps, lon1 + ((lon2 - lon1) * s) / steps);
        if (seen.has(c) || !this.wanted.has(c)) continue;
        seen.add(c);
        segment ??= { id, lat1, lon1, lat2, lon2, heading: (Math.atan2((lon2 - lon1) * k, lat2 - lat1) / RAD + 360) % 360 };
        if (!this.cells.has(c)) this.cells.set(c, []);
        this.cells.get(c).push(segment);
        used = true;
      }
    }
    if (used) this.tags.push(tags);
  }

  inTown(lat, lon) {
    let metres = 0;
    for (const y of [-1, 0, 1]) for (const x of [-1, 0, 1]) metres += this.town.get(cellOf(lat + y * CELL, lon + x * CELL)) || 0;
    return metres > 300;
  }

  /** The way a vehicle at p heading that way is most likely on; `last` is the one before. */
  under(p, heading, rail, last) {
    const k = Math.cos(p[0] * RAD);
    let best = null;
    let bestScore = Infinity;
    for (const y of [-1, 0, 1]) {
      for (const x of [-1, 0, 1]) {
        for (const s of this.cells.get(cellOf(p[0] + y * CELL, p[1] + x * CELL)) || []) {
          const tags = this.tags[s.id];
          if (Boolean(tags.railway && !tags.highway) !== rail) continue;
          const angle = turn(s.heading, heading);
          const across = Math.min(angle, 180 - angle);
          if (across > 40) continue;
          const dx = (s.lon2 - s.lon1) * k;
          const dy = s.lat2 - s.lat1;
          const px = (p[1] - s.lon1) * k;
          const py = p[0] - s.lat1;
          const len = dx * dx + dy * dy;
          const at = len ? Math.max(0, Math.min(1, (px * dx + py * dy) / len)) : 0;
          const off = Math.hypot(px - at * dx, py - at * dy) * M_PER_DEG;
          if (off > (rail ? 60 : 40)) continue;
          const before = last && this.tags[last.id];
          let score = off + across * 0.2;
          if (/service|pedestrian/.test(tags.highway || '')) score += 10;
          if (tags.oneway === 'yes' && angle > 90) score += 10;
          if (last && last.id === s.id) score -= 8;
          else if (before && (tags.name || tags.ref) && tags.name === before.name && tags.ref === before.ref) score -= 6;
          if (score < bestScore) [best, bestScore] = [{ id: s.id, way: angle > 90 ? BACKWARD : FORWARD }, score];
        }
      }
    }
    return best;
  }
}

// ---- the sections of a line ----

function measure(coords) {
  const cum = [0];
  for (let i = 1; i < coords.length; i++) cum.push(cum[i - 1] + metresBetween(coords[i - 1], coords[i]));
  return cum;
}

function metresBetween(a, b) {
  return Math.hypot((b[1] - a[1]) * Math.cos(a[0] * RAD), b[0] - a[0]) * M_PER_DEG;
}

/** Where along the path each stop is; null for one that is not on it. */
function placeStops(stops, coords, cum, within) {
  let states = [{ along: -1, cost: 0, prev: null, stop: -1 }];
  stops.forEach((p, stop) => {
    const passes = [];
    for (let i = 1; i < coords.length; i++) {
      const [a, b] = [coords[i - 1], coords[i]];
      const k = Math.cos(a[0] * RAD);
      const [dx, dy] = [(b[1] - a[1]) * k, b[0] - a[0]];
      const [px, py] = [(p[1] - a[1]) * k, p[0] - a[0]];
      const len = dx * dx + dy * dy;
      const t = len ? Math.max(0, Math.min(1, (px * dx + py * dy) / len)) : 0;
      const off = Math.hypot(px - t * dx, py - t * dy) * M_PER_DEG;
      if (off > within) continue;
      const along = cum[i - 1] + t * (cum[i] - cum[i - 1]);
      const last = passes.at(-1);
      if (last && along - last.along < 100) {
        if (off < last.off) Object.assign(last, { along, off });
      } else passes.push({ along, off });
    }
    const next = passes.flatMap(({ along, off }) => {
      const from = states.filter((s) => s.along < along).sort((a, b) => a.cost - b.cost)[0];
      return from ? [{ along, cost: from.cost + off, prev: from, stop }] : [];
    });
    // Leaving a stop out costs more than any stop beside the path.
    states = [...next, ...states.map((s) => ({ ...s, cost: s.cost + within * 2 }))].sort((a, b) => a.cost - b.cost).slice(0, 40);
  });
  const out = stops.map(() => null);
  for (let s = states[0]; s && s.stop >= 0; s = s.prev) out[s.stop] = s.along;
  return out;
}

const SAMPLE_M = 15;

/** The points of a path from one distance to another, each with its heading. */
function* samples(coords, cum, from, to) {
  let i = 1;
  for (let d = from + SAMPLE_M / 2; d < to; d += SAMPLE_M) {
    while (i < cum.length - 1 && cum[i] < d) i += 1;
    const [a, b] = [coords[i - 1], coords[i]];
    const t = cum[i] > cum[i - 1] ? (d - cum[i - 1]) / (cum[i] - cum[i - 1]) : 0;
    const heading = (Math.atan2((b[1] - a[1]) * Math.cos(a[0] * RAD), b[0] - a[0]) / RAD + 360) % 360;
    yield [[a[0] + t * (b[0] - a[0]), a[1] + t * (b[1] - a[1])], heading];
  }
}

/** Summary of the limits met every SAMPLE_M: the average allowed, the lowest and highest that matter. */
function summary(limits, metres) {
  const found = limits.filter(Boolean);
  if (!found.length || found.length < limits.length * 0.6) return null;
  const share = new Map();
  for (const l of found) share.set(l.kmh, (share.get(l.kmh) || 0) + 1 / found.length);
  const main = [...share].filter(([, s]) => s >= 0.15).map(([kmh]) => kmh);
  return {
    metres: Math.round(metres),
    average: Math.round(found.length / found.reduce((sum, l) => sum + 1 / l.kmh, 0)),
    low: Math.min(...main),
    high: Math.max(...main),
    known: Math.round((100 * found.filter((l) => l.known).length) / found.length),
  };
}

function sectionsOf(line, ways) {
  const cum = measure(line.coords);
  const along = placeStops(line.stops, line.coords, cum, line.rail ? 300 : 120);
  const out = [];
  let last = null;
  for (let i = 1; i < along.length; i++) {
    if (along[i] === null || along[i - 1] === null) continue;
    const limits = [];
    for (const [p, heading] of samples(line.coords, cum, along[i - 1], along[i])) {
      const under = ways.under(p, heading, line.rail, last);
      last = under || last;
      const tags = under && ways.tags[under.id];
      limits.push(tags ? (line.rail ? railLimit(tags, under.way) : roadLimit(tags, under.way, ways.inTown(...p))) : null);
    }
    const s = summary(limits, along[i] - along[i - 1]);
    if (s) out.push({ from: line.stops[i - 1], to: line.stops[i], ...s });
  }
  return out;
}

const whole = (deg) => Math.round(deg * 1e5);

async function main() {
  const arg = (name) => (process.argv.includes(name) ? process.argv[process.argv.indexOf(name) + 1] : null);
  const [server, waysFile, linesFile] = [arg('--server'), arg('--ways'), arg('--lines')];
  let lines = linesFile && fs.existsSync(linesFile) ? JSON.parse(fs.readFileSync(linesFile, 'utf8')) : null;
  if (!waysFile || (!lines && !server)) throw new Error('needs --server <url> and --ways <file.geojsonl>');
  if (!lines) {
    lines = await linesOf(server.replace(/\/$/, ''));
    if (linesFile) fs.writeFileSync(linesFile, JSON.stringify(lines));
  }
  const wanted = new Set();
  for (const line of lines) {
    const cum = measure(line.coords);
    for (const [p] of samples(line.coords, cum, 0, cum.at(-1))) {
      for (const y of [-1, 0, 1]) for (const x of [-1, 0, 1]) wanted.add(cellOf(p[0] + y * CELL, p[1] + x * CELL));
    }
  }
  const ways = new Ways(wanted);
  for await (const text of readline.createInterface({ input: fs.createReadStream(waysFile) })) {
    const { properties, geometry } = JSON.parse(text);
    if (/footway|steps|path|cycleway|track|corridor|elevator|construction|proposed|platform|bridleway/.test(properties.highway || '')) continue;
    // The high-speed line runs beside the usual one for long stretches; no measured train uses it.
    if (properties.highspeed === 'yes' || Number.parseInt(properties.maxspeed, 10) >= 200) continue;
    if (properties.highway || /^(rail|narrow_gauge|light_rail|subway|tram|funicular)$/.test(properties.railway || '')) ways.add(properties, geometry.coordinates);
  }
  const rows = new Map();
  for (const line of lines) {
    for (const s of sectionsOf(line, ways)) {
      const key = [...s.from, ...s.to].map(whole).join(',');
      if (!rows.has(key)) rows.set(key, `${key},${s.metres},${s.average},${s.low},${s.high},${s.known}`);
    }
  }
  const head = '# Speed limits between consecutive stops, for buses on roads and for trains on their tracks. Written by scripts/speed_limits.js.\n'
    + '# (c) OpenStreetMap contributors, ODbL-1.0. Limits a road does not have there are the general ones for its kind.\n'
    + '# from lat, from lon, to lat, to lon (degrees x 100000), metres, average km/h at the limit, lowest, highest, % of the way with a limit in the map\n';
  fs.writeFileSync(OUT, `${head}${[...rows.values()].sort().join('\n')}\n`);
  console.log(`${lines.length} directions, ${rows.size} sections`);
}

module.exports = { placeStops, roadLimit, sectionsOf, summary, Ways, cellOf, measure };

if (require.main === module) {
  main().catch((err) => {
    console.error(err.message);
    process.exit(1);
  });
}
