/**
 * The vehicles of the line map: one marker per physical vehicle, gliding along the road between
 * reports, kept for a moment when a report leaves it out.
 */
import L from 'leaflet';
import type { LatLon, Vehicle } from '../shared/api/line';
import { newestGpsFix } from '../shared/vehicles';
import { nameMarker, pressable } from './lineStops';
import { vehiclePopupHtml, type VehiclePopupContext } from './popup';
import {
  distanceM, glideStep, lookOf, markerHtml, markerParts, newSnap, paintOf, repaintMarker, rotateMarker,
  selectMarker, snapToPath, vehicleLabel, type Glide, type MarkerParts,
} from './vehicleMarkers';

/** A report that leaves a vehicle out keeps it this long, as an estimate. */
const HOLD_MS = 90_000;

/** What the vehicles are placed against. */
export interface VehicleRoute {
  lineCode: string;
  color: string;
  secondaryColor: string;
  path: readonly LatLon[];
  secondaryPath: readonly LatLon[] | null;
}

interface Entry {
  marker: L.Marker;
  at: L.LatLng;
  bus: Vehicle;
  context: VehiclePopupContext & { busColor: string };
  glide: Glide;
  parts: MarkerParts;
  label: string;
  seen: number;
}

export interface VehicleLayer {
  set: (vehicles: readonly Vehicle[], route: VehicleRoute) => void;
  select: (id: string | null) => L.LatLng | null;
  /** One animation frame; false when nothing is left to move. */
  step: (dt: number, instant: boolean) => boolean;
  relabel: () => void;
  clear: () => void;
}

/** Stable across the REST refresh and the stream: the real vehicle id, else the trip. */
export function markerKey(v: Vehicle): string {
  const id = String(v.vehicleId || '').trim();
  if (id && !id.startsWith('EST_')) return id;
  return String(v.tripId || '').trim() || id || `${v.lat}_${v.lon}`;
}

/** The ids that name a physical vehicle (a timetable id names none). */
function physicalIds(v: Vehicle): string[] {
  const id = String(v.vehicleId || '').trim();
  const ref = String(v.vehicleRef || '').trim();
  return [id, ref.startsWith('EST_') ? '' : ref].filter(Boolean);
}

export function matchesVehicle(v: Vehicle, id: string): boolean {
  return [v.tripId, v.vehicleId, v.id].some((x) => x !== undefined && x !== null && String(x).trim() === id);
}

const coord = (a: unknown, b: unknown): number | null => {
  const raw = a ?? b;
  if (raw === undefined || raw === null || raw === '') return null;
  const n = Number(raw);
  return Number.isFinite(n) ? n : null;
};

function angleFrom(a: number, b: number): number {
  const diff = Math.abs((a - b) % 360);
  return diff > 180 ? 360 - diff : diff;
}

/** A vehicle that does not say its direction belongs to the path it is on and heading along. */
function onSecondary(v: Vehicle, lat: number, lon: number, route: VehicleRoute): boolean {
  const other = route.secondaryPath;
  if (!other || other.length < 2) return false;
  if (String(v.direction) === '1') return true;
  if ((v.direction !== undefined && v.direction !== null && v.direction !== '') || route.path.length < 2) return false;
  const bearing = Number.isFinite(v.bearing) ? (v.bearing as number) : null;
  const cost = (path: readonly LatLon[]) => {
    const snap = snapToPath(lat, lon, path);
    const off = bearing === null ? 0 : angleFrom(bearing, snap.bearing);
    return snap.distanceMeters + (off > 100 ? 150 : off > 60 ? 40 : 0);
  };
  return cost(other) < cost(route.path);
}

