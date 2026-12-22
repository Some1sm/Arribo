/** One answer that follows a URL: the previous one stays while the next loads. */
import { createEffect, createSignal, onCleanup } from 'solid-js';
import { isAbortError, LatestRequest } from '../../../shared/api/client';

export interface Answer<T> {
  data: T | null;
  status: 'loading' | 'ready' | 'error';
}

export function createAnswer<T extends { success: boolean }>(url: () => string | null) {
  const [answer, setAnswer] = createSignal<Answer<T>>({ data: null, status: 'loading' });
  const request = new LatestRequest();
  let shown: T | null = null;
  const load = async (target: string) => {
    try {
      const data = await request.json<T>(target);
      if (!data?.success) throw new Error('no data');
      shown = data;
      setAnswer({ data, status: 'ready' });
    } catch (err) {
      if (!isAbortError(err)) setAnswer({ data: null, status: 'error' });
    }
  };
  createEffect(url, (target) => {
    request.cancel();
    setAnswer({ data: target ? shown : null, status: target ? 'loading' : 'ready' });
    if (target) void load(target);
  });
  onCleanup(() => request.dispose());
  return answer;
}
