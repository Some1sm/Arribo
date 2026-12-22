import { flush } from 'solid-js';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  currentTheme, followSystemTheme, getStoredTheme, initSettings, nerdMode, prefersReducedMotion, reducedMotion, setTheme,
  toggleNerdMode, toggleReducedMotion, toggleTheme,
} from '../src/shared/settings';

const html = document.documentElement;
const listeners = new Map<string, (e: { matches: boolean }) => void>();
let system = { light: false, reduced: false };

beforeEach(() => {
  localStorage.clear();
  listeners.clear();
  system = { light: false, reduced: false };
  for (const name of ['data-theme', 'data-motion', 'data-nerd-mode']) html.removeAttribute(name);
  vi.stubGlobal('matchMedia', (query: string) => ({
    get matches() {
      return query.includes('light') ? system.light : query.includes('reduced') ? system.reduced : false;
    },
    addEventListener: (_: string, fn: (e: { matches: boolean }) => void) => listeners.set(query, fn),
    removeEventListener: () => listeners.delete(query),
  }));
});

describe('theme', () => {
  it('follows the system until the user chooses', () => {
    expect(getStoredTheme()).toBe('dark');
    system.light = true;
    expect(getStoredTheme()).toBe('light');
  });

  it('migrates the two old keys and writes all three', () => {
    localStorage.setItem('transit-theme', 'light');
    expect(getStoredTheme()).toBe('light');
    expect(localStorage.getItem('arribo_theme')).toBe('light');
    setTheme('dark');
    for (const key of ['arribo_theme', 'bad_amb_theme', 'transit-theme']) expect(localStorage.getItem(key)).toBe('dark');
    expect(toggleTheme()).toBe('light');
    expect(currentTheme()).toBe('light');
    expect(html.getAttribute('data-theme')).toBe('light');
  });

  it('follows system changes only without a saved choice', () => {
    initSettings();
    const stop = followSystemTheme();
    listeners.get('(prefers-color-scheme: dark)')!({ matches: false });
    expect(html.getAttribute('data-theme')).toBe('light');
    setTheme('dark');
    listeners.get('(prefers-color-scheme: dark)')!({ matches: false });
    expect(html.getAttribute('data-theme')).toBe('dark');
    stop();
  });
});

describe('reduced motion and nerd mode', () => {
  it('stores the choice and marks <html>', () => {
    initSettings();
    expect(prefersReducedMotion()).toBe(false);
    toggleReducedMotion();
    flush();
    expect(html.getAttribute('data-motion')).toBe('reduced');
    expect(localStorage.getItem('arribo_motion')).toBe('reduced');
    expect(reducedMotion()).toBe(true);
    toggleReducedMotion();
    expect(localStorage.getItem('arribo_motion')).toBeNull();
    toggleNerdMode();
    flush();
    expect([localStorage.getItem('arribo_nerd_mode'), html.getAttribute('data-nerd-mode'), nerdMode()]).toEqual(['on', 'on', true]);
    toggleNerdMode();
    expect(html.hasAttribute('data-nerd-mode')).toBe(false);
  });

  it('honours the system preference without a saved choice', () => {
    system.reduced = true;
    initSettings();
    flush();
    expect(prefersReducedMotion()).toBe(true);
    expect(reducedMotion()).toBe(true);
    expect(html.hasAttribute('data-motion')).toBe(false);
  });
});
