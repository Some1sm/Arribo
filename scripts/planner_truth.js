#!/usr/bin/env node
'use strict';
/*
 * The best trip the timetables allow, worked out slowly and simply, to compare
 * the planner with (docs/PLANNER_CHECK.md, "The 400 town pairs").
 *
 *   node scripts/planner_truth.js --db <DATA_DIR>/gtfs [--trips file] [--out truth.json]
 *     [--changes 4] [--only id,id] [--hidden lines.json] [--print] [--jobs 8]
 *
 * Every ride between two stops in a row of the day before, the day and the day
 * after is one connection. They are looked at once, by the time they leave: one
 * can be taken by who is on that trip already, or is at its stop in time. For
 * each number of changes a stop keeps when one can be there and how far one has
 * walked. Nothing is left out to save time, and the server's code is not used.
 */

const fs = require('fs');
const path = require('path');
const { spawn } = require('child_process');
const { dist, madridInstant, addDays, serviceDayStart, fillTimes, openFeeds, Mataro, Detours } = require('./lib/plannerTimetables');

const args = { changes: '4' };
for (let i = 2; i < process.argv.length; i++) {
  const k = process.argv[i].replace(/^--/, '');
  args[k] = process.argv[i + 1] && !process.argv[i + 1].startsWith('--') ? process.argv[++i] : true;
}
/** The planner's own rules: metres and seconds. */
const DETOUR = 1.25;
const SPEED = 80;
const MAX_WALK = 2000;
const CHANGE_M = 400;
/** Seconds to change: in the street or on one platform, in a station, in the biggest one. */
const STREET_S = 120;
const STATION_S = 180;
const BIG_S = { 'renfe_rodalies|71801': 300 };
const SAME_STATION_M = 100;
const BOARD_S = 60;
const HOURS = 20;
const CHANGES = Number(args.changes);
const walkSecs = (m) => Math.round(m * DETOUR / SPEED * 60);

/** Stops of all timetables with their number, and who is close to whom. */
class Stops {
  constructor() {
    this.list = [];
    this.byKey = new Map();
    this.near = [];
    this.cells = new Map();
    this.detours = new Detours();
  }

  add(agency, s) {
    const key = `${agency}|${s.id}`;
    if (this.byKey.has(key)) return;
    this.byKey.set(key, this.list.length);
    const cell = `${Math.floor(s.lat * 100)},${Math.floor(s.lon * 100)}`;
    if (!this.cells.has(cell)) this.cells.set(cell, []);
    this.cells.get(cell).push(this.list.length);
    this.list.push({ agency, id: s.id, name: s.name, lat: s.lat, lon: s.lon, station: `${agency}|${s.station || s.id}`, rail: !!s.rail, said: new Map(), place: this.detours.place(s.lat, s.lon) });
  }

  within(lat, lon, metres) {
    const here = this.detours.place(lat, lon);
    const out = [];
    const r = Math.ceil(metres / 800);
    for (let y = -r; y <= r; y++) {
      for (let x = -r; x <= r; x++) {
        for (const i of this.cells.get(`${Math.floor(lat * 100) + y},${Math.floor(lon * 100) + x}`) || []) {
          const m = dist(lat, lon, this.list[i].lat, this.list[i].lon);
          if (m <= metres) out.push([i, this.detours.metresOf(here, this.list[i].place, m)]);
        }
      }
    }
    return out.filter(([, m]) => m !== null);
  }

  /** The seconds to change between two stops, walk of m metres included. */
  seconds(i, j, m) {
    const [a, b] = [this.list[i], this.list[j]];
    const said = Math.max(a.said.get(j) ?? -Infinity, b.said.get(i) ?? -Infinity);
    if (a.said.get(j) === -1 || b.said.get(i) === -1) return i === j ? STREET_S : null;
    if (said > 0) return Math.max(said, walkSecs(m));
    const inside = i === j ? a.rail && a.station === `${a.agency}|${a.id}` : a.rail || b.rail;
    return Math.max(inside ? STATION_S : STREET_S, BIG_S[a.station] || 0, BIG_S[b.station] || 0) + walkSecs(m);
  }

