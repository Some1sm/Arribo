import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, clearSharedCache, fetchShared, LatestRequest, LIVE_AGAIN_MS, LIVE_TRIES } from '../src/shared/api/client';
import { deferred, hangingFetch, reply } from './helpers';

afterEach(() => {
  vi.useRealTimers();
  clearSharedCache();
});

describe('LatestRequest', () => {
  it('resolves JSON and clears its timeout', async () => {
    vi.useFakeTimers();
    const fetch = vi.fn(async (_url: string, _init?: RequestInit) => reply({ stops: [1, 2] }));
    vi.stubGlobal('fetch', fetch);
    await expect(new LatestRequest().json('/api/stops')).resolves.toEqual({ stops: [1, 2] });
    expect(fetch.mock.calls[0]![0]).toBe('/api/stops');
    expect(vi.getTimerCount()).toBe(0);
  });

  it('aborts the previous call when a new one starts', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const req = new LatestRequest();
    const first = req.json('/api/first');
    const second = req.json('/api/second');
    expect(calls[0]!.signal.aborted).toBe(true);
    expect(calls[1]!.signal.aborted).toBe(false);
    await expect(first).rejects.toMatchObject({ name: 'AbortError' });
    calls[1]!.answer.resolve(reply({ winner: 'second' }));
    await expect(second).resolves.toEqual({ winner: 'second' });
  });

  it('rejects a stale body even when fetch ignores the abort', async () => {
    const gate = deferred<unknown>();
    let n = 0;
    vi.stubGlobal('fetch', vi.fn(async (url: string) =>
      (++n === 1 ? ({ ok: true, status: 200, json: () => gate.promise } as Response) : reply({ fresh: url }))));
    const req = new LatestRequest();
    const first = req.json('/api/stale');
    await Promise.resolve();
    await expect(req.json('/api/fresh')).resolves.toEqual({ fresh: '/api/fresh' });
    gate.resolve({ stale: true });
    await expect(first).rejects.toMatchObject({ name: 'AbortError', message: 'Obsolete request' });
  });

  it('dispose() aborts what is running', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const req = new LatestRequest();
    const pending = req.json('/api/disposed');
    req.dispose();
    expect(calls[0]!.signal.aborted).toBe(true);
    await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
  });

  it('throws HTTP <status>, or the body error when asked', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => reply({ error: 'unavailable' }, 503)));
    const req = new LatestRequest();
    await expect(req.json('/api/fail')).rejects.toThrow('HTTP 503');
    await expect(req.json('/api/fail', { parseErrorBody: true })).rejects.toBeInstanceOf(ApiError);
    await expect(req.json('/api/fail', { parseErrorBody: true })).rejects.toMatchObject({ message: 'unavailable', status: 503 });
  });

  it('times out after 15 s with TimeoutError', async () => {
    vi.useFakeTimers();
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const pending = new LatestRequest().json('/api/slow');
    const failed = expect(pending).rejects.toMatchObject({ name: 'TimeoutError', message: 'Request timed out' });
    await vi.advanceTimersByTimeAsync(14999);
    expect(calls[0]!.signal.aborted).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(calls[0]!.signal.aborted).toBe(true);
    await failed;
    expect(vi.getTimerCount()).toBe(0);
  });

  it('follows the caller signal', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const outer = new AbortController();
    const pending = new LatestRequest().json('/api/x', { signal: outer.signal });
    outer.abort();
    expect(calls[0]!.signal.aborted).toBe(true);
    await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
    await expect(new LatestRequest().json('/api/y', { signal: outer.signal })).rejects.toMatchObject({ name: 'AbortError' });
    expect(calls).toHaveLength(1);
  });

  it('allSettled settles each task and dies as a whole when superseded', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => (url.endsWith('bad') ? reply({}, 500) : reply({ url }))));
    const req = new LatestRequest();
    const results = await req.allSettled(['/api/a', '/api/bad', { url: '/api/c' }, ({ json }) => json('/api/d')]);
    expect(results.map((r) => r.status)).toEqual(['fulfilled', 'rejected', 'fulfilled', 'fulfilled']);
    const { fetch } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const old = req.allSettled(['/api/e']);
    req.cancel();
    await expect(old).rejects.toMatchObject({ name: 'AbortError' });
  });
});

