/**
 * The line map card. Ported from the old suite main_screen_tracking_vm (traffic button) and the
 * card's part of the old main screen: counter, legend, resize bar, wide button.
 */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LineMap } from '../src/map/types';
import { MapCard } from '../src/pages/home/line/MapCard';
import { setExplore } from '../src/pages/home/state/explore';
import * as line from '../src/pages/home/state/line';
import { goHome, openLine, setDirection } from '../src/pages/home/state/route';
import { clearSharedCache } from '../src/shared/api/client';
import { reply, until } from './helpers';
import { language } from './mapDom';

const made = vi.hoisted(() => ({ map: null as Record<string, ReturnType<typeof vi.fn>> | null }));
vi.mock('../src/map/lineMap', () => ({
  createLineMap: () => {
    const names = ['showLine', 'setVehicles', 'selectVehicle', 'showTrail', 'clearTrail', 'focusStop', 'fitRoute', 'setTraffic', 'clear', 'setTheme', 'refreshSize', 'destroy'];
    made.map = Object.fromEntries(names.map((name) => [name, vi.fn()]));
    return made.map as unknown as LineMap;
  },
}));

const $ = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;
const traffic = () => $<HTMLButtonElement>('btn-map-toggle-traffic');
const segments = [{ coords: [[41.5, 2.4], [41.51, 2.41]] }];
const stops = [{ id: '1', name: 'A', lat: 41.5, lon: 2.4 }, { id: '2', name: 'B', lat: 41.51, lon: 2.41 }];
let dispose: (() => void) | undefined;
let requests: Array<{ url: string; signal?: AbortSignal | undefined }>;
let slow: ((url: string) => Promise<Response> | null) | null;
let buses: unknown[];

function serve() {
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    requests.push({ url, signal: init?.signal ?? undefined });
    const held = slow?.(url);
    if (held) return held;
    if (url.includes('/traffic')) return Promise.resolve(reply({ success: true, segments }));
    if (url.includes('target-eta')) return Promise.resolve(reply({ success: false }, 404));
    const id = decodeURIComponent(/\/api\/line\/([^?]+)/.exec(url)?.[1] ?? '');
    return Promise.resolve(reply({ success: true, data: { lineId: id, code: id === '3' ? 'L3' : 'R1', direction: '0', stops, activeBuses: buses, ...(url.includes('direction=both') ? { direction: 'both', directions: [{ dirId: '0', name: 'A' }, { dirId: '1', name: 'B' }] } : {}) } }));
  }));
}
const trafficRequests = () => requests.filter((r) => r.url.includes('/traffic'));
const settle = async () => {
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
  flush();
};

async function open(id = '3') {
  openLine(id, '0');
  line.showLine();
  await until(() => line.lineViewNow()?.line === id && made.map !== null);
  await settle();
}

beforeEach(async () => {
  localStorage.clear();
  clearSharedCache();
  window.history.replaceState(null, '', '/');
  requests = [];
  slow = null;
  buses = [];
  made.map = null;
  serve();
  await language('en');
  goHome();
  line.leaveLine();
  setExplore(false);
  document.body.innerHTML = '';
  dispose = render(() => <MapCard active />, document.body);
  flush();
});
afterEach(() => {
  dispose?.();
  line.leaveLine();
  flush();
});

