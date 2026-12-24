/** The view tabs, the period and the CSV downloads. */
import type { JSX } from '@solidjs/web';
import { For, Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { HOURS, usesPeriod, type DadesState, type View } from '../state';
import { tablistKeys } from '../common/tablist';
import { AlertIcon, DocumentIcon, DownloadIcon, OverviewIcon, RankingsIcon, SignalIcon, ThermometerIcon } from './icons';

export interface Tab {
  view: View;
  id: string;
  controls: string;
  icon: () => JSX.Element;
  title: () => string;
  full: () => string;
  compact: () => string;
  busOnly?: string;
}

export const TABS: readonly Tab[] = [
  { view: 'overview', id: 'tab-dades-overview', controls: 'journalism-content-container', icon: OverviewIcon, title: () => t('dades.viewOverviewTitle'), full: () => t('dades.viewOverview'), compact: () => t('dades.viewOverview') },
  { view: 'rankings', id: 'tab-dades-rankings', controls: 'journalism-content-container', icon: RankingsIcon, title: () => t('dades.viewRankingsTitle'), full: () => t('dades.viewRankings'), compact: () => t('dades.viewRankingsCompact') },
  { view: 'signal', id: 'tab-dades-signal', controls: 'gps-gaps-section', icon: SignalIcon, title: () => t('dades.viewSignalTitle'), full: () => t('dades.viewSignal'), compact: () => t('dades.viewSignalCompact') },
  { view: 'termometre', id: 'btn-observatori-termometre', controls: 'journalism-termometre-container', icon: ThermometerIcon, title: () => t('dades.tabTermometreTitle'), full: () => t('dades.tabTermometre'), compact: () => t('dades.tabTermometreCompact'), busOnly: 'termometre-tab' },
  { view: 'incidents', id: 'btn-observatori-incidents', controls: 'journalism-incidents-container', icon: AlertIcon, title: () => t('dades.tabIncidentsTitle'), full: () => t('dades.tabIncidents'), compact: () => t('dades.tabIncidentsCompact'), busOnly: 'incidents-tab' },
  { view: 'monthly', id: 'btn-observatori-monthly', controls: 'journalism-monthly-container', icon: DocumentIcon, title: () => t('dades.tabMonthlyTitle'), full: () => t('dades.tabMonthly'), compact: () => t('dades.tabMonthlyCompact'), busOnly: 'monthly-tab' },
];

const PERIODS = {
  24: { title: () => t('dades.tab24hTitle'), full: () => t('dades.incPeriod24h'), compact: () => t('dades.tab24hCompact') },
  48: { title: () => t('dades.tab48hTitle'), full: () => t('dades.incPeriod48h'), compact: () => t('dades.tab48hCompact') },
  168: { title: () => t('dades.tab7dTitle'), full: () => t('dades.incPeriod7d'), compact: () => t('dades.tab7dCompact') },
};

export function Toolbar(props: { state: DadesState }) {
  const tab = (tab: Tab) => {
    const active = () => props.state.view() === tab.view;
    return (
      <button
        type="button"
        class={['pill', 'line-filter-tab', tab.busOnly ? `${tab.busOnly} dades-bus-tool dades-bus-scope-only` : '', { active: active(), 'is-active': active() }]}
        id={tab.id}
        data-view={tab.busOnly ? undefined : tab.view}
        data-tab={tab.busOnly ? tab.view : undefined}
        role="tab"
        aria-selected={active() ? 'true' : 'false'}
        aria-controls={tab.controls}
        tabindex={active() ? '0' : '-1'}
        title={tab.title()}
        onClick={() => props.state.setView(tab.view)}
      >
        {tab.icon()}
        <span class="tab-text-full">{tab.full()}</span>
        <span class="tab-text-compact">{tab.compact()}</span>
        <Show when={tab.view === 'incidents'}>
          <span class="tab-badge-alert">≥5m</span>
        </Show>
      </button>
    );
  };
  const csv = (file: string) => `/api/analytics/export/${file}?hours=${props.state.shownHours()}&page=all`;
  return (
    <div class="observatori-toolbar">
      <div class="pill-group dades-view-tabs" id="dades-view-tabs" role="tablist" aria-label={t('dades.viewTabsAria')} onKeyDown={tablistKeys}>
        {TABS.slice(0, 3).map(tab)}
        <span class="tab-divider dades-bus-scope-only" aria-hidden="true" />
        {TABS.slice(3).map(tab)}
      </div>
      <div class="observatori-toolbar-right">
        <div class={['pill-group line-picker-filter-tabs', { 'u-hidden': !usesPeriod(props.state.view()) }]} id="journalism-timeframe-tabs" role="group" aria-label={t('dades.tabsAria')}>
          <For each={HOURS}>
            {(hours) => (
              <button
                type="button"
                class={['pill', 'line-filter-tab', { active: props.state.shownHours() === hours, 'is-active': props.state.shownHours() === hours }]}
                data-hours={hours}
                aria-pressed={props.state.shownHours() === hours ? 'true' : 'false'}
                title={PERIODS[hours].title()}
                onClick={() => props.state.choosePeriod(hours)}
              >
                <span class="tab-text-full">{PERIODS[hours].full()}</span>
                <span class="tab-text-compact">{PERIODS[hours].compact()}</span>
              </button>
            )}
          </For>
        </div>
        <div class={['observatori-csv-actions dades-bus-tool dades-bus-scope-only', { 'u-hidden': !usesPeriod(props.state.view()) }]}>
          <a href={csv('visits.csv')} class="btn btn-secondary btn-csv-export" download="" title={t('dades.csvVisitsTitle')}>
            <DownloadIcon />
            <span><span class="csv-word">CSV </span>{t('dades.csvVisits')}</span>
          </a>
          <a href={csv('csv')} class="btn btn-secondary btn-csv-export" download="" title={t('dades.csvSamplesTitle')}>
            <DownloadIcon />
            <span><span class="csv-word">CSV </span>{t('dades.csvSamples')}</span>
          </a>
        </div>
      </div>
    </div>
  );
}
