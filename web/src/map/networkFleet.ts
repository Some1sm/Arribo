/**
 * Every vehicle of the network map: the records the two vehicle canvases paint. Trains and
 * regional buses jump to each new position; the town's buses glide to it along their route.
 */
import type { LatLon, Vehicle } from '../shared/api/line';
import { contrastInk, isHexColor } from '../shared/colors';
import { newestGpsFix } from '../shared/vehicles';
import { snapToPath, unitX, unitY } from './networkGeo';
import { canonicalLineCode, otherLineVisible, otherLinesOpen, townLineVisible, type LineFilter, type UserFilter } from './networkFilter';
import type { VehiclePopupContext } from './popup';
import type { RegionalBus, Train, TrainOperator } from './popupNetwork';
import { restyle, type Dot, type DotStyle } from './vehicleCanvas';

/** Far above the ~350 trains, metros and trams the feeds report. */
export const MAX_TRAINS = 1500;
export const MAX_REGIONAL = 2000;
/** A bus missing from the answers keeps its dot this long. */
const LOST_MS = 90000;
/** And one carried over a stream snapshot this long after its last report. */
const CARRIED_MS = 150000;
/** A special service has no catalogue colour. */
const SPECIAL_COLOR = '#64748b';

export interface Tokens {
  neutral: string;
  ring: string;
  live: string;
  estimated: string;
}

export interface TownLine {
  color: string;
  name: string;
  primary: LatLon[];
  secondary: LatLon[];
}

interface Placed extends Dot {
  id: string;
  lat: number;
  lon: number;
  visible: boolean;
}

export interface TrainDot extends Placed {
  source: 'train';
  data: Train;
  operator: TrainOperator | undefined;
  lineRef: string | undefined;
  color: string;
}

export interface RegionalDot extends Placed {
  source: 'regional';
  data: RegionalBus;
  live: boolean;
  color: string;
}

export interface TownDot extends Placed {
  source: 'town';
  line: string;
  data: Vehicle;
  context: VehiclePopupContext;
  estimate: boolean;
  lastUpdated: number;
  targetLat: number;
  targetLon: number;
  segment: number;
  path: LatLon[] | null;
}

export type FleetDot = TrainDot | RegionalDot | TownDot;

export interface TrainFeed {
  enabled?: boolean;
  trains?: Train[];
  operators?: TrainOperator[];
  bbox?: unknown;
}

export interface RegionalFeed {
  enabled?: boolean;
  vehicles?: RegionalBus[];
  attribution?: string;
}

export interface LineMeta {
  code: string;
  name: string;
  agency: string;
  color: string;
  lineRef: string;
  openable: boolean;
  ended?: boolean;
}

type TownVehicle = Vehicle & { isSpecialService?: boolean; isTerminalLayover?: boolean; offRoute?: boolean; observedAt?: number | string | null };

const isGhost = (bus: TownVehicle) => Boolean(bus.isGhostVehicle || bus.isTheoretical || String(bus.vehicleId ?? '').startsWith('EST_'));
const busKey = (bus: TownVehicle) => `${canonicalLineCode(bus.lineCode || bus.lineId)}|${String(bus.vehicleId || bus.tripId || '').trim()}`;

function carriedStillValid(bus: TownVehicle): boolean {
  const raw = bus.lastUpdate ?? bus.lastSeen ?? bus.observedAt ?? bus.recordedAt ?? bus.timestamp;
  if (raw === undefined || raw === null || raw === '') return true;
  const at = typeof raw === 'number' ? raw : Date.parse(raw);
  return !Number.isFinite(at) || Date.now() - at <= CARRIED_MS;
}

/** Null for the values that are no position; zero is one. */
function position(lat: unknown, lon: unknown): { lat: number; lon: number } | null {
  if (lat === null || lat === undefined || lon === null || lon === undefined) return null;
  const a = Number(lat);
  const b = Number(lon);
  return Number.isFinite(a) && Number.isFinite(b) ? { lat: a, lon: b } : null;
}

const sameStyle = (a: DotStyle, b: DotStyle) =>
  a.fill === b.fill && a.fillOpacity === b.fillOpacity && a.ring === b.ring && a.dashed === b.dashed
  && a.label === b.label && a.ink === b.ink && a.dot === b.dot && a.dotRing === b.dotRing;

function place(dot: Placed, lat: number, lon: number): void {
  dot.lat = lat;
  dot.lon = lon;
  dot.x = unitX(lon);
  dot.y = unitY(lat);
}

