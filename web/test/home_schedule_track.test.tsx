/**
 * The timetable and the track section, driven through the real components.
 * Ported from: the schedule and timeline parts of main_stops_browser_focus_listeners.
 */
import { describe, expect, it, vi } from 'vitest';
import * as line from '../src/pages/home/state/line';
import { routeNow } from '../src/pages/home/state/route';
import type { LineData, Vehicle } from '../src/shared/api/line';
import type { LineSchedule } from '../src/shared/api/schedule';
import { $, $$, text, click, change, settle, stop, STOPS, bus, server, fakeMap, open, refresh, useHomeCards } from './home_cards';

useHomeCards();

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
    vi.setSystemTime(new Date('2026-12-22T08:00:00+01:00'));
    server.schedule = timetable({ calendarExpired: true });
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
    expect(server.requests.at(-1)).toBe(`/api/line/${server.lineId}/schedule?stopId=S9`);
    vi.useRealTimers();
  });

  it('follows the chosen target and folds the dock', async () => {
    server.schedule = timetable();
    await open({ direction: '0', stops: STOPS });
    const asked = () => server.requests.filter((u) => u.includes('/schedule'));
    expect(asked()).toEqual([`/api/line/${server.lineId}/schedule`]);
    await refresh({ direction: '0', stops: STOPS });
    expect(asked()).toHaveLength(1);
    line.chooseTarget('S2');
    await settle();
    expect(asked().at(-1)).toBe(`/api/line/${server.lineId}/schedule?stopId=S2`);

    click('#btn-toggle-schedule-dock');
    expect($('#line-schedule-card').classList).toContain('is-collapsed');
    expect($('#btn-schedule-dock-handle').getAttribute('aria-expanded')).toBe('false');
    expect(text('#schedule-dock-toggle-label')).toBe('Veure horari');
    click('#btn-schedule-dock-handle');
    expect($('#btn-toggle-schedule-dock').getAttribute('aria-expanded')).toBe('true');
    expect(text('#schedule-dock-toggle-label')).toBe('Ocultar');
  });

  it('starts folded on the desktop, where it lies over the map, and is then as the visitor left it', async () => {
    const real = window.matchMedia;
    window.matchMedia = ((query: string) => ({ matches: query === '(min-width: 1081px)', addEventListener() {}, removeEventListener() {} })) as never;
    try {
      server.schedule = timetable();
      const card = () => $('#line-schedule-card').classList.contains('is-collapsed');
      await open({ direction: '0', stops: STOPS });
      expect(card()).toBe(true);
      click('#btn-toggle-schedule-dock');
      expect(card()).toBe(false);
      await open({ direction: '0', stops: STOPS });
      expect(card()).toBe(false);
      click('#btn-toggle-schedule-dock');
      await open({ direction: '0', stops: STOPS });
      expect(card()).toBe(true);
    } finally {
      window.matchMedia = real;
      localStorage.removeItem('arribo_schedule_dock');
    }
  });

  it('moves into the tab on a wide map and back', async () => {
    server.schedule = timetable({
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


  it('says where the positions drawn come from, and hides the telemetry on lines of the catalogue', async () => {
    await open({ direction: '0', stops: STOPS, mode: 'Bus', agencyId: 'x', geometryEstimated: true }, '0', 'x:1');
    expect($('#telemetry-card').hidden).toBe(true);
    expect(text('#corridor-subtitle-text')).toContain('Parades de la ruta; traç aproximat');
    expect(text('#corridor-subtitle-text')).toContain('només hi ha l\'horari');
  });

  it.each([
    ['fgc', [{ positionSource: 'gtfsrt' }], 'on l\'operador els situa'],
    ['tram_tbs', [{ positionSource: 'tram_predictions', isEstimated: true }], 'no és GPS'],
    ['girona', [{ positionSource: 'girona_stop_predictions', isEstimated: true }], 'no és GPS'],
    ['amb', [{ positionSource: 'operator_gps' }, { positionSource: 'gps_extrapolated', isEstimated: true }], 'app de l\'AMB (font no oficial)'],
    ['sagales', [{ positionSource: 'sagales_gps_unofficial' }], 'web de l\'operador (font no oficial)'],
    ['moventis', [{ positionSource: 'stop_predictions', isEstimated: true }, { positionSource: 'operator_gps' }], 'la resta s\'estimen'],
  ])('names the source of the vehicles of %s', async (agencyId, sources, said) => {
    await open({ direction: '0', stops: STOPS, agencyId, activeBuses: sources.map((s, i) => bus(`V${i}`, s)) }, '0', `${agencyId}:1`);
    expect(text('#corridor-subtitle-text')).toContain(said);
  });

  it('starts closed without storage and says when nothing runs', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked'); });
    await open({ direction: '0', stops: STOPS });
    expect($('#telemetry-toggle').getAttribute('aria-expanded')).toBe('false');
    expect(text('#telemetry-coords')).toBe('Sense autobusos en ruta');
    expect(text('#telemetry-eta-next')).toBe('Pas per Parada: --:--');
    expect($('#telemetry-vehicles-bar').style.display).toBe('');
  });
});
