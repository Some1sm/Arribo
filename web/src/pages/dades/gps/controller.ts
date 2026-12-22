/** The map's filters and its data: cached for a minute, quick clicks send one request. */
import { createSignal } from 'solid-js';
import type { GapAgency, GpsGaps } from '../../../shared/api/gaps';
import { ApiError, isAbortError, LatestRequest } from '../../../shared/api/client';

export const SUPPORTED = ['mataro', 'moventis', 'amb', 'sagales', 'renfe_rodalies', 'fgc'];
export const isRailAgency = (agency: string) => agency === 'renfe_rodalies' || agency === 'fgc';

export interface Filters {
  agency: string;
  mode: 'gps' | 'stop';
  line: string;
  vehicle: string;
  hide: string;
}

export const daysOf = (hours: number) => Math.min(30, Math.max(1, Math.round((hours || 24) / 24)));

export const defaultFilters = (locked: string | null): Filters => ({
  agency: locked && SUPPORTED.includes(locked) ? locked : 'mataro',
  mode: 'gps',
  line: 'all',
  vehicle: '',
  hide: '',
});

export function gapsUrl(f: Filters, days: number): string {
  const agency = f.agency !== 'mataro' ? `&agency=${encodeURIComponent(f.agency)}` : '';
  const mode = f.agency === 'moventis' && f.mode === 'stop' ? '&mode=stop' : '';
  const bus = f.vehicle
    ? `&vehicle=${encodeURIComponent(f.vehicle)}`
    : f.hide && f.agency === 'mataro' ? `&hide=${encodeURIComponent(f.hide)}` : '';
  return `/api/analytics/gps-gaps?days=${days}&line=${encodeURIComponent(f.line)}${agency}${mode}${bus}`;
}

export type Note = { kind: 'loading' } | { kind: 'rate'; seconds: number } | { kind: 'error' } | null;

export interface Loaded {
  /** undefined while the first answer is on its way, null when it failed with nothing to keep. */
  data: GpsGaps | null | undefined;
  note: Note;
}

export function createGaps() {
  const [loaded, setLoaded] = createSignal<Loaded>({ data: undefined, note: { kind: 'loading' } });
  const [agencies, setAgencies] = createSignal<readonly GapAgency[]>([]);
  const request = new LatestRequest();
  const cache = new Map<string, { data: GpsGaps; at: number }>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let shown: GpsGaps | null = null;

  const show = (data: GpsGaps | null, note: Note = null) => {
    if (data?.availableAgencies) setAgencies(data.availableAgencies);
    setLoaded({ data, note });
  };

  const send = async (url: string) => {
    try {
      const answer = await request.json<GpsGaps>(url);
      if (!answer?.success) throw new Error('no data');
      cache.set(url, { data: answer, at: Date.now() });
      if (cache.size > 24) cache.delete(cache.keys().next().value!);
      shown = answer;
      show(answer);
    } catch (err) {
      if (isAbortError(err)) return;
      const status = err instanceof ApiError ? err.status : 0;
      if (status === 400 || status === 404) {
        show({ cells: [], gaps: [] });
        return;
      }
      // A refused or failed request keeps what is on screen, says so, and tries again.
      if (status === 429) {
        const header = Number((err as ApiError).headers?.get('Retry-After')) || 10;
        const seconds = Math.min(60, Math.max(1, header));
        show(shown, { kind: 'rate', seconds });
        timer = setTimeout(() => void send(url), seconds * 1000);
      } else show(shown, { kind: 'error' });
    }
  };

  return {
    loaded,
    agencies,
    load(url: string) {
      clearTimeout(timer);
      request.cancel();
      const hit = cache.get(url);
      if (hit && Date.now() - hit.at < 60000) {
        shown = hit.data;
        show(hit.data);
        return;
      }
      setLoaded({ data: shown ?? undefined, note: { kind: 'loading' } });
      timer = setTimeout(() => void send(url), 200);
    },
    /** A different operator: nothing of the previous one stays on screen. */
    forget() {
      shown = null;
      setLoaded({ data: undefined, note: { kind: 'loading' } });
    },
    dispose() {
      clearTimeout(timer);
      request.dispose();
    },
  };
}
