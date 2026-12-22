/** Which stops of the timeline a vehicle is at, has passed, or is the visitor's. Pure. */
import { stopId, type LineStop, type Vehicle } from '../../../../shared/api/line';

export interface StepState {
  passed: boolean;
  node: 'has-bus' | 'passed' | 'target' | '';
  icon: string;
}

/** A vehicle at the stop wins over passed, which wins over the target. */
export function stepState(stop: LineStop, index: number, target: string | null, vehicles: readonly Vehicle[]): StepState {
  const primary = vehicles[0];
  const hasBus = vehicles.some((v) => v.fromSeq === stop.seq || v.toSeq === stop.seq);
  const passed = Boolean(primary && (stop.seq ?? NaN) < (primary.fromSeq || 0));
  if (hasBus) return { passed, node: 'has-bus', icon: '🚌' };
  if (passed) return { passed, node: 'passed', icon: '✓' };
  if (stopId(stop) === String(target)) return { passed, node: 'target', icon: '⭐' };
  return { passed, node: '', icon: `${stop.seq || index + 1}` };
}

export function vehiclesOfDirection(vehicles: readonly Vehicle[], dir: { dirId: string; name: string }): Vehicle[] {
  const prefix = dir.name.toLowerCase().substring(0, 8);
  return vehicles.filter((v) =>
    String(v.direction) === dir.dirId || Boolean(v.destination && prefix && v.destination.toLowerCase().includes(prefix)));
}
