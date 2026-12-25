/** The chosen stop: picker, the big countdown of its next vehicle and what can be done with it. */
import { createEffect, createMemo, For, Show } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { LineStop, TargetEta } from '../../../../shared/api/line';
import { resolveDirection, type DirectedLine } from '../../../../shared/format';
import { t } from '../../../../shared/i18n/runtime';
import { scrollToMap } from '../../state/vehicleActions';
import { favorites } from '../../state/favorites';
import { arrivals, chooseTarget, lineFailed, lineView, targetStopId } from '../../state/line';
import { withLineMap } from '../../state/lineMap';
import { activeLine, direction } from '../../state/route';
import { directionName } from './DirectionBar';
import { delayWords, type BoardDeparture } from './departureModel';
import { etaModel, failedEta, type EtaModel, type Segment } from './etaModel';
import { useLine } from './LineBanner';
import { whyNone } from '../../../../shared/ui/ServiceNote';
import { nextRunning, operatorText, type Station, type StationSignal } from './station';
import { held } from '../../../../shared/ui/held';
import { dayClock, isFarOff, noneSoon, roughly } from '../../../../shared/laterDay';
import { planFromStop } from '../../../../shared/planLink';

interface Group {
  label: string | null;
  dirId: string;
  stops: readonly LineStop[];
}

const optionValue = (s: LineStop) => String(s.mouteStopId || s.id || s.code);

function StopSelect() {
  const groups = createMemo((): Group[] => {
    const view = lineView();
    if (!view || view.line !== activeLine()) return [];
    const both = resolveDirection(view.data as DirectedLine<LineStop>, view.direction);
    if (!both) return [{ label: null, dirId: '', stops: view.direction === 'both' ? view.stops : view.data.stops ?? [] }];
    return both.map((d) => ({ label: d.name || t('app.dirN', { id: d.dirId }), dirId: String(d.dirId ?? ''), stops: d.stops ?? [] }));
  }, {
    // A refresh with the same stops must not rebuild the list under an open picker.
    equals: (a, b) => a.length === b.length && a.every((g, i) => g.label === b[i]!.label
      && g.stops.length === b[i]!.stops.length && g.stops.every((s, j) => optionValue(s) === optionValue(b[i]!.stops[j]!) && s.name === b[i]!.stops[j]!.name)),
  });

  let select!: HTMLSelectElement;
  // Of the two directions a stop may be in both: the one the visitor came from.
  let lastSingle = '';
  // The picker names the stop the card is about, which may be the server's choice.
  const shownStop = () => {
    const stop = arrivals()?.stop;
    return [stop?.id, stop?.code, stop?.mouteStopId, targetStopId()].filter(Boolean).map(String);
  };
  createEffect(() => [groups(), shownStop(), String(direction())] as const, ([list, wanted, dir]) => {
    if (dir !== 'both') lastSingle = dir;
    const values = new Set(list.flatMap((g) => g.stops.map(optionValue)));
    const target = wanted.find((v) => values.has(v));
    let index = 0;
    let fallback = -1;
    let preferred = -1;
    for (const group of list) {
      for (const stop of group.stops) {
        if (optionValue(stop) === String(target)) {
          if (fallback < 0) fallback = index;
          if (preferred < 0 && group.dirId === lastSingle) preferred = index;
        }
        index++;
      }
    }
    const found = preferred >= 0 ? preferred : fallback;
    if (found >= 0) select.selectedIndex = found;
  });

  const option = (s: LineStop) => <option value={optionValue(s)}>#{s.seq || ''} {s.name}</option>;
  return (
    <select
      id="target-stop-select"
      class="target-stop-select"
      aria-label={t('stop.selectAria')}
      ref={(el) => { select = el; }}
      onChange={(e) => {
        if (e.currentTarget.value) chooseTarget(e.currentTarget.value);
      }}
    >
      <Show when={groups().length} fallback={<option value="">{t(lineFailed() ? 'stop.noAnswer' : 'stops.loadingOption')}</option>}>
        <For each={groups()}>
          {(group) => (
            <Show when={group.label !== null} fallback={<For each={group.stops}>{option}</For>}>
              <optgroup label={group.label!}><For each={group.stops}>{option}</For></optgroup>
            </Show>
          )}
        </For>
      </Show>
    </select>
  );
}

const renderPart = (p: Segment): JSX.Element => (typeof p === 'string' ? p
  : 'strong' in p ? <strong>{p.strong}</strong>
    : <span class={p.class} title={p.title}><Parts parts={p.parts} /></span>);

const Parts = (props: { parts: Segment[] }) => (
  <For each={props.parts} keyed={false}>{(part) => <>{renderPart(part())}</>}</For>
);

