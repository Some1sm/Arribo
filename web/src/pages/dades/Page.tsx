/** /dades: the delay and punctuality Observatori. */
import { createEffect, createMemo, createSignal, Loading, Show, untrack } from 'solid-js';
import { t } from '../../shared/i18n/runtime';
import { commonNs } from '../../shared/i18n/ns/common';
import { dadesNs } from '../../shared/i18n/ns/dades';
import { SkipLink } from '../../shared/ui/chrome';
import { lazyView } from '../../shared/ui/lazyView';
import { usePageTitle } from '../../shared/ui/mountPage';
import { createLineColors } from './common/colors';
import { GpsDeferred } from './gps/Deferred';
import { CompareDeferred } from './compare/Deferred';
import { CoverageNote } from './coverage/Note';
import { createDataHealth } from './health/controller';
import { busPanel, moventisPanel, railPanel } from './health/items';
import { DataHealthPanel, TimetablesPanel } from './health/Panel';
import { timetablePanel } from './health/timetables';
import { createLifecycle } from './lifecycle';
import { createOperators } from './operators/controller';
import { OperatorsSection } from './operators/Section';
import { Comparison } from './rankings/Comparison';
import { ReportContent } from './report/Content';
import { createReport } from './report/controller';
import { railOpInScope } from './report/model';
import { createReportView } from './report/view';
import { createScope, headerNetworks, scopeItems } from './scope';
import { BUS_HEAD, BusHead, type HeadInfo } from './shell/BusHead';
import { DadesFooter, DadesHeader } from './shell/Frame';
import { Hero } from './shell/Hero';
import { filterCodes, LineFilter } from './shell/LineFilter';
import { Methodology } from './shell/Methodology';
import { ScopeBar } from './shell/ScopeBar';
import { SearchBar } from './shell/SearchBar';
import { TABS, Toolbar } from './shell/Toolbar';
import { createDadesState, createUrlSync, isReportView, type View } from './state';

export const namespaces = [commonNs, dadesNs];

const Termometre = lazyView(() => import('./termometre/Panel'));
const Incidents = lazyView(() => import('./incidents/Panel'));
const Monthly = lazyView(() => import('./monthly/Panel'));

const spinner = () => (
  <div class="u-state-box-lg">
    <span class="loading-spinner-inline" />
  </div>
);

