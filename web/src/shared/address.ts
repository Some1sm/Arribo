/** What the address of the home page may say, shared with the script that runs before the first paint. */

/** `#home` and its synonyms: the landing page. */
export const HOME_WORDS: ReadonlySet<string> = new Set(['', 'home', 'inici', 'lines', 'linies', 'totes', 'index']);
/** `?line=3`. */
export const LINE_PARAMS = ['line', 'lineId', 'linia'] as const;
/** localStorage: the stop chosen for each line, by `line_direction`. */
export const TARGETS_KEY = 'bad_amb_target_stops';
/** The direction a line opens in when nobody names one. */
export const FIRST_DIRECTION = '1';

/**
 * The line a link names in full (`#l3`, `#lfgc:L6?dir=0`): what it will ask is known before the
 * catalogue is. Null for any other address.
 */
export function plainLine(hash: string): { line: string; direction: string; town: boolean } | null {
  const [, name = '', rest = ''] = /^#l([1-8]|[a-z_]+:[^:?&]+)(?:[?&](.*))?$/i.exec(hash) ?? [];
  if (!name) return null;
  const params = new URLSearchParams(rest);
  try {
    return { line: decodeURIComponent(name), direction: params.get('dir') || params.get('direction') || FIRST_DIRECTION, town: name.length === 1 };
  } catch {
    return null;
  }
}
