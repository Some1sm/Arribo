/**
 * The open line: its route, stops, vehicles and the arrivals of the target stop.
 *
 * Everything refreshes together every 30 s while the live stream works and every 20 s when it
 * does not. In between the stream moves the vehicles through `onVehicles`, outside the signals.
 */
import { createSignal } from 'solid-js';
import { TARGETS_KEY } from '../../../shared/address';
import { isAbortError, LatestRequest } from '../../../shared/api/client';
import { linePath, stopId, type Answer, type LineData, type LineStop, type TargetEta, type Vehicle } from '../../../shared/api/line';
import { isRailLineId } from '../../../shared/colors';
import { connectivity } from '../../../shared/pwa';
import { catalogLine } from './catalog';
import { checkUpstream, isStreaming, isTabVisible, onFleet, onWake } from './fleet';
import { countVehicles, mergeFleet, stopsInView, type VehicleCounts } from './fleetMerge';
import { routeNow, setDirection, settleDirection } from './route';
import { chimeIfEnabled } from './sound';

const POLL_S = 20;
/** Two requests per refresh and tab against a limit of 120 per minute and address. */
const STREAMING_POLL_S = 30;
const ETA_TTL_MS = 60_000;
/** The server refreshes them every 20 s: three of its rounds and some time on the way. */
const VEHICLES_OLD_MS = 90_000;
const LINE_CACHE = 8;
const ETA_CACHE = 32;

export interface LineView {
  line: string;
  direction: string;
  data: LineData;
  /** Every stop of the view in travel order (both directions one after the other). */
  stops: readonly LineStop[];
  /** The map should show the whole route: the visitor just opened it. */
  fit: boolean;
}

export type Arrivals =
  /** `stop` is null until the line's stops are known. */
  | { status: 'loading'; stop: LineStop | null }
  | { status: 'ready'; stop: LineStop; eta: TargetEta }
  /** Asked, and there was no answer. `stop` is null when the line's stops are missing too. */
  | { status: 'failed'; stop: LineStop | null }
  /** Not a line of the town: its arrivals come from the station's own endpoint. */
  | { status: 'station'; stop: LineStop };

const sameCounts = (a: VehicleCounts, b: VehicleCounts) =>
  a.live === b.live && a.estimated === b.estimated && a.predicted === b.predicted;

const [view, setView] = createSignal<LineView | null>(null);
const [target, setTarget] = createSignal<string | null>(null);
const [arrivalsValue, setArrivals] = createSignal<Arrivals>({ status: 'loading', stop: null });
const [seconds, setSeconds] = createSignal(POLL_S);
const [busy, setBusy] = createSignal(false);
const [failed, setFailed] = createSignal(false);
const [counts, setCounts] = createSignal<VehicleCounts>({ live: 0, estimated: 0, predicted: false }, { equals: sameCounts });
const [selected, setSelected] = createSignal<string | null>(null);
const [saved, setSaved] = createSignal<string | null>(null);

/** Null while a line is loading for the first time. All reactive. */
export const lineView = view;
export const targetStopId = target;
export const arrivals = arrivalsValue;
export const refreshIn = seconds;
/** A line or direction the visitor asked for is loading. */
export const loadingLine = busy;
/** The last request for the line got no answer; the next refresh asks again. */
export const lineFailed = failed;
export const vehicleCounts = counts;
export const selectedVehicle = selected;
/** The target the visitor chose themselves for this line, not the default first stop. */
export const savedTargetStopId = saved;

const lineRequest = new LatestRequest();
const etaRequest = new LatestRequest();
const directionRequest = new LatestRequest();
const lineCache = new Map<string, LineData>();
const etaCache = new Map<string, { at: number; eta: TargetEta }>();
const vehicleListeners = new Set<(vehicles: readonly Vehicle[]) => void>();

