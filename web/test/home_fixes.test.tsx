/** What the review of December 2026 found on the home page: old minutes, silent alarms, wrong clocks. */
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Fleet } from '../src/map/networkFleet';
import { AlarmDialog } from '../src/pages/home/chrome/AlarmDialog';
import { Favorites } from '../src/pages/home/landing/Favorites';
import { NearbyStops } from '../src/pages/home/landing/NearbyStops';
import { SearchBox } from '../src/pages/home/landing/SearchBox';
import { departureModel } from '../src/pages/home/line/panel/departureModel';
import { isDisruptionActive } from '../src/pages/home/line/panel/disruptions';
import { hourRows } from '../src/pages/home/line/schedule/store';
import { activeAlarm, clearAlarm, dismissAlarm, ringingAlarm, toggleAlarm } from '../src/pages/home/state/alarm';
import { catalogLine, refreshCatalog } from '../src/pages/home/state/catalog';
import { favorites, toggleFavoriteStop } from '../src/pages/home/state/favorites';
import { startFleet } from '../src/pages/home/state/fleet';
import { activeLine, followAddress, followLate, goHome, lineNotFound, routeNow } from '../src/pages/home/state/route';
import * as sound from '../src/pages/home/state/sound';
import { clearSharedCache } from '../src/shared/api/client';
import type { Vehicle } from '../src/shared/api/line';
import { t } from '../src/shared/i18n/runtime';
import { createFavorites, FAV_STOPS_KEY } from '../src/shared/stops/favorites';
import { createNearby } from '../src/shared/stops/nearby';
import { deferred, reply } from './helpers';
import { $, $$, LINES, mount, OPERATORS, pass, prepare, type, unmountAll, useCatalog } from './home_landing_helpers';

const NOW = Date.parse('2026-12-24T11:00:00Z');
let cleanup: (() => void)[] = [];

