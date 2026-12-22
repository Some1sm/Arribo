/** The incidents tab of Mataró's bus. */
import { createEffect, createSignal, flush, Loading, Match, onSettled, Show, Switch } from 'solid-js';
import type { IncidentsResponse } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { lazyView } from '../../../shared/ui/lazyView';
import { listCount } from './model';
import type { LineColors } from '../common/colors';
import { tablistKeys } from '../common/tablist';
import type { DadesState, IncidentMode } from '../state';
import { createIncidents, type IncidentsStatus } from './controller';
import { EdgeCases } from './EdgeCases';
import { IncidentHeader, IncidentKpis } from './Header';
import { AnomaliesSection, InvestigationSection } from './Investigation';
import type { InspectTarget } from './parts';
import { TopSection } from './Top';
import { TripsSection } from './Trips';

const Drilldown = lazyView(() => import('./drilldown/Drilldown'));

type Ready = Extract<IncidentsStatus, { kind: 'ready' }>;

function SubTabs(props: { data: IncidentsResponse; mode: IncidentMode; onMode: (mode: IncidentMode) => void }) {
  const min = () => props.data.summary?.minDelayThreshold || 5;
  const tabs = () => [
    { mode: 'top' as const, title: t('dades.incTabTop'), meta: `(${min()}–24 min) (${listCount(props.data.topIncidents)})` },
    { mode: 'investigation' as const, title: t('dades.incKpiUnusual'), meta: `(≥ 25 min) (${listCount(props.data.investigationIncidents)})` },
    { mode: 'trips' as const, title: t('dades.incTabTrips'), meta: `(${listCount(props.data.incidentTrips)})` },
  ];
  const Tab = (tab: { index: number }) => {
    const item = () => tabs()[tab.index]!;
    const on = () => props.mode === item().mode;
    return (
      <button
        type="button"
        class={['incident-view-mode-tab', { active: on() }]}
        data-incident-tab={item().mode}
        role="tab"
        aria-selected={on() ? 'true' : 'false'}
        aria-controls="incident-tab-panel"
        tabindex={on() ? '0' : '-1'}
        onClick={() => props.onMode(item().mode)}
      >
        <span>
          <span class="incident-tab-title">{item().title}</span> <span class="incident-tab-meta">{item().meta}</span>
        </span>
      </button>
    );
  };
  return (
    <div class="incident-view-mode-tabs-container" role="tablist" aria-label={t('dades.incTabAria')} onKeyDown={tablistKeys}>
      <Tab index={0} />
      <Tab index={1} />
      <Tab index={2} />
    </div>
  );
}

export default function IncidentsPanel(props: { state: DadesState; colors: LineColors }) {
  const incidents = createIncidents();
  const [target, setTarget] = createSignal<InspectTarget | null>(null);
  let trigger: HTMLElement | null = null;

  const close = () => {
    setTarget(null);
    flush();
    const back = trigger?.isConnected ? trigger : document.querySelector<HTMLElement>('.incident-view-mode-tab.active');
    trigger = null;
    back?.focus();
  };
  const inspect = (next: InspectTarget) => {
    if (!target()) trigger = document.activeElement as HTMLElement | null;
    setTarget(next);
  };
  const forget = () => {
    trigger = null;
    setTarget(null);
  };
  const setMode = (mode: IncidentMode) => {
    forget();
    props.state.setIncidentMode(mode);
    flush();
  };

  createEffect(
    () => ({ line: props.state.incidentLine(), hours: props.state.incidentHours() }),
    ({ line, hours }) => {
      forget();
      void incidents.load(line, hours);
    },
  );
  onSettled(() => incidents.dispose);

  const loading = () => {
    const s = incidents.status();
    return s.kind === 'loading' ? s : null;
  };
  const failed = () => {
    const s = incidents.status();
    return s.kind === 'error' ? s : null;
  };
  const ready = (): Ready | null => {
    const s = incidents.status();
    return s.kind === 'ready' ? s : null;
  };
  createEffect(loading, (busy) => {
    document.getElementById('journalism-incidents-container')?.setAttribute('aria-busy', busy ? 'true' : 'false');
  });

  const trips = () => setMode('trips');
  const detail = () => (
    <Show when={target()}>
      {(chosen) => (
        <Loading>
          <Drilldown target={chosen()} trips={ready()?.data.incidentTrips} onClose={close} onTrips={trips} />
        </Loading>
      )}
    </Show>
  );

  return (
    <Switch>
      <Match when={loading()}>
        {(status) => (
          <div class="inc-loading-box">
            <span class="loading-spinner-inline inc-loading-spinner" />
            <div class="inc-loading-title">{t('dades.incLoadingTitle')}</div>
            <div class="inc-loading-sub">
              {t('dades.incLoadingSub', {
                target: status().line === 'all' ? t('dades.incWholeNetwork') : status().line,
                retry: status().retrying ? t('dades.incRetrying') : '',
              })}
            </div>
          </div>
        )}
      </Match>
      <Match when={failed()}>
        {(status) => (
          <div class="inc-error-card">
            <div class="inc-error-icon">⏱️</div>
            <div class="inc-error-title">{t('dades.incErrTitle', { h: status().hours })}</div>
            <p class="inc-error-text">{t('dades.incErrText')}</p>
            <button type="button" class="btn-primary" id="btn-retry-incidents-tab" onClick={() => void incidents.load(status().line, status().hours, true)}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
                <path d="M23 4v6h-6" />
                <path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" />
              </svg>
              <span>{t('dades.incErrRetry')}</span>
            </button>
          </div>
        )}
      </Match>
      <Match when={ready()}>
        {(status) => (
          <>
            <IncidentHeader
              min={status().data.summary?.minDelayThreshold || 5}
              line={status().line}
              hours={status().hours}
              onLine={props.state.setIncidentLine}
              onHours={props.state.setIncidentHours}
            />
            <IncidentKpis data={status().data} />
            <SubTabs data={status().data} mode={props.state.incidentMode()} onMode={setMode} />
            <div id="incident-tab-panel" role="tabpanel">
              <Switch>
                <Match when={props.state.incidentMode() === 'top'}>
                  <TopSection data={status().data} hours={status().hours} colors={props.colors} onInspect={inspect} />
                  {detail()}
                  <InvestigationSection
                    standalone={false}
                    rows={status().data.investigationIncidents ?? []}
                    line={status().line}
                    hours={status().hours}
                    colors={props.colors}
                    onInspect={inspect}
                  />
                  <AnomaliesSection
                    rows={status().data.telemetryAnomalies ?? []}
                    line={status().line}
                    hours={status().hours}
                    colors={props.colors}
                    onInspect={inspect}
                  />
                </Match>
                <Match when={props.state.incidentMode() === 'investigation'}>
                  <InvestigationSection
                    standalone
                    rows={status().data.investigationIncidents ?? []}
                    line={status().line}
                    hours={status().hours}
                    colors={props.colors}
                    onInspect={inspect}
                  />
                  {detail()}
                </Match>
                <Match when={props.state.incidentMode() === 'trips'}>
                  <TripsSection trips={status().data.incidentTrips ?? []} colors={props.colors} />
                </Match>
              </Switch>
            </div>
            <EdgeCases list={status().data.edgeCases ?? []} hours={Number(status().data.snapshotRetentionHours) || 6} onInspect={inspect} />
            <Show when={props.state.incidentMode() === 'trips'}>{detail()}</Show>
          </>
        )}
      </Match>
    </Switch>
  );
}
