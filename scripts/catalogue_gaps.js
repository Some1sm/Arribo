// Which lines does an operator's data have that /api/lines does not list?
//
//   node scripts/catalogue_gaps.js --url http://127.0.0.1:3000 \
//       --source fgc=fgc.zip --source gencat_bus=data/gtfs/gencat_bus.db ...
//   node scripts/catalogue_gaps.js --lines lines.json --source ...   (a saved /api/lines answer)
//
// A source is <provider>=<GTFS zip, folder of GTFS .txt files, imported .db,
// or .json list of {code, routeId, name}>. The provider name of a source the
// server imports is its agencyId; any other name is a source we do not import.
// Nothing is downloaded: fetch the files yourself, with each site's robots.txt
// (docs/research/catalonia-2026/13-missing-lines.md says where they are).
//
// It prints the routes that are neither listed nor already explained in
// docs/research/catalonia-2026/13-missing-lines.explained.json, the
// explanations that no longer apply, and listed lines with no departures in
// the next 7 days. It exits 1 when there is something new.
'use strict';

const fs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');

const ROOT = path.join(__dirname, '..');
const EXPLAINED = 'docs/research/catalonia-2026/13-missing-lines.explained.json';
// The same box the server cuts the Renfe and Generalitat timetables with.
const CATALONIA = { minLat: 40.5, maxLat: 42.9, minLon: 0.15, maxLon: 3.4 };
const GROUPS = ['add', 'same', 'ended', 'season', 'not-public', 'unknown'];

// ---- reading GTFS ------------------------------------------------------

function unzip(buffer) {
  let end = buffer.length - 22;
  while (end >= 0 && buffer.readUInt32LE(end) !== 0x06054b50) end -= 1;
  if (end < 0) throw new Error('not a zip file');
  let at = buffer.readUInt32LE(end + 16);
  const files = new Map();
  for (let n = buffer.readUInt16LE(end + 10); n > 0; n -= 1) {
    const method = buffer.readUInt16LE(at + 10);
    const size = buffer.readUInt32LE(at + 20);
    const nameLen = buffer.readUInt16LE(at + 28);
    const local = buffer.readUInt32LE(at + 42);
    const name = buffer.toString('utf8', at + 46, at + 46 + nameLen);
    at += 46 + nameLen + buffer.readUInt16LE(at + 30) + buffer.readUInt16LE(at + 32);
    const start = local + 30 + buffer.readUInt16LE(local + 26) + buffer.readUInt16LE(local + 28);
    files.set(path.basename(name), () => {
      const raw = buffer.subarray(start, start + size);
      return (method === 8 ? zlib.inflateRawSync(raw) : raw).toString('utf8');
    });
  }
  return files;
}

function folder(dir) {
  return new Map(fs.readdirSync(dir).map((name) => [name, () => fs.readFileSync(path.join(dir, name), 'utf8')]));
}

function splitCsv(line) {
  if (!line.includes('"')) return line.split(',').map((v) => v.trim());
  const out = [];
  let value = '';
  let quoted = false;
  for (let i = 0; i < line.length; i += 1) {
    const c = line[i];
    if (c === '"') {
      if (quoted && line[i + 1] === '"') { value += '"'; i += 1; } else quoted = !quoted;
    } else if (c === ',' && !quoted) { out.push(value.trim()); value = ''; } else value += c;
  }
  out.push(value.trim());
  return out;
}

// eachRow calls fn with one object per data row. GTFS allows line breaks inside
// quotes; no feed here uses them.
function eachRow(files, name, fn) {
  const read = files.get(name);
  if (!read) return;
  const text = read();
  let header = null;
  for (let at = text.charCodeAt(0) === 0xfeff ? 1 : 0; at < text.length;) {
    let end = text.indexOf('\n', at);
    if (end < 0) end = text.length;
    const line = text.slice(at, text[end - 1] === '\r' ? end - 1 : end);
    at = end + 1;
    if (!line) continue;
    const values = splitCsv(line);
    if (!header) { header = values; continue; }
    const row = {};
    for (let i = 0; i < header.length; i += 1) row[header[i]] = values[i] ?? '';
    fn(row);
  }
}

// tables returns the parts of a timetable the comparison needs.
function gtfsTables(files) {
  const all = (name) => { const out = []; eachRow(files, name, (r) => out.push(r)); return out; };
  return {
    agencies: all('agency.txt'), routes: all('routes.txt'), stops: all('stops.txt'), trips: all('trips.txt'),
    calendar: all('calendar.txt'), dates: all('calendar_dates.txt'),
    eachStopTime: (fn) => eachRow(files, 'stop_times.txt', fn),
  };
}