beforeEach(async () => {
  await prepare();
  useCatalog();
  clearSharedCache();
  vi.useFakeTimers({ now: NOW, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
});
afterEach(() => {
  clearAlarm();
  dismissAlarm();
  for (const s of [...favorites.stops()]) toggleFavoriteStop(s.id);
  for (const stop of cleanup.splice(0)) stop();
  goHome();
  flush();
  unmountAll();
  vi.useRealTimers();
});

const sleep = async (ms: number) => {
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
  document.dispatchEvent(new Event('visibilitychange'));
  await pass(ms);
  hidden.mockRestore();
};
const wake = async () => {
  document.dispatchEvent(new Event('visibilitychange'));
  await pass();
};

describe('proximity alarm', () => {
  const stop = { id: 'S1', name: 'Hospital', lat: 41.5, lon: 2.4 };
  const geolocation = (value: unknown) => vi.stubGlobal('navigator', Object.create(navigator, { geolocation: { value, configurable: true } }));
  const toast = () => $$('.app-toast-msg').at(-1)?.textContent;

  it('is not set when it could never ring, and says why', () => {
    toggleAlarm({ ...stop, lat: null });
    flush();
    expect([activeAlarm(), toast()]).toEqual([null, t('alarm.noPlace')]);
    geolocation(undefined);
    toggleAlarm(stop);
    flush();
    expect([activeAlarm(), toast()]).toEqual([null, t('alarm.noLocation')]);
  });

  it('goes off with a message when the location is refused, and goes on without a signal', () => {
    let fail!: (err: { code: number }) => void;
    const clearWatch = vi.fn();
    geolocation({ watchPosition: (_: unknown, no: typeof fail) => { fail = no; return 7; }, clearWatch });
    toggleAlarm(stop);
    fail({ code: 3 });
    fail({ code: 3 });
    flush();
    expect(activeAlarm()?.id).toBe('S1');
    expect($$('.app-toast-msg').filter((m) => m.textContent === t('alarm.searching'))).toHaveLength(1);
    fail({ code: 1 });
    flush();
    expect([activeAlarm(), toast()]).toEqual([null, t('alarm.noLocation')]);
    expect(clearWatch).toHaveBeenCalledWith(7);
  });

  it('keeps ringing until somebody answers', async () => {
    let report!: (p: { coords: { latitude: number; longitude: number } }) => void;
    geolocation({ watchPosition: (ok: typeof report) => { report = ok; return 7; }, clearWatch: vi.fn() });
    const tones = vi.fn();
    vi.stubGlobal('AudioContext', class {
      state = 'suspended';
      currentTime = 0;
      resume = async () => {};
      createOscillator = () => ({ frequency: { setValueAtTime() {}, exponentialRampToValueAtTime() {} }, connect() {}, start: tones, stop() {} });
      createGain = () => ({ gain: { setValueAtTime() {}, exponentialRampToValueAtTime() {} }, connect() {} });
    });
    mount(() => <AlarmDialog />);
    toggleAlarm(stop);
    report({ coords: { latitude: 41.5, longitude: 2.4 } });
    flush();
    expect(ringingAlarm()).toBe('Hospital');
    await pass(3000);
    expect(tones.mock.calls.length).toBeGreaterThan(2);
    dismissAlarm();
    const rung = tones.mock.calls.length;
    await pass(5000);
    expect(tones.mock.calls.length).toBe(rung);
    expect(typeof sound.playChime).toBe('function');
  });
});

describe('minutes counted before a pause', () => {
  it('are not shown on the favourites, which are asked again at once', async () => {
    let minutes = 2;
    vi.stubGlobal('fetch', vi.fn(async (url: string) => (minutes < 0 ? new Promise(() => {}) : reply(
      url.includes('stopIds') ? { data: { 100: { departures: [{ lineId: '3', destination: 'Hospital', minutesAway: minutes, isRealTime: true, delayMinutes: 0 }] } } } : {}))));
    cleanup = [startFleet()];
    toggleFavoriteStop('100', 'Parada', ['3']);
    mount(() => <Favorites active />);
    await pass();
    expect($('.fav-countdown-badge').textContent).toBe('2 min');
    await sleep(30 * 60_000);
    minutes = -1;
    await wake();
    expect($('.fav-countdown-badge')).toBeNull();
    expect($('.landing-fav-arrivals').textContent).toContain(t('landing.favLoading'));
  });

  it('are asked again near me, without going through "loading"', async () => {
    let minutes = 2;
    const fetch = vi.fn(async () => reply({ stops: [{ id: '1', name: 'A', distanceMeters: 10, walkingMinutes: 1, departures: [{ lineId: '3', minutesAway: minutes }] }] }));
    vi.stubGlobal('fetch', fetch);
    const nearby = createNearby();
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    mount(() => <NearbyStops nearby={nearby} active />);
    void nearby.load(41.5, 2.4);
    await pass();
    expect([fetch.mock.calls.length, scroll.mock.calls.length]).toEqual([1, 1]);
    minutes = 7;
    await pass(60_000);
    expect($('.landing-fav-arrival-pill').textContent).toContain('7 min');
    expect([fetch.mock.calls.length, scroll.mock.calls.length]).toEqual([2, 1]);
    fetch.mockRejectedValue(new Error('offline'));
    vi.spyOn(console, 'error').mockImplementation(() => {});
    await pass(180_000);
    // The stops stay; the minutes of three minutes ago do not.
    expect($('.landing-nearby-card')).toBeTruthy();
    expect($('.landing-fav-arrival-pill')).toBeNull();
  });
});

it('says of a favourite what is known: cancelled, early, or no delay at all', async () => {
  const departures = [
    { lineId: '3', destination: 'A', minutesAway: 1, isRealTime: false, isCancelled: true },
    { lineId: '3', destination: 'B', minutesAway: 2, isRealTime: true, delayMinutes: null },
  ];
  vi.stubGlobal('fetch', vi.fn(async () => reply({ data: { 100: { departures }, 101: { departures: [{ ...departures[1], delayMinutes: -4 }, { ...departures[1], delayMinutes: 0 }] } } })));
  toggleFavoriteStop('100', 'Parada', ['3']);
  toggleFavoriteStop('101', 'Parada', ['3']);
  mount(() => <Favorites active />);
  await pass();
  expect($$('.fav-status-badge').map((b) => b.textContent)).toEqual([t('dep.cancelled'), t('trainPopup.noDelay'), t('dep.early', { n: 4 }), t('dep.onTime')]);
});

it('two tabs do not delete each other’s favourites', () => {
  const [a, b] = [createFavorites(), createFavorites()];
  b.toggleStop('X', 'X');
  a.toggleStop('Y', 'Y');
  expect(JSON.parse(localStorage.getItem(FAV_STOPS_KEY)!).map((s: { id: string }) => s.id)).toEqual(['X', 'Y']);
  localStorage.setItem(FAV_STOPS_KEY, '[]');
  window.dispatchEvent(new StorageEvent('storage', { key: FAV_STOPS_KEY }));
  flush();
  expect(b.stops()).toEqual([]);
  a.toggleStop('Z', 'Z');
  a.toggleStop('Z');
});

describe('a slow list of lines', () => {
  it('is used when it comes, and opens the line of the address', async () => {
    const answer = deferred<Response>();
    vi.stubGlobal('fetch', vi.fn(() => answer.promise));
    useCatalog(LINES.slice(0, 8), []);
    window.history.replaceState(null, '', '/#lfgc:S1');
    const known = refreshCatalog(followLate);
    await pass(4000);
    expect(await known).toBe(false);
    followAddress(true);
    flush();
    expect([lineNotFound(), activeLine()]).toEqual(['fgc:s1', null]);
    answer.resolve(reply({ success: true, lines: LINES, operators: OPERATORS }));
    await pass();
    expect(catalogLine('fgc:S1')?.code).toBe('S1');
    expect([lineNotFound(), routeNow().line]).toEqual([null, 'fgc:S1']);
  });

  it('is asked for again after a failure', async () => {
    const fetch = vi.fn(async (): Promise<Response> => { throw new Error('offline'); });
    vi.stubGlobal('fetch', fetch);
    const late = vi.fn();
    expect(await refreshCatalog(late)).toBe(false);
    fetch.mockImplementation(async () => reply({ success: true, lines: LINES, operators: OPERATORS }));
    await pass(5000);
    expect(late).toHaveBeenCalledTimes(1);
  });
});

describe('hours are those of Catalonia', () => {
  it('on a board, whatever the zone of the phone', () => {
    const zone = process.env.TZ;
    process.env.TZ = 'America/New_York';
    try {
      expect(departureModel({ expectedIso: '2026-12-24T13:04:00Z', scheduledTime: '14:04', isRealTime: true, minutesAway: 5, delayMins: 0 }, { index: 0 }).clock).toBe('14:04');
      vi.setSystemTime(Date.parse('2026-12-24T13:04:00Z'));
      const marked = hourRows(['13:30', '14:03', '14:10', '15:00'], true).flatMap((r) => r.times).find((x) => x.next);
      expect(marked?.time).toBe('14:10');
    } finally {
      process.env.TZ = zone;
    }
  });

  it('and a notice over New Year ends in the new year', () => {
    const notice = { description: 'Desviament del 28/12 al 06/01' };
    const on = (day: string) => isDisruptionActive(notice, Date.parse(`${day}T12:00:00Z`));
    expect([on('2026-10-20'), on('2026-12-20'), on('2026-12-30'), on('2027-01-03'), on('2027-01-09'), on('2027-03-01')]).toEqual([true, true, true, true, false, false]);
    expect(isDisruptionActive({ description: 'del 28/12/2026 al 06/01' }, Date.parse('2026-12-30T12:00:00Z'))).toBe(true);
    expect(isDisruptionActive({ description: 'del 01/09 al 02/09' }, Date.parse('2026-12-30T12:00:00Z'))).toBe(false);
  });
});

it('opens the live stream again after the server refused it', async () => {
  const streams: { readyState: number; onerror?: () => void }[] = [];
  vi.stubGlobal('EventSource', class {
    readyState = 1;
    constructor() { streams.push(this); }
    addEventListener() {}
    close() {}
  });
  vi.stubGlobal('fetch', vi.fn(async () => reply({})));
  cleanup = [startFleet()];
  streams[0]!.readyState = 0;
  streams[0]!.onerror!();
  await pass(120_000);
  expect(streams).toHaveLength(1);
  streams[0]!.readyState = 2;
  streams[0]!.onerror!();
  await pass(61_000);
  expect(streams).toHaveLength(2);
});

describe('search', () => {
  const field = () => $<HTMLInputElement>('#head');
  const enter = () => { field().dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })); flush(); };
  const box = () => mount(() => <SearchBox id="head" class="c" listId="head-list" listClass="l" placeholder="p" ariaLabel="a" icon={null} />);
  const found = (id: string) => reply({ success: true, results: [{ isLine: true, lineId: id, lineCode: `L${id}`, lineName: id }] });

  it('Enter waits for the list of what is written', async () => {
    const fetch = vi.fn(async (url: string) => found(new URL(url, 'http://x').searchParams.get('q')!.slice(1)));
    vi.stubGlobal('fetch', fetch);
    box();
    type(field(), 'L1');
    await pass(200);
    expect($$('.line-item')).toHaveLength(1);
    type(field(), 'L12');
    enter();
    expect(routeNow().line).toBeNull();
    await pass();
    expect(routeNow().line).toBe('12');
  });

  it('a failed search leaves no results of another text', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const fetch = vi.fn(async (): Promise<Response> => found('1'));
    vi.stubGlobal('fetch', fetch);
    box();
    type(field(), 'L1');
    await pass(200);
    fetch.mockRejectedValue(new Error('offline'));
    type(field(), 'L12');
    await pass(200);
    expect($$('.line-item')).toHaveLength(0);
    expect($('#head-list').textContent).toContain(t('app.searchFailed'));
  });
});

