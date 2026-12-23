/** A line's colour by code within its operator: FGC's L6 is not Mataró's L6. */
import { createSignal } from 'solid-js';
import type { CatalogLine } from '../../../shared/api/lines';
import { applyLineColors, chipTextColor } from '../../../shared/colors';

const SAFE = /^(#[0-9a-f]{3,8}|var\(--[a-z0-9-]+\))$/i;
const FALLBACK = 'var(--brand-primary)';

export function createLineColors(extra: () => ReadonlyArray<{ code?: string; color?: string }>) {
  const [lines, setLines] = createSignal<readonly CatalogLine[]>([]);
  // Made once per list: there are over a thousand lines, and every badge asks.
  let of: readonly CatalogLine[] | undefined;
  let map = new Map<string, string>();
  const byKey = () => {
    const all = lines();
    if (all === of) return map;
    of = all;
    map = new Map();
    for (const l of all) {
      const key = `${l.agencyId || 'mataro'}:${String(l.code || l.id).toUpperCase()}`;
      if (l.color && !map.has(key)) map.set(key, l.color);
    }
    return map;
  };

  const colorOf = (code: unknown, agencyId = 'mataro'): string => {
    const upper = String(code).toUpperCase();
    let color = byKey().get(`${agencyId || 'mataro'}:${upper}`);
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
