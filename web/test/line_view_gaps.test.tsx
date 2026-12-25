/**
 * The whole line view: direction buttons, target card, cancelled stop, the stop dialog's alarm
 * and hub connections, shared links, and moving between lines while the cards stay.
 * Ported from: main_screen_tracking_vm (direction buttons, target card), modal_focus_manager
 * (hub toggle), app_sse_routing_offline (what a shared link names).
 */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { namespaces } from '../src/pages/home/Page';
import LineView from '../src/pages/home/line/LineView';
import { setStopsMode } from '../src/pages/home/line/stops/mode';
import { StopDialog } from '../src/pages/home/line/StopDialog';
// Its code loads with the first stop: read before the tests, which count turns and not time.
import '../src/pages/home/line/panel/StopDialogBody';
import { activeAlarm, clearAlarm } from '../src/pages/home/state/alarm';
import { closeStop, inspectStop, inspectedStop } from '../src/pages/home/state/dialogs';
import * as line from '../src/pages/home/state/line';
import { followAddress, openLine, pending, routeNow, setDirection } from '../src/pages/home/state/route';
import { clearSharedCache } from '../src/shared/api/client';
import { initI18n, setLang, t } from '../src/shared/i18n/runtime';
import { deferred, reply, until } from './helpers';

// The real map has its own suites; Leaflet's zoom timers would outlive these short-lived views.
vi.mock('../src/map/lineMap', () => ({
  createLineMap: () => ({
    showLine() {}, setVehicles() {}, selectVehicle() {}, showTrail() {}, clearTrail() {}, focusStop() {}, fitRoute() {},
    setSpeeds() {}, clear() {}, setTheme() {}, refreshSize() {}, destroy() {},
  }),
}));

const stop = (n: number, extra: Record<string, unknown> = {}) =>
  ({ id: `s${n}`, name: `Parada ${n}`, seq: n, lat: 41.53 + n * 0.004, lon: 2.44, ...extra });
const townStops = [stop(1, { isCancelled: true }), stop(2, { mouteStopId: 'M2' }), stop(3)];
const departure = { departureTime: '12:05', minutesAway: 3, destination: 'Gamma', isRealTime: true, vehicleId: 'B-7' };
const directions = [{ dirId: '1', name: 'Cap a <Centre>' }, { dirId: '2', name: 'Circular "Nord"' }];

/** What each request answers; a test may hold the answers of one line back. */
let requests: string[] = [];
let held: { prefix: string; wait: Promise<void> } | null = null;
let connections: unknown[] = [];
let noDepartures = false;
let sourceDown = false;

function body(url: string): unknown {
  if (url.startsWith('/api/ready')) return { status: 'ready' };
  if (url.startsWith('/api/hub/connections')) return { connections };
  if (url.includes('/stats')) return { success: true, stats: { totalVisits: 40, latePct: 8, avgDelayMins: 1 } };
  if (url.includes('/schedule') || url.includes('/trail')) return { success: false };
  if (url.includes('/target-eta')) {
    const wanted = townStops.find((s) => url.includes(`stopId=${s.id}`) || url.includes(`stopId=${String((s as { mouteStopId?: string }).mouteStopId)}`)) ?? townStops[1]!;
    return {
      success: true,
      data: {
        targetStop: wanted, nextBus: noDepartures ? null : departure, upcomingDepartures: noDepartures ? [] : [departure],
        directionName: 'Cap a <Sud>', calendarInfo: { calendarTag: 'FEINER <2026>' },
      },
    };
  }
  if (url.includes('/stop/')) return { success: true, data: { departures: noDepartures ? [] : [departure], ...(sourceDown ? { sourceDown } : {}), stop: { name: 'Parada', lat: 41.5, lon: 2.4 } } };
  const town = /^\/api\/line\/(\d+)\?direction=(\w+)/.exec(url);
  if (town) {
    const single = town[1] === '94';
    return {
      success: true,
      data: {
        id: town[1], code: `L${town[1]}`, name: 'Serra', color: '#e11d48', agency: 'Mataró Bus', stops: townStops, direction: town[2],
        directions: single ? [] : directions,
        activeBuses: [{ vehicleId: 'B-7', lat: 41.538, lon: 2.44, isRealTime: true, fromSeq: 1 }],
        ...(single ? {} : { disruptions: [{ title: 'Obres', severity: 'warning', linesAffected: [town[1]] }] }),
      },
    };
  }
  if (url.startsWith('/api/line/fgc')) {
    const turning = url.includes('L7') || url.includes('L8');
    const down = url.includes('L8');
    return {
      success: true,
      data: {
        id: turning ? 'L7' : 'L6', lineRef: turning ? 'fgc:L7' : 'fgc:L6', code: turning ? 'L7' : 'L6', mode: 'rail', agencyId: 'fgc', stops: townStops,
        activeBuses: turning ? [] : [{ vehicleId: 't1', lat: 41.5, lon: 2.4, toStop: 'Parada 2', destination: 'Parada 3', delayStatus: 'delayed', delayMins: 20 }],
        railData: { staleTrains: 1, attribution: 'FGC', ...(down ? { feedDown: true } : {}) },
        turnaround: turning ? { fromDestination: 'A', terminusName: 'B', etaMinutes: 4, etaTime: '12:10' } : undefined,
        railAlerts: turning ? [] : [{ header: 'Obres', description: 'x' }],
      },
    };
  }
  return { success: false };
}

