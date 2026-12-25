'use strict';
/** Google My Maps' KML of a bus line, and the arithmetic of a route on the ground. */

/** The stops ("name >> where the bus goes") and lines of a map, in its order. */
function readKml(xml) {
  const stops = [], lines = [];
  for (const m of xml.matchAll(/<Placemark>([\s\S]*?)<\/Placemark>/g)) {
    const name = ((/<name>([\s\S]*?)<\/name>/.exec(m[1]) || [])[1] || '').replace(/<!\[CDATA\[|\]\]>/g, '').replace(/&apos;|&#39;/g, "'").trim();
    const points = [...((/<coordinates>([\s\S]*?)<\/coordinates>/.exec(m[1]) || [])[1] || '').matchAll(/(-?[\d.]+),(-?[\d.]+)/g)].map((c) => [Number(c[2]), Number(c[1])]);
    if (/<LineString>/.test(m[1])) lines.push({ name, points });
    else {
      const [stop, ...to] = name.split('>>').map((s) => s.trim());
      stops.push({ name: stop, to: to.join('>'), at: points[0] });
    }
  }
  return { stops, lines };
}

const rad = Math.PI / 180;
/** Metres between two [lat, lon]. */
function metres(a, b) {
  return Math.hypot((b[1] - a[1]) * rad * Math.cos((a[0] + b[0]) / 2 * rad), (b[0] - a[0]) * rad) * 6371000;
}

/** Where a point falls on each stretch of a line: the stretch, the part of it, and how far off. */
function falls(line, p) {
  const k = Math.cos(p[0] * rad), out = [];
  for (let i = 1; i < line.length; i++) {
    const ax = (line[i - 1][1] - p[1]) * k, ay = line[i - 1][0] - p[0];
    const dx = (line[i][1] - p[1]) * k - ax, dy = line[i][0] - p[0] - ay;
    const t = Math.max(0, Math.min(1, -(ax * dx + ay * dy) / (dx * dx + dy * dy || 1)));
    out.push({ i: i - 1, t, off: Math.hypot(ax + t * dx, ay + t * dy) * 111195 });
  }
  return out;
}

/** The part of a line from the first stop to the last, passing by all of them in order; `off` is the farthest one's distance. */
function along(line, stops) {
  let before = null;
  const trail = [];
  for (const p of stops) {
    const here = falls(line, p);
    if (!before) before = here.map((f) => ({ cost: f.off, from: -1, f }));
    else {
      let best = -1;
      before = here.map((f, i) => {
        if (best < 0 || trail.at(-1)[i].cost < trail.at(-1)[best].cost) best = i;
        // On the same stretch a stop cannot come before the last one.
        const back = best === i && trail.at(-1)[i].f.t > f.t ? 1e4 : 0;
        return { cost: trail.at(-1)[best].cost + f.off + back, from: best, f };
      });
    }
    trail.push(before);
  }
  let j = before.reduce((b, x, i) => (x.cost < before[b].cost ? i : b), 0);
  const places = [];
  for (let k = trail.length - 1; k >= 0; k--) { places.unshift(trail[k][j].f); j = trail[k][j].from; }
  const point = (f) => line[f.i].map((v, d) => v + (line[f.i + 1][d] - v) * f.t);
  const first = places[0], last = places.at(-1);
  return {
    points: [point(first), ...line.slice(first.i + 1, last.i + 1), point(last)],
    off: Math.max(...places.map((f) => f.off)),
  };
}

/** A line with another way between the two places where `detour` touches it. */
function withDetour(line, detour) {
  const at = (p) => line.reduce((b, q, i) => (metres(q, p) < metres(line[b], p) ? i : b), 0);
  let way = detour, from = at(way[0]), to = at(way.at(-1));
  if (from > to) { way = way.toReversed(); [from, to] = [to, from]; }
  return [...line.slice(0, from + 1), ...way, ...line.slice(to)];
}

module.exports = { readKml, metres, along, withDetour };
