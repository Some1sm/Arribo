/**
 * Runs in <head> before the first paint, as a classic script of its own (the CSP allows no
 * inline code): the theme, the files the page is about to ask for, and, for the address of a
 * line, a page that does not show the landing first. Keep it tiny: it blocks the first paint.
 */
import { HOME_WORDS, LINE_PARAMS } from '../shared/address';

export interface BootFiles {
  /** Built files per language and namespace. */
  locales: Partial<Record<string, Partial<Record<string, string>>>>;
  /** What each view loads on demand and always needs: its map, and the line view itself. */
  views: Partial<Record<string, readonly string[]>>;
}

export const BOOT_LINE_CLASS = 'boot-line';

/** The address asks for something other than the landing page. */
export function namesLine(hash: string, search: string): boolean {
  const word = (hash.replace(/^#/, '').split(/[?&]/)[0] ?? '').toLowerCase().trim();
  if (word) return !HOME_WORDS.has(word);
  const params = new URLSearchParams(search);
  return LINE_PARAMS.some((name) => params.get(name));
}

function preload(href: string): void {
  const link = document.createElement('link');
  if (href.endsWith('.css')) {
    link.rel = 'preload';
    link.as = 'style';
  } else {
    link.rel = 'modulepreload';
  }
  // As Vite's own preloads: the same file must not be fetched twice.
  link.crossOrigin = '';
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

export function boot(files: BootFiles, page: string, namespaces: readonly string[], theme: string, lang: string): void {
  document.documentElement.setAttribute('data-theme', theme);
  for (const ns of namespaces) {
    const file = files.locales[lang]?.[ns];
    if (file) preload(file);
  }
  const line = page === 'index' && namesLine(location.hash, location.search);
  if (line) document.documentElement.classList.add(BOOT_LINE_CLASS);
  files.views[line ? 'line' : page]?.forEach(preload);
  if (page === 'index') preloadAnswer('/api/lines');
}
