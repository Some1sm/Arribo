import { flush } from 'solid-js';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { initI18n } from '../src/shared/i18n/runtime';
import { createNearby, formatZoneRadius, zoneName } from '../src/shared/stops/nearby';
import { hangingFetch, reply } from './helpers';

beforeAll(() => initI18n([commonNs, mainNs]));

describe('nearby stops', () => {
  it('formats radii and names zones', () => {
    expect([formatZoneRadius(800), formatZoneRadius(1000), formatZoneRadius(1500), formatZoneRadius('x')]).toEqual(['800 m', '1 km', '1.5 km', '800 m']);
    expect(zoneName({ lat: 0, lon: 0, radius: 800, label: 'Casa' })).toBe('Casa');
    expect(zoneName({ lat: 0, lon: 0, radius: 800, label: '' })).not.toBe('');
  });

  it('goes through loading to stops, empty, error and closed', async () => {
    const fetch = vi.fn(async (_url: string) => reply({ stops: [{ id: '1' }] }));
    vi.stubGlobal('fetch', fetch);
    const nearby = createNearby();
    const loading = nearby.load(0, 0, '', 50000);
    flush();
    expect(nearby.state()).toMatchObject({ status: 'loading', lat: 0, lon: 0, radius: 10000, labelKey: 'stopFeat.nearbyDefault' });
    await loading;
    flush();
    expect(nearby.state().status).toBe('stops');
    expect(fetch.mock.calls[0]![0]).toContain('lat=0');
    fetch.mockResolvedValueOnce(reply({ stops: [] }));
    await nearby.load(1, 1, 'Here');
    flush();
    expect(nearby.state()).toMatchObject({ status: 'empty', label: 'Here', labelKey: null });
    vi.spyOn(console, 'error').mockImplementation(() => {});
    fetch.mockResolvedValueOnce(reply({}, 500));
    await nearby.load(1, 1);
    flush();
    expect(nearby.state().status).toBe('error');
    nearby.close();
    flush();
    expect(nearby.state().status).toBe('closed');
  });

  it('a closed section ignores a late answer', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const nearby = createNearby();
    const loading = nearby.load(1, 1);
    nearby.close();
    expect(calls[0]!.signal.aborted).toBe(true);
    await loading;
    flush();
    expect(nearby.state().status).toBe('closed');
  });
});
