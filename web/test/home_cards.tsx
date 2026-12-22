/** The server, the helpers and the three cards the stops, timetable and track suites drive. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, vi } from 'vitest';
import { ScheduleCard } from '../src/pages/home/line/schedule/ScheduleCard';
import { setStopsMode } from '../src/pages/home/line/stops/mode';
import { StopsCard } from '../src/pages/home/line/stops/StopsCard';
import { TrackSection } from '../src/pages/home/line/track/TrackSection';
import { closeStop } from '../src/pages/home/state/dialogs';
import * as line from '../src/pages/home/state/line';
import { connectLineMap } from '../src/pages/home/state/lineMap';
import { openLine } from '../src/pages/home/state/route';
import type { LineMap } from '../src/map/types';
import { clearSharedCache } from '../src/shared/api/client';
import type { LineData, LineStop, Vehicle } from '../src/shared/api/line';
import type { LineSchedule } from '../src/shared/api/schedule';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { reply, until } from './helpers';

export const $ = <T extends HTMLElement = HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
export const $$ = <T extends HTMLElement = HTMLElement>(selector: string) => [...document.querySelectorAll<T>(selector)];
export const text = (selector: string) => $(selector)?.textContent ?? '';
export const click = (target: string | Element) => {
  (typeof target === 'string' ? $(target) : target).dispatchEvent(new MouseEvent('click', { bubbles: true }));
  flush();
};
export const type = (value: string) => {
  const input = $<HTMLInputElement>('#stop-search-input');
  input.value = value;
  input.dispatchEvent(new InputEvent('input', { bubbles: true }));
  flush();
};
export const change = (selector: string, value: string) => {
  const select = $<HTMLSelectElement>(selector);
  select.value = value;
  select.dispatchEvent(new Event('change', { bubbles: true }));
  flush();
};
export async function settle(): Promise<void> {
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
  flush();
}

// About 500 m apart along the meridian.
export const stop = (n: number, extra: Partial<LineStop> = {}): LineStop => ({ id: `S${n}`, name: `Parada ${n}`, seq: n, lat: 41.5 + n * 0.0045, lon: 2.4, ...extra });
export const STOPS = [stop(1), stop(2), stop(3), stop(4), stop(5)];
export const near = (n: number, metres = 10) => 41.5 + n * 0.0045 + metres / 111320;
export const bus = (id: string, extra: Partial<Vehicle> = {}): Vehicle => ({ vehicleId: id, lat: near(1), lon: 2.4, isRealTime: true, ...extra });

/** What the stubbed server answers, and what it was asked. */
export const server = { data: undefined as unknown as LineData, schedule: null as LineSchedule | null, requests: [] as string[], lineId: '' };
let lines = 40;
let cleanup: Array<() => void> = [];
let unmount: (() => void) | undefined;

export function fakeMap() {
  const map = {
    showLine: vi.fn(), setVehicles: vi.fn(), selectVehicle: vi.fn(), showTrail: vi.fn(), clearTrail: vi.fn(), focusStop: vi.fn(),
    fitRoute: vi.fn(), setTraffic: vi.fn(), clear: vi.fn(), setTheme: vi.fn(), refreshSize: vi.fn(), destroy: vi.fn(),
  } satisfies LineMap;
  cleanup.push(connectLineMap(map));
  return map;
}

/** Opens a line that was never opened before, with the three cards on it. */
export async function open(lineData: LineData, dir = '0', id = String(++lines)): Promise<void> {
  unmount?.();
  document.body.innerHTML = '';
  server.lineId = id;
  server.data = lineData;
  openLine(server.lineId, dir);
  line.showLine();
  unmount = render(() => (
    <div class="explorer-grid" id="view-explorer-grid">
      <StopsCard />
      <ScheduleCard />
      <TrackSection />
    </div>
  ), document.body);
  await until(() => !line.loadingLine() && Boolean(line.lineViewNow()));
  await settle();
}
/** The next answer of the same line. */
export async function refresh(next: LineData): Promise<void> {
  server.data = next;
  await line.refresh();
  await settle();
}

/** Call once in every test file. */
export function useHomeCards(): void {
  beforeEach(async () => {
    localStorage.clear();
    document.body.innerHTML = '';
    clearSharedCache();
    server.schedule = null;
    server.requests = [];
    Element.prototype.scrollIntoView = vi.fn();
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      server.requests.push(String(url));
      if (url.includes('/schedule')) return server.schedule ? reply({ success: true, data: server.schedule }) : reply({ success: false }, 404);
      if (url.includes('target-eta') || url.includes('/trail')) return reply({ success: false });
      if (url.startsWith('/api/line/')) return reply({ success: true, data: server.data });
      return reply({});
    }));
    await initI18n([commonNs, mainNs]);
    await setLang('ca');
    setStopsMode('schematic');
    cleanup.push(line.startLine());
    flush();
  });
  afterEach(() => {
    unmount?.();
    unmount = undefined;
    for (const stopIt of cleanup.reverse()) stopIt();
    cleanup = [];
    closeStop();
    flush();
  });
}

export const chipsIn = (selector: string) => $$(`${selector} .schematic-bus-chip`).map((c) => c.dataset['vehicleId']);
export const docked = (i: number, dir = '0') => `.schematic-docked-buses-container[data-dir-id="${dir}"][data-stop-idx="${i}"]`;
export const segment = (i: number, dir = '0') => `.schematic-segment-buses[data-dir-id="${dir}"][data-stop-idx="${i}"]`;
