/** The steps of the step-by-step guide. Their words are built where they are shown. */
import type { Itinerary, PlanLeg, PlanWalk } from '../../shared/api/plan';
import { changeWalk } from '../../shared/changeWalk';

export type Coord = [number | undefined, number | undefined];

export type GuideStep =
  | { type: 'walk'; walk: PlanWalk; leg: PlanLeg; coord: Coord | undefined }
  | { type: 'board' | 'ride'; leg: PlanLeg; coord: Coord }
  /** Nobody gets off: `leg` is the ride the same bus goes on with. */
  | { type: 'stay'; leg: PlanLeg; coord: Coord }
  | { type: 'transfer'; walk: PlanWalk; leg: PlanLeg; next: PlanLeg; coord: Coord | undefined }
  | { type: 'dest'; walk: PlanWalk; coord: Coord | undefined };

export function guideSteps(itinerary: Itinerary): GuideStep[] {
  const steps: GuideStep[] = [];
  const { walkToFirstStop: first, walkFromLastStop: last, legs } = itinerary;
  if (first && first.distanceMeters > 15 && legs[0]) steps.push({ type: 'walk', walk: first, leg: legs[0], coord: first.to });
  legs.forEach((leg, i) => {
    const next = legs[i + 1];
    steps.push({ type: leg.staysOn ? 'stay' : 'board', leg, coord: [leg.fromStop.lat, leg.fromStop.lon] });
    if (next?.staysOn) return;
    steps.push({ type: 'ride', leg, coord: [leg.toStop.lat, leg.toStop.lon] });
    const transfer = changeWalk(itinerary, i);
    if (next && transfer && transfer.distanceMeters > 10) steps.push({ type: 'transfer', walk: transfer, leg, next, coord: transfer.to });
  });
  if (last && last.distanceMeters > 15) steps.push({ type: 'dest', walk: last, coord: last.to });
  return steps;
}