let shown: LineView | null = null;
let vehicles: readonly Vehicle[] = [];
let vehiclesAt = 0;
let targets: Record<string, string> = {};
let sequence = 0;
let running: string | null = null;
let left = POLL_S;
/** The visit in which the visitor picked a stop. */
let pickedIn = -1;
/** Each vehicle that rang at a stop, and when. */
const chimed = new Map<string, number>();
const CHIME_AGAIN_MS = 15 * 60_000;

let answered = () => {};
/** Resolves after the first try at a line, answered or not. */
export const firstTry = new Promise<void>((done) => { answered = done; });

/** The newest values, for event handlers and the map. */
export const lineViewNow = () => shown;
export const vehiclesNow = () => vehicles;
export const selectVehicle = (id: string | null): void => { setSelected(id); };

/** Positions of the open line, several times a minute. Returns the unsubscribe. */
export function onVehicles(listener: (vehicles: readonly Vehicle[]) => void): () => void {
  vehicleListeners.add(listener);
  return () => { vehicleListeners.delete(listener); };
}

function remember<T>(cache: Map<string, T>, key: string, value: T, limit: number): void {
  cache.delete(key);
  if (cache.size >= limit) cache.delete(cache.keys().next().value!);
  cache.set(key, value);
}

const viewKey = () => `${routeNow().line}_${routeNow().direction}`;
const savedTarget = (): string | null => targets[viewKey()] ?? null;
/** The line's own choice wins over the direction's, as the stop lists show it. */
export const savedTargetStopIdNow = (): string | null => targets[routeNow().line ?? ''] || targets[viewKey()] || null;

function publishVehicles(next: readonly Vehicle[]): void {
  vehicles = next;
  vehiclesAt = Date.now();
  setCounts(countVehicles(next, shown?.data.agencyId));
  for (const listener of vehicleListeners) listener(next);
}

/** Positions of a while ago, after a pause or without signal, are not where the buses are. */
function dropOldVehicles(): void {
  if (vehicles.length && Date.now() - vehiclesAt > VEHICLES_OLD_MS) publishVehicles([]);
}

/** The saved stop if this route has it, else the first one. */
function publishView(line: string, direction: string, data: LineData, fit: boolean): string | null {
  const stops = stopsInView(data, direction);
  const saved = savedTarget();
  const id = saved && stops.some((s) => stopId(s) === saved) ? saved : stopId(stops.find((s) => !s.isCancelled) ?? stops[0]) || null;
  shown = { line, direction, data, stops, fit };
  setView(shown);
  setTarget(id);
  setSaved(savedTargetStopIdNow());
  return id;
}

/** What is known of this stop now: a recent answer, or "loading". */
function publishKnownArrivals(id: string | null): void {
  const cached = id ? etaCache.get(`${viewKey()}_${id}`) : undefined;
  if (cached && Date.now() - cached.at < ETA_TTL_MS) {
    setArrivals({ status: 'ready', stop: cached.eta.targetStop, eta: cached.eta });
    return;
  }
  setArrivals({ status: 'loading', stop: shown?.stops.find((s) => stopId(s) === id) ?? shown?.stops[0] ?? null });
}

/** No answer for the line: arrivals that are not known, or too old by now, are not shown. */
function lineUnanswered(): void {
  setFailed(true);
  dropOldVehicles();
  const id = shown ? savedTarget() ?? stopId(shown.stops[0]) : null;
  const known = id ? etaCache.get(`${viewKey()}_${id}`) : undefined;
  if (known && Date.now() - known.at < ETA_TTL_MS) return;
  setArrivals({ status: 'failed', stop: shown?.stops.find((s) => stopId(s) === id) ?? null });
}

function restartCountdown(): void {
  left = isStreaming() ? STREAMING_POLL_S : POLL_S;
  setSeconds(left);
}

/** Shows the line of the address: from memory at once if it was open before, then fresh. */
export function showLine(): void {
  const { line, direction } = routeNow();
  if (!line) return;
  const cached = lineCache.get(viewKey());
  const before = shown;
  setSelected(null);
  setFailed(false);
  if (cached) {
    publishKnownArrivals(publishView(line, direction, cached, true));
  } else {
    // Of another direction of the same line, the old route stays until the new one arrives.
    if (shown?.line !== line) {
      shown = null;
      setView(null);
      setTarget(null);
    }
    publishKnownArrivals(null);
  }
  if (shown !== before) publishVehicles([]);
  setBusy(true);
  void refresh(true).finally(() => { if (viewKey() === `${line}_${direction}`) setBusy(false); });
}

