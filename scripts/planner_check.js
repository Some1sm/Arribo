#!/usr/bin/env node
'use strict';
/*
 * Asks a running server for every trip of test/fixtures/planner_trips.json and
 * checks each answer against the timetable databases themselves.
 *
 *   node scripts/planner_check.js --base http://127.0.0.1:3000 --db <DATA_DIR>/gtfs
 *     [--today YYYY-MM-DD] [--trips file] [--out report.json] [--compare older.json] [--repeat 3] [--only id,id]
 *
 * The server must run with TRUSTED_PROXIES=127.0.0.1 (one address per request,
 * or the API limit answers 429). Nothing printed holds coordinates.
 * See docs/PLANNER_CHECK.md.
 */

const fs = require('fs');
const path = require('path');
const { dist, wall, madridInstant, openFeeds, Mataro, Detours } = require('./lib/plannerTimetables');

const args = {};
for (let i = 2; i < process.argv.length; i += 2) args[process.argv[i].replace(/^--/, '')] = process.argv[i + 1];
const BASE = args.base || 'http://127.0.0.1:3000';
const TRIPS = args.trips || path.join(__dirname, '..', 'test', 'fixtures', 'planner_trips.json');
/** The server's day: the offline servers run with a frozen clock. */
const TODAY = (args.today || wall(Date.now()).date).replace(/-/g, '');
const SPEED = 80;
const MAX_WALK = 2000;
/** The planner takes this long to be at a stop before a train or bus leaves. */
const LOCAL_M = 400;
const detours = new Detours();

const HARD = ['http', 'ride', 'time', 'change', 'walk', 'direct-missed', 'dominated', 'no-service'];

let asked = 0;
async function ask(trip) {
  const q = new URLSearchParams({ from: trip.from.name, to: trip.to.name, departureDate: trip.date, departureTime: trip.time });
  for (const [k, p] of [['from', trip.from], ['to', trip.to]]) {
    if (p.lat === undefined) continue;
    q.set(`${k}Lat`, p.lat);
    q.set(`${k}Lon`, p.lon);
    q.set(`${k}Name`, p.name);
  }
  const n = asked++;
  const started = process.hrtime.bigint();
  const res = await fetch(`${BASE}/api/plan?${q}`, { headers: { 'X-Forwarded-For': `10.${(n >> 16) & 255}.${(n >> 8) & 255}.${n & 255}` } });
  const body = await res.json();
  return { status: res.status, body, ms: Number(process.hrtime.bigint() - started) / 1e6 };
}

const ms = (s) => Date.parse(s);
const walkSecs = (w) => (w ? w.durationSeconds || 0 : 0);
const stopPt = (s) => [s.lat ?? s.latitude, s.lon ?? s.longitude];

function summary(it) {
  const first = it.legs[0];
  return {
    lines: it.legs.map((l) => `${l.agencyId || 'mataro'}:${l.lineCode}`).join('+'),
    leave: ms(first.boardAt) - walkSecs(it.walkToFirstStop) * 1000,
    arrive: ms(it.arrivalAt),
    changes: it.transfersCount || 0,
    walk: it.walkingDistanceMeters || 0
  };
}

/** b is no worse than a in anything and clearly better in something. */
function beats(b, a) {
  if (b.leave < a.leave - 60000 || b.arrive > a.arrive || b.changes > a.changes || b.walk > a.walk + 50) return false;
  return b.leave > a.leave + 60000 || b.arrive < a.arrive - 60000 || b.changes < a.changes || b.walk < a.walk - 50;
}

/** Metres of straight line between two points, or more when a river or a railway makes the walk longer; null for no way. */
const apart = (a, b) => detours.metresOf(detours.place(...a), detours.place(...b), dist(...a, ...b));

function checkWalk(w, fromPt, toPt, where, fail) {
  const straight = apart(fromPt, toPt);
  if (straight === null) {
    fail('walk', `${where}: there is no way on foot`);
    return;
  }
  if (!w) {
    if (straight > 150) fail('walk', `${where}: ${Math.round(straight)} m apart and no walk given`);
    return;
  }
  const d = w.distanceMeters;
  if (d < straight * 0.95 - 10 || d > straight * 1.5 + 60) fail('walk', `${where}: says ${Math.round(d)} m, the places are ${Math.round(straight)} m apart`);
  if (d > MAX_WALK * 1.05) fail('walk', `${where}: ${Math.round(d)} m is over the walking limit`);
  if (d > 60 && Math.abs(walkSecs(w) - d / SPEED * 60) > 90) fail('walk', `${where}: ${Math.round(walkSecs(w))} s for ${Math.round(d)} m`);
}