export class Fleet {
  filter: LineFilter = { kind: 'all' };
  user: UserFilter = { hiddenModes: new Set(), hiddenOps: new Set(), onlyLines: new Set() };
  /** "operator:code" -> line, from the catalogue. */
  readonly meta = new Map<string, LineMeta>();
  readonly townLines = new Map<string, TownLine>();
  readonly trains = new Map<string, TrainDot>();
  readonly regional = new Map<string, RegionalDot>();
  readonly town = new Map<string, TownDot>();
  readonly townBuses = new Map<string, TownVehicle[]>();
  private trainFeed: TrainFeed | null = null;
  private regionalFeed: RegionalFeed | null = null;
  private moving = new Set<TownDot>();

  constructor(public tokens: Tokens) {}

  setTokens(tokens: Tokens): void {
    this.tokens = tokens;
    for (const dot of this.all()) restyle(dot, this.style(dot));
  }

  *all(): IterableIterator<FleetDot> {
    yield* this.trains.values();
    yield* this.regional.values();
    yield* this.town.values();
  }

  private lineColor(agencyId: unknown, code: unknown): string {
    const color = this.meta.get(`${agencyId}:${code}`)?.color;
    return color && isHexColor(color) ? color.trim() : this.tokens.neutral;
  }

  private style(dot: FleetDot): DotStyle {
    const { neutral, ring, live, estimated } = this.tokens;
    const base = { square: false, fillOpacity: 0.96, ring, dashed: false, dotRing: ring };
    if (dot.source === 'train') {
      dot.color = this.lineColor(dot.data.agencyId, dot.data.lineCode);
      const label = dot.data.lineCode || '';
      if (dot.data.stale) return { ...base, square: true, fill: ring, fillOpacity: 0.55, ring: neutral, dashed: true, label, ink: neutral, dot: neutral };
      return { ...base, square: true, fill: dot.color, label, ink: contrastInk(dot.color), dot: dot.data.isEstimated ? estimated : live };
    }
    if (dot.source === 'regional') {
      dot.color = isHexColor(dot.data.color) ? dot.data.color : neutral;
      return { ...base, fill: dot.color, label: dot.data.lineCode || '', ink: contrastInk(dot.color), dot: dot.live ? live : estimated };
    }
    const fill = this.townLines.get(dot.line)?.color || neutral;
    return { ...base, fill, fillOpacity: dot.context.isGhost ? 0.82 : 0.96, label: dot.line, ink: contrastInk(fill), dot: dot.estimate ? estimated : live };
  }

  private paint(dot: FleetDot): void {
    const style = this.style(dot);
    if (!dot.style || !sameStyle(dot.style, style)) restyle(dot, style);
  }

  /** The trains' feed, or null to take them away. */
  applyTrains(feed: TrainFeed | null): void {
    this.trainFeed = feed && feed.enabled && Array.isArray(feed.trains) ? feed : null;
    const operators = new Map((this.trainFeed?.operators ?? []).map((o) => [o.id, o]));
    const seen = new Set<string>();
    for (const train of this.trainFeed?.trains!.slice(0, MAX_TRAINS) ?? []) {
      const at = position(train?.lat === undefined ? train?.latitude : train.lat, train?.lon === undefined ? train?.longitude : train.lon);
      if (!at || !train.id) continue;
      seen.add(train.id);
      let dot = this.trains.get(train.id);
      if (!dot) {
        dot = { source: 'train', id: train.id, data: train, operator: undefined, lineRef: undefined, color: '', lat: 0, lon: 0, x: 0, y: 0, key: '', style: null as unknown as DotStyle, visible: false };
        this.trains.set(train.id, dot);
      }
      dot.data = train;
      dot.operator = operators.get(train.agencyId);
      const meta = this.meta.get(`${train.agencyId}:${train.lineCode}`);
      dot.lineRef = meta?.openable ? meta.lineRef : undefined;
      place(dot, at.lat, at.lon);
      this.paint(dot);
      dot.visible = this.trainVisible(dot);
    }
    for (const id of this.trains.keys()) if (!seen.has(id)) this.trains.delete(id);
  }

  private trainVisible(dot: TrainDot): boolean {
    const t = dot.data;
    return otherLinesOpen(this.filter) && otherLineVisible(this.filter, this.user, t.agencyId ?? '', t.lineCode ?? '', t.mode);
  }

  private regionalVisible(dot: RegionalDot): boolean {
    const b = dot.data;
    return otherLineVisible(this.filter, this.user, b.agencyId ?? '', b.lineCode ?? '', b.mode || 'bus', b.lineRef || b.lineId);
  }