const countdown = (d: BoardDeparture): string => roughly(d, isFarOff(d) ? dayClock(d.date, d.departureTime ?? '--')
  : Number(d.minutesAway) <= 0 ? t('common.now') : `${d.minutesAway} min`);

/** The countdown of a train station: the operator's forecast, an estimate or the timetable. */
function stationEta(station: Station): EtaModel {
  const next: BoardDeparture | null = nextRunning(station.departures);
  const later = station.service?.laterDepartures?.[0];
  if (!next && later && !station.failed) {
    return {
      big: countdown(later),
      empty: isFarOff(later),
      clock: [t('rail.nextAt', { time: later.departureTime ?? '', dest: later.destination || '--' }), ` · ${whyNone(station.service) || noneSoon(station.service)}`],
      pill: { class: 'scheduled', text: operatorText(station.data, 'rail.scheduled') },
    };
  }
  const live = Boolean(next?.isRealTime);
  const estimated = Boolean(!live && next?.isEstimated);
  const delay = Number(next?.delayMins ?? 0);
  const kind = live ? 'live' : estimated ? (delay >= 2 ? 'delayed' : delay <= -1 ? 'early' : 'estimated') : 'scheduled';
  const estimateText = delay >= 1 || delay <= -1 ? `${t('dep.estUpstreamTag')} (${delayWords(next)})` : t('dep.estUpstreamTag');
  const silent = station.failed || Boolean(station.service?.sourceDown);
  const text = !next ? silent ? t('stop.noAnswer') : t('stop.noForecast')
    : next.delayDiscarded ? t('trainPopup.delayDiscarded')
      : next.notSeen ? t('dep.notSeen') : live ? operatorText(station.data, 'rail.forecast')
        : estimated ? estimateText : operatorText(station.data, 'rail.scheduled');
  let clock: Segment[];
  if (next) {
    const official = next.scheduledTime && next.scheduledTime !== next.departureTime
      ? ` · ${t('dep.officialBracket', { time: next.scheduledTime }).trim()}` : '';
    clock = [t('rail.nextAt', { time: next.departureTime ?? '', dest: next.destination || '--' }) + official, ...(next.notSeen ? [` · ${t('dep.notSeenSub')}`] : [])];
  } else {
    clock = [{
      class: 'eta-notice-callout',
      parts: [{ class: 'eta-notice-icon', parts: ['!'] }, { class: '', parts: [(!station.failed && whyNone(station.service)) || operatorText(station.data, station.failed ? 'rail.departuresError' : 'rail.noDeparturesHint')] }],
    }];
  }
  return {
    big: next?.notSeen ? next.departureTime ?? '--' : next ? countdown(next) : silent ? '--' : operatorText(station.data, 'rail.noDepartures'),
    empty: !next,
    clock,
    pill: { class: kind, text },
  };
}

