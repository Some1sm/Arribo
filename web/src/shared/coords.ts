/** Coordinates: zero is a value (never `||`), -0 is 0, garbage is null. Order is lat, lon. */

export function parseCoord(value: unknown): number | null {
  let num: number;
  if (typeof value === 'number') num = value;
  else if (typeof value === 'string' && value.trim()) num = Number(value.trim());
  else return null;
  if (!Number.isFinite(num)) return null;
  return Object.is(num, -0) ? 0 : num;
}

/** The first of `keys` that holds a usable coordinate. */
export function pickCoord(obj: unknown, ...keys: string[]): number | null {
  if (!obj || typeof obj !== 'object') return null;
  for (const key of keys) {
    const parsed = parseCoord((obj as Record<string, unknown>)[key]);
    if (parsed !== null) return parsed;
  }
  return null;
}

export function parseCoordPair(lat: unknown, lon: unknown): { lat: number; lon: number } | null {
  const a = parseCoord(lat);
  const b = parseCoord(lon);
  return a === null || b === null ? null : { lat: a, lon: b };
}

export function formatCoordAttr(value: unknown): string {
  const parsed = parseCoord(value);
  return parsed === null ? '' : String(parsed);
}
