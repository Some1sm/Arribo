import { describe, expect, it } from 'vitest';
import { assignToDirections, closestStop, placeVehicles, stopPoints } from '../src/pages/home/line/stops/placement';
import { stepState, vehiclesOfDirection } from '../src/pages/home/line/track/timeline';
import type { LineStop, Vehicle } from '../src/shared/api/line';

const metres = (m: number) => m / 111320;
const stop = (n: number): LineStop => ({ id: `S${n}`, name: `P${n}`, seq: n, lat: n * metres(500), lon: 0 });
const stops = [stop(0), stop(1), stop(2)];
const at = (m: number, extra: Partial<Vehicle> = {}): Vehicle => ({ lat: metres(m), lon: 0, ...extra });

describe('vehicle placement', () => {
  it('puts a vehicle at a stop up to 70 m away, else on the stretch after the nearest one', () => {
    const [docked, after, before, beyond] = [at(69), at(72), at(430 - 0.1), at(1300)];
    const placed = placeVehicles(3, [docked, after, before, beyond, at(0, { lat: NaN })], stopPoints(stops));
    expect([...placed.docked]).toEqual([[0, [docked]]]);
    // Before stop 1 but nearest to it: the stretch that starts there; past the end: the last one.
    expect([...placed.transit]).toEqual([[0, [after]], [1, [before, beyond]]]);
    expect(placeVehicles(0, [docked], []).docked.size).toBe(0);
  });

  it('keeps zero coordinates and skips stops without any', () => {
    const points = stopPoints([stop(0), { name: 'x' } as LineStop, { name: 'y', coords: { lat: 1, lon: 1 } } as unknown as LineStop]);
    expect(points.map((p) => p.index)).toEqual([0, 2]);
    expect(closestStop(0, 0, points)).toEqual({ index: 0, distSq: 0 });
  });

  it('chooses the direction by id, then destination, then distance, then the first', () => {
    const dirs = [
      { dirId: '0', name: 'Cap a Centre', stops: [stop(0)] },
      { dirId: '1', name: 'Cap a Hospital', stops: [stop(4)] },
    ];
    const byId = at(0, { direction: '1' });
    const byName = at(0, { destination: 'Hospital' });
    const byPlace = at(1990);
    const nowhere = at(0, { lat: NaN, direction: '' });
    const { byDir, matches } = assignToDirections(dirs, [byId, byName, byPlace, nowhere]);
    expect(byDir).toEqual([[nowhere], [byId, byName, byPlace]]);
    expect(matches.get(byPlace)?.index).toBe(0);
    expect(assignToDirections([], [byId]).byDir).toEqual([]);
  });
});

describe('timeline steps', () => {
  it('prefers a vehicle at the stop, then passed, then the target', () => {
    const vehicles = [at(0, { fromSeq: 2, toSeq: 2 })];
    expect(stepState(stops[2]!, 2, 'S2', vehicles)).toMatchObject({ node: 'has-bus', icon: '🚌' });
    expect(stepState(stops[1]!, 1, 'S1', vehicles)).toMatchObject({ node: 'passed', passed: true });
    expect(stepState(stops[1]!, 1, 'S1', [])).toMatchObject({ node: 'target', icon: '⭐' });
    expect(stepState({ ...stop(1), seq: 0 }, 4, null, [])).toEqual({ passed: false, node: '', icon: '5' });
  });

  it('gives each direction its vehicles', () => {
    const list = [at(0, { direction: '1' }), at(0, { destination: 'Cap a Nord per la riera' }), at(0, { direction: '0' })];
    expect(vehiclesOfDirection(list, { dirId: '1', name: 'Cap a Nord' })).toEqual([list[0], list[1]]);
    expect(vehiclesOfDirection(list, { dirId: '9', name: '' })).toEqual([]);
  });
});
