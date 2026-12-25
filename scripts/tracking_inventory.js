// docs/TRACKING.md: every provider and line, and how each one is tracked.
//
//   node scripts/tracking_inventory.js --url http://127.0.0.1:3000 [--samples 5] [--every 60]
//       asks a running server and rewrites docs/tracking/*
//   node scripts/tracking_inventory.js --render    rewrites the pages from docs/tracking/lines.json
//   node scripts/tracking_inventory.js --check     fails when a page does not match lines.json
//
// The server's catalogue says which lines exist. What each one really gives is
// observed: a line has GPS once a bus of it was seen with a measured position.
// A run only sees the lines in service at that moment, so observations are kept
// in lines.json with their date and add up from run to run; after FORGET_DAYS
// without being seen again they no longer count.
'use strict';

const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.join(__dirname, '..');
const OVERVIEW = 'docs/TRACKING.md';
const DIR = 'docs/tracking';
const DATA = `${DIR}/lines.json`;
const FORGET_DAYS = 30;
// A provider whose last delay is older than this has stopped giving them.
const STOPPED_HOURS = 24;

// What the code does for each provider; flags, keys and pacing are in
// docs/DATA_SOURCES.md. live(code, id) says whether the line's departures can
// be real-time: 'always' (polled for every line), 'asked' (only when someone
// opens a stop, or at a few hub stops) or '' (timetable only).
const always = () => 'always';
const asked = () => 'asked';
const METRO = new Set(['L1', 'L2', 'L3', 'L4', 'L5', 'L11']);
// TEISA's lines in Girona and Salt.
const TEISA = new Set(['L3', 'L4', 'L6', 'L9', 'L16']);
// Lines of the public "Temps real" pages of Monbus.
const MONBUS = new Set(['L0087', 'L1114', 'L0220', 'L0256', 'L0309', 'L0361', 'L0371', 'L0373', 'L0382', 'L0531', 'L0568', 'L1110',
  'L1492', 'L1605', 'L1625', 'L1792', 'L1793', 'L1893', 'L1990', 'L2159', 'L2268']);

