/** How every page starts. The HTML already holds the Catalan shell (prerendered at build). */
import { render, type JSX } from '@solidjs/web';
import { createEffect } from 'solid-js';
import { mountLiveRegions } from '../a11y/announce';
import { syncStickyHeaderOffset } from '../a11y/sticky';
import { initI18n, type Namespace } from '../i18n/runtime';
import { initPwa } from '../pwa';
import { initSettings } from '../settings';

/** Keeps document.title in the current language. Call in the page component. */
export function usePageTitle(title: () => string): void {
  createEffect(title, (value) => {
    document.title = value;
  });
}

export function mountPage(page: { namespaces: readonly Namespace[]; default: () => JSX.Element }): () => void {
  initSettings();
  void initI18n(page.namespaces);
  // Replace the prerendered shell in the same task: nothing is painted in between.
  for (const el of [...document.body.children]) {
    if (el.tagName !== 'SCRIPT') el.remove();
  }
  const dispose = render(() => <page.default />, document.body);
  mountLiveRegions();
  syncStickyHeaderOffset();
  initPwa();
  return dispose;
}
