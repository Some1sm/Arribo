import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { clearSharedCache } from '../src/shared/api/client';
import type { LineData, Vehicle } from '../src/shared/api/line';
import { buildCatalog, catalog, catalogLine, railCatalogLine, refreshCatalog, restoreCatalog } from '../src/pages/home/state/catalog';
import { countVehicles, mergeFleet, stopsInView } from '../src/pages/home/state/fleetMerge';
import * as line from '../src/pages/home/state/line';
import * as sound from '../src/pages/home/state/sound';
import { followAddress, goHome, lineNotFound, openLine, parseAddress, pending, routeNow, setDirection, watchAddress } from '../src/pages/home/state/route';
import { startFleet } from '../src/pages/home/state/fleet';
import { initPwa } from '../src/shared/pwa';
import { reply, until } from './helpers';

const LINES = [
  { id: '3', code: 'L3', page: 'mataro-bus/l3', name: 'Camí de la Serra', color: '#808080', agencyId: 'mataro', directions: [{ dirId: '0' }, { dirId: '1' }] },
  { id: 'fgc_L6', lineRef: 'fgc:L6', code: 'L6', name: 'Sarrià', color: '#7070b0', agencyId: 'fgc', mode: 'rail', openable: true, trackable: false },
  { id: 'g1', lineRef: 'gencat_bus:77_C10', code: 'C-10', name: 'Mataró - Barcelona', agencyId: 'gencat_bus', openable: true, trackable: false },
  { id: 'g2', lineRef: 'gencat_bus:78_N80', code: 'N80', name: 'Nit', agencyId: 'gencat_bus', openable: false, trackable: false },
];
const OPERATORS = [{ id: 'mataro', shortName: 'Mataró Bus' }, { id: 'fgc', name: 'FGC', mode: 'rail' }];

/** A stream the tests drive by hand. */
class FakeStream extends EventTarget {
  static last: FakeStream | null = null;
  onerror: (() => void) | null = null;
  closed = false;
  constructor(readonly url: string) {
    super();
    FakeStream.last = this;
  }
  close() { this.closed = true; }
  fleet(vehicles: unknown[]) {
    this.dispatchEvent(new MessageEvent('fleet', { data: JSON.stringify({ vehicles }) }));
  }
}

const serve = (answers: Record<string, unknown>) => {
  const fetch = vi.fn((url: string) => {
    const key = Object.keys(answers).find((k) => String(url).startsWith(k));
    return key ? reply(answers[key]) : reply({ success: false }, 404);
  });
  vi.stubGlobal('fetch', fetch);
  return fetch;
};
const at = (hash: string, search = '') => window.history.replaceState(null, '', `/${search}${hash}`);

beforeEach(async () => {
  localStorage.clear();
  clearSharedCache();
  delete pending.bus;
  delete pending.stop;
  delete pending.query;
  at('');
  serve({ '/api/lines': { success: true, lines: LINES, operators: OPERATORS } });
  restoreCatalog();
  goHome();
});

describe('catalogue', () => {
  it('shows the town lines at once, then the catalogue, and keeps it for the next visit', async () => {
    flush();
    expect(catalog().available.map((l) => l.code)).toEqual(['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8']);
    expect(await refreshCatalog()).toBe(true);
    flush();
    expect(catalog().available.map((l) => l.id)).toEqual(['3']);
    expect(catalog().picker.map((l) => l.code)).toEqual(['L3', 'L6', 'C-10']);
    expect(document.getElementById('arribo-line-colors')!.textContent).toContain('fgc:');
    serve({});
    clearSharedCache();
    restoreCatalog();
    expect(railCatalogLine('FGC:l6')?.id).toBe('fgc_L6');
    expect(await refreshCatalog()).toBe(false);
    expect(railCatalogLine('fgc:L6')?.id).toBe('fgc_L6');
  });

  it('knows the page the server wrote its address on, also with a list kept from before lines had one', async () => {
    serve({ '/api/lines': { success: true, lines: LINES.map(({ page: _page, ...l }) => l), operators: OPERATORS } });
    expect(await refreshCatalog()).toBe(true);
    flush();
    expect(catalogLine('3')?.page).toBeUndefined();
    document.documentElement.dataset.line = JSON.stringify({ ...LINES[0], id: '3' });
    history.replaceState(null, '', '/linia/mataro-bus/l3');
    try {
      serve({});
      clearSharedCache();
      restoreCatalog();
      expect(catalogLine('3')).toMatchObject({ page: 'mataro-bus/l3', name: 'Camí de la Serra' });
    } finally {
      delete document.documentElement.dataset.line;
      at('');
    }
  });

  it('finds lines by reference, id, code and an old gencat code', () => {
    const c = buildCatalog(LINES, OPERATORS);
    expect(catalogLine('L3', c)?.id).toBe('3');
    expect(catalogLine('3', c)?.id).toBe('3');
    // The town's L6 is not FGC's L6.
    expect(catalogLine('L6', c)).toBeUndefined();
    expect(catalogLine('gencat_bus:c-10', c)?.id).toBe('g1');
    const twice = buildCatalog([...LINES, { ...LINES[2]!, id: 'g3', lineRef: 'gencat_bus:99' }], null);
    expect(catalogLine('gencat_bus:C-10', twice)).toBeUndefined();
  });

  it('adds operators that only appear in the lines', () => {
    expect(buildCatalog([{ id: 'x', code: 'X', name: '', agencyId: 'nou', agency: 'Nou Bus' }], OPERATORS).operators.map((o) => o.name))
      .toEqual(['mataro', 'FGC', 'Nou Bus']);
  });
});

