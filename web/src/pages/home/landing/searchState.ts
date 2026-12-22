/** What the hero search narrows the list of lines to. */
import { createSignal } from 'solid-js';

export interface SearchResult {
  isLine?: boolean;
  type?: string;
  lineId?: string;
  lineCode?: string;
  lineName?: string;
  lineColor?: string;
  zone?: string;
  agency?: string;
  stopId?: string;
  stopName?: string;
  name?: string;
  code?: string;
  isTrain?: boolean;
  mode?: string;
  lat?: number;
  lon?: number;
  directionText?: string;
}

export const stopResultsOf = (results: readonly SearchResult[]) =>
  results.filter((r) => !r.isLine && (r.type === 'stop' || r.stopId));

const key = (stops: readonly SearchResult[]) => stops.map((s) => `${s.stopId || s.code || ''}:${s.lineId || ''}:${s.stopName || s.name || ''}`).join('|');

const [query, setQuery] = createSignal('');
const [stops, setStops] = createSignal<readonly SearchResult[]>([], { equals: (a, b) => key(a) === key(b) });

/** Both reactive. */
export const landingQuery = query;
export const landingStops = stops;

export function setLandingQuery(next: string): void {
  setQuery(next);
  if (!next) setStops([]);
}
export const setLandingStops = (results: readonly SearchResult[]): void => { setStops(stopResultsOf(results)); };
export const clearLandingSearch = (): void => { setLandingQuery(''); };
