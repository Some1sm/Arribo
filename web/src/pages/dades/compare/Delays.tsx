/** The delays of the chosen lines: one row each, and their average by hour of the day. */
import { For, Show } from 'solid-js';
import type { ComparedLine, CompareResponse } from '../../../shared/api/compare';
import { t } from '../../../shared/i18n/runtime';
import type { LineColors } from '../common/colors';
import { LineBadge } from '../common/LineBadge';
import { TableScroll } from '../common/TableScroll';
import { num, serviceOrder } from '../common/text';
import { TierChip } from '../common/TierChip';
import { hoursAgo, partialText } from '../coverage/since';
import { delayClass, fmtMin, fmtRate } from '../operators/format';

/** Hours any of the lines has data for, from the start of the service day. */
export const hoursOf = (lines: readonly ComparedLine[]) =>
  [...new Set(lines.flatMap((l) => (l.byHour ?? []).map((h) => Number(h.hour))))].sort((a, b) => serviceOrder(a) - serviceOrder(b));

export function Delays(props: { data: CompareResponse; colors: LineColors }) {
  const max = () => props.data.onTimeMaxMins;
  const hours = () => hoursOf(props.data.lines);
  const badge = (l: ComparedLine) => <LineBadge code={l.line} agency={l.agencyId} colors={props.colors} />;
  const partial = () =>
    partialText([...new Map(props.data.lines.map((l) => [l.agencyId, { id: l.agencyId, name: l.operator }])).values()], hoursAgo(props.data.hours));
  const caption = () => t(props.data.hours > 48 ? 'cmp.captionWeek' : 'cmp.captionHours', { hours: props.data.hours });
  return (
    <>
      <TableScroll class="op-table-wrap" label={caption()}>
        <table class="op-table cmp-table">
          <caption>{caption()}</caption>
          <thead>
            <tr>
              <th scope="col">{t('dades.contrastColLine')}</th>
              <th scope="col">{t('ops.colAvgDelay')}</th>
              <th scope="col" title={t('cmp.medianTitle')}>{t('cmp.median')}</th>
              <th scope="col" title={t('cmp.p90Title')}>{t('cmp.p90')}</th>
              <th scope="col">{t('ops.colPunctuality')}</th>
              <th scope="col">{t('cmp.samples')}</th>
            </tr>
          </thead>
          <tbody>
            <For each={props.data.lines}>
              {(l) => (
                <tr data-cmp-row={`${l.agencyId}:${l.line}`}>
                  <th scope="row">
                    {badge(l)} <span class="cmp-line-operator">{l.operator}</span> <TierChip tier={l.tier} />
                  </th>
                  <Show when={l.samples} fallback={<td colspan="5" class="op-muted">{t('ops.noVisitsPeriod')}</td>}>
                    <td class={delayClass(l.avgDelay, max())}>{fmtMin(l.avgDelay)}</td>
                    <td>{fmtMin(l.medianDelay)}</td>
                    <td class={delayClass(l.p90Delay, max())}>{fmtMin(l.p90Delay)}</td>
                    <td>{fmtRate(l.onTimePct, l.samples)}</td>
                    <td>{num(l.samples)}</td>
                  </Show>
                </tr>
              )}
            </For>
          </tbody>
        </table>
      </TableScroll>
      <p class="op-muted cmp-note">{t('cmp.rule', { max: max() })}</p>
      <Show when={partial()}>
        <p class="op-muted cmp-note" data-cmp-partial>{partial()}</p>
      </Show>
      <Show when={hours().length > 1}>
        <TableScroll class="op-table-wrap" label={t('cmp.byHour')}>
          <table class="op-table cmp-hours">
            <caption>{t('cmp.byHour')}</caption>
            <thead>
              <tr>
                <th scope="col">{t('dades.contrastColLine')}</th>
                <For each={hours()}>{(h) => <th scope="col">{h}h</th>}</For>
              </tr>
            </thead>
            <tbody>
              <For each={props.data.lines.filter((l) => l.samples)}>
                {(l) => (
                  <tr>
                    <th scope="row">{badge(l)}</th>
                    <For each={hours()}>
                      {(h) => {
                        const at = l.byHour?.find((x) => Number(x.hour) === h);
                        return <td class={delayClass(at?.avgDelay, max())}>{at ? fmtMin(at.avgDelay).replace(' min', '') : '·'}</td>;
                      }}
                    </For>
                  </tr>
                )}
              </For>
            </tbody>
          </table>
        </TableScroll>
      </Show>
    </>
  );
}
