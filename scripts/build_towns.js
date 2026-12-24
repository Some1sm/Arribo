#!/usr/bin/env node
'use strict';
/**
 * Writes src/data/towns.json: every town of Catalonia with its comarca, its centre and its
 * border, to say in which town a stop is (app/towns.go).
 *
 *   node scripts/build_towns.js <municipis-250000.json> <caps-municipi.json>
 *
 * Both files come from the Institut Cartogràfic i Geològic de Catalunya (Divisions
 * administratives, CC BY 4.0), folder json_unzip of
 * https://datacloud.icgc.cat/datacloud/divisions-administratives/. Towns change once every
 * several years; there is nothing to refresh regularly.
 */
const fs = require('fs');
const path = require('path');

/** How far a simplified border may be from the original one, in metres. */
const TOLERANCE_M = 12;
const M_LAT = 111195;
const M_LON = M_LAT * Math.cos(41.7 * Math.PI / 180);

/** Metres from p to the segment a-b; points are [lon, lat]. */
function offset(p, a, b) {
  const x = (p[0] - a[0]) * M_LON;
  const y = (p[1] - a[1]) * M_LAT;
  const dx = (b[0] - a[0]) * M_LON;
  const dy = (b[1] - a[1]) * M_LAT;
  const len2 = dx * dx + dy * dy;
  const t = len2 ? Math.max(0, Math.min(1, (x * dx + y * dy) / len2)) : 0;
  return Math.hypot(x - t * dx, y - t * dy);
}

/** Douglas-Peucker over a closed ring: the farthest point from its start splits it in two. */
function simplify(ring) {
  const keep = new Uint8Array(ring.length);
  let far = 0;
  let best = -1;
  ring.forEach((p, i) => {
    const d = offset(p, ring[0], ring[0]);
    if (d > best) { best = d; far = i; }
  });
  keep[0] = keep[far] = keep[ring.length - 1] = 1;
  const todo = [[0, far], [far, ring.length - 1]];
  while (todo.length) {
    const [from, to] = todo.pop();
    let worst = TOLERANCE_M;
    let at = -1;
    for (let i = from + 1; i < to; i++) {
      const d = offset(ring[i], ring[from], ring[to]);
      if (d > worst) { worst = d; at = i; }
    }
    if (at > 0) {
      keep[at] = 1;
      todo.push([from, at], [at, to]);
    }
  }
  return ring.filter((_, i) => keep[i]);
}

/** The usual text form of a path (encoded polyline, 5 decimals, lat before lon). */
function encode(ring) {
  let out = '';
  let lat = 0;
  let lon = 0;
  const put = (value) => {
    let v = value < 0 ? ~(value << 1) : value << 1;
    while (v >= 0x20) {
      out += String.fromCharCode((0x20 | (v & 0x1f)) + 63);
      v >>= 5;
    }
    out += String.fromCharCode(v + 63);
  };
  for (const [x, y] of ring) {
    const la = Math.round(y * 1e5);
    const lo = Math.round(x * 1e5);
    put(la - lat);
    put(lo - lon);
    lat = la;
    lon = lo;
  }
  return out;
}

function build(townsFile, centresFile) {
  const read = (file) => JSON.parse(fs.readFileSync(file, 'utf8')).features;
  const centres = read(centresFile);
  const centreOf = new Map(centres.map((f) => [f.properties.CODIMUNI, f]));
  const seatOf = new Map(centres.filter((f) => f.properties.TIPUSCAP !== 'M').map((f) => [f.properties.CODICOMAR, f.properties.CODIMUNI]));
  return read(townsFile).map(({ properties: p, geometry }) => {
    const centre = centreOf.get(p.CODIMUNI);
    const seat = seatOf.get(p.CODICOMAR);
    if (!centre || !seat) throw new Error(`${p.NOMMUNI}: no centre or no comarca capital`);
    const [lon, lat] = centre.geometry.coordinates;
    return {
      id: p.CODIMUNI, name: p.NOMMUNI, comarca: p.NOMCOMAR, seat, area: p.AREAM5000, at: [lat, lon],
      border: geometry.coordinates.flatMap((polygon) => polygon.map((ring) => encode(simplify(ring)))),
    };
  }).sort((a, b) => (a.id < b.id ? -1 : 1));
}

if (require.main === module) {
  const [townsFile, centresFile] = process.argv.slice(2);
  if (!centresFile) {
    console.error('Usage: node scripts/build_towns.js <municipis.json> <caps-municipi.json>');
    process.exit(2);
  }
  const towns = build(townsFile, centresFile);
  const out = path.join(__dirname, '..', 'src', 'data', 'towns.json');
  fs.writeFileSync(out, `[\n${towns.map((t) => JSON.stringify(t)).join(',\n')}\n]\n`);
  console.log(`${towns.length} towns, ${fs.statSync(out).size} bytes`);
}

module.exports = { build, encode, simplify };
