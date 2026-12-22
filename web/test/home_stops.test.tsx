/**
 * The stops card, the timetable and the track section, driven through the real components.
 * Ported from: route_timeline_renderer, stops_browser_render_guard, the stops/schedule/timeline
 * parts of main_stops_browser_focus_listeners and app_schematic_favs_card_order, and
 * native_button_cards (stop, station and vehicle buttons).
 */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ScheduleCard } from '../src/pages/home/line/schedule/ScheduleCard';
import { highlightVehicle } from '../src/pages/home/line/stops/sharedLink';
import { setStopsMode } from '../src/pages/home/line/stops/mode';
import { StopsCard } from '../src/pages/home/line/stops/StopsCard';
import { TrackSection } from '../src/pages/home/line/track/TrackSection';
import { closeStop, inspectedStop } from '../src/pages/home/state/dialogs';
import * as line from '../src/pages/home/state/line';
import { connectLineMap } from '../src/pages/home/state/lineMap';
import { followAddress, openLine, pending, routeNow } from '../src/pages/home/state/route';
import type { LineMap } from '../src/map/types';
import { clearSharedCache } from '../src/shared/api/client';
import type { LineData, LineStop, Vehicle } from '../src/shared/api/line';
import type { LineSchedule } from '../src/shared/api/schedule';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { reply, until } from './helpers';

const $ = <T extends HTMLElement = HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
const $$ = <T extends HTMLElement = HTMLElement>(selector: string) => [...document.querySelectorAll<T>(selector)];
const text = (selector: string) => $(selector)?.textContent ?? '';
const click = (target: string | Element) => {
  (typeof target === 'string' ? $(target) : target).dispatchEvent(new MouseEvent('click', { bubbles: true }));
  flush();
};
const type = (value: string) => {
  const input = $<HTMLInputElement>('#stop-search-input');
  input.value = value;
  input.dispatchEvent(new InputEvent('input', { bubbles: true }));
  flush();
};
const change = (selector: string, value: string) => {
  const select = $<HTMLSelectElement>(selector);
  select.value = value;
  select.dispatchEvent(new Event('change', { bubbles: true }));
  flush();
};
async function settle(): Promise<void> {
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
  flush();
}

// About 500 m apart along the meridian.
const stop = (n: number, extra: Partial<LineStop> = {}): LineStop => ({ id: `S${n}`, name: `Parada ${n}`, seq: n, lat: 41.5 + n * 0.0045, lon: 2.4, ...extra });
const STOPS = [stop(1), stop(2), stop(3), stop(4), stop(5)];
const near = (n: number, metres = 10) => 41.5 + n * 0.0045 + metres / 111320;
const bus = (id: string, extra: Partial<Vehicle> = {}): Vehicle => ({ vehicleId: id, lat: near(1), lon: 2.4, isRealTime: true, ...extra });

let lineId = '';
let lines = 40;
let data: LineData;
let schedule: LineSchedule | null;
let requests: string[] = [];
let cleanup: Array<() => void> = [];
let unmount: (() => void) | undefined;

function fakeMap() {
  const map = {
    showLine: vi.fn(), setVehicles: vi.fn(), selectVehicle: vi.fn(), showTrail: vi.fn(), clearTrail: vi.fn(), focusStop: vi.fn(),
    fitRoute: vi.fn(), setTraffic: vi.fn(), clear: vi.fn(), setTheme: vi.fn(), refreshSize: vi.fn(), destroy: vi.fn(),
  } satisfies LineMap;
  cleanup.push(connectLineMap(map));
  return map;
}

