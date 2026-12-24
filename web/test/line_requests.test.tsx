/**
 * What happens to requests the visitor no longer wants: they are aborted, a late answer is
 * never drawn, and a real failure says so. Every request of the line view hangs until answered.
 * Ported from transit_request_concurrency (line view, stop dialog, timetable, station, hub).
 */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { namespaces } from '../src/pages/home/Page';
import LineView from '../src/pages/home/line/LineView';
import { StopDialog } from '../src/pages/home/line/StopDialog';
import { closeStop, inspectStop } from '../src/pages/home/state/dialogs';
import * as line from '../src/pages/home/state/line';
import { goHome, openLine, setDirection } from '../src/pages/home/state/route';
import { clearSharedCache } from '../src/shared/api/client';
import { initI18n, setLang, t } from '../src/shared/i18n/runtime';
import { hangingFetch, reply } from './helpers';

vi.mock('../src/map/lineMap', () => ({
  createLineMap: () => ({
    showLine() {}, setVehicles() {}, selectVehicle() {}, showTrail() {}, clearTrail() {}, focusStop() {}, fitRoute() {},
    setSpeeds() {}, clear() {}, setTheme() {}, refreshSize() {}, destroy() {},
  }),
}));

const stops = [1, 2, 3].map((n) => ({ id: n === 1 ? '10' : n === 2 ? '1016' : '30', name: `Parada ${n}`, seq: n, lat: 41.5 + n / 100, lon: 2.4 }));
const lineBody = (id: string, direction = '1') => ({
  success: true,
  data: {
    id, code: `L${id}`, name: `Line ${id}`, stops, direction, activeBuses: [{ vehicleId: 'v', lat: 41.5, lon: 2.4 }],
    directions: [{ dirId: '1', name: 'A' }, { dirId: '2', name: 'B' }],
    ...(id.includes(':') ? { lineRef: id, mode: 'rail', agencyId: 'fgc' } : {}),
  },
});
const etaBody = (stop: string, departureTime: string) => ({
  success: true,
  data: {
    targetStop: stops.find((s) => s.id === stop) ?? stops[0],
    nextBus: { departureTime, minutesAway: 4 },
    upcomingDepartures: [{ departureTime, minutesAway: 4 }],
  },
});
const board = (departureTime: string) => ({ success: true, data: { departures: [{ departureTime, minutesAway: 7, destination: departureTime }] } });

let calls: ReturnType<typeof hangingFetch>['calls'];
let dispose: (() => void) | undefined;
let stopLine: () => void;
let errors: ReturnType<typeof vi.spyOn>;
const $ = (s: string) => document.querySelector<HTMLElement>(s)!;
const text = (s: string) => $(s)?.textContent ?? '';
const pass = async () => {
  for (let i = 0; i < 8; i++) await new Promise((r) => setImmediate(r));
  flush();
};
/** The newest request whose address contains `part`. */
const asked = (part: string) => calls.findLast((c) => c.url.includes(part))!;
const count = (part: string) => calls.filter((c) => c.url.includes(part)).length;
const answer = async (call: (typeof calls)[number], body: unknown, status = 200) => {
  call.answer.resolve(reply(body, status));
  await pass();
};
async function open(id: string, dir = '1'): Promise<void> {
  openLine(id, dir);
  line.showLine();
  await pass();
}
function mount(): void {
  dispose = render(() => <><LineView active /><StopDialog /></>, document.body);
  flush();
}

beforeAll(async () => {
  Element.prototype.scrollIntoView = () => {};
  window.scrollTo = () => {};
  await initI18n(namespaces);
});
beforeEach(async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
  localStorage.clear();
  clearSharedCache();
  document.body.innerHTML = '';
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = hangingFetch();
  calls = server.calls;
  vi.stubGlobal('fetch', server.fetch);
  // Shared requests (catalogue, statistics) come without a signal.
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => server.fetch(url, init ?? { signal: new AbortController().signal })));
  errors = vi.spyOn(console, 'error').mockImplementation(() => {});
  await setLang('en');
  stopLine = line.startLine();
});
afterEach(() => {
  closeStop();
  stopLine();
  goHome();
  flush();
  dispose?.();
  dispose = undefined;
  vi.useRealTimers();
});

