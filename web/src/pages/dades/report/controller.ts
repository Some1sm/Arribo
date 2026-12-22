/** Loads the report of the chosen period: Mataró's, the trains' and Moventis together. */
import { createSignal } from 'solid-js';
import type { JournalismReport, JournalismResponse, Moventis, NetworkResponse } from '../../../shared/api/analytics';
import { isAbortError, LatestRequest } from '../../../shared/api/client';
import { fetchMoventisSummary } from '../../../shared/api/moventis';

const TTL_MS = 45000;

export interface ReportData {
  hours: number;
  report: JournalismReport;
  network: NetworkResponse | null;
  moventis: Moventis | null;
}

export type ReportState =
  | { status: 'loading' }
  | { status: 'empty' }
  | { status: 'error'; message: string }
  | { status: 'ready'; data: ReportData };

export function createReport() {
  const [state, setState] = createSignal<ReportState>({ status: 'loading' });
  const [busy, setBusy] = createSignal(false);
  const [network, setNetwork] = createSignal<NetworkResponse | null>(null);
  const [moventis, setMoventis] = createSignal<Moventis | null>(null);
  const request = new LatestRequest();
  const cache = new Map<number, ReportData & { at: number }>();
  let current: ReportData | null = null;

  const show = (data: ReportData) => {
    current = data;
    setNetwork(data.network);
    setMoventis(data.moventis);
    setState({ status: 'ready', data });
  };

  return {
    state,
    busy,
    network,
    moventis,
    async load(hours: number, force = false): Promise<void> {
      request.cancel();
      const cached = cache.get(hours);
      if (!force && cached && Date.now() - cached.at < TTL_MS) {
        setBusy(false);
        if (cached !== current) show(cached);
        return;
      }
      if (!current || force) setState({ status: 'loading' });
      setBusy(true);
      try {
        const [res, net, mov] = await request.allSettled<unknown>([
          ({ json }) => json(`/api/analytics/journalism?hours=${hours}`),
          // The trains' figures in the same shapes; optional.
          ({ json }) => json(`/api/analytics/network?hours=${hours}`).catch(() => null),
          // Moventis (scraped predictions, estimated buses); optional.
          ({ signal }) => (fetchMoventisSummary(hours, { signal, force }) as Promise<Moventis | null>).catch(() => null),
        ]);
        const netValue = net?.status === 'fulfilled' ? (net.value as NetworkResponse | null) : null;
        const movValue = mov?.status === 'fulfilled' ? (mov.value as Moventis | null) : null;
        const networkData = netValue?.success === true ? netValue : null;
        const body = res?.status === 'fulfilled' ? (res.value as JournalismResponse | null) : null;
        if (body?.success === true) {
          const data = { report: body.report || body, network: networkData, moventis: movValue, hours, at: Date.now() };
          cache.set(hours, data);
          show(data);
        } else {
          current = null;
          setNetwork(networkData);
          setMoventis(movValue);
          setState(res?.status === 'rejected' ? { status: 'error', message: (res.reason as Error).message } : { status: 'empty' });
        }
        setBusy(false);
      } catch (err) {
        if (isAbortError(err)) return;
        current = null;
        setState({ status: 'error', message: (err as Error).message });
        setBusy(false);
      }
    },
    /** The Moventis scope follows the scraper (every minute while shown). */
    updateMoventis(hours: number, next: Moventis) {
      setMoventis(next);
      const cached = cache.get(hours);
      if (cached) cached.moventis = next;
      if (current) show({ ...current, moventis: next });
    },
    dispose: () => request.dispose(),
  };
}

export type ReportController = ReturnType<typeof createReport>;
