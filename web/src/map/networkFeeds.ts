/**
 * What the network map asks the server: the routes once, the town's buses every 30 s, and the
 * trains and regional buses of the visible area, also after the map was moved.
 */
import { ApiError, isAbortError, LatestRequest } from '../shared/api/client';
import type { Vehicle } from '../shared/api/line';
import type { RegionalFeed, TrainFeed } from './networkFleet';

const REFRESH_MS = 30000;
const MOVE_DEBOUNCE_MS = 400;
/** After this without an answer the last positions say nothing any more. */
export const POSITIONS_TTL_MS = 2 * 60_000;
const RAIL_URL = '/api/network/rail-routes?enc=1';
const BUS_URL = '/api/network/bus-routes?enc=1';
const VEHICLES_URL = '/api/network/vehicles';

export interface NetworkLinePayload {
  id?: string;
  code?: string;
  agencyId?: string;
  lineRef?: string;
  mode?: string;
  name?: string;
  color?: string;
  fromStops?: boolean;
  enc?: string;
  path?: unknown;
  coords?: unknown;
  polyline?: unknown;
  secondaryEnc?: string;
  secondaryCoords?: unknown;
  secondaryPolyline?: unknown;
  activeBuses?: Vehicle[];
}

interface LinesAnswer {
  lines?: NetworkLinePayload[];
}

export interface FeedSink {
  /** "south,west,north,east" of the visible area with a margin. */
  bbox: () => string;
  railRoutes: (lines: NetworkLinePayload[]) => void;
  busRoutes: (lines: NetworkLinePayload[]) => void;
  vehicles: (lines: NetworkLinePayload[]) => void;
  /** The town's buses were asked and there was no answer. */
  vehiclesFailed: () => void;
  /** After the first geometry: frame it before the area feeds are asked. */
  framed: () => void;
  trains: (feed: TrainFeed | null) => void;
  regional: (feed: RegionalFeed | null) => void;
}

const list = (answer: unknown): NetworkLinePayload[] => {
  const lines = (answer as LinesAnswer | null | undefined)?.lines;
  return Array.isArray(lines) ? lines : [];
};

/** Null: the server refused, or what there is has got old: nothing is shown. Undefined: no answer, keep what there is. */
function failed(err: unknown, answeredAt = Infinity): null | undefined {
  return err instanceof ApiError || Date.now() - answeredAt > POSITIONS_TTL_MS ? null : undefined;
}

export class NetworkFeeds {
  private rail = new LatestRequest();
  private initial = new LatestRequest();
  private buses = new LatestRequest();
  private trainsSlot = new LatestRequest();
  private regionalSlot = new LatestRequest();
  private pending = new Map<LatestRequest, { url: string; answer: Promise<unknown> }>();
  private answeredAt = new Map<LatestRequest, number>();
  private timer: ReturnType<typeof setInterval> | undefined;
  private moveTimer: ReturnType<typeof setTimeout> | undefined;
  private sequence = 0;
  private areaSequence = 0;
  private refreshing = false;
  private haveGeometry = false;
  private haveRail = false;
  private railLoading = false;
  running = false;

  constructor(private sink: FeedSink) {}

  start(): void {
    if (this.running) return;
    this.running = true;
    this.loadRail();
    void this.refresh();
    this.timer = setInterval(() => { this.loadRail(); void this.refresh(); }, REFRESH_MS);
  }

  stop(): void {
    this.running = false;
    this.sequence++;
    this.areaSequence++;
    this.refreshing = false;
    this.railLoading = false;
    clearInterval(this.timer);
    clearTimeout(this.moveTimer);
    this.pending.clear();
    for (const slot of [this.rail, this.initial, this.buses, this.trainsSlot, this.regionalSlot]) slot.cancel();
  }

  private loadRail(): void {
    if (this.haveRail || this.railLoading) return;
    this.railLoading = true;
    this.rail.json<LinesAnswer>(RAIL_URL, { headers: { Accept: 'application/json' } }).then((answer) => {
      this.railLoading = false;
      if (!Array.isArray(answer?.lines)) return;
      this.haveRail = true;
      this.sink.railRoutes(answer.lines);
    }, (err: unknown) => {
      if (!isAbortError(err)) this.railLoading = false;
    });
  }

  /** The map was moved: ask for the new area once it rests. */
  moved(): void {
    if (!this.running) return;
    clearTimeout(this.moveTimer);
    this.moveTimer = setTimeout(() => { void this.refreshArea(); }, MOVE_DEBOUNCE_MS);
  }

  /** Forgets a queued area request: the move it was for was the map's own. */
  settle(): void {
    clearTimeout(this.moveTimer);
  }

  private fetchOnce(slot: LatestRequest, url: string): Promise<unknown> {
    const running = this.pending.get(slot);
    if (running?.url === url) return running.answer;
    const answer = slot.json<unknown>(url).then((value) => {
      this.answeredAt.set(slot, Date.now());
      return value;
    }, (err: unknown) => failed(err, this.answeredAt.get(slot)));
    const entry = { url, answer };
    this.pending.set(slot, entry);
    void answer.finally(() => { if (this.pending.get(slot) === entry) this.pending.delete(slot); });
    return answer;
  }

  private areaRequests() {
    const bbox = this.sink.bbox();
    return {
      sequence: ++this.areaSequence,
      trains: this.fetchOnce(this.trainsSlot, `/api/trains?bbox=${bbox}`),
      regional: this.fetchOnce(this.regionalSlot, `/api/moventis?includeDelays=false&bbox=${bbox}`),
    };
  }

  private async refreshArea(): Promise<void> {
    const wanted = this.areaRequests();
    const [trains, regional] = await Promise.all([wanted.trains, wanted.regional]);
    if (wanted.sequence !== this.areaSequence) return;
    if (trains !== undefined) this.sink.trains(trains as TrainFeed | null);
    if (regional !== undefined) this.sink.regional(regional as RegionalFeed | null);
  }

  private async refresh(): Promise<void> {
    if (this.refreshing) return;
    this.refreshing = true;
    const sequence = ++this.sequence;
    const current = () => sequence === this.sequence;
    try {
      let area;
      if (!this.haveGeometry) {
        const settled = await this.initial.allSettled<unknown>([BUS_URL, VEHICLES_URL]);
        if (!current()) return;
        const [routes, vehicles] = settled.map((r) => (r.status === 'fulfilled' ? list(r.value) : []));
        if (routes!.length) {
          this.haveGeometry = true;
          this.sink.busRoutes(routes!);
        }
        if (settled[1]!.status === 'fulfilled') this.sink.vehicles(vehicles!);
        else this.sink.vehiclesFailed();
        if (routes!.length) this.sink.framed();
        area = this.areaRequests();
      } else {
        area = this.areaRequests();
        const vehicles = await this.buses.json<unknown>(VEHICLES_URL).catch(() => null);
        if (!current()) return;
        if (vehicles) this.sink.vehicles(list(vehicles));
        else this.sink.vehiclesFailed();
      }
      const trains = await area.trains;
      if (!current()) return;
      // A pan may have asked for a newer area meanwhile.
      if (trains !== undefined && area.sequence === this.areaSequence) this.sink.trains(trains as TrainFeed | null);
      const regional = await area.regional;
      if (!current()) return;
      if (regional !== undefined && area.sequence === this.areaSequence) this.sink.regional(regional as RegionalFeed | null);
    } catch (err) {
      if (!isAbortError(err)) console.warn('The network map could not be refreshed');
    } finally {
      if (current()) this.refreshing = false;
    }
  }
}
