/** What the reader chose (view, period, filters, sorts) and the address it is kept in. */
import { createEffect, createSignal, flush } from 'solid-js';
import { parseRefs } from './compare/model';
import { DEFAULT_SORTS, nextSort, type SortTable, type Sorts } from './report/rank';

export type View = 'overview' | 'rankings' | 'signal' | 'termometre' | 'incidents' | 'monthly';
export type Hours = 24 | 48 | 168;
export type IncidentMode = 'top' | 'investigation' | 'trips';

export const HOURS: readonly Hours[] = [24, 48, 168];
/** The views that only exist for Mataró's bus. */
export const BUS_VIEWS: readonly View[] = ['termometre', 'incidents', 'monthly'];
export const isReportView = (view: View) => !BUS_VIEWS.includes(view);

export interface Initial {
  view: View;
  hours: Hours;
  text: string;
  line: string;
  grouped: boolean;
  stopsMode: 'bottlenecks' | 'all';
  month: string;
  /** The line of the incidents tab, or 'all'. */
  incidentLine: string;
  /** The lines compared, as operator:line; none: the usual ones. */
  compare: readonly string[];
}

export function readUrl(search: string): Initial {
  const params = new URLSearchParams(search);
  const h = parseInt(params.get('h') || '', 10) as Hours;
  const tab = params.get('tab') as View;
  const view = params.get('view') as View;
  const month = params.get('month') || '';
  const linia = params.get('linia') || '';
  const stops = params.get('stops');
  return {
    view: BUS_VIEWS.includes(tab) ? tab : view === 'rankings' || view === 'signal' ? view : 'overview',
    hours: HOURS.includes(h) ? h : 24,
    text: params.get('q') || '',
    line: /^[A-Za-z0-9]{1,6}$/.test(linia) ? linia.toUpperCase() : '',
    grouped: params.get('grouped') === '1',
    stopsMode: stops === 'all' ? 'all' : 'bottlenecks',
    month: /^\d{4}-\d{2}$/.test(month) ? month : '',
    incidentLine: tab === 'incidents' && /^[A-Za-z0-9]{1,6}$/.test(params.get('line') || '') ? params.get('line')! : 'all',
    compare: parseRefs(params.get('compara')),
  };
}

export interface UrlState extends Initial {
  xarxa: string;
  lineActive: boolean;
}

/** The query string of the current choice; defaults are left out. */
export function buildQuery(s: UrlState): string {
  const params = new URLSearchParams();
  if (s.xarxa && s.xarxa !== 'all') params.set('xarxa', s.xarxa);
  if (BUS_VIEWS.includes(s.view)) {
    params.set('tab', s.view);
    if (s.view === 'incidents' && s.incidentLine !== 'all') params.set('line', s.incidentLine);
    if (s.view === 'monthly' && s.month) params.set('month', s.month);
  } else {
    if (s.view !== 'overview') params.set('view', s.view);
    if (s.hours !== 24) params.set('h', String(s.hours));
    if (s.text) params.set('q', s.text);
    if (s.line && s.lineActive) params.set('linia', s.line);
    if (s.grouped) params.set('grouped', '1');
    if (s.stopsMode !== 'bottlenecks') params.set('stops', s.stopsMode);
    if (s.compare.length) params.set('compara', s.compare.join(','));
  }
  const query = params.toString();
  return query ? `?${query}` : '';
}

export function createDadesState(search: string) {
  const initial = readUrl(search);
  const [view, setViewSignal] = createSignal<View>(initial.view);
  const [hours, setHours] = createSignal<Hours>(initial.hours);
  const [text, setText] = createSignal(initial.text);
  const [line, setLine] = createSignal(initial.line);
  const [grouped, setGrouped] = createSignal(initial.grouped);
  const [stopsMode, setStopsMode] = createSignal(initial.stopsMode);
  const [month, setMonth] = createSignal(initial.month);
  const [sorts, setSorts] = createSignal<Sorts>(DEFAULT_SORTS);
  const [linesLimit, setLinesLimit] = createSignal(15);
  const [worstLimit, setWorstLimit] = createSignal(10);
  const [tier, setTier] = createSignal<'measured' | 'all'>('measured');
  const [minVisitsOnly, setMinVisitsOnly] = createSignal(true);
  const [hourlyOp, setHourlyOp] = createSignal('mataro');
  const [compare, setCompare] = createSignal<readonly string[]>(initial.compare);
  const [incidentLine, setIncidentLine] = createSignal(initial.incidentLine);
  const [incidentHours, setIncidentHours] = createSignal(168);
  const [incidentMode, setIncidentMode] = createSignal<IncidentMode>('top');

  return {
    initial,
    view,
    /** Changes the view; the tab status line says its name (Page). */
    setView: (next: View) => setViewSignal(next),
    hours,
    setHours,
    /** The period pills: a bus-only tab gives way to the overview. */
    choosePeriod(next: Hours) {
      setHours(next);
      if (!isReportView(view())) setViewSignal('overview');
      flush();
    },
    text,
    setText,
    line,
    setLine,
    grouped,
    setGrouped,
    stopsMode,
    setStopsMode,
    month,
    setMonth,
    sorts,
    sortBy(table: SortTable, key: string) {
      setSorts((s) => ({ ...s, [table]: nextSort(s[table], key) }));
      // The arrow and the order are on screen before focus is looked at.
      flush();
    },
    linesLimit,
    setLinesLimit,
    worstLimit,
    setWorstLimit,
    tier,
    setTier,
    minVisitsOnly,
    setMinVisitsOnly,
    hourlyOp,
    setHourlyOp,
    compare,
    setCompare: (refs: readonly string[]) => setCompare(refs),
    incidentLine,
    setIncidentLine,
    incidentHours,
    setIncidentHours,
    incidentMode,
    setIncidentMode,
  };
}

export type DadesState = ReturnType<typeof createDadesState>;

/** Keeps the address in step with the choice. Nothing is written until something changes. */
export function createUrlSync(state: DadesState, scope: { xarxa: () => string; lineActive: () => boolean }) {
  let last: string | null = null;
  createEffect(
    () =>
      buildQuery({
        view: state.view(),
        hours: state.hours(),
        text: state.text(),
        line: state.line(),
        grouped: state.grouped(),
        stopsMode: state.stopsMode(),
        month: state.month(),
        xarxa: scope.xarxa(),
        lineActive: scope.lineActive(),
        incidentLine: state.incidentLine(),
        compare: state.compare(),
      }),
    (query) => {
      const first = last === null;
      if (query === last) return;
      last = query;
      if (!first) window.history.replaceState({}, '', `${window.location.pathname}${query}`);
    },
  );
}
