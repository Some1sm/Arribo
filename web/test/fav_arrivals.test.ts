import { flush } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createFavArrivals } from '../src/pages/home/landing/favArrivals';
import { LIVE_AGAIN_MS } from '../src/shared/api/client';
import type { FavoriteStop } from '../src/shared/stops/favorites';
import { reply } from './helpers';

const stop = (id: string, lines: unknown[]) => ({ id, name: id, lines }) as unknown as FavoriteStop;
const departure = (minutesAway: number, extra: object = {}) => ({ departureTime: '12:00', minutesAway, ...extra });

afterEach(() => { vi.useRealTimers(); });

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

  it('marks the timetable’s times on a day it is not sure of, not the buses that were seen', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.includes('fgc')) return reply({ success: true, data: { holiday: { kind: 'unsure' }, departures: [departure(1, { isRealTime: true }), departure(3)] } });
      if (url.includes('renfe')) return reply({ success: true, data: { holiday: { kind: 'section', some: true }, departures: [departure(5), departure(7, { mayNotRun: true })] } });
      return reply({ data: { 9: { holiday: { kind: 'early' }, departures: [departure(9)] } } });
    }));
    const favs = createFavArrivals();
    await favs.fetch([stop('8', ['fgc:L6', 'renfe:R1']), stop('9', ['1'])]);
    flush();
    expect(favs.get('8')!.departures.map((d) => d.mayNotRun ?? false)).toEqual([false, true, false, true]);
    expect(favs.get('9')!.departures[0]!.mayNotRun).toBe(true);
  });

  it('does not take an operator that does not answer for a stop without buses', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => (url.includes('sagales')
      ? reply({ success: true, data: { sourceDown: true, departures: [] } })
      : reply({ success: true, data: { departures: [] } }))));
    const favs = createFavArrivals();
    await favs.fetch([stop('7', ['sagales:550']), stop('8', ['fgc:L6'])]);
    flush();
    expect([favs.get('7')!.status, favs.get('8')!.status]).toEqual(['error', 'ok']);
  });

  it('keeps the next ones of the timetable when nothing comes soon, of all its lines in order', async () => {
    const far = (at: string, sourceDown = false) => reply({ success: true, data: { departures: [], sourceDown, laterDepartures: [departure(600, { expectedIso: at, date: '2026-12-26' })] } });
    vi.stubGlobal('fetch', vi.fn(async (url: string) => (url.includes('sagales') ? far('2026-12-26T06:00:00.000Z', true) : far('2026-12-26T05:00:00.000Z'))));
    const favs = createFavArrivals();
    await favs.fetch([stop('7', ['sagales:550', 'fgc:L6'])]);
    flush();
    const got = favs.get('7')!;
    expect([got.status, got.departures.length]).toEqual(['ok', 0]);
    expect(got.later!.map((d) => d.lineCode)).toEqual(['L6', '550']);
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

  it('asks again only for the stops whose live times were on their way', async () => {
    vi.useFakeTimers();
    const asked: string[] = [];
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      const ids = new URL(url, 'https://x.test').searchParams.get('stopIds')!;
      asked.push(ids);
      return reply({ data: Object.fromEntries(ids.split(',').map((id) =>
        [id, id === '2' && asked.length === 1 ? { livePending: true, departures: [departure(8)] } : { departures: [departure(5)] }])) });
    }));
    const favs = createFavArrivals();
    await favs.fetch([stop('1', ['1']), stop('2', ['1'])]);
    flush();
    expect(favs.get('2')!.departures[0]!.minutesAway).toBe(8);
    await vi.advanceTimersByTimeAsync(LIVE_AGAIN_MS * 4);
    flush();
    expect(asked).toEqual(['1,2', '2']);
    expect(favs.get('2')!.departures[0]!.minutesAway).toBe(5);
  });
});
