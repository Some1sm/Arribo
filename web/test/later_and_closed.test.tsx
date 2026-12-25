/** An empty board says when the next ones are; a closed stop is on its line, and says where to go. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import LineView from '../src/pages/home/line/LineView';
import { StopDialog } from '../src/pages/home/line/StopDialog';
// Loaded on demand by the page, and needed as soon as the dialog opens here.
import '../src/pages/home/line/panel/StopDialogBody';
import { departureModel, type BoardDeparture } from '../src/pages/home/line/panel/departureModel';
import { lineOnMap } from '../src/pages/home/line/map/lineOnMap';
import { setStopsMode } from '../src/pages/home/line/stops/mode';
import { namespaces } from '../src/pages/home/Page';
import { closeStop, inspectedStop, inspectStop } from '../src/pages/home/state/dialogs';
import * as line from '../src/pages/home/state/line';
import { openLine } from '../src/pages/home/state/route';
import { clearSharedCache } from '../src/shared/api/client';
import type { LineData } from '../src/shared/api/line';
import { catalanDay } from '../src/shared/catalanTime';
import { initI18n, setLang, t } from '../src/shared/i18n/runtime';
import { dayClock, noneSoon } from '../src/shared/laterDay';
import { reply, until } from './helpers';

vi.mock('../src/map/lineMap', () => ({
  createLineMap: () => ({
    showLine() {}, setVehicles() {}, selectVehicle() {}, showTrail() {}, clearTrail() {}, focusStop() {}, fitRoute() {},
    setSpeeds() {}, clear() {}, setTheme() {}, refreshSize() {}, destroy() {},
  }),
}));

const tomorrow = catalanDay(Date.now() + 86400000);
const later: BoardDeparture[] = [
  { departureTime: '06:05', scheduledTime: '06:05', destination: 'Barcelona', minutesAway: 500, isRealTime: false, isToday: false, isFirstOfDay: true, date: tomorrow },
  { departureTime: '06:25', scheduledTime: '06:25', destination: 'Barcelona', minutesAway: 520, isRealTime: false, isToday: false, isFirstOfDay: false, date: tomorrow, mayNotRun: true },
];
const stops = [
  { id: '1', name: 'Tereses', seq: 1, lat: 41.54, lon: 2.44, isCancelled: true, cancelledReason: 'Obres' },
  { id: '7183', name: '(Habilitada) Jumilla', seq: 2, lat: 41.45, lon: 2.23 },
  { id: '3', name: 'Ronda', seq: 3, lat: 41.39, lon: 2.17 },
];
const closedStops = [
  { id: 'PF9', name: 'Alfons XIII', lat: 41.451, lon: 2.231, isCancelled: true, dirId: '0', beforeId: '7183', useStop: { id: '7183', name: 'Jumilla' } },
  { id: 'PF8', name: "L'altre sentit", lat: 41.46, lon: 2.24, isCancelled: true, dirId: '1', beforeId: '7183' },
  { id: '50', name: 'Sense lloc', lat: 41.44, lon: 2.22, isCancelled: true, cancelledReason: 'Per obres', url: 'https://example.invalid/n', beforeId: null },
];
const data = {
  id: 'moventis:C-10', lineRef: 'moventis:C-10', code: 'C-10', name: 'Mataró - Barcelona', mode: 'Bus', agencyId: 'moventis',
  direction: '0', directions: [{ dirId: '0', name: 'Cap a Barcelona' }], stops, closedStops, activeBuses: [], railData: {},
} as unknown as LineData;

let board: Record<string, unknown> = {};
let dispose: (() => void) | undefined;
let stopLine: () => void;
const $ = <T extends HTMLElement = HTMLElement>(s: string) => document.querySelector<T>(s)!;
const $$ = (s: string) => [...document.querySelectorAll<HTMLElement>(s)];
const settle = async (check: () => boolean) => {
  await until(() => { flush(); return check(); });
  expect(check()).toBe(true);
};

beforeAll(async () => {
  Element.prototype.scrollIntoView = vi.fn();
  window.scrollTo = () => {};
  await initI18n(namespaces);
});
beforeEach(async () => {
  localStorage.clear();
  clearSharedCache();
  document.body.innerHTML = '';
  window.history.replaceState(null, '', '/');
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.includes('/stop/')) return reply({ success: true, data: { departures: [], ...board } });
    if (url.startsWith('/api/line/moventis')) return reply(url.includes('/stats') ? { success: true, stats: null } : { success: true, data });
    return reply({ success: false });
  }));
  await setLang('ca');
  setStopsMode('schematic');
  stopLine = line.startLine();
});
afterEach(() => {
  closeStop();
  stopLine();
  flush();
  dispose?.();
  dispose = undefined;
});

async function open(ref: string): Promise<void> {
  openLine(ref, '0');
  line.showLine();
  dispose = render(() => <><LineView active /><StopDialog /></>, document.body);
  await settle(() => !line.loadingLine() && line.arrivals().status === 'station');
}

describe('the next departures under an empty board', () => {
  it('are in the card and in the stop dialog, below "none in the next 120 minutes"', async () => {
    board = { laterDepartures: later, laterGap: true };
    await open('moventis:C-10');
    await settle(() => $('#departures-list-container .later-departures') !== null);
    const card = $('#departures-list-container');
    expect(card.querySelector('.rail-departures-note')!.textContent).toBe(t('modal.none'));
    expect([...card.querySelectorAll('.later-departures .dep-mins')].map((e) => e.textContent)).toEqual(['🌅 Demà 06:05', 'Demà 06:25']);
    expect(card.querySelector('.later-departures')!.textContent).toContain(t('later.gap'));
    expect(card.textContent).toContain(t('service.mayNotRun'));
    // The big card says it too, and not the 500 minutes.
    expect($('#eta-big-display').textContent).toBe('Demà 06:05');
    expect($('#eta-clock-display').textContent).toContain(t('modal.none'));
    expect($('#dep-count-badge').textContent).toBe('0');

    inspectStop({ id: '3', name: 'Ronda', seq: 3 });
    await settle(() => $('#modal-departures-list .later-departures') !== null);
    const list = $('#modal-departures-list');
    expect(list.querySelector('.modal-departures-empty')!.textContent).toBe(t('modal.none'));
    expect(list.textContent.indexOf(t('modal.none'))).toBeLessThan(list.textContent.indexOf(t('later.title')));
    expect(list.querySelectorAll('.later-departures .departure-item')).toHaveLength(2);
  });

  it('do not say that none comes when it is the live data that is missing', () => {
    expect(noneSoon({ laterDepartures: [{ minutesAway: 25 }] })).toBe(t('later.noLive'));
    expect(noneSoon({ laterDepartures: [{ minutesAway: 125 }] })).toBe(t('modal.none'));
    expect(noneSoon({})).toBe(t('modal.none'));
  });

  it('name their day', async () => {
    const now = Date.parse('2026-12-24T23:30:00+01:00');
    expect(dayClock('2026-12-24', '23:50', now)).toBe('23:50');
    expect(dayClock('2026-12-25', '06:05', now)).toBe('Demà 06:05');
    expect(dayClock('2026-12-28', '06:05', now)).toMatch(/^dl\.? 28 06:05$/);
    expect(dayClock(undefined, '06:05', now)).toBe('06:05');
    await setLang('en');
    expect(dayClock('2026-12-28', '06:05', now)).toMatch(/28/);
  });

  it('are counted in minutes when they are near, after midnight too, and never called the morning’s first', () => {
    const row = departureModel({ departureTime: '00:15', minutesAway: 75, isRealTime: false, isToday: false, isFirstOfDay: false, date: tomorrow }, { index: 0 });
    expect([row.minutes, row.first]).toEqual(['75 min', false]);
    const far = departureModel({ departureTime: '08:15', minutesAway: 575, isRealTime: false, isToday: false, isFirstOfDay: false, date: tomorrow }, { index: 0 });
    expect([far.minutes, far.first]).toEqual(['Demà 08:15', false]);
  });
});

describe('closed stops', () => {
  it('are in their place in the diagram and the list, only of the open direction', async () => {
    board = {};
    await open('moventis:C-10');
    await settle(() => $('.schematic-spine-wrapper') !== null);
    const names = () => $$('.schematic-spine-wrapper .schematic-stop-name').map((e) => e.textContent);
    expect(names()).toEqual(['Tereses', 'Alfons XIII', '(Habilitada) Jumilla', 'Ronda']);
    // Vehicles are put by the number of the stop: a closed one has no place for them.
    expect($$('.schematic-docked-buses-container')).toHaveLength(3);
    expect($$('.schematic-segment-buses')).toHaveLength(2);
    expect($('#stops-total-count').textContent).toBe('3');
    expect($('.schematic-spine-wrapper .closed-stop-use').textContent).toBe('Fes servir Jumilla');
    expect($('.schematic-container > .closed-stops').textContent).toContain('Sense lloc');

    setStopsMode('list');
    await settle(() => $('#stops-list-scroll .stop-row-item') !== null);
    expect($$('#stops-list-scroll .stop-row-item').map((e) => e.dataset['stopId'])).toEqual(['1', 'PF9', '7183', '3', '50']);
    expect($$('#stops-list-scroll .stop-row-item .stop-seq-badge').map((e) => e.textContent)).toEqual(['#1', '✕', '#2', '#3', '✕']);
  });

  it('are not the stop the line opens with', async () => {
    await open('moventis:C-10');
    expect(line.targetStopId()).toBe('7183');
  });

  it('say so when opened, with the stop to use, and do not talk of departures', async () => {
    board = { laterDepartures: later };
    await open('moventis:C-10');
    inspectStop({ id: 'PF9', name: 'Alfons XIII' });
    await settle(() => $('.stop-modal .cancelled-stop-banner') !== null);
    expect($('.stop-modal .cancelled-stop-banner').textContent).toContain(t('closed.text'));
    expect($('.stop-modal-arrivals-wrap').hidden).toBe(true);
    expect($('#modal-set-target-btn').hidden).toBe(true);
    expect($('#modal-stop-page')).toBeNull();
    $('.closed-stop-go').click();
    flush();
    expect(inspectedStop()!.id).toBe('7183');
    await settle(() => $('.stop-modal .cancelled-stop-banner') === null);
    expect($('.stop-modal-arrivals-wrap').hidden).toBe(false);

    inspectStop({ id: '50', name: 'Sense lloc' });
    await settle(() => $('.stop-modal .service-note') !== null);
    expect($('.stop-modal .service-note').textContent).toContain('Per obres');
    expect($('.stop-modal .service-note a').getAttribute('href')).toBe('https://example.invalid/n');
  });

  it('go to the map apart from the stops', () => {
    const one = lineOnMap({ line: 'moventis:C-10', direction: '0', data }, null);
    expect(one.stops).toHaveLength(3);
    expect(one.closedStops!.map((s) => s.id)).toEqual(['PF9', '50']);
    expect(lineOnMap({ line: 'moventis:C-10', direction: 'both', data: { ...data, direction: 'both' } }, null).closedStops).toHaveLength(3);
  });
});

it('a time the operator does not publish is said to be approximate', async () => {
  const guess: BoardDeparture = { ...later[1]!, isApproximate: true };
  expect(departureModel(guess, { index: 0 }).clock).toBe('≈ 06:25');
  expect(departureModel({ ...guess, date: undefined, isToday: true, minutesAway: 12 }, { index: 0 }).minutes).toBe('≈ 12 min');
  expect(departureModel(later[1]!, { index: 0 }).clock).toBe('06:25');
});