describe('a board whose live times come later', () => {
  const pending = { data: { livePending: true } };
  const answers = (...list: unknown[]) => {
    const fetch = vi.fn(async () => {
      const next = list.length > 1 ? list.shift() : list[0];
      if (next instanceof Error) throw next;
      return reply(next);
    });
    vi.stubGlobal('fetch', fetch);
    return fetch;
  };

  it('shows the timetable first and asks again until they are in', async () => {
    vi.useFakeTimers();
    const fetch = answers(pending, pending, { data: { departures: [1] } });
    const shown: unknown[] = [];
    const done = new LatestRequest().board('/api/board', (a) => shown.push(a));
    await vi.advanceTimersByTimeAsync(LIVE_AGAIN_MS * 3);
    await done;
    expect(shown).toEqual([pending, pending, { data: { departures: [1] } }]);
    expect(fetch).toHaveBeenCalledTimes(3);
  });

  it('gives up after a while, and a failure after the first answer is no error', async () => {
    vi.useFakeTimers();
    const fetch = answers(pending);
    const all = new LatestRequest().board('/api/board', () => {});
    await vi.advanceTimersByTimeAsync(LIVE_AGAIN_MS * (LIVE_TRIES + 3));
    await all;
    expect(fetch).toHaveBeenCalledTimes(LIVE_TRIES + 1);
    answers(pending, new Error('offline'));
    const failing = new LatestRequest().board('/api/board', () => {});
    await vi.advanceTimersByTimeAsync(LIVE_AGAIN_MS * 2);
    await expect(failing).resolves.toBeUndefined();
    answers(new Error('offline'));
    await expect(new LatestRequest().board('/api/board', () => {})).rejects.toThrow('offline');
  });

  it('does not ask again once cancelled', async () => {
    vi.useFakeTimers();
    const fetch = answers(pending);
    const request = new LatestRequest();
    const board = request.board('/api/board', () => {});
    const settled = expect(board).rejects.toMatchObject({ name: 'AbortError' });
    await vi.advanceTimersByTimeAsync(10);
    request.cancel();
    await vi.advanceTimersByTimeAsync(LIVE_AGAIN_MS * 2);
    await settled;
    expect(fetch).toHaveBeenCalledTimes(1);
  });
});

describe('fetchShared', () => {
  it('shares one request in flight and caches it for the ttl', async () => {
    vi.useFakeTimers();
    const fetch = vi.fn(async () => reply({ lines: [] }));
    vi.stubGlobal('fetch', fetch);
    const both = await Promise.all([fetchShared('k', '/api/lines'), fetchShared('k', '/api/lines')]);
    expect(both[0]).toBe(both[1]);
    await fetchShared('k', '/api/lines', { ttlMs: 1000 });
    expect(fetch).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(1001);
    await fetchShared('k', '/api/lines', { ttlMs: 1000 });
    await fetchShared('k', '/api/lines', { force: true });
    expect(fetch).toHaveBeenCalledTimes(3);
  });

  it('resolves null on an HTTP error and caches nothing', async () => {
    const fetch = vi.fn(async () => reply({}, 500));
    vi.stubGlobal('fetch', fetch);
    await expect(fetchShared('e', '/api/lines')).resolves.toBeNull();
    await fetchShared('e', '/api/lines');
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it('a signal stops only that caller', async () => {
    const gate = deferred<Response>();
    vi.stubGlobal('fetch', vi.fn(() => gate.promise));
    const stop = new AbortController();
    const one = fetchShared('s', '/api/lines', { signal: stop.signal });
    const two = fetchShared('s', '/api/lines');
    stop.abort();
    await expect(one).rejects.toMatchObject({ name: 'AbortError' });
    gate.resolve(reply({ ok: 1 }));
    await expect(two).resolves.toEqual({ ok: 1 });
  });
});
