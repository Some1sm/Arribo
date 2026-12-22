/** Counts the landing page and the header say about the catalogue. */
import type { Catalog } from '../state/catalog';

/** Every line the operators say they have; the catalogue's own count when they do not say. */
export function lineTotal(catalog: Catalog): number {
  const counted = catalog.operators.reduce((n, o) => n + (o.lineCount || 0), 0);
  return counted || (catalog.all ?? catalog.available).length;
}
