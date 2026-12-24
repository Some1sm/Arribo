/**
 * The marker mathematics and drawings. Ported from the old suites bus_animation_idle_sleep,
 * map_marker_indexes_and_snap_hints (5), bus_icon (1, 2), map_location_heatmap_i18n (stop snap),
 * map_selection_itinerary (marker key and selection match).
 */
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeAll, describe, expect, it } from 'vitest';
import { BUS_ICON } from '../src/map/lineIcons';
import { snapStopToPath } from '../src/map/lineStops';
import { markerKey, matchesVehicle } from '../src/map/lineVehicles';
import {
  distanceM, facesWest, glideStep, markerHtml, markerParts, paintOf, repaintMarker, rotateMarker, snapToPath, vehicleLabel, type Glide,
} from '../src/map/vehicleMarkers';
import type { LatLon, Vehicle } from '../src/shared/api/line';
import { language } from './mapDom';

type Route = { coords: Array<{ Latitude: number; Longitude: number }> };
const ROUTES = JSON.parse(readFileSync(resolve(import.meta.dirname, '../../data/cities/mataro/mataro_routes_full.json'), 'utf8')) as Record<string, Record<string, Route>>;
const toPath = (route: Route): LatLon[] => route.coords.map((p) => [Number(p.Latitude), Number(p.Longitude)]);

const glide = (extra: Partial<Glide> = {}): Glide => ({
  lat: 41.54, lon: 2.44, targetLat: 41.541, targetLon: 2.441, targetBearing: 90, currentBearing: 0,
  path: null, segment: -1, ownBearing: true, layover: false, ...extra,
});
const bus = (extra: Partial<Vehicle> = {}): Vehicle => ({ vehicleId: '2675', lat: 41.5, lon: 2.4, ...extra });

beforeAll(() => language('ca'));

describe('glide', () => {
  const run = (g: Glide, limit = 600) => {
    let frames = 1;
    while (glideStep(g, 1 / 60) && frames < limit) frames++;
    return frames;
  };

  it('converges in one to two seconds, ends exactly on the target and then stays asleep', () => {
    const g = glide();
    const frames = run(g);
    expect(frames).toBeGreaterThan(20);
    expect(frames).toBeLessThan(180);
    expect([g.lat, g.lon, g.currentBearing]).toEqual([41.541, 2.441, 90]);
    expect(glideStep(g, 1 / 60)).toBe(false);
  });

  it('has nothing to do for a standing bus, and puts a layover bus on its terminus at once', () => {
    const still = glide({ lat: 41.542, lon: 2.442, targetLat: 41.542, targetLon: 2.442, targetBearing: 45, currentBearing: 45 });
    expect(glideStep(still, 1 / 60)).toBe(false);
    expect([still.lat, still.lon]).toEqual([41.542, 2.442]);
    const layover = glide({ layover: true });
    expect(glideStep(layover, 1 / 60)).toBe(false);
    expect([layover.lat, layover.lon]).toEqual([41.541, 2.441]);
  });

  it('jumps instead of driving across town, and at once with reduced motion', () => {
    const far = glide({ targetLat: 41.6, targetBearing: 0 });
    expect(glideStep(far, 1 / 60)).toBe(false);
    expect(far.lat).toBe(41.6);
    const reduced = glide();
    expect(glideStep(reduced, 1 / 60, true)).toBe(false);
    expect([reduced.lat, reduced.lon, reduced.currentBearing]).toEqual([41.541, 2.441, 90]);
  });

  it('does not stay awake when snapping to the path never gets closer', () => {
    const g = glide({ targetLat: 41.54005, targetLon: 2.44005, lat: 41.54, lon: 2.44005, currentBearing: 90, path: [[41.54, 2.44], [41.54, 2.45], [41.54, 2.46]] });
    expect(run(g, 50)).toBeLessThan(5);
    expect([g.lat, g.lon]).toEqual([41.54005, 2.44005]);
  });
});

describe('snapping to the road', () => {
  it('follows a bus that outran its hint window, on every town route', () => {
    let updates = 0;
    let worst = 0;
    for (const directions of Object.values(ROUTES)) {
      for (const route of Object.values(directions)) {
        const path = toPath(route);
        if (path.length <= 60) continue;
        let hint = -1;
        let travelled = 0;
        for (let i = 1; i < path.length; i++) {
          travelled += distanceM(...path[i - 1]!, ...path[i]!);
          if (travelled < 180) continue; // about one 20 s poll at 32 km/h
          travelled = 0;
          const snap = snapToPath(path[i]![0], path[i]![1], path, hint);
          worst = Math.max(worst, distanceM(...path[i]!, snap.lat, snap.lon));
          hint = snap.index;
          updates++;
        }
      }
    }
    expect(updates).toBeGreaterThan(300);
    expect(worst).toBeLessThanOrEqual(15);
  });

  it('puts a stop on the nearest vertex within 120 m, and nowhere otherwise', () => {
    const path: LatLon[] = Array.from({ length: 12 }, (_, i) => [41.5 + i * 0.0005, 2.4]);
    expect(snapStopToPath(41.5, 2.4, [[41.5, 2.4]])).toBeNull();
    expect(snapStopToPath(41.5, 2.4, path.slice(0, 9))).toBeNull();
    expect(snapStopToPath(41.5021, 2.4001, path)).toEqual([41.502, 2.4]);
    expect(snapStopToPath(41.5021, 2.4001, path, 5)).toBeNull();
    expect(snapStopToPath(41.55, 2.45, path)).toBeNull();
    expect(snapStopToPath(41.5, 2.4, path.map(() => [NaN, NaN] as LatLon))).toBeNull();
  });
});

