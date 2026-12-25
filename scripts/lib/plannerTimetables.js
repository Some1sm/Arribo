'use strict';
// The timetables as they are, for scripts/planner_check.js: the operators'
// SQLite databases and Mataró's own timetable file, read without the server.

const fs = require('fs');
const path = require('path');
const { DatabaseSync } = require('node:sqlite');

const ROOT = path.join(__dirname, '..', '..');
const RAD = Math.PI / 180;

/** Straight-line metres. */
function dist(aLat, aLon, bLat, bLon) {
  const x = (bLon - aLon) * RAD * Math.cos((aLat + bLat) / 2 * RAD);
  return Math.hypot(x, (bLat - aLat) * RAD) * 6371000;
}

const madrid = new Intl.DateTimeFormat('en-CA', {
  timeZone: 'Europe/Madrid', hourCycle: 'h23',
  year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'
});

function wall(ms) {
  const p = Object.fromEntries(madrid.formatToParts(ms).map((x) => [x.type, x.value]));
  return { date: `${p.year}${p.month}${p.day}`, clock: `${p.hour}:${p.minute}:${p.second}` };
}

/** 'YYYYMMDD' moved by n days. */
function addDays(date, n) {
  const d = new Date(Date.UTC(+date.slice(0, 4), +date.slice(4, 6) - 1, +date.slice(6) + n));
  return d.toISOString().slice(0, 10).replace(/-/g, '');
}

/** The instant GTFS times of a service day count from: noon minus 12 hours, in Madrid. */
function serviceDayStart(date) {
  const utcNoon = Date.UTC(+date.slice(0, 4), +date.slice(4, 6) - 1, +date.slice(6), 12);
  const hour = +wall(utcNoon).clock.slice(0, 2);
  return utcNoon - (hour - 12) * 3600000 - 12 * 3600000;
}

/** The instant a Madrid clock shows date ('YYYYMMDD') and time ('HH:MM'); of two, the first. */
function madridInstant(date, time) {
  const asUtc = Date.UTC(+date.slice(0, 4), +date.slice(4, 6) - 1, +date.slice(6), ...time.split(':').map(Number));
  const shows = (ms) => wall(ms).date === date && wall(ms).clock.startsWith(time);
  return [2, 1].map((h) => asUtc - h * 3600000).find(shows) ?? asUtc - 3600000;
}

