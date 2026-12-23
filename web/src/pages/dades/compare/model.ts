/** Which lines are compared, and how they are written in the address (?compara=mataro:L1,fgc:S1). */
import type { CatalogLine } from '../../../shared/api/lines';
import { codeAndName } from '../../../shared/lineCode';
import type { SpeedFigures, SpeedSection } from '../../../shared/api/compare';
import { num } from '../common/text';

export const MAX_LINES = 4;
/** Shown until the reader chooses: the city bus and the train of Mataró. */
export const DEFAULT_LINES = ['mataro:L1', 'renfe_rodalies:R1'];

const REF = /^[a-z_]{2,24}:[\p{L}0-9 ._/-]{1,24}$/u;

export const parseRefs = (text: string | null): string[] =>
  [...new Set((text ?? '').split(',').map((s) => s.trim()).filter((s) => REF.test(s)))].slice(0, MAX_LINES);

export const splitRef = (ref: string) => {
  const cut = ref.indexOf(':');
  return { agency: ref.slice(0, cut), line: ref.slice(cut + 1) };
};

export interface Choice {
  ref: string;
  label: string;
  /** The company that runs it. */
  company: string;
}

/** The operators whose delays are recorded, with their lines. */
export function choices(lines: readonly CatalogLine[], recorded: ReadonlySet<string>) {
  const out = new Map<string, { name: string; lines: Choice[] }>();
  for (const l of lines) {
    const agency = l.agencyId || 'mataro';
    if (!recorded.has(agency)) continue;
    let entry = out.get(agency);
    if (!entry) out.set(agency, (entry = { name: l.groupName || l.agency || agency, lines: [] }));
    const code = l.lineRef?.startsWith(`${agency}:`) ? l.lineRef.slice(agency.length + 1) : l.code;
    const ref = `${agency}:${code}`;
    if (REF.test(ref) && !ref.includes(',')) entry.lines.push({ ref, company: l.agency || entry.name, label: codeAndName(l, ' · ') });
  }
  return [...out].map(([id, e]) => ({ id, ...e }));
}

/** How much slower than the timetable, in percent; null when either is not known. */
export function slower(f: SpeedFigures): number | null {
  if (!f.realKmh || !f.scheduledKmh) return null;
  return Math.round((1 - f.realKmh / f.scheduledKmh) * 100);
}

/** "50", "30–80", or "≈50" where most of the way has no limit on the map. */
export function limitText(s: Pick<SpeedSection, 'limitLow' | 'limitHigh' | 'limitKnownPct'>): string {
  if (!s.limitLow || !s.limitHigh) return '—';
  const range = s.limitLow === s.limitHigh ? num(s.limitHigh) : `${num(s.limitLow)}–${num(s.limitHigh)}`;
  return (s.limitKnownPct ?? 0) < 50 ? `≈${range}` : range;
}

export const speedClass = (f: SpeedFigures) => {
  const s = slower(f);
  return s === null ? '' : s > 25 ? 'op-severe' : s > 10 ? 'op-late' : 'op-ontime';
};
