/** The stops a line does not call at for now: in their place on the lists when it is known, else after them. */
import { createMemo, For, Show } from 'solid-js';
import type { ClosedStop, LineData } from '../../../../shared/api/line';
import { t } from '../../../../shared/i18n/runtime';
import { listRowText, matchesInSchematic, rowId } from './stops';

const inDirection = (stop: ClosedStop, dirId: string) => !stop.dirId || dirId === 'both' || stop.dirId === dirId;

/** Those that come just before a stop. */
export const closedBefore = (data: LineData | undefined, dirId: string, id: string): ClosedStop[] =>
  (data?.closedStops ?? []).filter((c) => c.beforeId === id && inDirection(c, dirId));

const Use = (props: { stop: ClosedStop }) => (
  <Show when={props.stop.useStop}>{(use) => <span class="closed-stop-use">{t('closed.use', { name: use().name })}</span>}</Show>
);

export function ClosedRow(props: { stop: ClosedStop; dirId?: string; query: string }) {
  const id = createMemo(() => rowId(props.stop));
  const hidden = () => Boolean(props.query) && !listRowText(props.stop, 0, false).includes(props.query);
  return (
    <div class={['stop-row-item', 'cancelled-stop', { 'u-hidden': hidden() }]} data-stop-id={id()} data-stop-name={props.stop.name} data-dir-id={props.dirId || undefined}>
      <button type="button" class="stop-row-main stop-row-left" data-stop-id={id()} data-stop-name={props.stop.name} data-dir-id={props.dirId || undefined}>
        <span class="stop-seq-badge cancelled" aria-hidden="true">✕</span>
        <span class="stop-row-text">
          <span class="stop-row-name">
            <span class="stop-row-name-cancelled">{props.stop.name}</span>
            <span class="stop-status-badge cancelled">{t('stops.outOfService')}</span>
          </span>
          <Use stop={props.stop} />
        </span>
      </button>
    </div>
  );
}

/** In the diagram, without places for vehicles: none stops here. */
export function ClosedStation(props: { stop: ClosedStop; dirId: string; color: string; query: string; loose?: boolean }) {
  const id = createMemo(() => rowId(props.stop));
  const match = () => Boolean(props.query) && matchesInSchematic(props.stop, props.query);
  return (
    <div class={['schematic-stop-block', { 'schematic-match': match(), 'schematic-dimmed': Boolean(props.query) && !match() }]}>
      <div class="schematic-station-item" data-stop-id={id()} data-stop-name={props.stop.name} data-dir-id={props.dirId}>
        <div class="schematic-node-col" aria-hidden="true">
          <div class="schematic-node-circle cancelled-circle"><span class="schematic-node-num">✕</span></div>
        </div>
        <div class="schematic-content-col">
          <button type="button" class="schematic-station-btn" data-stop-id={id()} data-stop-name={props.stop.name} data-dir-id={props.dirId}>
            <span class="schematic-stop-name-row">
              <span class="schematic-stop-name is-cancelled">{props.stop.name}</span>
              <span class="schematic-cancelled-badge">{t('timeline.cancelledBadge')}</span>
            </span>
            <Use stop={props.stop} />
          </button>
        </div>
      </div>
      <Show when={!props.loose}>
        <div class="schematic-segment-row"><div class="schematic-segment-line" style={{ background: props.color }} /></div>
      </Show>
    </div>
  );
}

/** Those a notice closes and nobody says where they were in the line. */
export function LooseClosedStops(props: { data: LineData | undefined; query: string; diagram?: boolean }) {
  const list = createMemo(() => (props.data?.closedStops ?? []).filter((c) => !c.beforeId));
  return (
    <Show when={list().length}>
      <section class="closed-stops">
        <h4 class="closed-stops-title">{t('closed.title')}</h4>
        <p class="closed-stops-note">{t('closed.note')}</p>
        <For each={list()} keyed={false}>
          {(stop) => (
            <Show when={props.diagram} fallback={<ClosedRow stop={stop()} query={props.query} />}>
              <ClosedStation stop={stop()} dirId="" color="" query={props.query} loose />
            </Show>
          )}
        </For>
      </section>
    </Show>
  );
}
