/** Moventis only: how late its predictions say, day by day, and the lines followed. */
import { For, Show } from 'solid-js';
import type { Moventis, MoventisDelayRow } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { BucketBar, bucketParts } from '../common/BucketBar';
import { ColumnChart, type Column } from '../common/Columns';
import { TableScroll } from '../common/TableScroll';
import { dec } from '../common/text';

const onMax = (m: Moventis | null) => Number(m?.delays?.summary?.onTimeMaxMins) || 3;

export function dailyColumns(daily: ReadonlyArray<{ date?: string | undefined; onTimePct?: unknown; avgDelayMins?: unknown; observations?: number }>, today: string): Column[] {
  const fmtDay = (iso: string) => new Date(`${iso}T12:00:00Z`).toLocaleDateString(locale(), { day: 'numeric', month: 'short', timeZone: 'UTC' });
  return daily.map((r) => {
    const pct = Number(r.onTimePct) || 0;
    const date = new Date(`${r.date}T12:00:00Z`);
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
              <ColumnChart cols={dailyColumns(daily(), new Date().toISOString().slice(0, 10))} label={title()} aria={title()} class="op-chart is-trend" />
            </div>
          </Show>
        </div>
      </div>
    </Show>
  );
}

export function vehicleCounts(m: Moventis | null): Map<string, number> {
  const counts = new Map<string, number>();
  if (m?.vehicleCountsByLine) {
    for (const [code, n] of Object.entries(m.vehicleCountsByLine)) if (Number.isFinite(Number(n))) counts.set(code, Number(n));
  } else {
    for (const v of m?.vehicles ?? []) counts.set(v.lineCode, (counts.get(v.lineCode) || 0) + 1);
  }
  return counts;
}

const finite = (v: unknown) => v !== null && v !== undefined && Number.isFinite(Number(v));
const signedMinutes = (v: unknown) => (finite(v) ? `${Number(v) > 0 ? '+' : ''}${dec(Number(v).toFixed(1))} min` : '—');
const percent = (v: unknown) => (finite(v) ? `${dec(Number(v).toFixed(1))}%` : '—');

export function MoventisLines(props: { data: Moventis | null }) {
  const lines = () => props.data?.lines ?? [];
  const counts = () => vehicleCounts(props.data);
  const delays = () => new Map<string | undefined, MoventisDelayRow>((props.data?.delays?.byLine ?? []).map((r) => [r.lineCode, r]));
  return (
    <div class="observatori-table-container dades-mov-section">
      <div class="observatori-table-header-row">
        <h3 class="observatori-table-title"><span>{t('dades.movLinesTitle')}</span></h3>
      </div>
      <Show when={lines().length} fallback={<p class="dades-mov-muted">{t('dades.movNoLines')}</p>}>
        <TableScroll label={t('dades.movLinesTitle')}>
          <table class="observatori-table">
            <caption class="sr-only">{t('dades.movLinesTitle')}</caption>
            <thead>
              <tr>
                <th class="sticky-col" scope="col">{t('dades.contrastColLine')}</th>
                <th scope="col">{t('dades.movColRoutes')}</th>
                <th scope="col">{t('dades.ecColStops')}</th>
                <th scope="col">{t('dades.movColBuses')}</th>
                <th scope="col">{t('dades.movColAvgDelay')}</th>
                <th scope="col">{t('dades.movColOnTime')}</th>
                <th scope="col"><span class="sr-only">{t('dades.movOpen')}</span></th>
              </tr>
            </thead>
            <tbody>
              <For each={lines()} keyed={(l) => l.code}>
                {(line) => {
                  const routes = () => line().routes ?? [];
                  const delay = () => delays().get(line().code);
                  const destinations = () => [...new Set(routes().map((r) => r.dest).filter(Boolean))].join(' · ');
                  return (
                    <tr>
                      <td class="sticky-col">
                        <span class="observatori-line-badge" data-line={`moventis:${line().code}`}>{line().code}</span>{' '}
                        <span class="dades-mov-name">{line().name || ''}</span>
                      </td>
                      <td>
                        <Show when={routes().length} fallback={<span class="dades-mov-muted">{t('dades.movNoRoutes')}</span>}>{destinations()}</Show>
                      </td>
                      <td>{routes().reduce((n, r) => n + (r.stops || 0), 0)}</td>
                      <td>{counts().get(line().code) || 0}</td>
                      <td>{delay() ? signedMinutes(delay()!.avgDelayMins) : '—'}</td>
                      <td>{delay() ? `${percent(delay()!.onTimePct)} (${delay()!.observations})` : '—'}</td>
                      <td>
                        <Show when={line().lineRef && routes().length}>
                          <a class="btn-secondary dades-mov-open" href={`/#l${line().lineRef}`}>{t('dades.movOpen')}</a>
                        </Show>
                      </td>
                    </tr>
                  );
                }}
              </For>
            </tbody>
          </table>
        </TableScroll>
      </Show>
    </div>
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
