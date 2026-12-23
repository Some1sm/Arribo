/** What the server knows of a line's service on a day, beside its times. */

export interface DayNote {
  /** YYYY-MM-DD */
  date?: string;
  /**
   * deduced: a holiday the timetable lacks, shown as its other holidays. unsure: it has a normal
   * day. reduced: the operator announces fewer. ended: the timetable is over. gap: it lacks the
   * day, and these are another one's times.
   */
  kind: 'deduced' | 'unsure' | 'reduced' | 'ended' | 'gap';
  /** Of the operator's notice, when reduced. */
  title?: string | null;
  url?: string | null;
}

export interface ServiceToday {
  holiday?: DayNote;
  /** The line does not run today: the first day it does, or the last of its timetable, YYYY-MM-DD. */
  noServiceToday?: { next?: string | null; ended?: string };
  /** The timetable has ended. */
  calendarExpired?: boolean;
  /** It has no data for today: another day is shown. */
  timetableGap?: boolean;
  /** It has no data for today, and nothing is shown. */
  timetableMissing?: boolean;
}
