/** GET /api/moventis summary (no vehicles). */
import { fetchShared, type SharedOptions } from './client';

/** The Observatori types the fields it reads by extending this. */
export interface MoventisSummary {
  success?: boolean;
  [field: string]: unknown;
}

export function fetchMoventisSummary<T extends MoventisSummary = MoventisSummary>(hours = 24, opts: SharedOptions = {}): Promise<T | null> {
  const h = Number(hours) || 24;
  return fetchShared<T>(`moventis:${h}`, `/api/moventis?hours=${encodeURIComponent(h)}&includeVehicles=false`, { ttlMs: 15000, ...opts });
}