let dispose: (() => void) | undefined;
let stopLine: () => void;
const $ = <T extends HTMLElement = HTMLElement>(s: string) => document.querySelector<T>(s)!;
const $$ = <T extends HTMLElement = HTMLElement>(s: string) => [...document.querySelectorAll<T>(s)];
const text = (s: string) => $(s)?.textContent ?? '';
const click = (s: string | HTMLElement) => { (typeof s === 'string' ? $(s) : s).click(); flush(); };
const settle = async (check: () => boolean) => {
  await until(() => { flush(); return check(); });
  expect(check()).toBe(true);
};
const geolocation = () => {
  const api = { watchPosition: vi.fn(() => 7), clearWatch: vi.fn() };
  Object.defineProperty(navigator, 'geolocation', { configurable: true, value: api });
  return api;
};

async function open(id: string, dir: string | null = null): Promise<void> {
  openLine(id, dir);
  line.showLine();
  await settle(() => !line.loadingLine() && line.lineViewNow()?.line === id && line.arrivals().status !== 'loading');
}
function mount(): void {
  dispose = render(() => <><LineView active /><StopDialog /></>, document.body);
  flush();
}

beforeAll(async () => {
  Element.prototype.scrollIntoView = vi.fn();
  window.scrollTo = () => {};
  await initI18n(namespaces);
});
beforeEach(async () => {
  localStorage.clear();
  clearSharedCache();
  requests = [];
  held = null;
  connections = [];
  noDepartures = sourceDown = false;
  document.body.innerHTML = '';
  window.history.replaceState(null, '', '/');
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    requests.push(String(url));
    if (held && String(url).startsWith(held.prefix)) await held.wait;
    return reply(body(String(url)));
  }));
  await setLang('en');
  setStopsMode('schematic');
  stopLine = line.startLine();
});
afterEach(() => {
  closeStop();
  clearAlarm();
  stopLine();
  flush();
  dispose?.();
  dispose = undefined;
});

