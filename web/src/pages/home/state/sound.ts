/** The arrival chime: a choice kept on the device, and the sound itself. */
import { createSignal } from 'solid-js';

const KEY = 'c10_sound';
const stored = (): boolean => {
  try { return localStorage.getItem(KEY) === 'true'; } catch { return false; }
};

let on = false;
let audio: AudioContext | null = null;
const [enabled, setEnabled] = createSignal(false);

/** Reactive. */
export const soundEnabled = enabled;

export function initSound(): void {
  on = stored();
  setEnabled(on);
}

export function toggleSound(): void {
  on = !on;
  setEnabled(on);
  try { localStorage.setItem(KEY, String(on)); } catch { /* this page only */ }
  if (on) playChime();
}

/** Rings only if the visitor asked for it. */
export function chimeIfEnabled(): void {
  if (on) playChime();
}

/** Called from a tap: a sound that comes later, by itself, is only allowed in a context opened by one. */
export function unlockSound(): void {
  try {
    audio ??= new AudioContext();
    if (audio.state === 'suspended') void audio.resume();
  } catch { /* no sound here */ }
}

const ALARM_EVERY_MS = 1200;
const ALARM_TIMES = 25;

/** Loud and again and again, for somebody asleep. Returns what stops it. */
export function ringAlarm(): () => void {
  let times = 0;
  const again = () => {
    playChime(0.7);
    if (++times >= ALARM_TIMES) clearInterval(timer);
  };
  const timer = setInterval(again, ALARM_EVERY_MS);
  again();
  return () => clearInterval(timer);
}

export function playChime(volume = 0.15): void {
  try {
    unlockSound();
    if (!audio) return;
    const now = audio.currentTime;
    const tone = audio.createOscillator();
    const gain = audio.createGain();
    tone.type = 'sine';
    tone.frequency.setValueAtTime(587.33, now);
    tone.frequency.exponentialRampToValueAtTime(880, now + 0.3);
    gain.gain.setValueAtTime(volume, now);
    gain.gain.exponentialRampToValueAtTime(0.001, now + 0.4);
    tone.connect(gain);
    gain.connect(audio.destination);
    tone.start();
    tone.stop(now + 0.4);
  } catch (err) {
    console.warn('Audio play error:', err);
  }
}
