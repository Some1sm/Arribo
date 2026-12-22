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

export function playChime(): void {
  try {
    audio ??= new AudioContext();
    const now = audio.currentTime;
    const tone = audio.createOscillator();
    const gain = audio.createGain();
    tone.type = 'sine';
    tone.frequency.setValueAtTime(587.33, now);
    tone.frequency.exponentialRampToValueAtTime(880, now + 0.3);
    gain.gain.setValueAtTime(0.15, now);
    gain.gain.exponentialRampToValueAtTime(0.001, now + 0.4);
    tone.connect(gain);
    gain.connect(audio.destination);
    tone.start();
    tone.stop(now + 0.4);
  } catch (err) {
    console.warn('Audio play error:', err);
  }
}
