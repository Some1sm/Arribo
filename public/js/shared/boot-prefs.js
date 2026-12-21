/** CSP-safe head bootstrap: theme, theme-color, locale preload, 200 ms paint gate. */
(() => {
  'use strict';
  const d = document;
  const r = d.documentElement;
  const ds = r.dataset;
  const L = 'light';
  const get = k => { try { return localStorage.getItem(k); } catch {} };

  const t = ['arribo_theme', 'bad_amb_theme', 'transit-theme'].map(get).find(v => v === L || v === 'dark')
    || (matchMedia?.('(prefers-color-scheme:light)').matches ? L : 'dark');
  ds.theme = t;

  d.querySelectorAll('meta[name=theme-color]').forEach((m, i) => {
    m.content = t === L ? '#f3f4f6' : '#111315';
    if (i) m.remove();
    else m.removeAttribute('media');
  });

  const ok = /^(ca|es|en)$/;
  const N = navigator;
  let l = get('arribo_lang');
  if (!ok.test(l)) {
    l = (N.languages?.length ? N.languages : [N.language])
      .map(x => `${x || ''}`.toLowerCase().split(/[-_]/)[0])
      .find(x => ok.test(x)) || 'ca';
  }
  r.lang = l;
  if (l === 'ca') return;

  ds.i18nPending = '1';
  setTimeout(() => delete ds.i18nPending, 200);
  const v = d.currentScript?.src?.match(/\?.*$/)?.[0] || '';
  const ns = new Set((ds.i18nNamespaces || '').split(/\s+/).filter(x => /^(common|main|dades|plan|static)$/.test(x)));
  for (const n of ns.size ? ns : ['common']) {
    d.head.append(Object.assign(d.createElement('link'), { rel: 'preload', as: 'script', href: `/js/i18n/${n}/${l}.js${v}` }));
  }
})();
