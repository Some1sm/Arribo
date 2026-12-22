/** The map filters of this visitor, kept in a cookie: hidden modes and operators, chosen lines. */
import type { NetworkFilter } from '../../../../map/types';
import { cookies } from '../../../../shared/storage';

export const FILTER_COOKIE = 'arribo_netmap_filter';
const LEGACY_TRAINS_KEY = 'arribo_network_trains';
export const MAX_ONLY_LINES = 30;

export const EMPTY_FILTER: NetworkFilter = { modes: [], operators: [], lines: [] };
export const filterCount = (f: NetworkFilter): number => f.modes.length + f.operators.length + f.lines.length;

const strings = (value: unknown): string[] => (Array.isArray(value) ? value.map(String) : []);

export function readFilter(): NetworkFilter {
  const raw = cookies.getJSON<{ hm?: unknown; ho?: unknown; ol?: unknown }>(FILTER_COOKIE, {});
  let modes = Array.isArray(raw.hm) ? raw.hm.map(String) : null;
  if (!modes) {
    let trainsOff = false;
    try { trainsOff = localStorage.getItem(LEGACY_TRAINS_KEY) === 'off'; } catch { /* storage off */ }
    modes = trainsOff ? ['rail'] : [];
  }
  return { modes, operators: strings(raw.ho), lines: strings(raw.ol) };
}

export function saveFilter(filter: NetworkFilter): void {
  if (!filterCount(filter)) {
    cookies.remove(FILTER_COOKIE);
    try { localStorage.removeItem(LEGACY_TRAINS_KEY); } catch { /* storage off */ }
    return;
  }
  cookies.set(FILTER_COOKIE, JSON.stringify({ hm: filter.modes, ho: filter.operators, ol: filter.lines.slice(0, MAX_ONLY_LINES) }));
}
