/**
 * Finding and grouping lines. Every line's folded keys are made once; a search then only
 * compares strings, so it stays quick with thousands of lines.
 */
import type { CatalogLine } from '../../../shared/api/lines';
import { t } from '../../../shared/i18n/runtime';
import { NO_CODE } from '../../../shared/lineCode';
import type { CatalogOperator } from '../state/catalog';

export const foldSearchText = (s: unknown): string =>
  String(s || '').normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();

interface Keys {
  code: string;
  codeCompact: string;
  id: string;
  idCompact: string;
  name: string;
  agency: string;
}

const cache = new WeakMap<CatalogLine, Keys>();
const compact = (s: string) => s.replace(/[^a-z0-9]/g, '');

export function searchKeys(line: CatalogLine): Keys {
  let keys = cache.get(line);
  if (!keys) {
    // A line without a public code is found by its own number, not by the word shown for it.
    const code = foldSearchText(line.code && line.code !== NO_CODE ? line.code : String(line.id));
    const id = foldSearchText(line.id == null ? '' : String(line.id));
    keys = { code, codeCompact: compact(code), id, idCompact: compact(id), name: foldSearchText(line.name), agency: foldSearchText(line.groupName ? `${line.agency} ${line.groupName}` : line.agency) };
    cache.set(line, keys);
  }
  return keys;
}

export interface LineMatcher {
  /** The query, trimmed and folded. */
  q: string;
  matches: (line: CatalogLine) => boolean;
}

export function lineMatcher(rawQuery: string): LineMatcher {
  const q = foldSearchText(rawQuery.trim());
  const qCompact = compact(q);
  const raw = q ? q.split(/\s+/).filter(Boolean) : [];
  const words = raw.filter((w) => w !== 'linia' && w !== 'linea' && w !== 'line');
  const tokens = (words.length ? words : raw).map((t) => ({ t, tc: compact(t), codeLike: /^[a-z]{0,2}\d+[a-z]?$/.test(compact(t)) }));
  const tokenMatch = (k: Keys, { t, tc, codeLike }: (typeof tokens)[number]) => {
    if (k.code === t || (tc && (k.codeCompact === tc || k.id === t || k.idCompact === tc || (tc.length === 1 && k.codeCompact === `l${tc}`)))) return true;
    return !codeLike && (k.code.includes(t) || (tc !== '' && k.codeCompact.includes(tc)) || k.name.includes(t) || k.agency.includes(t));
  };
  return {
    q,
    matches: (line) => {
      if (!q) return true;
      const k = searchKeys(line);
      return k.code.includes(q) || (qCompact !== '' && k.codeCompact.includes(qCompact)) || k.name.includes(q) || k.agency.includes(q)
        || `linia ${k.code}`.includes(q) || (tokens.length > 1 && tokens.every((token) => tokenMatch(k, token)));
    },
  };
}

/** One group per operator, in catalogue order. */
export function linesByOperator(lines: readonly CatalogLine[], operators: readonly CatalogOperator[]): { op: CatalogOperator; lines: CatalogLine[] }[] {
  if (!lines.length) return [];
  const buckets = new Map<string, CatalogLine[]>();
  for (const l of lines) {
    const id = l.agencyId || 'mataro';
    const bucket = buckets.get(id);
    if (bucket) bucket.push(l);
    else buckets.set(id, [l]);
  }
  return operators.flatMap((op) => {
    const bucket = buckets.get(op.id);
    return bucket ? [{ op, lines: bucket }] : [];
  });
}

export const modeOf = (l: CatalogLine): string => l.mode || (l.agencyId === 'renfe_rodalies' || l.agencyId === 'fgc' ? 'rail' : 'bus');

/** The server names the kind of line in Catalan; the visitor reads it in their language. */
export function modeText(mode: string | undefined): string {
  switch (String(mode ?? '').toLowerCase()) {
    case 'tren': case 'rail': return t('common.train');
    case 'tramvia': case 'tram': return t('trainPopup.tram');
    default: return mode ?? '';
  }
}

export const directionsText = (n: number): string => t(n === 1 ? 'common.directionsOne' : 'common.directions', { n });
