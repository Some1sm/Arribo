/** A line's colour and code as shown, by its code within its operator: FGC's L6 is not Mataró's L6. */
import { createSignal } from 'solid-js';
import type { CatalogLine } from '../../../shared/api/lines';
import { applyLineColors, chipTextColor } from '../../../shared/colors';

const SAFE = /^(#[0-9a-f]{3,8}|var\(--[a-z0-9-]+\))$/i;
const FALLBACK = 'var(--brand-primary)';

/** The page's catalogue (createLineColors): every table names its lines from it. */
let catalog: () => readonly CatalogLine[] = () => [];
// Made once per list: there are over a thousand lines, and every badge asks.
let of: readonly CatalogLine[] | undefined;
let map = new Map<string, CatalogLine>();
function byKey(): ReadonlyMap<string, CatalogLine> {
  const all = catalog();
  if (all === of) return map;
  of = all;
  map = new Map();
  // The history keeps the source's code (the id); the catalogue may show another.
  for (const by of ['id', 'code'] as const) {
    for (const l of all) {
      const key = `${l.agencyId || 'mataro'}:${String(l[by] ?? '').toUpperCase()}`;
      if (l[by] && !map.has(key)) map.set(key, l);
    }
  }
  return map;
}

/** The line of the catalogue a figure of the history belongs to. */
export const lineOf = (code: unknown, agencyId?: string): CatalogLine | undefined => byKey().get(`${agencyId || 'mataro'}:${String(code ?? '').toUpperCase()}`);
/** The code people know the line by: what every list shows instead of the history's own. */
export const codeOf = (code: string | undefined, agencyId?: string): string => lineOf(code, agencyId)?.code || (code ?? '');

export function createLineColors(extra: () => ReadonlyArray<{ code?: string; color?: string }>) {
  const [lines, setLines] = createSignal<readonly CatalogLine[]>([]);
  catalog = lines;

  const colorOf = (code: unknown, agencyId = 'mataro'): string => {
    const upper = String(code).toUpperCase();
    let color = lineOf(code, agencyId)?.color;
    if (!color && agencyId === 'moventis') color = extra().find((l) => String(l.code || '').toUpperCase() === upper)?.color;
    return color && SAFE.test(color.trim()) ? color.trim() : FALLBACK;
  };

  return {
    lines,
    load(next: readonly CatalogLine[]) {
      setLines(next);
      applyLineColors(next);
    },
    colorOf,
    /** `style` of a line-colour chip: its ink is dark on pale lines. */
    chip(code: unknown, agencyId = 'mataro') {
      const background = colorOf(code, agencyId);
      return { background, color: chipTextColor(background) ?? 'var(--on-action)' };
    },
  };
}

export type LineColors = ReturnType<typeof createLineColors>;
