/** Keeps the board, transfer and alight labels of a route apart and inside the map. */
import type L from 'leaflet';

export interface Badge {
  marker: L.Marker;
  anchorX: number;
  anchorY: number;
}

interface Box {
  l: number;
  t: number;
  r: number;
  b: number;
}

const overlap = (a: Box, b: Box) =>
  Math.max(0, Math.min(a.r, b.r) - Math.max(a.l, b.l)) * Math.max(0, Math.min(a.b, b.b) - Math.max(a.t, b.t));

/** What lies over the map and should not be covered: its controls, the pins and the page's buttons. */
function obstaclesOf(map: L.Map, width: number, height: number): Box[] {
  const container = map.getContainer();
  const rect = container.getBoundingClientRect();
  if (rect.width <= 0 || rect.height <= 0) {
    return width <= 768 ? [{ l: 0, t: 0, r: 52, b: 86 }, { l: 0, t: Math.max(0, height - 86), r: width, b: height }] : [];
  }
  const boxes: Box[] = [];
  const add = (el: Element | null | undefined, pad: number) => {
    if (!(el instanceof HTMLElement) || el.hidden || el.style.display === 'none') return;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return;
    const box = { l: r.left - rect.left - pad, t: r.top - rect.top - pad, r: r.right - rect.left + pad, b: r.bottom - rect.top + pad };
    if (box.r > 0 && box.l < width && box.b > 0 && box.t < height) boxes.push(box);
  };
  for (const selector of ['.leaflet-control-zoom', '.leaflet-control-attribution', '.user-location-badge']) add(container.querySelector(selector), 4);
  for (const pin of container.querySelectorAll('.itinerary-walk-pin')) add(pin, 4);
  add(container.parentElement?.querySelector('.plan-map-pick-banner'), 4);
  add(container.parentElement?.querySelector('.btn-floating-routes'), 6);
  return boxes;
}

export function layoutBadges(map: L.Map, badges: readonly Badge[]): void {
  if (!badges.length) return;
  const size = map.getSize();
  const width = size.x > 0 ? size.x : 1280;
  const height = size.y > 0 ? size.y : 800;
  const compact = map.getZoom() <= 10 || width <= 480;
  const pad = 8;
  const edge = 8;
  const maxX = Math.max(edge, width - edge);
  const maxY = Math.max(edge, height - edge);
  const placed: Box[] = [];
  const obstacles = obstaclesOf(map, width, height);

  for (const { marker, anchorX, anchorY } of badges) {
    const el = marker.getElement()?.querySelector<HTMLElement>('.itinerary-node-badge');
    if (!el) continue;
    el.classList.toggle('is-compact', compact);
    let w = el.offsetWidth || 190;
    let h = el.offsetHeight || 42;
    if (!compact && w > width - edge * 2) {
      el.classList.add('is-compact');
      w = el.offsetWidth || Math.min(160, w);
      h = el.offsetHeight || h;
    }
    const p = map.latLngToContainerPoint(marker.getLatLng());
    const stepY = h + 10;
    const leftX = -(w - anchorX * 2);
    const clamp = (delta: number, min: number, max: number) => (min <= max ? Math.max(min, Math.min(max, delta)) : Math.round((min + max) / 2));
    const clampDx = (dx: number) => clamp(dx, edge - (p.x - anchorX), maxX - (p.x - anchorX + w));
    const clampDy = (dy: number) => clamp(dy, edge - (p.y - anchorY), maxY - (p.y - anchorY + h));
    const x0 = Math.round(clampDx(0));
    const candidates: [number, number][] = [
      [0, 0], [0, -stepY], [0, stepY], [leftX, 0], [leftX, -stepY],
      [leftX, stepY], [0, -stepY * 2], [0, stepY * 2], [leftX, -stepY * 2], [leftX, stepY * 2],
      [x0, 0], [x0, -stepY], [x0, stepY],
      [x0, Math.round(clampDy(0))], [x0, Math.round(clampDy(-stepY))], [x0, Math.round(clampDy(stepY))],
    ];

    let best = candidates[0]!;
    let bestScore = Infinity;
    for (const candidate of candidates) {
      const l = p.x - anchorX + candidate[0];
      const top = p.y - anchorY + candidate[1];
      const raw = { l, t: top, r: l + w, b: top + h };
      const padded = { l: raw.l - pad, t: raw.t - pad, r: raw.r + pad, b: raw.b + pad };
      const score = (Math.max(0, edge - raw.l) + Math.max(0, raw.r - maxX)) * 100000
        + (Math.max(0, edge - raw.t) + Math.max(0, raw.b - maxY)) * 50000
        + placed.reduce((sum, other) => sum + overlap(padded, other), 0) * 100
        + obstacles.reduce((sum, other) => sum + overlap(raw, other), 0) * 10;
      if (score === 0) {
        best = candidate;
        break;
      }
      if (score < bestScore) {
        bestScore = score;
        best = candidate;
      }
    }

    const dx = Math.round(clampDx(best[0]));
    const dy = Math.round(best[1]);
    el.style.setProperty('--badge-dx', `${dx}px`);
    el.style.setProperty('--badge-dy', `${dy}px`);
    const l = p.x - anchorX + dx;
    const top = p.y - anchorY + dy;
    placed.push({ l: l - pad, t: top - pad, r: l + w + pad, b: top + h + pad });
  }
}
