/** Since when each operator has data: a report over a longer period is only partly covered. */
import { createSignal } from 'solid-js';
import { fetchShared } from '../../../shared/api/client';
import { locale, t } from '../../../shared/i18n/runtime';

/** /api/analytics/since: unix ms by operator, of its first delay and of its first lost signal. */
export interface Since {
  delays: Record<string, number>;
  gaps: Record<string, number>;
}

const HOUR_MS = 3600000;
const [since, setSince] = createSignal<Since | null>(null);

export async function loadSince(): Promise<void> {
  try {
    const answer = await fetchShared<Partial<Since>>('since', '/api/analytics/since', { ttlMs: 60000 });
    if (answer?.delays) setSince({ delays: answer.delays, gaps: answer.gaps ?? {} });
  } catch {
    // Without it the reports are the same, only without the note.
  }
}

/** When the operator's data begins, if that is over an hour after `start` (unix ms). */
export function beginsAfter(agency: string, start: number, what: keyof Since = 'delays'): number | null {
  const first = since()?.[what][agency];
  return first && first > start + HOUR_MS ? first : null;
}

export const hoursAgo = (hours: number) => Date.now() - hours * HOUR_MS;

/** The first moment of a month 'YYYY-MM' (Madrid, to the hour); '' is the current one. */
export const monthStart = (month: string) =>
  Date.parse(`${month || new Date().toLocaleDateString('sv', { timeZone: 'Europe/Madrid' }).slice(0, 7)}-01T00:00:00+01:00`);

export const moment = (ms: number) =>
  new Date(ms).toLocaleString(locale(), { timeZone: 'Europe/Madrid', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

/** One sentence for the operators whose data begins after `start`; '' when all cover it. */
export function partialText(agencies: ReadonlyArray<{ id: string; name: string }>, start: number, what: keyof Since = 'delays'): string {
  const late = agencies
    .map(({ id, name }) => ({ name, first: beginsAfter(id, start, what) }))
    .filter((a): a is { name: string; first: number } => a.first !== null);
  if (!late.length) return '';
  if (agencies.length === 1) return t('dades.partialOne', { date: moment(late[0]!.first) });
  return t('dades.partialSome', { list: late.map((a) => `${a.name} (${moment(a.first)})`).join(' · ') });
}
