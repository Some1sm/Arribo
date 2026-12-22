/** Loads one month's report; answers are kept five minutes. */
import { createSignal } from 'solid-js';
import type { MonthlyReport } from '../../../shared/api/analytics';
import { ApiError, isAbortError, LatestRequest } from '../../../shared/api/client';

const TTL_MS = 300000;
export const TIMEOUT_MS = 15000;

const cache = new Map<string, { at: number; data: MonthlyReport }>();
let defaultMonth = '';

export type Failure = { kind: 'timeout' } | { kind: 'load'; detail: string | null } | { kind: 'connect'; detail: string | null };
export type MonthlyState = { status: 'loading' } | { status: 'error'; failure: Failure } | { status: 'ready'; data: MonthlyReport };

export function failureOf(err: unknown): Failure {
  const error = err as Error;
  if (error?.name === 'TimeoutError') return { kind: 'timeout' };
  if (err instanceof ApiError) {
    const body = err.body as { error?: string } | null | undefined;
    return { kind: 'load', detail: body?.error || err.message || `HTTP ${err.status}` };
  }
  return { kind: 'connect', detail: error?.message || null };
}

export function createMonthly() {
  const [state, setState] = createSignal<MonthlyState>({ status: 'loading' });
  const [busy, setBusy] = createSignal(false);
  const request = new LatestRequest();
  return {
    state,
    busy,
    /** `month` '' asks for the newest. Calls back with the month the answer is for. */
    async load(month: string, force: boolean, onMonth: (month: string) => void): Promise<void> {
      request.cancel();
      const key = month || defaultMonth;
      const hit = !force && key ? cache.get(key) : undefined;
      if (hit && Date.now() - hit.at < TTL_MS) {
        setBusy(false);
        setState({ status: 'ready', data: hit.data });
        onMonth(hit.data.month || key);
        return;
      }
      setState({ status: 'loading' });
      setBusy(true);
      try {
        const url = month ? `/api/analytics/report/monthly?month=${encodeURIComponent(month)}` : '/api/analytics/report/monthly';
        const data = await request.json<MonthlyReport>(url, { timeoutMs: TIMEOUT_MS, parseErrorBody: true });
        if (data?.success === true && !data.error) {
          if (!month && data.month) defaultMonth = data.month;
          cache.set(data.month || month || 'default', { at: Date.now(), data });
          setState({ status: 'ready', data });
          if (data.month) onMonth(data.month);
        } else {
          setState({ status: 'error', failure: { kind: 'load', detail: data?.error ?? null } });
        }
      } catch (err) {
        if (isAbortError(err)) return;
        setState({ status: 'error', failure: failureOf(err) });
      }
      setBusy(false);
    },
    dispose: () => request.dispose(),
  };
}
