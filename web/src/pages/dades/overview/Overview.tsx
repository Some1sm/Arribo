/** The "Resum" blocks of the report. */
import { Show } from 'solid-js';
import { locale, t } from '../../../shared/i18n/runtime';
import { esc } from '../../../shared/text';
import type { LineColors } from '../common/colors';
import { num } from '../common/text';
import type { ReportModel } from '../report/model';
import { Contrast } from './Contrast';
import { HealthStrip } from './HealthStrip';
import { Hourly } from './Hourly';
import { Kpis } from './Kpis';

export interface OverviewProps {
  model: ReportModel;
  hours: number;
  line: string;
  hourlyOp: string;
  onHourlyOp: (id: string) => void;
  onJump: (id: string) => void;
  colors: LineColors;
}

export function Overview(props: OverviewProps) {
  const report = () => props.model.report;
  const note = () => {
    const r = report();
    if (!('railOp' in r)) return null;
    return r.isMoventis ? t('dades.movScopeNote') : t('dades.railScopeNote', { op: r.railOp.shortName || r.railOp.agency });
  };
  const compiledAt = () => {
    const at = report().meta?.generatedAt;
    return at ? new Date(at).toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' }) : '';
  };
  // Extrapolated rows are part of the figures above: said, with how many.
  const sampling = () => {
    const sb = report().summary?.samplingBreakdown;
    if (props.model.isAllScope || !sb || !sb.totalSamples || !((sb.nonRealtimeSamples ?? 0) > 0)) return null;
    return t('dades.samplingText', { total: esc(num(sb.totalSamples)), nonRt: esc(num(sb.nonRealtimeSamples)), pct: esc(sb.nonRealtimePct) });
  };
  // A report cached by an older build lacks the operator_trip fields; no panel until it is regenerated.
  const comparison = () => {
    const c = report().summary?.delayMeasurementComparison;
    return !props.model.isAllScope && c && c.hasData && c.comparedVisits && c.method === 'operator_trip' ? c : null;
  };
  return (
    <div class="dades-blk-overview">
      <Show when={note()}>
        <p class="dades-rail-scope-note">{note()}</p>
      </Show>
      <Show when={report().meta?.generatedAt}>
        <div class="dades-cache-banner">
          <span>{t('dades.cacheTitle')} · <strong>{compiledAt()}</strong></span>
        </div>
      </Show>
      <Kpis model={props.model} hours={props.hours} />
      <Show when={props.model.isAllScope}>
        <HealthStrip model={props.model} onJump={props.onJump} />
      </Show>
      <Show when={sampling()}>
        {(text) => (
          <div class="dades-sampling-notice">
            <strong class="dades-sampling-title">{t('dades.samplingTitle')}</strong>{' '}
            <span innerHTML={text()} />
          </div>
        )}
      </Show>
      <Show when={comparison()}>
        {(comp) => <Contrast comp={comp()} line={props.line} busOnly={props.model.netOps.length > 0} colors={props.colors} />}
      </Show>
      <Hourly model={props.model} chosen={props.hourlyOp} onChoose={props.onHourlyOp} />
    </div>
  );
}
