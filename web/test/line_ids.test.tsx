/**
 * Line and stop ids with "/", spaces and accents ("moventis_costa:L1 LLO/BLA") reach every
 * request as one encoded path segment, from every caller. Ported from line_id_encoding.
 */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import L from 'leaflet';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createStopPopups } from '../src/map/itineraryPopup';
import { createFavArrivals } from '../src/pages/home/landing/favArrivals';
import LineView from '../src/pages/home/line/LineView';
import { StopDialog } from '../src/pages/home/line/StopDialog';
// Its code loads with the first stop: read before the tests, which count turns and not time.
import '../src/pages/home/line/panel/StopDialogBody';
import { namespaces } from '../src/pages/home/Page';
import { closeStop, inspectStop } from '../src/pages/home/state/dialogs';
import * as line from '../src/pages/home/state/line';
import { goHome, openLine, parseAddress } from '../src/pages/home/state/route';
import { clearSharedCache } from '../src/shared/api/client';
import { initI18n } from '../src/shared/i18n/runtime';
import { reply, until } from './helpers';
import { sized, stubCanvas } from './mapStubs';
import { setNerdMode } from '../src/shared/settings';

vi.mock('../src/map/lineMap', () => ({
  createLineMap: () => ({
    showLine() {}, setVehicles() {}, selectVehicle() {}, showTrail() {}, clearTrail() {}, focusStop() {}, fitRoute() {},
    setSpeeds() {}, clear() {}, setTheme() {}, refreshSize() {}, destroy() {},
  }),
}));

const STOP = 'S 1/é?#';
const stops = [{ id: STOP, name: 'Plaça', seq: 1, lat: 41.5, lon: 2.4 }, { id: 'S2', name: 'Riera', seq: 2, lat: 41.51, lon: 2.4 }];
let asked: string[] = [];
let dispose: (() => void) | undefined;
let stop: () => void;

beforeAll(async () => {
  Element.prototype.scrollIntoView = vi.fn();
  window.scrollTo = () => {};
  await initI18n(namespaces);
});
beforeEach(() => {
  localStorage.clear();
  clearSharedCache();
  asked = [];
  document.body.innerHTML = '';
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    asked.push(url);
    if (url.includes('/departures')) return reply({ success: true, data: { departures: [] } });
    if (url.includes('target-eta') || url.includes('/schedule') || url.includes('/stats')) return reply({ success: false });
    if (url.startsWith('/api/line/')) return reply({ success: true, data: { stops, activeBuses: [], directions: [{ dirId: '0' }, { dirId: '1' }] } });
    return reply({});
  }));
  stop = line.startLine();
});
afterEach(() => {
  dispose?.();
  stop();
  closeStop();
  flush();
  window.history.replaceState(null, '', '/');
});

/** Everything on the line view and its stop dialog, with the target saved so that it is asked for. */
async function visit(id: string): Promise<void> {
  localStorage.setItem('bad_amb_target_stops', JSON.stringify({ [`${id}_0`]: STOP }));
  stop();
  stop = line.startLine();
  openLine(id);
  line.showLine();
  dispose = render(() => <><LineView active /><StopDialog /></>, document.body);
  await until(() => !line.loadingLine() && Boolean(line.lineViewNow()));
  inspectStop({ id: STOP, name: 'Plaça' });
  flush();
  await until(() => asked.some((u) => u.includes('/departures')));
}

const segment = encodeURIComponent;
/** Every request under `prefix` names the id as exactly one encoded segment. */
function expectEncoded(prefix: string, id: string): string[] {
  const own = asked.filter((u) => u.startsWith(prefix));
  for (const url of own) expect(url.slice(prefix.length).split(/[/?]/)[0]).toBe(segment(id));
  return own.map((u) => u.slice(prefix.length + segment(id).length));
}

describe('ids in request paths', () => {
  it('a line of another operator: route, stats, timetable and station board', async () => {
    const id = 'moventis_costa:L1 LLO/BLA';
    await visit(id);
    await until(() => ['/stats', '/schedule', '/stop/'].every((part) => asked.some((u) => u.includes(part))));
    const rest = expectEncoded('/api/line/', id);
    expect(rest.some((r) => r.startsWith('?direction='))).toBe(true);
    expect(rest).toContain('/stats');
    expect(rest.some((r) => r.startsWith('/schedule'))).toBe(true);
    const boards = rest.filter((r) => r.startsWith('/stop/'));
    expect(boards.length).toBeGreaterThan(0);
    for (const board of boards) expect(board.split(/[/?]/)[2]).toBe(segment(STOP));
  });

  it('a town line: target arrivals, the other direction and the town stop board', async () => {
    const id = 'N à/b 1';
    await visit(id);
    await until(() => asked.some((u) => u.includes('/target-eta')) && asked.some((u) => u.includes('direction=1')));
    const rest = expectEncoded('/api/line/', id);
    const eta = rest.find((r) => r.startsWith('/target-eta'))!;
    expect(eta).toContain(`stopId=${segment(STOP)}`);
    expect(rest).toContain(`/stop/${segment(STOP)}/departures?direction=0`);
    // The speeds of the line, and the same stop opened with no line on screen.
    await until(() => Boolean(document.getElementById('btn-map-toggle-traffic')));
    await new Promise((r) => setTimeout(r, 20));
    setNerdMode(true);
    flush();
    document.getElementById('btn-map-toggle-traffic')!.click();
    flush();
    await until(() => asked.some((u) => u.includes('/speeds')));
    expect(asked.find((u) => u.includes('/speeds'))).toBe(`/api/analytics/speeds?agency=mataro&line=${segment(id)}&days=7`);
    closeStop();
    goHome();
    line.leaveLine();
    flush();
    inspectStop({ id: STOP, name: 'Plaça' });
    flush();
    await until(() => asked.some((u) => u.startsWith('/api/mataro/stop/')));
    expect(asked).toContain(`/api/mataro/stop/${segment(STOP)}/departures`);
    for (const url of asked) expect(url).not.toContain(STOP);
  });

  it('favourite stops and the stop popup of a journey', async () => {
    const id = 'moventis_costa:L2 BL/URBÀ';
    await createFavArrivals().fetch([{ id: STOP, name: 'x', lines: [id] } as never]);
    expectEncoded('/api/line/', id);
    expect(asked.at(-1)).toBe(`/api/line/${segment(id)}/stop/${segment(STOP)}/departures?direction=both`);

    stubCanvas();
    const map = L.map(sized(), { center: [41.5, 2.4], zoom: 13 });
    const popups = createStopPopups(map);
    popups.open([41.5, 2.4], { stop: { id: STOP, name: 'x' }, leg: { lineId: id }, role: 'board' } as never);
    expect(asked.at(-1)).toBe(`/api/line/${segment(id)}/stop/${segment(STOP)}/departures`);
    // Its "open line" link is followed by the home page, which reads the same id back.
    const link = document.querySelector<HTMLAnchorElement>('.itin-stop-btn-primary')!;
    expect(parseAddress(new URL(link.href).hash, '').line).toBe(id.toLowerCase());
    popups.destroy();
    map.remove();
  });

  it.each([
    ['#lfgc%3AL6', 'fgc:l6'],
    ['#lmoventis_costa:L1%20LLO/BLA?bus=7', 'moventis_costa:l1 llo/bla'],
    ['#l100%', 'l100%'],
  ])('reads %s from the address', (hash, id) => {
    expect(parseAddress(hash, '').line).toBe(id);
  });
});