/** Opens a line that was never opened before, with the three cards on it. */
async function open(lineData: LineData, dir = '0', id = String(++lines)): Promise<void> {
  unmount?.();
  document.body.innerHTML = '';
  lineId = id;
  data = lineData;
  openLine(lineId, dir);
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
async function refresh(next: LineData): Promise<void> {
  data = next;
  await line.refresh();
  await settle();
}

beforeEach(async () => {
  localStorage.clear();
  document.body.innerHTML = '';
  clearSharedCache();
  schedule = null;
  requests = [];
  Element.prototype.scrollIntoView = vi.fn();
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    requests.push(String(url));
    if (url.includes('/schedule')) return reply(schedule ? { success: true, data: schedule } : { success: false });
    if (url.includes('target-eta') || url.includes('/trail')) return reply({ success: false });
    if (url.startsWith('/api/line/')) return reply({ success: true, data });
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

const chipsIn = (selector: string) => $$(`${selector} .schematic-bus-chip`).map((c) => c.dataset['vehicleId']);
const docked = (i: number, dir = '0') => `.schematic-docked-buses-container[data-dir-id="${dir}"][data-stop-idx="${i}"]`;
const segment = (i: number, dir = '0') => `.schematic-segment-buses[data-dir-id="${dir}"][data-stop-idx="${i}"]`;

describe('thermometer', () => {
  it('draws stops, hubs, target, cancelled stops and every vehicle where it is', async () => {
    const stops = [
      stop(1, { code: '1016', zone: 'Centre' }), stop(2, { isCancelled: true }), stop(3, { isCancelled: true, divertedBy: 'Obres' }), stop(4),
    ];
    localStorage.setItem('unused', '1');
    await open({
      code: 'L3', color: '#e11d48', direction: '0', directionName: 'Cap a <b>Sud</b>', stops,
      activeBuses: [
        bus('V1', { vehicleRef: '2670', delayMins: 0, isHybrid: true }),
        bus('V2', { lat: near(1, 220), delayMins: 2, speedKmh: 24.6, propulsion: 'hybrid' }),
        bus('V3', { lat: near(2, 0), delayMins: 6, propulsionBadge: 'Hybrid VI' }),
        // Past the last stop: it belongs to the stretch that ends there.
        bus('V4', { lat: near(4, 220), delayMins: null, isRealTime: false }),
        bus('V5', { lat: 'bad' as unknown as number, lon: null as unknown as number }),
      ],
    });
    expect(text('#stops-total-count')).toBe('4');
    expect($('.schematic-dir-title').innerHTML).toBe('Cap a &lt;b&gt;Sud&lt;/b&gt;');
    expect(text('.schematic-line-tag')).toBe('L3');
    expect($('.schematic-node-circle').classList).toContain('hub-circle');
    expect(text('.schematic-node-hub-icon')).toBe('🚆');
    expect(text('.schematic-hub-badge')).toContain('Rodalies Renfe R1/RG1');
    expect($$('.schematic-cancelled-badge').map((n) => n.textContent)).toEqual(['❌ Anul·lada', '↪ Desviada']);
    expect($$('.schematic-station-item.is-terminus')).toHaveLength(2);
    expect(text('.stops-dir-count-pill')).toBe('4 parades');

    expect(chipsIn(docked(0))).toEqual(['V1']);
    expect(chipsIn(segment(0))).toEqual(['V2']);
    expect(chipsIn(docked(1))).toEqual(['V3']);
    expect(chipsIn(segment(2))).toEqual(['V4']);
    expect($$('.schematic-bus-chip')).toHaveLength(4);
    const chip = (id: string) => $(`.schematic-bus-chip[data-vehicle-id="${id}"]`);
    expect(chip('V1').className).toBe('schematic-bus-chip docked delay-on-time');
    expect(chip('V1').textContent).toContain('#2670');
    expect(chip('V1').textContent).toContain('Híbrid Eco');
    expect(chip('V2').className).toBe('schematic-bus-chip in-transit delay-warning');
    expect(chip('V2').textContent).toContain('25 km/h');
    expect(chip('V2').textContent).toContain('+2 min');
    expect(chip('V3').className).toBe('schematic-bus-chip docked delay-late');
    expect(chip('V3').textContent).toContain('Hybrid VI');
    expect(chip('V4').className).toBe('schematic-bus-chip in-transit delay-neutral');
    expect(chip('V4').textContent).toContain('Estimació');
    expect(text('.schematic-header-summary .schematic-bus-active-count')).toBe(' 5 busos actius');
    // Native buttons, each action its own.
    expect(chip('V1').querySelector(':scope > button.schematic-bus-chip-main')).not.toBeNull();
    expect(chip('V1').querySelector(':scope > button.btn-share-bus')!.getAttribute('aria-label')).toBe('Compartir enllaç en directe del Bus #V1');
    expect($('.schematic-content-col > button.schematic-station-btn + .schematic-docked-buses-container')).not.toBeNull();
  });

  it('keeps the rows, the chips, focus and scroll when a refresh only moves vehicles', async () => {
    const view = (buses: Vehicle[]): LineData => ({ direction: '0', stops: STOPS, activeBuses: buses });
    await open(view([bus('2670')]));
    const rows = $$('.schematic-stop-block');
    const chip = $('.schematic-bus-chip');
    const main = chip.querySelector<HTMLButtonElement>('.schematic-bus-chip-main')!;
    main.focus();
    $('#stops-schematic-scroll').scrollTop = 120;

    await refresh(view([bus('2670', { lat: near(4) })]));
    expect($$('.schematic-stop-block')).toEqual(rows);
    expect(chipsIn(docked(0))).toEqual([]);
    expect($(`${docked(3)} .schematic-bus-chip`)).toBe(chip);
    expect(document.activeElement).toBe(main);
    expect($('#stops-schematic-scroll').scrollTop).toBe(120);

    await refresh(view([bus('2670', { lat: near(3, 200), speedKmh: 34, delayMins: 6 }), bus('2671'), bus('2672')]));
    expect($(`${segment(2)} .schematic-bus-chip`)).toBe(chip);
    expect(chip.textContent).toContain('34 km/h');
    expect(chip.textContent).toContain('+6 min');
    expect(chip.classList).toContain('delay-late');
    expect(chipsIn(docked(0))).toEqual(['2671', '2672']);
    expect(text('.schematic-header-summary .schematic-bus-active-count')).toBe(' 3 busos actius');

    // The stream moves them without the page's signals.
    await refresh(view([]));
    expect($$('.schematic-bus-chip')).toHaveLength(0);
    expect($$('.schematic-stop-block')).toEqual(rows);
  });

  it('splits both directions by id, destination and nearness, and follows the language', async () => {
    const one = [stop(1), stop(2)];
    const two = [{ ...stop(5), name: 'Plaça Tereses', code: '1060' }, { ...stop(6), name: 'Mataró Parc' }];
    await open({
      code: 'L1', direction: 'both',
      allDirections: [{ dirId: '0', name: 'Cap a Centre Nord', stops: one }, { dirId: '1', name: 'Cap a Mataró Parc', stops: two }],
      activeBuses: [
        bus('B1', { direction: '1', lat: near(5) }),
        bus('B2', { destination: 'Centre Nord' }),
        bus('B3', { lat: near(5, 20) }),
        bus('B4', { lat: null as unknown as number, lon: null as unknown as number, isRealTime: false }),
      ],
    }, 'both');
    expect(chipsIn('#schematic-group-0')).toEqual(['B2']);
    expect(chipsIn('#schematic-group-1')).toEqual(['B1', 'B3']);
    const count = (dir: string) => text(`#schematic-group-${dir} .schematic-bus-active-count`);
    expect([count('0'), count('1')]).toEqual([' 2 busos actius', ' 2 busos actius']);
    expect(text('#stops-total-count')).toBe('4 (2 + 2)');
    expect(text('.schematic-dir-title')).toContain('2 recorreguts, 4 parades');
    expect($$('.btn-dir-jump').map((b) => b.dataset['dirTarget'])).toEqual(['schematic-group-0', 'schematic-group-1']);
    expect($$('.stops-dir-icon').map((n) => n.textContent)).toEqual(['➔', '⬅']);

    const rows = $$('.schematic-stop-block');
    await setLang('en');
    await settle();
    expect($$('.schematic-stop-block')).toEqual(rows);
    expect(count('0')).toBe(' 2 active buses');
    expect(text('.schematic-dir-title')).not.toContain('recorreguts');

    click('#schematic-group-1 .btn-select-dir-view');
    expect(routeNow().direction).toBe('1');
  });

  it('falls back to the second list of stops and keeps a vehicle at 0,0', async () => {
    await open({
      direction: 'both', directionName: 'Anada', stops: [stop(1, { lat: 0, lon: 0 })], secondaryStops: [stop(2)],
      activeBuses: [bus('Z', { lat: 0, lon: 0, direction: '0' })],
    }, 'both');
    expect($$('.schematic-dir-section').map((s) => s.id)).toEqual(['schematic-group-0', 'schematic-group-1']);
    expect(text('#schematic-group-1 .stops-dir-name')).toBe('Sentit 2');
    const chip = $(`${docked(0)} .schematic-bus-chip`);
    expect([chip.dataset['lat'], chip.dataset['lon']]).toEqual(['0', '0']);
  });

  it('says when there are no stops, and clears old rows', async () => {
    await open({ direction: '0', stops: STOPS });
    await refresh({ direction: '0', stops: [] });
    expect($$('.schematic-stop-block')).toHaveLength(0);
    expect(text('#stops-schematic-scroll .u-state-box')).toBe('Sense parades disponibles');
    expect(text('#stops-total-count')).toBe('0');
    await refresh({ direction: '0', stops: STOPS });
    expect($$('.schematic-stop-block')).toHaveLength(5);
  });

  it('opens a stop, shows and shares a vehicle, and highlights the one of a link', async () => {
    const map = fakeMap();
    const write = vi.fn(async (_url: string) => {});
    vi.stubGlobal('isSecureContext', true);
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: write } });
    await open({ direction: '0', stops: STOPS, activeBuses: [bus('2670')] });

    click('.schematic-station-btn[data-stop-id="S2"]');
    expect(inspectedStop()).toMatchObject({ id: 'S2', name: 'Parada 2', direction: '0' });
    click('.schematic-bus-chip-main');
    expect(map.selectVehicle).toHaveBeenCalledWith('2670', expect.objectContaining({ pan: true, at: { lat: near(1), lon: 2.4 } }));
    click('.btn-share-bus');
    await settle();
    expect(write).toHaveBeenCalledWith(expect.stringContaining(`#l${lineId}?bus=2670`));

    vi.useFakeTimers();
    highlightVehicle('9999');
    highlightVehicle('');
    expect(vi.getTimerCount()).toBe(0);
    highlightVehicle('2670');
    expect($('.schematic-bus-chip').classList).toContain('spotlight-active');
    vi.advanceTimersByTime(5999);
    expect($('.schematic-bus-chip').classList).toContain('spotlight-active');
    vi.advanceTimersByTime(1);
    expect($('.schematic-bus-chip').classList).not.toContain('spotlight-active');
    vi.useRealTimers();
  });
});

