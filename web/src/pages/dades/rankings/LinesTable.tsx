/** "Lines with most delays". */
import { createMemo, For, Show } from 'solid-js';
import type { LineDelay } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { codeOf } from '../common/colors';
import { SortHeader } from '../common/SortHeader';
import { TableScroll } from '../common/TableScroll';
import { delayColor, signedMin } from '../common/text';
import type { SortState, SortTable } from '../report/rank';
import { FewData } from '../common/FewData';
import { enough } from '../common/sample';

export interface LinesTableProps {
  rows: readonly LineDelay[];
  sort: SortState;
  onSort: (table: SortTable, column: string) => void;
  limit: number;
  onLimit: (limit: number) => void;
}

const finite = (v: unknown): number | null => (v !== null && v !== undefined && Number.isFinite(Number(v)) ? Number(v) : null);

function Row(props: { line: LineDelay; rank: number }) {
  const l = () => props.line;
  const onTime = () => finite(l().onTimePercentage);
  // Read where a row may briefly outlive its figure.
  const pct = () => onTime() ?? 0;
  const text = (v: unknown) => Number(v || 0).toLocaleString(locale());
  return (
    <tr>
      <td class="sticky-col observatori-cell-primary-bold">
        <div class="observatori-line-cell">
          <span class="observatori-rank-num">#{props.rank}</span>
          <span class="observatori-line-badge" data-line={l().agencyId && l().agencyId !== 'mataro' ? `${l().agencyId}:${l().lineCode}` : undefined}>{codeOf(l().lineCode, l().agencyId)}</span>
          <span class="observatori-line-name" title={l().name}>{l().name}</span>
        </div>
      </td>
      <td class="observatori-cell-delay" style={{ color: delayColor(l().avgDelay, l().onTimeMaxMins ?? 3) }}>{signedMin(l().avgDelay, ' min', { dec: true })}</td>
      <td class={['u-nowrap', { 'observatori-cell-null': onTime() === null }]}>
        <Show when={onTime() !== null} fallback="—">
          <Show when={enough(l().sampleCount)} fallback={<FewData n={l().sampleCount} />}>
          <div class="observatori-punct-cell">
            <div class="observatori-punct-row">
              <span class={['observatori-punct-val', pct() >= 85 ? 'u-text-live' : 'u-text-warning']}>{pct().toLocaleString(locale())}%</span>
              <div class="observatori-punct-track">
                <div class={['observatori-punct-fill', pct() >= 85 ? 'is-good' : 'is-warn']} style={{ width: `${onTime()}%` }} />
              </div>
            </div>
            <div class="observatori-punct-sub">
              {t('dades.kpiPunctBreakdown', { onTime: pct().toLocaleString(locale()), early: text(l().earlyPercentage), late: text(l().latePercentage) })}
              <span class="observatori-mobile-only"> · {t('dades.contrastVisitsTip', { n: text(l().sampleCount) })}</span>
            </div>
          </div>
          </Show>
        </Show>
      </td>
      <td class="observatori-col-desktop observatori-cell-muted-nowrap">{signedMin(l().maxDelay, ' min', { dec: true })}</td>
      <td class="observatori-col-desktop observatori-cell-muted">{(l().sampleCount || 0).toLocaleString(locale())}</td>
      <td class="observatori-col-desktop observatori-cell-operator">
        {l().agency || 'Mataró Bus'}
        <Show when={(l().lineCode || '').toUpperCase() === 'L95'}>
          <span class="observatori-l95-note">{t('dades.l95Note')}</span>
        </Show>
      </td>
    </tr>
  );
}

export function LinesTable(props: LinesTableProps) {
  const total = () => props.rows.length;
  const shown = createMemo(() => props.rows.slice(0, props.limit));
  const pill = (limit: number, active: () => boolean, label: () => string) => (
    <button type="button" class={['observatori-pill-btn', { active: active() }]} data-lines-limit={limit} onClick={() => props.onLimit(limit)}>
      {label()}
    </button>
  );
  const header = (column: string, label: string, cls?: string) => (
    <SortHeader table="mostDelayed" column={column} label={label} sort={props.sort} onSort={props.onSort} class={cls} />
  );
  return (
    <div class="observatori-table-container">
      <div class="observatori-table-header-row">
        <h3 class="observatori-table-title">
          <span>{t('dades.linesTitle')}</span>
          <span class="observatori-table-subtitle">{t('dades.showingOf', { shown: shown().length, total: total() })}</span>
        </h3>
        <div class="observatori-filter-toolbar">
          <Show when={total() > 15}>
            <div class="observatori-filter-group">
              {pill(15, () => props.limit === 15, () => t('dades.topN', { n: 15 }))}
              {pill(30, () => props.limit === 30, () => t('dades.topN', { n: 30 }))}
              {pill(9999, () => props.limit >= 9999, () => t('dades.allCount', { n: total() }))}
            </div>
          </Show>
          <span class="observatori-table-subtitle">{t('dades.clickToSort')}</span>
        </div>
      </div>
      <Show when={total()} fallback={<div class="observatori-empty-box">{t('dades.linesEmpty')}</div>}>
        <TableScroll label={t('dades.linesTitle')} hint>
          <table class="observatori-table">
            <caption class="sr-only">{t('dades.linesTitle')}</caption>
            <thead>
              <tr>
                {header('lineCode', t('dades.contrastColLine'), 'sticky-col')}
                {header('avgDelay', t('dades.peakAvgDelay'))}
                {header('onTimePercentage', t('dades.colOnTimePct'))}
                {header('maxDelay', t('dades.colMaxDelay'), 'observatori-col-desktop')}
                {header('sampleCount', t('dades.colVisits'), 'observatori-col-desktop')}
                {header('agency', t('cmp.operator'), 'observatori-col-desktop')}
              </tr>
            </thead>
            <tbody>
              <For each={shown()}>{(line, i) => <Row line={line} rank={i() + 1} />}</For>
            </tbody>
          </table>
        </TableScroll>
        <Show when={total() > props.limit}>
          <div class="dades-table-more-bar">
            <button type="button" class="btn-primary observatori-action-btn" data-lines-limit={props.limit + 25} onClick={() => props.onLimit(props.limit + 25)}>
              {t('dades.showMore25', { shown: shown().length, total: total() })}
            </button>
            <button type="button" class="btn-secondary observatori-action-btn" data-lines-limit="9999" onClick={() => props.onLimit(9999)}>
              {t('dades.allCount', { n: total() })}
            </button>
          </div>
        </Show>
      </Show>
    </div>
  );
}
