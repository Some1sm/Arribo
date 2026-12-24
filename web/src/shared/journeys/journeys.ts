/** Saved and recent journeys of the planner. On this device only; never live predictions. */
import { store } from '../storage';

const SAVED_KEY = 'saved_journeys';
const RECENT_KEY = 'recent_searches';
export const SAVED_LIMIT = 20;
export const RECENT_LIMIT = 10;

export type Preference = 'fastest' | 'least_walking' | 'direct_only';

export interface Endpoint {
  query: string;
  stopId: string | null;
  lat: number | null;
  lon: number | null;
  name: string;
  direction?: string | null;
}

/** What an input holds: its value and its data-* attributes. */
export interface EndpointInput {
  query?: string;
  name?: string;
  stopId?: string | null;
  lat?: number | string | null;
  lon?: number | string | null;
}

export interface WalkingSettings {
  walkingSpeed: number;
  maxWalkingDistance: number;
}

/** What a trip has to do without, as the planner takes it. */
export interface JourneyWishes {
  without?: readonly string[];
  stepFree?: boolean;
}

export interface JourneyOptions extends JourneyWishes {
  walkingSpeed?: number | string;
  maxWalkingDistance?: number | string;
  preference?: string | null | undefined;
  departureDate?: string | null | undefined;
  departureTime?: string | null | undefined;
  /** The date and time are to arrive by. */
  arriveBy?: boolean;
}

export interface Journey extends Partial<WalkingSettings>, JourneyWishes {
  id: string;
  from: Endpoint;
  to: Endpoint;
  preference?: Preference;
  usedAt: number;
  label?: string;
  departureDate?: string | null;
  departureTime?: string | null;
  arriveBy?: boolean;
  savedAt?: number;
}

function normalizeEndpoint(endpoint: EndpointInput | null | undefined): Endpoint | null {
  if (!endpoint || typeof endpoint !== 'object') return null;
  const lat = endpoint.lat == null || endpoint.lat === '' ? NaN : Number(endpoint.lat);
  const lon = endpoint.lon == null || endpoint.lon === '' ? NaN : Number(endpoint.lon);
  return {
    query: String(endpoint.query || '').slice(0, 120),
    stopId: endpoint.stopId ? String(endpoint.stopId).slice(0, 24) : null,
    lat: Number.isFinite(lat) ? lat : null,
    lon: Number.isFinite(lon) ? lon : null,
    name: String(endpoint.name || endpoint.query || '').slice(0, 120),
  };
}

function walking(options: JourneyOptions): WalkingSettings {
  const speed = Number(options.walkingSpeed);
  const distance = Number(options.maxWalkingDistance);
  return {
    walkingSpeed: Number.isFinite(speed) && speed >= 30 && speed <= 120 ? speed : 80,
    maxWalkingDistance: Number.isFinite(distance) && distance >= 50 && distance <= 5000 ? distance : 2000,
  };
}

function wishes({ without, stepFree }: JourneyWishes): JourneyWishes {
  const list = (Array.isArray(without) ? without : []).filter((id) => /^[a-z0-9_]{1,80}$/.test(String(id))).slice(0, 20);
  return { ...(list.length && { without: list }), ...(stepFree === true && { stepFree }) };
}

const preferenceOf = (value: unknown): Preference =>
  value === 'fastest' || value === 'least_walking' || value === 'direct_only' ? value : 'fastest';

const sameEndpoint = (a: Endpoint, b: Endpoint) =>
  a.query === b.query && (a.stopId || null) === (b.stopId || null) && (a.lat ?? null) === (b.lat ?? null) && (a.lon ?? null) === (b.lon ?? null);

const newId = (prefix: 'j' | 'r') => `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 7)}`;

const valid = (entry: Journey) =>
  Boolean(entry.from && entry.to && normalizeEndpoint(entry.from) && normalizeEndpoint(entry.to));

export const journeys = {
  listSaved: (): Journey[] => store.read<Journey>(SAVED_KEY, [], valid, SAVED_LIMIT),
  listRecent: (): Journey[] => store.read<Journey>(RECENT_KEY, [], valid, RECENT_LIMIT),

  save(from: EndpointInput, to: EndpointInput, label?: string | null, options: JourneyOptions = {}): Journey | null {
    const a = normalizeEndpoint(from);
    const b = normalizeEndpoint(to);
    if (!a || !b) return null;
    const entry: Journey = {
      id: newId('j'),
      from: a,
      to: b,
      label: String(label || `${a.name || a.query} → ${b.name || b.query}`).slice(0, 80),
      preference: preferenceOf(options.preference),
      departureDate: typeof options.departureDate === 'string' ? options.departureDate.slice(0, 10) : null,
      departureTime: typeof options.departureTime === 'string' ? options.departureTime.slice(0, 5) : null,
      ...(options.arriveBy && options.departureTime && { arriveBy: true }),
      ...walking(options),
      ...wishes(options),
      usedAt: Date.now(),
      savedAt: Date.now(),
    };
    const rest = journeys.listSaved().filter((j) => !sameEndpoint(j.from, a) || !sameEndpoint(j.to, b));
    return store.write(SAVED_KEY, [entry, ...rest], SAVED_LIMIT)[0] ?? null;
  },

  remove(id: string): void {
    if (typeof id !== 'string') return;
    store.write(SAVED_KEY, journeys.listSaved().filter((j) => j.id !== id), SAVED_LIMIT);
  },

  rename(id: string, label: string | null | undefined): void {
    const clean = String(label || '').trim().slice(0, 80);
    if (!clean) return;
    store.write(SAVED_KEY, journeys.listSaved().map((j) => (j.id === id ? { ...j, label: clean } : j)), SAVED_LIMIT);
  },

  clearSaved: () => void store.write(SAVED_KEY, [], SAVED_LIMIT),

  addRecent(from: EndpointInput, to: EndpointInput, preference?: string | null, options: JourneyOptions = {}): void {
    const a = normalizeEndpoint(from);
    const b = normalizeEndpoint(to);
    if (!a || !b) return;
    const entry: Journey = { id: newId('r'), from: a, to: b, preference: preferenceOf(preference), ...walking(options), ...wishes(options), usedAt: Date.now() };
    const rest = journeys.listRecent().filter((j) => !sameEndpoint(j.from, a) || !sameEndpoint(j.to, b));
    store.write(RECENT_KEY, [entry, ...rest], RECENT_LIMIT);
  },

  clearRecent: () => void store.write(RECENT_KEY, [], RECENT_LIMIT),

  clearAll(): void {
    journeys.clearSaved();
    journeys.clearRecent();
  },

  identity: (saved: Journey): string =>
    [saved.from.query, saved.to.query, saved.from.stopId || (saved.from.lat ?? ''), saved.to.stopId || (saved.to.lat ?? '')].join('>'),
};