const PROVIDERS = {
  mataro: {
    live: always, history: 'database, every stop visit',
    positions: 'GPS of every bus (Avanza SIRI), every 20 s; the gaps are extrapolated and marked as such',
    delays: 'the bus\'s position against the timetable, at every stop',
    next: '',
  },
  renfe_rodalies: {
    live: always, history: 'database, every station visit',
    positions: 'GPS of every train (Renfe GTFS-RT), every 30 s',
    delays: 'predicted times against the timetable. Since 18 December 2026 Renfe sends times only, without delays or dates, so they are worked out from the times',
    next: 'Regional trains come from a separate Renfe feed that runs about an hour behind; Renfe\'s own web map is fresher but unofficial.',
  },
  renfe_ld: {
    live: always, history: 'none',
    positions: 'GPS of the trains in Renfe\'s long-distance GTFS-RT, every 30 s',
    delays: 'the delay Renfe publishes for each train',
    next: 'The long-distance feed has been seen running an hour behind; then there are no positions.',
  },
  fgc: {
    live: always, history: 'database, every station visit',
    positions: 'GPS of every train (FGC GTFS-RT), every 30 s',
    delays: 'predicted times against the timetable',
    next: 'Nothing seen yet from the Núria rack railway, the Vallvidrera funicular and the Lleida–La Pobla line: check whether FGC sends them at all.',
  },
  moventis: {
    live: always, history: 'file, 7 days',
    positions: 'GPS from the AMB app; where it has none, estimated from the predictions at sampled stops',
    delays: 'predictions of moventis.es against the timetable, else the GPS position against it',
    next: 'The GPS depends on an unofficial AMB key that can stop working. moventis.es allows one request every 10 s, so a round of its stops takes about 14 minutes.',
  },
  moventis_sarbus: {
    live: asked, history: 'file, 7 days',
    positions: 'GPS from the AMB app; else estimated from the predictions at up to 8 hub stops',
    delays: 'where the GPS says the bus is against its trip in the timetable, when only one trip fits; else the predictions at the hub stops',
    next: 'The GPS depends on an unofficial AMB key that can stop working. On the lines with a bus every few minutes two trips fit equally well, and then nothing is recorded.',
  },
  moventis_sarfa: {
    live: asked, history: 'file, 7 days',
    positions: 'estimated from the predictions at up to 12 hub stops',
    delays: 'only from the predictions at the hub stops, so very few',
    next: 'No GPS source known. Limited by the pace moventis.es allows.',
  },
  moventis_costa: {
    live: asked, history: 'file, 7 days',
    positions: 'estimated from the predictions at up to 6 hub stops',
    delays: 'only from the predictions at the hub stops, so very few',
    next: 'No GPS source known. Limited by the pace moventis.es allows.',
  },
  moventis_tcc: {
    live: asked, history: 'file, 7 days',
    positions: 'estimated from the predictions at up to 5 hub stops',
    delays: 'only from the predictions at the hub stops, so very few',
    next: 'No GPS source known. Limited by the pace moventis.es allows.',
  },
  moventis_lleida: {
    live: (code) => (/^(120|121|122|401)$/.test(code) ? 'asked' : 'always'), history: 'file, 7 days',
    positions: 'estimated from the predictions at up to 9 stops, chosen to show both ways of every line, one about every 45 s',
    delays: 'predictions against the timetable',
    next: 'No GPS source known.',
  },
  moventis_valles: {
    live: asked, history: 'file, 7 days',
    positions: 'GPS from the AMB app; else estimated from the predictions at up to 12 hub stops',
    delays: 'where the GPS says the bus is against its trip in the timetable, when only one trip fits',
    next: 'It carries the lines the Sarbus timetable (`moventis_sarbus`) does not have. On 24 December 2026 production had them all here, because the published file had lost them; the version after it keeps the last timetable that had them, and with it their delays.',
  },
  amb: {
    live: always, history: 'file, 7 days',
    positions: 'GPS of the buses from the AMB app (unofficial key); AMB\'s open feed has no positions',
    delays: 'predicted times of the open feed (GTFS-RT) against the timetable; the arrival times shown come from the GPS when the bus\'s trip is known',
    next: 'The next stop and the direction are worked out from how the bus moves, since the direction in the feed is often the wrong one. Delays still come from predictions, and AMB\'s contain phantom trips.',
  },
  tmb: {
    live: (code, id, mode) => (mode === 'metro' && !METRO.has(code) ? '' : 'always'), history: 'buses: file, 7 days; metro: none',
    positions: 'metro: estimated from the arrival predictions, every 30 s; bus: estimated from the trip and its next stop in the T-mobilitat open data, every minute',
    delays: 'buses: the time at the next stop against the timetable; metro: none',
    next: 'Metro L9, L10 and the Montjuïc funicular have no predictions. TMB draws the Bus Turístic with real positions, so it has them; no public one found for the other buses.',
  },
  tram_tbx: {
    live: always, history: 'file, 7 days (their terms do not allow the database)',
    positions: 'GPS of each tram (TRAM GTFS-RT, official), every 20 s; estimated from the predicted times while that feed does not answer',
    delays: 'predicted times against the timetable',
    next: 'The time given with each position is not the moment the tram was there, so speeds are still worked out from the predictions.',
  },
  tram_tbs: {
    live: always, history: 'file, 7 days (their terms do not allow the database)',
    positions: 'GPS of each tram (TRAM GTFS-RT, official), every 20 s; estimated from the predicted times while that feed does not answer',
    delays: 'predicted times against the timetable',
    next: 'The time given with each position is not the moment the tram was there, so speeds are still worked out from the predictions.',
  },
  sagales: {
    live: always, history: 'file, 7 days',
    positions: 'GPS from the operator\'s website (unofficial), line by line; idle lines are asked less often',
    delays: 'the delay the website gives for the bus\'s next stop',
    next: 'The website offers no official feed. Lines with nothing recorded have few buses, or the site never shows them.',
  },
  girona: {
    live: always, history: 'file, 7 days',
    positions: 'estimated from the predictions at a few stops of each line (city website, unofficial)',
    delays: 'predictions against the timetable',
    next: 'No GPS source known.',
  },
  reus_transport: {
    live: always, history: 'file, 7 days',
    positions: 'estimated from the predictions at a few stops of each line (operator\'s website, unofficial)',
    delays: 'predictions against the timetable',
    next: 'No GPS source known.',
  },
  gencat_bus: {
    live: (code, id) => (MONBUS.has(id) ? 'always' : ''), history: 'file, 7 days',
    positions: 'none of its own; GPS from the AMB app for lines entering Barcelona, plus optional operator GPS for Monbus, TGO, Masats, Autocorb, Montferri Hermanos, Soler i Sauret and ALSA Catalunya; estimated from Monbus web predictions where GPS is absent',
    delays: 'Monbus: website or GPS delay; lines with AMB, TGO, Masats, Autocorb, Montferri, Soler i Sauret or ALSA GPS: where the GPS says the bus is against its trip in the timetable',
    next: 'The Generalitat publishes timetables only, so each company needs its own source. Additional operators are opt-in via credentials in `.env` (see docs/DATA_SOURCES.md).',
  },
  atm_urban: {
    live: (code, id) => (id.startsWith('CAL-') || id === 'ABR-Urbà' || id.startsWith('LIO-') ? 'always' : id.startsWith('FIG-') ? 'asked' : ''), history: 'file, 7 days',
    positions: 'Calafell: GPS from HIFE; liO (395, 566, 569): open GTFS-RT GPS (ODbL 1.0); Piera (PIE-*): optional Montferri GPS; Soler i Sauret (L57A/L61A): optional GMV SOAP GPS; ALSA (AND-*/BAL-*/ARAN-*): optional ALSA Catalunya GPS; Abrera: optional Monbus GPS or estimated from Monbus web predictions; Figueres: live stop arrivals from Fisersa',
    delays: 'Calafell, liO, Piera, Soler i Sauret, ALSA and Abrera GPS: against the timetable; Abrera web predictions: Monbus delay',
    next: 'Town networks with timetables only outside Calafell, liO, Piera, Soler i Sauret, ALSA, Abrera and Figueres.',
  },
  emt_tarragona: {
    live: asked, history: 'file, 7 days',
    positions: 'optional estimated positions from live stop arrival countdowns (ws.emtanemambtu.cat, no auth, no GPS)',
    delays: 'live stop countdowns against the timetable when enabled',
    next: 'Enabled on dev via `ARRIBO_TARRAGONA_LIVE=1`. No vehicle-position endpoint exists, so positions are estimated.',
  },
  teisa: {
    live: (code, id) => (TEISA.has(id) || id === 'AVE' ? 'always' : ''), history: 'file, 7 days',
    positions: 'optional live GPS on AVE, L3, L4, L6 and L9 (credentials in .env); fallback estimated from Girona bus website predictions on L3, L4, L6, L9 and L16',
    delays: 'GPS or Girona web predictions against TEISA open timetable',
    next: 'Open timetables and notices come from TEISA on GitHub; live GPS is opt-in via credentials in `.env`.',
  },
  tus_sabadell: {
    live: asked, history: 'file, 7 days',
    positions: 'optional estimated positions from live stop predictions (credentials in .env)',
    delays: 'live stop predictions against the timetable when enabled',
    next: 'Enabled on dev via `ARRIBO_TUS=1` and `TUS_AUTH` in host `.env`.',
  },
  tmesa_terrassa: {
    live: always, history: 'file, 7 days',
    positions: 'optional live SIRI 2.0 GPS (credentials in .env)',
    delays: 'SIRI delay and GPS position against the timetable when enabled',
    next: 'Enabled on dev via `ARRIBO_TMESA=1` and SIRI credentials in host `.env`.',
  },
  rubibus: {
    live: always, history: 'file, 7 days',
    positions: 'GPS from the operator\'s public website (unofficial), about once a minute',
    delays: 'where the GPS says the bus is against its trip in the timetable; the website\'s own times are not used for them',
    next: 'The website gives no bus numbers, so a bus cannot be followed from one day to the next and lost signal is not studied.',
  },
};

