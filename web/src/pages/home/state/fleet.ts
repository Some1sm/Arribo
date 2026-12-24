/**
 * The live vehicle stream (/api/fleet/events): measured positions of the town's buses, several
 * times a minute. Snapshots go to plain listeners, never into signals: a moving bus must not
 * re-render the page. The stream closes while the tab is hidden and reopens with fresh data.
 */
import { createSignal } from 'solid-js';
import { LatestRequest } from '../../../shared/api/client';
import type { ReadyResponse, Vehicle } from '../../../shared/api/line';

export interface FleetSnapshot {
  vehicles: Vehicle[];
  anomaly?: string | null;
  upstreamCanary?: { ok?: boolean } | null;
}

const listeners = new Set<(snapshot: FleetSnapshot) => void>();
const wakeListeners = new Set<() => void>();
const [outage, setOutage] = createSignal(false);
const ready = new LatestRequest();

let source: EventSource | null = null;
let streaming = false;
let visible = true;
let retry: ReturnType<typeof setTimeout> | undefined;

/** Longer than a restart of the server; not all at the same moment. */
const RETRY_MS = 30_000;

/** The town's bus feed is down during service hours. Reactive. */
export const upstreamOutage = outage;
/** The stream delivers: REST refreshes can be slower. */
export const isStreaming = () => streaming;
export const isTabVisible = () => visible;

/** Returns the unsubscribe. */
export function onFleet(listener: (snapshot: FleetSnapshot) => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

/** Called when the visitor comes back to the tab. Returns the unsubscribe. */
export function onWake(listener: () => void): () => void {
  wakeListeners.add(listener);
  return () => { wakeListeners.delete(listener); };
}

function receive(event: MessageEvent<string>): void {
  let snapshot: FleetSnapshot;
  try {
    snapshot = JSON.parse(event.data) as FleetSnapshot;
  } catch {
    return;
  }
  if (!Array.isArray(snapshot?.vehicles)) return;
  streaming = true;
  if (!visible) return;
  if (snapshot.anomaly !== undefined || snapshot.upstreamCanary !== undefined) {
    setOutage(snapshot.anomaly === 'no_vehicles_during_service' || Boolean(snapshot.upstreamCanary && !snapshot.upstreamCanary.ok));
  }
  for (const listener of listeners) listener(snapshot);
}

function open(): void {
  if (source || typeof EventSource === 'undefined') return;
  try {
    source = new EventSource('/api/fleet/events');
  } catch {
    return;
  }
  source.addEventListener('fleet', receive);
  // Connected, but the server has no fleet yet.
  source.addEventListener('waiting', () => { streaming = true; });
  // The browser reconnects by itself after a cut, but gives up for good on an answer that is
  // no stream, as during a restart. Meanwhile the REST refresh speeds up.
  const mine = source;
  source.onerror = () => {
    streaming = false;
    if (source !== mine || mine.readyState !== 2) return;
    source = null;
    clearTimeout(retry);
    retry = setTimeout(() => { if (visible) open(); }, RETRY_MS * (1 + Math.random()));
  };
}

function close(): void {
  clearTimeout(retry);
  source?.close();
  source = null;
  streaming = false;
}

export async function checkUpstream(): Promise<void> {
  try {
    const res = await ready.json<ReadyResponse>('/api/ready');
    setOutage(res.status === 'degraded' && (res.fleet?.anomaly === 'no_vehicles_during_service' || res.upstream?.canaryOk === false));
  } catch { /* no answer says nothing about the feed */ }
}

/** Opens the stream and follows the tab's visibility. Returns the cleanup. */
export function startFleet(): () => void {
  visible = !document.hidden;
  const onVisibility = () => {
    const was = visible;
    visible = !document.hidden;
    if (!visible) close();
    else if (!was) {
      open();
      for (const listener of wakeListeners) listener();
    }
  };
  document.addEventListener('visibilitychange', onVisibility);
  open();
  return () => {
    document.removeEventListener('visibilitychange', onVisibility);
    ready.dispose();
    close();
  };
}