describe('direction buttons', () => {
  it('names each direction in the visitor language, as text, and marks the open one', async () => {
    // Line 93 is not in the built-in catalogue, whose names would come first.
    await open('93', '1');
    mount();
    const buttons = () => $$('#direction-toggle-group .btn-direction');
    expect(buttons().map((b) => b.dataset['dirId'])).toEqual(['1', '2', 'both']);
    expect(buttons().map((b) => b.textContent)).toEqual(['Towards <Centre>', 'Circular "Nord"', 'Both directions']);
    expect($('#direction-toggle-group').querySelector('centre')).toBeNull();
    expect(buttons().map((b) => b.classList.contains('active'))).toEqual([true, false, false]);
    expect(text('#countdown-label')).toMatch(/\d+/);

    click(buttons()[1]!);
    expect(routeNow().direction).toBe('2');
    line.showLine();
    flush();
    expect(buttons()[1]!.classList).toContain('loading');
    await settle(() => !line.loadingLine());
    expect(buttons()[1]!.classList).not.toContain('loading');
    expect(buttons().map((b) => b.classList.contains('active'))).toEqual([false, true, false]);

    await setLang('ca');
    await settle(() => buttons()[0]!.textContent === 'Cap a <Centre>');
  });

  it('a line without directions has one button', async () => {
    await open('94');
    mount();
    expect($$('#direction-toggle-group .btn-direction').map((b) => [b.dataset['dirId'], b.textContent])).toEqual([['1', 'One direction / circular']]);
  });
});

describe('target card', () => {
  it('shows the stop, its direction and calendar as text, and what can be done with it', async () => {
    await open('3', '1');
    mount();
    await settle(() => text('#target-stop-title') === 'Parada 2');
    expect(text('#target-stop-code')).toBe('s2');
    expect(text('#target-direction-sub')).toContain('Cap a <Sud>');
    expect(text('.calendar-tag-badge')).toContain('FEINER <2026>');
    expect($('#target-direction-sub').querySelector('sud')).toBeNull();
    expect(text('#target-operator-name')).toBe('Mataró Bus');
    // The picker's value is the operator's own stop id.
    expect($<HTMLSelectElement>('#target-stop-select').value).toBe('M2');
    expect($('#target-maps-link').getAttribute('href')).toBe(`https://www.google.com/maps/search/?api=1&query=${townStops[1]!.lat},2.44`);
    expect($('#btn-target-plan-from').getAttribute('href')).toBe(`/plan?from=Parada+2&fromStop=s2&fromLat=${townStops[1]!.lat}&fromLon=2.44`);
    expect($('#btn-target-plan-from').title).toContain('Parada 2');

    const fav = $('#btn-target-toggle-fav');
    expect([fav.getAttribute('aria-pressed'), text('#target-fav-star')]).toEqual(['false', '☆']);
    click(fav);
    expect([fav.getAttribute('aria-pressed'), text('#target-fav-star'), fav.classList.contains('is-favorite')]).toEqual(['true', '⭐', true]);
    click(fav);
    expect(fav.getAttribute('aria-pressed')).toBe('false');
  });

  it('keeps its place while the answer is on its way', async () => {
    const gate = deferred<void>();
    // A line no test opened before: nothing is known of its stops.
    held = { prefix: '/api/line/96', wait: gate.promise };
    openLine('96', '1');
    line.showLine();
    mount();
    expect($('#eta-big-display .eta-loading-box')).not.toBeNull();
    expect($('#eta-clock-display .cockpit-val-loading')).not.toBeNull();
    expect($('#eta-status-pill').className).toBe('eta-status-pill');
    expect($('#departures-list-container .departures-loading-placeholder')).not.toBeNull();
    expect(text('#dep-count-badge')).toBe('...');
    gate.resolve();
    await settle(() => !line.loadingLine());
  });
});

describe('cancelled stop', () => {
  it('warns above the departures of a stop that is not served, and of no other', async () => {
    await open('3', '1');
    mount();
    expect($('.cancelled-stop-banner')).toBeNull();
    line.chooseTarget('s1');
    await settle(() => $('.cancelled-stop-banner') !== null);
    expect(text('.cancelled-stop-banner strong')).not.toBe('');
    line.chooseTarget('s3');
    await settle(() => $('.cancelled-stop-banner') === null);
  });
});

