// Shared geometry, canvas renderer, and vehicle helpers for NetworkMap.

/**
 * Canonical line key: always 'L<n>', from either shape.
 */
export function canonicalLineCode(value) {
  const m = /^L?(\d+)$/i.exec(String(value ?? '').trim());
  return m ? `L${m[1]}` : '';
}

/** Matches TransitMap.busMarkerKey's identity, scoped by line so two lines can
 *  never collide on one map. */
export function networkBusMarkerKey(bus) {
  const id = String(bus.vehicleId || bus.tripId || '').trim();
  return `${canonicalLineCode(bus.lineCode || bus.lineId)}|${id}`;
}

// Most lines the legend lists one by one; beyond, one entry per operator.
export const NETWORK_LEGEND_MAX = 16;

export const CATALONIA_CENTER = [41.72, 1.82];
export const CATALONIA_ZOOM = 8;
export const CATALONIA_BOUNDS = [{ lat: 40.52, lng: 0.16 }, { lat: 42.86, lng: 3.33 }];

/** Bound on train markers, far above the ~350 trains/metro/trams feeds report. */
export const MAX_TRAIN_MARKERS = 1500;
/** Bound on Canvas regional/metropolitan bus markers (Canvas draws 2,000 in ~2 ms). */
export const MAX_MOV_MARKERS = 2000;
/** Staleness backstop for entries carried across a physical-only SSE snapshot. */
export const CARRIED_ENTRY_TTL_MS = 150000;
/** Neutral slate for a special service: it has no catalog colour. */
export const SPECIAL_SERVICE_COLOR = '#64748b';

export function vehicleRadiusForZoom(z) {
  if (z <= 10) return 5;
  if (z <= 12) return 6.5;
  if (z === 13) return 9;
  return 11;
}

export function isGhostBus(bus) {
  return Boolean(bus && (bus.isGhostVehicle || bus.isTheoretical ||
    (bus.vehicleId && String(bus.vehicleId).startsWith('EST_'))));
}

export function isStreamBlindBus(bus) {
  return isGhostBus(bus) || Boolean(bus && bus.isEstimated);
}

export function carriedEntryAgeMs(bus) {
  const raw = bus.lastUpdate ?? bus.lastSeen ?? bus.observedAt ?? bus.recordedAt ?? bus.timestamp;
  if (raw === undefined || raw === null || raw === '') return NaN;
  const t = typeof raw === 'number' ? raw : Date.parse(raw);
  return Number.isFinite(t) ? t : NaN;
}

export function isCarriedEntryValid(bus) {
  const t = carriedEntryAgeMs(bus);
  return !Number.isFinite(t) || (Date.now() - t) <= CARRIED_ENTRY_TTL_MS;
}

/** Coerces a route payload into [[lat, lon], ...], preserving zero coordinates. */
export function normalizeCoords(coords) {
  if (!Array.isArray(coords)) return [];
  const out = [];
  for (const p of coords) {
    if (!p) continue;
    const lat = Number(Array.isArray(p) ? p[0] : p.lat);
    const lon = Number(Array.isArray(p) ? p[1] : p.lon);
    if (Number.isFinite(lat) && Number.isFinite(lon)) out.push([lat, lon]);
  }
  return out;
}

/** Decodes a Google Encoded Polyline string (1e5 precision) into [[lat, lon], ...]. */
export function decodePolyline5(str) {
  if (typeof str !== 'string' || !str) return [];
  const pts = [];
  let index = 0;
  let lat = 0;
  let lon = 0;
  const len = str.length;
  while (index < len) {
    let b;
    let shift = 0;
    let result = 0;
    do {
      b = str.charCodeAt(index++) - 63;
      result |= (b & 0x1f) << shift;
      shift += 5;
    } while (b >= 0x20 && index < len);
    lat += (result & 1) ? ~(result >> 1) : (result >> 1);

    shift = 0;
    result = 0;
    do {
      b = str.charCodeAt(index++) - 63;
      result |= (b & 0x1f) << shift;
      shift += 5;
    } while (b >= 0x20 && index < len);
    lon += (result & 1) ? ~(result >> 1) : (result >> 1);
    pts.push([lat / 1e5, lon / 1e5]);
  }
  return pts;
}

/**
 * Whether a polyline's path crosses the bounds: its box first (cheap), then
 * each segment, so a line whose box covers the view but whose path does not
 * enter it is not counted.
 */
