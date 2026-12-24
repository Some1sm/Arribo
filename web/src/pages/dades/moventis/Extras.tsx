/** Moventis only: how late its predictions say, day by day, and the lines followed. */
import { Show } from 'solid-js';
import { MoventisLines } from './Lines';
import type { Moventis } from '../../../shared/api/analytics';
import { catalanDay } from '../../../shared/catalanTime';
import { locale, t } from '../../../shared/i18n/runtime';
import { BucketBar, bucketParts } from '../common/BucketBar';
import { ColumnChart, type Column } from '../common/Columns';
import { dec } from '../common/text';
import { enough } from '../common/sample';

const onMax = (m: Moventis | null) => Number(m?.delays?.summary?.onTimeMaxMins) || 3;

export function dailyColumns(daily: ReadonlyArray<{ date?: string | undefined; onTimePct?: unknown; avgDelayMins?: unknown; observations?: number }>, today: string): Column[] {
  const fmtDay = (iso: string) => new Date(`${iso}T12:00:00Z`).toLocaleDateString(locale(), { day: 'numeric', month: 'short', timeZone: 'UTC' });
  return daily.map((r) => {
    const pct = Number(r.onTimePct) || 0;
    const date = new Date(`${r.date}T12:00:00Z`);
    if (!enough(r.observations ?? 0)) {
      const label = r.date === today ? t('ops.trendToday') : `${date.getUTCDate()}/${date.getUTCMonth() + 1}`;
      return { tone: 'none', h: 4, val: '—', label, tip: `${fmtDay(r.date ?? '')}: ${t('dades.fewData', { n: r.observations ?? 0 })}` };
    }
    const avg = `${Number(r.avgDelayMins) > 0 ? '+' : ''}${dec(Number(r.avgDelayMins || 0).toFixed(1))} min`;
    return {
      tone: pct >= 85 ? 'good' : pct >= 65 ? 'mid' : 'bad',
      h: Math.round(Math.max(6, pct)),
      val: `${Math.round(pct)}%`,
      label: r.date === today ? t('ops.trendToday') : `${date.getUTCDate()}/${date.getUTCMonth() + 1}`,
      tip: t('ops.trendTooltip', { day: fmtDay(r.date ?? ''), pct: `${dec(pct.toFixed(1))}%`, avg, visits: r.observations ?? 0 }),
    };
  });
}

function Distribution(props: { data: Moventis | null }) {
  const buckets = () => props.data?.delays?.summary?.buckets;
  const daily = () => props.data?.delays?.daily ?? [];
  const title = () => t('dades.movDailyTitle', { max: onMax(props.data) });
  return (
    <Show when={bucketParts(buckets(), onMax(props.data)).total > 0 || daily().length}>
      <div class="observatori-table-container dades-mov-section">
        <div class="observatori-table-header-row">
          <h3 class="observatori-table-title"><span>{t('dades.movDistTitle')}</span></h3>
        </div>
        <div class="dades-mov-dist-body">
          <BucketBar buckets={buckets()} onTimeMax={onMax(props.data)} />
          <Show when={daily().length}>
            <div class="op-trend-block">
              <div class="hourly-chart-header"><h4 class="hourly-chart-title">{title()}</h4></div>
              <ColumnChart cols={dailyColumns(daily(), catalanDay())} label={title()} aria={title()} class="op-chart is-trend" atEnd />
            </div>
          </Show>
        </div>
      </div>
    </Show>
  );
}

export default function MoventisExtras(props: { data: Moventis | null }) {
  return (
    <>
      <Distribution data={props.data} />
      <MoventisLines data={props.data} />
    </>
  );
}