describe('a bus on the network map', () => {
  const inView = () => true;
  const bus = (vehicleId: string, more: object = {}) => ({ vehicleId, lineCode: 'L1', lat: 41.53, lon: 2.43, ...more }) as unknown as Vehicle;
  const fleet = () => {
    const made = new Fleet({ neutral: '#111111', ring: '#222222', live: '#333333', estimated: '#444444' });
    for (const code of ['L1', 'L2']) made.townLines.set(code, { color: '#ff0000', name: code, primary: [], secondary: [] });
    return made;
  };
  const drawn = (f: Fleet) => [...f.town.keys()];

  it('is drawn once when its timetable entry becomes a measured one', () => {
    const f = fleet();
    f.applyLineBuses('L1', [bus('EST_1')], inView);
    f.applyLineBuses('L1', [bus('2675')], inView);
    expect(drawn(f)).toEqual(['L1|2675']);
  });

  it('leaves its old line at once', () => {
    const f = fleet();
    f.applyLineBuses('L1', [bus('2675'), bus('2676')], inView);
    f.applySnapshot([bus('2675', { lineCode: 'L2' })], inView);
    expect(drawn(f)).toEqual(['L1|2676', 'L2|2675']);
    f.redrawLine('L1', inView);
    expect(drawn(f)).toEqual(['L1|2676', 'L2|2675']);
  });

  it('is an estimate while it is missing from the reports, and measured again when it is back', () => {
    const f = fleet();
    f.applyLineBuses('L1', [bus('2675')], inView);
    f.applyLineBuses('L1', [], inView);
    expect(f.town.get('L1|2675')!.estimate).toBe(true);
    f.applyLineBuses('L1', [bus('2675')], inView);
    expect(f.town.get('L1|2675')!.estimate).toBe(false);
  });
});
