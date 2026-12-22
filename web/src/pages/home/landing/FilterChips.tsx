/**
 * The chips under the hero: all, modes and operators, then the lines of the chosen one. The
 * first row is clipped to one line until expanded; what is clipped cannot be reached.
 */
import { createEffect, createMemo, createSignal, For, onSettled, Show } from 'solid-js';
import { ModalFocusManager } from '../../../shared/a11y/modal';
import { OverlayCoordinator } from '../../../shared/a11y/overlays';
import { t } from '../../../shared/i18n/runtime';
import { catalog } from '../state/catalog';
import { landingFilter, landingFilterNow, setLandingFilter } from '../state/landing';
import { filterOperatorKey, lineChips, mainChips, type Chip } from './filterModel';

/** Line chips shown before "+n more". */
const COLLAPSED = 24;
/** A search can match hundreds: the rest waits for "+n more". */
const SEARCHED = 96;

export interface FilterChipsProps {
  /** The first row is expanded over the hero. */
  open: boolean;
  onOpen: (open: boolean) => void;
}

/** Inert, hidden and marked: the chips that do not fit the collapsed row. One read, one write. */
function clip(wrap: HTMLElement, row: HTMLElement): void {
  const pills = [...row.querySelectorAll<HTMLElement>('.pill')];
  const collapsed = wrap.classList.contains('has-toggle') && !wrap.classList.contains('is-expanded');
  const right = collapsed ? row.getBoundingClientRect() : null;
  const clipped = pills.map((pill) => {
    if (!right || !(right.width > 0)) return false;
    const rect = pill.getBoundingClientRect();
    return rect.width > 0 && rect.right > right.right + 1;
  });
  const focused = document.activeElement;
  pills.forEach((pill, i) => {
    pill.inert = clipped[i]!;
    pill.classList.toggle('is-clipped', clipped[i]!);
    if (clipped[i]) {
      pill.setAttribute('tabindex', '-1');
      pill.setAttribute('aria-hidden', 'true');
    } else {
      pill.removeAttribute('tabindex');
      pill.removeAttribute('aria-hidden');
    }
  });
  if (pills.some((pill, i) => clipped[i] && pill === focused)) {
    wrap.querySelector<HTMLElement>('[data-op-row-toggle]')?.focus({ preventScroll: true });
  }
}