describe('drawings', () => {
  const host = (html: string) => {
    const el = document.createElement('div');
    el.innerHTML = html;
    return el;
  };

  it('keeps every stroke of the side-view bus off its wheels', () => {
    expect(BUS_ICON).toContain('M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4');
    expect(BUS_ICON).not.toContain('M19 17h2l.64-2.54');
    const wheels = [...BUS_ICON.matchAll(/<circle cx="([\d.]+)" cy="([\d.]+)" r="([\d.]+)"/g)].map((m) => m.slice(1).map(Number) as [number, number, number]);
    expect(wheels).toEqual([[7, 17.5, 2.3], [17, 17.5, 2.3]]);
    for (const m of BUS_ICON.matchAll(/M([\d.]+) ([\d.]+)v([\d.]+)/g)) {
      const [x, y, h] = m.slice(1).map(Number) as [number, number, number];
      for (const [cx, cy, r] of wheels) expect(Math.abs(x - cx) < r && y + h > cy - r, `stroke at x=${x}`).toBe(false);
    }
  });

  it('mirrors the icon for a westbound bus and keeps its side near north and south', () => {
    expect([90, 270, 181, 180].map(facesWest)).toEqual([false, true, true, false]);
    const paint = paintOf(bus(), '#009485');
    const root = host(markerHtml(paint, false, 270));
    const parts = markerParts(root, paint, 270);
    expect(parts.icon!.style.transform).toBe('scaleX(-1)');
    rotateMarker(parts, 350);
    expect(parts.cone!.style.transform).toBe('rotate(350deg)');
    expect(parts.icon!.style.transform).toBe('scaleX(-1)');
    rotateMarker(parts, 90);
    expect(parts.icon!.style.transform).toBe('scaleX(1)');
    rotateMarker(parts, 190);
    expect(parts.icon!.style.transform).toBe('scaleX(1)');
  });

  it('never mirrors the P of a waiting bus nor the bolt of a timetable one', () => {
    for (const over of [{ isTerminalLayover: true }, { isGhostVehicle: true }]) {
      const paint = paintOf(bus(over), '#009485');
      expect(markerHtml(paint, false, 270)).not.toContain('scaleX(-1)');
      // A bus on its way west that becomes one, turns, and drives on.
      const driving = paintOf(bus(), '#009485');
      const root = host(markerHtml(driving, false, 270));
      const parts = markerParts(root, driving, 270);
      repaintMarker(parts, paint);
      expect(parts.icon!.style.transform).toBe('scaleX(1)');
      rotateMarker(parts, 90);
      rotateMarker(parts, 270);
      expect(parts.icon!.style.transform).toBe('scaleX(1)');
      repaintMarker(parts, driving);
      expect(parts.icon!.style.transform).toBe('scaleX(-1)');
    }
  });

  it('hides the whole drawing and its emojis from screen readers', () => {
    for (const vehicle of [bus(), bus({ isGhostVehicle: true }), bus({ isTerminalLayover: true })]) {
      const root = host(markerHtml(paintOf(vehicle, '#009485'), false, 0));
      expect(root.querySelector('.live-bus-marker-wrap')!.getAttribute('aria-hidden')).toBe('true');
      expect(root.querySelector('.bus-icon-inner')!.getAttribute('aria-hidden')).toBe('true');
    }
    expect(paintOf(bus({ isGhostVehicle: true }), '').icon).toBe('<span aria-hidden="true">⚡</span>');
    expect(paintOf(bus({ isTerminalLayover: true }), '').icon).toBe('<span aria-hidden="true">🅿️</span>');
  });

  it('names a vehicle by line, number and what is known of its position', () => {
    expect(vehicleLabel(bus(), 'live', 'L1')).toBe('Vehicle línia L1, #2675, en directe');
    expect(vehicleLabel(bus({ isEstimated: true }), 'estimated', 'L1')).toContain('#2675');
    expect(vehicleLabel(bus({ vehicleId: 'EST_1' }), 'ghost', 'L1')).not.toBe(vehicleLabel(bus({ vehicleId: 'EST_1' }), 'live', 'L1'));
  });
});

describe('identity of a vehicle', () => {
  it('is the same from the refresh and the stream, with fallbacks for timetable entries', () => {
    expect(markerKey(bus({ tripId: 'mataro_2675' }))).toBe('2675');
    expect(markerKey(bus({ vehicleId: ' 2675 ' }))).toBe('2675');
    expect(markerKey(bus({ vehicleId: 'EST_1', tripId: 'sched_L1_0900' }))).toBe('sched_L1_0900');
    expect(markerKey(bus({ vehicleId: 'EST_2' }))).toBe('EST_2');
    expect(markerKey(bus({ vehicleId: '', lat: 41.55, lon: 2.45 }))).toBe('41.55_2.45');
  });

  it('is matched by trip, vehicle or plain id', () => {
    const one = bus({ tripId: 'mataro_2675', id: 'v_2675' });
    for (const id of ['mataro_2675', '2675', 'v_2675']) expect(matchesVehicle(one, id)).toBe(true);
    expect(matchesVehicle(one, '9999')).toBe(false);
    expect(matchesVehicle(one, '')).toBe(false);
  });
});
