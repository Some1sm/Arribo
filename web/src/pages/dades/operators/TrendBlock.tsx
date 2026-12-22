/** One operator's (or line's) daily punctuality over 30 or 90 days. */
import { For, Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { ColumnChart, Legend } from '../common/Columns';
import type { OperatorsController } from './controller';
import { trendView } from './trend';

export function TrendBlock(props: { controller: OperatorsController; agency: string; line?: string }) {
  const hit = () => props.controller.trend(props.agency, props.line);
  const data = () => {
    const d = hit().data;
    return d && d.firstDate && d.total ? d : null;
  };
  const view = () => {
    const d = data();
    return d ? trendView(d) : null;
  };
  const title = () => t('ops.trendTitle', { max: hit().data?.onTimeMaxMins ?? 5 });
  const message = () => (!hit().data ? t(hit().failed ? 'ops.loadError' : 'ops.loading') : t('ops.trendEmpty'));
  const pills = () => (
    <div class="op-trend-pills" role="group" aria-label={t('ops.trendPeriod')}>
      <For each={[30, 90]}>
        {(n) => (
          <button
            type="button"
            class={['pill', { 'is-active': props.controller.days() === n }]}
            aria-pressed={props.controller.days() === n ? 'true' : 'false'}
            data-op-trend-days={n}
            onClick={() => void props.controller.setTrendDays(n)}
          >
            {t('dades.gpsPeriodDays', { n })}
          </button>
        )}
      </For>
    </div>
  );

  return (
    <div class="op-trend-block" id={props.line ? `op-trend-line-${props.agency}` : `op-trend-${props.agency}`} data-line={props.line}>
      <div class="hourly-chart-header">
        <h5 class="hourly-chart-title">{title()}</h5>
        <Show
          when={view()}
          fallback={pills()}
        >
          <Legend
            items={[
              ['good', t('ops.trendBandGood')],
              ['mid', t('ops.trendBandMid')],
              ['bad', t('ops.trendBandBad')],
              ['none', t('dades.gpsNoDataShort')],
            ]}
          />
        </Show>
      </div>
      <Show when={view()} fallback={<p class="op-empty">{message()}</p>}>
        {(v) => (
          <>
            <div class="op-trend-sub">
              <p class="op-trend-summary">{v().summary}</p>
              {pills()}
            </div>
            <ColumnChart
              cols={v().cols}
              label={title()}
              aria={t('ops.trendAria', { summary: v().summary })}
              atEnd
              class={v().dense ? 'op-chart is-trend is-dense' : 'op-chart is-trend'}
            />
            <Show when={v().note}>
              <p class="op-muted op-trend-note">{v().note}</p>
            </Show>
          </>
        )}
      </Show>
    </div>
  );
}
