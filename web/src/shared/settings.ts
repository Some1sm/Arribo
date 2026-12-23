/** Theme, reduced motion and nerd mode: saved choices, mirrored as attributes of <html>. */
import { createSignal } from 'solid-js';
import { getStoredTheme, isTheme, LEGACY_THEME_KEYS, mediaMatches as matches, readChoice as read, THEME_STORAGE_KEY, writeChoice as write, type Theme } from './preferences';

export { getStoredTheme, THEME_STORAGE_KEY, type Theme };
export const MOTION_STORAGE_KEY = 'arribo_motion';
export const NERD_STORAGE_KEY = 'arribo_nerd_mode';
const REDUCED_QUERY = '(prefers-reduced-motion: reduce)';

const root = () => document.documentElement;

export function getStoredMotion(): 'reduced' | 'default' | null {
  const stored = read(MOTION_STORAGE_KEY);
  return stored === 'reduced' || stored === 'default' ? stored : null;
}

export function getStoredNerdMode(): boolean {
  return read(NERD_STORAGE_KEY) === 'on';
}

const [themeValue, setThemeSignal] = createSignal<Theme>('dark');
const [reducedChoice, setReducedChoice] = createSignal(false);
const [systemReduced, setSystemReduced] = createSignal(false);
const [nerdValue, setNerdSignal] = createSignal(false);

/** Reactive reads. The map layer subscribes to these to restyle in place. */
export const theme = themeValue;
export const nerdMode = nerdValue;
/** The user's own switch or the system's preference. */
export const reducedMotion = () => reducedChoice() || systemReduced();

/** For code outside the reactive graph (animations, map moves). */
export function prefersReducedMotion(): boolean {
  return root().getAttribute('data-motion') === 'reduced' || matches(REDUCED_QUERY);
}

export function currentTheme(): Theme {
  return root().getAttribute('data-theme') === 'light' ? 'light' : 'dark';
}

let themeChange = 0;

function applyTheme(next: Theme): void {
  if (root().getAttribute('data-theme') !== next) {
    // No fades until the new colours have been painted (core/motion.css).
    root().setAttribute('data-theme-change', '');
    const mine = ++themeChange;
    setTimeout(() => { if (mine === themeChange) root().removeAttribute('data-theme-change'); }, 250);
  }
  root().setAttribute('data-theme', next);
  setThemeSignal(next);
}

export function setTheme(next: Theme): void {
  if (!isTheme(next)) return;
  write(THEME_STORAGE_KEY, next);
  for (const key of LEGACY_THEME_KEYS) write(key, next);
  applyTheme(next);
}

export function toggleTheme(): Theme {
  const next = currentTheme() === 'light' ? 'dark' : 'light';
  setTheme(next);
  return next;
}

function applyMotion(reduced: boolean): void {
  if (reduced) root().setAttribute('data-motion', 'reduced');
  else root().removeAttribute('data-motion');
  setReducedChoice(reduced);
}

export function setReducedMotion(reduced: boolean): void {
  write(MOTION_STORAGE_KEY, reduced ? 'reduced' : null);
  applyMotion(reduced);
}

export function toggleReducedMotion(): void {
  setReducedMotion(root().getAttribute('data-motion') !== 'reduced');
}

function applyNerd(on: boolean): void {
  if (on) root().setAttribute('data-nerd-mode', 'on');
  else root().removeAttribute('data-nerd-mode');
  setNerdSignal(on);
}

export function setNerdMode(on: boolean): void {
  write(NERD_STORAGE_KEY, on ? 'on' : null);
  applyNerd(on);
}

export function toggleNerdMode(): void {
  setNerdMode(root().getAttribute('data-nerd-mode') !== 'on');
}

let motionQueryBound = false;

/** Applies the saved choices to <html>. Call once when a page starts. */
export function initSettings(): void {
  applyTheme(getStoredTheme());
  applyMotion(getStoredMotion() === 'reduced');
  applyNerd(getStoredNerdMode());
  setSystemReduced(matches(REDUCED_QUERY));
  if (motionQueryBound) return;
  try {
    const query = window.matchMedia?.(REDUCED_QUERY);
    query?.addEventListener('change', () => setSystemReduced(query.matches));
    motionQueryBound = Boolean(query);
  } catch { /* old engines: the value read at start stays */ }
}

/** Follow the system's light/dark while the user has chosen neither (the home page). Returns the unsubscribe. */
export function followSystemTheme(): () => void {
  const query = window.matchMedia?.('(prefers-color-scheme: dark)');
  if (!query) return () => {};
  const onChange = (e: MediaQueryListEvent) => {
    if (!isTheme(read(THEME_STORAGE_KEY)) && !isTheme(read('bad_amb_theme'))) applyTheme(e.matches ? 'dark' : 'light');
  };
  query.addEventListener('change', onChange);
  return () => query.removeEventListener('change', onChange);
}
