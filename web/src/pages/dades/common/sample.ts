/**
 * Below this many observations no punctuality percentage is shown, and a row does not lead a
 * ranking. The same minimum as the rankings' own "≥ 10 visits" filter; also in app/ (minRateSamples).
 */
export const MIN_SAMPLES = 10;

export const enough = (n: unknown) => Number(n) >= MIN_SAMPLES;

/** Rows with too few observations go after the others, each part keeping its order. */
export function fewLast<T>(rows: readonly T[], samples: (row: T) => unknown): T[] {
  return [...rows].sort((a, b) => Number(!enough(samples(a))) - Number(!enough(samples(b))));
}
