/**
 * The per-operator figures (/api/analytics/operators), their daily trends and the one open line.
 * The panel polls every two minutes while it can be seen and stops when it cannot.
 */
import { createSignal, flush } from 'solid-js';
import type { LineDetail, Operator, OperatorsResponse, Trend } from '../../../shared/api/analytics';
import { isAbortError, LatestRequest } from '../../../shared/api/client';

export const POLL_MS = 120000;
/** After a first load that failed: there is nothing on the screen yet. */
const RETRY_MS = 15000;
const TREND_TTL_MS = 5 * 60 * 1000;
const CACHE_CAP = 40;

export interface OpenLine {
  agency: string;
  line: string;
}
export type LineState = { status: 'loading' } | { status: 'error' } | { status: 'ready'; data: LineDetail };

/** An operator has something to show. */
export const isActive = (ops: readonly Operator[]) => ops.some((o) => (o.visits ?? 0) > 0 || o.feed || o.tier === 'timetable');

export function createOperators(initialHours: number) {
  const [ops, setOps] = createSignal<readonly Operator[]>([]);
  /** The first answer has arrived: every operator id is known. */
  const [known, setKnown] = createSignal(false);
  const [failed, setFailed] = createSignal(false);
  const [generatedAt, setGeneratedAt] = createSignal<string | number | null>(null);
  const [days, setDays] = createSignal(30);
  const [openLine, setOpenLine] = createSignal<OpenLine | null>(null);
  const [lineState, setLineState] = createSignal<LineState>({ status: 'loading' });
  /** Bumped when a trend arrives or fails, so charts read the cache again. */
  const [trendVersion, setTrendVersion] = createSignal(0);

  // Plain copies: handlers run between a write and its flush.
  let hours = initialHours;
  let trendDays = 30;
  let current: readonly Operator[] = [];
  let open: OpenLine | null = null;
  let answered = false;
  let visible = false;
  let lastFetchAt = 0;
  let pending = false;
  let inFlight = false;
  let timer: ReturnType<typeof setInterval> | null = null;
  let retry: ReturnType<typeof setTimeout> | undefined;

  const loadReq = new LatestRequest();
  const daysReq = new LatestRequest();
  const lineReq = new LatestRequest();
  const historyReqs = new Map<string, LatestRequest>();
  const trends = new Map<string, { at: number; data: Trend }>();
  const trendPending = new Set<string>();
  const trendFailed = new Set<string>();

  const trendKey = (agency: string, line = '') => `${agency}:${line}:${trendDays}`;
  const bump = () => setTrendVersion((v) => v + 1);
  const fresh = (key: string) => {
    const hit = trends.get(key);
    return Boolean(hit && Date.now() - hit.at < TREND_TTL_MS);
  };
  const store = (key: string, data: Trend) => {
    trends.set(key, { at: Date.now(), data });
    if (trends.size > CACHE_CAP) trends.delete(trends.keys().next().value!);
    trendFailed.delete(key);
  };

  async function loadTrend(agency: string, line = ''): Promise<void> {
    const key = trendKey(agency, line);
    if (fresh(key) || trendPending.has(key)) return;
    trendPending.add(key);
    let request = historyReqs.get(key);
    if (!request) historyReqs.set(key, (request = new LatestRequest()));
    try {
      const q = `agency=${encodeURIComponent(agency)}${line ? `&line=${encodeURIComponent(line)}` : ''}&days=${trendDays}`;
      const data = await request.json<Trend>(`/api/analytics/operators/history?${q}`);
      if (!data?.success) throw new Error('Invalid history response');
      store(key, data);
    } catch (err) {
      if (isAbortError(err)) {
        trendPending.delete(key);
        return;
      }
      // A stale chart stays as it was; one never loaded says it failed.
      if (!trends.has(key)) trendFailed.add(key);
    }
    trendPending.delete(key);
    bump();
  }

  const hasHistory = (agency: string) => current.find((o) => o.id === agency)?.hasHistory !== false;

  async function loadLine(): Promise<void> {
    if (!open) return;
    const { agency, line } = open;
    try {
      const data = await lineReq.json<LineDetail>(
        `/api/analytics/operators/line?agency=${encodeURIComponent(agency)}&line=${encodeURIComponent(line)}&hours=${hours}`,
      );
      if (open?.agency !== agency || open.line !== line) return;
      setLineState(data.success ? { status: 'ready', data } : { status: 'error' });
      if (data.success && hasHistory(agency)) void loadTrend(agency, line);
    } catch (err) {
      if (!isAbortError(err)) setLineState({ status: 'error' });
    }
  }

  async function load(): Promise<void> {
    pending = false;
    clearTimeout(retry);
    daysReq.cancel();
    lastFetchAt = Date.now();
    inFlight = true;
    try {
      const data = await loadReq.json<OperatorsResponse>(`/api/analytics/operators?hours=${hours}&trendDays=${trendDays}`);
      inFlight = false;
      const next = Array.isArray(data.operators) ? data.operators : [];
      for (const op of next) if (op.trend && op.id) store(trendKey(op.id), op.trend);
      current = next;
      answered = true;
      setOps(next);
      setKnown(true);
      setFailed(false);
      setGeneratedAt(data.generatedAt || Date.now());
      bump();
      poll(isActive(next));
      void loadLine();
    } catch (err) {
      if (isAbortError(err)) return;
      inFlight = false;
      // The cards on the screen stay, with the time they are from.
      if (answered) return;
      setFailed(true);
      retry = setTimeout(() => {
        if (visible) void load();
      }, RETRY_MS);
    }
  }

  function poll(active: boolean) {
    if (active && !timer) timer = setInterval(() => { if (visible) void load(); }, POLL_MS);
    else if (!active && timer) {
      clearInterval(timer);
      timer = null;
    }
  }

  return {
    ops,
    known,
    failed,
    generatedAt,
    days,
    openLine,
    lineState,
    load,
    loadTrend,
    /** The cached trend; `failed` when it never loaded. */
    trend(agency: string, line = ''): { data: Trend | null; failed: boolean } {
      trendVersion();
      days();
      const key = trendKey(agency, line);
      return { data: trends.get(key)?.data ?? null, failed: trendFailed.has(key) };
    },
    /** Told whether the panel can be seen; loads what went stale meanwhile. */
    setVisible(next: boolean) {
      visible = next;
      if (!answered) {
        if (next && lastFetchAt && !inFlight) void load();
        return;
      }
      if (next) {
        if (pending || Date.now() - lastFetchAt >= POLL_MS) void load();
        return;
      }
      if (inFlight) {
        loadReq.cancel();
        inFlight = false;
        pending = true;
      }
      daysReq.cancel();
    },
    /** The tab came back: a 15 s old answer is stale enough. */
    wake() {
      if (visible && (pending || Date.now() - lastFetchAt >= 15000)) void load();
    },
    setHours(next: number) {
      if (next === hours) return;
      hours = next;
      if (open) setLineState({ status: 'loading' });
      if (visible) void load();
      else pending = true;
    },
    /** 30 or 90 days: one request for every card, then one by one for what it lacked. */
    async setTrendDays(next: number): Promise<void> {
      trendDays = next;
      setDays(next);
      daysReq.cancel();
      flush();
      if (open && hasHistory(open.agency)) void loadTrend(open.agency, open.line);
      const missing = current.filter((o) => o.tier !== 'timetable' && o.hasHistory !== false && !fresh(trendKey(o.id)));
      if (!missing.length) return;
      try {
        const data = await daysReq.json<OperatorsResponse>(`/api/analytics/operators?hours=${hours}&trendDays=${next}`);
        if (trendDays !== next) return;
        for (const op of data.operators ?? []) if (op.trend && op.id) store(trendKey(op.id), op.trend);
        bump();
        for (const op of missing) void loadTrend(op.id);
      } catch (err) {
        if (isAbortError(err) || trendDays !== next) return;
        for (const op of missing) if (!trends.has(trendKey(op.id))) trendFailed.add(trendKey(op.id));
        bump();
      }
    },
    /** Opens a line's detail, or closes it when it is the open one. */
    toggleLine(next: OpenLine | null) {
      lineReq.cancel();
      const same = open && next && open.agency === next.agency && open.line === next.line;
      open = same ? null : next;
      setOpenLine(open);
      setLineState({ status: 'loading' });
      flush();
      void loadLine();
    },
    dispose() {
      poll(false);
      clearTimeout(retry);
      loadReq.dispose();
      daysReq.dispose();
      lineReq.dispose();
      historyReqs.forEach((r) => r.dispose());
    },
  };
}

export type OperatorsController = ReturnType<typeof createOperators>;