/** Back on the landing page: nothing more is fetched or drawn. */
export function leaveLine(): void {
  sequence++;
  running = null;
  lineRequest.cancel();
  etaRequest.cancel();
  directionRequest.cancel();
  shown = null;
  setView(null);
  setTarget(null);
  setSaved(null);
  setSelected(null);
  setBusy(false);
  publishVehicles([]);
}

/** The stop the big countdown is for, by id or name. Remembered per line and direction. */
export function chooseTarget(wanted: string): void {
  const { line } = routeNow();
  if (!line) return;
  const query = wanted.toLowerCase().trim();
  const found = shown?.stops.find((s) => {
    const name = s.name.toLowerCase();
    return stopId(s).toLowerCase() === query || name === query || name.includes(query);
  });
  const id = found ? stopId(found) : wanted;
  targets = { ...targets, [viewKey()]: id, [line]: id };
  try { localStorage.setItem(TARGETS_KEY, JSON.stringify(targets)); } catch { /* this visit only */ }
  setTarget(id);
  setSaved(id);
  pickedIn = routeNow().visit;
  publishKnownArrivals(id);
  void refresh(false);
}

/** Asks for route, vehicles and arrivals again. `background`: skip it if the same is on its way. */
export async function refresh(fit = false, background = false): Promise<void> {
  const { line, direction, autoDirection, visit } = routeNow();
  if (!line) return;
  const saved = savedTarget();
  const key = `${line}|${direction}|${saved ?? ''}`;
  if (background && running === key) return;
  const seq = ++sequence;
  running = key;
  restartCountdown();
  const current = () => seq === sequence;

  const station = isRailLineId(line);
  const query = `?direction=${direction}`;
  const etaTask = station
    ? Promise.resolve(null)
    // Done with the first answer: the live times of a slow server come later.
    : new Promise<TargetEta | null>((done) => {
      etaRequest.board<Answer<TargetEta>>(linePath(line, `/target-eta${query}${saved ? `&stopId=${encodeURIComponent(saved)}` : ''}`), ({ success, data: eta }) => {
        if (!success || !eta || !current()) {
          done(null);
          return;
        }
        remember(etaCache, `${line}_${direction}_${saved ?? stopId(eta.targetStop)}`, { at: Date.now(), eta }, ETA_CACHE);
        setArrivals({ status: 'ready', stop: eta.targetStop, eta });
        done(eta);
      }).catch((err: unknown) => {
        if (!isAbortError(err)) console.error('Target ETA error:', err);
        done(null);
      });
    });
  if (station) etaRequest.cancel();

  try {
    const res = await lineRequest.json<Answer<LineData>>(linePath(line, query));
    if (!current()) return;
    if (!res.success || !res.data) {
      lineUnanswered();
      return;
    }
    const data = res.data;
    setFailed(false);
    remember(lineCache, `${line}_${direction}`, data, LINE_CACHE);
    const targetId = publishView(line, direction, data, fit);
    publishVehicles(data.activeBuses ?? []);
    if (autoDirection) {
      // Once, as the line opens. Later it would take the page from under whoever reads it.
      settleDirection();
      const picked = pickedIn === visit ? savedTarget() : null;
      if (picked ? !shown?.stops.some((s) => stopId(s) === picked) : !data.activeBuses?.some((v) => !v.stale)) {
        void findDirection(line, direction, data, visit, picked);
      }
    }

    const targetStop = () => shown?.stops.find((s) => stopId(s) === targetId) ?? shown?.stops[0];
    if (station) {
      // Together with the view, with no await between: the station board asks once per refresh.
      const stop = targetStop();
      if (stop) setArrivals({ status: 'station', stop });
      return;
    }

    const eta = await etaTask;
    if (!current()) return;
    if (eta) {
      chimeWhenNear(targetId);
      return;
    }
    const stop = targetStop();
    if (stop) setArrivals({ status: 'failed', stop });
  } catch (err) {
    if (isAbortError(err)) return;
    console.error('Line refresh error:', err);
    if (current()) lineUnanswered();
  } finally {
    answered();
    if (current()) {
      running = null;
      restartCountdown();
    }
  }
}

