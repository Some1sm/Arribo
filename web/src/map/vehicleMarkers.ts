/**
 * The vehicle markers of the line map: the glide along the road (pure, without allocations per
 * frame) and the three looks a vehicle can have (measured, extrapolated, timetable-only).
 */
import type { LatLon, Vehicle } from '../shared/api/line';
import { contrastInk } from '../shared/colors';
import { esc } from '../shared/text';
import { busNumber, isPredictedPosition } from '../shared/vehicles';
import { t } from '../shared/i18n/runtime';
import { vehicleIconFor } from './lineIcons';

const RAD = Math.PI / 180;
const M_PER_DEG = 111320;

/** Metres between two points (equirectangular: good to the metre at these distances). */
export function distanceM(lat1: number, lon1: number, lat2: number, lon2: number): number {
  const dLat = (lat2 - lat1) * M_PER_DEG;
  const dLon = (lon2 - lon1) * M_PER_DEG * Math.cos(lat1 * RAD);
  return Math.sqrt(dLat * dLat + dLon * dLon);
}

/** Degrees clockwise from north. */
export function bearingDeg(lat1: number, lon1: number, lat2: number, lon2: number): number {
  const dLon = (lon2 - lon1) * RAD;
  const y = Math.sin(dLon) * Math.cos(lat2 * RAD);
  const x = Math.cos(lat1 * RAD) * Math.sin(lat2 * RAD) - Math.sin(lat1 * RAD) * Math.cos(lat2 * RAD) * Math.cos(dLon);
  return Math.round((Math.atan2(y, x) / RAD + 360) % 360);
}

export interface Snap {
  lat: number;
  lon: number;
  index: number;
  bearing: number;
  distanceMeters: number;
}

export const newSnap = (): Snap => ({ lat: 0, lon: 0, index: 0, bearing: 0, distanceMeters: 0 });

function scan(lat: number, lon: number, line: readonly LatLon[], start: number, end: number, cosLat: number, out: Snap): void {
  let best = Infinity;
  for (let i = start; i <= end; i++) {
    const p1 = line[i]!;
    const p2 = line[i + 1]!;
    const dx = p2[1] - p1[1];
    const dy = p2[0] - p1[0];
    const lenSq = dx * dx + dy * dy;
    let at = lenSq > 0 ? ((lon - p1[1]) * dx + (lat - p1[0]) * dy) / lenSq : 0;
    at = at < 0 ? 0 : at > 1 ? 1 : at;
    const y = p1[0] + at * dy;
    const x = p1[1] + at * dx;
    const dLat = lat - y;
    const dLon = (lon - x) * cosLat;
    const sq = dLat * dLat + dLon * dLon;
    if (sq < best) {
      best = sq;
      out.index = i;
      out.lat = y;
      out.lon = x;
    }
  }
  const a = line[out.index]!;
  const b = line[out.index + 1]!;
  out.bearing = bearingDeg(a[0], a[1], b[0], b[1]);
  out.distanceMeters = Math.sqrt(best) * M_PER_DEG;
}

const full = newSnap();

/**
 * The closest point of the path. With `hint` (the last segment) a long path is searched around
 * it first. Writes into `out` and returns it.
 */
export function snapToPath(lat: number, lon: number, line: readonly LatLon[], hint = -1, out: Snap = newSnap()): Snap {
  if (line.length < 2) {
    out.lat = line[0]?.[0] ?? lat;
    out.lon = line[0]?.[1] ?? lon;
    out.index = 0;
    out.bearing = 0;
    out.distanceMeters = line[0] ? distanceM(lat, lon, out.lat, out.lon) : 0;
    return out;
  }
  const cosLat = Math.cos(lat * RAD) || 0.75;
  const max = line.length - 2;
  if (hint >= 0 && hint <= max && line.length > 60) {
    let lo = Math.max(0, hint - 15);
    let hi = Math.min(max, hint + 30);
    scan(lat, lon, line, lo, hi, cosLat, out);
    // Best match on the window's edge: the bus is past it, so follow it.
    while ((out.index === lo && lo > 0) || (out.index === hi && hi < max)) {
      if (out.index === lo) lo = Math.max(0, lo - 45);
      else hi = Math.min(max, hi + 45);
      scan(lat, lon, line, lo, hi, cosLat, out);
    }
    // Any other match must not be clearly beaten by the rest of the route.
    if (out.distanceMeters < 15) return out;
    scan(lat, lon, line, 0, max, cosLat, full);
    if (out.distanceMeters < 60 && out.distanceMeters - full.distanceMeters < 15) return out;
    return Object.assign(out, full);
  }
  scan(lat, lon, line, 0, max, cosLat, out);
  return out;
}