describe('address', () => {
  beforeEach(() => refreshCatalog());

  it.each([
    ['', null], ['#home', null], ['#l3', '3'], ['#3', '3'], ['#L3', '3'], ['#mataro-l3', '3'], ['#mataro-3', '3'],
    ['#lfgc:l6', 'fgc:L6'], ['#line-fgc:L6', 'fgc:L6'], ['#lgencat_bus:C-10', 'gencat_bus:77_C10'], ['#nope', 'nope'],
  ])('%s opens %s', (hash, line) => {
    expect(parseAddress(hash, '').line).toBe(line);
  });

  it('reads what to focus from the hash or the query', () => {
    expect(parseAddress('#l3?bus=2675&dir=1', '')).toEqual({ line: '3', direction: '1', focus: { bus: '2675', stop: undefined, query: undefined } });
    expect(parseAddress('#l3&bus=2675&stop=Hospital', '')).toMatchObject({ line: '3', focus: { bus: '2675', stop: 'Hospital' } });
    expect(parseAddress('', '?linia=l3&cerca=pla%C3%A7a')).toMatchObject({ line: '3', focus: { query: 'plaça' } });
  });

  it('opens an unknown line only after the catalogue has arrived, with the dialog', () => {
    at('#nope');
    expect(followAddress(false)).toBe(false);
    expect(routeNow().line).toBeNull();
    expect(followAddress(true)).toBe(true);
    flush();
    expect(lineNotFound()).toBe('nope');
    expect(routeNow().line).toBeNull();
  });

  it('does not open a rail line the server cannot show', () => {
    at('#lgencat_bus:78_N80');
    followAddress(true);
    expect(routeNow().line).toBeNull();
  });

  it('keeps the address and the back button in step', () => {
    const before = window.history.length;
    openLine('3');
    expect(window.location.pathname + window.location.hash).toBe('/en/line/mataro-bus/l3');
    expect(routeNow()).toMatchObject({ line: '3', direction: '0', autoDirection: true });
    openLine('3', '1');
    expect(window.history.length).toBe(before + 1);
    expect(routeNow()).toMatchObject({ direction: '1', autoDirection: false });
    const stop = watchAddress();
    const { visit } = routeNow();
    at('');
    // One step back fires both events: it is one navigation.
    window.dispatchEvent(new PopStateEvent('popstate'));
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(routeNow()).toMatchObject({ line: null, visit: visit + 1 });
    stop();
    goHome();
    expect(window.location.pathname + window.location.hash).toBe('/');
  });

  it('puts the page of the line in the bar when an older link opens it, with the rest of the link', () => {
    const before = window.history.length;
    at('#l3?bus=2675&dir=1');
    followAddress(true);
    expect(window.location.pathname + window.location.search + window.location.hash).toBe('/en/line/mataro-bus/l3?bus=2675&dir=1');
    expect(window.history.length).toBe(before);
    expect(routeNow()).toMatchObject({ line: '3', direction: '1' });
    expect(pending.bus).toBe('2675');
  });

  it('opens a line by the address of its page, in the three languages', () => {
    for (const word of ['linia', 'es/linea', 'en/line']) {
      expect(parseAddress('', '', `/${word}/mataro-bus/l3`).line).toBe('3');
    }
    // A page of a line the catalogue does not have is not some other line.
    expect(parseAddress('', '', '/linia/mataro-bus/l99').line).toBe('mataro-bus/l99');
  });

  it('keeps the older address for a line without a page', () => {
    openLine('fgc:L6');
    expect(window.location.pathname + window.location.hash).toBe('/#lfgc:L6');
  });
});

const bus = (id: string, extra: Partial<Vehicle> = {}): Vehicle => ({ vehicleId: id, lineId: '3', direction: '0', lat: 41.5, lon: 2.4, ...extra });

