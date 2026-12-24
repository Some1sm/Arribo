/**
 * scripts/stop_walks.js
 *
 * Finds the stops that are near each other on the map but not on foot: a river,
 * a motorway or the railway lies between them. The planner takes a walk to be a
 * quarter longer than the straight line; for the pairs in the result,
 * src/data/stop_walks.json, it takes the real way (app/journeywalks.go).
 *
 * The ways are OpenStreetMap's (ODbL), from the open files of Overture Maps, which
 * are made to be read by area: DuckDB takes Catalonia's out of them (about 330 MB,
 * a minute) and the distances are worked out here (a minute more). No routing
 * service is asked. Run it again when many stops are new, with a recent release
 * (https://docs.overturemaps.org/release-calendar/).
 *
 * USAGE
 *   node scripts/stop_walks.js --release 2026-12-16.0 --ways /tmp/ways.tsv   # the ways, once
 *   node scripts/stop_walks.js --gtfs data/gtfs --ways /tmp/ways.tsv
 *   (DUCKDB=path/to/duckdb when it is not in PATH; nix shell nixpkgs#duckdb)
 */

'use strict';

const fs = require('node:fs');
const path = require('node:path');
const readline = require('node:readline');
const { execFileSync } = require('node:child_process');
const { DatabaseSync } = require('node:sqlite');
const { dataFileText } = require('./lib/dataJson');

const OUT = path.join(__dirname, '..', 'src', 'data', 'stop_walks.json');
const NEAR_M = 400; // railChangeWalkMaxM in app/railplan.go
const DETOUR = 1.25; // streetWalkDetour in app/walkgeo.go
const APART_M = 60; // nearer than this it is the other pavement: the map is too coarse to tell
const LONGER_M = 100; // less than this more is not worth a line
const FAR_M = 3000; // no way shorter than this: nobody changes there
const SNAP_M = 60; // a stop this far from any way is not measured
const BESIDE_M = 12; // ways this much further than the nearest are as near
const DOOR_M = 120; // a station is one point in the middle of platforms this long, with doors anywhere along them
const STATION = /(^|\P{L})(estaci[oó]n?|rodalies|renfe|fgc|tren|metro|intercanviador)(\P{L}|$)/iu; // a stop named so is at its doors
const NAMESAKE_M = 250; // and so is one with the station's own name this near
const ISLAND = 40; // ways joined to fewer others than this lead nowhere

const metres = (a, b) => Math.hypot((b[1] - a[1]) * Math.cos((a[0] * Math.PI) / 180), b[0] - a[0]) * 111195;

/** Takes the ways one may walk on out of a release of Overture Maps. */
function fetchWays(release, out) {
  if (!/^\d{4}-\d\d-\d\d\.\d+$/.test(release)) throw new Error(`${release} is no release of Overture Maps`);
  const foot = "list_contains(r.\"when\".mode, 'foot')";
  const always = '(r."when" IS NULL OR (r."when".during IS NULL AND r."when".heading IS NULL AND r."when"."using" IS NULL AND r."when".recognized IS NULL AND r."when".mode IS NULL AND r."when".vehicle IS NULL))';
  const some = (what) => `len(list_filter(coalesce(access_restrictions, []), lambda r: ${what})) > 0`;
  const sql = `INSTALL httpfs; LOAD httpfs; SET s3_region='us-west-2';
    COPY (SELECT array_to_string(list_transform(connectors, lambda c: c.connector_id || ' ' || c."at"), ',') AS joins, geometry::VARCHAR AS line
      FROM read_parquet('s3://overturemaps-us-west-2/release/${release}/theme=transportation/type=segment/*', hive_partitioning=0)
      WHERE subtype = 'road' AND bbox.xmin < 3.4 AND bbox.xmax > 0.1 AND bbox.ymin < 42.95 AND bbox.ymax > 40.45 AND class NOT IN ('motorway', 'unknown')
        AND len(list_filter(sources, lambda s: s.dataset != 'OpenStreetMap')) = 0
        AND (${some(`r.access_type != 'denied' AND coalesce(${foot}, false)`)}
          OR (class != 'trunk' AND NOT ${some(`r.access_type = 'denied' AND (${always} OR coalesce(${foot}, false))`)}))
    ) TO '${out.replace(/'/g, "''")}' (DELIMITER '\t', HEADER false, QUOTE '');`;
  execFileSync(process.env.DUCKDB || 'duckdb', ['-c', sql], { stdio: 'inherit' });
}