function dbTables(file) {
  const { DatabaseSync } = require('node:sqlite');
  const db = new DatabaseSync(file, { readOnly: true });
  const all = (sql) => db.prepare(sql).all();
  return {
    // The importer's agency_id column holds our provider name, not GTFS's.
    agencies: all('SELECT gtfs_agency_id AS agency_id, name AS agency_name FROM agencies'),
    routes: all(`SELECT route_id, gtfs_agency_id AS agency_id, short_name AS route_short_name,
      long_name AS route_long_name, route_type FROM routes`),
    stops: all('SELECT stop_id, name AS stop_name, lat AS stop_lat, lon AS stop_lon FROM stops'),
    trips: all('SELECT trip_id, route_id, service_id FROM trips'),
    calendar: all('SELECT * FROM calendar'),
    dates: all('SELECT * FROM calendar_dates'),
    eachStopTime: (fn) => { for (const r of db.prepare('SELECT trip_id, stop_id, stop_sequence FROM stop_times').iterate()) fn(r); },
  };
}

// ---- which routes a source has -----------------------------------------

const DAYS = ['sunday', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday'];

// activeServices is the service ids that run on at least one of the 7 days
// from day (YYYY-MM-DD).
function activeServices(tables, day) {
  const week = [];
  for (let i = 0; i < 7; i += 1) {
    const d = new Date(`${day}T12:00:00Z`);
    d.setUTCDate(d.getUTCDate() + i);
    week.push({ date: d.toISOString().slice(0, 10).replaceAll('-', ''), weekday: DAYS[d.getUTCDay()] });
  }
  const exceptions = new Map();
  for (const r of tables.dates) exceptions.set(`${r.service_id}|${r.date}`, Number(r.exception_type));
  const active = new Set();
  for (const r of tables.calendar) {
    for (const { date, weekday } of week) {
      if (Number(r[weekday]) === 1 && date >= r.start_date && date <= r.end_date
        && exceptions.get(`${r.service_id}|${date}`) !== 2) active.add(r.service_id);
    }
  }
  const inWeek = new Set(week.map((w) => w.date));
  for (const r of tables.dates) if (Number(r.exception_type) === 1 && inWeek.has(String(r.date))) active.add(r.service_id);
  return active;
}

// sourceRoutes returns one entry per route with a stop in the box: its code,
// its longest trip's ends and whether it runs in the week after day.
function sourceRoutes(tables, day, box = CATALONIA) {
  const agencies = new Map(tables.agencies.map((a) => [a.agency_id, a.agency_name]));
  const stops = new Map(tables.stops.map((s) => [s.stop_id, s]));
  const inBox = (s) => s && Number(s.stop_lat) >= box.minLat && Number(s.stop_lat) <= box.maxLat
    && Number(s.stop_lon) >= box.minLon && Number(s.stop_lon) <= box.maxLon;
  const trips = new Map();
  for (const t of tables.trips) trips.set(t.trip_id, { route: t.route_id, service: t.service_id, n: 0, first: null, last: null, inside: false });
  tables.eachStopTime((r) => {
    const t = trips.get(r.trip_id);
    if (!t) return;
    const seq = Number(r.stop_sequence);
    t.n += 1;
    if (!t.first || seq < t.first.seq) t.first = { seq, id: r.stop_id };
    if (!t.last || seq > t.last.seq) t.last = { seq, id: r.stop_id };
    if (!t.inside && inBox(stops.get(r.stop_id))) t.inside = true;
  });
  const active = activeServices(tables, day);
  const routes = new Map();
  for (const t of trips.values()) {
    let r = routes.get(t.route);
    if (!r) routes.set(t.route, r = { trips: 0, thisWeek: false, inside: false, best: null });
    r.trips += 1;
    if (active.has(t.service)) r.thisWeek = true;
    if (t.inside) r.inside = true;
    if (!r.best || t.n > r.best.n) r.best = t;
  }
  const name = (end) => (end ? stops.get(end.id)?.stop_name || end.id : '');
  const out = [];
  for (const row of tables.routes) {
    const r = routes.get(row.route_id);
    if (!r || !r.inside) continue;
    out.push({
      routeId: row.route_id,
      code: row.route_short_name || row.route_id,
      name: (row.route_long_name || '').replace(/\s+/g, ' '),
      type: Number(row.route_type),
      agency: agencies.get(row.agency_id) || '',
      from: name(r.best.first),
      to: name(r.best.last),
      trips: r.trips,
      thisWeek: r.thisWeek,
    });
  }
  return out;
}

function readSource(spec, day) {
  const eq = spec.indexOf('=');
  if (eq < 1) throw new Error(`--source wants provider=file, got ${spec}`);
  const provider = spec.slice(0, eq);
  const file = spec.slice(eq + 1);
  if (file.endsWith('.json')) {
    const routes = JSON.parse(fs.readFileSync(file, 'utf8'))
      .map((r) => ({ thisWeek: true, ...r, code: String(r.code), routeId: String(r.routeId ?? r.code) }));
    return { provider, routes };
  }
  let tables;
  if (file.endsWith('.db')) tables = dbTables(file);
  else if (fs.statSync(file).isDirectory()) tables = gtfsTables(folder(file));
  else tables = gtfsTables(unzip(fs.readFileSync(file)));
  return { provider, routes: sourceRoutes(tables, day) };
}

// ---- comparison --------------------------------------------------------

// isListed reports whether the catalogue has the route under its provider: the
// server's ids are GTFS short names, or the route_id when two routes of the
// Generalitat share one.
function listedIndex(lines) {
  const index = new Set();
  for (const l of lines) {
    for (const v of [l.id, l.code]) index.add(`${l.agencyId}|${String(v).toLowerCase()}`);
  }
  return index;
}

const isListed = (index, provider, route) => [route.code, route.routeId]
  .some((v) => index.has(`${provider}|${String(v).toLowerCase()}`));

// matches reports whether an explanation covers a route: by route_id, or by
// code when it names none. "*" covers a whole provider.
function matches(entry, provider, route) {
  if (entry.provider !== provider) return false;
  if (entry.routeIds) return entry.routeIds.includes(route.routeId);
  return entry.codes.includes('*') || entry.codes.includes(route.code);
}

function compare(lines, sources, explained) {
  const index = listedIndex(lines);
  const fresh = [];
  const used = new Set();
  const counts = [];
  for (const { provider, routes } of sources) {
    const count = { provider, routes: routes.length, listed: 0, explained: 0, fresh: 0, idle: [] };
    const seen = new Set();
    for (const route of routes) {
      if (isListed(index, provider, route)) {
        count.listed += 1;
        if (!route.thisWeek) count.idle.push(route.code);
        continue;
      }
      // Feeds with one route per variant (Renfe) give one line per code.
      const key = `${route.code}|${route.from}|${route.to}`;
      const entry = explained.find((e) => matches(e, provider, route));
      if (entry) { used.add(entry); count.explained += 1; continue; }
      if (seen.has(key)) continue;
      seen.add(key);
      fresh.push({ provider, ...route });
      count.fresh += 1;
    }
    // A code that runs in another variant is not idle.
    const running = new Set(routes.filter((r) => r.thisWeek).map((r) => r.code));
    count.idle = [...new Set(count.idle)].filter((c) => !running.has(c));
    counts.push(count);
  }
  const providers = new Set(sources.map((s) => s.provider));
  const stale = explained.filter((e) => providers.has(e.provider) && !used.has(e));
  return { fresh, stale, counts };
}

function checkExplained(explained) {
  for (const e of explained) {
    if (!e.provider || !(e.codes || e.routeIds) || !GROUPS.includes(e.group) || !e.why) {
      throw new Error(`bad explanation: ${JSON.stringify(e)} (provider, codes or routeIds, why, group of ${GROUPS.join('/')})`);
    }
  }
  return explained;
}

function report({ fresh, stale, counts }) {
  const out = [];
  for (const c of counts) {
    out.push(`${c.provider}: ${c.routes} routes, ${c.listed} listed, ${c.explained} explained, ${c.fresh} new`);
    if (c.idle.length) out.push(`  listed, no departures in 7 days: ${c.idle.join(' ')}`);
  }
  if (fresh.length) out.push('', 'New (neither listed nor explained):');
  for (const r of fresh) {
    out.push(`  ${r.provider} ${r.code} [${r.routeId}] ${r.from || r.name} - ${r.to || ''}`
      + `${r.agency ? ` (${r.agency})` : ''}${r.thisWeek ? '' : ' - no departures in 7 days'}`);
  }
  if (stale.length) out.push('', 'Explanations that match nothing any more:');
  for (const e of stale) out.push(`  ${e.provider} ${(e.codes || e.routeIds).join(' ')}: ${e.why}`);
  return out.join('\n');
}

async function main(argv) {
  const args = { source: [], day: new Date().toISOString().slice(0, 10), explained: path.join(ROOT, EXPLAINED) };
  for (let i = 0; i < argv.length; i += 2) {
    const key = argv[i].replace(/^--/, '');
    if (!['url', 'lines', 'source', 'date', 'explained'].includes(key) || argv[i + 1] === undefined) {
      throw new Error(`unknown or empty option ${argv[i]}`);
    }
    if (key === 'source') args.source.push(argv[i + 1]);
    else args[key === 'date' ? 'day' : key] = argv[i + 1];
  }
  if (!args.source.length || !(args.url || args.lines)) {
    throw new Error('usage: catalogue_gaps.js (--url <server> | --lines <file>) --source provider=file ... [--date YYYY-MM-DD]');
  }
  let answer;
  if (args.lines) answer = JSON.parse(fs.readFileSync(args.lines, 'utf8'));
  else {
    const res = await fetch(new URL('/api/lines', args.url));
    if (!res.ok) throw new Error(`/api/lines answered ${res.status}`);
    answer = await res.json();
  }
  const explained = checkExplained(JSON.parse(fs.readFileSync(args.explained, 'utf8')));
  const result = compare(answer.lines, args.source.map((s) => readSource(s, args.day)), explained);
  console.log(report(result));
  return result.fresh.length ? 1 : 0;
}

if (require.main === module) {
  main(process.argv.slice(2)).then(
    (code) => { process.exitCode = code; },
    (err) => { console.error(err.message); process.exitCode = 2; },
  );
}

module.exports = { EXPLAINED, unzip, folder, gtfsTables, splitCsv, activeServices, sourceRoutes, readSource, compare, checkExplained, report, main };
