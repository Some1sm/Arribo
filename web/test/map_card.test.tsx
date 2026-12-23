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
import { setNerdMode } from '../src/shared/settings';
import { language } from './mapDom';

const made = vi.hoisted(() => ({ map: null as Record<string, ReturnType<typeof vi.fn>> | null }));
vi.mock('../src/map/lineMap', () => ({
  createLineMap: () => {
    const names = ['showLine', 'setVehicles', 'selectVehicle', 'showTrail', 'clearTrail', 'focusStop', 'fitRoute', 'setSpeeds', 'clear', 'setTheme', 'refreshSize', 'destroy'];
    made.map = Object.fromEntries(names.map((name) => [name, vi.fn()]));
    return made.map as unknown as LineMap;
  },
}));

const $ = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;
const speedButton = () => $<HTMLButtonElement>('btn-map-toggle-traffic');
const path = Array.from({ length: 12 }, (_, i) => [41.5 + i / 1000, 2.4 + i / 1000]);
const directions = [{ directionId: 0, total: {}, missing: 0, sections: [{ from: 'A', to: 'B', runs: 4, realKmh: 14.6, fromAt: [41.5, 2.4], toAt: [41.51, 2.41] }] }];
const painted = [{ coords: path.slice(0, 11), kmh: 14.6, runs: 4, few: true, color: '#f59e0b' }];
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
    if (url.includes('/speeds')) return Promise.resolve(reply({ success: true, basis: 'gps', directions }));
    if (url.includes('target-eta')) return Promise.resolve(reply({ success: false }, 404));
    const id = decodeURIComponent(/\/api\/line\/([^?]+)/.exec(url)?.[1] ?? '');
    return Promise.resolve(reply({ success: true, data: { lineId: id, code: id === '3' ? 'L3' : 'R1', direction: '0', stops, coords: path, activeBuses: buses, ...(url.includes('direction=both') ? { direction: 'both', directions: [{ dirId: '0', name: 'A' }, { dirId: '1', name: 'B' }] } : {}) } }));
  }));
}
const speedRequests = () => requests.filter((r) => r.url.includes('/speeds'));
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
  setNerdMode(true);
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
    expect($('map-bus-counter-tag').textContent).toBe('…');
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

  it('asks for the speeds only when pressed, and takes it off again', async () => {
    await open();
    expect(speedRequests()).toHaveLength(0);
    speedButton().click();
    await settle();
    expect(speedRequests().map((r) => r.url)).toEqual(['/api/analytics/speeds?agency=mataro&line=3&days=7']);
    expect(speedButton().classList.contains('active')).toBe(true);
    expect(made.map!.setSpeeds!).toHaveBeenLastCalledWith(painted);
    speedButton().click();
    await settle();
    expect(speedButton().classList.contains('active')).toBe(false);
    expect(made.map!.setSpeeds!).toHaveBeenLastCalledWith(null);
    expect(speedRequests()).toHaveLength(1);
  });

  it('drops the answer of a request that was superseded, without a warning', async () => {
    await open();
    const warn = vi.spyOn(console, 'warn');
    slow = (url) => (url.includes('/speeds') ? new Promise(() => {}) : null);
    speedButton().click();
    await settle();
    speedButton().click();
    await settle();
    expect(speedRequests()[0]!.signal!.aborted).toBe(true);
    slow = null;
    speedButton().click();
    await settle();
    expect(made.map!.setSpeeds!).toHaveBeenLastCalledWith(painted);
    expect(warn).not.toHaveBeenCalled();
  });

  it('never draws the speeds of a direction or line the visitor left, and logs a failure', async () => {
    await open();
    const late: Array<(r: Response) => void> = [];
    slow = (url) => (url.includes('/speeds') ? new Promise((r) => { late.push(r); }) : null);
    speedButton().click();
    await settle();
    setDirection('1');
    line.showLine();
    await settle();
    openLine('5', '0');
    line.showLine();
    await settle();
    made.map!.setSpeeds!.mockClear();
    for (const answer of late.slice(0, -1)) answer(reply({ success: true, directions }));
    await settle();
    expect(made.map!.setSpeeds!).not.toHaveBeenCalledWith(painted);
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    slow = (url) => (url.includes('/speeds') ? Promise.reject(new Error('network boom')) : null);
    speedButton().click();
    await settle();
    speedButton().click();
    await settle();
    expect(warn).toHaveBeenCalledWith('Speed fetch error:', expect.objectContaining({ message: 'network boom' }));
    expect(speedButton().classList.contains('active'), 'nothing is shown, so the button is not on').toBe(false);
    expect(document.querySelector('.app-toast-msg')!.textContent).toBe('The speed could not be loaded. Please try again.');
  });

  it('shows the legend of both directions', async () => {
    openLine('3', 'both');
    line.showLine();
    await until(() => line.lineViewNow() !== null);
    await settle();
    expect($('map-direction-legend').hidden).toBe(false);
    expect([...document.querySelectorAll('.map-dir-legend-item')]).toHaveLength(2);
  });

  it('offers the speeds only in nerd mode, and takes them off with it', async () => {
    setNerdMode(false);
    await open();
    expect(speedButton().hidden).toBe(true);
    setNerdMode(true);
    flush();
    expect(speedButton().hidden).toBe(false);
    speedButton().click();
    await settle();
    expect(made.map!.setSpeeds!).toHaveBeenLastCalledWith(painted);
    setNerdMode(false);
    await settle();
    expect(made.map!.setSpeeds!).toHaveBeenLastCalledWith(null);
    expect([speedButton().hidden, $('map-direction-legend').hidden]).toEqual([true, true]);
  });

  it('has the speeds of every operator, with a key, and says when there are none', async () => {
    await open('fgc:L6');
    expect(speedButton().hidden).toBe(false);
    speedButton().click();
    await settle();
    expect(speedRequests().map((r) => r.url)).toEqual(['/api/analytics/speeds?agency=fgc&line=L6&days=7']);
    expect(speedButton().getAttribute('aria-pressed')).toBe('true');
    expect($('map-direction-legend').hidden).toBe(false);
    expect([...document.querySelectorAll('#map-speed-legend .map-dir-legend-item')].map((x) => x.textContent)).toEqual(['< 10', '10–20', '> 20', 'Faded: fewer than 5 trips, not an average yet']);
    expect(document.querySelector('.map-speed-key')!.textContent).toBe('7-day average (km/h):');
    slow = (url) => (url.includes('/speeds') ? Promise.resolve(reply({ success: true, basis: null, directions: [] })) : null);
    await open('tmb:H12');
    expect(speedButton().classList.contains('active')).toBe(false);
    expect($('map-direction-legend').hidden).toBe(true);
    expect([...document.querySelectorAll('.app-toast-msg')].at(-1)!.textContent).toBe('We have not measured the speed of this line yet');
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