describe('stop dialog', () => {
  const inspect = async (id: string) => {
    inspectStop({ id, name: `Parada ${id.slice(1)}`, seq: Number(id.slice(1)) });
    await settle(() => text('#modal-departures-count-badge') === '1 departure');
  };

  it('the alarm button follows the stop it was set on and switches off again', async () => {
    const geo = geolocation();
    const requestPermission = vi.fn(async () => 'granted');
    vi.stubGlobal('Notification', Object.assign(vi.fn(), { permission: 'default', requestPermission }));
    await open('3', '1');
    mount();
    await inspect('s2');
    const button = () => $('#modal-proximity-alarm-btn');
    const state = () => [button().classList.contains('active'), text('#modal-alarm-btn-text')];
    const off = state()[1];
    click(button());
    // The position of the departures answer, as the Google Maps link uses it.
    expect(activeAlarm()).toMatchObject({ id: 's2', name: 'Parada 2', lat: 41.5, lon: 2.4 });
    expect(requestPermission).toHaveBeenCalledTimes(1);
    expect(state()[0]).toBe(true);
    expect(state()[1]).not.toBe(off);

    click('#modal-next-stop-btn');
    await settle(() => text('#modal-stop-title') === 'Parada 3');
    expect(state()).toEqual([false, off]);
    click(button());
    expect(activeAlarm()?.id).toBe('s3');
    expect(geo.clearWatch).toHaveBeenCalledTimes(1);
    click(button());
    expect([activeAlarm(), geo.watchPosition.mock.calls.length, geo.clearWatch.mock.calls.length]).toEqual([null, 2, 2]);
    expect(state()).toEqual([false, off]);
  });

  it('lists the other lines nearby, three until opened, and takes the visitor to one', async () => {
    connections = Array.from({ length: 14 }, (_, i) => ({
      lineId: i === 0 ? '4' : `x${i}`, code: `<C${i}>`, agency: 'Op', stopId: i === 0 ? 's3' : undefined, stopName: 'Plaça', distanceMeters: 40.4,
    }));
    await open('3', '1');
    mount();
    await inspect('s2');
    await settle(() => $$('.modal-hub-pill').length > 0);
    expect(requests).toContain(`/api/hub/connections?lat=${townStops[1]!.lat.toFixed(6)}&lon=2.440000&radius=180&excludeLineId=3`);
    expect($('#modal-hub-connections').hidden).toBe(false);
    expect($$('.modal-hub-pill')).toHaveLength(12);
    expect($$('.modal-hub-pill--extra')).toHaveLength(9);
    expect(text('.modal-hub-pill-code')).toBe('<C0>');
    expect($('.modal-hub-pill').title).toBe('Op — Plaça · 40 m');
    const toggle = () => $('.modal-hub-toggle');
    expect([toggle().getAttribute('aria-expanded'), toggle().getAttribute('aria-controls'), text('.modal-hub-toggle-count')]).toEqual(['false', 'modal-hub-pills', '+9']);
    expect(toggle().getAttribute('aria-label')).toContain('9');
    click(toggle());
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    expect($('#modal-hub-connections').classList).toContain('is-expanded');
    expect($('.modal-hub-toggle-count').hidden).toBe(true);

    click($$('.modal-hub-pill')[0]!);
    expect(inspectedStop()).toBeNull();
    expect(routeNow().line).toBe('4');
    line.showLine();
    await settle(() => line.targetStopId() === 's3' && !line.loadingLine());
  });

  it('offers no connections for a stop without a position', async () => {
    await open('3', '1');
    mount();
    inspectStop({ id: 'unknown' });
    await settle(() => text('#modal-departures-count-badge') === '1 departure');
    expect($('#modal-hub-connections').hidden).toBe(true);
    expect(requests.some((u) => u.startsWith('/api/hub/'))).toBe(false);
  });
});

