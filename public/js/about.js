(() => {
  'use strict';

  function initTheme() {
    let saved = 'dark';
    if (typeof window.TransitUtils?.getStoredTheme === 'function') {
      saved = window.TransitUtils.getStoredTheme();
    } else {
      try {
        const stored = typeof localStorage !== 'undefined' ? localStorage.getItem('arribo_theme') : null;
        if (stored === 'light' || stored === 'dark') saved = stored;
      } catch {}
    }
    document.documentElement.setAttribute('data-theme', saved);
    const btn = document.getElementById('btn-page-theme-toggle');
    btn?.addEventListener('click', () => {
      const cur = document.documentElement.getAttribute('data-theme') === 'light' ? 'light' : 'dark';
      const next = cur === 'light' ? 'dark' : 'light';
      document.documentElement.setAttribute('data-theme', next);
      if (typeof window.TransitUtils?.setStoredTheme === 'function') {
        window.TransitUtils.setStoredTheme(next);
      } else {
        try {
          if (typeof localStorage !== 'undefined') localStorage.setItem('arribo_theme', next);
        } catch {}
      }
    });
  }

  document.addEventListener('DOMContentLoaded', () => {
    initTheme();
    window.TransitPwa?.init?.();
    if (typeof window.TransitUtils?.fetchLines === 'function') {
      window.TransitUtils.fetchLines().then((data) => {
        if (data?.operators) window.TransitUtils.renderFooterSources?.(data.operators);
      }).catch(() => {});
    }
  });
})();