export function createVehicleLayer(map: L.Map, onPress: (vehicle: Vehicle, html: string) => void, onNews: (html: string | null) => void = () => {}): VehicleLayer {
  const group = L.layerGroup().addTo(map);
  const entries = new Map<string, Entry>();
  let selected: string | null = null;
  let lineCode = '';
  /** The vehicle pressed last, while it is reported. */
  let pressed: Vehicle | null = null;

  const isSelected = (v: Vehicle) => Boolean(selected) && matchesVehicle(v, selected!);
  const zIndex = (v: Vehicle) => (isSelected(v) ? 5000 : lookOf(v) === 'ghost' ? 1500 : 2000);
  const htmlOf = (entry: Entry) => vehiclePopupHtml(entry.bus, entry.context);

  function remove(key: string): void {
    const entry = entries.get(key);
    if (!entry) return;
    group.removeLayer(entry.marker);
    entries.delete(key);
  }

  /** What a report no longer lists goes, or stays for a moment marked as an estimate. */
  function reconcile(listed: readonly Vehicle[], keys: ReadonlySet<string>, now: number): void {
    const present = new Set(listed.flatMap(physicalIds));
    const coveredDirections = new Set(listed.filter((v) => !v.isEstimated).map((v) => String(v.direction)));
    for (const [key, entry] of entries) {
      if (keys.has(key)) continue;
      const bus = entry.bus;
      const at = entry.at;
      const replaced = physicalIds(bus).some((id) => present.has(id));
      const near = () => listed.some((v) => {
        const lat = coord(v.lat, v.latitude);
        const lon = coord(v.lon, v.longitude);
        return lat !== null && lon !== null && distanceM(at.lat, at.lng, lat, lon) < 800;
      });
      const covered = lookOf(bus) === 'ghost' && bus.direction !== undefined && coveredDirections.has(String(bus.direction));
      if (now - entry.seen > HOLD_MS || replaced || covered || near()) {
        remove(key);
        continue;
      }
      entry.bus = { ...bus, isEstimated: true };
      entry.context.isEst = true;
      repaintMarker(entry.parts, paintOf(entry.bus, entry.context.busColor));
      entry.label = vehicleLabel(entry.bus, lookOf(entry.bus), lineCode);
      nameMarker(entry.marker, entry.label);
    }
  }

  /** A measured vehicle takes the place of the timetable entries and duplicates that stood for it. */
  function replaceOthers(key: string, bus: Vehicle, lat: number, lon: number, keys: ReadonlySet<string>): void {
    const ids = physicalIds(bus);
    const real = ids.find((id) => !id.startsWith('EST_'));
    if (!real) return;
    const own = String(bus.vehicleId || '').trim();
    for (const [otherKey, other] of entries) {
      if (otherKey === key) continue;
      if (physicalIds(other.bus).includes(real) || (own && own !== real && String(other.bus.vehicleId || '').trim() === own)) {
        remove(otherKey);
        continue;
      }
      // Ghosts still in this report would only be rebuilt, losing focus and glide.
      if (bus.isEstimated || keys.has(otherKey) || lookOf(other.bus) !== 'ghost') continue;
      if (String(other.bus.direction) === String(bus.direction) || distanceM(lat, lon, Number(other.bus.lat), Number(other.bus.lon)) < 1200) {
        remove(otherKey);
      }
    }
  }

  function update(incoming: Vehicle, route: VehicleRoute, keys: ReadonlySet<string>, now: number): void {
    const key = markerKey(incoming);
    const existing = entries.get(key);
    const newest = newestGpsFix(incoming, existing?.bus);
    const lat = coord(newest.lat, newest.latitude);
    const lon = coord(newest.lon, newest.longitude);
    if (lat === null || lon === null) return;
    const bus: Vehicle = { ...newest, lat, lon };

    const secondary = onSecondary(bus, lat, lon, route);
    const path = secondary ? route.secondaryPath! : route.path;
    const color = secondary ? route.secondaryColor : route.color;
    const look = lookOf(bus);
    let follow = !bus.offRoute && bus.positionSource !== 'gtfsrt' && path.length > 1;
    const snap = newSnap();
    if (follow) {
      snapToPath(lat, lon, path, existing && existing.glide.path === path ? existing.glide.segment : -1, snap);
      // Only the town's buses carry the server's offRoute verdict; any other fix this far out is drawn as it is.
      if (bus.offRoute === undefined && look === 'live' && snap.distanceMeters > 75) follow = false;
    }
    const own = Number.isFinite(bus.bearing) ? (bus.bearing as number) : null;
    const bearing = Math.round(own ?? (follow ? snap.bearing : 0));
    const atLat = follow ? snap.lat : lat;
    const atLon = follow ? snap.lon : lon;
    const context: Entry['context'] = { isGhost: look === 'ghost', isEst: Boolean(bus.isEstimated), isSecDir: secondary, busColor: color, lineCode, snapped: { lat: atLat, lon: atLon }, bearingAngle: bearing };

    replaceOthers(key, bus, atLat, atLon, keys);

    const paint = paintOf(bus, color);
    const label = vehicleLabel(bus, look, lineCode);
    const target = {
      targetLat: atLat,
      targetLon: atLon,
      targetBearing: bearing,
      ownBearing: own !== null,
      path: follow ? path : null,
      segment: follow ? snap.index : -1,
      layover: paint.layover,
    };
    const entry = entries.get(key);
    if (entry) {
      entry.bus = bus;
      entry.context = context;
      entry.seen = now;
      Object.assign(entry.glide, target);
      if (entry.label !== label) {
        entry.label = label;
        nameMarker(entry.marker, label);
      }
      repaintMarker(entry.parts, paint);
      selectMarker(entry.parts, isSelected(bus));
      entry.marker.setZIndexOffset(zIndex(bus));
      return;
    }
    const icon = L.divIcon({ html: markerHtml(paint, isSelected(bus), bearing), className: 'c10-live-bus-icon', iconSize: [44, 44], iconAnchor: [22, 22] });
    const at = L.latLng(atLat, atLon);
    const marker = L.marker(at, { icon, title: label, zIndexOffset: zIndex(bus) }).addTo(group);
    nameMarker(marker, label);
    const made: Entry = {
      marker, at, bus, context, label, seen: now,
      glide: { lat: atLat, lon: atLon, currentBearing: bearing, ...target },
      parts: markerParts(marker.getElement(), paint, bearing),
    };
    pressable(marker, () => {
      pressed = made.bus;
      onPress(made.bus, htmlOf(made));
    });
    entries.set(key, made);
  }

  /** The open card follows its vehicle, also when a timetable entry turns into the measured bus. */
  function tellNews(): void {
    if (!pressed) return;
    const ids = physicalIds(pressed);
    const entry = entries.get(markerKey(pressed)) ?? [...entries.values()].find((e) => physicalIds(e.bus).some((id) => ids.includes(id)));
    pressed = entry?.bus ?? null;
    onNews(entry ? htmlOf(entry) : null);
  }

  function clear(): void {
    group.clearLayers();
    entries.clear();
  }

  return {
    set(vehicles, route) {
      if (route.lineCode !== lineCode) clear();
      lineCode = route.lineCode;
      if (!vehicles.length) {
        clear();
        tellNews();
        return;
      }
      const now = Date.now();
      const keys = new Set(vehicles.map(markerKey));
      reconcile(vehicles, keys, now);
      for (const vehicle of vehicles) update(vehicle, route, keys, now);
      tellNews();
    },
    select(id) {
      selected = id ? String(id).trim() : null;
      let found: L.LatLng | null = null;
      for (const entry of entries.values()) {
        const on = isSelected(entry.bus);
        selectMarker(entry.parts, on);
        entry.marker.setZIndexOffset(on ? 5000 : 2000);
        if (on) found = entry.at;
      }
      return found;
    },
    step(dt, instant) {
      let moving = false;
      for (const entry of entries.values()) {
        const glide = entry.glide;
        if (glideStep(glide, dt, instant)) moving = true;
        if (glide.lat !== entry.at.lat || glide.lon !== entry.at.lng) {
          entry.at.lat = glide.lat;
          entry.at.lng = glide.lon;
          entry.marker.setLatLng(entry.at);
        }
        rotateMarker(entry.parts, glide.currentBearing);
      }
      return moving;
    },
    relabel() {
      for (const entry of entries.values()) {
        entry.label = vehicleLabel(entry.bus, lookOf(entry.bus), lineCode);
        nameMarker(entry.marker, entry.label);
      }
    },
    clear,
  };
}
