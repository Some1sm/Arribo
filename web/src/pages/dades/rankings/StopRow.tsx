/** One stop of the ranking. */
import { Show } from 'solid-js';
import type { StopDelay } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { codeOf, type LineColors } from '../common/colors';
import { signedMin } from '../common/text';
import { FewData } from '../common/FewData';
import { enough } from '../common/sample';
import { MATARO_BOTTLENECK_MINS } from '../report/model';

export function StopRow(props: { stop: StopDelay; rank: number; colors: LineColors }) {
  const st = () => props.stop;
  const avg = () => Number(st().avgDelay) || 0;
  const avgText = () => (avg() > 0 ? `+${st().avgDelay} min` : avg() < 0 ? `${st().avgDelay} min` : '0.0 min');
  const maxText = () => (Number(st().maxDelay) > 0 ? `+${st().maxDelay} min` : `${st().maxDelay || 0} min`);
  const chip = () => props.colors.chip(st().lineCode, st().agencyId);
  const late = () => st().severeLatePct ?? 0;
  /** The operator's own limit: 5 min of a train are not 5 min of a city bus. */
  const limit = () => st().bottleneckMins ?? MATARO_BOTTLENECK_MINS;
  const severe = () => avg() >= limit() || late() >= 20;
  const few = () => !enough(st().arrivalCount);
  const critical = () => !few() && st().criticalHour && st().criticalHour !== '--' && Number(st().criticalHourAvgDelay) >= limit();
  return (
    <tr>
      <td class="sticky-col observatori-cell-primary">
        <div class="observatori-stop-cell">
          <span class={['observatori-rank-num', severe() && props.rank <= 3 ? `rank-${props.rank}` : '']} title={t('dades.rankTitle', { n: props.rank })}>
            #{props.rank}
          </span>
          <span class="observatori-stop-name" title={st().stopName}>{st().stopName}</span>
          <span class="observatori-mobile-only observatori-mobile-line-badge" style={chip()}>{codeOf(st().lineCode, st().agencyId)}</span>
          <span class="dades-obs">{t('dades.contrastVisitsTip', { n: st().arrivalCount ?? 0 })}</span>
        </div>
      </td>
      <td class="observatori-col-desktop observatori-cell-center-bold">
        <span class="observatori-line-badge observatori-line-badge-compact" style={chip()}>{codeOf(st().lineCode, st().agencyId)}</span>
      </td>
      <td class="observatori-col-desktop observatori-cell-muted-nowrap">{st().agency}</td>
      <td class={['observatori-cell-delay', avg() >= limit() ? 'u-text-danger' : avg() >= limit() * (0.8 / 1.5) ? 'u-text-warning' : 'u-text-live']}>{avgText()}</td>
      <td class="observatori-cell-center-nowrap">
        <Show when={!few()} fallback={<FewData n={st().arrivalCount} />}>
          <Show when={late() > 0} fallback={<span class="observatori-rate-zero">0%</span>}>
            <span class={['observatori-rate-pill', late() >= 30 ? 'is-severe' : late() >= 20 ? 'is-warn' : 'is-mild']}>{late()}%</span>
          </Show>
        </Show>
      </td>
      <td class="u-nowrap">
        <Show
          when={critical()}
          fallback={
            few() ? (
              <span class="u-text-muted">—</span>
            ) : severe() ? (
              <span class="observatori-stop-uniform">{t('dades.stopsUniform')}</span>
            ) : (
              <span class="observatori-stop-punctual">{t('dades.stopsPunctual')}</span>
            )
          }
        >
          <div class="bottleneck-hour-badge" title={t('dades.criticalHourTip', { d: st().criticalHourAvgDelay ?? 0 })}>
            <span class="badge-time">{st().criticalHour}</span>
            <span class="badge-delay">({signedMin(st().criticalHourAvgDelay, 'm', { dec: true })})</span>
          </div>
        </Show>
      </td>
      <td class="observatori-col-desktop observatori-cell-muted-nowrap">{maxText()}</td>
    </tr>
  );
}