describe('tabs, search and list', () => {
  const rows = () => $$('#stops-list-scroll .stop-row-item');
  const shownRows = () => rows().filter((r) => r.style.display !== 'none').map((r) => r.dataset['stopId']);

  it('builds the list on demand, keeps it through refreshes and updates it in place', async () => {
    const view = (stops: LineStop[]): LineData => ({ direction: '0', stops });
    await open(view(STOPS));
    expect(rows()).toHaveLength(0);
    click('#btn-stops-mode-list');
    expect(rows()).toHaveLength(5);
    expect($('#stops-schematic-scroll').style.display).toBe('none');
    expect($('#btn-stops-mode-list').getAttribute('aria-selected')).toBe('true');
    expect($<HTMLInputElement>('#stop-search-input').placeholder).toBe('🔍 Filtrar llista de parades...');
    // Nothing is chosen yet: no row is marked.
    expect($$('.target-stop')).toHaveLength(0);
    const before = rows();
    for (let i = 0; i < 3; i++) await refresh(view(STOPS.map((s) => ({ ...s }))));
    expect(rows()).toEqual(before);

    line.chooseTarget('S1');
    await settle();
    expect(rows()[0]!.classList).toContain('target-stop');
    expect(rows()[0]!.textContent).toContain('⭐');
    await refresh(view([stop(1, { isCancelled: true }), stop(2, { boardOnly: true }), stop(3, { alightOnly: true, code: '77', zone: 'Nord' }), stop(4), stop(5)]));
    expect(rows()).toEqual(before);
    expect(rows()[0]!.classList).toContain('cancelled-stop');
    expect(text('#stops-list-scroll .stop-status-badge')).toBe('❌ Fora de servei');
    expect(rows()[1]!.querySelector('.stop-restriction-badge.is-board-only')!.textContent).toBe('Només pujada');
    expect(rows()[2]!.querySelector('.stop-restriction-badge.is-alight-only')!.textContent).toBe('Només baixada');
    expect(rows()[2]!.querySelector('.stop-row-zone')!.textContent).toBe('Nord • Codi: 77');
    expect(rows()[0]!.querySelector(':scope > button.stop-row-main + button.btn-inspect-stop')).not.toBeNull();

    await setLang('es');
    await settle();
    expect(rows()).toEqual(before);
    expect(text('#stops-list-scroll .stop-status-badge')).not.toContain('servei');

    click(rows()[3]!.querySelector('.btn-inspect-stop')!);
    expect(inspectedStop()).toMatchObject({ id: 'S4', name: 'Parada 4' });
    await refresh(view([]));
    expect(rows()).toHaveLength(0);
    expect(text('#stops-total-count')).toBe('0');
    await refresh(view(STOPS));
    expect(rows()).toHaveLength(5);
  });

  it('filters both views; Escape and the button clear the search', async () => {
    await open({ direction: '0', stops: [stop(1, { name: 'Plaça Nova' }), stop(2, { zone: 'Cerdanyola' }), stop(3)] });
    const blocks = () => $$('.schematic-stop-block').map((b) => b.className.replace('schematic-stop-block', '').trim());
    type('  Plaça ');
    expect(blocks()).toEqual(['schematic-match', 'schematic-dimmed', 'schematic-dimmed']);
    expect($('.schematic-match').scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'nearest' });
    expect($('#btn-clear-stop-search').style.display).toBe('flex');
    type('cerdanyola');
    expect(blocks()).toEqual(['schematic-dimmed', 'schematic-match', 'schematic-dimmed']);
    click('#btn-stops-mode-list');
    expect(shownRows()).toEqual(['S2']);
    $('#stop-search-input').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    flush();
    expect(shownRows()).toEqual(['S1', 'S2', 'S3']);
    type('s3');
    click('#btn-clear-stop-search');
    expect($<HTMLInputElement>('#stop-search-input').value).toBe('');
    expect(document.activeElement).toBe($('#stop-search-input'));
    expect(blocks()).toEqual(['', '', '']);
  });

  it('shows both directions as blocks, hiding a block without matches', async () => {
    await open({
      direction: 'both',
      allDirections: [{ dirId: '1', name: 'Anada', stops: [stop(1)] }, { dirId: '2', name: 'Tornada', stops: [stop(2), stop(3)] }],
    }, 'both');
    click('#btn-stops-mode-list');
    expect($$('.stops-dir-section').map((s) => s.id)).toEqual(['stops-group-1', 'stops-group-2']);
    expect(rows().map((r) => r.dataset['dirId'])).toEqual(['1', '2', '2']);
    type('parada 3');
    expect($$('.stops-dir-section').map((s) => s.style.display)).toEqual(['none', '']);
    type('');
    click('#stops-group-2 .btn-dir-jump, .btn-dir-jump[data-dir-target="stops-group-2"]');
    expect($('#stops-group-2').scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'start' });
    click(rows()[1]!.querySelector('.stop-row-main')!);
    expect(inspectedStop()).toMatchObject({ id: 'S2', direction: '2' });
    click('#stops-group-2 .btn-select-dir-view');
    expect(routeNow().direction).toBe('2');
  });

  it('moves between tabs with the keyboard; the timetable tab only exists on a wide map', async () => {
    await open({ direction: '0', stops: STOPS });
    const key = (name: string) => {
      $('#stops-view-mode-pills [aria-selected="true"]').dispatchEvent(new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true }));
      flush();
      return document.activeElement!.id.replace('btn-stops-mode-', '');
    };
    expect($<HTMLButtonElement>('#btn-stops-mode-schedule').hidden).toBe(true);
    expect([key('ArrowRight'), key('ArrowRight'), key('ArrowLeft'), key('Home'), key('End')]).toEqual(['list', 'schematic', 'list', 'schematic', 'list']);
    expect($$('#stops-view-mode-pills button').map((b) => b.tabIndex)).toEqual([-1, 0, -1]);
    $('#view-explorer-grid').classList.add('expanded-width');
    await settle();
    expect($<HTMLButtonElement>('#btn-stops-mode-schedule').hidden).toBe(false);
    expect(key('End')).toBe('schedule');
  });

  it('takes the bus, stop and search of a shared link once', async () => {
    const map = fakeMap();
    window.history.replaceState(null, '', '/#l90?bus=B-101&stop=parada%203&q=parada');
    followAddress(false);
    Object.assign(pending, { bus: 'B-101', stop: 'parada 3', query: 'parada' });
    await open({ code: 'L9', direction: '0', stops: STOPS, activeBuses: [bus('B-101')] });
    expect($<HTMLInputElement>('#stop-search-input').value).toBe('parada');
    expect(pending).toEqual({});
    await new Promise((r) => setTimeout(r, 450));
    await settle();
    expect(map.selectVehicle).toHaveBeenCalledWith('B-101', expect.objectContaining({ pan: true }));
    expect(map.focusStop).toHaveBeenCalledWith(STOPS[2]!.lat, 2.4, 'S3');
    expect(inspectedStop()).toMatchObject({ id: 'S3' });
    expect(line.targetStopId()).toBe('S3');
    expect(document.body.textContent).toContain('Seguint en directe el Bus #B-101 (L9)');

    pending.bus = '777';
    await refresh({ code: 'L9', direction: '0', stops: STOPS.map((s) => ({ ...s })), activeBuses: [] });
    await new Promise((r) => setTimeout(r, 450));
    expect(document.body.textContent).toContain('Bus #777 no localitzat');
  });
});

