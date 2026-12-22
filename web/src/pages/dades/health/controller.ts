/** /api/data-health, asked once when the page opens. */
import { createSignal } from 'solid-js';
import type { DataHealth } from '../../../shared/api/analytics';
import { isAbortError, LatestRequest } from '../../../shared/api/client';

export function createDataHealth() {
  /** undefined until answered; null when it could not be. */
  const [data, setData] = createSignal<DataHealth | null | undefined>(undefined);
  const request = new LatestRequest();
  return {
    data,
    async load(): Promise<void> {
      try {
        const res = await request.json<DataHealth>('/api/data-health');
        setData(res?.success ? res : null);
      } catch (err) {
        if (!isAbortError(err)) setData(null);
      }
    },
    dispose: () => request.dispose(),
  };
}