const hoursBetween = (from, to) => (Date.parse(to) - Date.parse(from)) / 3600000;
const stoppedAt = (provider, checkedAt) => Boolean(provider.delaysTo) && hoursBetween(provider.delaysTo, checkedAt) > STOPPED_HOURS;

// Best first.
const LEVELS = [
  ['gps+delays', 'GPS and delays', 'real position on the map, and its delays are recorded'],
  ['gps', 'GPS, no delays', 'real position on the map, but no delays recorded'],
  ['estimated+delays', 'Estimated and delays', 'position worked out from predictions, and its delays are recorded'],
  ['estimated', 'Estimated, no delays', 'position worked out from predictions, no delays recorded'],
  ['delays', 'Delays only', 'delays recorded, but never seen on the map'],
  ['polled', 'Live source, nothing seen', 'its source is polled, but gave neither a position nor a delay while we looked'],
  ['asked', 'Live times on request', 'live departures when someone opens a stop; nothing recorded'],
  ['timetable', 'Timetable only', 'no live data at all'],
];

const utcDay = (d) => Date.parse(`${d}T00:00:00Z`) / 86400000;
const recent = (date, today) => Boolean(date) && utcDay(today) - utcDay(date) <= FORGET_DAYS;

function levelOf(line, today, stopped = false) {
  const delays = !stopped && line.delays > 0 && recent(line.delaysOn, today);
  if (recent(line.gps, today)) return delays ? 'gps+delays' : 'gps';
  if (recent(line.estimated, today)) return delays ? 'estimated+delays' : 'estimated';
  if (delays) return 'delays';
  const live = PROVIDERS[line.agency].live(line.code, line.id, line.mode);
  return live === 'always' ? 'polled' : live === 'asked' ? 'asked' : 'timetable';
}

