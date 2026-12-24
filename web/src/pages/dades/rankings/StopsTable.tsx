/** "Bottleneck stops" or all of them, with the stop by hour heatmap under the table. */
import { createMemo, For, Show } from 'solid-js';
import type { StopDelay } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { codeOf, lineOf, type LineColors } from '../common/colors';
import { LineBadge } from '../common/LineBadge';
import { SortHeader } from '../common/SortHeader';
import { TableScroll } from '../common/TableScroll';
import { dec, signedMin } from '../common/text';
import type { Ranked, SortState, SortTable } from '../report/rank';
import { groupStops, type Group } from './group';
import { Heatmap, type HeatRules } from './Heatmap';
import { StopRow } from './StopRow';
import { Rich } from '../common/Rich';

export interface StopsTableProps {
  ranked: Ranked;
  sort: SortState;
  onSort: (table: SortTable, column: string) => void;
  limit: number;
  onLimit: (limit: number) => void;
  mode: 'bottlenecks' | 'all';
  onMode: (mode: 'bottlenecks' | 'all') => void;
  grouped: boolean;
  onGrouped: (grouped: boolean) => void;
  filtered: boolean;
  colors: LineColors;
  rules: HeatRules;
}

function GroupRows(props: { group: Group; rank: Ranked['rank']; colors: LineColors }) {
  const g = () => props.group;
  const title = () =>
    lineOf(g().lineCode, g().agencyId)?.name || t('dades.lineNameFallback', { code: codeOf(g().lineCode, g().agencyId) });
  const average = () => (g().stops.reduce((sum, s) => sum + (Number(s.avgDelay) || 0), 0) / g().stops.length).toFixed(1);
  const rankOf = (s: StopDelay) => props.rank.get(s) ?? 0;
  const slowest = () => g().stops.reduce((a, b) => (rankOf(a) < rankOf(b) ? a : b));
  return (
    <>
      <tr class="observatori-group-header-row">
        <td colspan="7">
          <div class="observatori-group-header-content">
            <div class="observatori-group-header-left">
              <LineBadge class="observatori-line-badge" code={g().lineCode} agency={g().agencyId} colors={props.colors} />
              <span class="observatori-group-title">{title()}</span>
              <span class="observatori-group-count">({g().stops.length} {t(g().stops.length === 1 ? 'dades.stopOne' : 'dades.stopMany')})</span>
            </div>
            <div class="observatori-group-header-right">
              <span>
                {t('dades.groupAvgDelay')}{' '}
                <strong class={Number(average()) >= 3 ? 'u-text-danger' : 'u-text-warning'}>{signedMin(average(), ' min', { fixed: 1, dec: true })}</strong>
              </span>
              <span class="observatori-group-slowest">
                {t('dades.groupSlowest')} <strong class="u-text-brand">#{rankOf(slowest())}</strong> ({slowest().stopName})
              </span>
            </div>
          </div>
        </td>
      </tr>
      <For each={g().stops}>{(stop) => <StopRow stop={stop} rank={rankOf(stop)} colors={props.colors} />}</For>
    </>
  );
}

