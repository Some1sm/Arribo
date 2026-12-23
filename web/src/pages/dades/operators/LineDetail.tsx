/** One line by hour of the day and by station. */
import { For, Show } from 'solid-js';
import type { LineDetail as Detail, Operator } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { codeOf } from '../common/colors';
import { ColumnChart, Legend, type Column } from '../common/Columns';
import { TableScroll } from '../common/TableScroll';
import { dec, serviceOrder } from '../common/text';
import type { OperatorsController } from './controller';
import { delayClass, fmtMin, fmtRate } from './format';
import { fewLast } from '../common/sample';
import { TrendBlock } from './TrendBlock';

/** In service-day order, from the first hour with data to the last: no gaps drawn for the night. */
export function hourColumns(rows: NonNullable<Detail['byHour']>, onTimeMax: number): Column[] {
  if (!rows.length) return [];
  const byHour = new Map(rows.map((r) => [Number(r.hour), r]));
  const ordered = rows.map((r) => serviceOrder(Number(r.hour)));
  const max = Math.max(2, ...rows.map((r) => Math.abs(Number(r.avgDelay) || 0)));
  const cols: Column[] = [];
  for (let k = Math.min(...ordered); k <= Math.max(...ordered); k++) {
    const hour = (k + 4) % 24;
    const r = byHour.get(hour);
    if (!r) {
      cols.push({ tone: 'none', h: 4, val: '—', label: `${hour}h`, tip: t('ops.hourNoData', { hour }) });
      continue;
    }
    const d = Number(r.avgDelay) || 0;
    cols.push({
      tone: d > onTimeMax ? 'bad' : d > 2 ? 'mid' : 'good',
      h: Math.max(6, (Math.abs(d) / max) * 100),
      val: `${d > 0 ? '+' : d < 0 ? '−' : ''}${dec(Math.abs(d))}m`,
      label: `${hour}h`,
      tip: t('ops.hourTooltip', { hour, avg: fmtMin(r.avgDelay), visits: r.visits ?? 0 }),
    });
  }
  return cols;
}

export function LineDetail(props: { controller: OperatorsController; operator: Operator; data: Detail }) {
  const d = () => props.data;
  const max = () => d().onTimeMaxMins || props.operator.onTimeMaxMins;
  const cols = () => hourColumns(d().byHour ?? [], d().onTimeMaxMins || 5);
  const caption = () => t('ops.byStationCaption', { order: d().stationOrder === 'line' ? t('ops.orderLine') : t('ops.orderDelay') });
  return (
    <Show when={d().visits} fallback={<p class="op-empty">{t('ops.lineEmpty', { line: codeOf(d().line, d().agencyId) })}</p>}>
      <div class="op-line-detail-head">
        <h5>
          <span class="line-badge" data-line={`${d().agencyId}:${d().line}`}>{codeOf(d().line, d().agencyId)}</span>{' '}
          {t('dades.contrastVisitsTip', { n: d().visits ?? 0 })}
        </h5>
        <button type="button" class="btn btn-ghost btn-sm" data-op-line-close onClick={() => props.controller.toggleLine(null)}>
          {t('ops.close')}
        </button>
      </div>
      <Show when={cols().length}>
        <div class="hourly-chart-header">
          <h5 class="hourly-chart-title">{t('ops.hourStripCaption')}</h5>
          <Legend
            items={[
              ['good', t('ops.hourBandGood')],
              ['mid', t('ops.hourBandMid', { max: d().onTimeMaxMins || 5 })],
              ['bad', t('ops.hourBandBad', { max: d().onTimeMaxMins || 5 })],
            ]}
          />
        </div>
        <ColumnChart cols={cols()} label={t('ops.hourStripCaption')} aria={t('ops.hourStripAria')} class="op-chart" />
      </Show>
      <Show when={props.operator.hasHistory !== false}>
        <TrendBlock controller={props.controller} agency={d().agencyId} line={d().line} />
      </Show>
      <TableScroll class="op-table-wrap" label={caption()}>
        <table class="op-table">
          <caption>{caption()}</caption>
          <thead>
            <tr>
              <th scope="col">{t('ops.colStation')}</th>
              <th scope="col">{t('ops.colAvgDelay')}</th>
              <th scope="col">{t('ops.colPunctuality')}</th>
              <th scope="col">{t('ops.colMax')}</th>
              <th scope="col">{t('dades.contrastColVisits')}</th>
            </tr>
          </thead>
          <tbody>
            <For each={d().stationOrder === 'line' ? d().stations : fewLast(d().stations ?? [], (s) => s.visits)}>
              {(s) => (
                <tr class={s.onProfile === false ? 'op-off-profile' : undefined}>
                  <th scope="row">{s.station}</th>
                  <td class={delayClass(s.avgDelay, max())}>{fmtMin(s.avgDelay)}</td>
                  <td>{fmtRate(s.onTimePct, s.visits)}</td>
                  <td>{fmtMin(s.maxDelay)}</td>
                  <td>{s.visits}</td>
                </tr>
              )}
            </For>
          </tbody>
        </table>
      </TableScroll>
    </Show>
  );
}
