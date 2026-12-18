/* Dades: URL network scope state, scope pill rendering, focus restoration,
 * and multi-network page header wording. Attaches helpers to window.__ArriboOperators. */
(function () {
  'use strict';

  const list = xs => (window.ArriboI18n ? window.ArriboI18n.list(xs) : (xs.length <= 1 ? (xs[0] || '') : `${xs.slice(0, -1).join(', ')} i ${xs[xs.length - 1]}`));

  function readScopeFromUrl() {
    try { return new URLSearchParams(window.location.search).get('xarxa') || 'all'; } catch { return 'all'; }
  }

  function writeScopeToUrl(v) {
    try {
      const url = new URL(window.location.href);
      if (v === 'all') url.searchParams.delete('xarxa'); else url.searchParams.set('xarxa', v);
      history.replaceState(null, '', url);
    } catch { /* the scope still applies to this view */ }
  }

  function focusEl(el) {
    if (!el || typeof el.focus !== 'function') return;
    try {
      el.focus({ preventScroll: true });
    } catch {
      try { el.focus(); } catch { /* ignore focus errors */ }
    }
  }

  function applyScope(state, ops, { scopeDock, scopeWrap }) {
    const ids = ops.map(o => o.id).concat(state.movEnabled ? ['moventis'] : []);
    if (state.scope !== 'all' && state.scope !== 'mataro' && !ids.includes(state.scope) && (state.scope !== 'moventis' || state.movLoaded)) {
      state.scope = 'all';
    }
    const nextDadesScope = state.scope === 'all' ? 'all' : (state.scope === 'mataro' ? 'bus' : (state.scope === 'moventis' ? 'est' : 'rail'));
    const prevDadesScope = document.body.dataset.dadesScope;
    document.body.dataset.dadesScope = nextDadesScope;
    // Also between two train operators: the report shows the one chosen.
    if (prevDadesScope !== nextDadesScope || state.announcedScope !== state.scope) {
      state.announcedScope = state.scope;
      document.dispatchEvent(new CustomEvent('arribo:scope', { detail: { scope: state.scope, dadesScope: nextDadesScope } }));
    }
    if (!scopeDock || !scopeWrap) return;
    const activeEl = document.activeElement;
    const hadToggleFocus = Boolean(activeEl?.closest?.('[data-dades-scope-toggle]'));
    const activeScopeBtn = hadToggleFocus ? null : activeEl?.closest?.('[data-dades-scope]');
    const focusedScope = activeScopeBtn ? activeScopeBtn.dataset.dadesScope : null;
    const opWeight = (o) => {
      const obs = Number(o?.observations || o?.summary?.observations || 0);
      const vehicles = Number(o?.trains || o?.vehicles || 0);
      const lineCount = Array.isArray(o?.lines) ? o.lines.length : 0;
      return obs || (vehicles * 100) || lineCount;
    };
    const rankedNetworks = [
      ['mataro', 'Mataró Bus', 1e9],
      ...ops.map(o => [o.id, o.shortName || o.name, opWeight(o)]),
      ...(state.movEnabled ? [['moventis', 'Moventis', 1]] : [])
    ].sort((a, b) => b[2] - a[2]);
    const items = [['all', window.TransitUtils.t('ops.scopeAll')], ...rankedNetworks.map(([v, label]) => [v, label])];
    const MAX_PRIMARY = 3;
    const primary = items.slice(0, MAX_PRIMARY);
    const extra = items.slice(MAX_PRIMARY);
    const activeInExtra = extra.some(([v]) => v === state.scope);
    if (activeInExtra) state.scopeExpanded = true;
    const renderPill = ([v, label], { inert = false } = {}) => {
      const on = v === state.scope;
      const tabindexAttr = inert ? ' tabindex="-1"' : '';
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-dades-scope="${window.TransitUtils.esc(v)}"${tabindexAttr}>${window.TransitUtils.esc(label)}</button>`;
    };
    const toggleLabel = window.TransitUtils.t(state.scopeExpanded ? 'ops.scopeLess' : 'ops.scopeMore');
    const toggleHtml = extra.length
      ? `<button type="button" class="pill dades-scope-toggle${state.scopeExpanded ? ' is-open' : ''}" data-dades-scope-toggle="1" aria-expanded="${state.scopeExpanded}" aria-controls="dades-scope-extra" aria-label="${window.TransitUtils.esc(toggleLabel)}" title="${window.TransitUtils.esc(toggleLabel)}"><svg class="dades-scope-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="9 6 15 12 9 18"/></svg></button>`
      : '';
    const extraHtml = extra.length
      ? `<span id="dades-scope-extra" class="dades-scope-extra${state.scopeExpanded ? ' is-open' : ''}" aria-hidden="${!state.scopeExpanded}"${state.scopeExpanded ? '' : ' inert'}>${extra.map(item => renderPill(item, { inert: !state.scopeExpanded })).join('')}</span>`
      : '';
    scopeDock.innerHTML = `${primary.map(item => renderPill(item)).join('')}${toggleHtml}${extraHtml}`;
    scopeWrap.hidden = false;
    if (hadToggleFocus) {
      focusEl(scopeDock.querySelector?.('[data-dades-scope-toggle]'));
    } else if (focusedScope && typeof CSS !== 'undefined' && CSS.escape) {
      const nextBtn = scopeDock.querySelector?.(`[data-dades-scope="${CSS.escape(focusedScope)}"]`);
      const toggleBtn = scopeDock.querySelector?.('[data-dades-scope-toggle]');
      const isCollapsedExtra = !state.scopeExpanded && extra.some(([v]) => v === focusedScope);
      if (isCollapsedExtra && toggleBtn) {
        focusEl(toggleBtn);
      } else if (nextBtn && nextBtn.getAttribute?.('tabindex') !== '-1') {
        focusEl(nextBtn);
      } else if (toggleBtn) {
        focusEl(toggleBtn);
      }
    }
  }

  function toggleScopeExpanded(state, { scopeDock, toggle }) {
    state.scopeExpanded = !state.scopeExpanded;
    const toggleLabel = window.TransitUtils.t(state.scopeExpanded ? 'ops.scopeLess' : 'ops.scopeMore');
    toggle.classList.toggle('is-open', state.scopeExpanded);
    toggle.setAttribute('aria-expanded', String(state.scopeExpanded));
    toggle.setAttribute('aria-label', toggleLabel);
    toggle.setAttribute('title', toggleLabel);
    const extraEl = scopeDock.querySelector('.dades-scope-extra');
    if (extraEl) {
      const activeInExtra = !state.scopeExpanded && Boolean(
        document.activeElement && (
          extraEl.contains?.(document.activeElement)
          || document.activeElement.closest?.('.dades-scope-extra') === extraEl
        )
      );
      extraEl.classList.toggle('is-open', state.scopeExpanded);
      extraEl.setAttribute('aria-hidden', String(!state.scopeExpanded));
      extraEl.inert = !state.scopeExpanded;
      if (state.scopeExpanded) extraEl.removeAttribute?.('inert');
      else extraEl.setAttribute?.('inert', '');
      const extraBtns = typeof extraEl.querySelectorAll === 'function'
        ? extraEl.querySelectorAll('[data-dades-scope]')
        : [];
      for (const extraBtn of extraBtns) {
        if (state.scopeExpanded) extraBtn.removeAttribute?.('tabindex');
        else extraBtn.setAttribute?.('tabindex', '-1');
      }
      if (activeInExtra) focusEl(toggle);
    }
  }

  // With train data the page header names every network shown and says where
  // each figure comes from; without it the static Mataró wording stays.
  function wordHeader(ops, { movEnabled, catalogOps }) {
    const withData = new Set(ops.filter(o => o.visits > 0 || o.feed || o.tier === 'timetable').map(o => o.id));
    if (movEnabled) withData.add('moventis');
    if (!withData.size) return;
    const named = (catalogOps || []).filter(o => o.trackable !== false || withData.has(o.id));
    if (!named.length) return;
    const short = o => o.shortName || o.name;
    const names = named.map(short);
    if (movEnabled && !named.some(o => o.id === 'moventis')) names.push('Moventis');
    const buses = named.filter(o => o.trackable !== false).map(short);
    const trains = named.filter(o => o.trackable === false).map(short);
    const eyebrow = document.getElementById('dades-eyebrow');
    if (eyebrow) {
      eyebrow.removeAttribute('data-i18n');
      eyebrow.textContent = window.TransitUtils.t('ops.headerEyebrow', { ops: names.join(' · ') });
    }
    const intro = document.getElementById('dades-intro');
    if (intro && trains.length) {
      intro.removeAttribute('data-i18n');
      intro.textContent = window.TransitUtils.t('ops.headerIntro', { buses: list(buses), trains: list(trains) });
    }
    document.title = window.TransitUtils.t('dades.pageTitleMulti');
  }

  Object.assign((window.__ArriboOperators = window.__ArriboOperators || {}), {
    readScopeFromUrl,
    writeScopeToUrl,
    applyScope,
    toggleScopeExpanded,
    wordHeader
  });
})();