// Real speed between stops (Dades, "Real speed"). A provider needs positions of
// its own for it; the others have nothing to measure.
const WEEKS = 'a file with 5 weeks of totals';
const SPEEDS = {
  mataro: 'from its GPS and the stop visits in the database',
  renfe_rodalies: 'from the GPS, kept in the database per day',
  fgc: 'from the GPS (published every 2-3 minutes), kept in the database per day',
  moventis: `from the AMB app's GPS, ${WEEKS}`,
  moventis_sarbus: `from the AMB app's GPS, ${WEEKS}`,
  moventis_valles: `from the AMB app's GPS, ${WEEKS}`,
  gencat_bus: `only the lines in the AMB app, ${WEEKS}`,
  amb: `from the AMB app's GPS, ${WEEKS}`,
  sagales: `from its GPS, ${WEEKS}; no timetable to compare them with`,
  rubibus: `from its GPS, ${WEEKS}`,
  atm_urban: `only Calafell, from its GPS, ${WEEKS}`,
  tram_tbx: `from the last time predicted for each stop, not measured, ${WEEKS}`,
  tram_tbs: `from the last time predicted for each stop, not measured, ${WEEKS}`,
};
const speedsOf = (id) => SPEEDS[id] || 'none, it gives no real positions';

const getter = (base) => async (route) => {
  const res = await fetch(new URL(route, base), { headers: { 'User-Agent': 'arribo-tracking-inventory' }, signal: AbortSignal.timeout(30000) });
  if (!res.ok) throw new Error(`${route}: HTTP ${res.status}`);
  return res.json();
};

