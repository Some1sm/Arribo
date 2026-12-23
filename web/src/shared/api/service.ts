/** What the server knows of a line's service on a day, beside its times. */

export interface DayNote {
  /** YYYY-MM-DD */
  date?: string;
  /**
   * deduced: a holiday the timetable lacks, shown as its other holidays. unsure: it has a normal
   * day. reduced: the operator announces fewer.
   */
  kind: 'deduced' | 'unsure' | 'reduced';
  /** Of the operator's notice, when reduced. */
  title?: string | null;
  url?: string | null;
}

export interface ServiceToday {
  holiday?: DayNote;
  /** The line does not run today: the first day it does, YYYY-MM-DD. */
  noServiceToday?: { next?: string | null };
  /** The timetable has ended. */
  calendarExpired?: boolean;
  /** It has no data for today: another day is shown. */
  timetableGap?: boolean;
}