/** The places of all stops, to 11 metres: [lat, lon, whether trains stop there, names]. */
function readStops(dir) {
  const places = new Map();
  const add = (lat, lon, rail, name) => {
    if (!lat || !lon) return;
    const at = [Math.round(lat * 1e4) / 1e4, Math.round(lon * 1e4) / 1e4];
    const known = places.get(at.join());
    if (known) {
      known[2] ||= rail;
      known[3].push(name);
    } else places.set(at.join(), [...at, rail, [name]]);
  };
  for (const file of fs.readdirSync(dir).filter((f) => f.endsWith('.db')).sort()) {
    const db = new DatabaseSync(path.join(dir, file), { readOnly: true });
    for (const s of db.prepare(`SELECT s.name, s.lat, s.lon, MAX(r.route_type IN (1, 2, 7, 12)) AS rail FROM stops s
      JOIN stop_times st ON st.stop_id = s.stop_id JOIN trips t ON t.trip_id = st.trip_id JOIN routes r ON r.route_id = t.route_id
      GROUP BY s.stop_id`).all()) add(s.lat, s.lon, !!s.rail, s.name);
    db.close();
  }
  const seasons = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'src', 'data', 'mataro_schedules.seasons.json'), 'utf8'));
  for (const line of Object.values(seasons.seasons.winter)) {
    for (const direction of Object.values(line.directions)) for (const s of direction.stops) add(s.lat, s.lon, false, s.name);
  }
  return [...places.values()].sort((a, b) => a[0] - b[0] || a[1] - b[1]);
}

/** Whether a bus stop is the one of a station: the map does not know better than its name. */
function atDoors(station, stop) {
  const plain = (names) => names.map((n) => n.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase());
  return station[2] && (stop[3].some((n) => STATION.test(n)) ||
    (metres(station, stop) <= NAMESAKE_M && plain(station[3]).some((n) => plain(stop[3]).some((m) => m.includes(n)))));
}

/** The stops near each stop. */
function neighbours(stops) {
  const cells = new Map();
  const cell = (s) => [Math.floor(s[0] * 200), Math.floor(s[1] * 200)];
  stops.forEach((s, i) => {
    const key = cell(s).join();
    if (!cells.has(key)) cells.set(key, []);
    cells.get(key).push(i);
  });
  return stops.map((s, i) => {
    const [y, x] = cell(s);
    const near = [];
    for (let dy = -1; dy <= 1; dy++) {
      for (let dx = -1; dx <= 1; dx++) {
        for (const j of cells.get(`${y + dy},${x + dx}`) || []) if (j !== i && metres(s, stops[j]) <= NEAR_M && metres(s, stops[j]) >= APART_M) near.push(j);
      }
    }
    return near;
  });
}


