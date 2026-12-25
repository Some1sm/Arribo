/** What the server knows of a line's service on a day, beside its times. */
import type { ClosedStop, Departure } from './line';

export interface DayNote {
  /** YYYY-MM-DD */
  date?: string;
  /**
   * deduced: a holiday the timetable lacks, shown as its other holidays. unsure: it has a normal
   * day. reduced: the operator announces fewer. ended: the timetable is over. gap: it lacks the
   * day, and these are another one's times. section: the operator says part of the line has no
   * trains. stopClosed: it says a stop of the ride is closed. season: the summer
   * timetable has no dates yet. early: the last buses leave before, and it is not known when. endsEarly: they do, and the boards
   * have it, not this timetable.
   */
  kind: 'deduced' | 'unsure' | 'reduced' | 'ended' | 'gap' | 'section' | 'stopClosed' | 'season' | 'early' | 'endsEarly';
  /** Of the operator's notice, when there is one. */
  title?: string | null;
  lang?: string | null;
  url?: string | null;
  /** Only the departures marked `mayNotRun`. */
  some?: boolean;
}

/** An operator's notice about a stop. affected: it says more than the server can read. */
export interface StopNotice {
  id?: string;
  kind: 'closed' | 'moved' | 'affected';
  stopName?: string;
  title?: string | null;
  text?: string | null;
  lang?: string | null;
  url?: string | null;
}

export interface ServiceToday {
  stopNotices?: StopNotice[];
  holiday?: DayNote;
  /** The line does not run today: the first day it does, or the last of its timetable, YYYY-MM-DD. */
  noServiceToday?: { next?: string | null; ended?: string };
  /** The timetable has ended. */
  calendarExpired?: boolean;
  /** It has no data for today: another day is shown. */
  timetableGap?: boolean;
  /** It has no data for today, and nothing is shown. */
  timetableMissing?: boolean;
  /** Of an empty board: the next ones of the timetable, whichever day they are. */
  laterDepartures?: Departure[];
  /** Another day's timetable stands in for theirs. */
  laterGap?: boolean;
  /** The stop is closed, and is not one of the line's any more. */
  stopClosed?: ClosedStop;
  /** Empty because the only source of the line's times does not answer. */
  sourceDown?: boolean;
}