const day = (times: string[], headway: number | null = 15) => ({ times, count: times.length, first: times[0] ?? null, last: times.at(-1) ?? null, avgHeadwayMin: headway });
const timetable = (extra: Partial<LineSchedule> = {}): LineSchedule => ({
  todayDayType: 'weekday',
  directions: [
    {
      direction: '0', name: 'Cap a Nord', stops: [{ id: 'S1', name: 'Parada 1' }, { id: 'S9', name: '<i>Nou</i>' }], selectedStop: { id: 'S1', name: 'Parada 1' },
      days: { weekday: day(['00:05', '06:10', '07:10', '08:10', '09:10', '23:59']), saturday: day(['08:00', '09:15'], 75), sunday: day([], 0) },
    },
    { direction: '2', name: 'Sud', stops: [], days: { weekday: day(['10:00'], 120) } },
  ],
  ...extra,
});

describe('timetable', () => {
  const under = () => $('#line-schedule-under-map');
  const kpis = () => $$('.sched-kpi-val').map((n) => n.textContent);

  it('shows day types, figures, departures and the next one of today', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date(2026, 11, 22, 8, 0));
    schedule = timetable({ calendarExpired: true });
    await open({ direction: '0', stops: STOPS });
    expect($('#line-schedule-card').hidden).toBe(false);
    expect(under().querySelector('.sched-grid')!.classList).toContain('sched-grid-wide');
    expect(kpis()).toEqual(['00:05', '23:59', '6', 'cada 15 min']);
    expect($$('.sched-seg-count').map((n) => n.textContent)).toEqual(['6', '2', '0']);
    expect($$('.sched-time-chip.is-next').map((n) => [n.textContent, n.title])).toEqual([['08:10', 'Pròxim']]);
    expect(text('.sched-note')).toContain('ha caducat');
    expect(text('#line-schedule-summary')).toBe('· 00:05–23:59 · cada 15 min');

    click('[data-sched-day="saturday"]');
    expect(kpis()[3]).toBe('cada 1h 15m');
    expect($$('.is-next')).toHaveLength(0);
    expect(under().querySelector('.sched-grid')!.classList).not.toContain('sched-grid-wide');
    click('[data-sched-day="sunday"]');
    expect(text('#line-schedule-under-map .sched-empty')).toBe('Sense servei previst en aquest tipus de dia.');
    expect(kpis()[3]).toBe('—');

    change('#sched-dir-select', '2');
    await settle();
    click('[data-sched-day="weekday"]');
    expect(kpis()[3]).toBe('cada 2 h');
    change('#sched-dir-select', '0');
    await settle();
    expect(text('#sched-stop-select option:last-child')).toBe('#2 <i>Nou</i>');
    change('#sched-stop-select', 'S9');
    await settle();
    expect(requests.at(-1)).toBe(`/api/line/${lineId}/schedule?stopId=S9`);
    vi.useRealTimers();
  });

  it('follows the chosen target and folds the dock', async () => {
    schedule = timetable();
    await open({ direction: '0', stops: STOPS });
    const asked = () => requests.filter((u) => u.includes('/schedule'));
    expect(asked()).toEqual([`/api/line/${lineId}/schedule`]);
    await refresh({ direction: '0', stops: STOPS });
    expect(asked()).toHaveLength(1);
    line.chooseTarget('S2');
    await settle();
    expect(asked().at(-1)).toBe(`/api/line/${lineId}/schedule?stopId=S2`);

    click('#btn-toggle-schedule-dock');
    expect($('#line-schedule-card').classList).toContain('is-collapsed');
    expect($('#btn-schedule-dock-handle').getAttribute('aria-expanded')).toBe('false');
    expect(text('#schedule-dock-toggle-label')).toBe('Veure horari');
    click('#btn-schedule-dock-handle');
    expect($('#btn-toggle-schedule-dock').getAttribute('aria-expanded')).toBe('true');
    expect(text('#schedule-dock-toggle-label')).toBe('Ocultar');
  });

  it('moves into the tab on a wide map and back', async () => {
    schedule = timetable({
      cutoverWarning: { notices: { ca: 'Nou horari <oficial>' }, referenceUrl: 'javascript:alert(1)' },
      directions: [timetable().directions[0]!],
    });
    await open({ direction: '0', stops: STOPS });
    $('#view-explorer-grid').classList.add('expanded-width');
    await settle();
    expect($('#line-schedule-card').hidden).toBe(true);
    expect(under().textContent).toBe('');
    click('#btn-stops-mode-schedule');
    await settle();
    const tab = $('#stops-schedule-scroll');
    expect(tab.hidden).toBe(false);
    expect($('.stops-search-wrapper').hidden).toBe(true);
    expect(tab.querySelector('#sched-dir-select')).toBeNull();
    expect(tab.querySelector('.sched-grid-wide')).toBeNull();
    expect(tab.querySelector('.sched-note-cutover')!.textContent).toBe('Nou horari <oficial>');
    expect(tab.querySelector('.sched-note-link')).toBeNull();
    $('#view-explorer-grid').classList.remove('expanded-width');
    await settle();
    expect($('#line-schedule-card').hidden).toBe(false);
    expect($('#btn-stops-mode-schematic').getAttribute('aria-selected')).toBe('true');
    expect($<HTMLButtonElement>('#btn-stops-mode-schedule').hidden).toBe(true);
    expect(under().querySelector('.sched-grid')).not.toBeNull();
  });

  it('says when there is no timetable', async () => {
    await open({ direction: '0', stops: STOPS });
    expect(text('#line-schedule-under-map .sched-empty')).toBe('Horari complet no disponible per a aquesta línia.');
  });
});

