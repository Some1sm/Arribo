/** "Map filters": transport types, operators and single lines, applied as they are ticked. */
import { Portal } from '@solidjs/web';
import { createEffect, createMemo, createSignal, flush, For, onCleanup, Show, untrack } from 'solid-js';
import type { NetworkFilter } from '../../../../map/types';
import { ModalFocusManager } from '../../../../shared/a11y/modal';
import { t } from '../../../../shared/i18n/runtime';
import { catalog } from '../../state/catalog';
import { filterOptions, matchingLines, matchingOperators } from './filterCatalog';
import { EMPTY_FILTER, filterCount } from './filterStore';

const SEARCH_DEBOUNCE_MS = 120;
const MODES = [
  ['bus', 'netMap.modeBus'],
  ['rail', 'netMap.modeRail'],
  ['metro', 'netMap.modeMetro'],
  ['tram', 'netMap.modeTram'],
] as const;

export interface FilterDialogProps {
  open: boolean;
  filter: NetworkFilter;
  onChange: (filter: NetworkFilter) => void;
  onClose: () => void;
  /** The button that opened it: gets the focus back. */
  trigger: () => HTMLElement | null;
}

const toggled = (list: readonly string[], value: string, present: boolean): string[] =>
  present ? [...list.filter((v) => v !== value), value] : list.filter((v) => v !== value);

