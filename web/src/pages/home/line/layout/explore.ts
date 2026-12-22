/** The wide map: panels step aside and cannot be reached, the page stays put, Escape returns. */
import { createEffect, onSettled } from 'solid-js';
import { ModalFocusManager } from '../../../../shared/a11y/modal';
import { explore, exploreNow, setExplore } from '../../state/explore';
import { withLineMap } from '../../state/lineMap';
import { syncBannerOffset, syncPhoneMetrics } from './metrics';

const HIDDEN = [
  '#view-active-line .line-selector-section', '#view-active-line .direction-bar', '#view-active-line .line-workspace-panel',
  '#view-active-line .corridor-section', '#mobile-sheet-tabs', '#line-schedule-card',
  '#upstream-outage-banner', '#route-disruption-banner', '#reorder-mode-banner', '.app-footer',
];

export function useExplore(): void {
  let scroll = 0;
  let applied = false;

  const apply = (on: boolean) => {
    if (on === applied) return;
    applied = on;
    const button = document.getElementById('btn-map-expand-width');
    if (on) {
      scroll = window.scrollY || 0;
      window.scrollTo?.(0, 0);
    }
    document.body.classList.toggle('is-line-map-explore', on);
    let trapped = false;
    for (const selector of HIDDEN) {
      const el = document.querySelector<HTMLElement>(selector);
      if (!el) continue;
      if (on && el.contains(document.activeElement)) trapped = true;
      el.inert = on;
    }
    if (trapped) button?.focus();
    syncBannerOffset();
    syncPhoneMetrics();
    withLineMap((map) => {
      map.refreshSize();
      map.fitRoute();
    });
    if (!on && scroll) {
      window.scrollTo?.(0, scroll);
      scroll = 0;
    }
  };

  createEffect(explore, apply);
  onSettled(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented || !exploreNow() || ModalFocusManager.isOpen()) return;
      setExplore(false);
      document.getElementById('btn-map-expand-width')?.focus();
    };
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('keydown', onKey);
      setExplore(false);
      apply(false);
    };
  });
}
