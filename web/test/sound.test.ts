import { flush } from 'solid-js';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const frequencies: number[] = [];
let contexts = 0;
let broken = false;

class FakeAudio {
  currentTime = 0;
  destination = {};
  constructor() { contexts++; }
  createOscillator() {
    if (broken) throw new Error('no audio');
    return {
      type: '',
      frequency: { setValueAtTime: (v: number) => frequencies.push(v), exponentialRampToValueAtTime: (v: number) => frequencies.push(v) },
      connect: () => {},
      start: () => {},
      stop: () => {},
    };
  }
  createGain() {
    return { gain: { setValueAtTime: () => {}, exponentialRampToValueAtTime: () => {} }, connect: () => {} };
  }
}

const load = async () => {
  vi.resetModules();
  return import('../src/pages/home/state/sound');
};

beforeEach(() => {
  localStorage.clear();
  frequencies.length = 0;
  contexts = 0;
  broken = false;
  vi.stubGlobal('AudioContext', FakeAudio);
});

describe('arrival chime', () => {
  it('rings only when asked for, with one audio context, and remembers the choice', async () => {
    const sound = await load();
    sound.initSound();
    sound.chimeIfEnabled();
    expect(contexts).toBe(0);
    sound.toggleSound();
    flush();
    expect([sound.soundEnabled(), localStorage.getItem('c10_sound')]).toEqual([true, 'true']);
    sound.chimeIfEnabled();
    expect(contexts).toBe(1);
    expect(frequencies).toEqual([587.33, 880, 587.33, 880]);

    const next = await load();
    next.initSound();
    flush();
    expect(next.soundEnabled()).toBe(true);
    next.toggleSound();
    expect(localStorage.getItem('c10_sound')).toBe('false');
  });

  it('only warns when the browser cannot play', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const sound = await load();
    broken = true;
    expect(() => sound.playChime()).not.toThrow();
    expect(warn).toHaveBeenCalled();
  });
});