export function pathCrossesBounds(layer, bounds) {
  if (!layer || typeof layer.getBounds !== 'function' || typeof layer.getLatLngs !== 'function') return false;
  const box = layer.getBounds();
  if (!box.isValid() || !bounds.intersects(box)) return false;
  const s = bounds.getSouth(); const n = bounds.getNorth();
  const w = bounds.getWest(); const e = bounds.getEast();
  const inside = (p) => p.lat >= s && p.lat <= n && p.lng >= w && p.lng <= e;
  // Liang-Barsky clip of segment a-b against the rectangle.
  const crosses = (a, b) => {
    let t0 = 0; let t1 = 1;
    const dx = b.lng - a.lng; const dy = b.lat - a.lat;
    const edges = [[-dx, a.lng - w], [dx, e - a.lng], [-dy, a.lat - s], [dy, n - a.lat]];
    for (const [p, q] of edges) {
      if (p === 0) { if (q < 0) return false; continue; }
      const r = q / p;
      if (p < 0) { if (r > t1) return false; if (r > t0) t0 = r; } else { if (r < t0) return false; if (r < t1) t1 = r; }
    }
    return true;
  };
  const parts = layer.getLatLngs();
  const lists = parts.length && Array.isArray(parts[0]) ? parts : [parts];
  for (const pts of lists) {
    for (let i = 0; i < pts.length; i++) {
      if (inside(pts[i])) return true;
      if (i > 0 && crosses(pts[i - 1], pts[i])) return true;
    }
  }
  return false;
}

/**
 * Custom Leaflet Canvas renderer for network-map vehicle pins: draws circular
 * bus pins and rounded-square rail/metro/tram pins with crisp rings, status
 * dots (z >= 11), and centred line codes (z >= 13) in a single Canvas pass.
 */
export function createVehicleCanvas(options) {
  const VehicleCanvas = L.Canvas.extend({
    _updateCircle(layer) {
      if (!this._drawing || layer._empty()) return;
      const p = layer._point;
      const ctx = this._ctx;
      const r = Math.max(Math.round(layer._radius), 1);
      const opts = layer.options;
      ctx.save();
      ctx.beginPath();
      if (opts._shape === 'rail' && r >= 5) {
        const s = r * 1.9;
        const x = p.x - s / 2;
        const y = p.y - s / 2;
        const cr = Math.max(2, Math.round(r * 0.45));
        ctx.moveTo(x + cr, y);
        ctx.arcTo(x + s, y, x + s, y + s, cr);
        ctx.arcTo(x + s, y + s, x, y + s, cr);
        ctx.arcTo(x, y + s, x, y, cr);
        ctx.arcTo(x, y, x + s, y, cr);
        ctx.closePath();
      } else {
        ctx.arc(p.x, p.y, r, 0, Math.PI * 2, false);
      }
      if (opts.fill) {
        ctx.globalAlpha = opts.fillOpacity;
        ctx.fillStyle = opts.fillColor || opts.color;
        ctx.fill();
      }
      if (opts.stroke && opts.weight !== 0) {
        if (ctx.setLineDash && opts.dashArray) {
          ctx.setLineDash(Array.isArray(opts.dashArray) ? opts.dashArray : String(opts.dashArray).split(/\s+|,/).map(Number));
        }
        ctx.globalAlpha = opts.opacity;
        ctx.lineWidth = opts.weight;
        ctx.strokeStyle = opts.color;
        ctx.stroke();
        if (ctx.setLineDash && opts.dashArray) ctx.setLineDash([]);
      }
      if (r >= 9 && opts._label) {
        const txt = String(opts._label).slice(0, 4);
        ctx.globalAlpha = 1;
        ctx.fillStyle = opts._ink || opts.color;
        ctx.font = `700 ${txt.length >= 4 ? 7 : 8.5}px system-ui, -apple-system, sans-serif`;
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        ctx.fillText(txt, p.x, p.y + 0.5);
      }
      if (r >= 6 && opts._dotColor) {
        const dr = r >= 9 ? 3.2 : 2.3;
        const dx = p.x + r * 0.68;
        const dy = p.y + r * 0.68;
        ctx.globalAlpha = 1;
        ctx.beginPath();
        ctx.arc(dx, dy, dr, 0, Math.PI * 2, false);
        ctx.fillStyle = opts._dotColor;
        ctx.fill();
        ctx.lineWidth = 1.2;
        ctx.strokeStyle = opts._ringColor || opts.color;
        ctx.stroke();
      }
      ctx.restore();
    }
  });
  return new VehicleCanvas(options);
}

export const NetworkMapHelpers = {
  canonicalLineCode,
  networkBusMarkerKey,
  NETWORK_LEGEND_MAX,
  pathCrossesBounds,
  CATALONIA_CENTER,
  CATALONIA_ZOOM,
  CATALONIA_BOUNDS,
  createVehicleCanvas,
  MAX_TRAIN_MARKERS,
  MAX_MOV_MARKERS,
  vehicleRadiusForZoom
};