describe('shared link', () => {
  it('opens its line, marks the bus it names and opens the stop it names', async () => {
    window.history.replaceState(null, '', '/#l3?bus=7&stop=parada%203&dir=1');
    followAddress(true);
    line.showLine();
    mount();
    await settle(() => !line.loadingLine());
    await new Promise((r) => setTimeout(r, 450));
    await settle(() => inspectedStop()?.id === 's3');
    expect(pending).toEqual({});
    expect($('.schematic-bus-chip[data-vehicle-id="B-7"]').classList).toContain('spotlight-active');
    expect(line.selectedVehicle()).toBe('B-7');
    expect(line.targetStopId()).toBe('s3');
    expect(text('#app-toast-container')).toContain('B-7');
  });

  it('waits for the fresh vehicles of a line that was open before', async () => {
    await open('3', '1');
    mount();
    await open('4');
    const gate = deferred<void>();
    held = { prefix: '/api/line/3', wait: gate.promise };
    window.history.replaceState(null, '', '/#l3?bus=B-7&dir=1');
    followAddress(true);
    line.showLine();
    flush();
    await new Promise((r) => setTimeout(r, 450));
    expect(pending.bus).toBe('B-7');
    gate.resolve();
    await settle(() => !line.loadingLine());
    await new Promise((r) => setTimeout(r, 450));
    flush();
    expect(line.selectedVehicle()).toBe('B-7');
  });
});

describe('moving between lines', () => {
  it('every card goes ready, loading, ready without throwing', async () => {
    const errors = vi.spyOn(console, 'error');
    connections = [{ lineId: '4', code: 'L4' }];
    await open('3', '1');
    mount();
    for (const next of ['4', 'fgc:L6', 'fgc:L7', '3', 'fgc:L6', '4', '3']) {
      // With the stop dialog and the rail drawer open: they stay while the data goes away.
      inspectStop({ id: 's2', name: 'Parada 2', seq: 2 });
      await settle(() => text('#modal-departures-count-badge') !== '');
      click('#btn-view-disruption-details');
      closeStop();
      click('#btn-stops-mode-list');
      const gate = deferred<void>();
      held = { prefix: `/api/line/${encodeURIComponent(next)}`, wait: gate.promise };
      clearSharedCache();
      openLine(next, '1');
      line.showLine();
      flush();
      inspectStop({ id: 's2', name: 'Parada 2', seq: 2 });
      flush();
      gate.resolve();
      await settle(() => !line.loadingLine() && line.arrivals().status !== 'loading');
      await settle(() => text('#dep-count-badge') !== '...');
      closeStop();
      click('#btn-stops-mode-schematic');
      expect(text('#active-line-badge')).toBe(next.replace('fgc:', '').replace(/^(\d)/, 'L$1'));
    }
    setDirection('both');
    line.showLine();
    await settle(() => !line.loadingLine());
    expect(errors).not.toHaveBeenCalled();
  });
});

describe('nothing due', () => {
  it('is said on the card and in the stop dialog', async () => {
    noDepartures = true;
    mount();
    await open('95', '1');
    await settle(() => $('#departures-list-container .departure-item--empty') !== null);
    expect(text('#departures-list-container .departure-item--empty')).toBe(t('dep.none'));
    inspectStop({ id: 's2', name: 'Parada 2', seq: 2 });
    await settle(() => $('.modal-departures-empty') !== null);
    expect(text('.modal-departures-empty')).toBe(t('modal.none'));
  });

  it('is not said when the operator does not answer: card, countdown and stop dialog', async () => {
    noDepartures = sourceDown = true;
    mount();
    await open('fgc:L7');
    await settle(() => document.body.textContent.includes(t('service.silent')));
    expect(text('#departures-list-container .rail-departures-note')).toBe(t('stop.noAnswer'));
    expect(text('#dep-count-badge')).toBe('—');
    expect(document.body.textContent).not.toContain(t('rail.noDepartures'));
    inspectStop({ id: 's2', name: 'Parada 2', seq: 2 });
    await settle(() => $('#modal-departures-list .service-note') !== null);
    expect(text('#modal-departures-list')).toBe(t('service.silent'));
  });

  it('is not said of trains when the feed is what is missing', async () => {
    const note = () => $$('.rail-departures-note').map((e) => e.textContent).join(' ');
    mount();
    await open('fgc:L7');
    await settle(() => note().includes(t('rail.listNone')));
    await open('fgc:L8');
    await settle(() => note().includes(t('rail.feedDown')));
    expect(note()).not.toContain(t('rail.listNone'));
  });
});
