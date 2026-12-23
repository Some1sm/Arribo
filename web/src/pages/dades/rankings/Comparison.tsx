/** Operators compared; a row or its button shows that operator's scope. */
import { For, Show } from 'solid-js';
import type { AgencyStats } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { SortHeader } from '../common/SortHeader';
import { TableScroll } from '../common/TableScroll';
import { tierChipClass } from '../common/TierChip';
import { delayColor, signedMin, tk } from '../common/text';
import type { SortState, SortTable } from '../report/rank';
import { FewData } from '../common/FewData';
import { enough } from '../common/sample';

export interface ComparisonProps {
  rows: readonly AgencyStats[];
  sort: SortState;
  onSort: (table: SortTable, column: string) => void;
  /** Several operators are listed, so each says its own on-time rule. */
  showRules: boolean;
  onJump: (id: string) => void;
}

function Row(props: { agency: AgencyStats; showRules: boolean; onJump: (id: string) => void }) {
  const a = () => props.agency;
  const id = () => a().agencyId || 'mataro';
  const tier = () => a().tier || 'measured';
  const onTime = () => (a().onTimePct !== undefined && a().onTimePct !== null ? Number(a().onTimePct) : null);
  const title = () => t('dades.opJumpTitle', { op: a().agency ?? '' });
  const count = (v: unknown) => Number(v).toLocaleString(locale());
  const visits = () => a().totalVisits || a().totalSamples || 0;
  return (
    <tr class="dades-op-row-clickable" data-jump-scope={id()} title={title()} onClick={() => props.onJump(id())}>
      <td class="sticky-col">
        <button type="button" class="observatori-cell-btn dades-op-jump-btn" data-jump-scope={id()} title={title()} aria-label={title()}>
          {a().agency}{' '}
          <span class={['chip', 'chip-plain', tierChipClass(tier()), 'op-inline-chip']} data-tier={tier()}>{tk(`tier.${tier()}`)}</span>
          <Show when={props.showRules}>
            <span class="dades-op-rule">{t('dades.opRule', { n: a().onTimeMaxMins ?? 0 })}</span>
          </Show>
          <span class="dades-op-jump-arrow" aria-hidden="true">→</span>
        </button>
      </td>
      <td class="observatori-col-desktop observatori-cell-muted-center">{a().linesCount || 0}</td>
      <td class="observatori-col-desktop observatori-cell-muted">{visits().toLocaleString(locale())}</td>
      <td class="observatori-cell-delay" style={{ color: delayColor(a().avgDelay, a().onTimeMaxMins ?? 3) }}>{signedMin(a().avgDelay)}</td>
      <td class="u-nowrap">
        <Show when={enough(visits())} fallback={<FewData n={visits()} />}>
        <span class={['u-fw-700', onTime() === null ? 'u-text-muted' : onTime()! >= 85 ? 'u-text-live' : 'u-text-warning']}>
          {onTime() === null ? '—' : `${onTime()!.toLocaleString(locale())}%`}
        </span>{' '}
        <span class="observatori-op-punct-meta">
          {t('dades.opOnTimeWord')}
          {a().earlyPct ? t('dades.opEarlyPart', { n: count(a().earlyPct) }) : ''}
          {a().latePct ? t('dades.opLatePart', { n: count(a().latePct) }) : ''}
          <span class="observatori-mobile-only"> · {t('dades.contrastVisitsTip', { n: count(visits()) })}</span>
        </span>
        </Show>
      </td>
    </tr>
  );
}

export function Comparison(props: ComparisonProps) {
  const header = (column: string, label: string, cls?: string) => (
    <SortHeader table="agencies" column={column} label={label} sort={props.sort} onSort={props.onSort} class={cls} />
  );
  return (
    <div class="observatori-table-container">
      <div class="observatori-table-header-row">
        <h3 class="observatori-table-title">
          <span class="observatori-table-title-inner">{t('dades.opCompTitle')}</span>
        </h3>
        <span class="observatori-table-subtitle">{t('dades.clickToSort')}</span>
      </div>
      <Show when={props.rows.length} fallback={<div class="observatori-empty-box">{t('dades.opCompEmpty')}</div>}>
        <TableScroll label={t('dades.opCompTitle')} hint>
          <table class="observatori-table">
            <caption class="sr-only">{t('dades.opCompTitle')}</caption>
            <thead>
              <tr>
                {header('agency', t('dades.colCompany'), 'sticky-col')}
                {header('linesCount', t('dades.viewRankingsCompact'), 'observatori-col-desktop')}
                {header('totalSamples', t('dades.colVisits'), 'observatori-col-desktop')}
                {header('avgDelay', t('dades.peakAvgDelay'))}
                {header('onTimePct', t('dades.colPunctualityIndex'))}
              </tr>
            </thead>
            <tbody>
              <For each={props.rows}>{(agency) => <Row agency={agency} showRules={props.showRules} onJump={props.onJump} />}</For>
            </tbody>
          </table>
        </TableScroll>
      </Show>
    </div>
  );
}