function checkItinerary(it, i, trip, wanted, feeds, mataro, fail, notes) {
  const n = `route ${i + 1}`;
  let ready = wanted;
  let prev = null;
  it.legs.forEach((leg, k) => {
    const board = ms(leg.boardAt);
    const alight = ms(leg.alightAt);
    const delay = (leg.delayMinutes || 0) * 60000;
    const name = `${n} ${leg.agencyId || 'mataro'} ${leg.lineCode} ${leg.departureTime}`;
    const source = leg.agencyId && leg.agencyId !== 'mataro' ? feeds.get(leg.agencyId) : mataro;
    const wrong = source ? source.checkRide(leg, board - delay, alight - delay, TODAY) : 'no-timetable';
    // Past a current timetable's last day nothing is published: listed apart.
    if (wrong === 'beyond-timetable') notes.push('beyond the published timetable');
    else if (wrong) fail('ride', `${name}: ${wrong}`, wrong);
    if (alight < board) fail('time', `${name}: arrives before it leaves`);

    const before = prev ? (k === 1 && it.transferWalks?.[0]) || (it.legs.length === 2 ? it.transferWalk : null) : it.walkToFirstStop;
    const extra = prev && it.legs.length > 2 ? (it.transferWalks || []).find((w) => w && dist(...w.from, ...stopPt(prev.toStop)) < 40) : before;
    const walk = prev ? extra : before;
    if (prev && leg.staysOn) {
      const off = source === mataro && prev.agencyId === leg.agencyId ? mataro.checkStay(prev, leg, ms(prev.alightAt), board) : 'nobody publishes that it is the same bus';
      if (off) fail('change', `${name}: is not the bus one is on: ${off}`);
      if (walk && walk.distanceMeters > 0) fail('change', `${name}: a walk to the bus one is on`);
    } else if (prev) {
      checkWalk(walk, stopPt(prev.toStop), stopPt(leg.fromStop), `${name} change`, fail);
      if (board < ms(prev.alightAt) + walkSecs(walk) * 1000 - 1000) fail('change', `${name}: leaves before the walk from ${prev.lineCode} ends`);
      else if (board < ms(prev.alightAt) + walkSecs(walk) * 1000 + 59000) fail('change', `${name}: less than a minute to change from ${prev.lineCode}`);
    } else {
      if (trip.from.lat !== undefined) checkWalk(walk, [trip.from.lat, trip.from.lon], stopPt(leg.fromStop), `${name} first walk`, fail);
      ready += walkSecs(walk) * 1000;
      if (board < ready - 1000) fail('time', `${name}: leaves before it can be reached from the time asked`);
    }
    prev = leg;
  });
  if (trip.to.lat !== undefined) checkWalk(it.walkFromLastStop, stopPt(prev.toStop), [trip.to.lat, trip.to.lon], `${n} last walk`, fail);
  const arrive = ms(it.arrivalAt);
  if (arrive < ms(prev.alightAt) + walkSecs(it.walkFromLastStop) * 1000 - 60000) fail('time', `${n}: arrival is before the last ride and walk end`);
}

/** The best ride without changes between stops next to both ends, from every timetable. */
function bestDirect(trip, wanted, feeds) {
  if (trip.from.lat === undefined || trip.to.lat === undefined) return null;
  const around = (feed, p) => new Map(feed.stops.map((s) => [s.id, apart([p.lat, p.lon], [s.lat, s.lon])]).filter((x) => x[1] !== null && x[1] <= LOCAL_M));
  let best = null;
  for (const feed of feeds.values()) {
    const near = around(feed, trip.from);
    const far = near.size && around(feed, trip.to);
    if (!far || !far.size) continue;
    for (const r of feed.directRides(near, far, wanted, SPEED)) {
      if (!best || r.arrive < best.arrive || (r.arrive === best.arrive && r.walk < best.walk)) best = r;
    }
  }
  if (!best) return null;
  const onFoot = wanted + dist(trip.from.lat, trip.from.lon, trip.to.lat, trip.to.lon) * 1.3 / SPEED * 60000;
  return best.arrive < onFoot - 180000 ? best : null;
}

/** A ride the visitor has to look into first: a long-distance train, a bus that one of its two timetables does not have, or a day or a closure that changes it. */
const hasToCheck = (leg) => (leg.agencyId === 'renfe_ld' && !leg.lineCode.startsWith('MD')) || (leg.agencyId === 'gencat_bus' && leg.unconfirmed === true) || Boolean(leg.holiday);

