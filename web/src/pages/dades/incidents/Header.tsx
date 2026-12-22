/** Title, period and line filters, and the four figures of the window. */
import { For, Show } from 'solid-js';
import type { IncidentsResponse } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { num } from '../common/text';
import { maxima } from './model';

const LINES = ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8'];
const PERIODS = [24, 48, 168] as const;

interface FilterProps {
  line: string;
  hours: number;
  onLine: (line: string) => void;
  onHours: (hours: number) => void;
}

const periodLabel = (hours: number) =>
  hours === 24 ? t('dades.incPeriod24h') : hours === 48 ? t('dades.incPeriod48h') : t('dades.incPeriod7d');

export function IncidentHeader(props: FilterProps & { min: number }) {
  const active = () => props.line.toUpperCase();
  return (
    <div class="inc-header-card">
      <div class="inc-header-top">
        <div>
          <span class="inc-eyebrow">{t('dades.incEyebrow')}</span>
          <h3 class="inc-header-title">{t('dades.incTitle')}</h3>
          <p class="inc-header-intro">{t('dades.incIntro', { min: props.min })}</p>
        </div>
      </div>
      <div class="incident-filters">
        <div class="incident-filter-row">
          <span class="incident-filter-label">{t('dades.incFilterPeriod')}</span>
          <div class="incident-filter-options incident-filter-options--period">
            <For each={PERIODS}>
              {(hours) => (
                <button
                  type="button"
                  class={['incident-filter-pill', { active: props.hours === hours }]}
                  data-incident-hours={hours}
                  aria-pressed={props.hours === hours ? 'true' : 'false'}
                  onClick={() => props.onHours(hours)}
                >
                  {periodLabel(hours)}
                </button>
              )}
            </For>
          </div>
        </div>
        <div class="incident-filter-row">
          <span class="incident-filter-label">{t('dades.incFilterLine')}</span>
          <div class="incident-filter-options incident-filter-options--lines">
            <button
              type="button"
              class={['incident-filter-pill', { active: active() === 'ALL' }]}
              data-incident-line="all"
              aria-pressed={active() === 'ALL' ? 'true' : 'false'}
              onClick={() => props.onLine('all')}
            >
              {t('dades.incAllLines')}
            </button>
            <For each={LINES}>
              {(code) => (
                <button
                  type="button"
                  class={['incident-filter-pill', { active: active() === code }]}
                  data-incident-line={code}
                  aria-pressed={active() === code ? 'true' : 'false'}
                  onClick={() => props.onLine(code)}
                >
                  <span class={['line-dot', `line-dot-${code.slice(1)}`]} />
                  <span>{code}</span>
                </button>
              )}
            </For>
          </div>
        </div>
      </div>
    </div>
  );
}

export function IncidentKpis(props: { data: IncidentsResponse }) {
  const s = () => props.data.summary ?? {};
  const max = () => maxima(s());
  const min = () => s().minDelayThreshold || 5;
  const investigations = () => props.data.investigationIncidents?.length ?? 0;
  const commercialCaption = () => {
    const { commercialMax, trueMax } = max();
    if (commercialMax !== null) return `+${commercialMax} min`;
    return trueMax === null ? t('dades.incCommMaxEmpty') : t('dades.incCommMaxUnmeasured');
  };
  const unit = () => {
    const one = s().worstStopCount === 1;
    if (s().worstBasis === 'visits') return one ? t('dades.incVisitOne') : t('dades.incVisitMany');
    return one ? t('dades.incRawOne') : t('dades.incRawMany');
  };
  const worstStop = () => s().worstStop || t('dades.incNone');
  return (
    <div class="inc-kpi-grid">
      <div class="kpi">
        <div class="kpi-label">{t('dades.incKpiMax')}</div>
        <div class={['kpi-value', { 'is-bad': max().trueMax !== null }]}>
          {max().trueMax === null ? '—' : `${max().trueMax! > 0 ? '+' : ''}${max().trueMax} min`}
        </div>
        <div class="kpi-note">
          {t('dades.incKpiMaxSub', {
            raw: num(s().rawSamplesOverThreshold ?? s().totalRecordedIncidents),
            min: min(),
            ep: props.data.topIncidents?.length ?? 0,
          })}
        </div>
        <Show
          when={max().fromInvestigation}
          fallback={<div class="kpi-note">{t('dades.incKpiMaxCommNote', { min: min(), cap: commercialCaption(), inv: investigations() })}</div>}
        >
          <div class="kpi-note inc-kpi-note-danger">{t('dades.incKpiMaxInvNote', { min: min() })}</div>
        </Show>
      </div>
      <div class="kpi">
        <div class="kpi-label">{t('dades.incKpiWorstStop')}</div>
        <div class="kpi-value is-good inc-kpi-stop" title={worstStop()}>{worstStop()}</div>
        <div class="kpi-note">{t('dades.incKpiWorstStopSub', { n: num(s().worstStopCount || 0), unit: unit(), min: min() })}</div>
      </div>
      <div class="kpi">
        <div class="kpi-label">{t('dades.incKpiWorstHour')}</div>
        <div class="kpi-value is-warn inc-kpi-value-compact">{s().worstHour || '--:00'}</div>
        <div class="kpi-note">
          {s().worstHourLatePct !== null && s().worstHourLatePct !== undefined
            ? t('dades.incKpiWorstHourPct', { pct: s().worstHourLatePct!, min: min() })
            : ''}
          {s().worstHourTag || t('dades.incRegularSched')}
        </div>
      </div>
      <div class="kpi">
        <div class="kpi-label">{t('dades.incKpiUnusual')}</div>
        <div class="kpi-value is-bad inc-kpi-value-compact">{t('dades.incInInvCount', { n: investigations() })}</div>
        <div class="kpi-note">{t('dades.incAnomaliesCount', { n: props.data.telemetryAnomalies?.length ?? 0 })}</div>
      </div>
    </div>
  );
}
