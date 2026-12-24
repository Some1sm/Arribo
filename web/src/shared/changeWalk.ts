import type { Itinerary, PlanWalk } from './api/plan';

/** The walk from a ride (0 for the first) to the next one. */
export function changeWalk(itinerary: Itinerary, ride: number): PlanWalk | null {
  return (itinerary.connections ? itinerary.connections[ride]?.walk : ride === 0 ? itinerary.transferWalk : null) ?? null;
}
