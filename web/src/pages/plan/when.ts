/** The moments around an answer: what leaves later than all of it, and what gets there sooner. */
import type { Itinerary } from '../../shared/api/plan';
import type { TimeMode } from './query';

/** The server gives this many sure trips at most, and the last two may not be the next in time. */
const FULL = 5;
const MINUTE = 60000;
const floor = (at: number) => Math.floor(at / MINUTE) * MINUTE;

/** When one has to be at the start of a trip. */
export const leavesAt = (it: Itinerary) => Date.parse(it.legs[0]?.boardAt ?? '') - (it.walkToFirstStop?.durationSeconds ?? 0) * 1000;
const arrivesAt = (it: Itinerary) => new Date(it.arrivalAt ?? NaN).getTime();

const timed = (sure: readonly Itinerary[]) => sure
  .map((it) => ({ leaves: leavesAt(it), arrives: arrivesAt(it) }))
  .filter((trip) => Number.isFinite(trip.leaves) && Number.isFinite(trip.arrives));
const head = <T>(list: T[]) => (list.length >= FULL ? list.slice(0, -2) : list);

/**
 * From when to look for the trips after these, null when they have no times. To arrive by an hour
 * they are the last ones to leave; else the first ones to arrive, and the last two may be later.
 */
export function laterThan(sure: readonly Itinerary[], mode: TimeMode, asked: number): number | null {
  const all = timed(sure);
  const next = mode === 'arrive' ? all : head(all.sort((a, b) => a.arrives - b.arrives));
  if (!next.length) return null;
  const from = floor(Math.max(...next.map((trip) => trip.leaves)));
  return mode === 'arrive' ? from : Math.max(from, floor(asked) + MINUTE);
}

/** By when to arrive to get the trips before these. */
export function soonerThan(sure: readonly Itinerary[], mode: TimeMode, asked: number): number | null {
  const all = timed(sure);
  const before = mode === 'arrive' ? head(all.sort((a, b) => b.leaves - a.leaves)) : all;
  if (!before.length) return null;
  const by = floor(Math.min(...before.map((trip) => trip.arrives)) - MINUTE);
  return mode === 'arrive' ? Math.min(by, floor(asked) - MINUTE) : by;
}

const ZONE = { timeZone: 'Europe/Madrid' } as const;

/** A moment as the form's date and hour have it. */
export function dateAndHour(at: number): { date: string; time: string } {
  const on = new Date(at);
  return { date: on.toLocaleDateString('en-CA', ZONE), time: on.toLocaleTimeString('en-GB', { ...ZONE, hour: '2-digit', minute: '2-digit' }) };
}

/** And back: the milliseconds of a date and hour of Catalonia. */
export function momentOf(date: string, time: string): number {
  const utc = Date.parse(`${date}T${time}:00Z`);
  if (Number.isNaN(utc)) return NaN;
  // The offset of that day, then of the moment itself: they differ on the night the clock changes.
  let at = utc;
  for (let i = 0; i < 2; i++) {
    const shown = dateAndHour(at);
    at += utc - Date.parse(`${shown.date}T${shown.time}:00Z`);
  }
  return at;
}