const WEEKDAYS = ['sunday', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday'];
const weekdayOf = (date) => new Date(Date.UTC(+date.slice(0, 4), +date.slice(4, 6) - 1, +date.slice(6))).getUTCDay();

/** Fills the times an operator does not publish (TMB, between main stops) by distance. */
function fillTimes(calls) {
  let last = 0;
  for (let i = 1; i < calls.length; i++) {
    if (calls[i].dep === null) continue;
    if (i > last + 1) {
      const km = [0];
      for (let j = last + 1; j <= i; j++) km.push(km[km.length - 1] + dist(calls[j - 1].lat, calls[j - 1].lon, calls[j].lat, calls[j].lon));
      const span = calls[i].arr - calls[last].dep;
      for (let j = last + 1; j < i; j++) calls[j].arr = calls[j].dep = Math.round(calls[last].dep + span * (km[km.length - 1] ? km[j - last] / km[km.length - 1] : (j - last) / (i - last)));
    }
    last = i;
  }
}

class Feed {
  constructor(agency, file) {
    this.agency = agency;
    this.db = new DatabaseSync(file, { readOnly: true });
    const q = (sql) => this.db.prepare(sql);
    this.qTrip = q(`SELECT COALESCE(NULLIF(r.short_name, ''), r.route_id) AS line, t.service_id AS service
      FROM trips t JOIN routes r ON r.route_id = t.route_id WHERE t.trip_id = ?`);
    this.qTimes = q('SELECT stop_id AS stop, arrival_sec AS arr, departure_sec AS dep FROM stop_times WHERE trip_id = ? ORDER BY stop_sequence');
    this.qCal = q('SELECT * FROM calendar WHERE service_id = ?');
    this.qExc = q('SELECT exception_type AS type FROM calendar_dates WHERE service_id = ? AND date = ?');
    this.stops = q('SELECT stop_id AS id, name, lat, lon FROM stops WHERE lat != 0').all();
    const span = (table, from, to) => q(`SELECT MIN(${from}) AS a, MAX(${to}) AS b FROM ${table}`).get();
    const spans = [span('calendar', 'start_date', 'end_date'), span('calendar_dates', 'date', 'date')].filter((s) => s.a);
    this.first = spans.map((s) => s.a).sort()[0] || '';
    this.last = spans.map((s) => s.b).sort().pop() || '';
    this.services = new Map();
    this.times = new Map();
  }

  covers(date) { return date >= this.first && date <= this.last; }

  /** Ran out more than 30 days before `today` (YYYYMMDD): no longer to be planned with. */
  expired(today) { return this.last < addDays(today, -30); }

  runs(service, date) {
    const key = `${service}|${date}`;
    let on = this.services.get(key);
    if (on === undefined) {
      const exc = this.qExc.all(service, date);
      on = this.qCal.all(service).some((c) => c.start_date <= date && c.end_date >= date && c[WEEKDAYS[weekdayOf(date)]] === 1);
      if (exc.some((e) => e.type === 1)) on = true;
      if (exc.some((e) => e.type === 2)) on = false;
      this.services.set(key, on);
    }
    return on;
  }

  place(stop) {
    this.places ||= new Map(this.stops.map((s) => [s.id, s]));
    return this.places.get(stop);
  }

  /** Straight-line metres between two of its stops. */
  apart(a, b) {
    const [p, q] = [this.place(a), this.place(b)];
    return p && q ? dist(p.lat, p.lon, q.lat, q.lon) : 0;
  }

  tripTimes(trip) {
    let t = this.times.get(trip);
    if (!t) {
      t = this.qTimes.all(trip).map((c) => ({ ...c, arr: c.arr ?? c.dep, dep: c.dep ?? c.arr, guessed: c.arr === null && c.dep === null, lat: this.place(c.stop)?.lat, lon: this.place(c.stop)?.lon }));
      fillTimes(t);
      this.times.set(trip, t);
    }
    return t;
  }

  /** What is wrong with a ride the planner names, or null. Times in epoch ms, scheduled. */
  checkRide(leg, board, alight, today) {
    const trip = this.qTrip.get(leg.tripId);
    if (!trip) return 'no-such-trip';
    // lineCode is the name visitors know; lineId holds the timetable's own.
    if (`${this.agency}:${trip.line}` !== leg.lineId) return 'other-line';
    const times = this.tripTimes(leg.tripId);
    const day = wall(board).date;
    let wrongDay = '';
    let reversed = false;
    for (const date of [day, addDays(day, -1), addDays(day, 1)]) {
      const start = serviceDayStart(date);
      const bs = (board - start) / 1000;
      const as = (alight - start) / 1000;
      for (let i = 0; i < times.length; i++) {
        if (times[i].stop === leg.toStop.id && times.slice(i + 1).some((x) => x.stop === leg.fromStop.id)) reversed = true;
        if (times[i].stop !== leg.fromStop.id || Math.abs(times[i].dep - bs) >= 60) continue;
        const to = times.slice(i + 1).find((x) => x.stop === leg.toStop.id && Math.abs((x.arr ?? x.dep) - as) < 60);
        if (!to) continue;
        if ((times[i].guessed || to.guessed) && leg.timingSource !== 'heuristic') return 'worked-out-time-not-said';
        if (this.runs(trip.service, date)) return null;
        if (this.covers(date)) wrongDay = 'not-on-this-day';
        else wrongDay = this.expired(today) ? 'expired-timetable' : 'beyond-timetable';
      }
    }
    return wrongDay || (reversed ? 'wrong-direction' : 'no-such-time');
  }

  /**
   * The direct rides from a stop of `near` to a stop of `far` leaving no earlier
   * than the walk allows. near/far: Map stop id -> walk metres.
   */
  directRides(near, far, depart, speed) {
    const out = [];
    const day = wall(depart).date;
    this.qBoard ||= this.db.prepare(`SELECT st.trip_id AS trip, st.departure_sec AS dep, st.stop_sequence AS seq,
      t.service_id AS service, COALESCE(NULLIF(r.short_name, ''), r.route_id) AS line
      FROM stop_times st JOIN trips t ON t.trip_id = st.trip_id JOIN routes r ON r.route_id = t.route_id
      WHERE st.stop_id = ? AND st.departure_sec BETWEEN ? AND ?`);
    this.qRest ||= this.db.prepare('SELECT stop_id AS stop, COALESCE(arrival_sec, departure_sec) AS arr FROM stop_times WHERE trip_id = ? AND stop_sequence > ?');
    for (const date of [addDays(day, -1), day]) {
      const start = serviceDayStart(date);
      const from = (depart - start) / 1000;
      for (const [stop, walk] of near) {
        const walkS = walk * 1.3 / speed * 60;
        for (const r of this.qBoard.all(stop, from + walkS + 60, from + 4 * 3600)) {
          if (!this.runs(r.service, date)) continue;
          for (const x of this.qRest.all(r.trip, r.seq)) {
            const egress = far.get(x.stop);
            if (egress === undefined || x.arr === null) continue;
            // One time for all its stops: a bus on request, not a ride that can be taken (instantRideM in app/journeysearch.go).
            if (x.arr <= r.dep && this.apart(stop, x.stop) > 700) continue;
            out.push({
              line: `${this.agency}:${r.line}`, leave: start + (r.dep - walkS) * 1000,
              arrive: start + (x.arr + egress * 1.3 / speed * 60) * 1000, walk: Math.round((walk + egress) * 1.3)
            });
          }
        }
      }
    }
    return out;
  }
}

/** Mataró's eight lines, from the timetable file the server reads. */
class Mataro {
  constructor() {
    const read = (f) => JSON.parse(fs.readFileSync(path.join(ROOT, 'src', 'data', f), 'utf8'));
    this.seasons = read('mataro_schedules.seasons.json').seasons;
    this.holidays = read('holidays.json');
  }

  dayType(date) {
    const iso = `${date.slice(0, 4)}-${date.slice(4, 6)}-${date.slice(6)}`;
    const holiday = JSON.stringify(this.holidays).includes(`"${iso}"`);
    const wd = weekdayOf(date);
    if (holiday || wd === 0) return 'sunday';
    return wd === 6 ? 'saturday' : 'weekday';
  }

  checkRide(leg, board, alight) {
    const line = this.seasons.winter[leg.lineId];
    if (!line) return 'no-such-line';
    const day = wall(board).date;
    for (const date of [day, addDays(day, -1)]) {
      const start = serviceDayStart(date);
      const bs = (board - start) / 1000;
      const as = (alight - start) / 1000;
      for (const dir of Object.values(line.directions)) {
        const from = dir.stops.flatMap((s, i) => (s.id === leg.fromStop.id ? [i] : []));
        const to = dir.stops.flatMap((s, i) => (s.id === leg.toStop.id ? [i] : []));
        for (const trip of dir.dayTrips[this.dayType(date)] || []) {
          for (const i of from) {
            if (trip.s[i] == null || Math.abs(trip.s[i] - bs) >= 60) continue;
            if (to.some((j) => j > i && trip.s[j] != null && Math.abs(trip.s[j] - as) < 90)) return null;
          }
        }
      }
    }
    return 'no-such-time';
  }

  /** What is wrong with going on by the bus one came in: it must turn round at the end of its line, and be the first to leave. */
  checkStay(prev, leg, arrive, board) {
    if (leg.lineId !== prev.lineId) return 'another line';
    if (leg.fromStop.id !== prev.toStop.id) return 'another stop';
    if (board < arrive || board - arrive > 20 * 60000) return `leaves ${Math.round((board - arrive) / 60000)} minutes after it gets there`;
    const dirs = Object.values(this.seasons.winter[leg.lineId].directions);
    if (!dirs.some((d) => d.stops.at(-1).id === prev.toStop.id && d.stops.some((s) => s.id === prev.fromStop.id))) return 'the first ride does not end where its line does';
    const next = dirs.filter((d) => d.stops[0].id === leg.fromStop.id && d.stops.some((s) => s.id === leg.toStop.id));
    if (!next.length) return 'the second ride does not begin where its line does';
    const day = wall(arrive).date;
    for (const date of [day, addDays(day, -1)]) {
      const start = serviceDayStart(date);
      for (const dir of next) {
        for (const trip of dir.dayTrips[this.dayType(date)] || []) {
          const at = trip.s[0] == null ? NaN : start + trip.s[0] * 1000;
          if (at >= arrive && at < board - 60000) return 'another bus of the line leaves first';
        }
      }
    }
    return null;
  }
}

function openFeeds(dir) {
  const feeds = new Map();
  for (const f of fs.readdirSync(dir).filter((n) => n.endsWith('.db')).sort()) {
    const agency = f.slice(0, -3);
    feeds.set(agency, new Feed(agency, path.join(dir, f)));
  }
  return feeds;
}

/** The walks that go round a river or a railway (src/data/stop_walks.json). */
class Detours {
  constructor() {
    const file = JSON.parse(fs.readFileSync(path.join(__dirname, '..', '..', 'src', 'data', 'stop_walks.json'), 'utf8'));
    this.points = new Map();
    this.metres = new Map();
    for (const [a, b, c, d, m] of file.walks) {
      for (const p of [[a, b], [c, d]]) this.points.set(p.join(), p);
      this.metres.set(`${a},${b}|${c},${d}`, m).set(`${c},${d}|${a},${b}`, m);
    }
  }

  /** The file's place at a point: its own, or the nearest within 25 m. */
  place(lat, lon) {
    const [y, x] = [Math.round(lat * 1e4), Math.round(lon * 1e4)];
    const own = this.points.get(`${y / 1e4},${x / 1e4}`);
    if (own) return own.join();
    let best = null;
    let least = 25;
    for (let i = y - 3; i <= y + 3; i++) {
      for (let j = x - 3; j <= x + 3; j++) {
        const p = this.points.get(`${i / 1e4},${j / 1e4}`);
        const m = p ? dist(lat, lon, ...p) : Infinity;
        if (m < least) [best, least] = [p.join(), m];
      }
    }
    return best;
  }

  /** Metres of straight line that take as long as the walk (the planner's is a quarter longer), null when there is none. */
  metresOf(a, b, straight) {
    const m = a && b ? this.metres.get(`${a}|${b}`) : undefined;
    if (m === undefined) return straight;
    return m === null ? null : Math.max(straight, m / 1.25);
  }
}

module.exports = { fillTimes, dist, wall, madridInstant, addDays, serviceDayStart, openFeeds, Mataro, Detours };
