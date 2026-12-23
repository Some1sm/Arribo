/**
 * Lines that are not the town's (rail, AMB, other bus operators) have no arrivals per stop: the
 * board of the chosen station comes from its own request, with the vehicles of the line below.
 */
import { createEffect, createMemo, createSignal } from 'solid-js';
import { isAbortError, LatestRequest } from '../../../../shared/api/client';
import type { ServiceToday } from '../../../../shared/api/service';
import { linePath, stopId, type LineData, type LineStop } from '../../../../shared/api/line';
import { isKey, t, type Key } from '../../../../shared/i18n/runtime';
import { arrivals, lineView } from '../../state/line';
import { activeLine, direction } from '../../state/route';
import type { BoardDeparture } from './departureModel';

export interface Station {
  stop: LineStop;
  data: LineData;
  /** Null until the first answer, and when there is none. */
  departures: BoardDeparture[] | null;
  failed: boolean;
  /** What the board says of the line today. */
  service: ServiceToday | null;
}

/** The operator's wording first (".amb"), then the buses' (".bus"), then the trains'. */
export function operatorText(data: LineData | undefined, key: Key, values?: Record<string, string | number>): string {
  const call = t as (k: Key, v?: Record<string, string | number>) => string;
  if (data?.mode === 'Bus') {
    for (const suffix of [data.agencyId, 'bus']) {
      const own = `${key}.${suffix}`;
      if (suffix && isKey(own)) return call(own, values);
    }
  }
  return call(key, values);
}

/** Null for a line of the town. Call inside a component: it owns the request. */
export function createStation() {
  const request = new LatestRequest();
  const [answer, setAnswer] = createSignal<{ key: string; departures: BoardDeparture[] | null; failed: boolean; service?: ServiceToday } | null>(null);
  let last: { key: string; departures: BoardDeparture[]; service?: ServiceToday } | null = null;

  const wanted = createMemo(() => {
    const view = lineView();
    const state = arrivals();
    if (!view || view.line !== activeLine() || state.status !== 'station') return null;
    const dir = String(direction()) === 'both' ? 'both' : String(direction() ?? '0');
    const id = stopId(state.stop);
    return { view, stop: state.stop, id, line: view.line, dir, key: `${view.line}|${id}|${dir}` };
  });

  createEffect(wanted, (at) => {
    if (!at?.id) {
      request.cancel();
      return;
    }
    // At once from the last answer for this station, then anew.
    if (last?.key === at.key) setAnswer({ ...last, failed: false });
    request
      .board<{ success?: boolean; data?: ServiceToday & { departures?: BoardDeparture[]; livePending?: boolean } }>(linePath(at.line, `/stop/${encodeURIComponent(at.id)}/departures?direction=${at.dir}`), (res) => {
        const departures = res?.success && Array.isArray(res.data?.departures) ? res.data.departures : null;
        if (departures) last = { key: at.key, departures, service: res.data };
        setAnswer({ key: at.key, departures, failed: !departures, service: res.data });
      })
      .catch((err: unknown) => {
        if (!isAbortError(err) && last?.key !== at.key) setAnswer({ key: at.key, departures: null, failed: true });
      });
    return () => request.cancel();
  });

  return createMemo((): Station | null => {
    const at = wanted();
    if (!at) return null;
    const got = answer();
    const own = got?.key === at.key ? got : null;
    return { stop: at.stop, data: at.view.data, departures: own?.departures ?? null, failed: own?.failed ?? !at.id, service: own?.service ?? null };
  });
}

export type StationSignal = ReturnType<typeof createStation>;

/** The next train that actually runs: a cancelled one stays on the board, marked. */
export const nextRunning = (departures: BoardDeparture[] | null): BoardDeparture | null =>
  departures?.find((d) => !d.isCancelled && !d.notSeen) ?? departures?.find((d) => !d.isCancelled) ?? null;