export default function FilterDialog(props: FilterDialogProps) {
  const [query, setQuery] = createSignal('');
  let modal: HTMLDivElement | undefined;
  let search: HTMLInputElement | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const options = createMemo(() => filterOptions(catalog()));
  const modes = createMemo(() => MODES.filter(([id, key]) => !query() || t(key).toLowerCase().includes(query()) || id.includes(query())));
  const operators = createMemo(() => matchingOperators(options(), query()));
  const lines = createMemo(() => matchingLines(options(), query(), props.filter.lines));
  const allSelected = () => operators().length > 0 && operators().every((o) => !props.filter.operators.includes(o.id));

  const toggleAll = () => {
    const ids = new Set(operators().map((o) => o.id));
    const kept = props.filter.operators.filter((id) => !ids.has(id));
    props.onChange({ ...props.filter, operators: allSelected() ? [...kept, ...ids] : kept });
  };

  /** A row that disappears once unticked must not take the focus with it. */
  const change = (next: NetworkFilter) => {
    const apply = props.onChange;
    const lineBoxes = () => [...(modal?.querySelectorAll<HTMLInputElement>('input[data-filter-kind="line"]') ?? [])];
    const at = lineBoxes().indexOf(document.activeElement as HTMLInputElement);
    // The row that took the removed one's place, else the last one left.
    const neighbour = () => (at < 0 ? undefined : lineBoxes()[at] ?? lineBoxes().at(-1)) ?? search;
    // Flushed at once, so that a removed row is gone when the focus is checked.
    ModalFocusManager.preserveFocus(modal, () => { apply(next); flush(); }, neighbour);
  };

  createEffect(
    () => props.open,
    (open) => {
      document.body.classList.toggle('network-map-filter-open', open);
      if (!open || !modal) return undefined;
      ModalFocusManager.open(modal, {
        initialFocus: () => search,
        fallbackFocus: untrack(() => props.trigger),
        trigger: untrack(() => props.trigger()),
        onClose: () => props.onClose(),
      });
      const opened = modal;
      return () => {
        clearTimeout(timer);
        // Leaving the landing page: the focus belongs to where the visitor went.
        ModalFocusManager.close(opened, { restoreFocus: document.body.classList.contains('is-landing-view') });
      };
    },
  );

  // The page is also rendered ahead on the build machine, where there is no document.
  onCleanup(() => {
    clearTimeout(timer);
    if (typeof document !== 'undefined') document.body.classList.remove('network-map-filter-open');
  });

  return (
    <Portal mount={document.body}>
      <div class="network-map-filter-modal" id="network-map-filter-modal" ref={(el) => { modal = el; }} hidden={!props.open}>
        <div class="network-map-filter-backdrop" id="network-map-filter-backdrop" hidden={!props.open} onClick={() => props.onClose()} />
        <div
          class="network-map-filter-menu"
          id="network-map-filter-menu"
          role="dialog"
          aria-modal="true"
          aria-label={t('netMap.filterTitle')}
          hidden={!props.open}
          onClick={(e) => e.stopPropagation()}
        >
          <div class="network-map-filter-head">
            <span class="network-map-filter-title">{t('netMap.filterTitle')}</span>
            <div class="network-map-filter-head-actions">
              <button
                type="button"
                class="btn btn-ghost btn-sm network-map-filter-reset"
                id="network-map-filter-reset"
                hidden={filterCount(props.filter) === 0}
                onClick={() => {
                  clearTimeout(timer);
                  if (search) search.value = '';
                  setQuery('');
                  change(EMPTY_FILTER);
                }}
              >
                {t('netMap.filterReset')}
              </button>
              <button type="button" class="network-map-filter-close" id="network-map-filter-close" aria-label={t('common.close')} onClick={() => props.onClose()}>
                ×
              </button>
            </div>
          </div>
          <div class="network-map-filter-search-wrap">
            <input
              type="search"
              class="network-map-filter-search"
              id="network-map-filter-search"
              placeholder={t('netMap.filterSearchPlaceholder')}
              autocomplete="off"
              ref={(el) => { search = el; }}
              onInput={(e) => {
                const value = e.currentTarget.value;
                clearTimeout(timer);
                timer = setTimeout(() => setQuery(value.trim().toLowerCase()), SEARCH_DEBOUNCE_MS);
              }}
            />
          </div>
          <div class="network-map-filter-body" id="network-map-filter-body">
            <div class="network-map-filter-section" id="network-map-filter-modes-section" hidden={modes().length === 0}>
              <div class="network-map-filter-label">{t('netMap.filterModes')}</div>
              <div class="network-map-filter-chips" id="network-map-filter-modes">
                <For each={modes()}>
                  {(mode) => {
                    const checked = () => !props.filter.modes.includes(mode[0]);
                    return (
                      <label class={['network-map-filter-chip', { 'is-checked': checked() }]}>
                        <input
                          type="checkbox"
                          data-filter-kind="mode"
                          data-filter-val={mode[0]}
                          checked={checked()}
                          onChange={(e) => change({ ...props.filter, modes: toggled(props.filter.modes, mode[0], !e.currentTarget.checked) })}
                        />
                        <span>{t(mode[1])}</span>
                      </label>
                    );
                  }}
                </For>
              </div>
            </div>
            <div class="network-map-filter-section" id="network-map-filter-ops-section" hidden={operators().length === 0}>
              <div class="network-map-filter-label-row">
                <div class="network-map-filter-label">{t('netMap.filterOperators')}</div>
                <button
                  type="button"
                  class="network-map-filter-toggle-all"
                  id="network-map-filter-ops-toggle-all"
                  data-action={allSelected() ? 'deselect' : 'select'}
                  onClick={toggleAll}
                >
                  {allSelected() ? t('netMap.deselectAll') : t('netMap.selectAll')}
                </button>
              </div>
              <div class="network-map-filter-list" id="network-map-filter-ops">
                <Show when={props.open}>
                  <For each={operators()} keyed={(o) => o.id}>
                    {(op) => (
                      <label class="network-map-filter-row">
                        <input
                          type="checkbox"
                          data-filter-kind="op"
                          data-filter-val={op().id}
                          checked={!props.filter.operators.includes(op().id)}
                          onChange={(e) => change({ ...props.filter, operators: toggled(props.filter.operators, op().id, !e.currentTarget.checked) })}
                        />
                        <span class="network-map-filter-row-name">{op().name}</span>
                      </label>
                    )}
                  </For>
                </Show>
              </div>
            </div>
            <div class="network-map-filter-section" id="network-map-filter-lines-section" hidden={lines().length === 0}>
              <div class="network-map-filter-label">{t('netMap.filterLines')}</div>
              <div class="network-map-filter-list" id="network-map-filter-lines">
                <Show when={props.open}>
                  <For each={lines()} keyed={(l) => l.key}>
                    {(line) => (
                      <label class="network-map-filter-row">
                        <input
                          type="checkbox"
                          data-filter-kind="line"
                          data-filter-val={line().key}
                          checked={props.filter.lines.includes(line().key)}
                          onChange={(e) => change({ ...props.filter, lines: toggled(props.filter.lines, line().key, e.currentTarget.checked) })}
                        />
                        <span class="network-map-filter-line-code">{line().code}</span>
                        <span class="network-map-filter-row-name">{line().name || line().agency}</span>
                      </label>
                    )}
                  </For>
                </Show>
              </div>
            </div>
            <div class="network-map-filter-empty" id="network-map-filter-empty" hidden={modes().length + operators().length + lines().length > 0}>
              {t('netMap.filterEmpty')}
            </div>
          </div>
          <div class="network-map-filter-foot">
            <span class="network-map-filter-saved">{t('netMap.filterSaved')}</span>
          </div>
        </div>
      </div>
    </Portal>
  );
}