/** The ways near the stops: each a line, with the places where it meets others. */
async function readWays(file, stops) {
  const wanted = new Set();
  const cell = (lat, lon) => `${Math.floor(lat * 100)},${Math.floor(lon * 100)}`;
  for (const [lat, lon] of stops) for (let y = -1; y <= 1; y++) for (let x = -2; x <= 2; x++) wanted.add(cell(lat + y / 100, lon + x / 100));
  const nodes = new Map();
  const ways = [];
  for await (const row of readline.createInterface({ input: fs.createReadStream(file) })) {
    const [joins, line] = row.split('\t');
    const pts = line.slice(line.indexOf('(') + 1, -1).split(',').map((p) => { const [lon, lat] = p.trim().split(' ').map(Number); return [lat, lon]; });
    if (!wanted.has(cell(...pts[0])) && !wanted.has(cell(...pts.at(-1)))) continue;
    const along = [0];
    for (let i = 1; i < pts.length; i++) along.push(along[i - 1] + metres(pts[i - 1], pts[i]));
    const at = joins.split(',').map((j) => {
      const [id, part] = j.split(' ');
      if (!nodes.has(id)) nodes.set(id, nodes.size);
      return [nodes.get(id), Number(part) * along.at(-1)];
    });
    ways.push({ pts, along, at });
  }
  const links = Array.from({ length: nodes.size }, () => []);
  for (const { at } of ways) {
    for (let i = 1; i < at.length; i++) {
      const m = Math.abs(at[i][1] - at[i - 1][1]);
      links[at[i - 1][0]].push(at[i][0], m);
      links[at[i][0]].push(at[i - 1][0], m);
    }
  }
  // Which nodes belong to a network, and not to a few ways on their own.
  const size = new Int32Array(nodes.size);
  for (let n = 0; n < size.length; n++) {
    if (size[n]) continue;
    const part = [n];
    size[n] = 1;
    for (let i = 0; i < part.length; i++) for (let k = 0; k < links[part[i]].length; k += 2) if (!size[links[part[i]][k]]) { size[links[part[i]][k]] = 1; part.push(links[part[i]][k]); }
    for (const p of part) size[p] = part.length;
  }
  return { links, ways: ways.filter((w) => size[w.at[0][0]] >= ISLAND) };
}

/** The nearest points of the ways beside each stop: [way, metres along it, metres to it]. */
function besideWays(stops, ways) {
  const cells = new Map();
  const step = 500; // cells of about 200 m
  ways.forEach((w, i) => {
    const seen = new Set();
    for (let k = 1; k < w.pts.length; k++) {
      const [a, b] = [w.pts[k - 1], w.pts[k]];
      for (let y = Math.floor(Math.min(a[0], b[0]) * step); y <= Math.floor(Math.max(a[0], b[0]) * step); y++) {
        for (let x = Math.floor(Math.min(a[1], b[1]) * step); x <= Math.floor(Math.max(a[1], b[1]) * step); x++) seen.add(`${y},${x}`);
      }
    }
    for (const key of seen) { if (!cells.has(key)) cells.set(key, []); cells.get(key).push(i); }
  });
  return stops.map(([lat, lon, rail]) => {
    const near = new Set();
    for (let y = -1; y <= 1; y++) for (let x = -1; x <= 1; x++) for (const i of cells.get(`${Math.floor(lat * step) + y},${Math.floor(lon * step) + x}`) || []) near.add(i);
    const kx = Math.cos((lat * Math.PI) / 180) * 111195;
    const found = [];
    for (const i of near) {
      const { pts, along } = ways[i];
      let best = [i, 0, Infinity];
      for (let k = 1; k < pts.length; k++) {
        const [ax, ay] = [(pts[k - 1][1] - lon) * kx, (pts[k - 1][0] - lat) * 111195];
        const [dx, dy] = [(pts[k][1] - lon) * kx - ax, (pts[k][0] - lat) * 111195 - ay];
        const len = dx * dx + dy * dy;
        const t = len ? Math.max(0, Math.min(1, -(ax * dx + ay * dy) / len)) : 0;
        const m = Math.hypot(ax + t * dx, ay + t * dy);
        if (m < best[2]) best = [i, along[k - 1] + t * (along[k] - along[k - 1]), m];
      }
      if (best[2] <= DOOR_M) found.push(best);
    }
    const least = Math.min(...found.map((f) => f[2]));
    return found.filter((f) => f[2] <= (rail ? DOOR_M : Math.min(SNAP_M, least + BESIDE_M)));
  });
}