  /** Where one can change to after getting off at i: [stop, metres, seconds]. */
  changes(i) {
    if (this.near[i]) return this.near[i];
    const s = this.list[i];
    const out = this.within(s.lat, s.lon, CHANGE_M).filter(([j]) => this.list[j].station !== s.station);
    for (const j of this.stations.get(s.station)) {
      if (!out.some((x) => x[0] === j)) out.push([j, dist(s.lat, s.lon, this.list[j].lat, this.list[j].lon)]);
    }
    for (const j of s.said.keys()) if (!out.some((x) => x[0] === j)) out.push([j, dist(s.lat, s.lon, this.list[j].lat, this.list[j].lon)]);
    this.near[i] = out.map(([j, m]) => [j, this.list[j].station === s.station && m <= SAME_STATION_M ? 0 : m])
      .map(([j, m]) => [j, m, this.seconds(i, j, m)]).filter((x) => x[2] !== null);
    return this.near[i];
  }

  finish() {
    this.stations = new Map();
    this.list.forEach((s, i) => {
      if (!this.stations.has(s.station)) this.stations.set(s.station, []);
      this.stations.get(s.station).push(i);
    });
  }
}

class Truth {
  constructor(dir, hidden) {
    this.feeds = openFeeds(dir);
    this.hidden = new Set(hidden);
    this.stops = new Stops();
    for (const [agency, feed] of this.feeds) {
      const rail = new Set(feed.db.prepare(`SELECT DISTINCT st.stop_id AS id FROM routes r JOIN trips t ON t.route_id = r.route_id JOIN stop_times st ON st.trip_id = t.trip_id
        WHERE r.route_type IN (1, 2, 7, 12)`).all().map((s) => s.id));
      for (const s of feed.db.prepare("SELECT stop_id AS id, name, lat, lon, NULLIF(parent_station, '') AS station FROM stops WHERE lat != 0").all()) this.stops.add(agency, { ...s, rail: rail.has(s.id) });
      const said = feed.db.prepare("SELECT 1 FROM sqlite_master WHERE name = 'changes'").get() ? feed.db.prepare('SELECT from_stop_id AS a, to_stop_id AS b, sec FROM changes WHERE sec != 0').all() : [];
      const of = (id) => [this.stops.byKey.get(`${agency}|${id}`)].filter((i) => i !== undefined);
      for (const c of said) for (const a of of(c.a)) for (const b of of(c.b)) for (const [x, y] of [[a, b], [b, a]]) this.stops.list[x].said.set(y, Math.max(c.sec, this.stops.list[x].said.get(y) ?? -1));
    }
    this.mataro = new Mataro();
    for (const line of Object.values(this.mataro.seasons.winter)) {
      for (const d of Object.values(line.directions)) for (const s of d.stops) this.stops.add('mataro', { id: s.id, name: s.name, lat: s.lat, lon: s.lon });
    }
    this.stops.finish();
    this.trips = new Map();
    this.days = new Map();
  }

  /** All rides between two stops in a row of one service day, by time. */
  day(date) {
    if (this.days.has(date)) return this.days.get(date);
    if (this.days.size > 3) this.days.delete(this.days.keys().next().value);
    const start = serviceDayStart(date) / 1000;
    const rows = [];
    const add = (trip, calls) => {
      for (let i = 1; i < calls.length; i++) {
        if (calls[i - 1].dep === null || calls[i].arr === null) continue;
        // A trip with one time for all its stops goes only where it was booked.
        rows.push([start + calls[i - 1].dep, trip, i, calls[i - 1].stop, calls[i].stop, start + calls[i].arr]);
      }
    };
    for (const [agency, feed] of this.feeds) {
      if (agency === 'renfe_ld' || feed.expired(date)) continue;
      const places = new Map(feed.db.prepare('SELECT stop_id AS id, lat, lon FROM stops').all().map((s) => [s.id, s]));
      let cur = null;
      let calls = [];
      let on = false;
      const flush = () => {
        if (!cur || !on || calls.length < 2) return;
        if (calls[0].dep === calls[calls.length - 1].arr && dist(calls[0].lat, calls[0].lon, calls[calls.length - 1].lat, calls[calls.length - 1].lon) > 700) return;
        fillTimes(calls);
        add(cur, calls);
      };
      const meta = new Map(feed.db.prepare(`SELECT t.trip_id AS id, t.service_id AS service, r.route_id AS route, COALESCE(NULLIF(r.short_name, ''), r.route_id) AS line
        FROM trips t JOIN routes r ON r.route_id = t.route_id`).all().map((t) => [t.id, t]));
      for (const r of feed.db.prepare('SELECT trip_id AS trip, stop_id AS stop, arrival_sec AS arr, departure_sec AS dep FROM stop_times ORDER BY trip_id, stop_sequence').iterate()) {
        const id = `${agency}|${r.trip}`;
        if (id !== cur) {
          flush();
          const t = meta.get(r.trip);
          cur = id;
          calls = [];
          on = !!t && feed.runs(t.service, date) && !this.hidden.has(`${agency}:${t.line}`);
          if (on) this.trips.set(id, `${agency}:${t.line}`);
        }
        if (!on) continue;
        const p = places.get(r.stop);
        calls.push({ stop: this.stops.byKey.get(`${agency}|${r.stop}`), arr: r.arr ?? r.dep, dep: r.dep ?? r.arr, lat: p?.lat, lon: p?.lon });
      }
      flush();
    }
    for (const [id, line] of Object.entries(this.mataro.seasons.winter)) {
      for (const [d, dir] of Object.entries(line.directions)) {
        (dir.dayTrips[this.mataro.dayType(date)] || []).forEach((t, n) => {
          const trip = `mataro|${id}|${d}|${n}`;
          this.trips.set(trip, `mataro:${id}`);
          add(trip, dir.stops.map((s, i) => ({ stop: this.stops.byKey.get(`mataro|${s.id}`), arr: t.s[i], dep: t.s[i] })).filter((c) => c.arr != null));
        });
      }
    }
    rows.sort((a, b) => a[0] - b[0] || (a[1] < b[1] ? -1 : a[1] > b[1] ? 1 : a[2] - b[2]));
    const names = new Map();
    const ids = [];
    const out = { n: rows.length, dep: new Float64Array(rows.length), arr: new Float64Array(rows.length), from: new Int32Array(rows.length), to: new Int32Array(rows.length), trip: new Int32Array(rows.length), ids };
    rows.forEach(([dep, trip, , from, to, arr], i) => {
      let t = names.get(trip);
      if (t === undefined) {
        t = ids.length;
        ids.push(trip);
        names.set(trip, t);
      }
      out.dep[i] = dep; out.arr[i] = arr; out.from[i] = from ?? -1; out.to[i] = to ?? -1; out.trip[i] = t;
    });
    this.days.set(date, out);
    return out;
  }

