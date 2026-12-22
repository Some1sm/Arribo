/**
 * Layout state of the sidebar: the mobile bottom sheet, the search form that collapses into a
 * one-line summary, and the "more options" part. Focus leaves a part before it is hidden.
 */
import { flush } from 'solid-js';
import { box } from './box';
import { containsFocus, focusWithin } from './focus';

export type SheetState = 'peek' | 'split' | 'expanded';

export const isNarrow = () => window.innerWidth <= 768;

export interface SheetHooks {
  /** The sheet hides or shows the form at once. */
  changed: (state: SheetState) => void;
  /** The height transition is over: the map and open lists can measure again. */
  settled: (state: SheetState) => void;
}

export function createSheet(hooks: SheetHooks) {
  const state = box<SheetState>('split');
  const narrow = box(false);
  /** `initial`: untouched, the stylesheet decides. */
  const form = box<'initial' | 'form' | 'summary'>('initial');
  const options = box(false);
  const refs: { sidebar?: HTMLElement; wrapper?: HTMLElement; summary?: HTMLElement; search?: HTMLElement; fields?: HTMLElement; options?: HTMLElement } = {};
  let timer: ReturnType<typeof setTimeout> | undefined;

  const rescueFocus = (next: SheetState) => {
    if (isNarrow() && next === 'peek' && containsFocus(refs.wrapper)) {
      focusWithin(refs.sidebar, ['btn-sheet-map', 'btn-sheet-split', 'btn-sheet-routes', 'page-planner-origin']);
    }
  };

  function set(next: SheetState): void {
    rescueFocus(next);
    state.set(next);
    narrow.set(isNarrow());
    hooks.changed(next);
    clearTimeout(timer);
    timer = setTimeout(() => hooks.settled(next), 320);
  }

  function showForm(): void {
    const had = containsFocus(refs.summary);
    form.set('form');
    flush();
    if (had) focusWithin(refs.fields, ['page-planner-origin']);
  }

  function expandSearch(): void {
    showForm();
    if (isNarrow()) set('expanded');
  }

  /** After a search, a phone shows the summary instead of the form. */
  function collapseSearch(hasResults: boolean): void {
    if (!hasResults || !isNarrow()) {
      showForm();
      return;
    }
    const had = containsFocus(refs.fields);
    form.set('summary');
    flush();
    if (had) focusWithin(refs.summary, ['btn-trip-edit', 'btn-expand-search']);
  }

  return {
    state,
    narrow,
    form,
    options,
    refs,
    set,
    expandSearch,
    collapseSearch,
    toggleOptions(): void {
      const open = !options.now;
      options.set(open);
      if (!open) return;
      set('expanded');
      setTimeout(() => refs.options?.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' }), 60);
    },
    resized(): void {
      if (!isNarrow() && form.now !== 'initial') showForm();
      else if (!isNarrow()) form.set('form');
      rescueFocus(state.now);
      narrow.set(isNarrow());
    },
    dispose: () => clearTimeout(timer),
  };
}

export type Sheet = ReturnType<typeof createSheet>;