describe('vehicles of the line', () => {
  const now = 1_800_000_000_000;
  it('keeps recent timetable vehicles the stream does not carry, and never measured ones', () => {
    const previous = [
      bus('EST_3_0_1200', { timestamp: now - 1000 }),
      bus('EST_3_0_1100', { timestamp: now - 200_000 }),
      bus('EST_odd', { lastUpdate: 'garbage' }),
      bus('EST_other', { direction: '1', timestamp: now }),
      bus('2675', { timestamp: now }),
    ];
    const merged = mergeFleet([bus('2680'), bus('9', { lineId: '4' }), bus('8', { direction: '1' })], previous, '3', '0', now);
    expect(merged.map((v) => v.vehicleId)).toEqual(['2680', 'EST_3_0_1200', 'EST_odd']);
    expect(mergeFleet([bus('8', { direction: '1' })], [], '3', 'both', now)).toHaveLength(1);
  });

  it('counts measured and estimated apart', () => {
    expect(countVehicles([bus('1'), bus('2', { isEstimated: true }), bus('EST_1')], 'mataro')).toEqual({ live: 1, estimated: 2, predicted: false });
    expect(countVehicles([bus('1', { isEstimated: true, positionSource: 'stop_predictions' })], 'x').predicted).toBe(true);
  });

  it('joins both directions without repeating the turnaround', () => {
    const stop = (id: string) => ({ id, name: id, lat: 0, lon: 0 });
    const data: LineData = { stops: [stop('a')], allDirections: [{ stops: [stop('a'), stop('b')] }, { stops: [stop('b'), stop('a')] }] };
    expect(stopsInView(data, 'both').map((s) => `${s.seq}${String(s.id)}`)).toEqual(['1a', '2b', '3a']);
    expect(stopsInView(data, '0').map((s) => s.id)).toEqual(['a']);
  });
});

