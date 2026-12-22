/** The operators and lines the filter dialog offers, and which of them a search keeps. */
import type { Catalog } from '../../state/catalog';
import { MAX_ONLY_LINES } from './filterStore';

export interface OperatorOption {
  id: string;
  name: string;
}

export interface LineOption {
  key: string;
  code: string;
  name: string;
  agency: string;
}

export interface FilterOptions {
  operators: OperatorOption[];
  lines: LineOption[];
}

const collator = new Intl.Collator(undefined, { numeric: true });

export function filterOptions(catalog: Catalog): FilterOptions {
  const operators = new Map<string, string>();
  for (const o of catalog.operators) {
    if (o.id && !operators.has(String(o.id))) operators.set(String(o.id), o.shortName || o.name || String(o.id));
  }
  const lines: LineOption[] = [];
  const seen = new Set<string>();
  for (const l of [...catalog.available, ...(catalog.all ?? [])]) {
    const agencyId = String(l.agencyId || 'mataro');
    if (!operators.has(agencyId)) operators.set(agencyId, String(l.groupName || l.agency || agencyId));
    const code = String(l.code || (l.id ? `L${l.id}` : '')).trim();
    if (!code) continue;
    const key = l.lineRef ? String(l.lineRef) : `${agencyId}:${code.toUpperCase()}`;
    if (seen.has(key)) continue;
    seen.add(key);
    lines.push({ key, code, name: String(l.name || ''), agency: String(l.agency || operators.get(agencyId) || agencyId) });
  }
  lines.sort((a, b) => collator.compare(a.code, b.code));
  return { operators: [...operators].map(([id, name]) => ({ id, name })), lines };
}

const has = (query: string, ...values: string[]) => values.some((v) => v.toLowerCase().includes(query));

export function matchingOperators(options: FilterOptions, query: string): OperatorOption[] {
  return query ? options.operators.filter((o) => has(query, o.name, o.id)) : options.operators;
}

/** The chosen lines first, then what the search finds; 30 at most. None without either. */
export function matchingLines(options: FilterOptions, query: string, chosen: readonly string[]): LineOption[] {
  if (!query && !chosen.length) return [];
  const picked = new Set(chosen);
  const selected: LineOption[] = [];
  const found: LineOption[] = [];
  for (const line of options.lines) {
    if (picked.has(line.key)) selected.push(line);
    else if (query && found.length < MAX_ONLY_LINES && has(query, line.code, line.name, line.agency, line.key)) found.push(line);
  }
  return [...selected, ...found].slice(0, MAX_ONLY_LINES);
}
