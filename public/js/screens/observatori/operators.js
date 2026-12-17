/**
 * Dades: per-operator punctuality controller for trains & interurban operators.
 * Reads /api/analytics/operators. Hidden while no train data is collected.
 */
import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';
import {
  applyBarHeights,
  lineDetailHtml,
  operatorCard,
  renderTierGroup,
  trendHtml
} from './operators-render.js';

const esc = (v) => TransitUtils.esc(v);
const t = (key, vars) => (ArriboI18n ? ArriboI18n.t(key, vars) : key);
const list = xs => (ArriboI18n ? ArriboI18n.list(xs) : (xs.length <= 1 ? (xs[0] || '') : `${xs.slice(0, -1).join(', ')} i ${xs[xs.length - 1]}`));
const lang = () => (ArriboI18n ? ArriboI18n.lang : 'ca');
const locale = () => (lang() === 'en' ? 'en-GB' : (lang() === 'es' ? 'es-ES' : 'ca-ES'));

export function initOperators() {
  const section = document.getElementById('operators-section');
  const body = document.getElementById('operators-body');
  const updated = document.getElementById('operators-updated');
  if (!section || !body) return;
  if (section.dataset.operatorsInitialized === '1') return;
  section.dataset.operatorsInitialized = '1';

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

  const scopeWrap = document.getElementById('dades-scope-wrap');
  const scopeDock = document.getElementById('dades-scope');
  let announcedScope = null;
  let scopeExpanded = false;
  let scope = (() => {
    try { return new URLSearchParams(window.location.search).get('xarxa') || 'all'; } catch { return 'all'; }
  })();

  let movEnabled = false;
  let movLoaded = false;
  let opsLoaded = false;
  const movSummaryReq = TransitUtils?.fetchMoventisSummary
    ? TransitUtils.fetchMoventisSummary(hours)
    : fetch(`/api/moventis?hours=${encodeURIComponent(hours)}&includeVehicles=false`).then(r => (r.ok ? r.json() : null));
  movSummaryReq.then(j => {
    movLoaded = true;
    movEnabled = Boolean(j && j.enabled);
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
    if (prevDadesScope !== nextDadesScope || announcedScope !== scope) {
      announcedScope = scope;
      document.dispatchEvent(new CustomEvent('arribo:scope', { detail: { scope, dadesScope: nextDadesScope } }));
    }
    if (!scopeDock || !scopeWrap) return;
    const activeScopeBtn = document.activeElement?.closest?.('[data-dades-scope]');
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
      ...(movEnabled ? [['moventis', 'Moventis', 1]] : [])
    ].sort((a, b) => b[2] - a[2]);
    const items = [['all', t('ops.scopeAll')], ...rankedNetworks.map(([v, label]) => [v, label])];
    const MAX_PRIMARY = 3;
    const primary = items.slice(0, MAX_PRIMARY);
    const extra = items.slice(MAX_PRIMARY);
    const activeInExtra = extra.some(([v]) => v === scope);
    if (activeInExtra) scopeExpanded = true;
    const renderPill = ([v, label]) => {
      const on = v === scope;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-dades-scope="${esc(v)}">${esc(label)}</button>`;
    };
    const toggleHtml = extra.length
      ? `<button type="button" class="pill dades-scope-toggle${scopeExpanded ? ' is-open' : ''}" data-dades-scope-toggle="1" aria-expanded="${scopeExpanded}" title="${esc(t(scopeExpanded ? 'ops.scopeLess' : 'ops.scopeMore'))}"><svg class="dades-scope-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="9 6 15 12 9 18"/></svg></button>`
      : '';
    const extraHtml = extra.length
      ? `<span class="dades-scope-extra${scopeExpanded ? ' is-open' : ''}" aria-hidden="${!scopeExpanded}">${extra.map(renderPill).join('')}</span>`
      : '';
    scopeDock.innerHTML = `${primary.map(renderPill).join('')}${toggleHtml}${extraHtml}`;
    scopeWrap.hidden = false;
    if (focusedScope && typeof CSS !== 'undefined' && CSS.escape) {
      const nextBtn = scopeDock.querySelector?.(`[data-dades-scope="${CSS.escape(focusedScope)}"]`);
      nextBtn?.focus?.();
    }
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

  let trendDays = 30;
  const trendData = new Map();
  const trendPending = new Set();
  const trendFailed = new Set();
  const TREND_TTL_MS = 5 * 60 * 1000;
  const trendKey = (agency, line) => `${agency}:${line || ''}:${trendDays}`;

  let openLine = null;
  let lineSeq = 0;
  let lastLineData = null;
  const lineKey = () => (openLine ? `${openLine.agency}:${openLine.line}:${hours}` : '');

  const cardCtx = () => ({ openLine, trendData, trendKey, trendDays });

  function render() {
    const activeInBody = (typeof body.contains === 'function' && document.activeElement && body.contains(document.activeElement)) ? document.activeElement : null;
    const escCss = (s) => (typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(s) : String(s));
    const focusSel = activeInBody?.dataset?.opLine
      ? `[data-op-agency="${escCss(activeInBody.dataset.opAgency || '')}"][data-op-line="${escCss(activeInBody.dataset.opLine)}"]`
      : (activeInBody?.dataset?.opTrendDays ? `[data-op-trend-days="${escCss(activeInBody.dataset.opTrendDays)}"]` : null);
    applyScope(lastOps);
    const shown = scope === 'all' || scope === 'mataro' ? lastOps : lastOps.filter(o => o.id === scope);
    const predicted = shown.filter(o => o.tier === 'predicted');
    const timetable = shown.filter(o => o.tier === 'timetable');
    const measured = shown.filter(o => o.tier !== 'predicted' && o.tier !== 'timetable');
    const needsGrouping = predicted.length > 0 || (timetable.length > 0 && measured.length > 0);
    body.classList.toggle('op-grid-grouped', needsGrouping);
    const ctx = cardCtx();
    if (needsGrouping) {
      body.innerHTML = [
        renderTierGroup('measured', measured, 'tier.groupMeasured', '', ctx),
        renderTierGroup('predicted', predicted, 'tier.groupPredicted', 'tier.predictedNote', ctx),
        renderTierGroup('timetable', timetable, 'tier.groupTimetable', '', ctx)
      ].join('');
    } else {
      body.innerHTML = shown.map(o => operatorCard(o, ctx)).join('');
    }
    if (openLine && !shown.some(o => o.id === openLine.agency && o.tier !== 'timetable')) {
      openLine = null;
      lastLineData = null;
    }
    if (openLine && lastLineData && lastLineData.key === lineKey()) {
      const host = document.getElementById(`op-line-detail-${openLine.agency}`);
      if (host) host.innerHTML = lineDetailHtml(lastLineData.data, { lastOps, trendData, trendFailed, trendKey, trendDays });
    }
    applyBarHeights(body);
    if (focusSel) body.querySelector?.(focusSel)?.focus?.();
    loadTrends();
  }

  function fillTrend(agency, line) {
    const host = document.getElementById(line ? `op-trend-line-${agency}` : `op-trend-${agency}`);
    if (!host || (line && host.dataset.line !== line)) return;
    const hit = trendData.get(trendKey(agency, line));
    host.innerHTML = trendHtml(hit ? hit.data : null, trendFailed.has(trendKey(agency, line)), trendDays);
    applyBarHeights(host);
  }

  async function loadTrend(agency, line) {
    const key = trendKey(agency, line);
    const hit = trendData.get(key);
    fillTrend(agency, line);
    if ((hit && Date.now() - hit.at < TREND_TTL_MS) || trendPending.has(key)) return;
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

  async function loadLine() {
    if (!openLine) return;
    const seq = ++lineSeq;
    const { agency, line } = openLine;
    const host = document.getElementById(`op-line-detail-${agency}`);
    if (host && !host.innerHTML) host.innerHTML = `<p class="op-empty">${esc(t('ops.loading'))}</p>`;
    try {
      const res = await fetch(`/api/analytics/operators/line?agency=${encodeURIComponent(agency)}&line=${encodeURIComponent(line)}&hours=${hours}`);
      const data = await res.json();
      if (seq !== lineSeq || !openLine || openLine.agency !== agency || openLine.line !== line) return;
      const el = document.getElementById(`op-line-detail-${agency}`);
      if (!el) return;
      el.innerHTML = data.success
        ? lineDetailHtml(data, { lastOps, trendData, trendFailed, trendKey, trendDays })
        : `<p class="op-empty">${esc(t('ops.lineError'))}</p>`;
      applyBarHeights(el);
      if (data.success) {
        lastLineData = { key: lineKey(), data };
        loadTrend(agency, line);
      }
    } catch {
      if (seq !== lineSeq) return;
      const el = document.getElementById(`op-line-detail-${agency}`);
      if (el) el.innerHTML = `<p class="op-empty">${esc(t('ops.lineError'))}</p>`;
    }
  }

  body.addEventListener('click', ev => {
    const days = ev.target.closest('[data-op-trend-days]');
    if (days) {
      trendDays = Number(days.dataset.opTrendDays) === 90 ? 90 : 30;
      loadTrends();
      return;
    }
    if (ev.target.closest('[data-op-line-close]')) {
      openLine = null;
      lastLineData = null;
      lineSeq++;
      render();
      return;
    }
    const btn = ev.target.closest('[data-op-line]');
    if (!btn) return;
    const next = { agency: btn.dataset.opAgency, line: btn.dataset.opLine };
    openLine = openLine && openLine.agency === next.agency && openLine.line === next.line ? null : next;
    render();
    loadLine();
  });

  scopeDock?.addEventListener('click', ev => {
    const toggle = ev.target.closest('[data-dades-scope-toggle]');
    if (toggle) {
      scopeExpanded = !scopeExpanded;
      toggle.classList.toggle('is-open', scopeExpanded);
      toggle.setAttribute('aria-expanded', String(scopeExpanded));
      const extraEl = scopeDock.querySelector('.dades-scope-extra');
      if (extraEl) {
        extraEl.classList.toggle('is-open', scopeExpanded);
        extraEl.setAttribute('aria-hidden', String(!scopeExpanded));
      }
      return;
    }
    const btn = ev.target.closest('[data-dades-scope]');
    if (btn) setScope(btn.dataset.dadesScope);
  });

  let catalogOps = null;

  function wordHeader(ops) {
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
      eyebrow.textContent = t('ops.headerEyebrow', { ops: names.join(' · ') });
    }
    const intro = document.getElementById('dades-intro');
    if (intro && trains.length) {
      intro.removeAttribute('data-i18n');
      intro.textContent = t('ops.headerIntro', { buses: list(buses), trains: list(trains) });
    }
    document.title = t('dades.pageTitleMulti');
  }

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
      if (!section.hidden) body.innerHTML = `<p class="op-empty">${esc(t('ops.loadError'))}</p>`;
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
    } catch { /* ignore */ }
  });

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

  const linesReq = TransitUtils?.fetchLines
    ? TransitUtils.fetchLines()
    : fetch('/api/lines').then(r => (r.ok ? r.json() : null));
  linesReq.then(j => {
    if (j && Array.isArray(j.lines)) TransitUtils?.applyLineColors?.(j.lines);
    if (j && Array.isArray(j.operators)) { catalogOps = j.operators; if (lastOps.length) wordHeader(lastOps); }
  }).catch(() => {});

  load();
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden && !section.hidden && Date.now() - lastFetchAt >= 15000) load();
  });
}

// Auto-initialize when loaded directly in test environments where DOM is already ready.
if (typeof document !== 'undefined' && document.readyState !== 'loading') {
  initOperators();
}
