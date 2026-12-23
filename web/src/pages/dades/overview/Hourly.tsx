/** Delay by hour of the day, and the three worst hours with their stops. */
import { For, Show } from 'solid-js';
import type { HourBucket, NetworkOperator, PeakHour } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { codeOf } from '../common/colors';
import { ColumnChart, Legend } from '../common/Columns';
import { TableScroll } from '../common/TableScroll';
import { num, signedMin } from '../common/text';
import type { ReportModel } from '../report/model';
import { busColumns, busSummary, hourDelay, operatorColumns, serviceHours } from './hourly';
import { enough } from '../common/sample';

const hasVisits = (o: NetworkOperator) => (o.hourlyDelays ?? []).some((h) => (h.visitCount ?? 0) > 0);

function BusChart(props: { hours: readonly HourBucket[] }) {
  const summary = () => busSummary(props.hours, locale());
  const delayText = (h: HourBucket) => (hourDelay(h) === null ? '—' : signedMin(hourDelay(h), ' min', { dec: true }));
  return (
    <figure class="hourly-chart-figure">
      <ColumnChart cols={busColumns(props.hours)} label={t('dades.hourlyChartTitle')} aria={summary()} />
      <figcaption class="sr-only">{summary()}</figcaption>
      <details class="hourly-chart-data-details">
        <summary class="hourly-chart-data-summary">{t('dades.hourlyTableToggle')}</summary>
        <TableScroll label={t('dades.hourlyChartTitle')}>
          <table class="observatori-table hourly-chart-data-table">
            <caption class="sr-only">{t('dades.hourlyChartTitle')}</caption>
            <thead>
              <tr>
                <th scope="col">{t('dades.modalColHour')}</th>
                <th scope="col">{t('dades.peakAvgDelay')}</th>
                <th scope="col">{t('dades.peakAffected')}</th>
                <th scope="col">{t('dades.peakTrips')}</th>
              </tr>
            </thead>
            <tbody>
              <For each={props.hours}>
                {(h) => (
                  <tr>
                    <th scope="row">{h.timeWindow || `${h.hour}:00`}</th>
                    <td>{delayText(h)}</td>
                    <td>{hourDelay(h) === null || !enough(h.sampleCount) ? '—' : `${h.latePercentage ?? 0}%`}</td>
                    <td>{num(h.sampleCount)}</td>
                  </tr>
                )}
              </For>
            </tbody>
          </table>
        </TableScroll>
      </details>
    </figure>
  );
}

function PeakCard(props: { peak: PeakHour; rank: number }) {
  const p = () => props.peak;
  return (
    <div class="peak-hour-card">
      <div class="peak-hour-header">
        <div class="peak-hour-time">
          <span>{p().timeWindow}</span>
          <span class="peak-hour-rank">#{props.rank}</span>
        </div>
      </div>
      <div class="peak-hour-metrics">
        <div class="peak-hour-stat">
          <span class="stat-label">{t('dades.peakAvgDelay')}</span>
          <strong class={['stat-val', p().avgDelay >= (p().severeFrom ?? 3) ? 'severe' : 'warning']}>{signedMin(p().avgDelay, ' min', { dec: true })}</strong>
        </div>
        <div class="peak-hour-stat">
          <span class="stat-label">{t('dades.peakAffected')}</span>
          <strong class="stat-val">{enough(p().sampleCount) ? `${p().latePercentage}%` : '—'}</strong>
        </div>
        <div class="peak-hour-stat">
          <span class="stat-label">{t('dades.peakTrips')}</span>
          <strong class="stat-val">{num(p().sampleCount)}</strong>
        </div>
      </div>
      <Show when={p().worstStopsDuringHour?.length}>
        <div class="peak-hour-bottlenecks">
          <span class="bottlenecks-title">{t('dades.peakBottlenecks')}</span>
          <div class="bottlenecks-list">
            <For each={p().worstStopsDuringHour}>
              {(s) => (
                <div class="bottleneck-item">
                  <span class="bottleneck-stop" title={s.stopName}>{s.stopName}</span>
                  <span class="bottleneck-line" data-line={s.agencyId && s.agencyId !== 'mataro' ? `${s.agencyId}:${s.lineCode}` : undefined}>{codeOf(s.lineCode, s.agencyId)}</span>
                  <span class="bottleneck-delay">{signedMin(s.avgDelay, 'm', { dec: true })}</span>
                </div>
              )}
            </For>
          </div>
        </div>
      </Show>
    </div>
  );
}