describe('track section', () => {
  const nodes = (track = 0) => [...$$('.corridor-timeline-track')[track]!.querySelectorAll('.step-node')]
    .map((n) => `${n.className.replace('step-node', '').trim()}:${n.textContent}`);

  it('marks vehicle, passed and target stops and patches them in place', async () => {
    const view = (buses: Vehicle[], stops = STOPS): LineData => ({ code: 'L1', name: 'Circular', direction: '0', stops, activeBuses: buses });
    await open(view([bus('1', { fromSeq: 3, toSeq: 4 })]));
    expect(text('#corridor-title-text')).toBe('Recorregut L1: Circular');
    expect(nodes()).toEqual(['passed:✓', 'passed:✓', 'has-bus:🚌', 'has-bus:🚌', ':5']);
    expect($$('.corridor-step.passed')).toHaveLength(2);
    expect(text('.step-zone')).toBe('#1 • Parada');
    const track = $('.corridor-timeline-track');
    track.scrollLeft = 185;
    const steps = $$('.corridor-step');
    line.chooseTarget('S5');
    await refresh(view([bus('1', { fromSeq: 2, toSeq: 2 })]));
    expect($$('.corridor-step')).toEqual(steps);
    expect(nodes()).toEqual(['passed:✓', 'has-bus:🚌', ':3', ':4', 'target:⭐']);
    await refresh(view([], STOPS.slice(0, 3)));
    expect($('.corridor-timeline-track')).toBe(track);
    expect(track.scrollLeft).toBe(185);
    expect($$('.corridor-step')).toHaveLength(3);
  });

  it('has one row per direction, with its own vehicles, and escapes what operators wrote', async () => {
    const hostile = stop(2, { name: 'Pl. <b>x</b>', zone: '<img src=x onerror=alert(4)>' });
    await open({
      direction: 'both',
      allDirections: [{ dirId: '0', name: '<script>a</script>', stops: [stop(1), hostile] }, { dirId: '1', name: 'Tornada', stops: [stop(3)] }],
      activeBuses: [bus('1', { direction: '1', fromSeq: 3 })],
    }, 'both');
    expect($('#corridor-timeline-container').classList).toContain('multi-dir-grid');
    expect($$('#corridor-timeline-container script, #corridor-timeline-container img, #corridor-timeline-container b')).toHaveLength(0);
    expect(nodes(0)).toEqual(['target:⭐', ':2']);
    expect(nodes(1)).toEqual(['has-bus:🚌']);
    click('.btn-timeline-select-dir[data-dir-id="1"]');
    expect(routeNow().direction).toBe('1');
  });

  it('scrolls with the wheel, the drag and the arrows, and a drag is not a click', async () => {
    await open({ direction: '0', stops: STOPS });
    const track = $('.corridor-timeline-track');
    const scrollBy = vi.fn();
    track.scrollBy = scrollBy;
    const wheel = (deltaX: number, deltaY: number) => {
      const e = new WheelEvent('wheel', { deltaX, deltaY, bubbles: true, cancelable: true });
      track.dispatchEvent(e);
      return e.defaultPrevented;
    };
    track.scrollLeft = 100;
    expect(wheel(0, 50)).toBe(true);
    expect(track.scrollLeft).toBe(160);
    expect(wheel(80, 10)).toBe(false);
    expect(track.scrollLeft).toBe(160);

    const mouse = (name: string, x: number, on: EventTarget) => {
      const e = new MouseEvent(name, { bubbles: true, cancelable: true });
      Object.defineProperty(e, 'pageX', { value: x });
      on.dispatchEvent(e);
      return e.defaultPrevented;
    };
    vi.useFakeTimers();
    const name = () => $('.corridor-step[data-target-id="S4"] .step-name');
    mouse('mousedown', 500, name());
    expect(track.classList).toContain('is-dragging');
    expect(mouse('mousemove', 503, window)).toBe(false);
    mouse('mouseup', 503, window);
    expect(track.classList).not.toContain('is-dragging');
    click(name());
    expect(line.targetStopId()).toBe('S4');
    mouse('mousedown', 500, $('.corridor-step[data-target-id="S2"] .step-name'));
    expect(mouse('mousemove', 520, window)).toBe(true);
    mouse('mouseup', 520, window);
    click('.corridor-step[data-target-id="S2"]');
    expect(line.targetStopId()).toBe('S4');
    vi.advanceTimersByTime(60);
    click('.corridor-step[data-target-id="S2"]');
    expect(line.targetStopId()).toBe('S2');
    vi.useRealTimers();

    click('.btn-timeline-scroll-left');
    click('.btn-timeline-scroll-right');
    expect(scrollBy.mock.calls).toEqual([[{ left: -260, behavior: 'smooth' }], [{ left: 260, behavior: 'smooth' }]]);
    Object.defineProperties(track, { scrollWidth: { value: 900, configurable: true }, clientWidth: { value: 300, configurable: true } });
    track.scrollLeft = 0;
    track.dispatchEvent(new Event('scroll'));
    expect($('.btn-timeline-scroll-left').classList).toContain('is-disabled');
    expect($('.btn-timeline-scroll-right').classList).not.toContain('is-disabled');
  });

  it('keeps the telemetry panel open or closed, and lists measured and timetable vehicles apart', async () => {
    const map = fakeMap();
    await open({
      direction: '0', stops: STOPS,
      activeBuses: [bus('2670', { toStop: 'Hospital', speedKmh: 20, totalProgress: 40 }), bus('EST_1', { isGhostVehicle: true, departureTime: '12:30', isRealTime: false })],
    });
    const toggle = $('#telemetry-toggle');
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect($('#telemetry-body').hidden).toBe(true);
    click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(localStorage.getItem('arribo_telemetry_open')).toBe('1');
    expect($$('.telemetry-bus-chip').map((c) => c.textContent)).toEqual(['🚌Bus #2670(Hospital)', '⚡Horari teòric (12:30)(En línia)']);
    expect(text('#telemetry-speed')).toBe('20 km/h');
    expect(text('#telemetry-progress-text')).toBe('40%');
    expect($('#telemetry-ghost-notice').style.display).toBe('');
    click($$('.telemetry-bus-chip')[1]!);
    expect(map.selectVehicle).toHaveBeenCalledWith('EST_1', { pan: true });
    expect(text('#telemetry-speed')).toBe('— (Estimat)');
    expect($('#telemetry-ghost-notice').style.display).toBe('flex');
    expect($('#telemetry-status-badge').classList).toContain('ghost');
    expect(text('#telemetry-trip-start')).toBe('12:30 (horari)');

    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('full'); });
    click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
  });


  it('words the positions after the operator and hides the telemetry on lines of the catalogue', async () => {
    await open({ direction: '0', stops: STOPS, mode: 'Bus', agencyId: 'amb', geometryEstimated: true }, '0', 'amb:x1');
    expect($('#telemetry-card').hidden).toBe(true);
    expect(text('#corridor-subtitle-text')).toContain('L\'AMB no publica la posició dels busos');
    await open({ direction: '0', stops: STOPS }, '0', 'fgc:L6');
    expect(text('#corridor-subtitle-text')).toContain('Estacions del trajecte');
  });
  it('starts closed without storage and says when nothing runs', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked'); });
    await open({ direction: '0', stops: STOPS });
    expect($('#telemetry-toggle').getAttribute('aria-expanded')).toBe('false');
    expect(text('#telemetry-coords')).toBe('Sense autobusos en ruta');
    expect(text('#telemetry-eta-next')).toBe('Pas per Parada: 06:45');
    expect($('#telemetry-vehicles-bar').style.display).toBe('');
  });
});
