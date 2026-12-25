#!/usr/bin/env node
/**
 * Tarragona's bus network since 22 December 2026, as a GTFS file.
 *
 * EMT Tarragona changed its lines and the national access point still has the
 * old ones. EMT publishes the new ones on its own site, as a timetable in PDF
 * and a map with the stops of each line:
 *   https://www.emtanemambtu.com/noticies/nova-xarxa-dautobusos
 *   http://emtanemambtu.cat/about/horaris-especials-per-festes/
 *
 *   node scripts/build_tarragona_timetable.js <folder> <old.db> src/data/gtfs/emt_tarragona.zip
 *
 * The folder has, for each line, `<line>.kml` (its map, exported) and
 * `<line>.xml` (`mutool draw -F stext -o 20.xml l20.pdf`). old.db is the
 * timetable imported from the access point: its stop codes are kept, so that
 * the stops people have saved go on working. Nothing is made up: a head without a stop, a
 * stop far from its route or an hour that goes back ends the program.
 */
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { DatabaseSync } = require('node:sqlite');
const { pack } = require('./bundle_timetable');
const { pdfTables } = require('./lib/pdfTables');
const { readKml, metres, along, withDetour } = require('./lib/mapLine');

const FROM = '20261222', UNTIL = '20270531'; // the summer's timetable is another one
// Of the calendar of Catalonia (src/data/holidays.json); Tarragona's own two days are in summer.
const HOLIDAYS = ['20261225', '20261226', '20270101', '20270106', '20270326', '20270329', '20270501'];
// Ordre EDF/66/2026, the school calendar: Christmas and Easter, both ends included.
const NO_SCHOOL = [['20261222', '20270107'], ['20270320', '20270329']];
const EVES = ['20261224', '20261231'], FEASTS = ['20261225', '20270101'];

/** Long name, colour, and where each table's buses go; the last departures of the two eves, and those on each side of the pause of the two feasts. */
const LINES = {
  3: ['La Canonja - Torreforta - Tarragona', 'ffc000', { concordia: ['Colom', '21:06', '12:30', '17:28', 1], colom: ['La Canonja', '20:40', '12:30', '17:03'] }],
  5: ['Battestini - St. Salvador', 'ff0000', { battestini: ['St. Salvador', '20:06', '12:33', '17:10'], 'st salvador': ['Battestini', '20:32', '12:57', '17:33'] }],
  6: ['Campclar - Centre - St. Pere i St. Pau', '00b050', { campclar: ['St. Pere i St. Pau', '21:20', '13:14', '17:05'], 'coop tarraco': ['Campclar', '21:15', '12:59', '17:30'] }],
  8: ["Hospital Joan XXIII - Camí de la Cuixa - Vall de l'Arrabassada", '6600cc', { 'hospital joan xxiii': ["Vall de l'Arrabassada", '20:55', '13:01', '17:09'], estadi: ['Hospital Joan XXIII', '21:01', '13:02', '17:11'] }],
  11: ["Boscos - Enric d'Ossó", '0099ff', { 'enric d osso': ['Boscos', '21:11', '12:52', '17:32'], 'els boscos': ["Enric d'Ossó", '21:03', '12:47', '18:06'] }],
  12: ["La Mora - Enric d'Ossó", 'ffcccc', { 'enric d osso': ['La Mora', '20:52', '12:56', '18:45'], ferran: ["Enric d'Ossó", '20:57', '11:54', '17:21'] }],
  13: ['Entrepins - Estació', '97003d', { estacio: ['Entrepins', '21:00', '12:18', '17:28'], entrepins: ['Estació', '20:20', '12:43', '17:53'] }],
  20: ['Estació - Av. Catalunya - Pg. Torroja - Estació', '0097a7', { estacio: ['Cap Muralles - Estació', '20:35', '13:12', '17:22'] }],
  22: ['Hospital Joan XXIII - El Serrallo', 'ff33cc', { 'el serrallo': ['Hospital Joan XXIII', '21:21', '12:33', '17:04'], 'pont i gol': ['El Serrallo', '21:23', '13:10', '17:39'] }],
  34: ['Colom - Torreforta - La Floresta - Les Gavarres', 'cc6600', { 'les gavarres sortides': ['Colom', '21:19', '13:22', '17:17'], colom: ['Les Gavarres', '20:59', '13:17', '17:12'] }],
  41: ['Zona Educacional - Estació', '003399', { estacio: ['Zona Educacional', '21:20'], politecnic: ['Estació', '21:15'] }],
  42: ['Complex Educatiu - Pere Martell', '99ccff', { 'complex educatiu': ['Pere Martell'], 'pere martell': ['Complex Educatiu'] }],
  43: ['Complex Educatiu - Barris de Ponent', '7e71b1', { 'complex educatiu': ['Barris de Ponent'], bonavista: ['Complex Educatiu'] }],
  54: ['Bonavista - Pl. Imperial Tàrraco - Cooperativa Tàrraco', 'ff0000', { bonavista: ['Cooperativa Tàrraco', '21:05', '13:14', '17:32'], 'coop tarraco': ['Bonavista', '21:15', '13:01', '17:14'] }],
  55: ['Estació - St. Pere i St. Pau - Mas Pastor', '969696', { estacio: ['Mas Pastor', '20:53', '12:25', '17:40'], 'mas pastor': ['Estació', '20:53', '11:20', '17:40'] }],
  71: ['Pl. Imperial Tàrraco - St. Pere i St. Pau - St. Salvador', '', { 'pl imperial tarraco': ['St. Salvador'], 'st salvador': ['Pl. Imperial Tàrraco'] }],
  72: ['Pl. Imperial Tàrraco - Torreforta - Bonavista - Les Gavarres - La Floresta', '', { 'pl imperial tarraco': ['Bonavista'], bonavista: ['Pl. Imperial Tàrraco'] }],
  73: ['Pl. Imperial Tàrraco - Boscos - La Mora', '', { 'pl imperial tarraco': ['La Mora'], 'la mora': ['Pl. Imperial Tàrraco'] }],
  85: ['Battestini - St. Salvador', 'e6b9b8', { battestini: ['St. Salvador', '21:17', '12:43', '17:02'], 'st salvador': ['Battestini', '21:11', '13:05', '17:23'] }],
};
const DARK = new Set(['6600cc', '97003d', '003399', '0097a7']);

