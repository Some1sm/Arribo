/** Scope "Tot": one pill per operator, punctuality at a glance; choosing one shows it. */
import { For } from 'solid-js';
import type { AgencyStats } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { kpiSummary, type ReportModel } from '../report/model';
import { enough } from '../common/sample';

export function HealthStrip(props: { model: ReportModel; hours: number; onJump: (id: string) => void }) {
  const agencies = () => props.model.agencies;
  const title = () => t('dades.healthStripTitle', { period: props.hours >= 168 ? t('dades.incPeriod7d') : `${props.hours} h` });
  const hint = () => {
    const measured = kpiSummary(agencies()).measuredOpsCount;
    const estimated = Math.max(0, agencies().length - measured);
    return estimated > 0
      ? `${t('dades.allKpiMeasuredSub', { n: measured })} · ${t('dades.healthEstimated', { n: estimated })} · ${t('dades.healthStripHint')}`
      : t('dades.healthStripHint');
  };
  const Pill = (p: { a: () => AgencyStats }) => {
    const id = () => p.a().agencyId || 'mataro';
    const visits = () => p.a().totalVisits || p.a().totalSamples || 0;
    const pct = () => (enough(visits()) && p.a().onTimePct !== null && p.a().onTimePct !== undefined ? Number(p.a().onTimePct) : null);
    const dot = () => {
      const p = pct();
      return p === null || p >= 80 ? '' : p >= 60 ? 'is-warn' : 'is-bad';
    };
    const label = () => (id() === 'mataro' ? 'Mataró Bus' : props.model.netOps.find((o) => o.agencyId === id())?.shortName || p.a().agency);
    const meta = () => (pct() !== null ? `${pct()!.toLocaleString(locale())}%` : t('dades.contrastVisitsTip', { n: visits().toLocaleString(locale()) }));
    return (
      <button
        type="button"
        class={['dades-health-pill', { 'is-measured': (p.a().tier || 'measured') === 'measured' }]}
        data-jump-scope={id()}
        title={t('dades.opJumpTitle', { op: p.a().agency ?? '' })}
        onClick={() => props.onJump(id())}
      >
        <span class={['dades-health-dot', dot()]} aria-hidden="true" />
        <span>{label()}</span>
        <span class="dades-health-pill-meta">{meta()}</span>
      </button>
    );
  };
  return (
    <section class="dades-health-strip" aria-label={title()}>
      <div class="dades-health-strip-head">
        <span class="dades-health-strip-title">{title()}</span>
        <span class="dades-health-strip-hint">{hint()}</span>
      </div>
      <div class="dades-health-pills">
        <For each={agencies()} keyed={(a) => a.agencyId}>{(a) => <Pill a={a} />}</For>
      </div>
    </section>
  );
}
