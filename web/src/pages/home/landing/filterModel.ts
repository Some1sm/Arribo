/** The chips of the landing page: what can be chosen for a catalogue and a current choice. */
import type { CatalogLine } from '../../../shared/api/lines';
import { t } from '../../../shared/i18n/runtime';
import type { Catalog } from '../state/catalog';
import { modeOf } from './lineSearch';

export interface Chip {
  value: string;
  label: string;
  title?: string;
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
const MODES = [['rail', 'filter.modeRail'], ['metro', 'filter.modeMetro'], ['tram', 'filter.modeTram'], ['bus', 'filter.modeBus']] as const;
const valueOf = (l: CatalogLine) => String(l.lineRef || l.id);

/** 'all', 'mode:x' and 'op:x' as they are; a line becomes its operator. */
export function filterOperatorKey(filter: string): string {
  if (filter === 'all' || filter.startsWith('mode:') || filter.startsWith('op:')) return filter;
  const colon = filter.indexOf(':');
  return colon > 0 ? `op:${filter.slice(0, colon)}` : 'op:mataro';
}

/** All, the modes and the operators. Reactive (labels). */
export function mainChips(catalog: Catalog): Chip[] {
  const lines = catalog.picker;
  const operators = catalog.operators.filter((o) => lines.some((l) => (l.agencyId || 'mataro') === o.id));
  return [
    { value: 'all', label: t('filter.allLines', { n: lines.length }) },
    ...MODES.filter(([mode]) => lines.some((l) => modeOf(l) === mode)).map(([mode, key]) => ({ value: `mode:${mode}`, label: t(key) })),
    ...(operators.length > 1 ? operators.map((o) => ({ value: `op:${o.id}`, label: o.shortName || o.name })) : []),
  ];
}

/** The lines shown under the chips: those of the chosen operator or mode. */
export function lineChips(catalog: Catalog, filter: string): Chip[] {
  const lines = catalog.picker;
  const several = catalog.operators.filter((o) => lines.some((l) => (l.agencyId || 'mataro') === o.id)).length > 1;
  let chosen: readonly CatalogLine[] = [];
  if (!several) chosen = lines;
  else if (filter.startsWith('mode:')) {
    const mode = filter.slice(5);
    // Buses are too many to list.
    if (mode !== 'bus') chosen = lines.filter((l) => modeOf(l) === mode);
  } else {
    const line = filter.startsWith('op:') ? undefined : lines.find((l) => valueOf(l) === filter);
    const operator = filter.startsWith('op:') ? filter.slice(3) : line ? line.agencyId || 'mataro' : null;
    if (operator) chosen = lines.filter((l) => (l.agencyId || 'mataro') === operator);
  }
  return chosen
    .map((l) => ({ value: valueOf(l), label: l.code || String(l.id), title: l.name || l.code || String(l.id) }))
    .sort((a, b) => collator.compare(a.label, b.label));
}
