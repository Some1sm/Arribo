/** The four figures on top: visits, punctuality, average and worst delay. */
import { t, locale } from '../../../shared/i18n/runtime';
import { num } from '../common/text';
import { kpiSummary, type ReportModel } from '../report/model';
import { enough } from '../common/sample';

const missing = (v: unknown): v is null | undefined => v === null || v === undefined;
const signedMinutes = (v: unknown) => `${Number(v) > 0 ? '+' : ''}${Number(v).toLocaleString(locale())} min`;

function Card(props: { label: string; value: string; tone: string; sub: string }) {
  return (
    <div class="dades-kpi-card">
      <div class="dades-kpi-label">{props.label}</div>
      <div class={`dades-kpi-value ${props.tone}`}>{props.value}</div>
      <div class="dades-kpi-sub">{props.sub}</div>
    </div>
  );
}

export function Kpis(props: { model: ReportModel; hours: number }) {
  const s = () => props.model.report.summary ?? {};
  const all = () => (props.model.isAllScope ? kpiSummary(props.model.agencies) : null);
  const measuredSub = (n: number) => t('dades.allKpiMeasuredSub', { n });

  const visitsSub = () => {
    const a = all();
    if (a) return t('dades.allKpiOps', { n: a.activeOps, h: props.hours });
    const sum = s();
    return (
      t('dades.kpiMonitoredLines', { n: sum.monitoredLinesCount || 0 }) +
      (sum.hoursAnalyzed ? t('dades.kpiLastHours', { h: sum.hoursAnalyzed }) : '') +
      (sum.totalSamples ? t('dades.kpiIndivSamples', { n: num(sum.totalSamples) }) : '')
    );
  };
  const visits = () => (all() ? all()!.totalVisits : s().totalRecordedArrivals || 0);
  const punct = () => (!enough(visits()) ? null : all() ? all()!.measuredPunctPct : s().networkPunctualityPct);
  const punctSub = () => {
    const a = all();
    if (a) return measuredSub(a.measuredOpsCount);
    const sum = s();
    if (missing(sum.networkPunctualityPct)) return t('dades.kpiNoVisits');
    if (!enough(visits())) return t('dades.fewData', { n: num(visits()) });
    return t('dades.kpiPunctBreakdown', {
      onTime: Number(sum.networkPunctualityPct).toLocaleString(locale()),
      early: Number(sum.earlyPct || 0).toLocaleString(locale()),
      late: Number(sum.latePct || 0).toLocaleString(locale()),
    });
  };
  const avg = () => (all() ? all()!.measuredAvgDelay : s().networkAvgDelay);

  return (
    <div class="dades-kpi-grid">
      <Card label={t('dades.kpiVisits')} value={num(visits())} tone="u-text-brand" sub={visitsSub()} />
      <Card
        label={t('dades.kpiPunctuality')}
        value={missing(punct()) ? '—' : `${Number(punct()).toLocaleString(locale())}%`}
        tone={missing(punct()) ? 'u-text-muted' : Number(punct()) >= 85 ? 'u-text-live' : 'u-text-warning'}
        sub={punctSub()}
      />
      <Card
        label={t('dades.kpiAvgDelay')}
        value={missing(avg()) ? '—' : signedMinutes(avg())}
        tone="u-text-scheduled"
        sub={all() ? measuredSub(all()!.measuredOpsCount) : t('dades.kpiAvgDelaySub')}
      />
      <Card
        label={t(all() ? 'dades.allKpiCancelled' : 'dades.kpiMaxDelay')}
        value={all() ? num(all()!.totalCancelled) : missing(s().networkMaxDelay) ? '—' : signedMinutes(s().networkMaxDelay)}
        tone="u-text-danger"
        sub={all() ? t('dades.allKpiCancelledSub') : missing(s().networkMaxDelay) ? t('dades.kpiMaxDelayEmpty') : t('dades.kpiMaxDelaySub')}
      />
    </div>
  );
}
