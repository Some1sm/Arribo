/** Delays of 25 min or more under investigation, then the records that are telemetry faults. */
import { Show } from 'solid-js';
import type { Incident } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { listCount } from './model';
import type { LineColors } from '../common/colors';
import { copyReport } from './copy';
import { anomalyReport, investigationReport } from './export';
import { IncidentTable } from './IncidentTable';
import { CopyIcon, type InspectTarget } from './parts';
import { Rich } from '../common/Rich';

interface Props {
  rows: readonly Incident[];
  line: string;
  hours: number;
  colors: LineColors;
  onInspect: (target: InspectTarget) => void;
}

export function InvestigationSection(props: Props & { standalone: boolean }) {
  return (
    <div class={['inc-investigation-section', { 'inc-investigation-section--standalone': props.standalone }]} id="section-investigation-incidents">
      <div class="inc-section-head">
        <div>
          <span class="chip chip-plain chip-danger">{t('dades.incInvBadge')}</span>
          <h4 class="inc-section-title">{t('dades.incInvTitle', { n: listCount(props.rows) })}</h4>
          <p class="inc-section-desc"><Rich text={t('dades.incInvDesc')} /></p>
        </div>
        <Show when={props.rows.length}>
          <button
            type="button"
            class="btn-report-action btn-report-investigation"
            id="btn-copy-investigation-report"
            title={t('dades.incInvCopyTip')}
            onClick={(e) => copyReport(e.currentTarget, investigationReport(props.rows, props.line, props.hours), 'dades.copyInvPrompt')}
          >
            <CopyIcon />
            <span>{t('dades.incInvCopyBtn')}</span>
          </button>
        </Show>
      </div>
      <Show when={props.rows.length} fallback={<div class="inc-empty-box">{t('dades.incInvEmpty', { h: props.hours })}</div>}>
        <IncidentTable kind="investigation" rows={props.rows} colors={props.colors} onInspect={props.onInspect} />
      </Show>
    </div>
  );
}

export function AnomaliesSection(props: Props) {
  return (
    <div class="inc-anomalies-section">
      <div class="inc-section-head">
        <div>
          <div class="inc-anomalies-badge">
            <span>{t('dades.incAnomBadge')}</span>
          </div>
          <h4 class="inc-section-title">{t('dades.incAnomTitle', { n: listCount(props.rows) })}</h4>
          <p class="inc-header-intro"><Rich text={t('dades.incAnomDesc')} /></p>
        </div>
        <Show when={props.rows.length}>
          <button
            type="button"
            class="btn-report-action btn-report-anomalies btn-copy-anomalies"
            id="btn-copy-anomalies-report"
            title={t('dades.incAnomCopyTip')}
            onClick={(e) => copyReport(e.currentTarget, anomalyReport(props.rows, props.line, props.hours), 'dades.copyAnomPrompt')}
          >
            <CopyIcon />
            <span>{t('dades.incAnomCopyBtn')}</span>
          </button>
        </Show>
      </div>
      <Show when={props.rows.length} fallback={<div class="inc-empty-box">{t('dades.incAnomEmpty', { h: props.hours })}</div>}>
        <IncidentTable kind="anomalies" rows={props.rows} colors={props.colors} onInspect={props.onInspect} />
      </Show>
    </div>
  );
}
