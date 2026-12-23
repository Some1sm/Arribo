/** The monthly punctuality report: figures, lines, hours, worst stops. */
import type { JSX } from '@solidjs/web';
import { For, Show } from 'solid-js';
import type { MonthlyReport, MonthlyRow } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { codeOf } from '../common/colors';
import { TableScroll } from '../common/TableScroll';
import { enough } from '../common/sample';

const signed = (v: number) => `${v > 0 ? '+' : ''}${v} m`;
const count = (v: number | undefined) => (v ?? 0).toLocaleString(locale());

function Table(props: { caption: string; columns: ReadonlyArray<readonly [string, string?]>; children: JSX.Element }) {
  return (
    <TableScroll label={props.caption}>
      <table class="monthly-report-table">
        <caption class="sr-only">{props.caption}</caption>
        <thead>
          <tr>
            <For each={props.columns}>{(col) => <th class={col[1]} scope="col">{col[0]}</th>}</For>
          </tr>
        </thead>
        <tbody>{props.children}</tbody>
      </table>
    </TableScroll>
  );
}

function Kpi(props: { value: string; label: string; class?: string }) {
  return (
    <div class="monthly-kpi-card">
      <div class={['kpi-val', props.class ?? '']}>{props.value}</div>
      <div class="kpi-lbl">{props.label}</div>
    </div>
  );
}

/** A share of the row's visits; none when they are too few. */
const share = (v: unknown, visits: unknown) => (enough(visits) ? `${v}%` : '—');

function Rates(props: { row: MonthlyRow }) {
  return (
    <>
      <td class="monthly-cell-num">{count(props.row.visitCount)}</td>
      <td class="monthly-cell-on-time">{share(props.row.onTimePct, props.row.visitCount)}</td>
      <td class="monthly-cell-early">{share(props.row.earlyPct, props.row.visitCount)}</td>
      <td class="monthly-cell-late">{share(props.row.latePct, props.row.visitCount)}</td>
      <td class="monthly-cell-severe">{share(props.row.severeLatePct, props.row.visitCount)}</td>
      <td class="monthly-cell-num">{signed(props.row.avgDelayMins)}</td>
    </>
  );
}

function LineBadge(props: { row: MonthlyRow }) {
  const mataro = () => /^L([1-8])$/i.exec(String(props.row.lineCode || '').trim());
  return (
    <span
      class={['line-badge', mataro() ? `line-${mataro()![1]}` : '']}
      data-line={!mataro() && props.row.agencyId ? `${props.row.agencyId}:${props.row.lineCode}` : undefined}
    >
      {codeOf(props.row.lineCode, props.row.agencyId)}
    </span>
  );
}

