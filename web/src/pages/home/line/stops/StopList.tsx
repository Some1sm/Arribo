/** The stops as a plain list, in one block per direction when both are shown. */
import { createMemo, For, Show } from 'solid-js';
import { stopId, type LineStop } from '../../../../shared/api/line';
import { t } from '../../../../shared/i18n/runtime';
import { inspectStop } from '../../state/dialogs';
import { lineView, savedTargetStopId } from '../../state/line';
import { setDirection } from '../../state/route';
import { scrollToSection } from './Schematic';
import { closedBefore, ClosedRow, LooseClosedStops } from './ClosedStops';
import { bothDirections, isTargetStop, listRowText, restriction, rowId } from './stops';
import { held } from '../../../../shared/ui/held';

export function StopList(props: { shown: boolean; query: string }) {
  const groups = createMemo(() => {
    const view = lineView();
    return view ? bothDirections(view.data, view.direction) : null;
  });
  const both = held(groups);
  const single = createMemo(() => (groups() ? [] : lineView()?.data.stops ?? []));
  const visible = (stop: LineStop, i: number) =>
    !props.query || listRowText(stop, i + 1, isTargetStop(stop, savedTargetStopId())).includes(props.query);

  function click(event: MouseEvent): void {
    const target = event.target as Element;
    const filter = target.closest<HTMLElement>('.btn-select-dir-view');
    if (filter) return setDirection(filter.dataset['dirId'] ?? '');
    if (target.closest('.btn-dir-jump')) return scrollToSection(event);
    const row = target.closest<HTMLElement>('.stop-row-item');
    const id = row?.dataset['stopId'];
    if (id) inspectStop({ id, name: row.dataset['stopName'], direction: row.dataset['dirId'] ?? null });
  }

  return (
    <div class="stops-list-scroll" id="stops-list-scroll" style={{ display: props.shown ? 'block' : 'none' }} onClick={click}>
      <Show
        when={groups()}
        fallback={
          <For each={single()} keyed={false}>
            {(stop, i) => (
              <>
                <ClosedHere stop={stop()} dirId={String(lineView()?.data.direction ?? '')} query={props.query} />
                <Row stop={stop()} index={i} hidden={!visible(stop(), i)} />
              </>
            )}
          </For>
        }
      >
        <div class="stops-directions-nav" id="stops-directions-nav">
          <span class="stops-nav-label">{t('timeline.goTo')}</span>
          <div class="stops-nav-buttons">
            <For each={both()} keyed={false}>
              {(group, i) => (
                <button type="button" class="btn-dir-jump" data-dir-target={`stops-group-${group().dirId}`} title={t('timeline.jumpTitle', { name: group().name })}>
                  <span>{`${i === 0 ? '➔' : '⬅'} ${group().name}`}</span>
                  <span class="btn-dir-jump-badge">{group().stops.length}</span>
                </button>
              )}
            </For>
          </div>
        </div>
        <For each={both()} keyed={false}>
          {(group, i) => (
            <div
              class="stops-dir-section" id={`stops-group-${group().dirId}`} data-dir-id={group().dirId}
              style={{ display: group().stops.some(visible) || !props.query ? undefined : 'none' }}
            >
              <div class="stops-dir-header">
                <div class="stops-dir-header-info">
                  <div class="stops-dir-header-title-row">
                    <span class="stops-dir-icon">{i === 0 ? '➔' : '⬅'}</span>
                    <strong class="stops-dir-name">{group().name}</strong>
                    <span class="stops-dir-count-pill">{t(group().stops.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: group().stops.length })}</span>
                  </div>
                </div>
                <button type="button" class="btn-select-dir-view" data-dir-id={group().dirId} title={t('stops.filterDirTitle')}>
                  <span>{t('stops.filterDir')}</span>
                  <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6" /></svg>
                </button>
              </div>
              <div class="stops-dir-items-list">
                <For each={group().stops} keyed={false}>
                  {(stop, n) => (
                    <>
                      <ClosedHere stop={stop()} dirId={group().dirId} query={props.query} />
                      <Row stop={stop()} index={n} dirId={group().dirId} hidden={!visible(stop(), n)} />
                    </>
                  )}
                </For>
              </div>
            </div>
          )}
        </For>
      </Show>
      <LooseClosedStops data={lineView()?.data} query={props.query} />
    </div>
  );
}

const ClosedHere = (props: { stop: LineStop; dirId: string; query: string }) => (
  <For each={closedBefore(lineView()?.data, props.dirId, stopId(props.stop))} keyed={false}>
    {(closed) => <ClosedRow stop={closed()} dirId={props.dirId} query={props.query} />}
  </For>
);

function Row(props: { stop: LineStop; index: number; dirId?: string; hidden: boolean }) {
  const id = createMemo(() => rowId(props.stop));
  const target = createMemo(() => isTargetStop(props.stop, savedTargetStopId()));
  const cancelled = () => Boolean(props.stop.isCancelled);
  const limit = () => restriction(props.stop);
  return (
    <div
      class={['stop-row-item', { 'target-stop': target(), 'cancelled-stop': cancelled() }]}
      data-stop-id={id()} data-stop-name={props.stop.name} data-dir-id={props.dirId || undefined}
      style={{ display: props.hidden ? 'none' : undefined }}
    >
      <button type="button" class="stop-row-main stop-row-left" data-stop-id={id()} data-stop-name={props.stop.name} data-dir-id={props.dirId || undefined}>
        <span class={['stop-seq-badge', { cancelled: cancelled() }]}>{`#${props.index + 1}`}</span>
        <span class="stop-row-text">
          <span class="stop-row-name">
            <span class={{ 'stop-row-name-cancelled': cancelled() }}>{props.stop.name}</span>
            {target() ? '⭐' : ''}
            <Show when={cancelled()}>
              <span class="stop-status-badge cancelled">{t(props.stop['divertedBy'] ? 'stops.diverted' : 'stops.outOfService')}</span>
            </Show>
            <Show when={limit()}>
              <span class={['stop-restriction-badge', limit() === 'alight' ? 'is-alight-only' : 'is-board-only']}>
                {t(limit() === 'alight' ? 'stop.alightOnly' : 'stop.boardOnly')}
              </span>
            </Show>
          </span>
          <span class="stop-row-zone">
            {props.stop.zone || t('stop.fallbackName')}
            <Show when={props.stop.code}><span class="nerd-only">{` • ${t('stops.code', { code: props.stop.code! })}`}</span></Show>
          </span>
        </span>
      </button>
      <button type="button" class="btn-icon btn-inspect-stop btn-inspect-stop--sm" title={t('stops.viewArrivals')} aria-label={t('stops.viewArrivals')} data-stop-id={id()} data-stop-name={props.stop.name}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="9 18 15 12 9 6" /></svg>
      </button>
    </div>
  );
}