export function TargetCard(props: { station: StationSignal }) {
  const { data, known } = useLine();
  const stop = createMemo((): LineStop | null => {
    const state = arrivals();
    return state.stop;
  });
  const eta = createMemo((): TargetEta | null => {
    const state = arrivals();
    return state.status === 'ready' ? state.eta : null;
  });
  const next = createMemo((): BoardDeparture | null =>
    (eta()?.nextBus || eta()?.upcomingDepartures?.[0] || null) as BoardDeparture | null);
  /** Null while the answer for this stop is on its way. */
  const model = createMemo((): EtaModel | null => {
    const state = arrivals();
    if (state.status === 'ready') return etaModel(next());
    if (state.status === 'failed') return failedEta();
    if (state.status === 'station') {
      const station = props.station();
      return station && (station.departures || station.failed) ? stationEta(station) : null;
    }
    return null;
  });
  const shown = held(model);
  const onStation = () => arrivals().status === 'station';
  const calendar = () => (eta()?.calendarInfo?.calendarTag ?? '');
  const directionText = () => {
    if (arrivals().status === 'loading') return directionName(data()?.directions?.[0]?.name) || t('stop.loadSchedules');
    return (eta()?.directionName as string | undefined) || '';
  };
  const id = () => stop()?.id || stop()?.code || '';
  const isFavorite = () => favorites.isFavoriteStop(id());
  const mapsHref = () => {
    const s = stop();
    if (!s) return '#';
    const query = s.lat && s.lon ? `${s.lat},${s.lon}` : encodeURIComponent(`${s.name || 'Mataró'} Mataró`);
    return `https://www.google.com/maps/search/?api=1&query=${query}`;
  };
  const operator = () => data()?.agency || known()?.agency || t('stop.operatorFallback');

  return (
    <div class="target-card" data-workspace-card="target">
      <div
        class="mobile-sheet-drag-handle"
        role="separator"
        tabindex="0"
        title={t('line.resizeTitle')}
        aria-orientation="horizontal"
        aria-controls="map-container"
        aria-label={t('line.resizeAria')}
      />
      <div class="target-header">
        <div class="target-select-wrapper">
          <label for="target-stop-select" class="target-stop-change-label">{t('stop.change')}</label>
          <StopSelect />
          <svg class="target-select-chevron" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
        </div>
        <h2 class="target-name sr-only" id="target-stop-title">{stop()?.name || t('stop.selected')}</h2>
        <div class="target-subname nerd-only">
          <span>
            <span>{t('stop.codeLabel')} <strong id="target-stop-code">{stop()?.code || stop()?.id || '--'}</strong><span aria-hidden="true"> • </span></span>
          </span>
          <span id="target-direction-sub">
            {directionText()}
            <Show when={calendar()}>
              <span class="nerd-only"><span aria-hidden="true"> • </span><span class="calendar-tag-badge">📅 {calendar()}</span></span>
            </Show>
          </span>
        </div>
      </div>

      <div class="target-body">
        <div class="eta-hero-display">
          <div class={['eta-big-time', { 'is-empty-state': Boolean(model()?.empty) }]} id="eta-big-display" aria-live="polite">
            <Show
              when={model()}
              fallback={(
                <Show when={!onStation()} fallback={<span class="loading-spinner-inline loading-spinner-inline--lg" />}>
                  <span class="eta-loading-box"><span class="loading-spinner-inline" /> {t('stop.loadSync')}</span>
                </Show>
              )}
            >
              {shown().big}
            </Show>
          </div>
          <div class="eta-details">
            <div class="eta-exact-time" id="eta-clock-display">
              <Show
                when={model()}
                fallback={(
                  <Show when={!onStation()} fallback={t('stop.loadDepartures')}>
                    <span class="cockpit-val-loading"><span class="loading-spinner-inline loading-spinner-inline--xs" /> {t('stop.loadNext')}</span>
                  </Show>
                )}
              >
                <Parts parts={shown().clock} />
              </Show>
            </div>
            <div class={['eta-status-pill', model()?.pill.class ?? '']} id="eta-status-pill" title={model()?.pill.title}>
              <span class="live-dot live-dot-sm" />
              <span id="eta-status-text">
                <Show when={model()} fallback={<><span class="loading-spinner-inline loading-spinner-inline--xs loading-spinner-inline--gap-xs" /> {t('stop.loadGps')}</>}>
                  {shown().pill.text}
                </Show>
              </span>
            </div>
          </div>
        </div>

        <div class="target-meta nerd-only">
          <div><span><span>{t('stop.operatorLabel')}</span> <strong id="target-operator-name">{operator()}</strong></span></div>
        </div>
      </div>

      <div class="target-actions-bar" id="target-actions-bar">
        <button
          type="button"
          class="btn-target-action"
          id="btn-target-focus-map"
          title={t('stop.focusMapTitle')}
          onClick={() => {
            const s = stop();
            scrollToMap();
            withLineMap((map) => {
              if (s?.lat && s.lon) map.focusStop(s.lat, s.lon, s.id || s.code);
              else map.refreshSize();
            });
          }}
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6" /><line x1="8" y1="2" x2="8" y2="18" /><line x1="16" y1="6" x2="16" y2="22" /></svg>
          <span>{t('stop.toMap')}</span>
        </button>
        <a
          href={planFromStop({ ...stop(), id: id() })}
          class="btn-target-action"
          id="btn-target-plan-from"
          title={stop()?.name ? t('stop.planFrom', { name: stop()!.name }) : t('stop.planTitle')}
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><circle cx="12" cy="12" r="10" /><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" /></svg>
          <span>{t('stop.plan')}</span>
        </a>
        <a id="target-maps-link" href={mapsHref()} target="_blank" rel="noopener noreferrer" class="btn-target-action" title={t('stop.mapsTitle')}>
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 10c0 7-9 13-9 13s-9-6-9-13a9 9 0 0 1 18 0z" /><circle cx="12" cy="10" r="3" /></svg>
          <span>Google Maps</span>
        </a>
        <button
          type="button"
          class={['btn-target-action', { 'is-favorite': isFavorite() }]}
          id="btn-target-toggle-fav"
          aria-pressed={isFavorite() ? 'true' : 'false'}
          title={t(isFavorite() ? 'fav.targetIsFav' : 'fav.targetAdd')}
          aria-label={t('modal.favAddTitle')}
          onClick={() => {
            const s = stop();
            if (!id() || !s) return;
            favorites.toggleStop(id(), s.name || t('stopFeat.stopFallback', { id: id() }), [activeLine() || 'L1']);
          }}
        >
          <span id="target-fav-star">{isFavorite() ? '⭐' : '☆'}</span>
          <span id="target-fav-text">{t('fav.label')}</span>
        </button>
      </div>
    </div>
  );
}

