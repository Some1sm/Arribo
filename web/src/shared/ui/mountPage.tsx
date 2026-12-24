/** How every page starts. The HTML already holds the Catalan shell (prerendered at build). */
import { render, type JSX } from '@solidjs/web';
import { createEffect, Errored } from 'solid-js';
import { mountLiveRegions } from '../a11y/announce';
import { syncStickyHeaderOffset } from '../a11y/sticky';
import { initI18n, prepareI18n, type Namespace } from '../i18n/runtime';
import { meterWanted } from '../perf/wanted';
import { initPwa } from '../pwa';
import { initSettings } from '../settings';
import { failed } from './lazyView';
import { keepServed } from './served';

/** Keeps document.title in the current language. Call in the page component. */
export function usePageTitle(title: () => string): void {
  createEffect(title, (value) => {
    document.title = value;
  });
}

export function mountPage(page: { namespaces: readonly Namespace[]; default: () => JSX.Element }): () => void {
  if (meterWanted(location.search)) void import('../perf/meter').then((m) => m.startMeter()).catch(() => {});
  initSettings();
  void initI18n(page.namespaces);
  keepServed();
  // Replace the prerendered shell in the same task: nothing is painted in between.
  for (const el of [...document.body.children]) {
    if (el.tagName !== 'SCRIPT') el.remove();
  }
  const dispose = render(() => <Errored fallback={failed}><page.default /></Errored>, document.body);
  mountLiveRegions();
  syncStickyHeaderOffset();
  initPwa();
  return dispose;
}

/**
 * As mountPage, but lets the browser paint the prerendered shell first. For a page heavy enough
 * to hold the first paint back when all its files come from the cache.
 */
export function mountAfterPaint(page: Parameters<typeof mountPage>[0]): void {
  void prepareI18n(page.namespaces);
  let started = false;
  const start = () => {
    if (started) return;
    started = true;
    mountPage(page);
  };
  if (performance.getEntriesByType('paint').length || document.visibilityState === 'hidden') {
    start();
    return;
  }
  requestAnimationFrame(() => setTimeout(start));
  // No frame comes while the page is hidden.
  setTimeout(start, 200);
}
