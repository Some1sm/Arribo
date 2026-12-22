import { flush } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';
import { createFavArrivals } from '../src/pages/home/landing/favArrivals';
import type { FavoriteStop } from '../src/shared/stops/favorites';
import { reply } from './helpers';

const stop = (id: string, lines: unknown[]) => ({ id, name: id, lines }) as unknown as FavoriteStop;
const departure = (minutesAway: number, extra: object = {}) => ({ departureTime: '12:00', minutesAway, ...extra });

describe('arrivals of starred stops', () => {
  it('merges the lines of another operator in arrival order, and survives one of them failing', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.includes('fgc%3AL6')) return reply({ success: true, data: { departures: [departure(9)] } });
      if (url.includes('amb%3AC10')) return reply({ success: true, data: { departures: [departure(3)] } });
      return reply({}, 500);
    }));
    const favs = createFavArrivals();
    await favs.fetch([stop('900', ['fgc:L6', 'amb:C10', 'amb:X'])]);
    flush();
    const got = favs.get('900')!;
    expect(got.status).toBe('ok');
    expect(got.departures.map((d) => d.minutesAway)).toEqual([3, 9]);
    // The operator's own code, without the "L" of the town's lines.
    expect(got.departures[0]!.lineCode).toBe('C10');
  });

  it('asks for town stops in batches of 50 and marks a failed batch', async () => {
    const asked: number[] = [];
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      const ids = new URL(url, 'https://x.test').searchParams.get('stopIds')!.split(',');
      asked.push(ids.length);
      if (ids.length < 50) return reply({}, 500);
      return reply({ data: Object.fromEntries(ids.map((id) => [id, { departures: [departure(1)] }])) });
    }));
    const favs = createFavArrivals();
    await favs.fetch(Array.from({ length: 53 }, (_, i) => stop(String(i + 1), ['1'])));
    flush();
    expect(asked).toEqual([50, 3]);
    expect(favs.get('1')!.status).toBe('ok');
    expect(favs.get('53')!.status).toBe('error');
  });
});