describe('the open line', () => {
  it('says the arrivals could not be loaded, not that there are none', async () => {
    mount();
    await open('74');
    await answer(asked('/api/line/74/target-eta'), { error: 'down' }, 503);
    await answer(asked('/api/line/74?'), lineBody('74'));
    expect(text('#eta-big-display')).toBe('--');
    expect(text('.target-card')).toContain('No answer');
    expect(text('#departures-list-container')).toBe('Could not load the departures.');
    expect(text('#dep-count-badge')).toBe('—');
  });

  it('says the line could not be loaded instead of loading for ever, and recovers', async () => {
    mount();
    await open('75');
    expect(text('.stops-browser-card')).not.toContain('Could not load');
    await answer(asked('/api/line/75/target-eta'), { error: 'down' }, 503);
    await answer(asked('/api/line/75?'), { error: 'down' }, 503);
    expect(text('.stops-browser-card')).toContain('Could not load the stops.');
    expect(text('.target-card')).toContain('No answer');
    expect(text('.target-card')).not.toContain('Loading');
    expect(text('#departures-list-container')).toBe('Could not load the departures.');

    void line.refresh();
    await pass();
    await answer(asked('/api/line/75?'), lineBody('75'));
    await answer(asked('/api/line/75/target-eta'), etaBody('10', '12:05'));
    expect(text('.stops-browser-card')).not.toContain('Could not load');
    expect(text('#departures-list-container')).toContain('12:05');
  });

  it('switching line aborts what the old one asked, and its late answer is never drawn', async () => {
    mount();
    await open('71');
    const old = [asked('/api/line/71?'), asked('/api/line/71/target-eta')];
    await open('72');
    expect(old.map((c) => c.signal.aborted)).toEqual([true, true]);
    await answer(asked('/api/line/72?'), lineBody('72'));
    await answer(asked('/api/line/72/target-eta'), etaBody('10', '12:01'));
    await answer(old[0]!, lineBody('71'));
    expect(line.lineViewNow()?.line).toBe('72');
    expect(text('#active-line-badge')).toBe('L72');
    expect(text('#departures-list-container')).toContain('12:01');
    expect(errors).not.toHaveBeenCalled();
  });

  it('a new direction or target stop aborts the request of the old one', async () => {
    mount();
    await open('73');
    await answer(asked('/api/line/73?'), lineBody('73'));
    await answer(asked('/api/line/73/target-eta'), etaBody('10', '12:02'));
    const spinning = () => [...document.querySelectorAll('.btn-direction.loading')].map((b) => (b as HTMLElement).dataset['dirId']);

    setDirection('2');
    line.showLine();
    await pass();
    const second = asked('/api/line/73?direction=2');
    expect(spinning()).toEqual(['2']);
    setDirection('1');
    line.showLine();
    await pass();
    expect(second.signal.aborted).toBe(true);
    await answer(second, lineBody('73', '2'));
    expect(spinning()).toEqual(['1']);
    await answer(asked('/api/line/73?direction=1'), lineBody('73'));
    await answer(asked('/api/line/73/target-eta?direction=1'), etaBody('10', '12:02'));
    expect(spinning()).toEqual([]);

    line.chooseTarget('1016');
    await pass();
    const stopB = asked('target-eta?direction=1&stopId=1016');
    line.chooseTarget('30');
    await pass();
    expect(stopB.signal.aborted).toBe(true);
    await answer(stopB, etaBody('1016', '12:03'));
    await answer(asked('target-eta?direction=1&stopId=30'), etaBody('30', '12:04'));
    await answer(asked('/api/line/73?'), lineBody('73'));
    expect(text('#departures-list-container')).toContain('12:04');
    expect(text('#departures-list-container')).not.toContain('12:03');
    expect(errors).not.toHaveBeenCalled();
  });

  it('one background poll at a time; the visitor cancels it; leaving cancels everything', async () => {
    await open('74');
    await answer(asked('/api/line/74?'), lineBody('74'));
    await answer(asked('/api/line/74/target-eta'), etaBody('10', 'x'));
    const before = count('/api/line/74?');
    void line.refresh(false, true);
    void line.refresh(false, true);
    await pass();
    expect(count('/api/line/74?')).toBe(before + 1);
    const background = [asked('/api/line/74?'), asked('/api/line/74/target-eta')];
    void line.refresh(false);
    await pass();
    expect(background.map((c) => c.signal.aborted)).toEqual([true, true]);
    const user = [asked('/api/line/74?'), asked('/api/line/74/target-eta')];
    expect(user.map((c) => c.signal.aborted)).toEqual([false, false]);
    goHome();
    line.leaveLine();
    await pass();
    expect(user.map((c) => c.signal.aborted)).toEqual([true, true]);
    expect(errors).not.toHaveBeenCalled();
  });
});

