/**
 * The stops card, driven through the real component.
 * Ported from: route_timeline_renderer, stops_browser_render_guard, the stops parts of
 * main_stops_browser_focus_listeners and app_schematic_favs_card_order, and native_button_cards
 * (stop, station and vehicle buttons).
 */
import { flush } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';
import { highlightVehicle } from '../src/pages/home/line/stops/sharedLink';
import { inspectedStop } from '../src/pages/home/state/dialogs';
import * as line from '../src/pages/home/state/line';
import { followAddress, pending, routeNow } from '../src/pages/home/state/route';
import type { LineData, LineStop, Vehicle } from '../src/shared/api/line';
import { setLang } from '../src/shared/i18n/runtime';
import { $, $$, text, click, type, settle, stop, STOPS, near, bus, server, fakeMap, open, refresh, chipsIn, docked, segment, useHomeCards } from './home_cards';

useHomeCards();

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
    expect(write).toHaveBeenCalledWith(expect.stringContaining(`#l${server.lineId}?bus=2670`));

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
