/**
 * The timetable of the open line, shared by its two places (the card under the map and the
 * tab of the stops card). Day type, direction and stop stay while the line is open.
 */
import { createSignal } from 'solid-js';
import { ApiError, isAbortError, LatestRequest } from '../../../../shared/api/client';
import { linePath, type Answer } from '../../../../shared/api/line';
import type { DayType, LineSchedule, ScheduleDay, ScheduleDirection } from '../../../../shared/api/schedule';
import { catalanClock, catalanDay } from '../../../../shared/catalanTime';
import { t } from '../../../../shared/i18n/runtime';
import { lineView, savedTargetStopIdNow } from '../../state/line';
import { routeNow } from '../../state/route';
import { matchDirection } from './direction';

export type ScheduleState = { status: 'idle' | 'loading' | 'unavailable' | 'failed' } | { status: 'ready'; data: LineSchedule };

const [state, setState] = createSignal<ScheduleState>({ status: 'idle' });
const [day, setDay] = createSignal<DayType | null>(null);
const [dir, setDir] = createSignal<string | null>(null);
export const scheduleState = state;
export const chosenDay = day;

const request = new LatestRequest();
let loaded: { line: string; stop: string; on: string; data: LineSchedule } | null = null;
let stopWanted = '';
let dayNow: DayType | null = null;
let dirNow: string | null = null;
/** The timetable direction of the page's last single direction: kept while both are on the map. */
let pageDirection: string | null = null;

const chooseDirection = (value: string | null) => { dirNow = value; setDir(value); };
export const chooseDay = (value: DayType | null): void => { dayNow = value; setDay(value); };

function reset(): void {
  request.cancel();
  loaded = null;
  stopWanted = '';
  chooseDay(null);
  chooseDirection(null);
  pageDirection = null;
  setState({ status: 'idle' });
}

/** `stop` null: the one asked for before, else the visitor's target (the server has a default). */
export async function loadSchedule(stop: string | null = null): Promise<void> {
  const line = routeNow().line;
  if (!line) return;
  const wanted = stop ?? (stopWanted || savedTargetStopIdNow() || '');
  // Its "today" is of the day it was asked on.
  const on = catalanDay();
  if (loaded && loaded.line === line && loaded.stop === wanted && loaded.on === on && stopWanted === wanted) {
    request.cancel();
    setState({ status: 'ready', data: loaded.data });
    return;
  }
  stopWanted = wanted;
  setState({ status: 'loading' });
  try {
    const res = await request.json<Answer<LineSchedule>>(linePath(line, `/schedule${wanted ? `?stopId=${encodeURIComponent(wanted)}` : ''}`));
    if (routeNow().line !== line) return;
    if (!res.success) {
      setState({ status: 'failed' });
      return;
    }
    const data = res.data;
    if (!data || !Array.isArray(data.directions) || !data.directions.length) {
      setState({ status: 'unavailable' });
      return;
    }
    const yesterday = loaded && loaded.on !== on && dayNow === (loaded.data.todayDayType || 'weekday');
    loaded = { line, stop: wanted, on, data };
    if (!dayNow || yesterday) chooseDay(data.todayDayType || 'weekday');
    if (dirNow && !data.directions.some((d) => String(d.direction) === dirNow)) chooseDirection(null);
    setState({ status: 'ready', data });
  } catch (err) {
    if (!isAbortError(err) && routeNow().line === line) setState({ status: err instanceof ApiError && err.status === 404 ? 'unavailable' : 'failed' });
  }
}

/** The visitor picked a direction: the stop goes back to the default of that direction. */
export function pickDirection(value: string): void {
  chooseDirection(value);
  stopWanted = '';
}

export interface ScheduleContext {
  line: string | null;
  direction: string;
  /** The target the visitor chose. */
  target: string | null;
  /** The timetable is on screen (the card, or the open tab). */
  showing: boolean;
}

/** Keeps the timetable on the page's line, direction and target. Returns the step function. */
export function followPage(): { step: (next: ScheduleContext) => void; dispose: () => void } {
  let before: ScheduleContext | null = null;
  return {
    step(next) {
      if (next.line !== before?.line) {
        reset();
      } else {
        if (next.direction !== before.direction && next.direction !== 'both') {
          chooseDirection(null);
          stopWanted = '';
        }
        if (next.target && next.target !== before.target) {
          if (next.direction !== 'both') chooseDirection(null);
          stopWanted = next.target;
        }
      }
      before = next;
      if (next.line && (next.showing || loaded)) void loadSchedule();
    },
    dispose: reset,
  };
}

/** The direction of the timetable that is the page's, unless the visitor picked another. */
function ofThePage(data: LineSchedule): string | null {
  const view = lineView();
  if (view && view.direction !== 'both') pageDirection = matchDirection(data, view.data, view.direction, view.stops);
  return pageDirection;
}

/** The direction and day on screen. */
export function selection(data: LineSchedule): { direction: ScheduleDirection; dayType: DayType; day: ScheduleDay } {
  const wanted = dir() ?? ofThePage(data);
  const direction = data.directions.find((d) => String(d.direction) === wanted) || data.directions[0]!;
  const dayType = day() || data.todayDayType || 'weekday';
  return { direction, dayType, day: direction.days?.[dayType] || { times: [], count: 0 } };
}

export function headwayText(info: ScheduleDay): string {
  if (!info.avgHeadwayMin) return '—';
  const mins = Math.round(info.avgHeadwayMin);
  if (mins < 60) return t('schedule.everyMin', { m: mins });
  const h = Math.floor(mins / 60);
  const rest = mins % 60;
  return rest > 0 ? t('schedule.everyHM', { h, m: rest }) : t('schedule.everyH', { h });
}

/** "· 06:00–22:30 · cada 15 min", for the folded dock. */
export function scheduleSummary(info: ScheduleDay): string {
  const parts = [info.first && info.last ? `${info.first}–${info.last}` : '', info.avgHeadwayMin ? headwayText(info) : ''].filter(Boolean);
  return parts.length ? `· ${parts.join(' · ')}` : '';
}

export interface HourRow {
  hour: string;
  times: { time: string; next: boolean }[];
}

/** Departures grouped by hour; on today's day type the next one is marked. `now`: seconds since midnight. */
export function hourRows(times: readonly string[], today: boolean, now = catalanClock()): HourRow[] {
  const minutes = Math.floor(now / 60);
  const next = today
    ? times.findIndex((time) => {
      const [h = NaN, m = NaN] = time.split(':').map(Number);
      return Number.isFinite(h) && Number.isFinite(m) && h * 60 + m >= minutes;
    })
    : -1;
  const rows = new Map<string, HourRow>();
  times.forEach((time, i) => {
    const hour = time.slice(0, 2);
    let row = rows.get(hour);
    if (!row) rows.set(hour, (row = { hour, times: [] }));
    row.times.push({ time, next: i === next });
  });
  return [...rows.values()];
}
