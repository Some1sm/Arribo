/** Filtering and sorting of the rankings. Returns the same row objects, only chosen and ordered. */
import type { AgencyStats, LineDelay, StopDelay, Tier } from '../../../shared/api/analytics';
import { MATARO_BOTTLENECK_MINS, type ReportModel } from './model';
import { codeOf } from '../common/colors';
import { fewLast } from '../common/sample';

export interface SortState {
  key: string;
  asc: boolean;
}
export type SortTable = 'mostDelayed' | 'worstStops' | 'agencies';
export type Sorts = Record<SortTable, SortState>;

export const DEFAULT_SORTS: Sorts = {
  mostDelayed: { key: 'avgDelay', asc: false },
  worstStops: { key: 'avgDelay', asc: false },
  agencies: { key: 'totalSamples', asc: false },
};

const TEXT_ASC = new Set(['lineCode', 'agency', 'stopName', 'overallRank']);
/** Sorts by a name or a count: every other one ranks a figure, which needs enough observations. */
const NOT_A_RANKING = new Set(['lineCode', 'agency', 'stopName', 'linesCount', 'totalSamples', 'sampleCount']);

/** The same column flips; a new one starts A-Z for names and biggest first for figures. */
export function nextSort(current: SortState, key: string): SortState {
  return current.key === key ? { key, asc: !current.asc } : { key, asc: TEXT_ASC.has(key) };
}

export interface Filters {
  text: string;
  /** Exact line code from the line pills, '' for all. */
  line: string;
  tier: 'measured' | 'all';
  minVisitsOnly: boolean;
  minVisits: number;
  stopsMode: 'bottlenecks' | 'all';
  sorts: Sorts;
}

export const minVisitThreshold = (hours: number) => (hours >= 168 ? 25 : 10);

/** Without accents, spaces or signs: "Estació" is found by typing "estacio". */
const plain = (s: string) => s.toLowerCase().normalize('NFD').replace(/[^a-z0-9]/g, '');

interface Haystack {
  lower: string[];
  plain: string[];
}
const cache = new WeakMap<object, Haystack>();

function matcher(text: string, fields: (row: object) => ReadonlyArray<string | undefined>) {
  const needle = text.trim().toLowerCase();
  if (!needle) return () => true;
  const bare = plain(needle);
  return (row: object) => {
    let hay = cache.get(row);
    if (!hay) {
      const values = fields(row).filter((v): v is string => Boolean(v));
      hay = { lower: values.map((v) => v.toLowerCase()), plain: values.map(plain) };
      cache.set(row, hay);
    }
    return hay.lower.some((v) => v.includes(needle)) || (bare !== '' && hay.plain.some((v) => v.includes(bare)));
  };
}

const collator = new Intl.Collator();

function sorted<T>(rows: T[], sort: SortState, value: (row: T) => unknown): T[] {
  return rows.sort((a, b) => {
    const x = value(a);
    const y = value(b);
    if (typeof x === 'string') return sort.asc ? collator.compare(x, String(y)) : collator.compare(String(y), x);
    return sort.asc ? (Number(x) || 0) - (Number(y) || 0) : (Number(y) || 0) - (Number(x) || 0);
  });
}

export interface Ranked {
  lines: LineDelay[];
  stops: StopDelay[];
  /** A stop's place in the list before the text and line filters. */
  rank: ReadonlyMap<StopDelay, number>;
  agencies: AgencyStats[];
  matchingTotal: number;
  matchingBottlenecks: number;
  matchingPunctual: number;
  /** All that match may be more than those the operators sent. */
  listedTotal: number;
  listedBottlenecks: number;
  /** The stops there are, when the list has only the worst; 0 when it has them all. */
  cutFrom: number;
  /** The average a bottleneck starts at; null when the operators differ. */
  bottleneckMins: number | null;
}

