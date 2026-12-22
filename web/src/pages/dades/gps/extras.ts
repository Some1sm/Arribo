/** The streets and the passes of a selected spot (Mataró only), each asked once per spot. */
import type { GapPasses, GapPath, GapPathsResponse } from '../../../shared/api/gaps';
import { LatestRequest } from '../../../shared/api/client';

export function createSpotExtras() {
  const pathRequest = new LatestRequest();
  const passRequest = new LatestRequest();
  const paths = new Map<number, GapPath>();
  const passes = new Map<string, GapPasses>();

  return {
    /** Rejects with AbortError when another spot was chosen meanwhile. */
    async paths(ids: readonly number[]): Promise<{ found: GapPath[]; failed: boolean }> {
      pathRequest.cancel();
      const missing = ids.filter((id) => !paths.has(id));
      let failed = false;
      if (missing.length) {
        try {
          const answer = await pathRequest.json<GapPathsResponse>(`/api/analytics/gps-gaps/paths?ids=${encodeURIComponent(missing.join(','))}`);
          failed = !answer?.success;
          for (const p of answer?.paths ?? []) {
            paths.set(p.id, p);
            if (paths.size > 200) paths.delete(paths.keys().next().value!);
          }
        } catch (err) {
          if ((err as Error).name === 'AbortError') throw err;
          failed = true;
        }
      }
      return { found: ids.map((id) => paths.get(id)).filter((p): p is GapPath => Boolean(p)), failed };
    },
    async passes(days: number, ids: readonly number[]): Promise<GapPasses | null> {
      passRequest.cancel();
      const key = `${days}|${ids.join(',')}`;
      const known = passes.get(key);
      if (known) return known;
      let answer: GapPasses | null = null;
      try {
        const res = await passRequest.json<GapPasses>(`/api/analytics/gps-gaps/passes?days=${days}&ids=${encodeURIComponent(ids.join(','))}`);
        answer = res?.success ? res : null;
      } catch (err) {
        if ((err as Error).name === 'AbortError') throw err;
      }
      if (answer) {
        passes.set(key, answer);
        if (passes.size > 40) passes.delete(passes.keys().next().value!);
      }
      return answer;
    },
    dispose() {
      pathRequest.dispose();
      passRequest.dispose();
    },
  };
}

export type SpotExtras = ReturnType<typeof createSpotExtras>;

export type Drawable = GapPath & { path: Array<[number, number]> };

/** A bus that hardly moved while silent drove no street worth drawing. */
export const drawable = (p: GapPath): p is Drawable => Array.isArray(p.path) && p.lengthM >= 25;
