import { vi } from 'vitest';

export function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

export const reply = (body: unknown, status = 200) =>
  ({ ok: status >= 200 && status < 300, status, headers: new Headers(), json: async () => body }) as Response;

/** A fetch that never answers on its own and rejects when its signal aborts. */
export function hangingFetch() {
  const calls: { url: string; signal: AbortSignal; answer: ReturnType<typeof deferred<Response>> }[] = [];
  const fetch = vi.fn((url: string, init?: RequestInit) => {
    const answer = deferred<Response>();
    const signal = init!.signal!;
    signal.addEventListener('abort', () => answer.reject(new DOMException('Aborted', 'AbortError')));
    calls.push({ url, signal, answer });
    return answer.promise;
  });
  return { fetch, calls };
}

export async function until(check: () => boolean, turns = 200): Promise<void> {
  for (let i = 0; i < turns && !check(); i++) await new Promise((r) => setTimeout(r, 0));
}
