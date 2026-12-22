/**
 * The starred stops and lines: one instance for the whole page (landing, header, stop dialog
 * and line view), over the stored keys of before.
 */
import { createFavorites, type LineMeta } from '../../../shared/stops/favorites';
import { catalog, catalogLine, catalogNow } from './catalog';

export const favorites = createFavorites();

/** The key a line is starred by: its lineRef, else its id, else what the caller holds. */
function keyOf(lineId: unknown, from = catalogNow()): string {
  const raw = String(lineId ?? '').trim();
  const meta = raw ? catalogLine(raw, from) : undefined;
  return meta ? String(meta.lineRef || meta.id || raw).trim() : raw;
}

/** Reactive. */
export const isFavoriteLine = (lineId: unknown): boolean => favorites.isFavoriteLine(lineId, keyOf(lineId, catalog()));
/** Reactive. */
export const isFavoriteStop = (stopId: unknown): boolean => favorites.isFavoriteStop(stopId);

/** `fallback` describes a line the catalogue does not know. Returns true when now starred. */
export function toggleFavoriteLine(lineId: unknown, fallback?: LineMeta): boolean {
  const key = keyOf(lineId);
  return favorites.toggleLine(lineId, key, (catalogLine(key) ?? catalogLine(lineId) ?? fallback ?? {}) as LineMeta);
}

export function toggleFavoriteStop(stopId: unknown, name = '', lines: unknown[] = []): boolean {
  return favorites.toggleStop(stopId, name, lines);
}
