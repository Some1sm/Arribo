/** "142 autobusos · 130 GPS · 12 estimats · 80 trens": the counter above the map. */
import type { NetworkCounts } from '../../../../map/types';
import { lang, t } from '../../../../shared/i18n/runtime';

const LOCALES = { ca: 'ca-ES', es: 'es-ES', en: 'en-GB' } as const;

export function badgeTexts(counts: NetworkCounts | null): { full: string; compact: string } {
  if (!counts) return { full: '—', compact: '—' };
  const scope = counts.scope ? `${counts.scope} · ` : '';
  const trains = counts.trains > 0
    ? ` · ${t(counts.trains === 1 ? 'netMap.trainOne' : 'netMap.trainMany', { n: counts.trains })}${counts.trainsInView ? t('netMap.inView') : ''}${counts.staleTrains > 0 ? t('netMap.staleCount', { n: counts.staleTrains }) : ''}`
    : '';
  const total = counts.live + counts.estimated;
  if (total === 0) {
    const none = scope + t(counts.busesUnknown ? 'netMap.busesUnknown' : 'netMap.noBusesNow');
    return { full: none + trains, compact: none };
  }
  const number = (n: number) => n.toLocaleString(LOCALES[lang()]);
  const buses = counts.estimated > 0
    ? t('netMap.busesSplit', { total: number(total), live: number(counts.live), estimated: number(counts.estimated) })
    : t('netMap.busesLive', { total: number(total), live: number(counts.live) });
  return { full: scope + buses + trains, compact: scope + (buses.split(/\s*[·•]\s*/)[0] ?? '').trim() };
}
