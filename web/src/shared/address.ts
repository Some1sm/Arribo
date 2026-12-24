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

/**
 * The pages the server writes, by the beginning of their address in Catalan, Spanish and English.
 * The server holds the same table (pageWords in app/pagetext.go).
 */
export const PAGE_WORDS = {
  line: ['/linia/', '/es/linea/', '/en/line/'],
  stop: ['/parada/', '/es/parada/', '/en/stop/'],
  town: ['/poble/', '/es/pueblo/', '/en/town/'],
  towns: ['/pobles', '/es/pueblos', '/en/towns'],
} as const;
export const PAGE_LANGS = ['ca', 'es', 'en'] as const;

export type PageKind = keyof typeof PAGE_WORDS;
export interface PageAddress {
  kind: PageKind;
  /** "moventis/c-10"; '' for the list of towns. */
  slug: string;
  lang: (typeof PAGE_LANGS)[number];
}

export const pagePath = (kind: PageKind, slug: string, lang: PageAddress['lang']): string => PAGE_WORDS[kind][PAGE_LANGS.indexOf(lang)] + slug;

/** Which of the server's pages an address is of; null for any other. */
export function parsePagePath(pathname: string): PageAddress | null {
  const path = pathname.toLowerCase().replace(/\/+$/, '');
  for (const kind of Object.keys(PAGE_WORDS) as PageKind[]) {
    for (const [i, start] of PAGE_WORDS[kind].entries()) {
      const slug = path.slice(start.length);
      if (kind === 'towns' ? path === start : path.startsWith(start) && slug) return { kind, slug, lang: PAGE_LANGS[i]! };
    }
  }
  return null;
}

/** The line the server wrote this page for, as the catalogue has it (`<html data-line>`). */
export function servedLine<T = { id: string; lineRef?: string }>(): T | null {
  try {
    return JSON.parse(document.documentElement.dataset.line || 'null') as T | null;
  } catch {
    return null;
  }
}
