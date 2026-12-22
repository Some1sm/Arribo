/** Which lines the network map shows: the landing page's chips and the map's own filter. */
import { isRailLineId } from '../shared/colors';
import type { NetworkFilter } from './types';

/** 'L<n>' from either shape ("2" from the line API, "L2" from the stream). */
export function canonicalLineCode(value: unknown): string {
  const m = /^L?(\d+)$/i.exec(String(value ?? '').trim());
  return m ? `L${m[1]}` : '';
}

export type LineFilter =
  | { kind: 'all' }
  | { kind: 'mode'; mode: string }
  | { kind: 'op'; agencyId: string }
  | { kind: 'rail'; agencyId: string; code: string }
  | { kind: 'bus'; code: string };

export function parseLineFilter(filter: unknown): LineFilter {
  const raw = String(filter ?? 'all').trim();
  if (raw.startsWith('mode:') && raw.length > 5) return { kind: 'mode', mode: raw.slice(5) };
  if (raw.startsWith('op:') && raw.length > 3) return { kind: 'op', agencyId: raw.slice(3) };
  if (isRailLineId(raw)) {
    const i = raw.indexOf(':');
    return { kind: 'rail', agencyId: raw.slice(0, i), code: raw.slice(i + 1) };
  }
  return raw && raw !== 'all' ? { kind: 'bus', code: canonicalLineCode(raw) || raw.toUpperCase() } : { kind: 'all' };
}

export interface UserFilter {
  hiddenModes: ReadonlySet<string>;
  hiddenOps: ReadonlySet<string>;
  onlyLines: ReadonlySet<string>;
}

export const userFilter = (f?: NetworkFilter | null): UserFilter => ({
  hiddenModes: new Set(f?.modes),
  hiddenOps: new Set(f?.operators),
  onlyLines: new Set(f?.lines),
});

/** A line of the town's own buses. */
export function townLineVisible(code: unknown, filter: LineFilter, user: UserFilter): boolean {
  const line = canonicalLineCode(code);
  if (user.hiddenModes.has('bus') || user.hiddenOps.has('mataro')) return false;
  if (user.onlyLines.size > 0 && !user.onlyLines.has(`mataro:${line}`)) return false;
  switch (filter.kind) {
    case 'all': return true;
    case 'mode': return filter.mode === 'bus';
    case 'op': return filter.agencyId === 'mataro';
    case 'bus': return line === filter.code;
    default: return false;
  }
}

/** Whether the chips let any train, metro, tram or regional line through at all. */
export const otherLinesOpen = (filter: LineFilter): boolean =>
  filter.kind === 'all' || filter.kind === 'mode' || filter.kind === 'rail' || (filter.kind === 'op' && filter.agencyId !== 'mataro');

export function otherLineVisible(
  filter: LineFilter,
  user: UserFilter,
  agencyId: string,
  code: string,
  mode?: string | null,
  lineRef?: string | null,
): boolean {
  const kind = mode || (agencyId === 'tmb' ? 'metro' : 'rail');
  const ref = lineRef || `${agencyId}:${code}`;
  if (user.hiddenModes.has(kind) || user.hiddenOps.has(agencyId)) return false;
  if (user.onlyLines.size > 0 && !user.onlyLines.has(ref) && !user.onlyLines.has(`${agencyId}:${code}`)) return false;
  switch (filter.kind) {
    case 'all': return true;
    case 'mode': return kind === filter.mode;
    case 'op': return filter.agencyId === agencyId;
    case 'rail': return filter.agencyId === agencyId && (lineRef ? ref === `${filter.agencyId}:${filter.code}` : filter.code === code);
    default: return false;
  }
}
