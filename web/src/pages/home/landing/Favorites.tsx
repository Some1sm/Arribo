/** Starred lines and stops, the latter with their next arrivals, refreshed every minute. */
import { createEffect, createMemo, For, Show, untrack } from 'solid-js';
import type { CatalogLine } from '../../../shared/api/lines';
import { contrastInk, lineKey } from '../../../shared/colors';
import { lang, t } from '../../../shared/i18n/runtime';
import { directionsText, modeText } from './lineSearch';
import type { FavoriteLine, FavoriteStop } from '../../../shared/stops/favorites';
import { catalog, catalogLine } from '../state/catalog';
import { favorites, toggleFavoriteLine, toggleFavoriteStop } from '../state/favorites';
import { isTabVisible, onWake } from '../state/fleet';
import { openLine } from '../state/route';
import { createFavArrivals, stopLines, type FavDeparture } from './favArrivals';
import { CardArrow } from './LineCardArrow';
import { openStopCard } from './openStop';
import { pagePath } from '../../../shared/address';
import { SavedNote } from '../../../shared/ui/SavedNote';
import { held } from '../../../shared/ui/held';
import { lineLabel } from '../../../shared/lineCode';
import { dayClock, isFarOff, roughly } from '../../../shared/laterDay';

const REFRESH_MS = 60_000;
/** Some time for the answer to come after each minute. */
const OLD_MS = 90_000;

const Star = () => (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2" /></svg>
);

function FavoriteLineCard(props: { fav: FavoriteLine }) {
  const meta = createMemo(() => (catalogLine(props.fav.id, catalog()) ?? props.fav) as Partial<CatalogLine> & { id?: string });
  const openId = () => meta().lineRef || props.fav.id;
  const code = () => meta().code || props.fav.code || props.fav.id;
  const agency = () => meta().agency || props.fav.agency || '';
  const sub = () => modeText(meta().mode) || (meta().directions ? directionsText(meta().directions!.length) : '');
  return (
    <div class="landing-line-card landing-fav-line-card" data-line-id={openId()} onClick={() => openLine(openId())}>
      <button type="button" class="landing-line-card-main" data-line-id={openId()} title={t('landing.followLine', { code: lineLabel({ code: code(), name: meta().name || props.fav.name }) })}>
        <span class="landing-line-badge" data-line={lineKey(meta())}>{code()}</span>
        <span class="landing-line-info">
          <span class="landing-line-title">{meta().name || props.fav.name || code()}</span>
          <span class="landing-line-operator">
            <Show when={agency()}><span>{agency()}</span></Show>{' '}
            <Show when={agency() && sub()}><span>•</span></Show>{' '}
            <Show when={sub()}><span>{sub()}</span></Show>
          </span>
        </span>
      </button>
      <button type="button" class="btn-fav-remove btn-fav-line-remove" data-fav-line-id={props.fav.id} title={t('landing.favRemove')} aria-label={t('landing.favRemove')}
        onClick={(e) => {
          e.preventDefault();
          e.stopPropagation();
          toggleFavoriteLine(props.fav.id);
        }}>×</button>
      <CardArrow />
    </div>
  );
}