// Observations of one moment: { "<agency>:<line id>": { gps|estimated: true } }.
function seenPositions(byRef, byCode, { mataro, trains, buses }) {
  const seen = new Map();
  const unknown = {};
  const note = (agency, ref, code, estimated) => {
    const key = byRef.get(ref) || byCode.get(`${agency}:${code}`);
    if (!key) {
      if (code) (unknown[agency] ??= new Set()).add(code);
      return;
    }
    const s = seen.get(key) || {};
    s[estimated ? 'estimated' : 'gps'] = true;
    seen.set(key, s);
  };
  for (const l of mataro.lines || []) for (const b of l.activeBuses || []) note('mataro', null, l.code, b.isEstimated || !b.isRealTime);
  for (const v of [...(trains.trains || []), ...(buses.vehicles || [])]) note(v.agencyId, v.lineRef, v.lineCode, v.isEstimated);
  return { seen, unknown };
}

async function collect(base, { samples, every }) {
  const get = getter(base);
  const catalogue = (await get('/api/lines')).lines;
  if (!(catalogue?.length > 0)) throw new Error('the server has no lines yet');
  const old = fs.existsSync(path.join(ROOT, DATA)) ? readData() : { lines: [] };
  const before = new Map(old.lines.map((l) => [`${l.agency}:${l.id}`, l]));
  const today = new Intl.DateTimeFormat('en-CA', { timeZone: 'Europe/Madrid' }).format(new Date());

  const lines = new Map();
  const byRef = new Map();
  const byCode = new Map();
  const byCapitals = new Map();
  for (const l of catalogue) {
    if (!PROVIDERS[l.agencyId]) throw new Error(`provider ${l.agencyId} is not described in PROVIDERS`);
    const key = `${l.agencyId}:${l.id}`;
    const was = before.get(key) || {};
    const mode = METRO.has(l.code) || /^(L9|L10|FM)/.test(l.code) ? 'metro' : 'bus';
    lines.set(key, {
      agency: l.agencyId, id: l.id, code: l.code, name: (l.name || '').replace(/\s+/g, ' ').trim(),
      ...(l.agencyId === 'tmb' ? { mode } : {}), ...(l.subAgency ? { company: l.subAgency } : {}),
      gps: was.gps || '', estimated: was.estimated || '', delays: was.delays || 0, avgDelay: was.avgDelay ?? null, delaysOn: was.delaysOn || '',
    });
    if (l.lineRef) byRef.set(l.lineRef, key);
    if (!byCode.has(`${l.agencyId}:${l.code}`)) byCode.set(`${l.agencyId}:${l.code}`, key);
    if (!byCapitals.has(`${l.agencyId}:${l.code}`.toUpperCase())) byCapitals.set(`${l.agencyId}:${l.code}`.toUpperCase(), key);
  }

  const unknown = {};
  for (let i = 0; i < samples; i++) {
    if (i) await new Promise((r) => setTimeout(r, every * 1000));
    const [mataro, trains, buses] = await Promise.all([get('/api/network/vehicles'), get('/api/trains'), get('/api/moventis')]);
    const at = seenPositions(byRef, byCode, { mataro, trains, buses });
    for (const [key, s] of at.seen) {
      if (s.gps) lines.get(key).gps = today;
      if (s.estimated) lines.get(key).estimated = today;
    }
    for (const [agency, codes] of Object.entries(at.unknown)) for (const c of codes) (unknown[agency] ??= new Set()).add(c);
    console.log(`sample ${i + 1}/${samples}: ${at.seen.size} lines with vehicles`);
  }

  const [operators, moventis, mataro] = await Promise.all([
    get('/api/analytics/operators?hours=168'), get('/api/moventis?hours=168'), get('/api/analytics/journalism?hours=168'),
  ]);
  const note = (agency, code, n, avg) => {
    // The delays used to be listed in capitals: Sagalés' e9 as E9.
    const line = lines.get(byCode.get(`${agency}:${code}`) || byCapitals.get(`${agency}:${code}`.toUpperCase()));
    if (line && n > 0) Object.assign(line, { delays: n, avgDelay: avg, delaysOn: today });
  };
  // How far back a provider's delays go, and when the last one was.
  const spans = {};
  const span = (agency, from, to) => {
    if (from && to) spans[agency] = { delaysFrom: new Date(from).toISOString(), delaysTo: new Date(to).toISOString() };
  };
  for (const o of operators.operators || []) {
    span(o.id, o.firstTs, o.lastTs);
    for (const l of o.lines || []) note(o.id, l.line, l.visits, l.avgDelay);
  }
  for (const l of moventis.delays?.byLine || []) note('moventis', l.lineCode, l.observations, l.avgDelayMins);
  for (const l of mataro.report?.rankingMostDelayed || []) note('mataro', l.lineCode, l.visitCount, l.avgDelay);

  const names = Object.fromEntries(catalogue.map((l) => [l.agencyId, l.groupName || l.agency]));
  return {
    checkedOn: today,
    checkedAt: new Date().toISOString(),
    providers: Object.keys(names).map((id) => ({ id, name: names[id], ...spans[id] })),
    notInCatalogue: Object.fromEntries(Object.entries(unknown).map(([a, s]) => [a, [...s].sort()])),
    lines: [...lines.values()],
  };
}

