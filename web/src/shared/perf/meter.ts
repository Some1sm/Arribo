/**
 * An on-screen frame-rate display, for checking the site on a real phone: open any page with
 * `?perf=1`. It stays on in that tab until `?perf=0`. Never loaded otherwise.
 */
import './meter.css';

const WINDOW_MS = 1000;
const WORST_MS = 5000;
const REFRESH_MS = 500;

/** Frames per second over the last second, and the longest wait between two frames in the last five. */
export function summarize(times: readonly number[], now: number): { fps: number; worst: number } {
  let frames = 0;
  let worst = 0;
  for (let i = 1; i < times.length; i++) {
    const at = times[i]!;
    if (now - at > WORST_MS) continue;
    worst = Math.max(worst, at - times[i - 1]!);
    if (now - at < WINDOW_MS) frames++;
  }
  return { fps: Math.round((frames * 1000) / WINDOW_MS), worst: Math.round(worst) };
}

export function startMeter(): () => void {
  const box = document.createElement('div');
  box.className = 'perf-meter';
  box.setAttribute('aria-hidden', 'true');
  document.documentElement.append(box);
  let times: number[] = [];
  let shown = 0;
  let frame = 0;
  const tick = (now: number) => {
    times.push(now);
    if (now - shown >= REFRESH_MS) {
      shown = now;
      times = times.filter((at) => now - at <= WORST_MS + WINDOW_MS);
      const { fps, worst } = summarize(times, now);
      box.textContent = `${fps} fps\nmax ${worst} ms`;
    }
    frame = requestAnimationFrame(tick);
  };
  // Frames stop while the page is hidden: that gap is not a slow frame.
  const onVisibility = () => { times = []; };
  document.addEventListener('visibilitychange', onVisibility);
  frame = requestAnimationFrame(tick);
  return () => {
    cancelAnimationFrame(frame);
    document.removeEventListener('visibilitychange', onVisibility);
    box.remove();
  };
}
