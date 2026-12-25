/** The timetable of a line under its live view: alone when nothing else arrives; and what a long pause leaves on the screen. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { namespaces } from '../src/pages/home/Page';
import LineFacts from '../src/pages/home/line/LineFacts';
import { refreshCatalog } from '../src/pages/home/state/catalog';
import { startFleet } from '../src/pages/home/state/fleet';
import * as line from '../src/pages/home/state/line';
import { goHome, openLine } from '../src/pages/home/state/route';
import { clearSharedCache } from '../src/shared/api/client';
import { parsePage } from '../src/shared/api/pages';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { savePage } from '../src/shared/savedPages';
import { reply } from './helpers';
import { htmlReply, lineHtml, stubCaches } from './pageStubs';

const PATH = '/linia/moventis/c-10';
const ID = 'moventis:C-10';
const NOW = Date.parse('2026-12-24T08:10:00+01:00');
const LINE = {
  success: true,
  data: { id: ID, lineRef: ID, code: 'C-10', name: 'C-10', agencyId: 'moventis', stops: [{ id: 's1', name: 'A', seq: 1, lat: 41.5, lon: 2.4 }], activeBuses: [{ vehicleId: 'v', lat: 41.5, lon: 2.4 }] },
};
const TOWN = { ...LINE, data: { ...LINE.data, id: '3', lineRef: undefined, code: 'L3', agencyId: 'mataro' } };
const ETA = { success: true, data: { targetStop: LINE.data.stops[0], nextBus: { departureTime: '08:13', minutesAway: 3 }, upcomingDepartures: [{ departureTime: '08:13', minutesAway: 3 }] } };

let network: 'on' | 'off' | 'hang' = 'on';
let stops: (() => void)[] = [];
const pass = async (ms = 0) => {
  await vi.advanceTimersByTimeAsync(ms);
  for (let i = 0; i < 5; i++) {
    flush();
    await new Promise((r) => setImmediate(r));
  }
};
const alone = () => document.querySelector('.line-facts')?.classList.contains('is-alone');
const nerdOnly = () => document.querySelector('.line-facts')?.classList.contains('nerd-only');

beforeEach(async () => {
  vi.useFakeTimers({ now: NOW, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
  localStorage.clear();
  clearSharedCache();
  document.body.innerHTML = '';
  network = 'on';
  stubCaches();
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    if (network === 'off') return Promise.reject(new TypeError('Failed to fetch'));
    if (network === 'hang') return new Promise((_, no) => { init?.signal?.addEventListener('abort', () => no(new DOMException('Aborted', 'AbortError'))); });
    if (url.startsWith('/api/lines')) return Promise.resolve(reply({ success: true, lines: [...['C-10', 'off', 'hang'].map((code) => ({ id: `moventis:${code}`, lineRef: `moventis:${code}`, code, name: code, agencyId: 'moventis', openable: true, page: `moventis/${code.toLowerCase()}` })), { id: '3', code: 'L3', name: 'L3', agencyId: 'mataro' }], operators: [] }));
    if (url.includes('/target-eta')) return Promise.resolve(reply(ETA));
    if (url.startsWith('/api/line/3')) return Promise.resolve(reply(TOWN));
    if (url.startsWith('/api/line/')) return Promise.resolve(reply(LINE));
    if (url.startsWith('/linia/')) return Promise.resolve(htmlReply(lineHtml(), url));
    return Promise.resolve(reply({ success: false }));
  }));
  vi.spyOn(console, 'error').mockImplementation(() => {});
  await setLang('ca');
  await initI18n(namespaces);
  void refreshCatalog();
  await pass(10);
  stops = [startFleet(), line.startLine()];
});
afterEach(() => {
  stops.forEach((stop) => stop());
  goHome();
  flush();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
const open = (id = ID) => {
  stops.push(render(() => <LineFacts />, document.body));
  openLine(id);
  line.showLine();
  return pass();
};
const hide = (hidden: boolean) => {
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(hidden);
  document.dispatchEvent(new Event('visibilitychange'));
  flush();
};

describe('the timetable of a line', () => {
  it('goes under the live view, which comes first, and is kept', async () => {
    await open();
    expect(document.querySelector('.line-facts')).toBeNull();
    await pass(3000);
    expect(alone()).toBe(false);
    expect(nerdOnly()).toBe(true);
    expect(document.querySelector('.facts-saved')).toBeNull();
    network = 'off';
    expect(await caches.open('').then((c) => c.keys()).then((k) => k.length)).toBe(1);
  });

  for (const [how, wait] of [['off', 100], ['hang', 5000]] as const) {
    it(`is all there is with the network ${how}, with the time it was saved, and goes back under the live view after`, async () => {
      await savePage(`/linia/moventis/${how}`, parsePage(lineHtml({ slug: `moventis/${how}` }))!, NOW - 3600_000);
      network = how;
      await open(`moventis:${how}`);
      await pass(wait);
      expect(alone()).toBe(true);
      expect(nerdOnly()).toBe(false);
      expect(document.querySelector('.facts-saved')!.textContent).toContain('07:10');
      expect(document.querySelector('mark')!.textContent).toBe('08:30');
      network = 'on';
      void line.refresh();
      await pass(9000);
      expect(alone()).toBe(false);
      expect(nerdOnly()).toBe(true);
    });
  }
});

it('is there too under a line that was already open in this visit', async () => {
  await savePage(PATH, parsePage(lineHtml())!, NOW - 60_000);
  await open();
  network = 'off';
  line.showLine();
  await pass(3000);
  expect(line.lineView()?.line).toBe(ID);
  expect(alone()).toBe(false);
  expect(document.querySelector('.facts-saved')!.textContent).toContain('08:09');
  network = 'on';
  await pass(31_000);
  expect(document.querySelector('.facts-saved')).toBeNull();
  expect(document.querySelector('.line-facts')).not.toBeNull();
});

describe('back after a long pause', () => {
  it('shows neither the vehicles nor the minutes of before while the new ones come', async () => {
    await open('3');
    await pass(100);
    expect([line.vehiclesNow().length, line.arrivals().status]).toEqual([1, 'ready']);
    hide(true);
    network = 'hang';
    await pass(5 * 60_000);
    hide(false);
    expect([line.vehiclesNow().length, line.arrivals().status]).toEqual([0, 'loading']);
    expect(line.lineView()?.stops).toHaveLength(1);
  });

  it('keeps them after a short one', async () => {
    await open('3');
    await pass(100);
    hide(true);
    network = 'hang';
    await pass(20_000);
    hide(false);
    expect([line.vehiclesNow().length, line.arrivals().status]).toEqual([1, 'ready']);
  });

  it('drops the vehicles when the signal has been gone for a while', async () => {
    await open('3');
    await pass(100);
    network = 'off';
    await pass(45_000);
    expect(line.vehiclesNow()).toHaveLength(1);
    await pass(90_000);
    expect([line.vehiclesNow().length, line.arrivals().status]).toEqual([0, 'failed']);
  });
});