function readData() {
  return JSON.parse(fs.readFileSync(path.join(ROOT, DATA), 'utf8'));
}

function dataText(d) {
  const { lines, ...head } = d;
  return `${JSON.stringify(head, null, 1).slice(0, -2)},\n "lines": [\n${lines.map((l) => `  ${JSON.stringify(l)}`).join(',\n')}\n ]\n}\n`;
}

const cell = (s) => String(s).replace(/\|/g, '\\|');
const table = (head, rows) => [`| ${head.join(' | ')} |`, `|${head.map(() => ' --- ').join('|')}|`, ...rows.map((r) => `| ${r.map(cell).join(' | ')} |`)].join('\n');
const day = (iso) => new Intl.DateTimeFormat('en-GB', { timeZone: 'Europe/Madrid', day: 'numeric', month: 'long', year: 'numeric' }).format(new Date(iso));
// How much a provider's delays span, out of the 7 days asked for.
function covers(p) {
  if (!p.delaysTo) return '';
  const h = hoursBetween(p.delaysFrom, p.delaysTo);
  return `${h < 48 ? `${Math.round(h)} hours` : `${Math.min(7, Math.round(h / 24))} days`}, until ${day(p.delaysTo)}`;
}
const count = (n) => n.toLocaleString('en-US');

