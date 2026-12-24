/** The saved theme and language, or what the browser asks for. No framework: used before the first paint. */

import { parsePagePath } from './address';

export type Theme = 'light' | 'dark';
export type Lang = 'ca' | 'es' | 'en';

export const THEME_STORAGE_KEY = 'arribo_theme';
export const LEGACY_THEME_KEYS = ['bad_amb_theme', 'transit-theme'];
export const LANG_STORAGE_KEY = 'arribo_lang';

export const isTheme = (value: unknown): value is Theme => value === 'light' || value === 'dark';
export const isLang = (value: unknown): value is Lang => value === 'ca' || value === 'es' || value === 'en';

export const readChoice = (key: string): string | null => {
  try { return window.localStorage.getItem(key); } catch { return null; }
};
export const writeChoice = (key: string, value: string | null): void => {
  try {
    if (value === null) window.localStorage.removeItem(key);
    else window.localStorage.setItem(key, value);
  } catch { /* storage unavailable: this page only */ }
};
export const mediaMatches = (query: string): boolean => {
  try { return Boolean(window.matchMedia?.(query).matches); } catch { return false; }
};

/** The saved choice (migrating the two old keys), else the system preference. */
export function getStoredTheme(): Theme {
  const stored = readChoice(THEME_STORAGE_KEY);
  if (isTheme(stored)) return stored;
  for (const key of LEGACY_THEME_KEYS) {
    const legacy = readChoice(key);
    if (isTheme(legacy)) {
      writeChoice(THEME_STORAGE_KEY, legacy);
      return legacy;
    }
  }
  return mediaMatches('(prefers-color-scheme: light)') ? 'light' : 'dark';
}

export function initialLang(): Lang {
  // The pages of lines, stops and towns have an address in each language.
  const page = typeof location === 'undefined' ? null : parsePagePath(location.pathname || '/');
  if (page) return page.lang;
  const saved = readChoice(LANG_STORAGE_KEY);
  if (isLang(saved)) return saved;
  const nav = typeof navigator === 'undefined' ? undefined : navigator;
  const candidates = nav?.languages?.length ? nav.languages : [nav?.language ?? ''];
  for (const candidate of candidates) {
    const base = String(candidate || '').toLowerCase().split(/[-_]/)[0];
    if (isLang(base)) return base;
  }
  return 'ca';
}
