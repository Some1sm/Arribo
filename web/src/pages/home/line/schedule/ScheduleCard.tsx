/** `#line-schedule-card`: the full timetable of the line, as a dock that folds on the desktop. */
import { createEffect, createSignal, onSettled, Show, untrack } from 'solid-js';
import { t } from '../../../../shared/i18n/runtime';
import { savedTargetStopId } from '../../state/line';
import { withLineMap } from '../../state/lineMap';
import { route } from '../../state/route';
import { mapExpanded, stopsMode } from '../stops/mode';
import { ScheduleView } from './ScheduleView';
import { followPage, scheduleState, scheduleSummary, selection, type ScheduleContext } from './store';

const DESKTOP = '(min-width: 1081px)';
const DOCK_KEY = 'arribo_schedule_dock';
/** On the desktop the dock lies over the map: folded until the visitor opens it, then as left. */
const startsFolded = (): boolean => {
  if (!globalThis.matchMedia?.(DESKTOP).matches) return false;
  try { return localStorage.getItem(DOCK_KEY) !== 'open'; } catch { return true; }
};

export const ScheduleCard = () => {
  const [folded, setFolded] = createSignal(startsFolded());
  let isFolded = untrack(folded);
  const page = followPage();

  createEffect(
    (): ScheduleContext => ({
      line: route().line,
      direction: route().direction,
      target: savedTargetStopId(),
      showing: !mapExpanded() || stopsMode() === 'schedule',
    }),
    (next) => page.step(next),
  );
  onSettled(() => page.dispose);

  function toggle(): void {
    isFolded = !isFolded;
    setFolded(isFolded);
    try { localStorage.setItem(DOCK_KEY, isFolded ? 'folded' : 'open'); } catch { /* this visit only */ }
    // The route stays framed in what the dock leaves free.
    if (window.matchMedia?.(DESKTOP).matches && document.body.classList.contains('is-active-line-view')) {
      withLineMap((map) => {
        map.refreshSize();
        map.fitRoute();
      });
    }
  }

  const summary = () => {
    const state = scheduleState();
    return state.status === 'ready' ? scheduleSummary(selection(state.data).day) : '';
  };
  const expanded = () => (folded() ? 'false' : 'true');

  return (
    <section
      class={['line-schedule-card', { 'is-collapsed': folded() }]} id="line-schedule-card" data-workspace-card="schedule"
      aria-label={t('line.modeScheduleTitle')} hidden={mapExpanded()}
    >
      <button type="button" class="line-schedule-handle" id="btn-schedule-dock-handle" aria-expanded={expanded()} aria-controls="line-schedule-under-map" aria-label={t('schedule.toggleAria')} onClick={toggle} />
      <div class="line-schedule-card-head">
        <h3 class="card-title">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><rect x="3" y="4" width="18" height="18" rx="2" ry="2" /><line x1="16" y1="2" x2="16" y2="6" /><line x1="8" y1="2" x2="8" y2="6" /><line x1="3" y1="10" x2="21" y2="10" /></svg>
          <span>{t('line.scheduleTitle')}</span>
        </h3>
        <span class="line-schedule-summary" id="line-schedule-summary">{summary()}</span>
        <button type="button" class="btn-schedule-dock-toggle" id="btn-toggle-schedule-dock" aria-expanded={expanded()} aria-controls="line-schedule-under-map" onClick={toggle}>
          <span id="schedule-dock-toggle-label">{t(folded() ? 'schedule.show' : 'schedule.hide')}</span>
          <svg class="schedule-toggle-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
        </button>
      </div>
      <div class="line-schedule-under-map" id="line-schedule-under-map">
        <Show when={!mapExpanded()}><ScheduleView /></Show>
      </div>
    </section>
  );
};
