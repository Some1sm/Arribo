/** Vehicle focus, the automatic direction, the stop picker, the timetable notice and the picker link. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';
import { departureModel } from '../src/pages/home/line/panel/departureModel';
import { LineBanner } from '../src/pages/home/line/panel/LineBanner';
import { createStation } from '../src/pages/home/line/panel/station';
import { TargetCard } from '../src/pages/home/line/panel/TargetCard';
import { LineNotFoundDialog } from '../src/pages/home/chrome/LineNotFoundDialog';
import * as dialogs from '../src/pages/home/state/dialogs';
import * as line from '../src/pages/home/state/line';
import { followAddress, openLine, pending, routeNow } from '../src/pages/home/state/route';
import { focusVehicle, pickVehicle } from '../src/pages/home/state/vehicleActions';
import type { LineStop } from '../src/shared/api/line';
import { setLang, t } from '../src/shared/i18n/runtime';
import { $, $$, bus, click, fakeMap, open, server, settle, STOPS, text, useHomeCards } from './home_cards';
import { reply, until } from './helpers';

useHomeCards();

describe('departure model edges', () => {
  const model = (d: Parameters<typeof departureModel>[0], index = 1) => departureModel(d, { index });

  it('names no regulation minutes when the departure was moved up to the arrival', () => {
    const moved = model({ arrivalTime: '14:05', departureTime: '14:00', minutesAway: 3 });
    const waiting = model({ arrivalTime: '14:00', departureTime: '14:05', minutesAway: 8 });
    expect(waiting.note.text).toContain(t('dep.regMins', { n: 5 }));
    expect(moved.note.text).not.toContain(t('dep.regMins', { n: 5 }));
    expect(moved.note.text).toContain(t('dep.regAtTerminal', { time: '14:05' }));
  });

  it('never calls a timetable time "on time", even with a zero delay', () => {
    const got = model({ departureTime: '12:00', minutesAway: 3, delayMins: 0, delayStatus: 'scheduled', isRealTime: false });
    expect(got.pill.class).toBe('scheduled');
    expect(got.pill.text).toBe(model({ departureTime: '12:00', minutesAway: 3 }).pill.text);
  });

  it('cancelled wins over a first service and says so below', () => {
    const got = model({ departureTime: '06:00', minutesAway: 300, isToday: true, isFirstOfDay: true, isCancelled: true }, 0);
    expect(got.pill.class).toBe('cancelled');
    expect(got.tag).toBeNull();
    expect(got.note.text).toMatch(/^⛔/);
    expect(got.noteTitle).not.toBe('');
  });
});

describe('finding a vehicle on the map', () => {
  it('falls back from the vehicle to the stop, the route and the first vehicle', async () => {
    const map = fakeMap();
    await open({ direction: '0', stops: STOPS, activeBuses: [] });
    focusVehicle({ stopId: 'S3' });
    expect(map.focusStop).toHaveBeenLastCalledWith(STOPS[2]!.lat, STOPS[2]!.lon, 'S3');
    map.fitRoute.mockClear();
    focusVehicle({});
    expect(map.fitRoute).toHaveBeenCalledTimes(1);
    expect(map.selectVehicle).not.toHaveBeenCalled();

    await open({ direction: '0', stops: STOPS, activeBuses: [bus('71'), bus('72')] });
    dialogs.inspectStop({ id: 'S1', name: 'Parada 1' });
    focusVehicle({});
    expect(map.selectVehicle).toHaveBeenLastCalledWith('71', { pan: true, at: { lat: expect.any(Number), lon: expect.any(Number) } });
    flush();
    expect(dialogs.inspectedStop()).toBeNull();
  });

  it.each([['', '#38bdf8'], ['#e11d48', '#e11d48']])('draws the trail in the line colour %j', async (color, drawn) => {
    const map = fakeMap();
    await open({ direction: '0', stops: STOPS, color, activeBuses: [bus('71')] });
    const points = [{ lat: 41.5, lon: 2.4 }, { lat: 41.51, lon: 2.4 }];
    vi.stubGlobal('fetch', vi.fn(async () => reply({ success: true, trail: points })));
    focusVehicle({ vehicleId: '71' });
    await settle();
    expect(map.showTrail).toHaveBeenLastCalledWith(points, drawn);
  });
});

describe('the trail belongs to the chosen vehicle', () => {
  it('goes away with it, and the next one brings its own', async () => {
    const map = fakeMap();
    await open({ direction: '0', stops: STOPS, activeBuses: [bus('71'), bus('72', { tripId: 'T72' })] });
    const points = [{ lat: 41.5, lon: 2.4 }, { lat: 41.51, lon: 2.4 }];
    const fetch = vi.fn(async (_url: string) => reply({ success: true, trail: points }));
    vi.stubGlobal('fetch', fetch);
    focusVehicle({ vehicleId: '71' });
    await settle();
    expect(map.showTrail).toHaveBeenCalledTimes(1);
    map.clearTrail.mockClear();

    // The map's marker: chosen by trip, but the trail is kept by vehicle.
    pickVehicle(bus('72', { tripId: 'T72' }));
    expect(map.clearTrail).toHaveBeenCalledTimes(1);
    expect(map.selectVehicle).toHaveBeenLastCalledWith('T72', undefined);
    await settle();
    expect(fetch.mock.lastCall![0]).toBe('/api/vehicle/72/trail');
    expect(map.showTrail).toHaveBeenCalledTimes(2);

    // The same one again: its trail does not blink.
    pickVehicle(bus('72', { tripId: 'T72' }));
    expect(map.clearTrail).toHaveBeenCalledTimes(1);

    // One without a trail leaves the map without any.
    fetch.mockImplementation(async () => reply({ success: true, trail: [] }));
    pickVehicle(bus('73'));
    await settle();
    expect(map.clearTrail).toHaveBeenCalledTimes(2);
    expect(map.showTrail).toHaveBeenCalledTimes(2);
  });
});

describe('automatic direction', () => {
  const directions = [{ dirId: '0' }, { dirId: '1' }, { dirId: '2' }];
  const serve = (active: Record<string, number | 'fail'>, hold?: Promise<void>) => {
    const asked: string[] = [];
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      asked.push(url);
      const dir = /^\/api\/line\/\d+\?direction=(\d)/.exec(url)?.[1];
      if (dir === undefined) return reply({ success: false });
      if (dir !== '0') await hold;
      const n = active[dir] ?? 0;
      if (n === 'fail') return reply({}, 500);
      return reply({ success: true, data: { stops: STOPS, directions, activeBuses: Array.from({ length: n }, (_, i) => bus(`${dir}-${i}`)) } });
    }));
    return () => asked.filter((u) => /direction=[12]$/.test(u) && !u.includes('target-eta'));
  };
  const show = async (id: string) => {
    openLine(id);
    line.showLine();
    await until(() => !line.loadingLine() && line.lineViewNow()?.line === id);
    await settle();
  };

  it('asks nothing when the shown direction has a bus', async () => {
    const probes = serve({ 0: 1, 1: 1 });
    await show('811');
    expect(probes()).toEqual([]);
    expect(routeNow().direction).toBe('0');
  });

  it.each([
    ['two others have buses', '821', { 1: 1, 2: 1 }],
    ['the others fail', '822', { 1: 'fail', 2: 'fail' }],
  ] as const)('stays when %s', async (_name, id, active) => {
    const probes = serve(active);
    await show(id);
    expect(probes()).toHaveLength(2);
    expect(routeNow().direction).toBe('0');
  });

  it('does not move a visitor who opened another line meanwhile', async () => {
    let release!: () => void;
    const probes = serve({ 1: 1 }, new Promise<void>((done) => { release = done; }));
    openLine('831');
    line.showLine();
    await until(() => probes().length > 0);
    openLine('832', '0');
    line.showLine();
    release();
    await until(() => !line.loadingLine() && line.lineViewNow()?.line === '832');
    await settle();
    expect(routeNow()).toMatchObject({ line: '832', direction: '0' });
  });
});

describe('stop picker', () => {
  it('keeps its options over an unchanged refresh and follows the language', async () => {
    const both = { direction: '0', stops: STOPS, allDirections: [{ dirId: '0', stops: STOPS }, { dirId: '1', stops: [...STOPS].reverse() }] };
    await open(both, 'both');
    const dispose = render(() => <TargetCard station={createStation()} />, document.body.appendChild(document.createElement('div')));
    await settle();
    const before = $$('#target-stop-select option');
    expect(before.length).toBeGreaterThan(0);
    const label = () => $<HTMLOptGroupElement>('#target-stop-select optgroup').label;
    const catalan = label();
    server.data = { ...both };
    await line.refresh();
    await settle();
    expect($$('#target-stop-select option')[0]).toBe(before[0]);
    await setLang('en');
    await settle();
    expect(label()).not.toBe(catalan);
    dispose();
  });
});

describe('timetable notice', () => {
  const day = { times: ['06:00'], count: 1, first: '06:00', last: '06:00', avgHeadwayMin: null };
  const schedule = (extra: object) => ({
    success: true, stopName: 'Parada 1', defaultDayType: 'weekday', directions: [{ dirId: '0', name: 'A', dayTypes: { weekday: day } }], ...extra,
  }) as never;

  it.each(['ca', 'es', 'en'] as const)('fills the general text with operator, date and feed (%s), in place of "expired"', async (code) => {
    server.schedule = schedule({ calendarExpired: true, agency: 'Operadora', cutoverWarning: { effectiveDate: '1/9', feedLabel: 'NAP', referenceUrl: 'https://example.test/h' } });
    await setLang(code);
    await open({ direction: '0', stops: STOPS });
    await settle();
    const note = $('#line-schedule-under-map .sched-note-cutover');
    for (const part of ['Operadora', '1/9', 'NAP']) expect(note.textContent).toContain(part);
    const link = note.querySelector('a')!;
    expect(link.getAttribute('href')).toBe('https://example.test/h');
    expect(link.textContent).not.toMatch(/^schedule\./);
    expect($$('#line-schedule-under-map .sched-note')).toHaveLength(1);
  });

  it('is a plain note for an expired calendar alone', async () => {
    server.schedule = schedule({ calendarExpired: true });
    await open({ direction: '0', stops: STOPS });
    await settle();
    expect(text('#line-schedule-under-map .sched-note')).not.toBe('');
    expect($('#line-schedule-under-map .sched-note-cutover')).toBeNull();
  });
});

describe('line banner', () => {
  it('opens the line picker, except through the website link', async () => {
    await open({ direction: '0', stops: STOPS, operatorWebsite: 'https://example.test/linia.pdf' });
    const opened = vi.spyOn(dialogs, 'openLinePicker');
    const dispose = render(() => <LineBanner />, document.body.appendChild(document.createElement('div')));
    await settle();
    const link = $('#line-selector-current-info a');
    link.addEventListener('click', (e) => e.preventDefault());
    click(link);
    expect(opened).not.toHaveBeenCalled();
    click('#active-line-title');
    expect(opened).toHaveBeenCalledTimes(1);
    dispose();
  });
});

describe('shared links and empty routes', () => {
  it.each([['a stop without a position', 'S9'], ['a stop nobody knows', 'nowhere']])('only targets %s', async (_name, wanted) => {
    const map = fakeMap();
    pending.stop = wanted;
    await open({ direction: '0', stops: [...STOPS, { id: 'S9', name: 'Lluny', seq: 9 } as LineStop] });
    await new Promise((r) => setTimeout(r, 600));
    flush();
    // Kept as the visitor's choice; the board shows a stop of the route meanwhile.
    expect(line.savedTargetStopId()).toBe(wanted);
    expect(map.focusStop).not.toHaveBeenCalled();
    expect(dialogs.inspectedStop()).toBeNull();
  });

  it('draws a direction without stops', async () => {
    await open({ direction: '0', stops: [] });
    expect($$('.schematic-station-item')).toHaveLength(0);
  });
});

describe('line not found', () => {
  it('is a described dialog that takes the focus, makes the page inert and leaves with Escape', async () => {
    // jsdom has no layout: without boxes nothing counts as visible.
    vi.spyOn(HTMLElement.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
    document.body.innerHTML = '<main><input id="landing-hero-search-input"></main><div id="host"></div>';
    window.history.replaceState(null, '', '/#l999999');
    const dispose = render(() => <LineNotFoundDialog />, $('#host'));
    followAddress(true);
    await settle();
    const overlay = $('#line-not-found-overlay');
    expect([overlay.getAttribute('aria-labelledby'), overlay.getAttribute('aria-describedby')]).toEqual(['line-not-found-title', 'line-not-found-desc']);
    await until(() => document.activeElement?.id === 'line-not-found-back');
    expect(document.activeElement!.id).toBe('line-not-found-back');
    expect($('main').inert).toBe(true);
    const title = text('#line-not-found-title');
    await setLang('en');
    await settle();
    expect(text('#line-not-found-title')).not.toBe(title);
    document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    await settle();
    expect(window.location.hash).toBe('');
    expect($('main').inert).toBeFalsy();
    expect(document.activeElement!.id).toBe('landing-hero-search-input');
    dispose();
  });
});
