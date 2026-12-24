/** The timetable of a starred stop, for when nothing answers. Its code loads then. */
import { pagePath } from '../../../shared/address';
import { catalanClock, clockText, nextFromTimetable } from '../../../shared/factsDay';
import { lang } from '../../../shared/i18n/runtime';
import { savedPage } from '../../../shared/savedPages';
import { stopPage } from '../../../shared/stopPages';
import type { FavoriteStop } from '../../../shared/stops/favorites';
import type { Arrival, FavDeparture } from './favArrivals';

/** What the page of the stop kept in this device says of today; null without one. */
export async function fromTimetable(stop: FavoriteStop): Promise<Arrival | null> {
  const page = stopPage(stop);
  const kept = page && await savedPage(pagePath('stop', page, lang()));
  if (!kept) return null;
  const now = catalanClock();
  const departures = nextFromTimetable(kept.article).map((d): FavDeparture => ({
    lineCode: d.code, lineColor: d.color, lineTextColor: d.ink, destination: d.toward, departureTime: clockText(d.at),
    minutesAway: Math.round((d.at - now) / 60) % 1440, isRealTime: false,
  }));
  return departures.length ? { status: 'ok', departures, savedAt: kept.savedAt } : null;
}
