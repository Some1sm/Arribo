/** The location button and dot. Ported from the old suite map_location_heatmap_i18n. */
import L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createUserLocation } from '../src/map/userLocation';
import { setLang } from '../src/shared/i18n/runtime';
import { all, language, mapElement } from './mapDom';

type Success = (pos: { coords: { latitude: number; longitude: number; accuracy: number } }) => void;
type Failure = (err: { code: number }) => void;

let map: L.Map;
let location: { destroy: () => void } | null = null;
let answer: (ok: Success, fail: Failure) => void;
const asked = vi.fn((ok: Success, fail: Failure) => answer(ok, fail));
const badge = () => document.getElementById('user-location-badge');
const press = (part: 'retry' | 'close') => badge()!.querySelector<HTMLElement>(`.user-location-badge-${part}`)!.click();
const settle = async () => { for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0)); };
const circles = () => {
  const found: L.Circle[] = [];
  map.eachLayer((layer) => { if (layer instanceof L.Circle) found.push(layer); });
  return found;
};

function browser({ permission = 'prompt', secure = true, geolocation = true } = {}) {
  Object.defineProperty(window, 'isSecureContext', { value: secure, configurable: true });
  Object.defineProperty(navigator, 'permissions', { value: { query: async () => ({ state: permission }) }, configurable: true });
  Object.defineProperty(navigator, 'geolocation', { value: geolocation ? { getCurrentPosition: asked } : undefined, configurable: true });
}

async function open() {
  location = createUserLocation(map);
  await settle();
}

beforeEach(async () => {
  sessionStorage.clear();
  asked.mockClear();
  answer = (ok) => ok({ coords: { latitude: 41.501, longitude: 2.401, accuracy: 920 } });
  await language('ca');
  map = L.map(mapElement(), { preferCanvas: true }).setView([41.5, 2.4], 13);
});
afterEach(() => {
  location?.destroy();
  location = null;
  map.remove();
});

describe('the visitor on the map', () => {
  it.each(['prompt', 'denied'])('never asks on load while the permission is %s', async (permission) => {
    browser({ permission });
    await open();
    expect(asked).not.toHaveBeenCalled();
    if (permission === 'denied') {
      expect(badge()).toBeNull();
      return;
    }
    expect(badge()!.style.display).toBe('flex');
    expect(badge()!.getAttribute('role')).toBe('status');
    press('retry');
    expect(asked).toHaveBeenCalledOnce();
    expect(all('.user-location-marker')).toHaveLength(1);
  });

  it('is located on load when that was allowed before', async () => {
    browser({ permission: 'granted' });
    await open();
    expect(asked).toHaveBeenCalledOnce();
    expect(badge()).toBeNull();
    expect(all('.user-location-marker .user-location-pulse')).toHaveLength(1);
    expect(circles().map((c) => c.getRadius())).toEqual([500]);
  });

  it('asks nothing once the button was closed', async () => {
    browser();
    await open();
    press('close');
    expect(sessionStorage.getItem('arribo_loc_hint_dismissed')).toBe('1');
    expect(badge()!.style.display).toBe('none');
    location!.destroy();
    browser({ permission: 'granted' });
    await open();
    expect(asked).not.toHaveBeenCalled();
    expect(badge()).toBeNull();
  });

  it('says why it cannot: refused, failed, insecure or unsupported, in the current language', async () => {
    browser();
    await open();
    answer = (_ok, fail) => fail({ code: 1 });
    press('retry');
    const refused = badge()!.textContent;
    await setLang('en');
    expect(badge()!.textContent).not.toBe(refused);
    expect(badge()!.textContent).toContain('lock');
    answer = (_ok, fail) => fail({ code: 3 });
    press('retry');
    expect(badge()!.style.display).toBe('flex');
    for (const [setup, word] of [[{ secure: false }, 'HTTPS'], [{ geolocation: false }, 'browser']] as const) {
      browser(setup);
      asked.mockClear();
      press('retry');
      expect(badge()!.textContent).toContain(word);
      expect(asked).not.toHaveBeenCalled();
    }
  });

  it('moves the one dot and resizes or drops its accuracy circle', async () => {
    browser();
    await open();
    for (const [accuracy, radius] of [[920, [500]], [85, [85]], [0, []]] as const) {
      answer = (ok) => ok({ coords: { latitude: 41.502, longitude: 2.402, accuracy } });
      press('retry');
      expect(circles().map((c) => c.getRadius())).toEqual(radius);
      expect(all('.user-location-marker')).toHaveLength(1);
    }
    expect(badge()!.style.display).toBe('none');
  });
});