/** Where a marker is and where it is going. Mutated in place by `glideStep`. */
export interface Glide {
  lat: number;
  lon: number;
  targetLat: number;
  targetLon: number;
  /** Null: leave the bearing alone. */
  targetBearing: number;
  currentBearing: number;
  /** The path it glides along, or null for a straight line. */
  path: readonly LatLon[] | null;
  segment: number;
  /** The vehicle reported its own bearing: the road's does not replace it. */
  ownBearing: boolean;
  /** Stopped at a terminus: it jumps there, no glide. */
  layover: boolean;
}

const step = newSnap();
const EPS = 0.000002;
/** Further than this is a jump, not a drive. */
const JUMP_DEG = 0.005;

/**
 * Moves one frame towards the target. `dt` in seconds; `instant` for reduced motion.
 * Returns whether there is still something to animate.
 */
export function glideStep(g: Glide, dt: number, instant = false): boolean {
  const dLat = g.targetLat - g.lat;
  const dLon = g.targetLon - g.lon;
  const dist = Math.sqrt(dLat * dLat + dLon * dLon);
  const target = ((g.targetBearing % 360) + 360) % 360;
  if (instant || g.layover) {
    g.lat = g.targetLat;
    g.lon = g.targetLon;
    g.currentBearing = target;
    return false;
  }
  let moving = false;
  if (dist > JUMP_DEG || (dist > 0 && dist <= EPS)) {
    g.lat = g.targetLat;
    g.lon = g.targetLon;
  } else if (dist > EPS) {
    const alpha = 1 - Math.exp(-5 * dt);
    let lat = g.lat + dLat * alpha;
    let lon = g.lon + dLon * alpha;
    if (g.path && g.path.length > 2 && dist < 0.003) {
      snapToPath(lat, lon, g.path, g.segment, step);
      if (step.distanceMeters < 40) {
        g.segment = step.index;
        lat = step.lat;
        lon = step.lon;
        if (!g.ownBearing) g.targetBearing = step.bearing;
      }
    }
    const rLat = g.targetLat - lat;
    const rLon = g.targetLon - lon;
    const rest = Math.sqrt(rLat * rLat + rLon * rLon);
    // Not getting closer (a vertex oscillation) counts as arrived, so that the loop can sleep.
    if (rest <= EPS || rest >= dist - 1e-9) {
      g.lat = g.targetLat;
      g.lon = g.targetLon;
    } else {
      g.lat = lat;
      g.lon = lon;
      moving = true;
    }
  }
  const to = ((g.targetBearing % 360) + 360) % 360;
  const delta = ((to - g.currentBearing + 540) % 360) - 180;
  if (Math.abs(delta) >= 0.5) {
    g.currentBearing = (g.currentBearing + delta * (1 - Math.exp(-7.5 * dt)) + 360) % 360;
    if (Math.abs(((to - g.currentBearing + 540) % 360) - 180) < 0.5) g.currentBearing = to;
    else moving = true;
  }
  return moving;
}

/** A timetable vehicle: no position was measured or predicted for it. */
export const isTimetableOnly = (v: Vehicle): boolean => Boolean(
  v.isGhostVehicle || v.isTheoretical ||
  (String(v.vehicleId ?? '').startsWith('EST_') && !isPredictedPosition(v.positionSource) && v.positionSource !== 'gps_extrapolated'),
);

export type Look = 'live' | 'estimated' | 'ghost';
export const lookOf = (v: Vehicle): Look => (isTimetableOnly(v) ? 'ghost' : v.isEstimated ? 'estimated' : 'live');

const modeOf = (v: Vehicle): string =>
  (v.mode as string | undefined) || (v.positionSource === 'gtfsrt' ? 'rail' : v.positionSource === 'metro_predictions' ? 'metro' : 'bus');

export function vehicleLabel(v: Vehicle, look: Look, lineCode: string): string {
  const predicted = isPredictedPosition(v.positionSource) || v.positionSource === 'gps_extrapolated';
  const status = look === 'ghost' && !predicted
    ? t('map.vehicle.statusTimetable')
    : v.isTerminalLayover
      ? t('map.vehicle.statusLayover')
      : v.isEstimated
        ? t('map.vehicle.statusEstimated')
        : t('map.vehicle.statusLive');
  const line = String(v.lineCode || v.lineId || lineCode || '').trim();
  const id = busNumber(v);
  if (line && id) return t('map.vehicle.ariaLabel', { line, id, status });
  return t('map.vehicle.ariaLabelNoId', { line: line || id || 'Bus', status });
}

export interface Paint {
  look: Look;
  layover: boolean;
  pinBg: string;
  pinInk: string;
  iconKey: string;
  icon: string;
  train: boolean;
}

