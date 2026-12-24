/** Loads the report of the chosen period: Mataró's, the trains' and Moventis together. */
import { createSignal } from 'solid-js';
import type { JournalismReport, JournalismResponse, Moventis, NetworkResponse } from '../../../shared/api/analytics';
import { isAbortError, LatestRequest } from '../../../shared/api/client';
import { fetchMoventisSummary } from '../../../shared/api/moventis';
import type { Others } from './model';

const TTL_MS = 45000;
/** The report waits this long for the other operators; then it is shown without them. */
const GRACE_MS = 1500;
/** The server gives itself 20 s for the trains' figures. */
const OTHERS_MS = 25000;

export interface ReportData {
  hours: number;
  report: JournalismReport;
  network: NetworkResponse | null;
  moventis: Moventis | null;
  others: Others;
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
  const main = new LatestRequest();
  const trains = new LatestRequest();
  const scraped = new LatestRequest();
  let run = 0;
  const cache = new Map<number, ReportData & { at: number }>();
  let current: ReportData | null = null;

  const show = (data: ReportData) => {
    current = data;
    setNetwork(data.network);
    setMoventis(data.moventis);
    setState({ status: 'ready', data });
  };

  const stop = () => {
    main.cancel();
    trains.cancel();
    scraped.cancel();
  };

  /** The trains' and Moventis' figures: optional, each with its own time. */
  async function loadOthers(hours: number, force: boolean): Promise<Pick<ReportData, 'network' | 'moventis' | 'others'>> {
    const [net, mov] = await Promise.allSettled([
      trains.json<NetworkResponse | null>(`/api/analytics/network?hours=${hours}`, { timeoutMs: OTHERS_MS }),
      scraped
        .allSettled<Moventis | null>([({ signal }) => fetchMoventisSummary(hours, { signal, force }) as Promise<Moventis | null>], { timeoutMs: OTHERS_MS })
        .then(([only]) => (only!.status === 'fulfilled' ? only!.value : Promise.reject(only!.reason as Error))),
    ]);
    const network = net.status === 'fulfilled' && net.value?.success === true ? net.value : null;
    // Followed or not, the server always answers for Moventis.
    const moventis = mov.status === 'fulfilled' ? mov.value : null;
    return { network, moventis, others: network && moventis ? 'here' : 'missing' };
  }

  return {
    state,
    busy,
    network,
    moventis,
    async load(hours: number, force = false): Promise<void> {
      stop();
      const mine = ++run;
      const cached = cache.get(hours);
      if (!force && cached && Date.now() - cached.at < TTL_MS) {
        setBusy(false);
        if (cached !== current) show(cached);
        return;
      }
      if (!current || force) setState({ status: 'loading' });
      setBusy(true);
      const others = loadOthers(hours, force);
      let failure: ReportState;
      try {
        const body = await main.json<JournalismResponse | null>(`/api/analytics/journalism?hours=${hours}`);
        if (body?.success === true) {
          const report = body.report || body;
          // Nearly always they come together, and the page is drawn once.
          const soon = await Promise.race([others, new Promise<null>((resolve) => setTimeout(() => resolve(null), GRACE_MS))]);
          if (mine !== run) return;
          if (!soon) show({ report, network: null, moventis: null, others: 'pending', hours });
          const rest = soon ?? (await others);
          if (mine !== run) return;
          const data = { report, ...rest, hours, at: Date.now() };
          // What failed is asked again the next time.
          if (rest.others === 'here') cache.set(hours, data);
          else cache.delete(hours);
          show(data);
          setBusy(false);
          return;
        }
        failure = { status: 'empty' };
      } catch (err) {
        if (isAbortError(err)) return;
        failure = { status: 'error', message: (err as Error).message };
      }
      if (mine !== run) return;
      current = null;
      setState(failure);
      setBusy(false);
      void others.then((rest) => {
        if (mine !== run) return;
        setNetwork(rest.network);
        setMoventis(rest.moventis);
      });
    },
    /** The Moventis scope follows the scraper (every minute while shown). */
    updateMoventis(hours: number, next: Moventis) {
      const cached = cache.get(hours);
      if (cached) cached.moventis = next;
      // An answer about the period that was left does not go under the new one.
      if (current?.hours === hours) show({ ...current, moventis: next });
    },
    dispose() {
      run++;
      stop();
    },
  };
}

export type ReportController = ReturnType<typeof createReport>;