function pages(data) {
  const today = data.checkedOn;
  const title = Object.fromEntries(LEVELS.map(([id, name]) => [id, name]));
  const rank = Object.fromEntries(LEVELS.map(([id], i) => [id, i]));
  const stopped = new Set(data.providers.filter((p) => stoppedAt(p, data.checkedAt)).map((p) => p.id));
  const lines = data.lines.map((l) => ({ ...l, level: levelOf(l, today, stopped.has(l.agency)) }));
  const of = (list, level) => list.filter((l) => l.level === level).length;
  const groups = data.providers.map((p) => ({ ...p, facts: PROVIDERS[p.id], lines: lines.filter((l) => l.agency === p.id) }));
  const note = `<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->`;
  const out = {};

  const companies = new Map();
  for (const l of lines) {
    if (!l.company) continue;
    const c = companies.get(l.company) || { n: 0, dark: 0 };
    c.n++;
    if (l.level === 'timetable') c.dark++;
    companies.set(l.company, c);
  }
  const dark = [...companies].filter(([, c]) => c.dark).sort((a, b) => b[1].dark - a[1].dark || a[0].localeCompare(b[0]));
  const unmatched = Object.entries(data.notInCatalogue || {});

  out[OVERVIEW] = `${note}

# What we track, and how

Every provider and line Arribo! knows, and what live data each one really gives. Checked on **${today}** against the running production server.
Keys, flags, request pace and which sources are official: [DATA_SOURCES.md](DATA_SOURCES.md).

**${count(lines.length)} lines** from **${groups.length} providers**.

${table(['How well a line is tracked', 'Lines', 'Share', 'Meaning'], LEVELS.map(([id, name, meaning]) => [name, count(of(lines, id)), `${Math.round((of(lines, id) / lines.length) * 100)}%`, meaning]))}

## Providers

${table(['Provider', 'Lines', 'GPS', 'Estimated position', 'Delays recorded', 'Live source, nothing seen', 'Live on request', 'Timetable only'], groups.map((g) => [
    `[${g.name}](tracking/${g.id}.md) \`${g.id}\``, count(g.lines.length),
    of(g.lines, 'gps+delays') + of(g.lines, 'gps'), of(g.lines, 'estimated+delays') + of(g.lines, 'estimated'),
    of(g.lines, 'gps+delays') + of(g.lines, 'estimated+delays') + of(g.lines, 'delays'),
    of(g.lines, 'polled'), of(g.lines, 'asked'), of(g.lines, 'timetable'),
  ]))}

## How each provider is tracked

${table(['Provider', 'Positions', 'Delays', 'Delays kept in', 'What is there now', 'Real speeds'], groups.map((g) => [g.name, g.facts.positions, g.facts.delays, g.facts.history, covers(g), speedsOf(g.id)]))}

${stopped.size ? `**Stopped:** ${groups.filter((g) => stopped.has(g.id)).map((g) => `${g.name} has recorded no delay since ${day(g.delaysTo)}, so its lines count as having none`).join('; ')}.

` : ''}## Where work would help

By provider, those with the most lines without a recorded delay first.

${table(['Provider', 'Lines without delays', 'What is missing'], groups.map((g) => [g, g.lines.filter((l) => !l.level.includes('delays')).length]).filter(([g]) => g.facts.next).sort((a, b) => b[1] - a[1]).map(([g, n]) => [g.name, `${n} of ${g.lines.length}`, g.facts.next]))}

### Companies with timetable-only lines

The Generalitat's interurban network is run by many companies. A live source from one of the first in this list would cover the most lines.

