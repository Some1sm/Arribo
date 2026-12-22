/** `.stops-browser-card`: the line's stops as a schematic, a list, or (wide map) the timetable. */
import { createEffect, createMemo, createSignal, For, onSettled, Show } from 'solid-js';
import { t } from '../../../../shared/i18n/runtime';
import { lineFailed, lineView, loadingLine } from '../../state/line';
import { ScheduleView } from '../schedule/ScheduleView';
import { mapExpanded, setStopsMode, stopsMode, watchMapExpanded, type StopsMode } from './mode';
import { Schematic } from './Schematic';
import { sharedLinkTaker } from './sharedLink';
import { StopList } from './StopList';
import { bothDirections } from './stops';

const TABS = [
  { mode: 'schematic', label: 'line.modeSchematic', title: 'line.modeSchematicTitle', panel: 'stops-schematic-scroll' },
  { mode: 'list', label: 'line.modeList', title: 'line.modeListTitle', panel: 'stops-list-scroll' },
  { mode: 'schedule', label: 'line.modeSchedule', title: 'line.modeScheduleTitle', panel: 'stops-schedule-scroll' },
] as const;

export const StopsCard = () => {
  const [query, setQuery] = createSignal('');
  const wanted = createMemo(() => query().toLowerCase().trim());
  // The list is built the first time it is asked for, and kept.
  const listUsed = createMemo<boolean>((used) => Boolean(used) || stopsMode() === 'list');
  const link = sharedLinkTaker(setQuery);
  let card!: HTMLDivElement;
  let input!: HTMLInputElement;

  const total = createMemo(() => {
    const view = lineView();
    if (!view) return '--';
    const groups = bothDirections(view.data, view.direction);
    if (!groups) return String(view.data.stops?.length ?? 0);
    const counts = groups.map((g) => g.stops.length);
    return `${counts.reduce((a, b) => a + b, 0)} (${counts.join(' + ')})`;
  });

  createEffect(
    () => (loadingLine() ? null : lineView()),
    (view) => { if (view) link.take(view); },
  );
  // The first match of a search comes into view in the diagram.
  createEffect(
    () => [wanted(), stopsMode()] as const,
    ([q, mode]) => {
      if (q && mode === 'schematic') card.querySelector('.schematic-match')?.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' });
    },
  );
  onSettled(() => {
    const unwatch = watchMapExpanded();
    return () => {
      unwatch();
      link.dispose();
    };
  });

  function onTabKey(event: KeyboardEvent): void {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
    const tabs = [...(event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>('.btn-stops-view-mode')].filter((tab) => !tab.hidden);
    const at = tabs.indexOf((event.target as Element).closest('button') as HTMLButtonElement);
    if (tabs.length < 2 || at === -1) return;
    event.preventDefault();
    const next = tabs[
      event.key === 'ArrowRight' ? (at + 1) % tabs.length
        : event.key === 'ArrowLeft' ? (at - 1 + tabs.length) % tabs.length
          : event.key === 'Home' ? 0 : tabs.length - 1
    ]!;
    setStopsMode(next.dataset['mode'] as StopsMode);
    next.focus();
  }

  function clear(focus: boolean): void {
    setQuery('');
    if (focus) input.focus();
  }

  return (
    <div ref={card} class="stops-browser-card" data-workspace-card="stops">
      <div class="stops-card-header-row">
        <h3 class="card-title stops-browser-title">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><line x1="8" y1="6" x2="21" y2="6" /><line x1="8" y1="12" x2="21" y2="12" /><line x1="8" y1="18" x2="21" y2="18" /><line x1="3" y1="6" x2="3.01" y2="6" /><line x1="3" y1="12" x2="3.01" y2="12" /><line x1="3" y1="18" x2="3.01" y2="18" /></svg>
          <span><span>{t('line.stops')}</span> (<span id="stops-total-count">{total()}</span>)</span>
        </h3>
        <div class="stops-view-mode-pills" id="stops-view-mode-pills" role="tablist" aria-label={t('line.viewModeAria')} onKeyDown={onTabKey}>
          <For each={TABS}>
            {(tab) => (
            <button
              type="button" class={['btn-map-control', 'btn-stops-view-mode', { active: stopsMode() === tab.mode }]}
              id={`btn-stops-mode-${tab.mode}`} data-mode={tab.mode} role="tab" aria-selected={stopsMode() === tab.mode ? 'true' : 'false'}
              aria-controls={tab.panel} tabindex={stopsMode() === tab.mode ? 0 : -1} title={t(tab.title)}
              hidden={tab.mode === 'schedule' && !mapExpanded()} onClick={() => setStopsMode(tab.mode)}
            >
              <span>{t(tab.label)}</span>
            </button>
            )}
          </For>
        </div>
        <div class="stops-card-dir-pills" id="stops-card-dir-pills" />
      </div>

      <div class="stops-search-wrapper" hidden={stopsMode() === 'schedule'}>
        <input
          ref={input} type="text" id="stop-search-input" class="stops-search-input" value={query()}
          placeholder={t(stopsMode() === 'list' ? 'stops.searchList' : 'stops.searchSchematic')} aria-label={t('line.stopSearchAria')}
          onInput={(e) => setQuery(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === 'Escape') clear(false); }}
        />
        <button
          type="button" id="btn-clear-stop-search" class="btn-clear-search u-hidden" style={{ display: wanted() ? 'flex' : undefined }}
          title={t('line.clearSearch')} aria-label={t('line.clearSearch')} onClick={() => clear(true)}
        >✕</button>
      </div>

      <Show when={lineFailed() && !lineView() && stopsMode() !== 'schedule'}><div class="sched-empty" role="status">{t('stops.failed')}</div></Show>
      <Schematic shown={stopsMode() === 'schematic'} query={wanted()} />
      <Show when={listUsed()} fallback={<div class="stops-list-scroll u-hidden" id="stops-list-scroll" />}>
        <StopList shown={stopsMode() === 'list'} query={wanted()} />
      </Show>
      <div class="stops-schedule-scroll" id="stops-schedule-scroll" hidden={stopsMode() !== 'schedule'}>
        <Show when={mapExpanded() && stopsMode() === 'schedule'}><ScheduleView /></Show>
      </div>
    </div>
  );
};