export function rankReport(model: ReportModel, f: Filters): Ranked {
  const tierByAgency = new Map<string, Tier>([['mataro', 'measured']]);
  for (const o of model.netOps) tierByAgency.set(o.agencyId, o.tier || 'measured');
  const passes = (item: { tier?: Tier; agencyId?: string }, visits: number | undefined) => {
    if (!model.isAllScope) return true;
    const tier = item.tier || tierByAgency.get(item.agencyId || 'mataro') || 'measured';
    if (f.tier === 'measured' && tier !== 'measured') return false;
    return !(f.minVisitsOnly && (Number(visits) || 0) < f.minVisits);
  };
  const onLine = (x: { lineCode?: string }) => !f.line || String(x.lineCode || '').toUpperCase() === f.line;
  const stopText = matcher(f.text, (r) => { const s = r as StopDelay; return [s.stopName, s.lineCode, s.agency]; });
  const lineText = matcher(f.text, (r) => { const l = r as LineDelay; return [l.lineCode, l.agency, l.name]; });
  // The code people know, apart from the cache: the catalogue may arrive after the report.
  const needle = plain(f.text);
  const shown = (x: { lineCode?: string; agencyId?: string }) => needle !== '' && plain(codeOf(x.lineCode, x.agencyId)).includes(needle);
  const agencyText = matcher(f.text, (r) => [(r as AgencyStats).agency]);
  const usable = (s: StopDelay) => (s.arrivalCount || 0) > 0 && passes(s, s.arrivalCount);

  const matching = model.stops.filter((s) => usable(s) && (stopText(s) || shown(s)) && onLine(s));
  const bottleneckCount = matching.filter((s) => s.isBottleneck).length;
  const cutFrom = model.stopsTotal > model.stops.length ? model.stopsTotal : 0;
  // How many were not sent is known for the whole operator, not for a search in it.
  const whole = cutFrom > 0 && !model.isAllScope && !f.text.trim() && !f.line;
  const total = whole ? cutFrom : matching.length;
  const bottlenecks = whole ? model.bottlenecksTotal : bottleneckCount;
  const limits = new Set(matching.map((s) => s.bottleneckMins ?? MATARO_BOTTLENECK_MINS));
  const source = fewLast((f.stopsMode === 'all' ? model.stops : model.bottlenecks).filter(usable), (s) => s.arrivalCount);
  const rank = new Map<StopDelay, number>();
  source.forEach((s, i) => rank.set(s, i + 1));
  const stops = source.filter((s) => (stopText(s) || shown(s)) && onLine(s));
  const lines = model.lines.filter((l) => passes(l, l.sampleCount) && (lineText(l) || shown(l)) && onLine(l));
  const agencies = model.agencies.filter(agencyText);

  const value = <T extends { lineCode?: string; agencyId?: string }>(key: string) => (row: T) =>
    (key === 'lineCode' ? codeOf(row.lineCode, row.agencyId) : (row as Record<string, unknown>)[key]);
  const { sorts } = f;
  const ranked = <T>(rows: T[], sort: SortState, by: (row: T) => unknown, samples: (row: T) => unknown) => {
    const out = sorted(rows, sort, by);
    return NOT_A_RANKING.has(sort.key) ? out : fewLast(out, samples);
  };
  return {
    lines: ranked(lines, sorts.mostDelayed, value(sorts.mostDelayed.key), (l) => l.sampleCount),
    stops: ranked(stops, sorts.worstStops, sorts.worstStops.key === 'overallRank' ? (s) => rank.get(s) : value(sorts.worstStops.key), (s) => s.arrivalCount),
    rank,
    agencies: ranked(agencies, sorts.agencies, value(sorts.agencies.key), (a) => a.totalVisits || a.totalSamples),
    matchingTotal: total,
    matchingBottlenecks: bottlenecks,
    matchingPunctual: Math.max(0, total - bottlenecks),
    listedTotal: matching.length,
    listedBottlenecks: bottleneckCount,
    cutFrom,
    bottleneckMins: limits.size === 1 ? [...limits][0]! : null,
  };
}
