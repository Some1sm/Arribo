/** Which line this is: badge, name, operator, favourite and its punctuality of the last day. */
import { createEffect, createMemo, createSignal, Show } from 'solid-js';
import type { DelayStats, LineData } from '../../../../shared/api/line';
import type { CatalogLine } from '../../../../shared/api/lines';
import { contrastInk } from '../../../../shared/colors';
import { t } from '../../../../shared/i18n/runtime';
import { lineTitle } from '../../Page';
import { catalog, catalogLine } from '../../state/catalog';
import { openLinePicker } from '../../state/dialogs';
import { favorites } from '../../state/favorites';
import { lineView } from '../../state/line';
import { activeLine } from '../../state/route';
import { cachedStats, lineStats, statsView } from './lineStats';
import { NO_CODE } from '../../../../shared/lineCode';

/** What is known of the open line: the answer of the API, else the catalogue at once. */
export function useLine() {
  const data = createMemo((): LineData | undefined => {
    const view = lineView();
    return view && view.line === activeLine() ? view.data : undefined;
  });
  const known = createMemo((): CatalogLine | undefined => {
    const line = activeLine();
    return line ? catalogLine(line, catalog()) : undefined;
  });
  return { data, known };
}

export function LineBanner() {
  const { data, known } = useLine();
  const info = () => data() ?? known();
  const code = () => String(info()?.code || info()?.id || activeLine() || '--');
  const color = () => info()?.color || '#009485';
  const calendar = () => data()?.calendarInfo?.calendarTag || data()?.serviceStatus?.calendarTag || '';
  const agency = () => info()?.agency || t('banner.agency');
  const operator = () => (calendar() ? `${agency()} • 📅 ${calendar()}` : agency());
  const website = () => {
    const url = String(data()?.operatorWebsite || '');
    return /^https?:\/\//i.test(url) || (url.startsWith('/') && !url.startsWith('//')) ? url : url ? '#' : '';
  };

  const [stats, setStats] = createSignal<DelayStats | null>(null);
  // A rail line's id is its bare code, which is also a line of the town: ask by lineRef.
  const statsKey = () => String(data()?.lineRef || data()?.id || data()?.code || activeLine() || '');
  createEffect(() => [activeLine(), statsKey(), data()?.delayStats] as const, ([line, key, inline]) => {
    if (!line) return;
    if (inline) {
      setStats(inline);
      return;
    }
    const cached = cachedStats(key);
    if (cached !== undefined) {
      setStats(cached);
      return;
    }
    setStats(null);
    let current = true;
    void lineStats(key).then((answer) => {
      if (current && answer !== undefined) setStats(answer);
    });
    return () => { current = false; };
  });
  const view = createMemo(() => statsView(stats()));

  const fav = () => favorites.isFavoriteLine(activeLine());
  const toggleFavorite = () => {
    const line = activeLine();
    if (!line) return;
    const meta = info();
    const ref = String(meta?.lineRef || meta?.id || line);
    favorites.toggleLine(line, ref, meta ? { ...meta } as Parameters<typeof favorites.toggleLine>[2] : {});
  };
  const openObservatory = () => {
    const params = new URLSearchParams();
    const agencyId = data()?.agencyId;
    if (agencyId && agencyId !== 'mataro') params.set('xarxa', agencyId);
    // "Bus" is what lines without a code show: it would find every bus stop.
    const shown = data()?.code;
    params.set('q', String((shown !== NO_CODE && shown) || data()?.id || activeLine() || ''));
    window.location.assign(`/dades?${params.toString()}`);
  };

  return (
    <section class="line-selector-section" aria-label={t('line.selectorAria')}>
      <div class="line-selector-card">
        <h1 class="line-selector-heading">
          <button
            type="button"
            class="line-selector-current"
            id="line-selector-current-info"
            title={t('line.changeLineHint')}
            onClick={(e) => {
              if ((e.target as Element).closest('a')) return;
              openLinePicker();
            }}
          >
            <span class="line-badge-hero line-badge-hero-default" id="active-line-badge" style={{ background: color(), color: contrastInk(color(), info()?.textColor) }}>{code()}</span>
            <span class="line-selector-info">
              <span class="line-selector-city-tag">
                <span class="city-dot" />
                <span id="active-line-city-name">
                  {operator()}
                  <Show when={website()}>
                    {' • '}
                    <a href={website()} target="_blank" rel="noopener noreferrer" class="line-website-link" title={t('banner.pdfTitle')}>{t('banner.pdfLink')}</a>
                  </Show>
                </span>
              </span>
              <span class="line-selector-title" id="active-line-title">{lineTitle(info(), code())}</span>
            </span>
          </button>
        </h1>

        <div class="line-selector-actions">
          <button
            type="button"
            class={['btn-star-fav btn-line-fav', { 'is-favorite': fav() }]}
            id="btn-active-line-fav"
            aria-pressed={fav() ? 'true' : 'false'}
            title={t(fav() ? 'line.favRemoveTitle' : 'line.favAddTitle')}
            aria-label={t(fav() ? 'line.favRemoveTitle' : 'line.favAddTitle')}
            onClick={toggleFavorite}
          >
            <span class="star-icon" id="active-line-star-icon">{fav() ? '★' : '☆'}</span>
            <span class="star-label" id="active-line-star-label">{t('fav.label')}</span>
          </button>
        </div>

        <div
          class="line-selector-stats"
          id="line-selector-stats"
          role="button"
          tabindex="0"
          title={t('line.statsTitle')}
          onClick={openObservatory}
          onKeyDown={(e) => {
            if (e.key !== 'Enter' && e.key !== ' ') return;
            e.preventDefault();
            openObservatory();
          }}
        >
          <div class={['line-stat-pill', view().level]} id="line-stat-pill" title={view().enough ? '' : t('banner.lowData', { n: view().visits })}>
            <span class="stat-pulse-dot" id="line-stat-dot" />
            <span class="stat-pill-label">{t('line.delay24')}</span>
            <strong class="stat-pill-val" id="line-stat-delay-val">{view().latePct === null ? '--' : `${view().latePct}%`}</strong>
          </div>
          <div class="line-stat-details" id="line-stat-details">
            <span class="line-stat-sub-item"><strong id="line-stat-avg-val">{view().average}</strong> <span>{t('line.avgSuffix')}</span></span>
          </div>
        </div>
      </div>
    </section>
  );
}