// What the PDFs, the maps and the old file write in another way.
const SAME = {
  casanova: 'rafael de casanova', 'i formiguera': 'carrasco i formiguera', 'poligon sentit centre': 'poligon', cubertain: 'pierre de coubertin',
  'les gavarres': 'les gavarres sortides', 'les gavarres d': 'les gavarres arribades', 'frai antoni cardona i grau 1': 'frai antoni cardona i grau 16',
  'frai antoni cardona i grau': 'frai antoni cardona i grau 16', 'ss francoli': 's s francoli', 'escola bonavista': 'escoles bonavista',
  'urugai 1': 'uruguai 1', 'urugai 2': 'uruguai 2', 'pl dels carros': 'pl carros', 'alzina del mas': 'alzina del mas 14',
};
const TYPOS = [[/Roqé\b/, 'Roqué'], [/Barrquer/, 'Barraquer'], [/Urugai/, 'Uruguai'], [/Mozz/, 'Moz'], [/Esglèsia/, 'Església'], [/C\.I\. /, 'Carrasco i '], [/Riu Clar/, 'Riuclar'],
  [/ ?\(sentit Centre\)/, ''], [/Francoli$/, 'Francolí'], [/^Poligon/, 'Polígon'], [/Valencia/, 'València'], [/([^,]) (\d+)$/, '$1, $2'], [/Battestini, /, 'Battestini '], [/N-, /, 'N-'],
  [/(Llevantina), /, '$1 '], [/Masricard/, 'Masricart'], [/Poliesp/, 'Polisp'], [/Beneficencia/, 'Beneficència'], [/Frai Antoni Cardona i Grau,.*/, 'Fra Antoni Cardona i Grau, 16'],
  [/Gavarres D$/, 'Gavarres (arribades)'], [/Barbera$/, 'Barberà'], [/^Arrabassada/, "L'Arrabassada"], [/^Casanova/, 'Rafael de Casanova'], [/^l'/, "L'"], [/^La Móra/, 'La Mora'], [/L'Arrabasada/, "L'Arrabassada"]];

const simple = (s) => {
  const t = s.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/pl\.?\s*imp\.?(erial)?\s*\.?/g, 'pl imperial ').replace(/\bsant\b/g, 'st')
    .replace(/\bsanta\b|^st(?=\.? tecla)/g, 'sta').replace(/\b(av|c|crta|ctra)\b\.?( de )?/g, '').replace(/^l'\s?/, '').replace(/[^a-z0-9]+/g, ' ').trim();
  return SAME[t] || t;
};
const place = (s) => simple(s).replace(/ \d+$/, '');
function apart(a, b) { // 0 the same name, 1 nothing in common
  a = simple(a); b = simple(b);
  if (a === b) return 0;
  let row = Array.from({ length: b.length + 1 }, (_, j) => j);
  for (let i = 1; i <= a.length; i++) {
    const next = [i];
    for (let j = 1; j <= b.length; j++) next[j] = Math.min(row[j] + 1, next[j - 1] + 1, row[j - 1] + (a[i - 1] !== b[j - 1]));
    row = next;
  }
  const numbers = (x) => (x.match(/\d+/g) || []).join();
  return row[b.length] / Math.max(a.length, b.length) + (numbers(a) !== numbers(b) ? 0.25 : 0);
}

const [folder, oldFile, target] = process.argv.slice(2);
if (!target) { console.error('usage: build_tarragona_timetable.js <folder> <old.db> <out.zip>'); process.exit(2); }
const maps = Object.fromEntries(Object.keys(LINES).map((l) => [l, readKml(fs.readFileSync(path.join(folder, `${l}.kml`), 'utf8'))]));
const marks = Object.entries(maps).flatMap(([line, m]) => m.stops.map((s) => ({ ...s, line })));
const db = new DatabaseSync(oldFile, { readOnly: true });
const oldStops = db.prepare('SELECT stop_id AS id, name, lat, lon FROM stops').all().map((s) => ({ id: s.id, name: s.name, at: [s.lat, s.lon] }));
/** The old file's trips of a line, one for each sequence of stops. */
function oldTrips(route) {
  const seen = new Map();
  for (const t of db.prepare('SELECT trip_id, direction_id AS direction FROM trips WHERE route_id = ?').all(route)) {
    const stops = db.prepare('SELECT stop_id FROM stop_times WHERE trip_id = ? ORDER BY stop_sequence').all(t.trip_id).map((s) => s.stop_id);
    seen.set(stops.join(), { direction: t.direction, stops: new Set(stops) });
  }
  return [...seen.values()];
}

/** The mark on the maps of each head of a table: by name, by where its bus goes, and by the way there. */
function marksOf(line, heads) {
  const bound = place(heads.at(-1));
  let before = null;
  const trail = [];
  for (const head of heads) {
    const here = marks.map((m) => {
      const name = apart(head, m.name);
      if (name > 0.34) return null;
      const side = m.line !== line ? 250 : !m.to ? 20 : apart(place(m.to.split('>').pop()), bound) < 0.45 ? 0 : 500;
      return { m, own: name * 1500 + side };
    }).filter(Boolean);
    if (!here.length) throw new Error(`line ${line}: "${head}" is on no map`);
    for (const x of here) {
      x.cost = x.own; x.from = null;
      if (!before) continue;
      x.cost = Infinity;
      for (const b of before) {
        const far = metres(b.m.at, x.m.at), cost = b.cost + x.own + far * 0.6 + (far < 8 ? 400 : 0);
        if (cost < x.cost) { x.cost = cost; x.from = b; }
      }
    }
    trail.push(before = here);
  }
  let x = before.reduce((a, b) => (b.cost < a.cost ? b : a));
  const out = [];
  for (; x; x = x.from) out.unshift(x.m);
  return out;
}

const DAYS = /FEINERS|DISSABTESIFESTIUS|DISSABTES|DIUMENGESIFESTIUS/g;
const patterns = [];
for (const [line, [, , ways]] of Object.entries(LINES)) {
  const tables = pdfTables(fs.readFileSync(path.join(folder, `${line}.xml`), 'utf8')), perPage = {};
  for (const table of tables) {
    const nth = perPage[table.page] = (perPage[table.page] ?? -1) + 1;
    const days = table.side.match(DAYS) || table.side.replace(/A/g, '').match(DAYS); // the notes A of line 3 are among the letters
    if (!days) throw new Error(`line ${line}, page ${table.page}: no days in ${table.side}`);
    const way = ways[place(table.heads[0])];
    if (!way) throw new Error(`line ${line}: a table from ${table.heads[0]}`);
    patterns.push({ line, way, days: days[nth] || days[0], ...table, marks: marksOf(line, table.heads) });
  }
}

// A stop: a mark of the maps, with the old file's code when it was there already.
const codes = new Map(), stops = new Map();
for (const p of patterns) {
  const route = p.line.padStart(2, '0');
  const like = (t) => p.marks.filter((m) => oldStops.some((o) => t.stops.has(o.id) && metres(o.at, m.at) < 60 && apart(o.name, m.name) < 0.4)).length;
  p.old = oldTrips(route).map((t) => ({ ...t, like: like(t) })).sort((a, b) => b.like - a.like)[0];
  p.route = route;
  p.marks.forEach((m, i) => {
    const known = oldStops.map((o) => {
      const far = metres(o.at, m.at), name = apart(o.name, p.heads[i]);
      return { o, far, name, cost: far + name * 250 - (p.old?.stops.has(o.id) ? 60 : 0) };
    }).filter((x) => x.far < 6 || (x.far < 100 && x.name < 0.4)).sort((a, b) => a.cost - b.cost)[0];
    const key = `${m.line}|${m.name}|${m.to}`;
    if (!codes.has(key)) codes.set(key, { m, votes: [], heads: [] });
    if (known) codes.get(key).votes.push(known);
    codes.get(key).heads.push(p.heads[i]);
  });
}
const slug = (s) => simple(s).replace(/ /g, '-');
const claimed = new Map();
for (const c of codes.values()) {
  c.known = c.votes.sort((a, b) => a.cost - b.cost)[0];
  if (c.known) claimed.set(c.known.o.id, [...(claimed.get(c.known.o.id) || []), c]);
}
// Two stops of different names cannot be the same old one: the nearest keeps the code.
for (const list of claimed.values()) {
  const best = list.reduce((a, b) => (b.known.far + b.known.name * 100 < a.known.far + a.known.name * 100 ? b : a));
  for (const c of list) if (c !== best && metres(c.m.at, best.m.at) > 25 && apart(c.m.name, best.m.name) > 0.2) c.known = null;
}
const fresh = [];
for (const c of codes.values()) {
  let id = c.known?.o.id;
  const plainName = TYPOS.reduce((s, [a, b]) => s.replace(a, b), c.heads[0]);
  if (!id) {
    const twin = fresh.find((f) => apart(f.m.name, c.m.name) < 0.05 && metres(f.m.at, c.m.at) < 15);
    if (!twin) fresh.push(c);
    id = twin ? twin.id : `emt-${slug(plainName)}`;
  }
  c.id = id;
  const old = c.known?.o, seen = stops.get(id);
  let name = plainName;
  if (old && simple(old.name) === simple(name)) name = old.name;
  if (seen && !old && metres(seen.at, c.m.at) > 25) throw new Error(`two stops ${id}`);
  if (!seen) stops.set(id, { id, name, at: old && metres(old.at, c.m.at) < 15 ? old.at : c.m.at });
}

const clock = (m) => { const [h, n] = m.split(':').map(Number); return h * 60 + n; };
const hms = (m) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}:00`;
const trips = [], times = [], shapes = [], shapeIds = new Map(), report = [];
const spur = (line, name) => maps[line].lines.find((l) => name.test(l.name)).points;
/** The line drawn for the stops of a trip, with the detours that some of its buses take. */
function shapeOf(p, ids, at) {
  const key = `${p.route}|${ids.join()}`;
  if (shapeIds.has(key)) return shapeIds.get(key);
  const drawn = maps[p.line].lines.map((l) => l.points), tries = [...drawn];
  if (p.line === '3') {
    const night = maps[43].lines.map((l) => l.points);
    for (const d of drawn.slice(0, 2)) for (const way of [...drawn.slice(2), ...night.map((n) => along(n, at.slice(...nightPart(ids))).points)]) tries.push(withDetour(d, way));
  }
  if (p.line === '71') { // its map goes round Sant Salvador the other way than its timetable: line 5 has the same streets
    const end = ids.findIndex((id) => simple(stops.get(id).name) === 'ebre');
    if (end > 1 && end < 9) tries.push(...maps[5].lines.map((l) => withDetour(drawn[0], along(l.points, at.slice(0, end + 1)).points)));
  }
  if (p.line === '72') tries.push(drawn[0].toReversed()); // drawn the other way round
  if (p.line === '73') { // its way back is drawn from Tamarit: line 12 has the streets before
    const end = ids.findIndex((id) => simple(stops.get(id).name) === 'tamarit');
    if (end > 0 && end < 9) tries.push([...maps[12].lines.map((l) => along(l.points, at.slice(0, end + 1))).sort((a, b) => a.off - b.off)[0].points, ...drawn[1]]);
  }
  if (p.line === '8') for (const d of drawn.slice(0, 2)) tries.push(withDetour(d, spur(8, /anada Hospital/)), [...d, ...spur(8, /anada Hospital/)], [...spur(8, /tornada Institut/), ...d]);
  let best = tries.map((l) => along(l, at)).sort((a, b) => a.off - b.off)[0];
  // The night lines are drawn as one loop, or one way continues on the other's.
  if (best.off > 100) best = tries.flatMap((a) => tries.map((b) => along([...a, ...b], at))).concat(best).sort((a, b) => a.off - b.off)[0];
  if (best.off > 100) throw new Error(`line ${p.line} to ${p.way[0]}: a stop is ${best.off.toFixed(0)} m from its route`);
  const id = `${p.route}-${shapeIds.size + 1}`;
  shapeIds.set(key, id);
  report.push(`${p.line} to ${p.way[0]}: ${ids.length} stops, the farthest from its route ${best.off.toFixed(0)} m`);
  best.points.forEach((q, i) => shapes.push([id, q[0].toFixed(5), q[1].toFixed(5), i]));
  return id;
}
/** Line 3 at night goes by Campclar, as line 43 does. */
function nightPart(ids) {
  const names = ids.map((id) => simple(stops.get(id).name)), a = names.indexOf('nou vial'), b = names.indexOf('col legi');
  return a < 0 || b < 0 ? [0, 2] : [Math.min(a, b), Math.max(a, b) + 1];
}

const used = new Set(), perService = {};
for (const p of patterns) {
  const ids = p.marks.map((m) => codes.get(`${m.line}|${m.name}|${m.to}`).id);
  const places = p.marks.map((m, i) => ({ id: ids[i], at: stops.get(ids[i]).at }));
  const others = Object.values(LINES[p.line][2]);
  const direction = others.length === 1 ? 0 : p.old && p.old.like > p.marks.length / 2 ? p.old.direction : others.indexOf(p.way);
  p.direction = direction;
  let last = -Infinity;
  const [, eve, noon, afternoon, column = 0] = p.way;
  p.rows.forEach((row, n) => {
    let now = -Infinity;
    const at = row.at.map((m) => {
      if (m === null) return null;
      while (m < now - 720 || m < last - 720) m += 1440;
      if (m < now) throw new Error(`line ${p.line}, page ${p.page}, row ${n + 1}: ${hms(m)} after ${hms(now)}`);
      return now = m;
    });
    last = at.find((m) => m !== null);
    const service = p.days === 'FEINERS' ? (row.note === 'L' ? ['lectius'] : ['feiners']) : p.days === 'DISSABTES' ? ['dissabtes'] : p.days === 'DIUMENGESIFESTIUS' ? ['festius'] : ['nit'];
    const start = at[column] ?? last;
    if (service[0] === 'feiners' && eve && start <= clock(eve) + 3) service.push('vigilies');
    if (service[0] === 'festius' && noon && (start <= clock(noon) + 3 || start >= clock(afternoon) - 3)) service.push('nadal');
    if (service[0] === 'nit' && start >= 60) service.push('nit-nadal');
    const kept = places.map((s, i) => ({ ...s, m: at[i] })).filter((s) => s.m !== null);
    const shape = shapeOf(p, kept.map((s) => s.id), kept.map((s) => s.at));
    for (const s of service) {
      const id = `${p.route}-${direction}-${s}-${n + 1}`;
      if (used.has(id)) throw new Error(`two trips ${id}`);
      used.add(id);
      perService[s] = (perService[s] || 0) + 1;
      trips.push([p.route, s, id, p.way[0], direction, shape]);
      kept.forEach((k, i) => times.push([id, hms(k.m), hms(k.m), k.id, i]));
    }
  });
}
for (const r of new Set(patterns.map((p) => p.line))) {
  const two = new Set(patterns.filter((p) => p.line === r).map((p) => p.direction));
  if (two.size !== Object.keys(LINES[r][2]).length) throw new Error(`line ${r}: both ways have direction ${[...two]}`);
}

const services = { feiners: '1111100', lectius: '1111100', dissabtes: '0000010', festius: '0000001', nit: '0000011', vigilies: '0000000', nadal: '0000000', 'nit-nadal': '0000000' };
const dates = [];
const day = (d) => new Date(Date.UTC(Number(d.slice(0, 4)), Number(d.slice(4, 6)) - 1, Number(d.slice(6, 8))));
const text = (d) => d.toISOString().slice(0, 10).replaceAll('-', '');
for (let d = day(FROM); text(d) <= UNTIL; d = new Date(d.getTime() + 86400000)) {
  const at = text(d), week = (d.getUTCDay() + 6) % 7, holiday = HOLIDAYS.includes(at);
  const runs = {
    feiners: week < 5 && !holiday && !EVES.includes(at), lectius: week < 5 && !holiday && !NO_SCHOOL.some(([a, b]) => at >= a && at <= b),
    dissabtes: week === 5 && !holiday, festius: (week === 6 || holiday) && !FEASTS.includes(at), nit: (week > 4 || holiday) && !FEASTS.includes(at),
    vigilies: EVES.includes(at), nadal: FEASTS.includes(at), 'nit-nadal': FEASTS.includes(at),
  };
  for (const [s, on] of Object.entries(runs)) if (on !== (services[s][week] === '1')) dates.push([s, at, on ? 1 : 2]);
}
const cell = (v) => (/[",]/.test(String(v)) ? `"${String(v).replaceAll('"', '""')}"` : String(v));
const file = (name, head, rows) => [name, [head, ...rows.map((r) => r.map(cell).join(','))].join('\n') + '\n'];
const files = [
  file('agency.txt', 'agency_id,agency_name,agency_url,agency_timezone,agency_lang', [['EMT', 'Empresa Municipal de Transports Públics de Tarragona', 'https://www.emtanemambtu.com', 'Europe/Madrid', 'ca']]),
  file('routes.txt', 'route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color',
    Object.entries(LINES).map(([l, [name, color]]) => [l.padStart(2, '0'), 'EMT', l, name, 3, color, DARK.has(color) ? 'FFFFFF' : '000000'])),
  file('trips.txt', 'route_id,service_id,trip_id,trip_headsign,direction_id,shape_id', trips),
  file('stops.txt', 'stop_id,stop_name,stop_lat,stop_lon', [...stops.values()].filter((s) => times.some((t) => t[3] === s.id)).map((s) => [s.id, s.name, s.at[0].toFixed(6), s.at[1].toFixed(6)])),
  file('stop_times.txt', 'trip_id,arrival_time,departure_time,stop_id,stop_sequence', times),
  file('calendar.txt', 'service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date', Object.entries(services).map(([s, w]) => [s, ...w, FROM, UNTIL])),
  file('calendar_dates.txt', 'service_id,date,exception_type', dates),
  file('shapes.txt', 'shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence', shapes),
];
fs.writeFileSync(target, pack(files));
console.log(report.join('\n'));
console.log(files.map(([name, t]) => `${name} ${t.split('\n').length - 2}`).join(', '), JSON.stringify(perService));
console.log(`${fresh.length} stops that the old file does not have:`, fresh.map((c) => c.id).join(', '));