export function MonthlyReportView(props: { data: MonthlyReport; onMonth: (month: string) => void }) {
  const d = () => props.data;
  const s = () => d().summary ?? {};
  const cov = () => d().dataCoverage ?? {};
  const generated = () => (d().generationTimestamp ? new Date(d().generationTimestamp!).toLocaleString(locale(), { timeZone: 'Europe/Madrid' }) : '--');
  const visitCols = () => [
    [t('dades.contrastColVisits'), 'monthly-cell-num'],
    [t('dades.mColOnTime'), 'monthly-cell-num'],
    [t('dades.mColEarly'), 'monthly-cell-num'],
    [t('dades.mColLate'), 'monthly-cell-num'],
    [t('dades.mColSevere'), 'monthly-cell-num'],
    [t('dades.peakAvgDelay'), 'monthly-cell-num'],
  ] as const;
  const worst = () => d().worstStops ?? [];
  return (
    <div class="monthly-report-wrapper">
      <div class="monthly-report-header">
        <div class="monthly-report-title">
          <div class="monthly-eyebrow">{t('dades.mEyebrow')}</div>
          <h2>{t('dades.mTitle')}</h2>
          <div class="monthly-report-meta">
            <span><strong>{t('dades.mMetaMonth')}</strong> {d().month}</span>
            <span><strong>{t('dades.mMetaGenerated')}</strong> {generated()}</span>
          </div>
        </div>
        <div class="monthly-report-controls">
          <label for="monthly-report-month-input" class="monthly-controls-label">{t('dades.mSelectMonth')}</label>
          <input
            type="month"
            id="monthly-report-month-input"
            class="monthly-report-month-input"
            value={d().month}
            onChange={(e) => {
              const month = e.currentTarget.value;
              if (/^\d{4}-\d{2}$/.test(month)) props.onMonth(month);
            }}
          />
          <button type="button" class="btn-print-report" id="btn-print-monthly-report" title={t('dades.mPrintTip')} onClick={() => window.print()}>
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <polyline points="6 9 6 2 18 2 18 9" />
              <path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2" />
              <rect x="6" y="14" width="12" height="8" />
            </svg>
            <span>{t('dades.mPrintBtn')}</span>
          </button>
        </div>
      </div>

      <h3 class="monthly-section-heading monthly-section-heading-first">{t('dades.mSec1')}</h3>
      <div class="monthly-kpi-grid">
        <Kpi value={count(s().totalVisits)} label={t(s().basis === 'delay_logs' ? 'dades.mKpiSamplesFallback' : 'dades.mKpiVisits')} />
        <Kpi class="is-on-time" value={share(s().onTimePct ?? '--', s().totalVisits)} label={t('dades.mKpiPunctuality')} />
        <Kpi class="is-early" value={share(s().earlyPct ?? '--', s().totalVisits)} label={t('dades.mKpiEarly')} />
        <Kpi class="is-late" value={share(s().latePct ?? '--', s().totalVisits)} label={t('dades.mKpiLate')} />
        <Kpi class="is-severe" value={share(s().severeLatePct ?? '--', s().totalVisits)} label={t('dades.mKpiSevere')} />
        <Kpi value={`${cov().coveragePct ?? '--'}%`} label={t('dades.mKpiCoverage', { active: cov().activeFeedHours || 0, sched: cov().scheduledServiceHours || 0 })} />
      </div>

      <h3 class="monthly-section-heading">{t('dades.mSec2')}</h3>
      <Table caption={t('dades.mSec2')} columns={[[t('dades.contrastColLine')], ...visitCols(), [t('dades.colMaxDelay'), 'monthly-cell-num']]}>
        <For each={d().linesPunctuality ?? []}>
          {(row) => (
            <tr>
              <td><LineBadge row={row} /></td>
              <Rates row={row} />
              <td class="monthly-cell-num">{row.maxDelayMins} m</td>
            </tr>
          )}
        </For>
      </Table>

      <h3 class="monthly-section-heading">{t('dades.mSec3')}</h3>
      <Table caption={t('dades.mSec3')} columns={[[t('dades.modalHourRange')], ...visitCols()]}>
        <For each={d().hourlyPunctuality ?? []}>
          {(row) => (
            <tr>
              <td><strong>{row.hourLabel}</strong></td>
              <Rates row={row} />
            </tr>
          )}
        </For>
      </Table>

      <h3 class="monthly-section-heading">{t('dades.mSec4')}</h3>
      <Table
        caption={t('dades.mSec4')}
        columns={[
          ['#', 'monthly-cell-center'],
          [t('dades.invColStop')],
          [t('dades.viewRankingsCompact')],
          [t('dades.contrastColVisits'), 'monthly-cell-num'],
          [t('dades.mColOnTime'), 'monthly-cell-num'],
          [t('dades.mColLate'), 'monthly-cell-num'],
          [t('dades.mColSevere'), 'monthly-cell-num'],
          [t('dades.peakAvgDelay'), 'monthly-cell-num'],
        ]}
      >
        <Show
          when={worst().length}
          fallback={<tr><td colspan="8" class="monthly-empty-cell">{t('dades.mWorstEmpty')}</td></tr>}
        >
          <For each={worst()}>
            {(row, i) => (
              <tr>
                <td class="monthly-cell-center">{i() + 1}</td>
                <td><strong>{row.stopName}</strong></td>
                <td><span class="monthly-stop-lines">{row.linesServed || ''}</span></td>
                <td class="monthly-cell-num">{count(row.visitCount)}</td>
                <td class="monthly-cell-on-time">{row.onTimePct}%</td>
                <td class="monthly-cell-late">{row.latePct}%</td>
                <td class="monthly-cell-severe">{row.severeLatePct}%</td>
                <td class="monthly-cell-severe-bold">{signed(row.avgDelayMins)}</td>
              </tr>
            )}
          </For>
        </Show>
      </Table>

      <div class="monthly-methodology-box">
        <strong class="monthly-methodology-title">{t('dades.mMethTitle')}</strong>
        <p class="monthly-methodology-text">
          {t('dades.mMethText')} {t(s().basis === 'delay_logs' ? 'dades.mMethSamples' : 'dades.mMethVisits')}
        </p>
      </div>
    </div>
  );
}
