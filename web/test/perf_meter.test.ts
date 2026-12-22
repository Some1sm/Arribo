import { afterEach, describe, expect, it, vi } from 'vitest';
import { startMeter, summarize } from '../src/shared/perf/meter';
import { meterWanted } from '../src/shared/perf/wanted';

afterEach(() => {
  sessionStorage.clear();
  vi.restoreAllMocks();
});

describe('the frame-rate display', () => {
  it('stays off unless the address asks for it, then stays on in the tab until turned off', () => {
    expect(meterWanted('')).toBe(false);
    expect(meterWanted('?perf=1')).toBe(true);
    expect(meterWanted('')).toBe(true);
    expect(meterWanted('?perf=0')).toBe(false);
    expect(meterWanted('')).toBe(false);
  });

  it('counts the frames of the last second and finds the longest wait of the last five', () => {
    const times: number[] = [];
    for (let at = 0; at <= 2000; at += 20) times.push(at);
    for (let at = 2100; at <= 4000; at += 20) times.push(at);
    expect(summarize(times, 4000)).toEqual({ fps: 50, worst: 100 });
    expect(summarize([], 4000)).toEqual({ fps: 0, worst: 0 });
  });

  it('is out of the way of touches and screen readers, and leaves nothing behind', () => {
    const cancel = vi.spyOn(window, 'cancelAnimationFrame');
    const stop = startMeter();
    const box = document.querySelector('.perf-meter')!;
    expect(box.getAttribute('aria-hidden')).toBe('true');
    stop();
    expect(document.querySelector('.perf-meter')).toBeNull();
    expect(cancel).toHaveBeenCalled();
  });
});
