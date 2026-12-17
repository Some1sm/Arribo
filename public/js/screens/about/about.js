/**
 * About screen entrypoint (/sobre).
 */
import '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';
import { TransitPwa } from '../../shared/pwa.js';

export function bootAboutScreen() {
  TransitUtils?.initThemeToggle?.('#btn-page-theme-toggle');
  TransitPwa?.init?.();
  if (typeof TransitUtils?.fetchLines === 'function') {
    TransitUtils.fetchLines().then((data) => {
      if (data?.operators) TransitUtils.renderFooterSources?.(data.operators);
    }).catch(() => {});
  }
}

if (typeof document !== 'undefined' && document && typeof document.addEventListener === 'function') {
  document.addEventListener('DOMContentLoaded', bootAboutScreen);
}
