/**
 * Arrivals of the starred stops: the town's stops in batches of 50, other operators' stops one
 * request per line. A new run aborts the old one.
 */
import { createSignal } from 'solid-js';
import { isAbortError, LatestRequest, LIVE_AGAIN_MS, LIVE_TRIES } from '../../../shared/api/client';
import type { Departure } from '../../../shared/api/line';
import type { CatalogLine } from '../../../shared/api/lines';
import type { ServiceToday } from '../../../shared/api/service';
import { stopBoardUrl, type StopBoard } from '../../../shared/api/places';
import type { FavoriteStop } from '../../../shared/stops/favorites';
import { catalogLine } from '../state/catalog';

export type FavDeparture = Departure & { lineColor?: string | null; lineTextColor?: string | null; textColor?: string; delayBadgeText?: string; isRealTime?: boolean | null; mayNotRun?: boolean };
export interface Arrival {
  status: 'ok' | 'error';
  departures: FavDeparture[];
  /** When there are none: the next ones of the timetable. */
  later?: FavDeparture[];
  /** Live times are still on their way. */
  pending?: boolean;
  /** There was no answer: the timetable of a page kept then. */
  savedAt?: number;
}
export interface ExternalLine {
  lineRef: string;
  meta: Partial<CatalogLine> | null;
}

type Board = ServiceToday & { error?: unknown; departures?: FavDeparture[]; livePending?: boolean };

const BATCH = 50;

/** A starred stop's lines as the town's and the others. */
export function stopLines(stop: FavoriteStop | undefined): { town: string[]; external: ExternalLine[] } {
  const town: string[] = [];
  const external: ExternalLine[] = [];
  for (const l of stop?.lines ?? []) {
    const object = typeof l === 'object' && l !== null ? (l as Partial<CatalogLine>) : null;
    const raw = String(object ? object.id || object.lineRef || object.code || '' : l ?? '').trim();
    if (!raw) continue;
    const meta = catalogLine(raw) || object;
    const lineRef = String(meta?.lineRef || raw).trim();
    if (!lineRef.includes(':')) town.push(lineRef);
    else if (!external.some((e) => e.lineRef === lineRef)) external.push({ lineRef, meta: meta || { id: lineRef, code: lineRef.split(':').pop()! } });
  }
  return { town, external };
}

/** The board's page says why its timetable is not certain today; here each time is only marked. */
function marked(board: ServiceToday & { departures?: FavDeparture[] }): FavDeparture[] {
  const doubt = (board.holiday && !board.holiday.some) || board.calendarExpired || board.timetableGap;
  return (board.departures ?? []).map((d) => (doubt && !d.isRealTime ? { ...d, mayNotRun: true } : d));
}

/** Those nobody sees come after the others: only two are shown. */
const minutes = (d: FavDeparture) => (!d.notSeen && d.minutesAway != null && Number.isFinite(Number(d.minutesAway)) ? Number(d.minutesAway) : Infinity);
const byArrival = (a: FavDeparture, b: FavDeparture) =>
  minutes(a) - minutes(b) || String(a.expectedIso || a.departureTime || '').localeCompare(String(b.expectedIso || b.departureTime || ''));

