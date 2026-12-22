/** Scope "Tot": one pill per operator, punctuality at a glance; choosing one shows it. */
import { For } from 'solid-js';
import type { AgencyStats } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { kpiSummary, type ReportModel } from '../report/model';

export function HealthStrip(props: { model: ReportModel; onJump: (id: string) => void }) {
  const agencies = () => props.model.agencies;
  const hint = () => {
    const measured = kpiSummary(agencies()).measuredOpsCount;
    const estimated = Math.max(0, agencies().length - measured);
    return estimated > 0
      ? `${t('dades.allKpiMeasuredSub', { n: measured })} · ${estimated} est./prev. · ${t('dades.healthStripHint')}`
      : t('dades.healthStripHint');
  };
  const pill = (a: () => AgencyStats) => {
    const id = () => a().agencyId || 'mataro';
    const pct = () => (a().onTimePct !== null && a().onTimePct !== undefined ? Number(a().onTimePct) : null);
    const dot = () => {
      const p = pct();
      return p === null || p >= 80 ? '' : p >= 60 ? 'is-warn' : 'is-bad';
    };
    const label = () => (id() === 'mataro' ? 'Mataró Bus' : props.model.netOps.find((o) => o.agencyId === id())?.shortName || a().agency);
    const meta = () => (pct() !== null ? `${pct()!.toLocaleString(locale())}%` : (a().totalVisits || a().totalSamples || 0).toLocaleString(locale()));
    return (
      <button
        type="button"
        class={['dades-health-pill', { 'is-measured': (a().tier || 'measured') === 'measured' }]}
        data-jump-scope={id()}
        title={t('dades.opJumpTitle', { op: a().agency ?? '' })}
        onClick={() => props.onJump(id())}
      >
        <span class={['dades-health-dot', dot()]} aria-hidden="true" />
        <span>{label()}</span>
        <span class="dades-health-pill-meta">{meta()}</span>
      </button>
    );
  };
  return (
    <section class="dades-health-strip" aria-label={t('dades.healthStripTitle')}>
      <div class="dades-health-strip-head">
        <span class="dades-health-strip-title">{t('dades.healthStripTitle')}</span>
        <span class="dades-health-strip-hint">{hint()}</span>
      </div>
      <div class="dades-health-pills">
        <For each={agencies()} keyed={(a) => a.agencyId}>{(a) => pill(a)}</For>
      </div>
    </section>
  );
}
