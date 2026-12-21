(() => {
  'use strict';

  let cachedCatalog = null;
  let loadFailed = false;

  function linkify(text) {
    const safe = window.TransitUtils.esc(text);
    return safe.replace(/https?:\/\/[^\s)]+/g, (url) => `<a href="${url}" target="_blank" rel="noopener noreferrer">${url}</a>`);
  }

  function formatUpdatedDate(raw) {
    const s = String(raw || '').trim();
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
    if (!m) return s;
    const lang = (window.ArriboI18n && window.ArriboI18n.lang) || 'ca';
    return lang === 'en' ? `${m[2]}/${m[3]}/${m[1]}` : `${m[3]}/${m[2]}/${m[1]}`;
  }

  function realtimeTierClass(op) {
    const rt = op?.realtime || (op?.id === 'mataro' ? 'gps' : '');
    switch (rt) {
      case 'gps':
      case 'positions':
      case 'gtfsrt':
        return 'is-gps';
      case 'predicted':
      case 'predictions':
      case 'unofficial':
        return 'is-live';
      case 'estimated':
        return 'is-estimated';
      default:
        return 'is-static';
    }
  }

  function realtimeLabel(op) {
    const rt = op?.realtime || (op?.id === 'mataro' ? 'gps' : '');
    switch (rt) {
      case 'gps': return window.TransitUtils.t('sources.tierGps', null, 'GPS en temps real');
      case 'positions':
      case 'gtfsrt':
        return window.TransitUtils.t('sources.tierGtfsrt', null, 'GTFS-RT en temps real');
      case 'predicted':
      case 'predictions':
        return window.TransitUtils.t('sources.tierPred', null, 'Previsions en temps real');
      case 'estimated': return window.TransitUtils.t('sources.tierEst', null, 'Posició estimada');
      case 'unofficial': return window.TransitUtils.t('sources.tierUnofficial', null, 'Temps real (no oficial)');
      case 'timetable':
      default:
        return window.TransitUtils.t('sources.tierSchedule', null, 'Horari GTFS');
    }
  }

  function retryLoadLines() {
    const grid = document.getElementById('sources-operators-grid');
    if (grid) {
      grid.innerHTML = `<div class="source-card"><p class="source-card-attribution">${window.TransitUtils.esc(window.TransitUtils.t('sources.loading', null, 'Carregant operadors…'))}</p></div>`;
    }
    const fetchFn = window.TransitUtils?.fetchLines;
    if (typeof fetchFn !== 'function') return;
    fetchFn({ force: true })
      .then((data) => {
        if (data && Array.isArray(data.operators)) {
          loadFailed = false;
          cachedCatalog = data;
          render({ announce: true });
        } else {
          loadFailed = true;
          cachedCatalog = null;
          renderError({ announce: true });
        }
      })
      .catch(() => {
        loadFailed = true;
        cachedCatalog = null;
        renderError({ announce: true });
      });
  }

  function renderError({ announce = false } = {}) {
    const grid = document.getElementById('sources-operators-grid');
    const errMsg = window.TransitUtils.t('sources.loadError', null, 'No s’han pogut carregar les fonts de dades.');
    if (grid && typeof window.TransitUtils?.renderErrorState === 'function') {
      window.TransitUtils.renderErrorState(grid, {
        message: errMsg,
        errorCode: 'sources_load_failed',
        announce,
        onRetry: retryLoadLines,
        context: { screen: 'sources' }
      });
    } else {
      if (grid) grid.innerHTML = `<div class="source-card"><p class="source-card-attribution">${window.TransitUtils.esc(errMsg)}</p></div>`;
      if (announce) {
        window.TransitUtils?.announceStatus?.(errMsg, 'polite');
      }
    }
  }

  function render({ announce = false } = {}) {
    if (loadFailed && !cachedCatalog) {
      renderError({ announce });
      return;
    }
    const grid = document.getElementById('sources-operators-grid');
    const summary = document.getElementById('sources-summary-pill');
    if (!grid || !cachedCatalog) return;

    const ops = Array.isArray(cachedCatalog.operators) ? cachedCatalog.operators : [];
    const rawLines = Array.isArray(cachedCatalog.lines) ? cachedCatalog.lines : [];
    const lines = rawLines.filter(l => l && l.openable !== false);
    const counts = new Map();
    for (const l of lines) {
      const id = l?.agencyId || 'mataro';
      counts.set(id, (counts.get(id) || 0) + 1);
    }

    if (summary) {
      const loc = window.ArriboI18n?.lang === 'en' ? 'en-GB' : (window.ArriboI18n?.lang === 'es' ? 'es-ES' : 'ca-ES');
      const linesFmt = lines.length.toLocaleString(loc);
      summary.textContent = window.TransitUtils.t('sources.summary', { ops: ops.length, lines: linesFmt }, `${ops.length} operadors · ${linesFmt} línies`);
    }

    if (ops.length === 0) {
      const emptyMsg = window.TransitUtils.t('sources.empty', null, 'Cap operador actiu.');
      grid.innerHTML = `<div class="source-card"><p class="source-card-attribution">${window.TransitUtils.esc(emptyMsg)}</p></div>`;
      if (announce) {
        window.TransitUtils?.announceStatus?.(emptyMsg, 'polite');
      }
      return;
    }

    grid.innerHTML = ops.map((op) => {
      const n = counts.get(op.id) || 0;
      const attr = (typeof op.attribution === 'string' && op.attribution.trim()) || op.name || '';
      const updatedLabel = op.dataUpdatedAt ? formatUpdatedDate(op.dataUpdatedAt) : '';
      const updated = updatedLabel ? `<span class="source-card-updated">${window.TransitUtils.esc(window.TransitUtils.t('sources.updated', { date: updatedLabel }, `Actualitzat ${updatedLabel}`))}</span>` : '';
      const lineBadge = n > 0 ? `<span class="source-card-lines">${window.TransitUtils.esc(window.TransitUtils.t(n === 1 ? 'landing.linesOne' : 'landing.linesMany', { n }, `${n} línies`))}</span>` : '';
      const tierCls = realtimeTierClass(op);
      return `
        <article class="source-card">
          <h3 class="source-card-title">${window.TransitUtils.esc(op.name || op.id)}</h3>
          <p class="source-card-attribution">${linkify(attr)}</p>
          <div class="source-card-meta" data-tier="${tierCls}">
            <span class="source-card-tier">${window.TransitUtils.esc(realtimeLabel(op))}</span>
            ${lineBadge}${updated}
          </div>
        </article>`;
    }).join('');

    if (announce) {
      window.TransitUtils?.announceStatus?.(
        window.TransitUtils.t('sources.announceLoaded', { ops: ops.length, lines: lines.length }, `S'han carregat ${ops.length} operadors de transport i ${lines.length} línies.`),
        'polite'
      );
    }
  }

  window.TransitUtils?.initStaticPageShell?.({
    onLines(data) {
      loadFailed = false;
      cachedCatalog = data;
      render({ announce: true });
    },
    onLinesError() {
      loadFailed = true;
      cachedCatalog = null;
      renderError({ announce: true });
    }
  });

  document.addEventListener('arribo:lang', () => render());
})();
