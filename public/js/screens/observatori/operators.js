/* Dades: per-operator punctuality for trains (Rodalies, FGC).
 * Reads /api/analytics/operators. Hidden while no train data is collected
 * (the GTFS-RT pollers are opt-in), so Mataró-only deployments look as before.
 * Classes and design tokens only: no inline styles (design_system_test). */
(function () {
  'use strict';
  const lang = () => (window.ArriboI18n ? window.ArriboI18n.lang : 'ca');
  const locale = () => (lang() === 'en' ? 'en-GB' : (lang() === 'es' ? 'es-ES' : 'ca-ES'));
  const R = window.ArriboOperatorsRender;

  const section = document.getElementById('operators-section');
  const body = document.getElementById('operators-body');
  const updated = document.getElementById('operators-updated');
  if (!section || !body) return;

  let hours = (() => {
    try {
      const h = parseInt(new URLSearchParams(window.location.search).get('h') || '', 10);
      return [24, 48, 168].includes(h) ? h : 24;
    } catch {
      return 24;
    }
  })();
  let loadSeq = 0;
  let loadAbort = null;
  let lastOps = [];
  let lastGeneratedAt = null;

  // Network scope: 'all', 'mataro' (the bus reports) or a train operator's
  // id. Kept in the URL (?xarxa=) so a scoped Dades can be shared.
  const scopeWrap = document.getElementById('dades-scope-wrap');
  const scopeDock = document.getElementById('dades-scope');
  let announcedScope = null; // the scope id last announced to the report (arribo:scope)
  let scopeExpanded = false;
  let scope = (() => {
    try { return new URLSearchParams(window.location.search).get('xarxa') || 'all'; } catch { return 'all'; }
  })();

  // Moventis (/api/moventis): followed when enabled; its own Dades scope
  // ("est": estimated buses, no delays yet).
  let movEnabled = false;
  let movLoaded = false;
  let opsLoaded = false; // the train operators' answer has arrived (applyScope then knows every id)
  const movSummaryReq = window.TransitUtils?.fetchMoventisSummary
    ? window.TransitUtils.fetchMoventisSummary(hours)
    : fetch(`/api/moventis?hours=${encodeURIComponent(hours)}&includeVehicles=false`).then(r => (r.ok ? r.json() : null));
  movSummaryReq.then(j => {
    movLoaded = true;
    movEnabled = Boolean(j && j.enabled);
    // Not before the train operators are known: an early call would drop a
    // train scope asked for in the URL (?xarxa=fgc).
    if (opsLoaded) {
      if (lastOps.length) render();
      else applyScope([]);
    }
  }).catch(() => { movLoaded = true; });

  function applyScope(ops) {
    const ids = ops.map(o => o.id).concat(movEnabled ? ['moventis'] : []);
    if (scope !== 'all' && scope !== 'mataro' && !ids.includes(scope) && (scope !== 'moventis' || movLoaded)) scope = 'all';
    const nextDadesScope = scope === 'all' ? 'all' : (scope === 'mataro' ? 'bus' : (scope === 'moventis' ? 'est' : 'rail'));
    const prevDadesScope = document.body.dataset.dadesScope;
    document.body.dataset.dadesScope = nextDadesScope;
    // Also between two train operators: the report shows the one chosen.
    if (prevDadesScope !== nextDadesScope || announcedScope !== scope) {
      announcedScope = scope;
      document.dispatchEvent(new CustomEvent('arribo:scope', { detail: { scope, dadesScope: nextDadesScope } }));
    }
    if (!scopeDock || !scopeWrap) return;
    const activeEl = document.activeElement;
    const hadToggleFocus = Boolean(activeEl?.closest?.('[data-dades-scope-toggle]'));
    const activeScopeBtn = hadToggleFocus ? null : activeEl?.closest?.('[data-dades-scope]');
    const focusedScope = activeScopeBtn ? activeScopeBtn.dataset.dadesScope : null;
    const dock = R.scopeDockHtml({ ops, movEnabled, scope, scopeExpanded });
    scopeExpanded = dock.expanded;
    scopeDock.innerHTML = dock.html;
    scopeWrap.hidden = false;
    R.restoreScopeFocus(scopeDock, { hadToggleFocus, focusedScope, scopeExpanded, extra: dock.extra });
  }

  function setScope(v) {
    scope = v;
    try {
      const url = new URL(window.location.href);
      if (v === 'all') url.searchParams.delete('xarxa'); else url.searchParams.set('xarxa', v);
      history.replaceState(null, '', url);
    } catch { /* the scope still applies to this view */ }
    render();
  }

  const escCss = (s) => (typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(s) : String(s));

  function setLineExpanded(agency, line, expanded) {
    if (!agency || !line) return;
    const sel = `[data-op-agency="${escCss(agency)}"][data-op-line="${escCss(line)}"]`;
    body.querySelector?.(sel)?.setAttribute?.('aria-expanded', String(Boolean(expanded)));
  }

  // Daily trend (the history kept beyond the 30-day raw retention,
  // /api/analytics/operators/history): one chart per operator card and one
  // for the open line. Days without data are drawn as gaps, never as zero.
  let trendDays = 30;
  let trendSeq = 0;
  let trendAbort = null;
  const trendData = new Map(); // "<agency>:<line>:<days>" -> { at, data }
  const trendPending = new Set();
  const trendFailed = new Set(); // keys whose last load failed (retried on the next refresh)
  const TREND_TTL_MS = 5 * 60 * 1000;
  const trendKey = (agency, line) => `${agency}:${line || ''}:${trendDays}`;
  const getTrendState = (agency, line) => {
    const key = trendKey(agency, line);
    return { data: trendData.get(key)?.data || null, failed: trendFailed.has(key) };
  };

  // Line drill-down: one open line at a time, kept across refreshes.
  let openLine = null;
  let lineSeq = 0;
  let lastLineData = null; // { key, data }: the open line's last payload, re-rendered on scope or language change
  const lineKey = () => (openLine ? `${openLine.agency}:${openLine.line}:${hours}` : '');
  const lineDetailFor = (data) => R.lineDetailHtml(data, {
    opMeta: lastOps.find(o => o.id === data.agencyId) || null,
    trendDays,
    getTrendState
  });

  function render() {
    const activeInBody = (typeof body.contains === 'function' && document.activeElement && body.contains(document.activeElement)) ? document.activeElement : null;
    const focusSel = activeInBody?.dataset?.opLine
      ? `[data-op-agency="${escCss(activeInBody.dataset.opAgency || '')}"][data-op-line="${escCss(activeInBody.dataset.opLine)}"]`
      : (activeInBody?.dataset?.opTrendDays ? `[data-op-trend-days="${escCss(activeInBody.dataset.opTrendDays)}"]` : null);
    applyScope(lastOps);
    const shown = scope === 'all' || scope === 'mataro' ? lastOps : lastOps.filter(o => o.id === scope);
    const rendered = R.renderOperatorsBody(shown, { openLine, trendDays, getTrendState });
    body.classList.toggle('op-grid-grouped', rendered.needsGrouping);
    body.innerHTML = rendered.html;
    if (openLine && !shown.some(o => o.id === openLine.agency && o.tier !== 'timetable')) {
      openLine = null;
      lastLineData = null;
    }
    if (openLine && lastLineData && lastLineData.key === lineKey()) {
      const host = document.getElementById(`op-line-detail-${openLine.agency}`);
      if (host) host.innerHTML = lineDetailFor(lastLineData.data);
    }
    R.applyBarHeights(body);
    if (focusSel) body.querySelector?.(focusSel)?.focus?.();
    loadTrends();
  }

  function fillTrend(agency, line) {
    const host = document.getElementById(line ? `op-trend-line-${agency}` : `op-trend-${agency}`);
    if (!host || (line && host.dataset.line !== line)) return;
    const activeInHost = (typeof host.contains === 'function' && document.activeElement && host.contains(document.activeElement))
      ? document.activeElement
      : null;
    const focusedDays = activeInHost?.dataset?.opTrendDays ? String(trendDays) : null;
    const state = getTrendState(agency, line);
    host.innerHTML = R.trendHtml(state.data, state.failed, trendDays);
    R.applyBarHeights(host);
    if (focusedDays) {
      host.querySelector?.(`[data-op-trend-days="${escCss(focusedDays)}"]`)?.focus?.();
    }
  }

  async function loadTrend(agency, line, { forceFill = false } = {}) {
    const key = trendKey(agency, line);
    const hit = trendData.get(key);
    const isFresh = Boolean(hit && Date.now() - hit.at < TREND_TTL_MS);
    if (forceFill) fillTrend(agency, line);
    if (isFresh || trendPending.has(key)) return;
    trendPending.add(key);
    try {
      const q = `agency=${encodeURIComponent(agency)}${line ? `&line=${encodeURIComponent(line)}` : ''}&days=${trendDays}`;
      const res = await fetch(`/api/analytics/operators/history?${q}`);
      const data = await res.json();
      if (!res.ok || !data || !data.success) throw new Error(`HTTP ${res.status}`);
      trendFailed.delete(key);
      trendData.set(key, { at: Date.now(), data });
      if (trendData.size > 40) trendData.delete(trendData.keys().next().value);
    } catch {
      // A stale chart stays as it was; one never loaded says it failed.
      if (!trendData.has(key)) trendFailed.add(key);
    }
    trendPending.delete(key);
    if (key === trendKey(agency, line)) fillTrend(agency, line);
  }

  function loadTrends() {
    const shown = scope === 'all' || scope === 'mataro' ? lastOps : lastOps.filter(o => o.id === scope);
    shown.filter(o => o.tier !== 'timetable' && o.hasHistory !== false).forEach(o => loadTrend(o.id, ''));
    if (openLine) {
      const op = lastOps.find(o => o.id === openLine.agency);
      if (!op || op.hasHistory !== false) loadTrend(openLine.agency, openLine.line);
    }
  }

  async function switchTrendDays(targetDays) {
    const seq = ++trendSeq;
    trendAbort?.abort();
    trendAbort = null;

    const shown = scope === 'all' || scope === 'mataro' ? lastOps : lastOps.filter(o => o.id === scope);
    const histOps = shown.filter(o => o.tier !== 'timetable' && o.hasHistory !== false);
    const now = Date.now();
    const isFresh = (agency) => {
      const hit = trendData.get(trendKey(agency, ''));
      return Boolean(hit && now - hit.at < TREND_TTL_MS);
    };

    histOps.forEach(o => fillTrend(o.id, ''));
    if (openLine) {
      const op = lastOps.find(o => o.id === openLine.agency);
      if (!op || op.hasHistory !== false) loadTrend(openLine.agency, openLine.line, { forceFill: true });
    }

    const missingOps = histOps.filter(o => !isFresh(o.id));
    if (!missingOps.length) return;

    trendAbort = typeof AbortController === 'function' ? new AbortController() : null;
    try {
      const res = await fetch(
        `/api/analytics/operators?hours=${hours}&trendDays=${targetDays}`,
        trendAbort ? { signal: trendAbort.signal } : undefined
      );
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      if (seq !== trendSeq || trendDays !== targetDays) return;
      const ops = Array.isArray(data.operators) ? data.operators : [];
      const fetchedAt = Date.now();
      const populated = new Set();
      for (const op of ops) {
        if (op && op.trend && op.id) {
          const tk = trendKey(op.id, '');
          trendData.set(tk, { at: fetchedAt, data: op.trend });
          trendFailed.delete(tk);
          if (trendData.size > 40) trendData.delete(trendData.keys().next().value);
          populated.add(op.id);
        }
      }
      for (const op of missingOps) {
        if (populated.has(op.id)) {
          fillTrend(op.id, '');
        } else {
          loadTrend(op.id, '');
        }
      }
    } catch (err) {
      if (err?.name === 'AbortError' || seq !== trendSeq || trendDays !== targetDays) return;
      for (const op of missingOps) {
        const tk = trendKey(op.id, '');
        if (!trendData.has(tk)) trendFailed.add(tk);
        fillTrend(op.id, '');
      }
    }
  }

  async function loadLine() {
    if (!openLine) return;
    const seq = ++lineSeq;
    const { agency, line } = openLine;
    const host = document.getElementById(`op-line-detail-${agency}`);
    if (host && !host.innerHTML) host.innerHTML = `<p class="op-empty">${window.TransitUtils.esc(window.TransitUtils.t('ops.loading'))}</p>`;
    try {
      const res = await fetch(`/api/analytics/operators/line?agency=${encodeURIComponent(agency)}&line=${encodeURIComponent(line)}&hours=${hours}`);
      const data = await res.json();
      if (seq !== lineSeq || !openLine || openLine.agency !== agency || openLine.line !== line) return;
      const el = document.getElementById(`op-line-detail-${agency}`);
      if (!el) return;
      el.innerHTML = data.success ? lineDetailFor(data) : `<p class="op-empty">${window.TransitUtils.esc(window.TransitUtils.t('ops.lineError'))}</p>`;
      R.applyBarHeights(el);
      if (data.success) {
        lastLineData = { key: lineKey(), data };
        loadTrend(agency, line);
      }
    } catch {
      if (seq !== lineSeq) return;
      const el = document.getElementById(`op-line-detail-${agency}`);
      if (el) el.innerHTML = `<p class="op-empty">${window.TransitUtils.esc(window.TransitUtils.t('ops.lineError'))}</p>`;
    }
  }

  body.addEventListener('click', ev => {
    const days = ev.target.closest('[data-op-trend-days]');
    if (days) {
      const nextDays = Number(days.dataset.opTrendDays) === 90 ? 90 : 30;
      trendDays = nextDays;
      switchTrendDays(nextDays);
      return;
    }
    if (ev.target.closest('[data-op-line-close]')) {
      const prev = openLine;
      openLine = null;
      lastLineData = null;
      lineSeq++;
      if (prev) {
        setLineExpanded(prev.agency, prev.line, false);
        const prevHost = document.getElementById(`op-line-detail-${prev.agency}`);
        if (prevHost) prevHost.innerHTML = '';
      }
      return;
    }
    const btn = ev.target.closest('[data-op-line]');
    if (!btn) return;
    const prev = openLine;
    const next = { agency: btn.dataset.opAgency, line: btn.dataset.opLine };
    const closing = Boolean(prev && prev.agency === next.agency && prev.line === next.line);
    if (prev) {
      setLineExpanded(prev.agency, prev.line, false);
      const prevHost = document.getElementById(`op-line-detail-${prev.agency}`);
      if (prevHost) prevHost.innerHTML = '';
    }
    lastLineData = null;
    if (closing) {
      openLine = null;
      lineSeq++;
      btn.setAttribute?.('aria-expanded', 'false');
      return;
    }
    openLine = next;
    setLineExpanded(next.agency, next.line, true);
    btn.setAttribute?.('aria-expanded', 'true');
    const nextHost = document.getElementById(`op-line-detail-${next.agency}`);
    if (nextHost && nextHost.innerHTML) nextHost.innerHTML = '';
    loadLine();
  });

  scopeDock?.addEventListener('click', ev => {
    const toggle = ev.target.closest('[data-dades-scope-toggle]');
    if (toggle) {
      scopeExpanded = !scopeExpanded;
      R.syncScopeToggle(scopeDock, toggle, scopeExpanded);
      return;
    }
    const btn = ev.target.closest('[data-dades-scope]');
    if (btn) setScope(btn.dataset.dadesScope);
  });

  // Catalog operators (/api/lines), for their short names in the page header.
  let catalogOps = null;
  const wordHeader = (ops) => R.wordHeader({ ops, catalogOps, movEnabled });

  function updateTimestamp() {
    if (updated && lastGeneratedAt) {
      updated.textContent = new Date(lastGeneratedAt).toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' });
    }
  }

  let pollTimer = null;
  let lastFetchAt = 0;

  function syncPeriodButtons() {
    section.querySelectorAll('[data-op-hours]').forEach(b => {
      const on = Number(b.dataset.opHours) === hours;
      b.classList.toggle('is-active', on);
      b.setAttribute('aria-pressed', on ? 'true' : 'false');
    });
  }

  function ensurePolling(active) {
    if (active && !pollTimer) {
      pollTimer = setInterval(() => { if (!document.hidden) load(); }, 120000);
    } else if (!active && pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  async function load() {
    const seq = ++loadSeq;
    loadAbort?.abort();
    loadAbort = typeof AbortController === 'function' ? new AbortController() : null;
    trendSeq++;
    trendAbort?.abort();
    trendAbort = null;
    lastFetchAt = Date.now();
    try {
      const res = await fetch(
        `/api/analytics/operators?hours=${hours}&trendDays=${trendDays}`,
        loadAbort ? { signal: loadAbort.signal } : undefined
      );
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      if (seq !== loadSeq) return;
      const ops = Array.isArray(data.operators) ? data.operators : [];
      const active = ops.some(o => o.visits > 0 || o.feed || o.tier === 'timetable');
      opsLoaded = true;
      section.hidden = !active;
      ensurePolling(active);
      if (!active && movEnabled) {
        // No train data, but Moventis is followed: the scope selector still
        // offers it (the train section stays hidden).
        lastOps = [];
        applyScope([]);
        return;
      }
      if (!active) {
        if (scopeWrap) scopeWrap.hidden = true;
        if (document.body.dataset.dadesScope !== undefined) {
          delete document.body.dataset.dadesScope;
          scope = 'mataro';
          announcedScope = null;
          document.dispatchEvent(new CustomEvent('arribo:scope', { detail: { scope: 'mataro', dadesScope: '' } }));
        }
        return;
      }
      const fetchedAt = Date.now();
      for (const op of ops) {
        if (op && op.trend && op.id) {
          const tk = trendKey(op.id, '');
          trendData.set(tk, { at: fetchedAt, data: op.trend });
          trendFailed.delete(tk);
        }
      }
      lastOps = ops;
      lastGeneratedAt = data.generatedAt || fetchedAt;
      syncPeriodButtons();
      render();
      wordHeader(ops);
      loadLine();
      updateTimestamp();
    } catch (err) {
      if (err?.name === 'AbortError' || seq !== loadSeq) return;
      if (!opsLoaded) section.hidden = false;
      if (!section.hidden) body.innerHTML = `<p class="op-empty">${window.TransitUtils.esc(window.TransitUtils.t('ops.loadError'))}</p>`;
    }
  }

  section.addEventListener('click', ev => {
    const btn = ev.target.closest('[data-op-hours]');
    if (!btn) return;
    hours = Number(btn.dataset.opHours) || 24;
    syncPeriodButtons();
    load();
  });

  document.addEventListener('arribo:set-scope', ev => {
    const next = ev.detail?.scope;
    if (next) setScope(next);
  });

  window.addEventListener?.('popstate', () => {
    try {
      const next = new URLSearchParams(window.location.search).get('xarxa') || 'all';
      if (next !== scope) {
        scope = next;
        render();
      }
    } catch {}
  });

  // One period for the whole page: the report toolbar's (24 h, 48 h, 7 days).
  document.addEventListener('arribo:dades-hours', ev => {
    const h = Number(ev.detail?.hours);
    if (![24, 48, 168].includes(h) || h === hours) return;
    hours = h;
    syncPeriodButtons();
    load();
  });

  document.addEventListener('arribo:lang', () => {
    if (!lastOps.length) return;
    render();
    wordHeader(lastOps);
    updateTimestamp();
  });

  // Line colours (GTFS route_color / route_text_color) for the badges, from the catalog.
  const linesReq = window.TransitUtils?.fetchLines
    ? window.TransitUtils.fetchLines()
    : fetch('/api/lines').then(r => (r.ok ? r.json() : null));
  linesReq.then(j => {
    if (j && Array.isArray(j.lines)) window.TransitUtils?.applyLineColors?.(j.lines);
    if (j && Array.isArray(j.operators)) { catalogOps = j.operators; if (lastOps.length) wordHeader(lastOps); }
  }).catch(() => {});

  load();
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden && !section.hidden && Date.now() - lastFetchAt >= 15000) load();
  });
})();
