/** /api/line/:id/schedule: the full timetable of a line at one stop. */
import type { ServiceToday } from './service';

export interface ScheduleStop {
  id: string;
  name: string;
}

export interface ScheduleDay {
  times?: string[];
  count?: number;
  first?: string | null;
  last?: string | null;
  avgHeadwayMin?: number | null;
}

export type DayType = 'weekday' | 'saturday' | 'sunday';

export interface ScheduleDirection {
  direction: string;
  name?: string;
  stops?: ScheduleStop[];
  selectedStop?: ScheduleStop | null;
  days?: Partial<Record<DayType, ScheduleDay>>;
  /** The operator does not publish the times of this stop: worked out from those around it. */
  approximate?: boolean;
}

/** A network change the operator's feed does not show yet. */
export interface CutoverWarning {
  effectiveDate?: string;
  feedLabel?: string;
  noticeKey?: string;
  notices?: Record<string, string>;
  referenceUrl?: string;
}

export interface LineSchedule extends Pick<ServiceToday, 'holiday' | 'noServiceToday'> {
  agency?: string;
  directions: ScheduleDirection[];
  todayDayType?: DayType;
  calendarExpired?: boolean;
  cutoverWarning?: CutoverWarning | null;
  /** Day types the operator's timetable has no data for, though the line runs. */
  missingDays?: DayType[];
}
