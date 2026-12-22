/** One row per stop visit of the run, under a header row for each of its trips. */
import { createEffect, createMemo, For, Show, untrack } from 'solid-js';
import type { Episode, RunStop, RunTrip } from '../../../../shared/api/gaps';
import { t } from '../../../../shared/i18n/runtime';
import { TableScroll } from '../../common/TableScroll';
import { hhmm, runOf, sampleRows, signed } from './model';

function TripHeader(props: { trip: RunTrip; order: number }) {
  const trip = () => props.trip;
  const backward = () => trip().phantomKind === 'backward';
  const delays = () =>
    trip().firstDelay === trip().lastDelay
      ? `${signed(trip().firstDelay ?? 0)} min`
      : `${signed(trip().firstDelay ?? 0)} → ${signed(trip().lastDelay ?? 0)} min`;
  const joined = () => {
    const j = trip().joinedMidRoute;
    if (!j) return '';
    return t('dades.invTripJoined', { n: j.skippedCount, span: j.firstSkipped ? ` (${j.firstSkipped} → ${j.lastSkipped})` : '' });
  };
  return (
    <tr class={['drilldown-trip-row', { 'is-deadhead': trip().isDeadhead, 'is-clicked-trip': trip().isClickedTrip }]}>
      <th colspan="5" scope="colgroup">
        <Show
          when={!trip().isDeadhead}
          fallback={
            <>
              <span class="drilldown-trip-name">{backward() ? t('dades.invBackwardTitle') : t('dades.invDeadheadTitle')}</span>{' '}
              <span class="drilldown-trip-meta">{hhmm(trip().fromTime)}–{hhmm(trip().toTime)}</span>{' '}
              <span class="drilldown-trip-join">{backward() ? t('dades.invTripBackwardDesc') : t('dades.invTripDeadheadDesc')}</span>
            </>
          }
        >
          <span class="drilldown-trip-name">
            {props.order > 0 ? t('dades.invTripNew') : t('dades.invTripFirst')}
            {trip().towards ? t('dades.invTripTowards', { dest: trip().towards! }) : ''}
          </span>{' '}
          <span class="drilldown-trip-meta">
            {hhmm(trip().fromTime)}–{hhmm(trip().toTime)} · {delays()}
          </span>{' '}
          <Show when={joined()}>
            <span class="drilldown-trip-join">{joined()}</span>
          </Show>
        </Show>
      </th>
    </tr>
  );
}

function SampleRow(props: { row: RunStop }) {
  const s = () => props.row;
  const delayClass = () => (s().phantom ? 'is-phantom' : s().delayMins >= 20 ? 'is-high' : s().delayMins >= 5 ? 'is-mid' : 'is-low');
  const times = () =>
    s().scheduledTime && s().actualTime
      ? `${hhmm(s().scheduledTime)} → ${hhmm(s().actualTime)}${s().timesProvenance === 'derived_timetable_backfill' ? ' ≈' : ''}`
      : '—';
  return (
    <tr class={[{ 'is-clicked': s().isClicked, 'is-phantom': s().phantom, 'is-origin-start': s().originStart }]}>
      <td
        class="drilldown-cell-time"
        title={s().lastTime && s().lastTime !== s().time ? t('dades.invFirstRegTip', { time: hhmm(s().time) }) : undefined}
      >
        {hhmm(s().lastTime || s().time)}
      </td>
      <td class="drilldown-cell-delay">
        <span class={['drilldown-delay', delayClass()]}>{signed(s().delayMins)} min</span>
        <Show when={s().delayGrowth}>
          {' '}
          <span class="drilldown-growth" title={t('dades.invGrowthTip', { n: s().delayGrowth! })}>▲{s().delayGrowth}</span>
        </Show>
      </td>
      <td class="drilldown-cell-stop">
        {s().stopName || '—'}
        <Show when={s().isClicked}>
          {' '}
          <span class="drilldown-clicked-tag">{t('dades.invTagClicked')}</span>
        </Show>
        <Show when={s().originStart}>
          {' '}
          <span class="drilldown-origin-tag">{t('dades.invTagOrigin')}</span>
        </Show>
      </td>
      <td class="drilldown-cell-times">{times()}</td>
      <td class="drilldown-cell-src">{s().isRealTime ? t('dades.viewSignalCompact') : t('dades.sigEst')}</td>
    </tr>
  );
}

/** Scrolls the table's own region so that `row` (with its trip header) sits under the column header. */
function scrollToRow(scroller: HTMLElement, row: HTMLElement) {
  const head = scroller.querySelector<HTMLElement>('thead tr');
  scroller.scrollTop = Math.max(0, row.offsetTop - (head?.offsetHeight ?? 0));
}

export function Samples(props: { episode: Episode; jumpRef: (jump: () => void) => void }) {
  let scroller: HTMLDivElement | undefined;
  const rows = createMemo(() => sampleRows(props.episode));
  const trips = createMemo(() => new Map((runOf(props.episode)?.trips ?? []).map((trip, order) => [trip.startIndex, { trip, order }])));

  // Handed up once: the button that uses it lives in the notes above.
  untrack(() => props.jumpRef)(() => {
    let row = scroller?.querySelector<HTMLElement>('tr.is-origin-start') ?? scroller?.querySelector<HTMLElement>('tbody tr');
    const before = row?.previousElementSibling;
    if (before?.classList.contains('drilldown-trip-row')) row = before as HTMLElement;
    if (scroller && row) scrollToRow(scroller, row);
  });

  // The clicked trip is what the reader sees first.
  createEffect(rows, () => {
    const anchor = scroller?.querySelector<HTMLElement>('tr.is-clicked-trip') ?? scroller?.querySelector<HTMLElement>('tr.is-clicked');
    if (scroller && anchor) scrollToRow(scroller, anchor);
  });

  return (
    <TableScroll label={t('dades.invPanelTitle')} class="drilldown-table-scroll" ref={(el) => (scroller = el)}>
      <table class="drilldown-samples-table">
        <caption class="sr-only">{t('dades.invPanelTitle')}</caption>
        <thead>
          <tr>
            <th scope="col">{t('dades.invColPass')}</th>
            <th scope="col">{t('dades.invColDelay')}</th>
            <th scope="col">{t('dades.invColStop')}</th>
            <th scope="col">{t('dades.invColTimes')}</th>
            <th scope="col">{t('dades.invColSignal')}</th>
          </tr>
        </thead>
        <tbody>
          <Show
            when={rows().length}
            fallback={
              <tr>
                <td colspan="5" class="u-text-muted">{t('dades.invNoRows')}</td>
              </tr>
            }
          >
            <For each={rows()}>
              {(row, index) => (
                <>
                  <Show when={trips().get(index())}>{(entry) => <TripHeader trip={entry().trip} order={entry().order} />}</Show>
                  <SampleRow row={row} />
                </>
              )}
            </For>
          </Show>
        </tbody>
      </table>
    </TableScroll>
  );
}
