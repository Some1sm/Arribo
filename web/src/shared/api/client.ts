/**
 * The only place that calls fetch: timeouts, aborts, stale-answer guards and shared caching.
 *
 * - `LatestRequest`: one request slot of a screen (a search box, a board). A new call aborts
 *   the previous one, and an answer that is no longer wanted rejects with `AbortError`.
 * - `fetchShared`: catalogue-like data wanted by several parts of a page: one request in
 *   flight per key and a short memory cache.
 */

export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly body: unknown, readonly headers?: Headers) {
    super(message);
  }
}

export interface RequestOptions {
  signal?: AbortSignal | null | undefined;
  /** Default 15 s. */
  timeoutMs?: number;
  headers?: Record<string, string>;
  /** Read the JSON body of an error answer: its `error` becomes the message. */
  parseErrorBody?: boolean;
}

/** Live times still on their way: how soon to ask again, and how often. */
export const LIVE_AGAIN_MS = 1500;
export const LIVE_TRIES = 4;

const obsolete = () => new DOMException('Obsolete request', 'AbortError');
const timedOutError = () => new DOMException('Request timed out', 'TimeoutError');

export function isAbortError(err: unknown): boolean {
  return (err as { name?: string } | null)?.name === 'AbortError';
}

export type Task<T> =
  | string
  | (RequestOptions & { url: string })
  | ((ctx: { signal: AbortSignal; json: <U = T>(url: string, opts?: RequestOptions) => Promise<U> }) => Promise<T> | T);

interface Life {
  signal: AbortSignal;
  external: AbortSignal | null;
  generation: number;
  timedOut: () => boolean;
  opts: RequestOptions;
  done: () => void;
}

export class LatestRequest {
  private generation = 0;
  private controller: AbortController | null = null;

  /** Aborts what is running; its answer will be ignored. */
  cancel(): void {
    this.generation++;
    this.controller?.abort();
    this.controller = null;
  }

  dispose(): void {
    this.cancel();
  }

  json<T>(url: string, opts: RequestOptions = {}): Promise<T> {
    return this.run(opts, (life) => this.fetchJson<T>(url, life, life.opts));
  }

  /** A page of our own server, and the address it turned out to be at. */
  text(url: string, opts: RequestOptions = {}): Promise<{ text: string; url: string }> {
    return this.run(opts, async (life) => {
      const response = await fetch(url, { signal: life.signal });
      if (!response.ok) throw new ApiError(`HTTP ${response.status}`, response.status, null, response.headers);
      return { text: await response.text(), url: response.url };
    });
  }

  /**
   * A departure board. When the operator is slow the server answers with the timetable and
   * `livePending`: `show` gets that, and the board is asked again until the live times are in.
   */
  async board<T extends { data?: object | null }>(url: string, show: (answer: T) => void): Promise<void> {
    for (let tries = 0; ; tries++) {
      let answer: T;
      try {
        answer = await this.json<T>(url);
      } catch (err) {
        if (!tries || isAbortError(err)) throw err;
        return; // the timetable is on the screen already
      }
      show(answer);
      if (!(answer?.data as { livePending?: boolean } | null | undefined)?.livePending || tries === LIVE_TRIES) return;
      const mine = this.generation;
      await new Promise((resolve) => setTimeout(resolve, LIVE_AGAIN_MS));
      if (this.generation !== mine) throw obsolete();
    }
  }

  /** Several requests that live and die together; each settles on its own. */
  allSettled<T = unknown>(tasks: ReadonlyArray<Task<T>>, opts: RequestOptions = {}): Promise<Array<PromiseSettledResult<T>>> {
    return this.run(opts, (life) => {
      const child = <U>(url: string, item: RequestOptions = {}) =>
        this.fetchJson<U>(url, life, {
          ...life.opts,
          ...item,
          signal: life.external,
        });
      return Promise.allSettled(tasks.map((task): Promise<T> => {
        if (typeof task === 'string') return child<T>(task);
        if (typeof task === 'function') {
          try { return Promise.resolve(task({ signal: life.signal, json: child })); } catch (e) { return Promise.reject(e); }
        }
        return child<T>(task.url, task);
      }));
    });
  }

  private async run<T>(opts: RequestOptions, work: (life: Life) => Promise<T>): Promise<T> {
    const life = this.start(opts);
    const stale = () => life.generation !== this.generation || Boolean(life.external?.aborted);
    try {
      if (life.external?.aborted) throw obsolete();
      const result = await work(life);
      if (life.timedOut()) throw timedOutError();
      if (stale()) throw obsolete();
      return result;
    } catch (err) {
      if (life.timedOut()) throw timedOutError();
      if (stale()) throw obsolete();
      throw err;
    } finally {
      life.done();
    }
  }