export function Hourly(props: { model: ReportModel; chosen: string; onChoose: (id: string) => void }) {
  const report = () => props.model.report;
  const hourly = () => report().hourlyDelays ?? [];
  const peaks = () => report().peakHours ?? [];
  const railOp = () => {
    const r = report();
    return 'railOp' in r ? r.railOp : undefined;
  };
  // Scope "Tot": the chart can show another operator's hours.
  const netOp = () =>
    props.model.isAllScope && props.chosen !== 'mataro'
      ? props.model.netOps.find((o) => o.agencyId === props.chosen && hasVisits(o))
      : undefined;
  const chartOp = () => railOp() || netOp();
  const options = () => [
    { id: 'mataro', label: 'Mataró Bus' },
    ...props.model.netOps.filter(hasVisits).map((o) => ({ id: o.agencyId, label: o.shortName || o.agency })),
  ];
  const select = () => (
    <Show when={props.model.isAllScope}>
      <select
        id="dades-hourly-op-select"
        class="dades-hourly-select"
        aria-label={t('dades.hourlySelectAria')}
        onChange={(e) => props.onChoose(e.currentTarget.value || 'mataro')}
      >
        <For each={options()} keyed={(o) => o.id}>
          {(o) => (
            <option value={o().id} selected={o().id === (netOp()?.agencyId ?? 'mataro')}>{o().label}</option>
          )}
        </For>
      </select>
    </Show>
  );
  const operatorChart = (op: () => NetworkOperator) => {
    const cols = () => operatorColumns(op());
    const max = () => op().onTimeMaxMins || 5;
    return (
      <Show when={cols().length}>
        <div class="hourly-chart-header">
          <div class="dades-hourly-controls">
            <h3 class="hourly-chart-title"><span>{t('dades.hourlyTitle')}</span></h3>
            {select()}
          </div>
          <Legend
            items={[
              ['good', t('ops.hourBandGood')],
              ['mid', t('ops.hourBandMid', { max: max() })],
              ['bad', t('ops.hourBandBad', { max: max() })],
            ]}
          />
        </div>
        <ColumnChart cols={cols()} label={t('dades.hourlyTitle')} aria={t('dades.hourlyTitle')} class="op-chart" />
      </Show>
    );
  };

  return (
    <Show when={railOp() || netOp() || hourly().length || peaks().length}>
      <div class="hourly-delays-section">
        <Show
          when={chartOp()}
          fallback={
            <>
              <div class="hourly-chart-header">
                <div class="dades-hourly-controls">
                  <h3 class="hourly-chart-title">
                    <span>{props.model.isAllScope ? t('dades.hourlyTitleOp', { op: 'Mataró Bus' }) : t('dades.hourlyTitle')}</span>
                  </h3>
                  {select()}
                </div>
                <Legend
                  items={[
                    ['good', t('dades.hourlyLegendOnTime')],
                    ['mid', t('dades.hourlyLegendMod')],
                    ['bad', t('dades.hourlyLegendCrit')],
                  ]}
                />
              </div>
              <BusChart hours={serviceHours(hourly())} />
            </>
          }
        >
          {(op) => operatorChart(op)}
        </Show>
        <Show when={!props.model.isAllScope && peaks().length}>
          <div class="peak-hours-heading">{t('dades.peakHoursHeading')}</div>
          <div class="peak-hours-grid peak-hours-grid-tight">
            <For each={peaks().slice(0, 3)}>{(peak, i) => <PeakCard peak={peak} rank={i() + 1} />}</For>
          </div>
        </Show>
      </div>
    </Show>
  );
}