  applyRegional(feed: RegionalFeed | null): void {
    this.regionalFeed = feed && feed.enabled && Array.isArray(feed.vehicles) ? feed : null;
    const seen = new Set<string>();
    for (const bus of this.regionalFeed?.vehicles!.slice(0, MAX_REGIONAL) ?? []) {
      const at = position(bus?.lat, bus?.lon);
      if (!at || !bus.id) continue;
      seen.add(bus.id);
      let dot = this.regional.get(bus.id);
      if (!dot) {
        dot = { source: 'regional', id: bus.id, data: bus, live: false, color: '', lat: 0, lon: 0, x: 0, y: 0, key: '', style: null as unknown as DotStyle, visible: false };
        this.regional.set(bus.id, dot);
      }
      dot.data = bus;
      dot.live = Boolean(bus.isRealTime && !bus.isEstimated);
      place(dot, at.lat, at.lon);
      this.paint(dot);
      dot.visible = this.regionalVisible(dot);
    }
    for (const id of this.regional.keys()) if (!seen.has(id)) this.regional.delete(id);
  }

  get regionalAttribution(): RegionalFeed | null {
    return this.regionalFeed;
  }

  /** The buses of one line as /api/network/vehicles has them. */
  applyLineBuses(lineCode: unknown, buses: readonly Vehicle[] | null | undefined, inView: (x: number, y: number) => boolean): void {
    const code = canonicalLineCode(lineCode);
    if (!code) return;
    this.townBuses.set(code, Array.isArray(buses) ? (buses.slice() as TownVehicle[]) : []);
    this.redrawLine(code, inView);
  }

  /** The stream carries measured buses only: estimates and timetable ones stay. */
  applySnapshot(vehicles: readonly Vehicle[], inView: (x: number, y: number) => boolean): void {
    const byLine = new Map<string, TownVehicle[]>();
    for (const v of vehicles as readonly TownVehicle[]) {
      const code = canonicalLineCode(v?.lineCode || v?.lineId);
      if (!code) continue;
      const list = byLine.get(code);
      if (list) list.push(v);
      else byLine.set(code, [v]);
    }
    for (const [code, list] of byLine) {
      if (!this.townLines.has(code) && list.some((v) => v.isSpecialService)) {
        this.townLines.set(code, { color: SPECIAL_COLOR, name: '', primary: [], secondary: [] });
      }
      const incoming = new Set(list.map(busKey));
      const carried = (this.townBuses.get(code) ?? []).filter((b) => (isGhost(b) || b.isEstimated) && !incoming.has(busKey(b)) && carriedStillValid(b));
      this.townBuses.set(code, [...list, ...carried]);
      this.redrawLine(code, inView);
    }
  }

  redrawLine(code: string, inView: (x: number, y: number) => boolean): void {
    const geometry = this.townLines.get(code);
    if (!geometry) return;
    const now = Date.now();
    const seen = new Set<string>();
    const visible = townLineVisible(code, this.filter, this.user);
    for (const report of this.townBuses.get(code) ?? []) {
      const key = busKey(report);
      const previous = this.town.get(key);
      if (!key.endsWith('|')) seen.add(key);
      const bus = newestGpsFix(report, previous?.data as TownVehicle | undefined);
      const at = position(bus.lat === undefined ? bus.latitude : bus.lat, bus.lon === undefined ? bus.longitude : bus.lon);
      if (!at) continue;
      const isReturn = String(bus.direction) === '1';
      const wanted = isReturn && geometry.secondary.length > 1 ? geometry.secondary : geometry.primary;
      const path = !bus.offRoute && wanted.length > 1 ? wanted : null;
      const snapped = path
        ? snapToPath(at.lat, at.lon, path, previous && previous.path === path ? previous.segment : -1)
        : { lat: at.lat, lon: at.lon, index: -1, bearing: Number(bus.bearing) || 0, distanceMeters: 0 };
      const ghost = isGhost(bus);
      const context: VehiclePopupContext = {
        isGhost: ghost,
        isEst: Boolean(bus.isEstimated),
        isSecDir: isReturn && geometry.secondary.length > 1,
        busColor: geometry.color,
        snapped,
        bearingAngle: Math.round(Number.isFinite(Number(bus.bearing ?? NaN)) ? Number(bus.bearing) : snapped.bearing),
        lineCode: code,
        showLineLink: !bus.isSpecialService,
      };
      let dot = previous;
      if (!dot) {
        dot = { source: 'town', id: key, line: code, data: bus, context, estimate: false, lastUpdated: now, targetLat: 0, targetLon: 0, segment: -1, path: null, lat: 0, lon: 0, x: 0, y: 0, key: '', style: null as unknown as DotStyle, visible };
        place(dot, snapped.lat, snapped.lon);
        this.town.set(key, dot);
      }
      dot.data = bus;
      dot.context = context;
      dot.estimate = ghost || Boolean(bus.isEstimated);
      dot.lastUpdated = now;
      dot.targetLat = snapped.lat;
      dot.targetLon = snapped.lon;
      dot.segment = snapped.index;
      dot.path = path;
      dot.visible = visible;
      this.paint(dot);
      if (dot.lat === dot.targetLat && dot.lon === dot.targetLon) this.moving.delete(dot);
      // A bus nobody can see, one waiting at its terminus and a long jump go straight there.
      else if (bus.isTerminalLayover || !visible || Math.hypot(dot.targetLat - dot.lat, dot.targetLon - dot.lon) > 0.005
        || (!inView(dot.x, dot.y) && !inView(unitX(dot.targetLon), unitY(dot.targetLat)))) {
        place(dot, dot.targetLat, dot.targetLon);
        this.moving.delete(dot);
      } else this.moving.add(dot);
    }
    this.dropReplaced(code, seen, now);
  }