function checkTrip(trip, got, feeds, mataro) {
  const fails = [];
  const notes = [];
  const fail = (check, text, kind) => fails.push({ check, text, kind });
  const { status, body } = got;
  if (trip.expect === 'invalid-time') {
    if (status !== 400 || !body.error) fail('http', `a time that does not exist: status ${status}`);
    return { fails, notes, routes: [] };
  }
  if (status !== 200) {
    fail('http', `status ${status}: ${body.error}`);
    return { fails, notes, routes: [] };
  }
  const sure = body.itineraries || [];
  // Journeys offered apart: a seat to book, or a bus only one timetable has. The same rules, a list of their own.
  const toCheck = body.toCheck || [];
  const list = [...sure, ...toCheck];
  if (!body.success && !body.error) fail('no-service', 'no success and no error text');
  if (trip.expect === 'none' && list.length) fail('no-service', `a place without service got ${list.length} routes`);
  const wanted = list.length ? ms(list[0].requestedDepartureAt) : ms(got.asked);
  const w = wall(wanted);
  if (list.length && (w.date !== trip.date.replace(/-/g, '') || !w.clock.startsWith(trip.time))) fail('time', 'the answer is for another departure time');
  list.forEach((it, i) => checkItinerary(it, i, trip, wanted, feeds, mataro, fail, notes));

  toCheck.forEach((it, i) => {
    if (!it.legs.some(hasToCheck)) fail('dominated', `route ${sure.length + i + 1} is set apart without a reason`);
  });
  const routes = list.map(summary);
  for (const part of [routes.slice(0, sure.length), routes.slice(sure.length)]) {
    for (const a of part) {
      const b = part.find((x) => beats(x, a));
      if (b) fail('dominated', `route ${routes.indexOf(a) + 1} (${a.lines}) is no better than route ${routes.indexOf(b) + 1} (${b.lines}) in anything`);
    }
  }
  const direct = trip.expect === 'none' ? null : bestDirect(trip, wanted, feeds);
  if (direct && !routes.some((r) => r.changes === 0 && r.arrive <= direct.arrive + 180000 && r.walk <= direct.walk + 250)
      && !routes.some((r) => r.changes === 0 && r.arrive <= direct.arrive - 300000)) {
    const at = (t) => `${wall(t).date.slice(6)}/${wall(t).date.slice(4, 6)} ${wall(t).clock.slice(0, 5)}`;
    const best = routes[0] ? `first answer ${routes[0].lines} arrives ${at(routes[0].arrive)}` : 'no answer at all';
    fail('direct-missed', `${direct.line} goes there without changes, arriving ${at(direct.arrive)}; ${best}`);
  }
  if (!list.length && trip.expect !== 'none') notes.push('no routes');
  if (routes.length && Math.min(...routes.map((r) => r.arrive)) - wanted > 8 * 3600000) notes.push('arrives over 8 h later');
  return { fails, notes, routes };
}

const percentile = (sorted, p) => sorted[Math.min(sorted.length - 1, Math.floor(p * sorted.length))];

async function main() {
  const trips = JSON.parse(fs.readFileSync(TRIPS, 'utf8')).filter((t) => !args.only || args.only.split(',').includes(t.id));
  const feeds = openFeeds(args.db);
  const mataro = new Mataro();
  const times = [];
  const results = {};
  for (let pass = 0; pass < Number(args.repeat || 1); pass++) {
    for (const trip of trips) {
      const got = await ask(trip);
      times.push({ ms: got.ms, id: trip.id });
      if (pass) continue;
      got.asked = new Date(madridInstant(trip.date.replace(/-/g, ''), trip.time)).toISOString();
      results[trip.id] = checkTrip(trip, got, feeds, mataro);
    }
  }
  const counts = Object.fromEntries(HARD.map((c) => [c, Object.values(results).filter((r) => r.fails.some((f) => f.check === c)).length]));
  const sorted = times.map((t) => t.ms).sort((a, b) => a - b);
  const slowest = times.reduce((a, b) => (b.ms > a.ms ? b : a));
  const timing = {
    requests: times.length, medianMs: +percentile(sorted, 0.5).toFixed(1), p95Ms: +percentile(sorted, 0.95).toFixed(1),
    slowestMs: +slowest.ms.toFixed(1), slowest: slowest.id
  };
  const failed = Object.entries(results).filter(([, r]) => r.fails.length);
  for (const [id, r] of failed) {
    for (const f of r.fails.slice(0, 4)) console.log(`FAIL ${id} [${f.check}] ${f.text}`);
    if (r.fails.length > 4) console.log(`FAIL ${id} ... ${r.fails.length - 4} more`);
  }
  console.log(`\n${trips.length} trips, ${failed.length} with a failed check`);
  console.log(`trips failing each check: ${JSON.stringify(counts)}`);
  const beyond = Object.entries(results).filter(([, r]) => r.notes.includes('beyond the published timetable')).map(([id]) => id);
  console.log(`trips on a day their timetable does not reach yet: ${beyond.length} ${beyond.join(' ')}`);
  console.log(`answers without routes: ${Object.values(results).filter((r) => !r.routes.length).length}`);
  console.log(`times: ${JSON.stringify(timing)}`);
  if (args.compare) {
    const older = JSON.parse(fs.readFileSync(args.compare, 'utf8')).results;
    const show = (r) => r.routes.map((x) => `${x.lines} ${wall(x.leave).clock.slice(0, 5)}-${wall(x.arrive).clock.slice(0, 5)} ${x.walk}m`).join(' | ') || 'no routes';
    let changed = 0;
    for (const [id, r] of Object.entries(results)) {
      if (!older[id] || show(older[id]) === show(r)) continue;
      changed++;
      console.log(`CHANGED ${id}\n  was ${show(older[id])}\n  now ${show(r)}`);
    }
    console.log(`${changed} answers changed`);
  }
  if (args.out) fs.writeFileSync(args.out, JSON.stringify({ counts, timing, results }));
  process.exitCode = failed.length ? 1 : 0;
}

main().catch((err) => {
  console.error(err);
  process.exitCode = 2;
});