  /** For each number of changes, the earliest arrival (epoch s) and its rides. */
  best(trip) {
    const date = trip.date.replace(/-/g, '');
    const start = Math.floor(madridInstant(date, trip.time) / 1000);
    const days = [this.day(addDays(date, -1)), this.day(date), this.day(addDays(date, 1))];
    const limit = MAX_WALK / DETOUR;
    const access = this.stops.within(trip.from.lat, trip.from.lon, limit).filter(([, m]) => m <= limit);
    const egress = new Map(this.stops.within(trip.to.lat, trip.to.lon, limit).filter(([, m]) => m <= limit));
    const rounds = CHANGES + 1;
    // at[k][stop]: [ready, metres, came from], sooner first and each with less walking.
    const at = Array.from({ length: rounds }, () => new Map());
    const arrive = (k, stop, ready, metres, from) => {
      let list = at[k].get(stop);
      if (!list) at[k].set(stop, list = []);
      if (list.some((l) => l[0] <= ready && l[1] <= metres)) return;
      list = list.filter((l) => !(l[0] >= ready && l[1] >= metres));
      list.push([ready, metres, from]);
      list.sort((a, b) => a[0] - b[0]);
      at[k].set(stop, list);
    };
    for (const [i, m] of access) arrive(0, i, start + walkSecs(m) + BOARD_S, m, null);
    const best = Array.from({ length: rounds }, () => null);
    const on = Array.from({ length: rounds }, () => new Map()); // trip -> [metres, came from, board stop, dep]
    const next = days.map((d) => { let i = 0; while (i < d.n && d.dep[i] < start) i++; return i; });
    for (;;) {
      let w = -1;
      for (let d = 0; d < 3; d++) if (next[d] < days[d].n && (w < 0 || days[d].dep[next[d]] < days[w].dep[next[w]])) w = d;
      if (w < 0) break;
      const d = days[w];
      const c = next[w]++;
      const dep = d.dep[c];
      if (dep > start + HOURS * 3600) break;
      const bound = Math.min(...best.filter(Boolean).map((b) => b.arrive));
      if (dep > bound && best[0]) break;
      if (dep > bound + 6 * 3600) break;
      const key = w * 1e8 + d.trip[c];
      for (let k = 0; k < rounds; k++) {
        let ride = on[k].get(key);
        const list = d.from[c] >= 0 ? at[k].get(d.from[c]) : null;
        if (list) {
          let got = null;
          for (const l of list) if (l[0] <= dep) got = l; else break;
          if (got && (!ride || got[1] < ride.metres)) {
            ride = { metres: got[1], before: got[2], board: d.from[c], dep, day: w, trip: d.ids[d.trip[c]] };
            on[k].set(key, ride);
          }
        }
        if (!ride || d.to[c] < 0) continue;
        const e = egress.get(d.to[c]);
        if (e !== undefined && ride.metres + e <= limit) {
          const a = d.arr[c] + walkSecs(e);
          if (!best[k] || a < best[k].arrive) best[k] = { arrive: a, ride, alight: d.to[c], arr: d.arr[c], metres: ride.metres + e };
        }
        if (k + 1 < rounds) {
          for (const [j, m, s] of this.stops.changes(d.to[c])) {
            if (ride.metres + m <= limit) arrive(k + 1, j, d.arr[c] + s, ride.metres + m, { ride, alight: d.to[c], arr: d.arr[c] });
          }
        }
      }
    }
    return best.map((b, k) => {
      if (!b || best.slice(0, k).some((x) => x && x.arrive <= b.arrive)) return null;
      const legs = [];
      for (let at2 = { ride: b.ride, alight: b.alight, arr: b.arr }; at2; at2 = at2.ride.before) {
        const s = this.stops.list;
        legs.unshift({ line: this.trips.get(at2.ride.trip), trip: at2.ride.trip, from: s[at2.ride.board].name, to: s[at2.alight].name, dep: at2.ride.dep, arr: at2.arr });
      }
      return { changes: k, arrive: b.arrive, minutes: Math.round((b.arrive - start) / 60), walk: Math.round(b.metres * DETOUR), legs };
    }).filter(Boolean);
  }
}