function DeparturePill(props: { departure: FavDeparture }) {
  const view = createMemo(() => {
    const d = props.departure;
    const id = d.lineId ? String(d.lineId) : '';
    const external = id.includes(':');
    const meta = external ? catalogLine(id, catalog()) : undefined;
    const code = d.lineCode || (external ? meta?.code || id.split(':').pop()! : id ? `L${id.replace(/^L/i, '')}` : 'Bus');
    const line = external ? meta : catalog().available.find((l) => String(l.id) === id || String(l.code) === code);
    const color = line?.color || d.lineColor || '#0ea5e9';
    return { code, color, ink: contrastInk(color, line?.textColor || d.lineTextColor || d.textColor || null) };
  });
  const away = () => props.departure.minutesAway ?? null;
  const when = () => roughly(props.departure, time());
  const time = () => {
    const m = away();
    if (isFarOff(props.departure)) return dayClock(props.departure.date, props.departure.departureTime || '--:--');
    if (m === null || props.departure.notSeen) return props.departure.departureTime || '--:--';
    return m <= 0 ? t('common.now') : m === 1 ? '1 min' : `${m} min`;
  };
  const badge = (): { class: string; text: string } => {
    const d = props.departure;
    if (d.isCancelled) return { class: 'status-delay', text: t('dep.cancelled') };
    if (!d.isRealTime) return { class: 'status-scheduled', text: t(d.notSeen ? 'dep.notSeen' : d.mayNotRun ? 'service.mayNotRun' : 'fav.scheduled') };
    const text = String(d.delayBadgeText || '').replace(/^[🟢⏱️⚠️]\s*/u, '').trim().toLowerCase();
    if (text.includes('regulaci') || d.delayBadgeText?.includes('⏱️')) return { class: 'status-regulation', text: t('fav.regulation') };
    if (text.includes('retard') || (d.delayMinutes && d.delayMinutes > 3)) return { class: 'status-delay', text: `+${d.delayMinutes || 4}m` };
    if (d.delayMinutes && d.delayMinutes > 0) return { class: 'status-ontime', text: `+${d.delayMinutes}m` };
    if (d.delayMinutes && d.delayMinutes < 0) return { class: 'status-ontime', text: t('dep.early', { n: -d.delayMinutes }) };
    // Nobody knows how late it is: that is not "on time".
    if (d.delayMinutes == null) return { class: 'status-scheduled', text: t('trainPopup.noDelay') };
    return { class: 'status-ontime', text: t('dep.onTime') };
  };
  const destination = () => (props.departure.destination || t('common.destination')).replace(/^Cap a\s+/i, '').trim();
  return (
    <div class="landing-fav-arrival-pill">
      <div class="fav-arrival-route">
        <span class="fav-line-chip" style={{ background: view().color, color: view().ink }}>{view().code}</span>
        <span class="fav-dest-text" title={destination()}>{destination()}</span>
      </div>
      <span class={['fav-status-badge', badge().class]}>{badge().text}</span>
      <span class={['fav-countdown-badge', { 'countdown-now': !props.departure.notSeen && away() !== null && away()! <= 1 }]}>{when()}</span>
    </div>
  );
}

function FavoriteStopCard(props: { stop: FavoriteStop; arrivals: ReturnType<typeof createFavArrivals> }) {
  const primary = createMemo(() => { catalog(); return stopLines(props.stop).external[0]?.lineRef; });
  const pills = createMemo(() => (props.stop.lines ?? []).map((l) => {
    const object = typeof l === 'object' && l !== null ? (l as Partial<CatalogLine>) : null;
    const raw = String(object ? object.id || object.code || '' : l ?? '');
    const meta = catalogLine(raw, catalog()) ?? object;
    return { key: lineKey(meta ?? { id: raw }), code: String(meta?.code || object?.code || raw).split(':').pop()! };
  }));
  const entry = () => props.arrivals.get(String(props.stop.id));
  const loaded = held(entry);
  const open = () => props.stop.page ? window.location.assign(pagePath('stop', props.stop.page, lang())) : openStopCard(String(props.stop.id), props.stop.name, primary());
  return (
    <div class="landing-fav-card" data-stop-id={props.stop.id} data-stop-name={props.stop.name} data-line-id={primary()} onClick={open}>
      <div class="landing-fav-card-header">
        <button type="button" class="landing-fav-card-main" data-stop-id={props.stop.id} data-stop-name={props.stop.name} data-line-id={primary()}>
          <span class="landing-fav-title">{props.stop.name}</span>
          <Show when={!props.stop.page}><span class="landing-fav-code">{t('landing.favCode', { code: props.stop.code || props.stop.id })}</span></Show>
        </button>
        <button type="button" class="btn-fav-remove" data-stop-id={props.stop.id} title={t('landing.favRemove')} aria-label={t('landing.favRemove')}
          onClick={(e) => {
            e.preventDefault();
            e.stopPropagation();
            toggleFavoriteStop(props.stop.id);
          }}>×</button>
      </div>
      <div class="landing-fav-lines">
        <Show when={pills().length} fallback={<span class="line-badge landing-fav-line-badge">L1..L8</span>}>
          <For each={pills()}>{(pill) => <span class="line-badge landing-fav-line-badge" data-line={pill.key}>{pill.code}</span>}</For>
        </Show>
      </div>
      <div class="landing-fav-arrivals" id={`fav-arrivals-${props.stop.id}`}>
        <Show when={entry()} fallback={(
          <div class="u-text-xs u-text-muted u-flex-center u-gap-xs">
            <span class="loading-spinner-inline loading-spinner-inline--xs" /> {t('landing.favLoading')}
          </div>
        )}>
          <Show when={loaded().status === 'ok' && loaded().departures.length} fallback={(
            <>
              <div class="u-text-xs u-text-muted">{t(loaded().status === 'error' ? 'fav.fallback' : 'fav.none')}</div>
              <For each={(loaded().later ?? []).slice(0, 2)}>{(d) => <DeparturePill departure={d} />}</For>
            </>
          )}>
            <For each={loaded().departures.slice(0, 2)}>{(d) => <DeparturePill departure={d} />}</For>
            <Show when={loaded().savedAt}>{(at) => <SavedNote at={at()} today />}</Show>
          </Show>
        </Show>
      </div>
    </div>
  );
}