${table(['Company', 'Timetable only', 'Lines'], dark.slice(0, 25).map(([name, c]) => [name, c.dark, c.n]))}
${dark.length > 25 ? `\n${dark.length - 25} more companies have ${dark.slice(25).reduce((n, [, c]) => n + c.dark, 0)} such lines between them; see [gencat_bus](tracking/gencat_bus.md).\n` : ''}${unmatched.length ? `
### Vehicles whose line we do not list

Seen with a position, but their line code matches no line of that provider in the catalogue:

${unmatched.map(([a, codes]) => `- \`${a}\`: ${codes.join(', ')}`).join('\n')}
` : ''}
## Keeping this up to date

\`\`\`bash
node scripts/tracking_inventory.js --url http://127.0.0.1:3000 --samples 5   # a running server with every feed on
\`\`\`

- It takes the lines from the server and notes which ones have vehicles and delays. The results are in [tracking/lines.json](tracking/lines.json), and the pages are written from that file.
- A run only sees the lines in service at that moment. Sightings keep their date, add up from run to run and count for ${FORGET_DAYS} days, so runs at night, at rush hour and at the weekend complete the picture.
- "Nothing seen" and "timetable only" are therefore not the same: the first may just have had no service while we looked.
- The text about each provider is in \`PROVIDERS\` and \`SPEEDS\` in [scripts/tracking_inventory.js](../scripts/tracking_inventory.js). A new provider must be described there, or the script stops. \`test/tracking_inventory_test.js\` checks that the pages match the data.
`;

  for (const g of groups) {
    const sub = g.lines.some((l) => l.company);
    const sorted = [...g.lines].sort((a, b) => rank[a.level] - rank[b.level] || a.code.localeCompare(b.code, 'ca', { numeric: true }) || a.id.localeCompare(b.id));
    out[`${DIR}/${g.id}.md`] = `${note}

# ${g.name}

\`${g.id}\`, ${g.lines.length} lines, checked on ${today}. [All providers](../TRACKING.md)

- **Positions:** ${g.facts.positions}.
- **Delays:** ${g.facts.delays}.
- **Delays kept in:** ${g.facts.history}.${g.delaysTo ? ` There now: ${covers(g)}.` : ''}
- **Real speeds:** ${speedsOf(g.id)}.
${g.facts.next ? `- **Missing:** ${g.facts.next}\n` : ''}
${LEVELS.filter(([id]) => of(g.lines, id)).map(([id, name]) => `${name}: ${of(g.lines, id)}`).join(' · ')}

${table(['Line', 'Name', ...(sub ? ['Company'] : []), 'Tracked by', 'GPS seen', 'Estimated seen', 'Delays in 7 days', 'Average (min)'], sorted.map((l) => {
      const delays = l.level.includes('delays');
      return [l.id === l.code || g.id === 'mataro' ? l.code : `${l.code} (${l.id})`, l.name, ...(sub ? [l.company || ''] : []), title[l.level], l.gps, l.estimated, delays ? count(l.delays) : '', delays ? l.avgDelay : ''];
    }))}
`;
  }
  return out;
}

function stale(data) {
  const want = pages(data);
  const bad = Object.entries(want).filter(([f, text]) => !fs.existsSync(path.join(ROOT, f)) || fs.readFileSync(path.join(ROOT, f), 'utf8').replace(/\r\n/g, '\n') !== text).map(([f]) => f);
  const extra = fs.readdirSync(path.join(ROOT, DIR)).map((f) => `${DIR}/${f}`).filter((f) => f.endsWith('.md') && !want[f]);
  return [...bad, ...extra];
}

function write(data) {
  fs.mkdirSync(path.join(ROOT, DIR), { recursive: true });
  const want = pages(data);
  for (const [f, text] of Object.entries(want)) fs.writeFileSync(path.join(ROOT, f), text);
  for (const f of fs.readdirSync(path.join(ROOT, DIR))) if (f.endsWith('.md') && !want[`${DIR}/${f}`]) fs.unlinkSync(path.join(ROOT, DIR, f));
  console.log(`${data.lines.length} lines of ${data.providers.length} providers written to ${OVERVIEW} and ${DIR}/`);
}

async function main(argv) {
  const opt = (name, def) => (argv.includes(name) ? argv[argv.indexOf(name) + 1] : def);
  if (argv.includes('--check')) {
    const bad = stale(readData());
    if (bad.length) throw new Error(`out of date, run with --render: ${bad.join(', ')}`);
    return;
  }
  if (argv.includes('--render')) return write(readData());
  const url = opt('--url');
  if (!url) throw new Error('usage: --url <server> [--samples n] [--every seconds] | --render | --check');
  const data = await collect(url, { samples: Math.max(1, Number(opt('--samples', 1))), every: Number(opt('--every', 60)) });
  fs.mkdirSync(path.join(ROOT, DIR), { recursive: true });
  fs.writeFileSync(path.join(ROOT, DATA), dataText(data));
  write(data);
}

if (require.main === module) {
  main(process.argv.slice(2)).catch((err) => {
    console.error(`[tracking] ${err.message}`);
    process.exitCode = 1;
  });
}

module.exports = { PROVIDERS, SPEEDS, LEVELS, FORGET_DAYS, levelOf, stoppedAt, seenPositions, readData, stale };