export default function DadesPage() {
  // The build renders the shell without a browser.
  const search = typeof window === 'undefined' ? '' : window.location.search;
  const state = createDadesState(search);
  const operators = createOperators(state.initial.hours);
  const scope = createScope(search, operators);
  const report = createReport();
  const health = createDataHealth();
  const colors = createLineColors(() => report.moventis()?.lines ?? []);
  const view = createReportView(state, report, scope);
  createUrlSync(state, { xarxa: scope.requested, lineActive: scope.busActive });
  const { catalog, catalogState, loadCatalog } = createLifecycle({ state, report, operators, scope, health, colors });

  const networks = createMemo(() => headerNetworks(operators.ops(), catalog(), scope.movEnabled()));
  usePageTitle(() => t(networks() ? 'dades.pageTitleMulti' : 'dades.pageTitle'));
  const items = createMemo(() => scopeItems(operators.ops(), scope.movEnabled(), t('ops.scopeAll')));

  createEffect(state.view, (current) => {
    document.body.dataset.dadesView = current;
    document.body.classList.toggle('dades-monthly-active', current === 'monthly');
  });
  createEffect(scope.dadesScope, (current) => {
    if (current) document.body.dataset.dadesScope = current;
    else delete document.body.dataset.dadesScope;
  });

  // Said to screen readers when the view changes, not on arrival.
  const [announced, setAnnounced] = createSignal('');
  let first = true;
  createEffect(state.view, (current: View) => {
    // Untracked: a language change does not announce the view again.
    if (!first) setAnnounced(untrack(() => TABS.find((tab) => tab.view === current)?.full()) ?? current);
    first = false;
  });

  const railOp = () => railOpInScope(report.network(), scope.dadesScope(), scope.id());
  const head = (): HeadInfo => {
    if (scope.dadesScope() === 'est') return { name: 'Moventis', tier: 'predicted', method: 'stop_predictions' };
    const op = railOp();
    return op ? { name: op.agency, tier: op.tier || 'measured', method: op.method ?? '' } : BUS_HEAD;
  };
  const healthPanel = createMemo(() => {
    if (scope.dadesScope() === 'est') return moventisPanel(report.moventis());
    const op = railOp();
    if (op) return railPanel(op, state.hours());
    const data = health.data();
    return data === undefined ? null : busPanel(data);
  });

  const timetables = createMemo(() => timetablePanel(health.data()?.gtfsFeeds));

  // The pills list Mataró's trackable lines; an unknown ?linia= is dropped.
  const codes = createMemo(() => filterCodes(colors.lines()));
  createEffect(
    () => ({ codes: codes(), line: state.line() }),
    ({ codes: known, line }) => {
      if (line && known.length >= 2 && !known.some((c) => c.toUpperCase() === line)) state.setLine('');
    },
  );

  const jump = (id: string) => {
    if (state.view() === 'signal') state.setView('overview');
    scope.set(id);
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };
  const recorded = createMemo(
    () => new Set(['mataro', ...(scope.movEnabled() ? ['moventis'] : []), ...operators.ops().filter((o) => o.tier !== 'timetable').map((o) => o.id)]),
  );
  const lockedGps = () => {
    const s = scope.dadesScope();
    return s === '' || s === 'all' ? null : s === 'bus' ? 'mataro' : s === 'est' ? 'moventis' : scope.id();
  };
  const panelClass = (name: View, extra: string) => [extra, 'dades-bus-only dades-tab-panel', { 'u-hidden': state.view() !== name }];

  return (
    <>
      <SkipLink />
      <DadesHeader />
      <main class="observatori-page-container" id="main-content" tabindex="-1">
        <Hero networks={networks()} />
        <ScopeBar scope={scope} items={items()} />
        <BusHead head={head()} />
        <Toolbar state={state} />
        <CoverageNote state={state} scope={scope} operators={operators.ops()} />
        <SearchBar state={state} />
        <LineFilter state={state} codes={codes()} hidden={!scope.busActive() || !isReportView(state.view())} />
        <Methodology />
        <DataHealthPanel panel={healthPanel()} colors={colors} />
        <Show when={state.view() === 'signal'}>
          <TimetablesPanel panel={timetables()} colors={colors} />
        </Show>
        <div id="dades-tab-status" class="sr-only" role="status" aria-live="polite" aria-atomic="true">{announced()}</div>

        <div class={panelClass('termometre', '')} id="journalism-termometre-container" role="tabpanel" aria-labelledby="btn-observatori-termometre">
          <Show when={state.view() === 'termometre'}>
            <Loading fallback={spinner()}>
              <Termometre />
            </Loading>
          </Show>
        </div>
        <div class={panelClass('incidents', '')} id="journalism-incidents-container" role="tabpanel" aria-labelledby="btn-observatori-incidents">
          <Show when={state.view() === 'incidents'}>
            <Loading fallback={spinner()}>
              <Incidents state={state} colors={colors} />
            </Loading>
          </Show>
        </div>
        <div class={panelClass('monthly', 'journalism-monthly-section')} id="journalism-monthly-container" role="tabpanel" aria-labelledby="btn-observatori-monthly">
          <Show when={state.view() === 'monthly'}>
            <Loading fallback={spinner()}>
              <Monthly state={state} colors={colors} />
            </Loading>
          </Show>
        </div>

        <div
          id="journalism-content-container"
          class={['dades-content-panel', { 'u-fill-screen': report.state().status === 'loading' }]}
          role="tabpanel"
          aria-labelledby={state.view() === 'rankings' ? 'tab-dades-rankings' : 'tab-dades-overview'}
          aria-busy={report.busy() ? 'true' : 'false'}
          style={{ display: isReportView(state.view()) ? undefined : 'none' }}
        >
          <ReportContent state={state} report={report} view={view} colors={colors} onJump={jump} />
        </div>

        <OperatorsSection controller={operators} scope={scope.id} onJump={jump} />

        <Show when={isReportView(state.view())}>
          <CompareDeferred state={state} colors={colors} recorded={recorded()} catalog={catalogState()} onCatalog={loadCatalog} />
        </Show>

        <Show when={!lockedGps() || ['mataro', 'moventis', 'amb', 'sagales', 'renfe_rodalies', 'fgc'].includes(lockedGps()!)}>
          <GpsDeferred hours={state.hours()} locked={lockedGps()} />
        </Show>

        <div class="dades-bus-only" id="journalism-operators-container">
          <Show when={view.ranked()}>
            {(ranked) => (
              <Comparison
                rows={ranked().agencies}
                sort={state.sorts().agencies}
                onSort={state.sortBy}
                showRules={(view.full()?.netOps.length ?? 0) > 0}
                onJump={jump}
              />
            )}
          </Show>
        </div>
      </main>
      <DadesFooter />
    </>
  );
}
