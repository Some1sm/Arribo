/** Laying the measured speeds between stops on the drawn path of a line. */
import { describe, expect, it } from 'vitest';
import { measuredStretches, placeInOrder, speedColor, speedScale } from '../src/pages/home/line/map/speeds';
import type { SpeedDirection, SpeedSection } from '../src/shared/api/compare';
import type { LatLon } from '../src/shared/api/line';

const north = (n: number): LatLon[] => Array.from({ length: n }, (_, i) => [41.5 + i / 100, 2.4]);
const section = (from: LatLon, to: LatLon, realKmh: number | null, runs = 3): SpeedSection => ({ from: 'a', to: 'b', fromAt: from, toAt: to, runs, realKmh });
const direction = (directionId: number, sections: SpeedSection[]): SpeedDirection => ({ directionId, total: {}, missing: 0, sections });
const at = (lat: number): LatLon => [lat, 2.4003];

describe('the measured stretches', () => {
  it('are cut from the drawn path between the stops', () => {
    const [first, ...rest] = measuredStretches([north(5)], [direction(0, [section(at(41.505), at(41.525), 18), section(at(41.525), at(41.54), null, 0)])]);
    expect(rest).toEqual([]);
    expect(first).toMatchObject({ kmh: 18, runs: 3 });
    expect(first!.coords.map((p) => +p[0].toFixed(4))).toEqual([41.505, 41.51, 41.52, 41.525]);
    expect(first!.coords.every((p) => p[1] === 2.4), 'on the path, not at the stop').toBe(true);
  });

  it('take the direction that follows the path, whatever its number', () => {
    const forth = direction(2, [section(at(41.5), at(41.52), 12)]);
    const back = direction(1, [section(at(41.52), at(41.5), 25)]);
    expect(measuredStretches([north(5)], [back, forth]).map((s) => s.kmh)).toEqual([12]);
    expect(measuredStretches([[...north(5)].reverse()], [back, forth]).map((s) => s.kmh)).toEqual([25]);
    expect(measuredStretches([north(5), [...north(5)].reverse()], [back, forth]).map((s) => s.kmh)).toEqual([12, 25]);
  });

  it('are none away from the path, without a path or without places', () => {
    const far = direction(0, [section([41.5, 2.5], [41.52, 2.5], 12)]);
    const placeless: SpeedDirection = direction(0, [{ from: 'a', to: 'b', runs: 3, realKmh: 20 }]);
    expect(measuredStretches([north(5)], [far])).toEqual([]);
    expect(measuredStretches([north(5)], [placeless])).toEqual([]);
    expect(measuredStretches([[], null], [far])).toEqual([]);
  });

  it('use the order of the stops where the path passes twice', () => {
    // Up the street, over to the next one and down the first again.
    const loop: LatLon[] = [...north(4), [41.53, 2.42], ...[...north(4)].reverse()];
    const places = placeInOrder([at(41.51), at(41.53), at(41.51)], loop);
    expect(places[0]).toBeCloseTo(1, 5);
    expect(places[2]).toBeCloseTo(7, 5);
  });

  it('are an average from five trips on', () => {
    const line = direction(0, [section(at(41.5), at(41.51), 12, 1), section(at(41.51), at(41.52), 12, 4), section(at(41.52), at(41.53), 12, 5)]);
    expect(measuredStretches([north(5)], [line]).map((s) => [s.runs, s.few])).toEqual([[1, true], [4, true], [5, false]]);
  });

  it('have the scale of what runs there', () => {
    expect([8, 15, 25].map((v) => speedColor(v, speedScale('Bus')))).toEqual(['#ef4444', '#f59e0b', '#10b981']);
    expect([25, 45, 70].map((v) => speedColor(v, speedScale('Tren')))).toEqual(['#ef4444', '#f59e0b', '#10b981']);
  });
});
