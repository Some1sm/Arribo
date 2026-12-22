/** The nearby-stops section of the home page (#landing-nearby-section). */
import { createEffect, createMemo, For, Match, Show, Switch } from 'solid-js';
import type { NearbyLine, NearbyStop } from '../api/places';
import { contrastInk } from '../colors';
import { t } from '../i18n/runtime';
import { formatZoneRadius, zoneName, type Nearby, type NearbyState } from './nearby';

export interface NearbySectionProps {
  nearby: Nearby;
  onChangeZone: () => void;
  onLine: (lineId: string) => void;
  onStop: (stopId: string, stopName: string, lineId: string | undefined) => void;
}

const lineId = (l: NearbyLine) => l.id || l.code || '';

function LinePill(props: { line: NearbyLine; onLine: (id: string) => void }) {
  const fg = () => (props.line.color ? contrastInk(props.line.color, props.line.textColor) : 'var(--on-action)');
  return (
    <button type="button" class="line-badge-sm nearby-line-jump" data-nearby-line-id={lineId(props.line)}
      style={{ background: props.line.color || 'var(--action)', color: fg() }}
      onClick={(e) => {
        e.stopPropagation();
        props.onLine(lineId(props.line));
      }}>
      {props.line.code || props.line.id}
    </button>
  );
}

function StopCard(props: { stop: NearbyStop; onLine: (id: string) => void; onStop: NearbySectionProps['onStop'] }) {
  const open = () => props.onStop(props.stop.id, props.stop.name, props.stop.lineId);
  const distance = () => props.stop.distanceMeters >= 1000
    ? `${(props.stop.distanceMeters / 1000).toFixed(1)} km`
    : `${props.stop.distanceMeters} m`;
  const minutes = (m: number) => (m <= 0 ? t('common.now') : m === 1 ? '1 min' : `${m} min`);
  return (
    <div class="landing-nearby-card" data-stop-id={props.stop.id} data-stop-name={props.stop.name} data-line-id={props.stop.lineId} onClick={open}>
      <div class="landing-nearby-card-header">
        <button type="button" class="landing-nearby-card-main" data-stop-id={props.stop.id} data-stop-name={props.stop.name} data-line-id={props.stop.lineId}>
          <span class="landing-nearby-title">{props.stop.name}</span>
          <span class="landing-nearby-code">
            <Show when={props.stop.agency}><span class="nearby-agency-tag">{props.stop.agency}</span></Show>
            <span>{t('stopFeat.code', { code: props.stop.code || props.stop.id })}</span>
          </span>
        </button>
        <span class="nearby-dist-badge">🚶 {distance()} • {props.stop.walkingMinutes} min</span>
      </div>
      <div class="landing-nearby-lines">
        <Show when={props.stop.lines?.length} fallback={<span class="line-badge-sm line-badge-sm--default">Bus</span>}>
          <For each={props.stop.lines ?? []}>{(l) => <LinePill line={l} onLine={props.onLine} />}</For>
        </Show>
      </div>
      <div class="landing-fav-arrivals">
        <Show when={props.stop.departures?.length} fallback={<div class="u-text-xs u-text-muted">{t('stopFeat.clickFull')}</div>}>
          <For each={props.stop.departures ?? []}>
            {(d) => (
              <div class="landing-fav-arrival-pill">
                <span>
                  <strong>{d.lineId ? `L${String(d.lineId).replace(/^L/i, '')}` : 'Bus'}</strong>{' '}
                  {t('stopFeat.towards')} {(d.destination || t('common.destination')).replace(/^Cap a\s+/i, '')}
                </span>
                <strong class={d.minutesAway != null && d.minutesAway <= 3 ? 'u-text-live' : 'u-text-primary'}>
                  {d.minutesAway != null ? minutes(d.minutesAway) : d.departureTime || '--:--'}
                </strong>
              </div>
            )}
          </For>
        </Show>
      </div>
    </div>
  );
}

export function NearbySection(props: NearbySectionProps) {
  let section!: HTMLElement;
  const open = createMemo(() => {
    const s = props.nearby.state();
    return s.status === 'closed' ? null : s;
  });
  const stops = createMemo(() => {
    const s = props.nearby.state();
    return s.status === 'stops' ? s.stops : [];
  });
  const areaLines = createMemo(() => {
    const byId = new Map<string, NearbyLine>();
    for (const stop of stops()) for (const l of stop.lines ?? []) if (!byId.has(lineId(l))) byId.set(lineId(l), l);
    return [...byId.values()];
  });
  const radius = () => formatZoneRadius((open() as Exclude<NearbyState, { status: 'closed' }> | null)?.radius);

  createEffect(
    () => props.nearby.state().status === 'loading',
    (loading) => {
      if (loading) section.scrollIntoView?.({ behavior: 'smooth', block: 'start' });
    },
  );

  return (
    <section ref={section} class={['landing-nearby-section', { 'u-hidden': !open() }]} id="landing-nearby-section"
      style={open() ? { display: 'block' } : undefined} aria-label={t('index.nearbySectionAria')}>
      <div class="landing-group-header">
        <h2>
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M20 10c0 6-8 12-8 12s-8-6-8-12a8 8 0 0 1 16 0Z" /><circle cx="12" cy="10" r="3" /></svg>
          <span>
            <span>{t('landing.nearbyHeading')}</span> (<span id="nearby-zone-title">
              {open() ? `${zoneName(open()!)} · ${radius()}` : ''}
            </span>)
          </span>
        </h2>
        <div class="u-flex-center u-gap-sm">
          <button type="button" class="btn-nearby-change-zone" id="btn-nearby-change-zone" onClick={() => props.onChangeZone()}>{t('landing.changeZone')}</button>
          <button type="button" class="btn-nearby-close" id="btn-nearby-close" title={t('landing.nearbyClose')} onClick={() => props.nearby.close()}>×</button>
        </div>
      </div>
      <div class="landing-nearby-grid" id="landing-nearby-grid">
        <Switch>
          <Match when={open()?.status === 'loading'}>
            <div class="u-grid-span-full u-state-box">
              <span class="loading-spinner-inline loading-spinner-inline--md" />
              <div>{t('stopFeat.loadingNearby')}</div>
            </div>
          </Match>
          <Match when={open()?.status === 'empty'}>
            <div class="nearby-empty-card">
              <div class="nearby-empty-icon">🚏</div>
              <div class="nearby-empty-title">{t('stopFeat.noneNearbyTitle', { r: radius() })}</div>
              <div class="nearby-empty-hint">{t('stopFeat.noneNearbyHint')}</div>
            </div>
          </Match>
          <Match when={open()?.status === 'error'}>
            <div class="nearby-error-msg">{t('stopFeat.nearbyError')}</div>
          </Match>
          <Match when={open()?.status === 'stops'}>
            <Show when={areaLines().length}>
              <div class="nearby-lines-summary">
                <span class="nearby-lines-summary-label">{t('zones.linesInArea', { n: areaLines().length })}</span>
                <div class="nearby-lines-summary-pills">
                  <For each={areaLines()}>{(l) => <LinePill line={l} onLine={props.onLine} />}</For>
                </div>
              </div>
            </Show>
            <For each={stops()}>{(stop) => <StopCard stop={stop} onLine={props.onLine} onStop={props.onStop} />}</For>
          </Match>
        </Switch>
      </div>
    </section>
  );
}
