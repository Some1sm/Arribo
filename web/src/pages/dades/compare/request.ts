/**
 * One answer that follows a URL: the previous one stays while the next loads. A refused or failed
 * request is sent again by itself; after `TRIES` failures it waits for the reader.
 */
import { createEffect, createSignal, onCleanup } from 'solid-js';
import { ApiError, isAbortError, LatestRequest } from '../../../shared/api/client';

export interface Answer<T> {
  data: T | null;
  /** `waiting`: too many requests, asked again in `seconds`. */
  status: 'loading' | 'ready' | 'waiting' | 'error';
  seconds?: number;
}

const TRIES = 3;
const AGAIN_MS = 2000;

export function createAnswer<T extends { success: boolean }>(url: () => string | null) {
  const [answer, setAnswer] = createSignal<Answer<T>>({ data: null, status: 'loading' });
  const request = new LatestRequest();
  let shown: T | null = null;
  let wanted: string | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const load = async (target: string, tries = 1) => {
    try {
      const data = await request.json<T>(target);
      if (!data?.success) throw new Error('no data');
      shown = data;
      setAnswer({ data, status: 'ready' });
    } catch (err) {
      if (isAbortError(err)) return;
      const status = err instanceof ApiError ? err.status : 0;
      if (status === 429) {
        const seconds = Math.min(60, Math.max(1, Number((err as ApiError).headers?.get('Retry-After')) || 10));
        setAnswer({ data: null, status: 'waiting', seconds });
        timer = setTimeout(() => void load(target, tries), seconds * 1000);
      } else if (tries < TRIES && status !== 400 && status !== 404) {
        timer = setTimeout(() => void load(target, tries + 1), AGAIN_MS * tries);
      } else setAnswer({ data: null, status: 'error' });
    }
  };
  const start = (target: string | null) => {
    clearTimeout(timer);
    request.cancel();
    wanted = target;
    setAnswer({ data: target ? shown : null, status: target ? 'loading' : 'ready' });
    if (target) void load(target);
  };
  createEffect(url, start);
  onCleanup(() => {
    clearTimeout(timer);
    request.dispose();
  });
  return { answer, retry: () => start(wanted) };
}