  /** What the report of a line leaves out: gone at once when it is known why, else kept a moment as an estimate. */
  private dropReplaced(code: string, seen: ReadonlySet<string>, now: number): void {
    const here = new Set<string>();
    for (const bus of this.townBuses.get(code) ?? []) if (!isGhost(bus) && bus.vehicleId) here.add(String(bus.vehicleId).trim());
    for (const [key, dot] of this.town) {
      if (seen.has(key)) continue;
      const bus = dot.data as TownVehicle;
      const timetable = isGhost(bus);
      const elsewhere = !timetable && here.has(String(bus.vehicleId ?? '').trim());
      if (elsewhere || (dot.line === code && (timetable || now - dot.lastUpdated > LOST_MS))) {
        this.town.delete(key);
        this.moving.delete(dot);
        // The other line's last report still has it: the next drawing would bring it back.
        const last = this.townBuses.get(dot.line);
        if (elsewhere && last) this.townBuses.set(dot.line, last.filter((b) => busKey(b) !== key));
      } else if (dot.line === code && !dot.estimate) {
        dot.estimate = true;
        dot.context = { ...(dot.context as VehiclePopupContext), isEst: true };
        dot.data = { ...bus, isEstimated: true };
        this.paint(dot);
      }
    }
  }

  get isMoving(): boolean {
    return this.moving.size > 0;
  }

  /** One animation frame of `dt` seconds; `jump` for reduced motion. */
  step(dt: number, jump: boolean): void {
    const alpha = 1 - Math.exp(-5 * dt);
    for (const dot of this.moving) {
      const dLat = dot.targetLat - dot.lat;
      const dLon = dot.targetLon - dot.lon;
      const distance = Math.hypot(dLat, dLon);
      let lat = dot.targetLat;
      let lon = dot.targetLon;
      let done = true;
      if (!jump && distance > 0.000002 && distance <= 0.005) {
        lat = dot.lat + dLat * alpha;
        lon = dot.lon + dLon * alpha;
        if (dot.path && dot.path.length > 2 && distance < 0.003) {
          const on = snapToPath(lat, lon, dot.path, dot.segment);
          if (on.distanceMeters < 40) {
            dot.segment = on.index;
            lat = on.lat;
            lon = on.lon;
          }
        }
        const left = Math.hypot(dot.targetLat - lat, dot.targetLon - lon);
        done = left <= 0.000002 || left >= distance - 1e-9;
        if (done) {
          lat = dot.targetLat;
          lon = dot.targetLon;
        }
      }
      place(dot, lat, lon);
      if (done) this.moving.delete(dot);
    }
  }

  /** After a change of either filter. */
  applyFilters(): void {
    for (const dot of this.trains.values()) dot.visible = this.trainVisible(dot);
    for (const dot of this.regional.values()) dot.visible = this.regionalVisible(dot);
    for (const dot of this.town.values()) dot.visible = townLineVisible(dot.line, this.filter, this.user);
  }

  /** What the counter says. Buses are counted from their reports, not from the dots. */
  counts() {
    let live = 0;
    let estimated = 0;
    for (const [code, buses] of this.townBuses) {
      if (!townLineVisible(code, this.filter, this.user)) continue;
      for (const bus of buses) {
        if (isGhost(bus) || bus.isEstimated) estimated++;
        else live++;
      }
    }
    for (const dot of this.regional.values()) {
      if (!dot.visible) continue;
      if (dot.live) live++;
      else estimated++;
    }
    let trains = 0;
    let staleTrains = 0;
    for (const dot of this.trains.values()) {
      if (!dot.visible) continue;
      trains++;
      if (dot.data.stale) staleTrains++;
    }
    const scope = this.filter.kind === 'bus' ? this.filter.code : '';
    return { live, estimated, trains, staleTrains, trainsInView: Array.isArray(this.trainFeed?.bbox), scope };
  }
}
