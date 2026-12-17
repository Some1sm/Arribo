(() => {
  'use strict';

  document.addEventListener('DOMContentLoaded', () => {
    window.TransitUtils?.initThemeToggle?.('#btn-page-theme-toggle');
    window.TransitPwa?.init?.();
    if (typeof window.TransitUtils?.fetchLines === 'function') {
      window.TransitUtils.fetchLines().then((data) => {
        if (data?.operators) window.TransitUtils.renderFooterSources?.(data.operators);
      }).catch(() => {});
    }
  });
})();