const clock = (s) => new Date(s * 1000).toLocaleTimeString('ca', { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit' });

/** Shares the trips among processes: each looks at some, of the same days. */
async function share(ids) {
  const jobs = Math.min(Number(args.jobs), ids.length);
  const flags = ['--db', args.db, '--changes', args.changes];
  for (const k of ['trips', 'hidden']) if (args[k]) flags.push(`--${k}`, args[k]);
  if (args.print) flags.push('--print');
  const parts = Array.from({ length: jobs }, (_, j) => ids.slice(Math.floor(j * ids.length / jobs), Math.floor((j + 1) * ids.length / jobs)));
  await Promise.all(parts.map((part, j) => new Promise((done, fail) => {
    const p = spawn(process.execPath, ['--no-warnings', '--max-old-space-size=4000', __filename, ...flags, '--only', part.join(','), '--out', `${args.out}.${j}`], { stdio: 'inherit' });
    p.on('exit', (code) => (code ? fail(new Error(`process ${j} ended with ${code}`)) : done()));
  })));
  const out = {};
  parts.forEach((_, j) => {
    Object.assign(out, JSON.parse(fs.readFileSync(`${args.out}.${j}`, 'utf8')));
    fs.unlinkSync(`${args.out}.${j}`);
  });
  return out;
}

async function main() {
  const file = args.trips || path.join(__dirname, '..', 'test', 'fixtures', 'planner_towns.json');
  const only = args.only && String(args.only).split(',');
  const trips = JSON.parse(fs.readFileSync(file, 'utf8')).filter((t) => t.from.lat !== undefined && t.to.lat !== undefined && t.expect === undefined && (!only || only.includes(t.id)));
  trips.sort((a, b) => (a.date < b.date ? -1 : a.date > b.date ? 1 : 0));
  if (args.jobs && args.out) {
    fs.writeFileSync(args.out, JSON.stringify(await share(trips.map((t) => t.id))));
    return;
  }
  const truth = new Truth(args.db, args.hidden ? JSON.parse(fs.readFileSync(args.hidden, 'utf8')) : []);
  const out = {};
  for (const t of trips) {
    out[t.id] = truth.best(t);
    if (!args.print) continue;
    console.log(`${t.id} ${t.from.name} → ${t.to.name}, ${t.date} ${t.time}`);
    for (const b of out[t.id]) {
      console.log(`  ${b.changes} changes, ${b.minutes} min, ${b.walk} m on foot: ${b.legs.map((l) => `${l.line} ${clock(l.dep)} ${l.from} → ${clock(l.arr)} ${l.to}`).join(' | ')}`);
    }
  }
  if (args.out) fs.writeFileSync(args.out, JSON.stringify(out));
  const none = Object.entries(out).filter(([, b]) => !b.length).map(([id]) => id);
  console.log(`${trips.length} trips, ${none.length} without any way: ${none.join(' ')}`);
}

if (require.main === module) main();
module.exports = { Truth };