/** The metres on foot from one stop to each of the near ones, Infinity beyond FAR_M. */
function measure(from, to, beside, ways, links, reach) {
  const heap = [];
  const push = (node, m) => {
    if (m > FAR_M || m >= (reach.get(node) ?? Infinity)) return;
    reach.set(node, m);
    let i = heap.push([m, node]) - 1;
    for (; i && heap[(i - 1) >> 1][0] > heap[i][0]; i = (i - 1) >> 1) [heap[i], heap[(i - 1) >> 1]] = [heap[(i - 1) >> 1], heap[i]];
  };
  const pop = () => {
    const top = heap[0];
    const last = heap.pop();
    if (heap.length) {
      heap[0] = last;
      for (let i = 0; ;) {
        let c = 2 * i + 1;
        if (c >= heap.length) break;
        if (c + 1 < heap.length && heap[c + 1][0] < heap[c][0]) c++;
        if (heap[i][0] <= heap[c][0]) break;
        [heap[i], heap[c]] = [heap[c], heap[i]];
        i = c;
      }
    }
    return top;
  };
  reach.clear();
  for (const [w, at, m] of beside[from]) for (const [node, where] of ways[w].at) push(node, m + Math.abs(where - at));
  const best = to.map((t) => {
    let least = Infinity;
    for (const [w, at, m] of beside[t]) for (const [v, start, n] of beside[from]) if (v === w) least = Math.min(least, m + n + Math.abs(at - start));
    return least;
  });
  const ends = new Map();
  to.forEach((t, k) => { for (const [w, at, m] of beside[t]) for (const [node, where] of ways[w].at) { if (!ends.has(node)) ends.set(node, []); ends.get(node).push([k, m + Math.abs(where - at)]); } });
  while (heap.length) {
    const [m, node] = pop();
    if (m > reach.get(node)) continue;
    if (m > Math.max(...best)) break;
    for (const [k, more] of ends.get(node) || []) best[k] = Math.min(best[k], m + more);
    for (let i = 0; i < links[node].length; i += 2) push(links[node][i], m + links[node][i + 1]);
  }
  return best;
}

async function main() {
  const arg = (name) => { const i = process.argv.indexOf(`--${name}`); return i < 0 ? null : process.argv[i + 1]; };
  const file = arg('ways');
  if (!file || !(arg('gtfs') || arg('release'))) throw new Error('--ways <file> is needed, and --release <name> or --gtfs <folder with the imported timetables>');
  if (arg('release')) fetchWays(arg('release'), path.resolve(file));
  if (!arg('gtfs')) return;
  const stops = readStops(arg('gtfs'));
  const near = neighbours(stops);
  const { ways, links } = await readWays(file, stops);
  const beside = besideWays(stops, ways);
  const all = arg('all') ? [] : null; // every pair, to compare with another router
  const walks = [];
  let [pairs, unknown, cut] = [0, 0, 0];
  const reach = new Map();
  for (let i = 0; i < stops.length; i++) {
    const to = near[i].filter((j) => j > i);
    pairs += to.length;
    if (!to.length) continue;
    const known = beside[i].length ? to.filter((j) => beside[j].length) : [];
    unknown += to.length - known.length;
    measure(i, known, beside, ways, links, reach).forEach((m, k) => {
      const [a, b] = [stops[i], stops[known[k]]];
      const on = m <= FAR_M ? Math.round(m) : null;
      if (all) all.push([a.slice(0, 2), b.slice(0, 2), on]);
      if (atDoors(a, b) || atDoors(b, a)) return;
      if (on !== null && on <= metres(a, b) * DETOUR + LONGER_M) return;
      if (on === null) cut++;
      walks.push([a[0], a[1], b[0], b[1], on]);
    });
  }
  if (all) fs.writeFileSync(arg('all'), all.map((l) => JSON.stringify(l)).join('\n'));
  fs.writeFileSync(OUT, dataFileText({
    about: `Stops ${APART_M} to ${NEAR_M} m from each other whose way on foot is much longer: latitude and longitude of both, and metres on foot (null: no way under ${FAR_M} m)`,
    source: 'OpenStreetMap contributors (ODbL), by way of the Overture Maps Foundation',
    walks,
  }));
  console.log(`${stops.length} stops, ${pairs} pairs near each other: ${walks.length} much longer on foot, ${cut} of them without a way, ${unknown} not measured`);
}

main().catch((err) => { console.error(err.message); process.exitCode = 1; });