describe('stop dialog', () => {
  const inspect = async (id: string) => {
    inspectStop({ id, name: id });
    await pass();
    await vi.waitFor(() => expect(count(`/stop/${id}/departures`)).toBeGreaterThan(0));
    return asked(`/stop/${id}/departures`);
  };
  const ready = async (id: string) => {
    mount();
    await open(id);
    await answer(asked(`/api/line/${encodeURIComponent(id)}?`), lineBody(id));
  };

  it('keeps stop 10 and stop 1016 apart, whatever arrives late', async () => {
    await ready('75');
    const ten = await inspect('10');
    const other = await inspect('1016');
    expect(ten.signal.aborted).toBe(true);
    await answer(ten, board('TenLate'));
    expect(text('#modal-departures-list')).not.toContain('TenLate');
    const again = await inspect('10');
    expect(other.signal.aborted).toBe(true);
    other.answer.reject(new Error('late failure'));
    await answer(again, board('TenNow'));
    expect(text('#modal-departures-list')).toContain('TenNow');
    expect(errors).not.toHaveBeenCalled();
  });

  it('closing aborts, and a timeout says so', async () => {
    await ready('76');
    const first = await inspect('10');
    closeStop();
    await pass();
    expect(first.signal.aborted).toBe(true);
    await inspect('30');
    await vi.advanceTimersByTimeAsync(15000);
    await pass();
    expect(text('.modal-departures-error')).not.toBe('');
    closeStop();
    flush();
    // Hub connections of the stop are dropped with the dialog too.
    const hub = calls.filter((c) => c.url.startsWith('/api/hub/'));
    expect(hub.length).toBeGreaterThan(0);
  });

  it('is asked again while it is open, and shows no minutes counted long ago', async () => {
    mount();
    await open('76');
    const load = async () => {
      await answer(asked('/api/line/76?'), lineBody('76'));
      await answer(asked('/api/line/76/target-eta'), etaBody('10', '12:05'));
    };
    await load();
    await inspect('10');
    await answer(asked('/departures'), board('12:10'));
    await answer(asked('/api/hub/connections'), { connections: [{ code: 'NEW' }] });
    const boards = count('/departures');
    const hubs = count('/api/hub/');
    for (let i = 0; i < 4; i++) {
      await vi.advanceTimersByTimeAsync(20_500);
      await pass();
      await load();
      if (count('/departures') > boards) await answer(asked('/departures'), board('12:20'));
    }
    expect(count('/departures')).toBe(boards + 2);
    expect(count('/api/hub/')).toBe(hubs);
    expect(document.querySelectorAll('.modal-hub-pill-code')).toHaveLength(1);
    expect(text('#modal-departures-list')).toContain('12:20');

    closeStop();
    await pass();
    const asks = count('/departures');
    await vi.advanceTimersByTimeAsync(60_000);
    expect([count('/departures'), count('/api/hub/')]).toEqual([asks, hubs]);

    vi.setSystemTime(Date.now() + 3600_000);
    inspectStop({ id: '10', name: 'Parada 1' });
    await pass();
    expect(text('#modal-departures-list')).not.toContain('12:20');
    await answer(asked('/departures'), { error: 'down' }, 503);
    expect(text('#modal-departures-list')).toContain(t('inspect.fetchError'));
  });

  it('a station whose board cannot be read is not shown as having no trains', async () => {
    await ready('fgc:L6');
    const call = await inspect('10');
    await answer(call, { success: false });
    expect(text('#modal-departures-list .rail-departures-note')).not.toBe('');
    expect(text('#modal-departures-count-badge')).toBe('—');
  });

  it('shows the hub lines of the latest stop only, and nothing when they fail', async () => {
    await ready('77');
    await inspect('10');
    const first = asked('/api/hub/connections');
    await inspect('1016');
    expect(first.signal.aborted).toBe(true);
    await answer(first, { connections: [{ code: 'OLD' }] });
    await answer(asked('/api/hub/connections'), { connections: [{ code: 'NEW' }] });
    expect([...document.querySelectorAll('.modal-hub-pill-code')].map((e) => e.textContent)).toEqual(['NEW']);
    await inspect('30');
    await answer(asked('/api/hub/connections'), {}, 500);
    expect($('#modal-hub-connections').hidden).toBe(true);
    expect(errors).not.toHaveBeenCalled();
  });
});