export function createFavArrivals() {
  let cache = new Map<string, Arrival>();
  const [value, setValue] = createSignal<ReadonlyMap<string, Arrival>>(cache);
  const requests = new Set<LatestRequest>();
  let sequence = 0;

  /** When each answer came. */
  const times = new Map<string, number>();

  const publish = (next: Map<string, Arrival>) => {
    cache = next;
    setValue(next);
  };
  const cancel = () => {
    sequence++;
    for (const request of requests) request.cancel();
    requests.clear();
  };
  const ask = async <T>(url: string): Promise<T> => {
    const request = new LatestRequest();
    requests.add(request);
    try {
      return await request.json<T>(url);
    } finally {
      requests.delete(request);
    }
  };

  async function town(chunk: string[]): Promise<Map<string, Arrival>> {
    const failed: Arrival = { status: 'error', departures: [] };
    try {
      const res = await ask<{ data?: Record<string, Board> }>(
        `/api/mataro/stops/departures?stopIds=${encodeURIComponent(chunk.join(','))}`);
      return new Map(chunk.map((id) => {
        const data = res?.data?.[id];
        return [id, !data || data.error ? failed : { status: 'ok' as const, departures: marked(data), ...(data.livePending ? { pending: true } : {}) }];
      }));
    } catch (err) {
      if (isAbortError(err)) throw err;
      return new Map(chunk.map((id) => [id, failed]));
    }
  }

  /** A stop starred on its page: all its lines in one answer. */
  async function place(page: string): Promise<Arrival> {
    try {
      const board = await ask<StopBoard>(stopBoardUrl(page));
      if (!board?.success || board.sourceDown && !board.departures.length && !board.laterDepartures) return { status: 'error', departures: [] };
      const named = (d: StopBoard['departures'][number]): FavDeparture => {
        const of = board.lines[d.line];
        return { ...d, lineId: of?.ref ?? '', lineCode: of?.code ?? '', lineColor: of?.color ?? null, lineTextColor: of?.ink ?? null };
      };
      return {
        status: 'ok',
        ...(board.livePending ? { pending: true } : {}),
        departures: board.departures.map(named),
        ...(board.laterDepartures ? { later: board.laterDepartures.map(named) } : {}),
      };
    } catch (err) {
      if (isAbortError(err)) throw err;
      return { status: 'error', departures: [] };
    }
  }

  async function line(stopId: string, { lineRef, meta }: ExternalLine): Promise<Arrival> {
    try {
      const res = await ask<{ success?: boolean; data?: Board }>(
        `/api/line/${encodeURIComponent(lineRef)}/stop/${encodeURIComponent(stopId)}/departures?direction=both`);
      if (!res?.success || !res.data || res.data.error || res.data.sourceDown && !res.data.laterDepartures) return { status: 'error', departures: [] };
      const code = meta?.code || lineRef.split(':').pop()!;
      const named = (d: FavDeparture): FavDeparture => ({
        ...d,
        lineId: d.lineId || lineRef,
        lineCode: d.lineCode || code,
        lineColor: d.lineColor || meta?.color || null,
        lineTextColor: d.lineTextColor || meta?.textColor || null,
      });
      return {
        status: 'ok',
        ...(res.data.livePending ? { pending: true } : {}),
        departures: marked(res.data).map(named),
        ...(res.data.laterDepartures ? { later: res.data.laterDepartures.map(named) } : {}),
      };
    } catch (err) {
      if (isAbortError(err)) throw err;
      return { status: 'error', departures: [] };
    }
  }

  async function fetchFor(stops: readonly FavoriteStop[], tries = 0): Promise<void> {
    cancel();
    const run = sequence;
    const unique = [...new Map(stops.map((s) => [String(s.id).trim(), s])).entries()].filter(([id]) => id);
    const parts = unique.filter(([, stop]) => !stop.page).map(([id, stop]) => ({ id, ...stopLines(stop) }));
    const townIds = parts.filter((p) => !p.external.length || p.town.length).map((p) => p.id);
    const put = (id: string, entry: Arrival) => {
      if (run !== sequence) return;
      times.set(id, Date.now());
      publish(new Map(cache).set(id, entry));
    };
    const write = (id: string, entry: Arrival) => {
      put(id, entry);
      if (entry.status !== 'error') return;
      const stop = unique.find(([known]) => known === id)?.[1];
      if (stop) void import('./favTimetable').then((m) => m.fromTimetable(stop)).then((kept) => { if (kept) put(id, kept); }, () => {});
    };

    const chunks: Promise<Map<string, Arrival>>[] = [];
    const townOf = new Map<string, Promise<Map<string, Arrival>>>();
    for (let i = 0; i < townIds.length; i += BATCH) {
      const chunk = townIds.slice(i, i + BATCH);
      const answer = town(chunk);
      chunks.push(answer);
      for (const id of chunk) townOf.set(id, answer);
    }
    const mixed = new Set(parts.filter((p) => p.external.length && p.town.length).map((p) => p.id));
    const tasks: Promise<void>[] = chunks.map((answer) => answer.then((entries) => {
      for (const [id, entry] of entries) if (!mixed.has(id)) write(id, entry);
    }));
    for (const part of parts.filter((p) => p.external.length)) {
      tasks.push((async () => {
        const answers = await Promise.all(part.external.map((e) => line(part.id, e)));
        const mine = mixed.has(part.id) ? (await townOf.get(part.id))?.get(part.id) : undefined;
        if (mine) answers.push(mine);
        write(part.id, {
          status: answers.some((a) => a.status === 'ok') ? 'ok' : 'error',
          ...(answers.some((a) => a.pending) ? { pending: true } : {}),
          departures: answers.flatMap((a) => (a.status === 'ok' ? a.departures : [])).sort(byArrival),
          later: answers.flatMap((a) => a.later ?? []).sort(byArrival),
        });
      })());
    }
    for (const [id, { page }] of unique) if (page) tasks.push(place(page).then((entry) => write(id, entry)));
    // Aborted runs end here without a word.
    await Promise.allSettled(tasks);
    const late = unique.filter(([id]) => cache.get(id)?.pending).map(([, stop]) => stop);
    if (run !== sequence || !late.length || tries === LIVE_TRIES) return;
    setTimeout(() => { if (run === sequence) void fetchFor(late, tries + 1); }, LIVE_AGAIN_MS);
  }

  return {
    /** Reactive. */
    get: (stopId: string) => value().get(stopId),
    fetch: (stops: readonly FavoriteStop[]) => fetchFor(stops),
    has: (stopId: string) => cache.has(stopId),
    /** Forgets the minutes counted a while ago, before a pause. */
    dropOld(maxAgeMs: number): void {
      const old = (id: string) => Date.now() - (times.get(id) ?? 0) > maxAgeMs;
      if ([...cache.keys()].some(old)) publish(new Map([...cache].filter(([id]) => !old(id))));
    },
    /** Forgets stops that are not starred any more. */
    keep(ids: ReadonlySet<string>): void {
      if ([...cache.keys()].some((id) => !ids.has(id))) publish(new Map([...cache].filter(([id]) => ids.has(id))));
    },
    cancel,
  };
}