/** Once per approach: a vehicle is at most three minutes from the target stop. */
function chimeWhenNear(targetId: string | null): void {
  const now = Date.now();
  for (const [key, at] of chimed) if (now - at > CHIME_AGAIN_MS) chimed.delete(key);
  const near = vehicles
    .filter((v) => String(v.toStopId || v.nextStopId) === String(targetId) && v.secondsToNextStop && v.secondsToNextStop <= 180)
    .map((v) => `${targetId}|${v.vehicleId || v.tripId || ''}`);
  const fresh = near.some((key) => !chimed.has(key));
  for (const key of near) chimed.set(key, now);
  if (fresh) chimeIfEnabled();
}

/**
 * Nobody chose the direction and it has no vehicles: if exactly one other has, show that one.
 * With a stop the visitor picked, it is the one that has the stop.
 */
async function findDirection(line: string, direction: string, data: LineData, visit: number, picked: string | null): Promise<void> {
  const known = catalogLine(line)?.directions ?? data.directions ?? [];
  const others = [...new Set(known.map((d) => String(d.dirId)))].filter((d) => d !== 'both' && d !== direction);
  if (!others.length) return;
  try {
    const answers = await directionRequest.allSettled<Answer<LineData>>(others.map((d) => linePath(line, `?direction=${d}`)));
    const now = routeNow();
    if (now.visit !== visit || now.direction !== direction || (!picked && pickedIn === visit)) return;
    const active = others.filter((d, i) => {
      const answer = answers[i];
      const found = answer?.status === 'fulfilled' && answer.value.success ? answer.value.data : null;
      if (found) remember(lineCache, `${line}_${d}`, found, LINE_CACHE);
      return picked
        ? found && stopsInView(found, d).some((s) => stopId(s) === picked)
        : found?.activeBuses?.some((v) => !v.stale);
    });
    if (active.length !== 1) return;
    if (picked) targets = { ...targets, [`${line}_${active[0]}`]: picked };
    setDirection(active[0]!);
  } catch { /* superseded: the visitor moved on */ }
}

/** Starts the refresh clock and listens to the stream. Returns the cleanup. */
export function startLine(): () => void {
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(TARGETS_KEY) || '{}');
    targets = stored && typeof stored === 'object' ? (stored as Record<string, string>) : {};
  } catch {
    targets = {};
  }
  const timer = setInterval(() => {
    if (!isTabVisible() || !routeNow().line) return;
    left--;
    if (left > 0) {
      setSeconds(left);
      return;
    }
    restartCountdown();
    void refresh(false, true);
    void checkUpstream();
  }, 1000);
  const offFleet = onFleet((snapshot) => {
    // Only the town's buses are streamed: other lines keep the vehicles of their refresh.
    if (!shown || isRailLineId(shown.line)) return;
    publishVehicles(mergeFleet(snapshot.vehicles, vehicles, shown.line, shown.direction));
  });
  const offWake = onWake(() => {
    dropOldVehicles();
    // Rail lines ask their station themselves; the rest show no minutes counted before the pause.
    if (shown && arrivalsValue().status === 'ready') publishKnownArrivals(target());
    void refresh(false);
  });
  // The first event only says how things are; a refresh is due after a real loss.
  let lost = false;
  const offConnection = connectivity.subscribe(({ offline, recovered }) => {
    if (offline) lost = true;
    else if (recovered && lost) {
      lost = false;
      if (routeNow().line) void refresh(false);
    }
  });
  return () => {
    clearInterval(timer);
    offFleet();
    offWake();
    offConnection();
    leaveLine();
  };
}