describe('the map card', () => {
  it('loads the map after the card, hands it the line and names both', async () => {
    buses = [{ vehicleId: '1', lat: 41.5, lon: 2.4, direction: '0' }, { vehicleId: '2', lat: 41.5, lon: 2.4, direction: '0', isEstimated: true }];
    expect($('map-bus-counter-tag').textContent).toBe('0 actius');
    await open();
    expect(made.map!.showLine!).toHaveBeenCalled();
    expect(made.map!.setVehicles!.mock.lastCall![0]).toHaveLength(2);
    expect($('map-line-title').textContent).toContain('L3');
    expect($('map-bus-counter-tag').textContent).toContain('1 with GPS');
    expect($('map-direction-legend').hidden).toBe(true);
    dispose!();
    dispose = undefined;
    expect(made.map!.destroy!).toHaveBeenCalledOnce();
  });

  it('asks for traffic only when pressed, and takes it off again', async () => {
    await open();
    expect(trafficRequests()).toHaveLength(0);
    traffic().click();
    await settle();
    expect(trafficRequests().map((r) => r.url)).toEqual(['/api/mataro/line/3/traffic?direction=0']);
    expect(traffic().classList.contains('active')).toBe(true);
    expect(made.map!.setTraffic!).toHaveBeenLastCalledWith(segments);
    traffic().click();
    await settle();
    expect(traffic().classList.contains('active')).toBe(false);
    expect(made.map!.setTraffic!).toHaveBeenLastCalledWith(null);
    expect(trafficRequests()).toHaveLength(1);
  });

  it('drops the answer of a request that was superseded, without a warning', async () => {
    await open();
    const warn = vi.spyOn(console, 'warn');
    slow = (url) => (url.includes('/traffic') ? new Promise(() => {}) : null);
    traffic().click();
    await settle();
    traffic().click();
    await settle();
    expect(trafficRequests()[0]!.signal!.aborted).toBe(true);
    slow = null;
    traffic().click();
    await settle();
    expect(made.map!.setTraffic!).toHaveBeenLastCalledWith(segments);
    expect(warn).not.toHaveBeenCalled();
  });

  it('never draws the traffic of a direction or line the visitor left, and logs a failure', async () => {
    await open();
    const late: Array<(r: Response) => void> = [];
    slow = (url) => (url.includes('/traffic') ? new Promise((r) => { late.push(r); }) : null);
    traffic().click();
    await settle();
    setDirection('1');
    line.showLine();
    await settle();
    openLine('5', '0');
    line.showLine();
    await settle();
    made.map!.setTraffic!.mockClear();
    for (const answer of late.slice(0, -1)) answer(reply({ success: true, segments }));
    await settle();
    expect(made.map!.setTraffic!).not.toHaveBeenCalledWith(segments);
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    slow = (url) => (url.includes('/traffic') ? Promise.reject(new Error('network boom')) : null);
    traffic().click();
    await settle();
    traffic().click();
    await settle();
    expect(warn).toHaveBeenCalledWith('Traffic fetch error:', expect.objectContaining({ message: 'network boom' }));
  });

  it('shows the legend of both directions', async () => {
    openLine('3', 'both');
    line.showLine();
    await until(() => line.lineViewNow() !== null);
    await settle();
    expect($('map-direction-legend').hidden).toBe(false);
    expect([...document.querySelectorAll('.map-dir-legend-item')]).toHaveLength(2);
  });

  it('has no traffic for a rail line', async () => {
    await open();
    traffic().click();
    await settle();
    await open('fgc:L6');
    expect(traffic().hidden).toBe(true);
    expect(traffic().classList.contains('active')).toBe(false);
    expect(trafficRequests()).toHaveLength(1);
  });

  it('labels the wide button by what it will do', async () => {
    const button = $<HTMLButtonElement>('btn-map-expand-width');
    expect([button.getAttribute('aria-pressed'), $('map-expand-label').textContent]).toEqual(['false', 'Wide']);
    button.click();
    flush();
    expect(button.getAttribute('aria-pressed')).toBe('true');
    expect($('map-expand-label').textContent).not.toBe('Wide');
    button.click();
    flush();
    expect(button.getAttribute('aria-pressed')).toBe('false');
  });

  it('changes the height of the map by keys, buttons and presses on the bar, within limits', async () => {
    await open();
    const bar = $('map-resize-bar');
    const height = () => $('map-container').style.height;
    const key = (name: string) => {
      bar.dispatchEvent(new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true }));
      flush();
    };
    key('Home');
    expect(height()).toBe('260px');
    expect($<HTMLButtonElement>('btn-map-height-decrease').disabled).toBe(true);
    key('ArrowDown');
    expect(height()).toBe('300px');
    key('PageDown');
    expect(height()).toBe('420px');
    key('ArrowUp');
    expect(height()).toBe('380px');
    key('End');
    expect(height()).toBe('900px');
    expect(bar.getAttribute('aria-valuenow')).toBe('900');
    expect(bar.getAttribute('aria-valuetext')).toBe('900 px');
    expect($<HTMLButtonElement>('btn-map-height-increase').disabled).toBe(true);
    bar.click();
    flush();
    expect(height()).toBe('260px');
    bar.click();
    $('btn-map-height-increase').click();
    flush();
    expect(height()).toBe('560px');
    expect(made.map!.refreshSize!).toHaveBeenCalled();
    // A drag changes it too, and the click that ends it is not a press.
    bar.dispatchEvent(new MouseEvent('mousedown', { clientY: 500, bubbles: true }));
    window.dispatchEvent(new MouseEvent('mousemove', { clientY: 540 }));
    window.dispatchEvent(new MouseEvent('mouseup', { clientY: 540 }));
    bar.click();
    flush();
    expect(height()).toBe('600px');
    expect(document.body.style.cursor).toBe('');
  });
});