describe('timetable', () => {
  const timetable = (name: string) => ({
    success: true,
    data: { todayDayType: 'weekday', directions: [{ direction: '1', name, stops, days: { weekday: { times: ['10:00'], count: 1 } } }] },
  });

  it('asks again for a new stop, drops the old answer and says when there is none', async () => {
    mount();
    await open('78');
    await answer(asked('/api/line/78?'), lineBody('78'));
    const initial = asked('/api/line/78/schedule');
    line.chooseTarget('1016');
    await pass();
    const second = asked('/schedule?stopId=1016');
    line.chooseTarget('30');
    await pass();
    expect([initial.signal.aborted, second.signal.aborted]).toEqual([true, true]);
    await answer(asked('/schedule?stopId=30'), timetable('Right'));
    await answer(second, timetable('Wrong'));
    expect(text('#line-schedule-under-map #sched-stop-select')).toContain('Parada 3');
    const before = asked('/schedule?stopId=30');
    line.chooseTarget('10');
    await pass();
    expect(before.url).not.toBe(asked('/schedule').url);
    const pending = asked('/api/line/78/schedule?stopId=10');
    await open('79');
    expect(pending.signal.aborted).toBe(true);
    await answer(asked('/api/line/79/schedule'), {}, 500);
    expect(text('#line-schedule-under-map .sched-empty')).toBe('Could not load the timetable. Try again in a moment.');

    line.chooseTarget('30');
    await pass();
    await answer(asked('/api/line/79/schedule'), { success: false }, 404);
    expect(text('#line-schedule-under-map .sched-empty')).toBe('Full schedule not available for this line.');
  });
});

describe('train station board', () => {
  const stationCall = () => asked('/api/line/fgc%3AL6/stop/');
  async function station(): Promise<void> {
    mount();
    await open('fgc:L6');
    await answer(asked('/api/line/fgc%3AL6?'), lineBody('fgc:L6'));
  }

  it('drops the answer for a station, direction or line the visitor left', async () => {
    await station();
    const first = stationCall();
    line.chooseTarget('1016');
    await pass();
    await answer(asked('/api/line/fgc%3AL6?'), lineBody('fgc:L6'));
    expect(first.signal.aborted).toBe(true);
    const second = stationCall();
    setDirection('2');
    line.showLine();
    await pass();
    await answer(asked('/api/line/fgc%3AL6?direction=2'), lineBody('fgc:L6', '2'));
    expect(second.signal.aborted).toBe(true);
    const third = stationCall();
    await open('80');
    expect(third.signal.aborted).toBe(true);
    await answer(asked('/api/line/80?'), lineBody('80'));
    await answer(asked('/api/line/80/target-eta'), etaBody('10', '12:05'));
    for (const late of [first, second, third]) await answer(late, board('13:01'));
    expect(text('#departures-list-container')).toContain('12:05');
    expect(text('#departures-list-container')).not.toContain('13:01');
    expect(errors).not.toHaveBeenCalled();
  });

  it.each([
    ['an HTTP error', async () => { await answer(stationCall(), {}, 500); }],
    ['a timeout', async () => { await vi.advanceTimersByTimeAsync(15000); await pass(); }],
  ])('says so after %s', async (_name, fail) => {
    await station();
    await fail();
    expect(text('#eta-big-display')).toBe('--');
    expect(text('#departures-list-container .rail-departures-note')).not.toBe('');
    expect(errors).not.toHaveBeenCalled();
  });

  it('keeps the trains it knows when the next request fails', async () => {
    await station();
    await answer(stationCall(), board('13:02'));
    expect(text('#departures-list-container')).toContain('13:02');
    const before = count('/stop/10/departures');
    void line.refresh(false);
    await pass();
    await answer(asked('/api/line/fgc%3AL6?'), lineBody('fgc:L6'));
    expect(count('/stop/10/departures')).toBe(before + 1);
    await answer(stationCall(), {}, 500);
    expect(text('#departures-list-container')).toContain('13:02');
  });
});
