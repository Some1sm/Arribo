#!/usr/bin/env node
'use strict';
/*
 * Cuts the small timetables of app/planner_trips_test.go out of the operators'
 * imported GTFS databases (public open data): only the lines and hours each
 * case needs, as GTFS text files in app/testdata/planner/<agency>/.
 *
 *   node scripts/planner_fixtures.js <DATA_DIR>/gtfs
 *
 * The data changes with every import; after rebuilding, the times pinned in the
 * test have to be checked again.
 */

const fs = require('fs');
const path = require('path');
const { DatabaseSync } = require('node:sqlite');

const OUT = path.join(__dirname, '..', 'app', 'testdata', 'planner');

/** lines: route names; hours: [from, to] of a trip's departure; dates: the service days. */
const CUTS = {
  tmb: [
    { lines: ['L5', 'L3', 'L4'], hours: [9, 10.5], dates: ['20261222'] },
    { lines: ['L3', 'L4'], hours: [13, 14.25], dates: ['20261222'] },
    { lines: ['L5'], hours: [25.25, 26.5], dates: ['20270327'] },
    { lines: ['L5'], hours: [9.25, 10], dates: ['20261225', '20261227'] },
    { lines: ['H8', '54', '78', 'V7'], hours: [9, 10.5], dates: ['20261222'] }
  ],
  tus_sabadell: [{ lines: ['L80'], hours: [21.5, 23.5], dates: ['20261222'] }],
  gencat_bus: [
    { lines: ['L0576'], hours: [0, 30], dates: ['20261222'] },
    { lines: ['L0619', 'L0620'], hours: [21.75, 23], dates: ['20261222'] },
    { lines: ['L0109'], hours: [23, 24.75], dates: ['20261222'] }
  ],
  tmesa_terrassa: [{ lines: ['1', '6'], hours: [9, 10.5], dates: ['20260421'] }]
};

const csv = (rows, cols) => [cols.join(','), ...rows.map((r) => cols.map((c) => {
  const v = String(r[c] ?? '');
  return /[",\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v;
}).join(','))].join('\n') + '\n';

const clock = (s) => (s === null ? '' : [s / 3600, (s % 3600) / 60, s % 60].map((n) => String(Math.floor(n)).padStart(2, '0')).join(':'));

function cut(db, specs) {
  const q = (sql, ...a) => db.prepare(sql).all(...a);
  const trips = new Map();
  const routes = new Map();
  const WEEKDAYS = ['sunday', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday'];
  for (const spec of specs) {
    const running = new Set();
    for (const date of spec.dates) {
      const day = WEEKDAYS[new Date(Date.UTC(+date.slice(0, 4), +date.slice(4, 6) - 1, +date.slice(6))).getUTCDay()];
      for (const r of q(`SELECT service_id AS s FROM calendar WHERE start_date <= ? AND end_date >= ? AND ${day} = 1
        UNION SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 1
        EXCEPT SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 2`, date, date, date, date)) running.add(r.s);
    }
    for (const line of spec.lines) {
      for (const route of q('SELECT * FROM routes WHERE short_name = ?', line)) {
        for (const t of q(`SELECT t.*, (SELECT departure_sec FROM stop_times st WHERE st.trip_id = t.trip_id ORDER BY stop_sequence LIMIT 1) AS first
          FROM trips t WHERE route_id = ?`, route.route_id)) {
          if (!running.has(t.service_id) || t.first < spec.hours[0] * 3600 || t.first > spec.hours[1] * 3600) continue;
          routes.set(route.route_id, route);
          trips.set(t.trip_id, t);
        }
      }
    }
  }
  const times = [...trips.keys()].flatMap((id) => q('SELECT * FROM stop_times WHERE trip_id = ? ORDER BY stop_sequence', id));
  const used = new Set(times.map((t) => t.stop_id));
  const stops = q('SELECT * FROM stops').filter((s) => used.has(s.stop_id));
  const parents = new Set(stops.map((s) => s.parent_station).filter(Boolean));
  stops.push(...q('SELECT * FROM stops').filter((s) => parents.has(s.stop_id) && !used.has(s.stop_id)));
  const services = [...new Set([...trips.values()].map((t) => t.service_id))];
  const dates = new Set(specs.flatMap((s) => s.dates));
  const calendar = services.flatMap((s) => q('SELECT * FROM calendar WHERE service_id = ?', s));
  // The days of the cases, and each service's last one: how far the file reaches.
  const exceptions = services.flatMap((s) => {
    const all = q('SELECT * FROM calendar_dates WHERE service_id = ? ORDER BY date', s);
    return all.filter((e, i) => i === all.length - 1 || dates.has(e.date));
  });
  return {
    'agency.txt': 'agency_id,agency_name,agency_url,agency_timezone\nA,Fixture,https://example.invalid,Europe/Madrid\n',
    'routes.txt': csv([...routes.values()].map((r) => ({ ...r, agency_id: 'A', route_short_name: r.short_name, route_long_name: r.long_name })),
      ['route_id', 'agency_id', 'route_short_name', 'route_long_name', 'route_type']),
    'trips.txt': csv([...trips.values()].map((t) => ({ ...t, trip_headsign: t.headsign })), ['route_id', 'service_id', 'trip_id', 'trip_headsign', 'direction_id']),
    'stops.txt': csv(stops.map((s) => ({ ...s, stop_name: s.name, stop_lat: s.lat, stop_lon: s.lon })),
      ['stop_id', 'stop_name', 'stop_lat', 'stop_lon', 'location_type', 'parent_station']),
    'stop_times.txt': csv(times.map((t) => ({ ...t, arrival_time: clock(t.arrival_sec), departure_time: clock(t.departure_sec) })),
      ['trip_id', 'arrival_time', 'departure_time', 'stop_id', 'stop_sequence']),
    'calendar.txt': csv(calendar, ['service_id', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday', 'start_date', 'end_date']),
    'calendar_dates.txt': csv(exceptions, ['service_id', 'date', 'exception_type'])
  };
}

const dir = process.argv[2];
if (!dir) {
  console.error('usage: node scripts/planner_fixtures.js <DATA_DIR>/gtfs');
  process.exit(2);
}
fs.rmSync(OUT, { recursive: true, force: true });
let total = 0;
for (const [agency, specs] of Object.entries(CUTS)) {
  const files = cut(new DatabaseSync(path.join(dir, `${agency}.db`), { readOnly: true }), specs);
  fs.mkdirSync(path.join(OUT, agency), { recursive: true });
  for (const [name, text] of Object.entries(files)) {
    fs.writeFileSync(path.join(OUT, agency, name), text);
    total += text.length;
  }
}
console.log(`${Math.round(total / 1024)} KB in ${OUT}`);
