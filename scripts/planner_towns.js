#!/usr/bin/env node
'use strict';
/*
 * Compares a server's planner with the best trips of scripts/planner_truth.js.
 *
 *   node scripts/planner_towns.js --base http://127.0.0.1:3000 --truth truth.json
 *     [--trips file] [--out answers.json] [--show 20]
 *
 * See docs/PLANNER_CHECK.md, "The 400 town pairs". Nothing printed holds coordinates.
 */

const fs = require('fs');
const path = require('path');
const { madridInstant } = require('./lib/plannerTimetables');

const args = {};
for (let i = 2; i < process.argv.length; i += 2) args[process.argv[i].replace(/^--/, '')] = process.argv[i + 1];
const trips = JSON.parse(fs.readFileSync(args.trips || path.join(__dirname, '..', 'test', 'fixtures', 'planner_towns.json'), 'utf8'));
const truth = JSON.parse(fs.readFileSync(args.truth, 'utf8'));
const clock = (ms) => new Date(ms).toLocaleTimeString('ca', { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit' });
/** An answer this much later than the best is a worse one. */
const SLOWER = 1.15;

async function ask(t, n) {
  const q = new URLSearchParams({ from: t.from.name, to: t.to.name, departureDate: t.date, departureTime: t.time,
    fromLat: t.from.lat, fromLon: t.from.lon, fromName: t.from.name, toLat: t.to.lat, toLon: t.to.lon, toName: t.to.name });
  const started = process.hrtime.bigint();
  const res = await fetch(`${args.base || 'http://127.0.0.1:3000'}/api/plan?${q}`, { headers: { 'X-Forwarded-For': `10.9.${n >> 8}.${n & 255}` } });
  const body = await res.json();
  return { body, ms: Number(process.hrtime.bigint() - started) / 1e6 };
}

async function main() {
  const bad = { none: [], slower: [], apart: [], better: [] };
  const times = [];
  const kinds = {};
  let withTruth = 0;
  const answers = {};
  for (const [n, t] of trips.entries()) {
    const { body, ms } = await ask(t, n);
    times.push(ms);
    const start = madridInstant(t.date.replace(/-/g, ''), t.time);
    const all = [...(body.itineraries || []), ...(body.toCheck || [])];
    const sure = body.itineraries || [];
    const mins = (it) => (Date.parse(it.arrivalAt) - start) / 60000;
    const got = Math.min(...sure.map(mins));
    const best = truth[t.id].length ? truth[t.id][truth[t.id].length - 1] : null;
    answers[t.id] = { ms, got, best: best && best.minutes, routes: all.map((it) => ({ min: mins(it), walk: it.walkingDistanceMeters, legs: it.legs.map((l) => `${l.agencyId || 'mataro'}:${l.lineCode} ${clock(Date.parse(l.boardAt))}-${clock(Date.parse(l.alightAt))}`) })) };
    if (!best) continue;
    withTruth++;
    const k = kinds[t.kind] ||= [0, 0, 0];
    k[0]++;
    const line = `${t.id} ${t.from.name} → ${t.to.name} ${t.date} ${t.time}: ${all.length ? `${Math.round(got)} min (${sure[0] ? answers[t.id].routes[0].legs.join(' | ') : 'only to check'})` : 'nothing'}; best ${best.minutes} min: ${best.legs.map((l) => `${l.line} ${clock(l.dep * 1000)}-${clock(l.arr * 1000)}`).join(' | ')}, ${best.walk} m`;
    if (!all.length) { bad.none.push(line); k[1]++; } else if (got > best.minutes * SLOWER) {
      // Set apart with its reason (a closed section, a seat to book), it is in the answer.
      if (Math.min(...all.map(mins)) <= best.minutes * SLOWER) bad.apart.push(line);
      else { bad.slower.push(line); k[2]++; }
    } else if (got < best.minutes - 2) bad.better.push(line);
  }
  const show = Number(args.show || 10);
  for (const [name, list] of Object.entries(bad)) {
    console.log(`\n${name}: ${list.length}`);
    list.slice(0, show).forEach((l) => console.log(`  ${l}`));
  }
  times.sort((a, b) => a - b);
  console.log(`\nkind: trips, without an answer, over 15% slower`);
  for (const [k, v] of Object.entries(kinds)) console.log(`  ${k}: ${v.join(', ')}`);
  console.log(`${withTruth} trips can be made; ${bad.none.length} without an answer, ${bad.slower.length} over 15% slower (${(100 * bad.slower.length / withTruth).toFixed(1)}%), ${bad.apart.length} only among those to check, ${bad.better.length} sooner than the comparison`);
  console.log(`times: median ${times[times.length >> 1].toFixed(1)} ms, p95 ${times[Math.floor(times.length * 0.95)].toFixed(1)}, slowest ${times[times.length - 1].toFixed(1)}`);
  if (args.out) fs.writeFileSync(args.out, JSON.stringify(answers));
}

main().catch((err) => {
  console.error(err);
  process.exitCode = 2;
});