export function StopsTable(props: StopsTableProps) {
  const all = () => props.mode === 'all';
  const total = () => props.ranked.stops.length;
  const shown = createMemo(() => props.ranked.stops.slice(0, props.limit));
  const groups = createMemo(() => (props.grouped ? groupStops(shown(), t('dades.stopsOther')) : []));
  const rankOf = (s: StopDelay) => props.ranked.rank.get(s) ?? 0;
  const limit = () => props.ranked.bottleneckMins;
  const rule = () => (limit() === null ? t('dades.stopsNoticeBottlenecksMixed') : t('dades.stopsNoticeBottlenecks', { mins: dec(limit()) }));
  const others = () => {
    const what = { n: props.ranked.matchingPunctual, scope: props.filtered ? t('dades.stopsNoticeLine') : t('dades.stopsNoticeNet') };
    return limit() === null ? t('dades.stopsNoticePunctualMixed', what) : t('dades.stopsNoticePunctual', { ...what, mins: dec(limit()) });
  };
  const CutNote = () => (
    <Show when={props.ranked.cutFrom}>
      {(n) => <span class="observatori-filter-notice-sub" data-stops-cut>{t('dades.stopsNoticeCut', { n: n() })}</span>}
    </Show>
  );
  const title = () => t(all() ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks');
  const header = (column: string, label: string, cls?: string) => (
    <SortHeader table="worstStops" column={column} label={label} sort={props.sort} onSort={props.onSort} class={cls} />
  );
  const pill = (limit: number, active: () => boolean, label: () => string) => (
    <button type="button" class={['observatori-pill-btn', { active: active() }]} data-worst-limit={limit} onClick={() => props.onLimit(limit)}>
      {label()}
    </button>
  );
  const modePill = (mode: 'bottlenecks' | 'all', label: () => string, tip: () => string) => (
    <button type="button" class={['observatori-pill-btn', { active: props.mode === mode }]} data-toggle-stop-mode={mode} title={tip()} onClick={() => props.onMode(mode)}>
      {label()}
    </button>
  );

  return (
    <div class="observatori-table-container">
      <Show when={!all() && props.ranked.matchingPunctual > 0}>
        <div class="observatori-filter-notice">
          <div class="observatori-filter-notice-body">
            <div>
              <span><Rich text={rule()} /></span>{' '}
              <span class="observatori-filter-notice-sub"><Rich text={others()} /></span>
              <CutNote />
            </div>
          </div>
          <button type="button" class="observatori-action-btn btn-secondary btn-sm" data-toggle-stop-mode="all" onClick={() => props.onMode('all')}>
            <span>{t('dades.stopsViewAllBtn', { n: props.ranked.listedTotal })}</span>
          </button>
        </div>
      </Show>
      <Show when={all()}>
        <div class="observatori-filter-notice is-all">
          <div class="observatori-filter-notice-body">
            <div>
              <span><Rich text={t(props.ranked.cutFrom ? 'dades.stopsNoticeWorst' : 'dades.stopsNoticeAll', { n: total() })} /></span>
              <span class="observatori-filter-notice-sub">{t('dades.stopsNoticeAllCount', { n: props.ranked.listedBottlenecks })}</span>
              <CutNote />
            </div>
          </div>
          <button type="button" class="observatori-action-btn btn-secondary btn-sm" data-toggle-stop-mode="bottlenecks" onClick={() => props.onMode('bottlenecks')}>
            <span>{t('dades.stopsOnlyBottlenecksBtn', { n: props.ranked.listedBottlenecks })}</span>
          </button>
        </div>
      </Show>
      <div class="observatori-table-header-row">
        <h3 class="observatori-table-title">
          <span>{title()}</span>
          <span class="observatori-table-subtitle">{t('dades.showingOf', { shown: shown().length, total: total() })}</span>
        </h3>
        <div class="observatori-filter-toolbar">
          <div class="observatori-mode-toggle-group">
            {modePill('bottlenecks', () => t('dades.btnBottlenecks'), () => t('dades.btnBottlenecksTitle'))}
            {modePill('all', () => t('dades.btnAllStops'), () => t('dades.btnAllStopsTitle'))}
          </div>
          <label class="observatori-group-toggle" title={t('dades.groupByLineTitle')}>
            <input type="checkbox" id="observatori-group-by-line" checked={props.grouped} onChange={(e) => props.onGrouped(e.currentTarget.checked)} />
            <span>{t('dades.groupByLine')}</span>
          </label>
          <div class="observatori-filter-group" aria-label={t('dades.stopsFilterAria')}>
            <span class="observatori-filter-label">{t('dades.filterLabel')}</span>
            {pill(10, () => props.limit === 10, () => t('dades.topN', { n: 10 }))}
            {pill(25, () => props.limit === 25, () => t('dades.topN', { n: 25 }))}
            {pill(9999, () => props.limit >= 9999, () => t('dades.allCount', { n: total() }))}
          </div>
        </div>
      </div>
      <Show when={total()} fallback={<div class="observatori-empty-box">{t(all() ? 'dades.stopsEmptyAll' : 'dades.stopsEmptyBottlenecks')}</div>}>
        <TableScroll label={title()} hint>
          <table class="observatori-table">
            <caption class="sr-only">{title()}</caption>
            <thead>
              <tr>
                {header('overallRank', t(all() ? 'dades.colRankStop' : 'dades.colRankStopBottleneck'), 'sticky-col')}
                {header('lineCode', t('dades.contrastColLine'), 'observatori-col-desktop')}
                {header('agency', t('cmp.operator'), 'observatori-col-desktop')}
                {header('avgDelay', t('dades.peakAvgDelay'))}
                {header('severeLatePct', t('dades.colSeverePct'))}
                {header('criticalHourAvgDelay', t('dades.colCriticalHour'))}
                {header('maxDelay', t('dades.colMaxShort'), 'observatori-col-desktop')}
              </tr>
            </thead>
            <tbody>
              <Show
                when={props.grouped}
                fallback={<For each={shown()}>{(stop) => <StopRow stop={stop} rank={rankOf(stop)} colors={props.colors} />}</For>}
              >
                <For each={groups()} keyed={(g) => g.key}>{(group) => <GroupRows group={group()} rank={props.ranked.rank} colors={props.colors} />}</For>
              </Show>
            </tbody>
          </table>
        </TableScroll>
        <Show when={total() > props.limit}>
          <div class="dades-table-more-bar-attached">
            <button type="button" class="btn-primary observatori-action-btn" data-worst-limit={props.limit + 15} onClick={() => props.onLimit(props.limit + 15)}>
              {t('dades.showMore15', { shown: shown().length, total: total() })}
            </button>
            <button type="button" class="btn-secondary observatori-action-btn" data-worst-limit="9999" onClick={() => props.onLimit(9999)}>
              {t('dades.allCount', { n: total() })}
            </button>
          </div>
        </Show>
      </Show>
      <Heatmap stops={shown()} rules={props.rules} colors={props.colors} />
    </div>
  );
}
