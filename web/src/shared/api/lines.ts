/** GET /api/lines: the catalogue of lines and operators of the whole of Catalonia. */
import { fetchShared, type SharedOptions } from './client';

export interface LineDirection {
  dirId: string;
  routeId?: string;
  name?: string;
  stopsCount?: number;
}

export interface CatalogLine {
  id: string;
  code: string;
  name: string;
  color?: string;
  textColor?: string;
  /** The company that runs the line. */
  agency?: string;
  agencyId?: string;
  subAgency?: string;
  /** The name of the operator's group (agencyId), where it is not the company. */
  groupName?: string;
  group?: string;
  mode?: string;
  lineRef?: string;
  directions?: LineDirection[];
  trackable?: boolean;
  openable?: boolean;
  /** Its page's address after /linia/: "moventis/c-10". The server sends a short form (writePages). */
  page?: string;
  /** The last day of its published timetable, YYYY-MM-DD, when it is over. */
  timetableEnded?: string;
}

export interface Bounds {
  minLat: number;
  maxLat: number;
  minLon: number;
  maxLon: number;
}

export interface Operator {
  id: string;
  name?: string;
  shortName?: string;
  /** The beginning of its lines' addresses: "moventis". */
  page?: string;
  mode?: string;
  lineCount?: number;
  bounds?: Bounds | null;
  /** [lat, lon] */
  center?: [number, number] | null;
  zoom?: number | null;
  trackable?: boolean;
  positions?: string | null;
  realtime?: string | null;
  attribution?: string;
  /** Credit of the live sources that reach only some of its lines. */
  someLinesLive?: string;
  dataUpdatedAt?: string | null;
}

export interface LinesResponse {
  success?: boolean;
  count?: number;
  lines: CatalogLine[];
  operators: Operator[];
}

export function fetchLines(opts: SharedOptions = {}): Promise<LinesResponse | null> {
  return fetchShared<LinesResponse>('lines', '/api/lines', { ttlMs: 60000, ...opts });
}