export function Favorites(props: { active: boolean }) {
  const arrivals = createFavArrivals();
  const ids = createMemo(() => favorites.stops().map((s) => String(s.id)).join('\n'));

  // Coming to the landing page asks for all of them, then once a minute while it is seen.
  const active = createMemo(() => props.active);
  createEffect(
    active,
    (active) => {
      if (!active) return undefined;
      const again = () => {
        arrivals.dropOld(OLD_MS);
        void arrivals.fetch(untrack(favorites.stops));
      };
      again();
      const timer = setInterval(() => { if (isTabVisible()) again(); }, REFRESH_MS);
      const offWake = onWake(again);
      return () => {
        clearInterval(timer);
        offWake();
        arrivals.cancel();
      };
    },
  );
  // A newly starred stop asks only for what is not known yet.
  createEffect(
    ids,
    () => {
      const stops = favorites.stops();
      arrivals.keep(new Set(stops.map((s) => String(s.id))));
      const missing = stops.filter((s) => !arrivals.has(String(s.id)));
      if (missing.length) void arrivals.fetch(missing);
      else arrivals.cancel();
    },
    { defer: true },
  );

  const lineCount = () => favorites.lines().length;
  const stopCount = () => favorites.stops().length;
  return (
    <>
      <section class="landing-favorites-section" id="landing-favorite-lines-section" hidden={!lineCount()} aria-label={t('index.favLinesSectionAria')}>
        <div class="landing-group-header">
          <h2><Star /><span>{t('landing.favoriteLines')}</span></h2>
          <span class="landing-group-badge" id="fav-lines-count-badge">
            {lineCount() ? t(lineCount() === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: lineCount() }) : t('landing.favLinesCountZero')}
          </span>
        </div>
        <div class="landing-lines-grid" id="landing-favorite-lines-grid">
          <For each={favorites.lines()}>{(fav) => <FavoriteLineCard fav={fav} />}</For>
        </div>
      </section>
      <section class={['landing-favorites-section', { 'u-hidden': !stopCount() }]} id="landing-favorites-section"
        style={stopCount() ? { display: 'block' } : undefined} aria-label={t('index.favsSectionAria')}>
        <div class="landing-group-header">
          <h2><Star /><span>{t('landing.favorites')}</span></h2>
          <span class="landing-group-badge" id="fav-stops-count-badge">
            {stopCount() ? t(stopCount() === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: stopCount() }) : t('landing.favCountZero')}
          </span>
        </div>
        <div class="landing-favorites-grid" id="landing-favorites-grid">
          <For each={favorites.stops()}>{(stop) => <FavoriteStopCard stop={stop} arrivals={arrivals} />}</For>
        </div>
      </section>
    </>
  );
}