export function paintOf(v: Vehicle, color: string): Paint {
  const look = lookOf(v);
  const layover = Boolean(v.isTerminalLayover);
  const base = look === 'ghost' ? '#0f172a' : look === 'estimated' ? '#f59e0b' : layover ? '#1d4ed8' : color || '#10b981';
  const pinBg = look === 'ghost'
    ? 'rgba(15, 23, 42, 0.88)'
    : look === 'estimated'
      ? 'linear-gradient(135deg, #f59e0b 0%, #d97706 100%)'
      : layover
        ? 'linear-gradient(135deg, #3b82f6 0%, #1d4ed8 100%)'
        : color || 'linear-gradient(135deg, #10b981 0%, #059669 100%)';
  const mode = modeOf(v);
  const iconKey = look === 'ghost' ? 'ghost' : layover ? 'layover' : mode;
  const icon = look === 'ghost'
    ? '<span aria-hidden="true">⚡</span>'
    : layover
      ? '<span aria-hidden="true">🅿️</span>'
      : vehicleIconFor(mode);
  return {
    look,
    layover,
    pinBg,
    pinInk: look === 'ghost' ? '#fbbf24' : contrastInk(base),
    iconKey,
    icon,
    train: v.positionSource === 'gtfsrt' || v.positionSource === 'metro_predictions',
  };
}

export const facesWest = (bearing: number): boolean => bearing > 180 && bearing < 360;
/** Only a drawing of a vehicle has a front: the P and the bolt would read backwards. */
const sideOf = (iconKey: string, west: boolean): string => `scaleX(${west && iconKey !== 'layover' && iconKey !== 'ghost' ? -1 : 1})`;

export function markerHtml(paint: Paint, selected: boolean, bearing: number): string {
  const ghost = paint.look === 'ghost';
  const wrap = `live-bus-marker-wrap ${selected ? 'selected' : ''} ${ghost ? 'ghost-bus' : ''}`;
  const ring = `<div class="bus-selection-ring" style="${selected ? '' : 'display:none;'}"></div>`;
  const pin = `<div class="live-bus-pin" style="background: ${esc(paint.pinBg)}; color: ${paint.pinInk};">`;
  if (paint.layover) {
    return `<div class="${wrap}" aria-hidden="true">${ring}${pin}<span class="bus-icon-inner" aria-hidden="true">${paint.icon}</span>${ghost ? '<span class="bus-status-dot ghost"></span>' : ''}</div></div>`;
  }
  return `<div class="${wrap} ${paint.train ? 'is-train' : ''}" aria-hidden="true">${ring}<div class="bus-heading-cone" style="transform: rotate(${Math.round(bearing)}deg);"><div class="bus-heading-arrow"></div></div>${pin}<span class="bus-icon-inner" aria-hidden="true" style="transform: ${sideOf(paint.iconKey, facesWest(bearing))};">${paint.icon}</span><span class="bus-status-dot ${paint.look}"></span></div></div>`;
}

/** The elements of one marker that change; looked up once. */
export interface MarkerParts {
  wrap: HTMLElement | null;
  ring: HTMLElement | null;
  pin: HTMLElement | null;
  dot: HTMLElement | null;
  icon: HTMLElement | null;
  cone: HTMLElement | null;
  iconKey: string;
  angle: number;
  west: boolean;
}

export function markerParts(root: HTMLElement | undefined, paint: Paint, bearing: number): MarkerParts {
  const q = (selector: string) => root?.querySelector<HTMLElement>(selector) ?? null;
  return {
    wrap: q('.live-bus-marker-wrap'),
    ring: q('.bus-selection-ring'),
    pin: q('.live-bus-pin'),
    dot: q('.bus-status-dot'),
    icon: q('.bus-icon-inner'),
    cone: q('.bus-heading-cone'),
    iconKey: paint.iconKey,
    angle: Math.round(bearing),
    west: facesWest(bearing),
  };
}

export function selectMarker(parts: MarkerParts, selected: boolean): void {
  parts.wrap?.classList.toggle('selected', selected);
  if (parts.ring) parts.ring.style.display = selected ? 'block' : 'none';
}

export function repaintMarker(parts: MarkerParts, paint: Paint): void {
  parts.wrap?.classList.toggle('ghost-bus', paint.look === 'ghost');
  if (parts.pin) {
    parts.pin.style.background = paint.pinBg;
    parts.pin.style.color = paint.pinInk;
  }
  if (parts.dot) parts.dot.className = `bus-status-dot ${paint.look}`;
  if (parts.icon && parts.iconKey !== paint.iconKey) {
    parts.iconKey = paint.iconKey;
    parts.icon.innerHTML = paint.icon;
    parts.icon.style.transform = sideOf(paint.iconKey, parts.west);
  }
}

/** Heading cone and left/right icon; the icon keeps its side near north and south. */
export function rotateMarker(parts: MarkerParts, bearing: number): void {
  const angle = Math.round(bearing);
  if (angle !== parts.angle) {
    parts.angle = angle;
    if (parts.cone) parts.cone.style.transform = `rotate(${angle}deg)`;
  }
  const west = bearing >= 200 && bearing <= 340 ? true : bearing >= 20 && bearing <= 160 ? false : parts.west;
  if (west !== parts.west) {
    parts.west = west;
    if (parts.icon) parts.icon.style.transform = sideOf(parts.iconKey, west);
  }
}