  private start(opts: RequestOptions): Life {
    this.cancel();
    const timeoutMs = opts.timeoutMs !== undefined && Number.isFinite(opts.timeoutMs) && opts.timeoutMs > 0 ? opts.timeoutMs : 15000;
    const generation = this.generation;
    const controller = new AbortController();
    this.controller = controller;
    let timedOut = false;
    const external = opts.signal ?? null;
    const relay = () => controller.abort();
    if (external?.aborted) controller.abort();
    else external?.addEventListener('abort', relay, { once: true });
    const timer = external?.aborted ? undefined : setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, timeoutMs);
    return {
      signal: controller.signal,
      external,
      generation,
      timedOut: () => timedOut,
      opts,
      done: () => {
        clearTimeout(timer);
        external?.removeEventListener('abort', relay);
        if (this.controller === controller) this.controller = null;
      },
    };
  }

  private async fetchJson<T>(url: string, life: Life, opts: RequestOptions): Promise<T> {
    const stale = () => life.generation !== this.generation || Boolean(opts.signal?.aborted);
    const response = await fetch(url, opts.headers ? { signal: life.signal, headers: opts.headers } : { signal: life.signal });
    if (stale()) throw obsolete();
    if (response.ok === false) {
      let body: unknown = null;
      if (opts.parseErrorBody) {
        try { body = await response.json(); } catch { /* not JSON */ }
      }
      if (stale()) throw obsolete();
      const fields = body as { error?: string; message?: string } | null;
      throw new ApiError(fields?.error || fields?.message || `HTTP ${response.status}`, response.status, body, response.headers);
    }
    const body = (await response.json()) as T;
    if (life.timedOut()) throw timedOutError();
    if (stale()) throw obsolete();
    return body;
  }
}

interface Entry {
  promise: Promise<unknown> | null;
  value: unknown;
  at: number;
}

const entries = new Map<string, Entry>();

export interface SharedOptions {
  ttlMs?: number;
  force?: boolean;
  signal?: AbortSignal | null | undefined;
}

function withSignal<T>(promise: Promise<T>, signal: AbortSignal | null | undefined): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) return Promise.reject(obsolete());
  return new Promise((resolve, reject) => {
    const onAbort = () => reject(obsolete());
    signal.addEventListener('abort', onAbort, { once: true });
    promise.then(resolve, reject).finally(() => signal.removeEventListener('abort', onAbort));
  });
}

/** Longer than the others: the catalogue is the largest answer. Without one, everybody who asks later would wait for it too. */
const SHARED_TIMEOUT_MS = 30000;
const answeredInTime = <T>(work: Promise<T>) => new Promise<T>((resolve, reject) => {
  const timer = setTimeout(() => reject(timedOutError()), SHARED_TIMEOUT_MS);
  work.then(resolve, reject).finally(() => clearTimeout(timer));
});

/**
 * Resolves null for an HTTP error (nothing is cached then). `signal` only stops this caller's
 * wait: the shared request goes on for the others.
 */
export function fetchShared<T>(key: string, url: string, { ttlMs = 15000, force = false, signal = null }: SharedOptions = {}): Promise<T | null> {
  if (signal?.aborted) return Promise.reject(obsolete());
  const existing = entries.get(key);
  if (!force && existing) {
    if (existing.promise) return withSignal(existing.promise as Promise<T | null>, signal);
    if (existing.value !== undefined && Date.now() - existing.at < ttlMs) return Promise.resolve(existing.value as T);
  }
  const entry: Entry = { promise: null, value: undefined, at: 0 };
  const forget = () => {
    if (entries.get(key) === entry) entries.delete(key);
  };
  const answer = new Promise<Response>((resolve) => resolve(fetch(url)))
    .then((r) => (r.ok ? (r.json() as Promise<T>) : null));
  const promise = answeredInTime(answer)
    .then((data) => {
      if (data === null || data === undefined) {
        forget();
        return null;
      }
      entry.value = data;
      entry.at = Date.now();
      entry.promise = null;
      return data;
    }, (err: unknown) => {
      forget();
      throw err;
    });
  entry.promise = promise;
  entries.set(key, entry);
  return withSignal(promise, signal);
}

/** For tests. */
export function clearSharedCache(): void {
  entries.clear();
}
