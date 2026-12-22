/** The real line view: its reorder buttons, the card of a vehicle on the map, and the timeline. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LineMapHandlers } from '../src/map/types';
import { vehiclePopupHtml } from '../src/map/popup';
import LineView from '../src/pages/home/line/LineView';
import { namespaces } from '../src/pages/home/Page';
import * as line from '../src/pages/home/state/line';
import { toggleReorder, stopReordering } from '../src/pages/home/state/reorder';
import { openLine } from '../src/pages/home/state/route';
import { clearSharedCache } from '../src/shared/api/client';
import type { LineData, Vehicle } from '../src/shared/api/line';
import { initI18n, setLang, t } from '../src/shared/i18n/runtime';
import { reply, until } from './helpers';

const map = vi.hoisted(() => ({ handlers: null as LineMapHandlers | null }));
vi.mock('../src/map/lineMap', () => ({
  createLineMap: (_: HTMLElement, options: { handlers: LineMapHandlers }) => {
    map.handlers = options.handlers;
    return {
      showLine() {}, setVehicles() {}, selectVehicle() {}, showTrail() {}, clearTrail() {}, focusStop() {}, fitRoute() {},
      setTraffic() {}, clear() {}, setTheme() {}, refreshSize() {}, destroy() {},
    };
  },
}));

const stops = [1, 2, 3].map((n) => ({ id: `s${n}`, name: `Parada ${n}`, seq: n, lat: 41.5 + n * 0.004, lon: 2.4 }));
const vehicle: Vehicle = { vehicleId: 'B7', lat: 41.504, lon: 2.4, isRealTime: false, isEstimated: true, isGhostVehicle: true, departureTime: '12:30' };
let data: LineData;
let dispose: (() => void) | undefined;
let stop: () => void;

const $ = <T extends HTMLElement = HTMLElement>(s: string) => document.querySelector<T>(s)!;
const $$ = <T extends HTMLElement = HTMLElement>(s: string) => [...document.querySelectorAll<T>(s)];
const settle = async () => {
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
  flush();
};
async function open(id: string, next: LineData): Promise<void> {
  data = next;
  openLine(id, '0');
  line.showLine();
  await until(() => !line.loadingLine() && line.lineViewNow()?.line === id);
  await settle();
}
async function refresh(next: LineData): Promise<void> {
  data = next;
  await line.refresh();
  await settle();
}

beforeAll(async () => {
  Element.prototype.scrollIntoView = vi.fn();
  window.scrollTo = () => {};
  await initI18n(namespaces);
});
beforeEach(async () => {
  localStorage.clear();
  clearSharedCache();
  map.handlers = null;
  document.body.innerHTML = '';
  vi.stubGlobal('fetch', vi.fn(async (url: string) =>
    reply(/^\/api\/line\/[^/?]+\?/.test(url) ? { success: true, data } : { success: false })));
  // One column, as on the small screens the mode is for.
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: q.includes('max-width'), addEventListener() {}, removeEventListener() {} }));
  await setLang('en');
  stop = line.startLine();
  dispose = render(() => <LineView active />, document.body);
});
afterEach(() => {
  dispose?.();
  stopReordering();
  stop();
  flush();
});

describe('reorder buttons of the line cards', () => {
  it('each names its own card, and a move is announced', async () => {
    await open('61', { stops, activeBuses: [] });
    toggleReorder();
    await settle();
    for (const dir of ['up', 'down', 'reset']) {
      const labels = $$(`[data-reorder-dir="${dir}"]`).map((b) => b.getAttribute('aria-label')!);
      expect(labels).toHaveLength(6);
      expect(new Set(labels).size).toBe(6);
    }
    const down = $('[data-workspace-card="target"] [data-reorder-dir="down"]');
    const name = $('[data-workspace-card="target"] .card-reorder-label').textContent!;
    down.click();
    await until(() => Boolean(document.getElementById('arribo-live-polite')?.textContent?.includes(name)));
    expect($('#arribo-live-polite').textContent).toBe(t('line.reorderMoved', { card: name, pos: 2, total: 6 }));
  });
});

describe('the card of a vehicle pressed on the map', () => {
  it('keeps its opened notice through a live update and a language change', async () => {
    await open('62', { stops, activeBuses: [vehicle] });
    await until(() => map.handlers !== null);
    map.handlers!.onVehicle(vehicle, vehiclePopupHtml(vehicle, { isGhost: true, isEst: true, lineCode: '62' }));
    await settle();
    const notice = () => $('#vehicle-modal-body .map-popup-ghost-notice');
    $('#vehicle-modal-body [data-toggle-ghost-notice]').click();
    expect(notice().classList.contains('is-open')).toBe(true);
    await refresh({ stops, activeBuses: [{ ...vehicle, lat: 41.508 }] });
    await setLang('ca');
    await settle();
    expect($('#vehicle-modal-backdrop').classList.contains('active')).toBe(true);
    expect(notice().classList.contains('is-open')).toBe(true);
    expect($('#vehicle-modal-body [data-toggle-ghost-notice]').getAttribute('aria-expanded')).toBe('true');
  });
});

describe('timeline when a refresh returns no stops', () => {
  const steps = () => $$('#corridor-timeline-container .step-name').map((s) => s.textContent);

  it('keeps what it showed of this line, and never shows it for another', async () => {
    await open('63', { stops, activeBuses: [] });
    expect(steps()).toEqual(['Parada 1', 'Parada 2', 'Parada 3']);
    await refresh({ stops: [], activeBuses: [] });
    expect(steps()).toEqual(['Parada 1', 'Parada 2', 'Parada 3']);
    await refresh({ stops: stops.slice(1), activeBuses: [] });
    expect(steps()).toEqual(['Parada 2', 'Parada 3']);
    await open('64', { stops: [], activeBuses: [] });
    expect(steps()).toEqual([]);
  });
});
