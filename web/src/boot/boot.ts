/**
 * Runs in <head> before the first paint, as a classic script of its own (the CSP allows no
 * inline code): the theme, the files the page is about to ask for, and, for the address of a
 * line, a page that does not show the landing first. Keep it tiny: it blocks the first paint.
 */
import { FIRST_DIRECTION, HOME_WORDS, LINE_PARAMS, pagePath, parsePagePath, plainLine, servedLine, TARGETS_KEY } from '../shared/address';
import { renamedHash } from '../shared/lineCodes';
import { isLang, LANG_STORAGE_KEY, readChoice } from '../shared/preferences';

export interface BootFiles {
  /** Built files per language and namespace. */
  locales: Partial<Record<string, Partial<Record<string, string>>>>;
  /** What each view loads on demand and always needs: its map, and the line view itself. */
  views: Partial<Record<string, readonly string[]>>;
  /** Of the maps that come after something more urgent. */
  maps: Partial<Record<string, readonly string[]>>;
}

export const BOOT_LINE_CLASS = 'boot-line';

/** The address asks for something other than the landing page. */
export function namesLine(hash: string, search: string, pathname = '/'): boolean {
  if (parsePagePath(pathname)?.kind === 'line') return true;
  const word = (hash.replace(/^#/, '').split(/[?&]/)[0] ?? '').toLowerCase().trim();
  if (word) return !HOME_WORDS.has(word);
  const params = new URLSearchParams(search);
  return LINE_PARAMS.some((name) => params.get(name));
}

/**
 * A page of the server in another language than the one the visitor chose here: to theirs. The
 * address stays out of the history. True when the page is on its way.
 */
export function toOwnLanguage(place: Pick<Location, 'pathname' | 'search' | 'hash' | 'replace'> = location): boolean {
  const page = parsePagePath(place.pathname);
  const lang = readChoice(LANG_STORAGE_KEY);
  if (!page || !isLang(lang) || lang === page.lang) return false;
  place.replace(pagePath(page.kind, page.slug, lang) + place.search + place.hash);
  return true;
}

/** The line this address opens, when it says so in full or the server did. */
function openedLine(): ReturnType<typeof plainLine> {
  const served = parsePagePath(location.pathname) && servedLine();
  if (!served) return plainLine(location.hash);
  const params = new URLSearchParams(location.search);
  return { line: served.lineRef || served.id, direction: params.get('dir') || params.get('direction') || FIRST_DIRECTION, town: !served.lineRef };
}

function preload(href: string, priority: 'auto' | 'low' = 'auto'): void {
  const link = document.createElement('link');
  if (href.endsWith('.css')) {
    link.rel = 'preload';
    link.as = 'style';
  } else {
    link.rel = 'modulepreload';
  }
  // As Vite's own preloads: the same file must not be fetched twice.
  link.crossOrigin = '';
  if (priority !== 'auto') link.fetchPriority = priority;
  link.href = href;
  document.head.append(link);
}

/** Must match how shared/api/client.ts asks, or the browser asks twice. */
function preloadAnswer(url: string): void {
  const link = document.createElement('link');
  link.rel = 'preload';
  link.as = 'fetch';
  link.crossOrigin = 'anonymous';
  link.href = url;
  document.head.append(link);
}

/**
 * The first requests of a line's address, as state/line.ts makes them. Of the town's lines all is
 * known: their arrivals do not wait for the catalogue, which the page asks for later.
 */
function preloadLine(): void {
  const open = openedLine();
  if (!open) return preloadAnswer('/api/lines');
  const { line, direction, town } = open;
  const path = `/api/line/${encodeURIComponent(line)}`;
  if (town) {
    let stop: unknown;
    try {
      stop = (JSON.parse(localStorage.getItem(TARGETS_KEY) || '{}') as Record<string, unknown> | null)?.[`${line}_${direction}`];
    } catch { /* no saved stop */ }
    preloadAnswer(`${path}/target-eta?direction=${direction}${typeof stop === 'string' && stop ? `&stopId=${encodeURIComponent(stop)}` : ''}`);
  }
  preloadAnswer(`${path}?direction=${direction}`);
  if (!town) preloadAnswer('/api/lines');
}

/** An old link to a line that changed code: rewritten before the page reads the address. */
function followRenamedLine(): void {
  const hash = renamedHash(location.hash);
  if (hash) history.replaceState(history.state, '', hash);
}

export function boot(files: BootFiles, page: string, namespaces: readonly string[], theme: string, lang: string): void {
  document.documentElement.setAttribute('data-theme', theme);
  document.documentElement.classList.add('js');
  for (const ns of namespaces) {
    const file = files.locales[lang]?.[ns];
    if (file) preload(file);
  }
  if (page === 'index') {
    followRenamedLine();
    // Registered before the app's own listeners, so they read the new address.
    window.addEventListener('hashchange', followRenamedLine);
  }
  const line = page === 'index' && namesLine(location.hash, location.search, location.pathname);
  if (line) document.documentElement.classList.add(BOOT_LINE_CLASS);
  if (line) preloadLine();
  const view = line ? 'line' : page;
  files.views[view]?.forEach((file) => preload(file));
  files.maps[view]?.forEach((file) => preload(file, 'low'));
  if (page === 'index' && !line) preloadAnswer('/api/lines');
}
