/** Fixtures and a mount for the landing page suites. */
import { render } from '@solidjs/web';
import type { JSX } from '@solidjs/web';
import { flush } from 'solid-js';
import { vi } from 'vitest';
import { restoreCatalog } from '../src/pages/home/state/catalog';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { initSettings } from '../src/shared/settings';

export const $ = <T extends HTMLElement = HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
export const $$ = <T extends HTMLElement = HTMLElement>(selector: string) => [...document.querySelectorAll<T>(selector)];

const town = [1, 2, 3, 4, 5, 6, 7, 8].map((n) => ({ id: String(n), code: `L${n}`, name: `Línia ${n}`, agencyId: 'mataro', agency: 'Mataró Bus', directions: [{ dirId: '0', name: 'A' }] }));
const rail = Array.from({ length: 30 }, (_, i) => ({
  id: `fgc:S${i + 1}`, lineRef: `fgc:S${i + 1}`, code: `S${i + 1}`, name: i === 29 ? 'Terrassa Estació del Nord' : `Ramal ${i + 1}`,
  agencyId: 'fgc', agency: 'FGC', mode: 'rail', openable: true, trackable: false, color: '#00558b',
}));
const bus = ['tmb', 'amb', 'reus'].map((op) => ({ id: `${op}:1`, lineRef: `${op}:1`, code: '1', name: `${op} u`, agencyId: op, agency: op.toUpperCase(), mode: 'bus', openable: true, trackable: false }));

export const LINES = [...town, ...rail, ...bus];
export const OPERATORS = [
  { id: 'mataro', name: 'Mataró Bus', mode: 'bus' }, { id: 'fgc', name: 'FGC', mode: 'rail' },
  { id: 'tmb', name: 'TMB' }, { id: 'amb', name: 'AMB' }, { id: 'reus', name: 'Reus' },
];

export function useCatalog(lines: unknown[] = LINES, operators: unknown[] = OPERATORS): void {
  localStorage.setItem('arribo_lines_cache', JSON.stringify(lines));
  localStorage.setItem('arribo_operators_cache', JSON.stringify(operators));
  restoreCatalog();
  flush();
}

export async function prepare(): Promise<void> {
  localStorage.clear();
  document.body.innerHTML = '';
  window.history.replaceState(null, '', '/');
  initSettings();
  await initI18n([commonNs, mainNs]);
  await setLang('ca');
}

const disposers: (() => void)[] = [];
export function mount(view: () => JSX.Element): () => void {
  const host = document.body.appendChild(document.createElement('div'));
  const dispose = render(view, host);
  flush();
  const unmount = () => {
    dispose();
    host.remove();
  };
  disposers.push(unmount);
  return unmount;
}
export function unmountAll(): void {
  for (const dispose of disposers.splice(0).reverse()) dispose();
  flush();
}

export const fakeTimers = () => vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
/** Lets timers, promises and the graph catch up. */
export async function pass(ms = 0): Promise<void> {
  await vi.advanceTimersByTimeAsync(ms);
  flush();
}

export function click(element: Element): void {
  (element as HTMLElement).click();
  flush();
}
export function type(input: HTMLInputElement, value: string): void {
  input.value = value;
  input.dispatchEvent(new Event('input', { bubbles: true }));
  flush();
}
