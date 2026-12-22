/** The incidents of one line and period: cached for 45 s, one retry after 2 s when it fails. */
import { createSignal } from 'solid-js';
import { isAbortError, LatestRequest } from '../../../shared/api/client';
import type { IncidentsResponse } from '../../../shared/api/gaps';
import { LIST_LIMIT } from './model';

const TTL_MS = 45000;
const MAX_ENTRIES = 30;
const RETRY_MS = 2000;

export type IncidentsStatus =
  | { kind: 'loading'; line: string; retrying: boolean }
  | { kind: 'error'; line: string; hours: number }
  | { kind: 'ready'; line: string; hours: number; data: IncidentsResponse };

const cache = new Map<string, { data: IncidentsResponse; at: number }>();

export function clearIncidentCache(): void {
  cache.clear();
}

export function createIncidents() {
  const [status, setStatus] = createSignal<IncidentsStatus>({ kind: 'loading', line: 'all', retrying: false });
  const request = new LatestRequest();
  let retry: ReturnType<typeof setTimeout> | undefined;

  const stop = () => {
    clearTimeout(retry);
    request.cancel();
  };

  const load = async (line: string, hours: number, force = false, retried = false): Promise<void> => {
    stop();
    const key = `${line}:${hours}`;
    const hit = cache.get(key);
    if (!force && hit && Date.now() - hit.at < TTL_MS) {
      setStatus({ kind: 'ready', line, hours, data: hit.data });
      return;
    }
    setStatus({ kind: 'loading', line, retrying: retried });
    try {
      const params = new URLSearchParams({ line, hours: String(hours), limit: String(LIST_LIMIT), minDelay: '5' });
      const data = await request.json<IncidentsResponse>(`/api/analytics/incidents?${params}`);
      if (!data || data.success === false) throw new Error('no data');
      cache.delete(key);
      cache.set(key, { data, at: Date.now() });
      if (cache.size > MAX_ENTRIES) cache.delete(cache.keys().next().value!);
      setStatus({ kind: 'ready', line, hours, data });
    } catch (err) {
      if (isAbortError(err)) return;
      if (retried) setStatus({ kind: 'error', line, hours });
      else {
        setStatus({ kind: 'loading', line, retrying: true });
        retry = setTimeout(() => void load(line, hours, force, true), RETRY_MS);
      }
    }
  };

  return { status, load, dispose: stop };
}
