/**
 * The stops and the path of every line and direction, as a running Arribo server
 * gives them. Used by the scripts that work out roads and speed limits.
 */
'use strict';

const fs = require('node:fs');

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Waits when the server's request limit is reached; null for a line it does not have. */
async function getJson(url) {
  for (let tries = 0; ; tries++) {
    const res = await fetch(url, { signal: AbortSignal.timeout(60000) });
    if (res.ok) return res.json();
    if (res.status === 404 || tries > 8) return null;
    await sleep(8000);
  }
}

/**
 * Every direction with a path of its own: { ref, direction, stops, coords }, [lat, lon] pairs.
 * `wanted` chooses the operators (all when left out).
 */
async function serverLines(server, wanted = () => true) {
  const [list, drawn] = [await getJson(`${server}/api/lines`), await getJson(`${server}/api/network/rail-routes`)];
  const refs = new Set();
  for (const l of [...list.lines, ...drawn.lines]) {
    if (wanted(l.agencyId)) refs.add(l.agencyId === 'mataro' ? String(l.id ?? l.code).replace(/^L/, '') : l.lineRef);
  }
  const todo = [...refs].filter(Boolean).flatMap((ref) => [0, 1].map((direction) => ({ ref, direction })));
  const out = [];
  const work = async () => {
    for (let job = todo.pop(); job; job = todo.pop()) {
      const data = (await getJson(`${server}/api/line/${encodeURIComponent(job.ref)}?direction=${job.direction}`))?.data;
      if (!data?.stops?.length || !(data.coords?.length > 1) || data.geometrySource === 'gtfs_stops') continue;
      out.push({ ...job, stops: data.stops.map((s) => [s.lat, s.lon]), coords: data.coords.map((c) => (Array.isArray(c) ? c : [c.lat, c.lon])) });
    }
  };
  await Promise.all([work(), work(), work()]);
  return out;
}

/** The same from `cache` when that file exists; otherwise asks and keeps the answer there. */
async function cachedServerLines(server, cache, wanted) {
  if (cache && fs.existsSync(cache)) return JSON.parse(fs.readFileSync(cache, 'utf8'));
  const lines = await serverLines(server, wanted);
  if (cache) fs.writeFileSync(cache, JSON.stringify(lines));
  return lines;
}

module.exports = { getJson, serverLines, cachedServerLines };