describe('the open line', () => {
  const stops = [{ id: '1001', name: 'Hospital', lat: 41.55, lon: 2.42 }, { id: '1002', name: 'Rodalies', lat: 41.53, lon: 2.44 }];
  const answer = (direction: string, buses: Vehicle[]) => ({ success: true, data: { lineId: '3', code: 'L3', direction, stops, activeBuses: buses } });
  const eta = (id: string) => ({ success: true, data: { targetStop: stops.find((s) => s.id === id), nextBus: null, upcomingDepartures: [] } });
  let cleanup: Array<() => void> = [];

  beforeEach(async () => {
    await refreshCatalog();
    vi.stubGlobal('EventSource', FakeStream);
    cleanup = [startFleet(), line.startLine()];
  });
  afterEach(() => { for (const stop of cleanup) stop(); });

  it('loads route, vehicles and arrivals, then follows the stream', async () => {
    const fetch = serve({ '/api/line/3/target-eta': eta('1001'), '/api/line/3?': answer('0', [bus('2675'), bus('EST_1', { timestamp: Date.now() })]) });
    const seen: string[][] = [];
    line.onVehicles((list) => seen.push(list.map((v) => String(v.vehicleId))));
    openLine('3', '0');
    line.showLine();
    flush();
    expect(line.lineView()).toBeNull();
    expect(line.loadingLine()).toBe(true);
    await until(() => line.arrivals().status === 'ready' && !line.loadingLine());
    expect(line.lineView()).toMatchObject({ line: '3', direction: '0', fit: true });
    expect(line.targetStopId()).toBe('1001');
    expect(line.vehicleCounts()).toEqual({ live: 1, estimated: 1, predicted: false });
    expect(fetch.mock.calls.map(([u]) => u)).toEqual(['/api/line/3/target-eta?direction=0', '/api/line/3?direction=0']);

    const before = line.lineView();
    FakeStream.last!.fleet([bus('2680')]);
    flush();
    expect(seen.at(-1)).toEqual(['2680', 'EST_1']);
    // A moving bus renders nothing again.
    expect(line.lineView()).toBe(before);
  });

  it('refreshes at once when the connection is back, and not for the first report of being online', async () => {
    initPwa({ register: false });
    const online = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(true);
    const fetch = serve({ '/api/line/3/target-eta': eta('1001'), '/api/line/3?': answer('0', [bus('1')]) });
    openLine('3', '0');
    line.showLine();
    await until(() => !line.loadingLine() && line.lineView() !== null);
    const asked = () => fetch.mock.calls.filter(([u]) => String(u).startsWith('/api/line/3?')).length;
    window.dispatchEvent(new Event('online'));
    expect(asked()).toBe(1);
    online.mockReturnValue(false);
    window.dispatchEvent(new Event('offline'));
    online.mockReturnValue(true);
    window.dispatchEvent(new Event('online'));
    await until(() => asked() === 2);
  });

  it('remembers the target stop per line and direction', async () => {
    const fetch = serve({ '/api/line/3/target-eta': eta('1002'), '/api/line/3?': answer('0', [bus('1')]) });
    openLine('3', '0');
    line.showLine();
    await until(() => !line.loadingLine() && line.lineView() !== null);
    line.chooseTarget('rodalies');
    expect(JSON.parse(localStorage.getItem('bad_amb_target_stops')!)).toEqual({ '3_0': '1002', 3: '1002' });
    await until(() => fetch.mock.calls.some(([u]) => String(u).endsWith('&stopId=1002')));
    flush();
    expect(line.targetStopId()).toBe('1002');
  });

  it('moves to the only direction with vehicles when nobody chose one', async () => {
    serve({ '/api/line/3/target-eta': eta('1001'), '/api/line/3?direction=0': answer('0', []), '/api/line/3?direction=1': answer('1', [bus('5', { direction: '1' })]) });
    openLine('3');
    line.showLine();
    await until(() => routeNow().direction === '1');
    openLine('3', '0');
    line.showLine();
    await until(() => !line.loadingLine());
    expect(routeNow().direction).toBe('0');
  });

  it('stays in its direction once it is open, and where the stop is that the visitor picked', async () => {
    const both = { '/api/line/3/target-eta': eta('1001'), '/api/line/3?direction=1': answer('1', [bus('5', { direction: '1' })]) };
    serve({ ...both, '/api/line/3?direction=0': answer('0', [bus('4')]) });
    openLine('3');
    line.showLine();
    flush();
    await until(() => !line.loadingLine());
    // Its last bus leaves: the page does not move under whoever reads it.
    serve({ ...both, '/api/line/3?direction=0': answer('0', []) });
    await line.refresh();
    await new Promise((r) => setTimeout(r, 5));
    expect(routeNow().direction).toBe('0');

    openLine('3');
    line.showLine();
    await until(() => line.lineView() !== null);
    line.chooseTarget(line.lineView()!.stops[1]!.id!);
    await until(() => !line.loadingLine());
    await new Promise((r) => setTimeout(r, 5));
    expect(routeNow().direction).toBe('0');
  });

  it('chimes once for each bus that comes to the stop', async () => {
    const chime = vi.spyOn(sound, 'chimeIfEnabled').mockImplementation(() => {});
    const near = (...ids: string[]) => serve({ '/api/line/3/target-eta': eta('1001'), '/api/line/3?': answer('0', ids.map((id) => bus(id, { toStopId: '1001', secondsToNextStop: 60 }))) });
    near('1');
    openLine('3', '0');
    line.showLine();
    flush();
    await until(() => !line.loadingLine());
    await line.refresh();
    expect(chime).toHaveBeenCalledTimes(1);
    near();
    await line.refresh();
    near('1');
    await line.refresh();
    expect(chime).toHaveBeenCalledTimes(1);
    near('1', '2');
    await line.refresh();
    expect(chime).toHaveBeenCalledTimes(2);
  });

  it('ignores the answer of a line the visitor already left', async () => {
    let answerLate: (r: Response) => void = () => {};
    vi.stubGlobal('fetch', vi.fn((url: string) => (String(url).startsWith('/api/line/3?') ? new Promise<Response>((r) => { answerLate = r; }) : reply(eta('1001')))));
    openLine('3', '0');
    line.showLine();
    goHome();
    line.leaveLine();
    answerLate(await reply(answer('0', [bus('1')])));
    await new Promise((r) => setTimeout(r, 5));
    flush();
    expect(line.lineView()).toBeNull();
    expect(line.vehiclesNow()).toEqual([]);
  });

  it('asks a station for the arrivals of other operators, never the ETA endpoint', async () => {
    const fetch = serve({ '/api/line/fgc%3AL6': { success: true, data: { lineId: 'fgc:L6', code: 'L6', agencyId: 'fgc', stops, activeBuses: [bus('t1', { lineId: 'fgc:L6' })] } } });
    openLine('fgc:L6');
    line.showLine();
    await until(() => line.arrivals().status === 'station');
    expect(fetch.mock.calls.some(([u]) => String(u).includes('target-eta'))).toBe(false);
    FakeStream.last!.fleet([bus('2680')]);
    expect(line.vehiclesNow().map((v) => v.vehicleId)).toEqual(['t1']);
  });

  it('a direction change is not undone by a late automatic choice', () => {
    openLine('3');
    setDirection('1');
    expect(routeNow().autoDirection).toBe(false);
  });
});
