/** The "Línies i Parades" view. */
import { Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import type { LineColors } from '../common/colors';
import type { ReportView } from '../report/view';
import type { DadesState } from '../state';
import { LinesTable } from './LinesTable';
import { StopsTable } from './StopsTable';
import type { HeatRules } from './heat';

export default function Rankings(props: { state: DadesState; view: ReportView; colors: LineColors; rules: HeatRules }) {
  const s = () => props.state;
  const toggle = (active: () => boolean, label: () => string, choose: () => void, data: Record<string, string>) => (
    <button type="button" class={['observatori-pill-btn', { active: active() }]} {...data} onClick={choose}>
      {label()}
    </button>
  );
  return (
    <Show when={props.view.ranked()}>
      {(ranked) => (
        <>
          <Show when={props.view.full()?.isAllScope}>
            <div class="dades-rankings-bar">
              <div class="dades-rankings-bar-group">
                <div class="observatori-mode-toggle-group">
                  {toggle(() => s().tier() === 'measured', () => t('dades.tierFilterMeasured'), () => s().setTier('measured'), { 'data-ranking-tier': 'measured' })}
                  {toggle(() => s().tier() === 'all', () => t('dades.tierFilterAll'), () => s().setTier('all'), { 'data-ranking-tier': 'all' })}
                </div>
              </div>
              <div class="dades-rankings-bar-group">
                <div class="observatori-mode-toggle-group">
                  {toggle(() => s().minVisitsOnly(), () => t('dades.minVisitsOn', { n: props.view.threshold() }), () => s().setMinVisitsOnly(true), { 'data-toggle-min-visits': '1' })}
                  {toggle(() => !s().minVisitsOnly(), () => t('dades.minVisitsOff'), () => s().setMinVisitsOnly(false), { 'data-toggle-min-visits': '0' })}
                </div>
              </div>
            </div>
          </Show>
          <LinesTable rows={ranked().lines} sort={s().sorts().mostDelayed} onSort={s().sortBy} limit={s().linesLimit()} onLimit={s().setLinesLimit} />
          <StopsTable
            ranked={ranked()}
            sort={s().sorts().worstStops}
            onSort={s().sortBy}
            limit={s().worstLimit()}
            onLimit={s().setWorstLimit}
            mode={s().stopsMode()}
            onMode={s().setStopsMode}
            grouped={s().grouped()}
            onGrouped={s().setGrouped}
            filtered={Boolean(s().text().trim() || props.view.line())}
            colors={props.colors}
            rules={props.rules}
          />
        </>
      )}
    </Show>
  );
}
