/** The rows of a departures board (target card list, station board and stop dialog). */
import { createMemo, For, Show } from 'solid-js';
import { t } from '../../../../shared/i18n/runtime';
import { occupancyView } from '../../../../shared/occupancy';
import { formatCoordAttr } from '../../../../shared/coords';
import type { Vehicle } from '../../../../shared/api/line';
import { vehicleKey } from '../../../../shared/api/line';
import { focusVehicle } from '../../state/vehicleActions';
import { departureModel, platformChip, type BoardDeparture } from './departureModel';
import { isTracked } from './resolve';

export interface RowsProps {
  departures: readonly BoardDeparture[];
  /** The stop the board is for. */
  stopSeq?: number | null | undefined;
  stopId?: string | null | undefined;
  /** The open line, for the spoken label of a departure that names none. */
  lineId?: string | null | undefined;
  lineBadge?: boolean;
  /** Where each departure goes; only needed when both directions are mixed. */
  destinations: boolean;
  /** The vehicle a departure belongs to, if one is on the map. */
  resolve: (dep: BoardDeparture, index: number) => Vehicle | null;
}

export function DepartureRows(props: RowsProps) {
  return (
    <For each={props.departures} keyed={false}>
      {(dep, index) => <DepartureRow {...props} dep={dep()} index={index} />}
    </For>
  );
}

function DepartureRow(props: RowsProps & { dep: BoardDeparture; index: number }) {
  const model = createMemo(() => departureModel(props.dep, { index: props.index }));
  const platform = createMemo(() => platformChip(props.dep));
  const occ = createMemo(() => occupancyView(props.dep.unit));
  const bus = createMemo(() => (isTracked(props.dep) ? props.resolve(props.dep, props.index) : null));
  const link = createMemo(() => {
    const found = bus();
    const live = props.dep.isRealTime;
    const id = (found ? vehicleKey(found) : '') || (live ? props.dep.vehicleId || '' : '');
    const lat = formatCoordAttr(found?.lat ?? (live ? props.dep.busCoords?.lat : null));
    const lon = formatCoordAttr(found?.lon ?? (live ? props.dep.busCoords?.lon : null));
    return { id, lat, lon, active: Boolean(found && (id || (lat && lon))) };
  });
  const label = () => {
    const line = props.dep.lineId || props.lineId;
    const values = {
      prefix: line ? t('dep.linePrefix', { id: line }) : '',
      time: model().clock,
      dest: model().destination,
      eta: model().minutes ? `, ${model().minutes}` : '',
    };
    return link().active ? t('dep.ariaLocate', values) : t('dep.ariaPlain', values);
  };
  const locate = () => {
    const { id, lat, lon, active } = link();
    if (!active) return;
    focusVehicle({
      vehicleId: id,
      coords: lat && lon ? { lat: Number(lat), lon: Number(lon) } : null,
      stopSeq: props.stopSeq,
      stopId: props.stopId,
      index: props.index,
    });
  };

  return (
    <div
      class={['departure-item', { 'highlight-next': props.index === 0 && !props.dep.notSeen, 'clickable-bus-dep': link().active }]}
      data-vehicle-id={link().id}
      data-bus-lat={link().lat}
      data-bus-lon={link().lon}
      data-stop-seq={String(props.stopSeq || '')}
      data-stop-id={props.stopId || ''}
      data-dep-index={String(props.index)}
      tabindex={link().active ? '0' : undefined}
      role={link().active ? 'button' : 'group'}
      aria-label={label()}
      title={link().active ? t('dep.locateTitle') : ''}
      onClick={(e) => {
        e.preventDefault();
        locate();
      }}
      onKeyDown={(e) => {
        if ((e.key !== 'Enter' && e.key !== ' ') || !link().active) return;
        e.preventDefault();
        locate();
      }}
    >
      <div class="dep-time-group">
        <div class="dep-time-row">
          <span class="dep-clock">{model().clock}</span>
          <Show when={model().regulating}>{(r) => <span class="dep-regulating-pill" title={r().title}>{r().text}</span>}</Show>
          <Show when={model().official}>{(o) => <span class="dep-sched-pill" title={o().title}>{o().text}</span>}</Show>
          <Show when={model().tag}>
            {(tag) => <span class="dep-tag-sub">{tag().text}</span>}
          </Show>
          <Show when={platform()}>{(p) => <span class={p().class} title={p().title}>{p().text}</span>}</Show>
          <Show when={props.dep.replacementBus}><span class="replacement-bus">{t('bus.insteadOfTrain')}</span></Show>
          <Show when={props.dep.mayNotRun}><span class="replacement-bus">{t('service.mayNotRun')}</span></Show>
          <Show when={props.dep.accessible === true}>
            <span class="dep-accessible" title={t('dep.accessibleTitle')} aria-label={t('dep.accessibleTitle')}>♿ {t('dep.accessible')}</span>
          </Show>
          <Show when={occ()}>
            {(o) => <span class={`occ-chip ${o().className}`} title={o().title}>{o().shortText}</span>}
          </Show>
          <Show when={model().turnaround}>{(late) => <span class="dep-turnaround-late" title={late().title}>{late().text}</span>}</Show>
          <Show when={model().usual}>{(late) => <span class="dep-usual-late" title={late().title}>{late().text}</span>}</Show>
        </div>
        <Show when={props.destinations}>
          <div class="dep-dest" title={`${t('dep.towards')} ${model().destination}`}>
            <Show when={props.lineBadge && props.dep.lineId}><span class="line-badge-sm">{props.dep.lineId}</span></Show>
            {' '}{t('dep.towards')} <strong>{model().destination}</strong>
          </div>
        </Show>
        <div class="dep-time-sub" title={model().noteTitle}>
          <span>
            {model().note.text}
            <Show when={model().note.strong}><strong class="sched-strong">{model().note.strong}</strong></Show>
          </span>
        </div>
      </div>
      <div class="dep-status">
        <span class={model().minutesClass}>{model().minutes}</span>
        <span class={`dep-delay-pill ${model().pill.class}`} title={model().pill.title}>{model().pill.text}</span>
        <Show when={link().active}>
          <span class="dep-map-cta">
            <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><circle cx="12" cy="12" r="10" /><polygon points="12 8 8 12 12 16 12 8" /></svg>
            {' '}{t('dep.viewMap')}
          </span>
        </Show>
      </div>
    </div>
  );
}
