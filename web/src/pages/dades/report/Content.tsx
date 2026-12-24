/** The report panel: loading, error, or the scope's overview and rankings. */
import { createEffect, createSignal, Loading, Match, Show, Switch } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { lazyView } from '../../../shared/ui/lazyView';
import type { LineColors } from '../common/colors';
import { MoventisLines } from '../moventis/Lines';
import { Overview } from '../overview/Overview';
import type { DadesState } from '../state';
import type { ReportController } from './controller';
import type { ReportView } from './view';

const Rankings = lazyView(() => import('../rankings/Rankings'));
const MoventisExtras = lazyView(() => import('../moventis/Extras'));

export interface ContentProps {
  state: DadesState;
  report: ReportController;
  view: ReportView;
  colors: LineColors;
  onJump: (id: string) => void;
}

export function ReportContent(props: ContentProps) {
  // The rankings are built when first looked at, and kept.
  const [ranked, setRanked] = createSignal(false);
  createEffect(
    () => props.state.view() === 'rankings',
    (now) => {
      if (now) setRanked(true);
    },
  );
  const status = () => props.report.state().status;
  const error = () => {
    const s = props.report.state();
    return s.status === 'error' ? t('dades.reportLoadError', { err: s.message }) : null;
  };
  const rules = () => {
    const r = props.view.full()?.report;
    return r && 'railOp' in r ? { onTimeMaxMins: r.railOp.onTimeMaxMins, severeLateMins: r.railOp.severeLateMins } : {};
  };
  const moventisReport = () => {
    const r = props.view.full()?.report;
    return Boolean(r && 'isMoventis' in r && r.isMoventis);
  };
  const warming = () => {
    const m = props.view.model();
    return m?.kind === 'moventis-warming' ? m : null;
  };
  return (
    <Switch>
      <Match when={status() === 'loading' || props.view.model()?.kind === 'pending'}>
        <div class="u-state-box-lg">
          <span class="loading-spinner-inline" /> {t('dades.loadingServerReport')}
        </div>
      </Match>
      <Match when={status() === 'empty'}>
        <div class="u-state-box-lg">{t('dades.noReportData')}</div>
      </Match>
      <Match when={error()}>
        <div class="u-state-box-lg u-state-box-error">{error()}</div>
      </Match>
      <Match when={props.view.model()?.kind === 'rail-missing'}>
        <div class="u-state-box-lg u-state-box-error">{t('dades.railNoData')}</div>
      </Match>
      <Match when={warming()}>
        {(m) => (
          <>
            <p class="dades-rail-scope-note">{t('dades.movScopeNote')}</p>
            <p class="dades-mov-muted">{t('dades.movDelayWarming')}</p>
            <MoventisLines data={m().moventis} />
          </>
        )}
      </Match>
      <Match when={props.view.full()}>
        {(model) => (
          <>
            <Show when={props.view.others() !== 'here'}>
              <p class="dades-rail-scope-note" role="status" data-others={props.view.others()}>
                {t(props.view.others() === 'pending' ? 'dades.othersPending' : 'dades.othersMissing')}{' '}
                <Show when={props.view.others() === 'missing' && !props.report.busy()}>
                  <button type="button" class="pill" data-others-retry onClick={() => void props.report.load(props.state.hours())}>{t('dades.gpsRetry')}</button>
                </Show>
              </p>
            </Show>
            <Overview
              model={model()}
              hours={props.state.hours()}
              line={props.view.line()}
              hourlyOp={props.state.hourlyOp()}
              onHourlyOp={props.state.setHourlyOp}
              onJump={props.onJump}
              colors={props.colors}
            />
            <div class="dades-blk-rankings">
              <Show when={ranked()}>
                <Loading>
                  <Rankings state={props.state} view={props.view} colors={props.colors} rules={rules()} />
                </Loading>
              </Show>
            </div>
            <Show when={moventisReport()}>
              <Loading>
                <MoventisExtras data={props.report.moventis()} />
              </Loading>
            </Show>
          </>
        )}
      </Match>
    </Switch>
  );
}