export function FilterChips(props: FilterChipsProps) {
  const [query, setQuery] = createSignal('');
  const [expanded, setExpanded] = createSignal(false);
  const main = createMemo(() => mainChips(catalog()));
  const lines = createMemo(() => lineChips(catalog(), landingFilter()));
  const hasToggle = () => main().length > 6;
  const matching = createMemo(() => {
    const q = query().trim().toLowerCase();
    return q ? lines().filter((c) => c.label.toLowerCase().includes(q) || String(c.title).toLowerCase().includes(q)) : lines();
  });
  const shown = createMemo(() => {
    const all = matching();
    const cap = query().trim() ? SEARCHED : COLLAPSED;
    if (expanded() || all.length <= cap) return all;
    const head = all.slice(0, cap);
    const chosen = all.find((c) => c.value === landingFilter());
    return chosen && !head.includes(chosen) ? [chosen, ...head.slice(0, cap - 1)] : head;
  });
  const searchLabel = () => t('filter.searchLines', { n: lines().length });
  const toggleLabel = () => (props.open ? t('filter.lessOperators') : t('filter.moreOperators'));
  let dock!: HTMLDivElement;
  let wrap!: HTMLDivElement;
  let row!: HTMLDivElement;
  let observer: ResizeObserver | null = null;
  // Read in handlers: a prop set this moment is only readable after the flush.
  let open = false;
  createEffect(() => props.open, (next) => { open = next; });

  // A choice the catalogue no longer offers goes back to "all".
  createEffect(
    () => [...main(), ...lines()].some((c) => c.value === landingFilter()),
    (known) => { if (!known) setLandingFilter('all'); },
  );

  // Measured by the observer, after layout: no forced reflow, and sizes changing (another
  // language, a narrower window, the view coming back) are caught too.
  const observe = () => {
    if (!observer) return;
    observer.disconnect();
    observer.observe(row);
    for (const pill of row.children) observer.observe(pill);
  };
  createEffect(() => [main(), props.open] as const, observe);

  const close = (focusToggle: boolean) => {
    props.onOpen(false);
    if (focusToggle) dock.querySelector<HTMLElement>('[data-op-row-toggle]')?.focus({ preventScroll: true });
  };

  onSettled(() => {
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(() => clip(wrap, row));
      observe();
    }
    const unregister = OverlayCoordinator.register('landing-op-row', { isOpen: () => open, close: () => close(false) });
    const outside = (e: MouseEvent) => {
      if (open && !e.composedPath().includes(dock)) close(false);
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || !open || e.defaultPrevented || ModalFocusManager.isOpen()) return;
      e.preventDefault();
      e.stopPropagation();
      close(true);
    };
    document.addEventListener('click', outside);
    document.addEventListener('keydown', escape);
    return () => {
      observer?.disconnect();
      document.removeEventListener('click', outside);
      document.removeEventListener('keydown', escape);
      unregister();
    };
  });

  const choose = (value: string) => {
    if (open) close(false);
    if (filterOperatorKey(landingFilterNow()) !== filterOperatorKey(value)) {
      setQuery('');
      setExpanded(false);
    }
    setLandingFilter(value);
  };

  const Pill = (pill: { chip: Chip; titled?: boolean }) => (
    <button type="button" class={['pill', { 'is-active': landingFilter() === pill.chip.value }]}
      aria-pressed={landingFilter() === pill.chip.value ? 'true' : 'false'} data-filter={pill.chip.value}
      title={pill.titled ? pill.chip.title : undefined} onClick={() => choose(pill.chip.value)}>{pill.chip.label}</button>
  );

  return (
    <div class="landing-filter-tabs">
      <div ref={dock} class={['pill-group', { 'is-op-expanded': hasToggle() && props.open }]} id="landing-filter-tabs" role="group" aria-label={t('index.filterMapAria')}>
        <div ref={wrap} class={['landing-op-row-wrap', { 'is-expanded': props.open, 'has-toggle': hasToggle() }]}>
          <div ref={row} class="landing-op-row">
            <For each={main()} keyed={(c) => c.value}>{(chip) => <Pill chip={chip()} />}</For>
          </div>
          <Show when={hasToggle()}>
            <button type="button" class="pill landing-op-row-toggle" data-op-row-toggle="1" aria-expanded={props.open ? 'true' : 'false'}
              aria-label={toggleLabel()} title={toggleLabel()}
              onClick={(e) => {
                if (!open) OverlayCoordinator.dismissAll('landing-op-row');
                props.onOpen(!open);
                e.currentTarget.focus({ preventScroll: true });
              }}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
            </button>
          </Show>
        </div>
        <Show when={lines().length}>
          <div class={['landing-op-subdock', { 'is-expanded': expanded() }]}>
            <Show when={lines().length > COLLAPSED}>
              <div class="landing-op-subdock-bar">
                <input type="search" class="landing-op-filter-input" data-op-line-filter="1" value={query()} placeholder={searchLabel()} aria-label={searchLabel()}
                  onInput={(e) => setQuery(e.currentTarget.value)} />
              </div>
            </Show>
            <div class="landing-op-subdock-pills">
              <Show when={matching().length} fallback={<span class="landing-op-empty">{t('filter.noMatchingLines')}</span>}>
                <For each={shown()} keyed={(c) => c.value}>{(chip) => <Pill chip={chip()} titled />}</For>
                <Show when={query().trim() ? matching().length > shown().length : matching().length > COLLAPSED}>
                  <button type="button" class="pill landing-op-more-btn" data-op-lines-toggle="1" onClick={() => setExpanded((v) => !v)}>
                    {expanded() ? t('filter.showFewerLines') : t('filter.showAllLines', { n: matching().length - shown().length })}
                  </button>
                </Show>
              </Show>
            </div>
          </div>
        </Show>
      </div>
    </div>
  );
}
