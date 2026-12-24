/**
 * Refreshes the shown results: 30, 60 and 120 s while nothing changes (120 s for timetables
 * only), stops after 15 minutes without the visitor touching anything, and sleeps with the tab.
 */
export const REALTIME_DELAYS_MS = [30000, 60000, 120000] as const;
export const TIMETABLE_DELAY_MS = 120000;
export const IDLE_CAP_MS = 15 * 60 * 1000;
export const RESUME_COOLDOWN_MS = 30000;

export interface PollHost {
  /** There are results worth refreshing: not a future departure, not offline. */
  eligible: () => boolean;
  realTime: () => boolean;
  /** Changes with every new search: an answer for an older one is ignored. */
  generation: () => number;
  /** Asks again. `changed` restarts the backoff; `unchanged` and `failed` lengthen it. */
  refresh: () => Promise<'changed' | 'unchanged' | 'failed'>;
  cancel: () => void;
  /** The time of the trip the visitor picked, in which it is followed whether they touch the page or not. */
  trip?: () => { from: number; to: number } | null;
}

export function createPoller(host: PollHost) {
  let timer: ReturnType<typeof setTimeout> | null = null;
  let step = 0;
  let inFlight = false;
  let lastInteraction: number | null = null;
  let lastFetchAt: number | null = null;

  const clear = () => {
    if (timer !== null) clearTimeout(timer);
    timer = null;
  };
  const delay = () => (host.realTime() ? REALTIME_DELAYS_MS[Math.min(step, REALTIME_DELAYS_MS.length - 1)]! : TIMETABLE_DELAY_MS);
  const idle = (now: number) => (lastInteraction === null ? 0 : now - lastInteraction);
  const cap = (now: number) => {
    const trip = host.trip?.();
    return trip && trip.from <= now && now < trip.to ? Infinity : IDLE_CAP_MS;
  };
  /** Until the time of the trip comes there is nothing to ask, but somebody is waiting for it. */
  const sleep = (now: number) => {
    const from = host.trip?.()?.from ?? 0;
    if (from > now && from - now < 2 ** 31) timer = setTimeout(() => start(0), from - now);
  };
  const reset = (now = Date.now()) => {
    step = 0;
    lastInteraction = now;
  };

  function start(override: number | null = null): void {
    clear();
    if (document.hidden) return;
    const now = Date.now();
    if (!host.eligible()) return sleep(now);
    lastInteraction ??= now;
    const wait = override === null ? delay() : Math.max(0, override);
    if (idle(now) + wait >= cap(now)) return sleep(now);
    timer = setTimeout(() => {
      timer = null;
      if (!document.hidden && idle(Date.now()) < cap(Date.now())) void refresh();
    }, wait);
  }

  async function refresh(): Promise<void> {
    if (inFlight || !host.eligible()) return;
    inFlight = true;
    const generation = host.generation();
    let outcome: 'changed' | 'unchanged' | 'failed' = 'failed';
    try {
      outcome = await host.refresh();
    } catch { /* a failed refresh keeps what is on screen */ } finally {
      inFlight = false;
      if (generation === host.generation()) {
        step = outcome === 'changed' ? 0 : Math.min(step + 1, REALTIME_DELAYS_MS.length - 1);
        start();
      }
    }
  }

  function stop(): void {
    clear();
    host.cancel();
  }

  return {
    reset,
    start: () => start(),
    stop,
    refresh,
    /** A plan answer arrived. */
    fetched(now = Date.now()) {
      lastFetchAt = now;
    },
    busy: () => inFlight,
    scheduled: () => timer !== null,
    visibilityChanged(): void {
      if (document.hidden) {
        stop();
        return;
      }
      if (!host.eligible()) {
        start();
        return;
      }
      stop();
      const now = Date.now();
      if (idle(now) >= cap(now)) reset(now);
      const elapsed = lastFetchAt === null ? Infinity : Math.max(0, now - lastFetchAt);
      if (elapsed >= RESUME_COOLDOWN_MS) {
        lastInteraction = now;
        void refresh();
      } else {
        start(delay() - elapsed);
      }
    },
  };
}
