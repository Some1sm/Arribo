/**
 * How the chosen trip is going, from GET /api/plan/live. A search leaves out what has left
 * already, so a trip somebody is on is followed ride by ride instead of being searched again.
 */
import type { Itinerary, PlanConnection, PlanLeg, PlanLive, PlanStop } from '../../shared/api/plan';
import { fmtClock } from './format';

const LEG_LIMIT = 5; // planLiveMaxLegs in app/planlive.go
/** Whose rides carry no operator (app/planner.go). */
const CITY = 'mataro';

const ms = (at: string | number | null | undefined) => (at ? new Date(at).getTime() : NaN);
const iso = (at: number) => new Date(at).toISOString();
/** The timetable's time of a ride that may be shown with its delay. */
const planned = (leg: PlanLeg, at: string) => iso(ms(at) - (leg.delaySeconds ?? (leg.delayMinutes ?? 0) * 60) * 1000);

/** The question for a trip; null when its rides do not say their times. */
export function liveUrl(it: Itinerary): string | null {
  const { legs } = it;
  if (!legs?.length || legs.length > LEG_LIMIT || legs.some((leg) => !leg.boardAt || !leg.alightAt)) return null;
  const rides = legs.map((leg, i) => ({
    agencyId: leg.agencyId || CITY,
    tripId: leg.tripId ?? '',
    lineCode: leg.lineCode,
    direction: String(leg.direction ?? ''),
    fromStop: leg.fromStop.id ?? '',
    toStop: leg.toStop.id ?? '',
    boardAt: planned(leg, leg.boardAt!),
    alightAt: planned(leg, leg.alightAt!),
    walkSeconds: it.connections?.[i]?.walk?.durationSeconds ?? 0,
    needSeconds: it.connections?.[i]?.needSeconds ?? 0,
    ...(leg.staysOn ? { staysOn: true } : {}),
  }));
  return `/api/plan/live?trip=${encodeURIComponent(JSON.stringify(rides))}`;
}

/** The search wants one at the stop a minute before; another for the time between two answers. */
const LEAVE_MS = 2 * 60 * 1000;
const SOON_MS = 60 * 60 * 1000;

/**
 * When a trip is followed: from an hour before one has to go out for it (live data says nothing
 * sooner), and as of `leave` ride by ride, because a search leaves it out from then on.
 */
export function tripTimes(it: Itinerary | undefined): { from: number; leave: number; to: number } | null {
  if (!it || liveUrl(it) === null) return null;
  const leave = ms(it.legs[0]!.boardAt) - (it.walkToFirstStop?.durationSeconds ?? (it.walkToFirstStop?.walkingMinutes ?? 0) * 60) * 1000 - LEAVE_MS;
  return { from: leave - SOON_MS, leave, to: ms(it.legs.at(-1)!.alightAt) };
}

/** Whether one is on the way, the walk to the first stop included. */
export function underway(it: Itinerary | undefined, now: number): boolean {
  const times = tripTimes(it);
  return !!times && times.leave <= now && now < times.to;
}

/** The trip with the times of now. What is over stays as it was: no operator talks of it any more. */
export function withLive(it: Itinerary, live: PlanLive, now: number): Itinerary {
  const over = it.legs.map((leg) => ms(leg.alightAt) < now);
  const legs = it.legs.map((leg, i) => {
    const said = live.legs[i];
    if (!said || over[i]) return leg;
    return {
      ...leg,
      boardAt: said.boardAt,
      alightAt: said.alightAt,
      departureTime: fmtClock(said.boardAt),
      isRealTime: said.isRealTime,
      delayMinutes: said.delayMinutes,
      delaySeconds: (ms(said.boardAt) - ms(planned(leg, leg.boardAt!))) / 1000,
      canceled: said.canceled,
    };
  });
  const connections = it.connections?.map((change, i): PlanConnection => {
    const said = live.connections[i];
    if (!said || over[i + 1]) return change;
    const { walk, next, ...rest } = change;
    delete rest.lateMinutes;
    return { ...rest, ...said, walk, ...(next === undefined ? {} : { next }) };
  });
  const shift = ms(legs.at(-1)!.alightAt) - ms(it.legs.at(-1)!.alightAt);
  return { ...it, legs, ...(connections ? { connections } : {}), ...(it.arrivalAt ? { arrivalAt: iso(ms(it.arrivalAt) + shift) } : {}) };
}

/** What went wrong with a trip, and where and when one can go on from: null for its start. */
export interface Trouble {
  kind: 'canceled' | 'missed';
  leg: PlanLeg;
  from: { stop: PlanStop; at: number } | null;
}

export function troubleOf(it: Itinerary): Trouble | null {
  for (const [i, leg] of it.legs.entries()) {
    const before = it.legs[i - 1];
    const from = before ? { stop: before.toStop, at: ms(before.alightAt) } : null;
    if (leg.canceled) return { kind: 'canceled', leg, from };
    if (from && it.connections?.[i - 1]?.missed) return { kind: 'missed', leg, from };
  }
  return null;
}

export const isOver = (it: Itinerary | undefined, now: number) => !!it && now >= ms(it.legs.at(-1)?.alightAt);

/** Where the chosen trip is: what the page says of it above the others. */
export type TripState = { kind: 'left'; at: string } | Trouble;

export function tripState(it: Itinerary, now: number): TripState | null {
  const first = it.legs[0]!;
  return troubleOf(it) ?? (ms(first.boardAt) <= now ? { kind: 'left', at: first.boardAt! } : null);
}
