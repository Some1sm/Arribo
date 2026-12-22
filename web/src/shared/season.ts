/** Which season's timetable the server is using, for the header pill. */
import { LatestRequest } from './api/client';
import type { HealthResponse, ScheduleSeason } from './api/health';
import { t } from './i18n/runtime';

function seasonSource(raw: unknown): string {
  const src = String(raw || '').trim();
  if (!src) return t('util.season.srcUnknown');
  const lower = src.toLowerCase();
  if (lower === 'calendar') return t('util.season.srcCalendar');
  if (lower === 'default') return t('util.season.srcDefault');
  const def = src.match(/^default\s*\((.+)\)$/i);
  if (def) {
    const reason = def[1]!.trim();
    return /no summer window covers this date/i.test(reason)
      ? t('util.season.srcDefaultNoSummer')
      : t('util.season.srcDefaultReason', { reason });
  }
  const notice = src.match(/^notice\b(?:\s*[:(-]?\s*(.+?)\)?)?$/i);
  if (notice) {
    const detail = (notice[1] || '').trim();
    return detail ? t('util.season.srcNoticeDetail', { detail }) : t('util.season.srcNotice');
  }
  const window = src.match(/^(?:summer[_\s-]?window|calendar[_\s-]?window|window|static)\b(?:\s*[:(-]?\s*(.+?)\)?)?$/i);
  if (window) {
    const detail = (window[1] || '').trim();
    return detail ? t('util.season.srcWindowDetail', { detail }) : t('util.season.srcWindow');
  }
  return src;
}

export interface SeasonProvenance {
  season: string;
  known: boolean;
  label: string;
  text: string;
  source: string;
  title: string;
}

/** Reactive on the language. */
export function seasonProvenance(schedule: ScheduleSeason | null | undefined): SeasonProvenance | null {
  if (!schedule?.season) return null;
  const known = schedule.seasonKnown !== false;
  const label = schedule.season === 'summer' ? t('util.season.summer') : t('util.season.winter');
  const source = seasonSource(schedule.seasonSource);
  const title = [
    t('util.season.active', { label }),
    t('util.season.source', { src: source }),
    known ? null : t('util.season.unverified'),
  ].filter(Boolean).join(' · ');
  return { season: schedule.season, known, label, text: known ? label : `${label}?`, source, title };
}

/** The season the server reports, or null (also on any error: the pill is optional). */
export async function fetchSeason(request = new LatestRequest()): Promise<ScheduleSeason | null> {
  try {
    const data = await request.json<HealthResponse>('/api/health', { headers: { Accept: 'application/json' } });
    return data?.schedule?.season ? data.schedule : null;
  } catch {
    return null;
  }
}
