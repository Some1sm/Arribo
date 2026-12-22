/** Renders /plan with a stubbed server and a recording map in place of Leaflet. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { vi } from 'vitest';
import * as plan from '../src/pages/plan/Page';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { initSettings } from '../src/shared/settings';
import type { Itinerary, PlanResponse } from '../src/shared/api/plan';
import { reply } from './helpers';

export const map = {
  render: vi.fn(), clear: vi.fn(), resized: vi.fn(), panTo: vi.fn(), setPickMarker: vi.fn(), clearPickMarkers: vi.fn(),
  setPicking: vi.fn(), setTheme: vi.fn(), relabel: vi.fn(), destroy: vi.fn(),
};
export const mapOptions: { onClick?: (lat: number, lon: number) => void } = {};
export const mapModule = {
  createItineraryMap: vi.fn((_element: HTMLElement, options: { onClick: (lat: number, lon: number) => void }) => {
    mapOptions.onClick = options.onClick;
    return map;
  }),
};

export const itinerary = (over: Partial<Itinerary> = {}): Itinerary => ({
  id: 'itin-1',
  type: 'direct',
  totalDurationMins: 20,
  isRealTime: true,
  legs: [{
    lineCode: 'L1', lineColor: '#ff00ff', destination: 'Hospital', departureTime: '10:05', isRealTime: true, stopsCount: 3,
    travelTimeMins: 12, fromStop: { id: 'S1', name: 'Rodalies', lat: 41.53, lon: 2.44 }, toStop: { id: 'S2', name: 'Hospital', lat: 41.55, lon: 2.45 },
  }],
  ...over,
});

export const found = (...itineraries: Itinerary[]): PlanResponse => ({
  success: true,
  originStop: { name: 'Rodalies' },
  destStop: { name: 'Hospital' },
  itineraries: itineraries.length ? itineraries : [itinerary()],
});

/** A request that never answers: it only fails when aborted, as fetch does. */
export const hang = (init?: RequestInit) => new Promise<Response>((_, reject) => {
  init?.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
});

export type Answer = (url: string, init?: RequestInit) => Response | Promise<Response>;

export const $ = <T extends HTMLElement = HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
export const $$ = (selector: string) => [...document.querySelectorAll<HTMLElement>(selector)];
export const origin = () => $<HTMLInputElement>('#page-planner-origin');
export const dest = () => $<HTMLInputElement>('#page-planner-dest');
export const announced = () => `${$('#arribo-live-polite')?.textContent ?? ''}|${$('#arribo-live-assertive')?.textContent ?? ''}`;

/** Lets promises, due timers and the map's dynamic import run, then applies the state. */
export async function settle(ms = 0): Promise<void> {
  await vi.advanceTimersByTimeAsync(ms);
  await vi.dynamicImportSettled();
  for (let i = 0; i < 4; i++) await vi.advanceTimersByTimeAsync(0);
  flush();
}

export function click(selector: string | Element): void {
  (typeof selector === 'string' ? $(selector) : (selector as HTMLElement)).click();
  flush();
}

export function type(input: HTMLInputElement, value: string): void {
  input.value = value;
  input.dispatchEvent(new Event('input', { bubbles: true }));
  flush();
}

export function press(target: EventTarget, key: string): void {
  target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
  flush();
}

let dispose: (() => void) | undefined;

export function close(): void {
  dispose?.();
  dispose = undefined;
  flush();
  document.body.innerHTML = '';
}

export async function openPlan({ search = '', width = 1280, lang = 'en' as 'en' | 'ca', answer = (() => reply(found())) as Answer } = {}) {
  vi.useRealTimers();
  close();
  vi.stubGlobal('innerWidth', width);
  window.history.replaceState({}, '', `/plan${search}`);
  const fetch = vi.fn((url: string, init?: RequestInit) => Promise.resolve(answer(url, init)));
  vi.stubGlobal('fetch', fetch);
  initSettings();
  await initI18n(plan.namespaces);
  await setLang(lang);
  vi.useFakeTimers();
  dispose = render(() => <plan.default />, document.body);
  await settle();
  const plans = () => fetch.mock.calls.filter(([url]) => url.startsWith('/api/mataro/plan'));
  return { fetch, plans };
}

/** Both ends filled, then the search button. */
export async function searchFor(from = 'Rodalies', to = 'Hospital'): Promise<void> {
  origin().value = from;
  dest().value = to;
  click('#btn-page-planner-search');
  await settle();
}

export function reset(): void {
  localStorage.clear();
  sessionStorage.clear();
  for (const value of Object.values(map)) value.mockClear();
}
