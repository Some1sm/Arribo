/** Departures of another day: what a board shows when nothing leaves in the next two hours. */
import type { ServiceToday } from './api/service';
import { catalanDay } from './catalanTime';
import { locale, t } from './i18n/runtime';

/** Counted in minutes up to here; then the clock says more. */
export const COUNTED_MINS = 180;
const BOARD_MINS = 120;

/** "Demà 06:05", "dl. 28 06:05"; only the clock when it is today. */
export function dayClock(date: string | undefined, clock: string, now = Date.now()): string {
  if (!date || date === catalanDay(now)) return clock;
  // Noon, so that a day with 23 or 25 hours is still one day.
  const noon = Date.parse(`${date}T12:00:00Z`);
  if (Number.isNaN(noon)) return clock;
  if (noon - Date.parse(`${catalanDay(now)}T12:00:00Z`) === 86400000) return t('dep.tomorrow', { time: clock });
  const day = new Date(noon).toLocaleDateString(locale(), { weekday: 'short', day: 'numeric', timeZone: 'UTC' }).replace(',', '');
  return `${day} ${clock}`;
}

/** Marks a time that was worked out, not published. */
export const roughly = (d: { isApproximate?: boolean }, text: string): string => (d.isApproximate ? `≈ ${text}` : text);

/** A departure of another day, or hours away: its clock and day instead of the minutes. */
export function isFarOff(d: { date?: string; minutesAway?: unknown }): boolean {
  return Boolean(d.date) && !(typeof d.minutesAway === 'number' && d.minutesAway <= COUNTED_MINS);
}

/** What an empty board says: that nothing comes, or that only the timetable is known. */
export function noneSoon(now: ServiceToday | null | undefined): string {
  const next = now?.laterDepartures?.[0]?.minutesAway;
  return t(typeof next === 'number' && next <= BOARD_MINS ? 'later.noLive' : 'modal.none');
}
