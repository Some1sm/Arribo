/**
 * Observatori GPS signal-loss map initialization, fetching, and filter controls.
 */
import { TransitUtils } from '../../shared/utils.js';

export class ObsGpsGapsController {
  constructor(app) {
    this.app = app;
  }

  isGpsGapSupportedAgency(agency) {
    return ['mataro', 'moventis', 'amb', 'sagales', 'renfe_rodalies', 'fgc'].includes(agency || 'mataro');
  }

  showGpsGaps(show) {
    const app = this.app;
    const operators = document.getElementById('journalism-operators-container');
    if (operators) operators.style.display = show ? '' : 'none';
    const section = document.getElementById('gps-gaps-section');
    if (!section) return;
    const locked = typeof app.gpsGapScopeAgency === 'function' ? app.gpsGapScopeAgency() : null;
    const visible = Boolean(show) && (!locked || typeof app.isGpsGapSupportedAgency !== 'function' || app.isGpsGapSupportedAgency(locked));
    section.style.display = visible ? '' : 'none';
    if (visible && app.gpsGapMap) app.gpsGapMap.invalidateSize({ pan: false });
  }

  setGpsGapPeriod(hours) {
    const app = this.app;
    const days = Math.min(30, Math.max(1, Math.round((Number(hours) || 24) / 24)));
    if (days === app.gpsGapDays) return;
    app.gpsGapDays = days;
    app.gpsGapVehicle = '';
    if (app._gpsGapReq) app.loadGpsGaps();
  }

  gpsGapScopeAgency() {
    try {
      const x = new URLSearchParams(window.location.search).get('xarxa') || '';
      if (x && x !== 'all') return x;
    } catch { /* ignore */ }
    return null;
  }

  syncGpsGapScope() {
    const app = this.app;
    const locked = this.gpsGapScopeAgency();
    const section = document.getElementById('gps-gaps-section');
    if (locked && !this.isGpsGapSupportedAgency(locked)) {
      app.gpsGapAgency = locked;
      app.gpsGapLine = 'all';
      app.gpsGapVehicle = '';
      app.gpsGapHide = '';
      app._gpsGapReq = (app._gpsGapReq || 0) + 1;
      app.clearGpsGapSelection();
      app.renderGpsGaps({ agency: locked, gaps: [], cells: [], fleet: [], summary: {} });
      if (section) section.style.display = 'none';
      return;
    }
    const target = locked || (this.isGpsGapSupportedAgency(app.gpsGapAgency) ? app.gpsGapAgency : 'mataro') || 'mataro';
    const agencyChanged = app.gpsGapAgency !== target;
    app.gpsGapAgency = target;
    if (section && app.currentTab === 'journalism') {
      section.style.display = '';
      if (app.gpsGapMap) app.gpsGapMap.invalidateSize({ pan: false });
    }
    if (agencyChanged) {
      app.gpsGapLine = 'all';
      app.gpsGapVehicle = '';
      app.gpsGapHide = '';
      if (app.gpsGapAgency !== 'moventis') app.gpsGapMode = 'gps';
      app.clearGpsGapSelection();
      app.renderGpsGaps({ agency: target, gaps: [], cells: [], fleet: [], summary: {} });
    }
    if (app._gpsGapReq && (agencyChanged || !app._gpsGapData)) {
      app.loadGpsGaps();
    } else if (app._gpsGapData) {
      this.syncGpsGapControls(app._gpsGapData);
    }
  }

  initGpsGaps() {
    const app = this.app;
    const section = document.getElementById('gps-gaps-section');
    if (!section) return;
    app.gpsGapDays = Math.min(30, Math.max(1, Math.round((Number(app.currentHours) || 24) / 24)));
    app.gpsGapAgency = this.gpsGapScopeAgency() || 'mataro';
    app.gpsGapMode = 'gps';
    app.gpsGapLine = 'all';
    app.gpsGapVehicle = '';
    app.gpsGapHide = '';
    app.gpsGapMin = 1;
    app.gpsGapMarkers = [];
    section.addEventListener('click', (e) => {
      const agencyBtn = e.target.closest('[data-gps-agency]');
      const modeBtn = e.target.closest('[data-gps-mode]');
      const lineBtn = e.target.closest('[data-gps-line]');
      const item = e.target.closest('[data-gps-cell]');
      const busBtn = e.target.closest('[data-gps-bus]');
      const hideBtn = e.target.closest('[data-gps-hide]');
      if (e.target.closest('[data-gps-close]')) {
        app.clearGpsGapSelection();
      } else if (e.target.closest('[data-gps-retry]')) {
        app.loadGpsGaps();
      } else if (agencyBtn) {
        const nextAgency = agencyBtn.dataset.gpsAgency || 'mataro';
        if (nextAgency !== app.gpsGapAgency) {
          app.gpsGapAgency = nextAgency;
          app.gpsGapLine = 'all';
          app.gpsGapVehicle = '';
          app.gpsGapHide = '';
          if (nextAgency !== 'moventis') app.gpsGapMode = 'gps';
          app.loadGpsGaps();
        }
      } else if (modeBtn) {
        const nextMode = modeBtn.dataset.gpsMode === 'stop' ? 'stop' : 'gps';
        if (nextMode !== app.gpsGapMode) {
          app.gpsGapMode = nextMode;
          app.gpsGapVehicle = '';
          app.loadGpsGaps();
        }
      } else if (hideBtn) {
        app.gpsGapHide = hideBtn.dataset.gpsHide || '';
        app.gpsGapVehicle = '';
        section.querySelectorAll('[data-gps-hide]').forEach(b => b.classList.toggle('active', b === hideBtn));
        app.loadGpsGaps();
      } else if (e.target.closest('[data-gps-bus-clear]') || busBtn) {
        const id = busBtn ? busBtn.dataset.gpsBus : '';
        app.gpsGapVehicle = id && id !== app.gpsGapVehicle ? id : '';
        app.loadGpsGaps();
        if (app.gpsGapVehicle) document.getElementById('gps-gaps-map')?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
      } else if (lineBtn) {
        app.gpsGapLine = lineBtn.dataset.gpsLine || 'all';
        app.gpsGapVehicle = '';
        section.querySelectorAll('[data-gps-line]').forEach(b => b.classList.toggle('active', b === lineBtn));
        app.loadGpsGaps();
      } else if (item) {
        app.focusGpsGapCell(Number(item.dataset.gpsCell));
      }
    });

    const minInput = document.getElementById('gps-gaps-min');
    if (minInput) {
      minInput.addEventListener('input', () => {
        app.gpsGapMin = Number(minInput.value) || 1;
        if (app._gpsGapMinRaf !== null && app._gpsGapMinRaf !== undefined) {
          if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(app._gpsGapMinRaf);
          app._gpsGapMinRaf = null;
        }
        if (!app._gpsGapData) return;
        const run = () => {
          app._gpsGapMinRaf = null;
          if (app._gpsGapData) app.renderGpsGaps(app._gpsGapData, { fit: false });
        };
        app._gpsGapMinRaf = typeof requestAnimationFrame === 'function' ? requestAnimationFrame(run) : (run(), null);
      });
      minInput.addEventListener('change', () => {
        if (app._gpsGapMinRaf !== null && app._gpsGapMinRaf !== undefined) {
          if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(app._gpsGapMinRaf);
          app._gpsGapMinRaf = null;
        }
        app.gpsGapMin = Number(minInput.value) || 1;
        if (!app._gpsGapData) return;
        if (app._gpsGapAppliedMin !== app.gpsGapMin) {
          app.renderGpsGaps(app._gpsGapData, { fit: false });
        }
        if (app.gpsGapMap && app.gpsGapCells && app.gpsGapCells.length) {
          app.gpsGapMap.fitBounds(app.gpsGapCells.map(c => [c.lat, c.lon]), { padding: [30, 30], maxZoom: 16 });
        }
      });
    }

    if ('IntersectionObserver' in window) {
      const io = new IntersectionObserver((entries) => {
        if (entries.some(en => en.isIntersecting)) {
          io.disconnect();
          app.loadGpsGaps();
        }
      }, { rootMargin: '200px' });
      io.observe(section);
    } else {
      app.loadGpsGaps();
    }
  }

  async loadGpsGaps() {
    const app = this.app;
    const reqId = (app._gpsGapReq = (app._gpsGapReq || 0) + 1);
    clearTimeout(app._gpsGapRetry);
    const summary = document.getElementById('gps-gaps-summary');
    const agency = app.gpsGapAgency || 'mataro';
    const agencyQ = agency && agency !== 'mataro' ? `&agency=${encodeURIComponent(agency)}` : '';
    const modeQ = agency === 'moventis' && app.gpsGapMode === 'stop' ? '&mode=stop' : '';
    const bus = app.gpsGapVehicle ? `&vehicle=${encodeURIComponent(app.gpsGapVehicle)}` : (app.gpsGapHide && agency === 'mataro' ? `&hide=${encodeURIComponent(app.gpsGapHide)}` : '');
    const url = `/api/analytics/gps-gaps?days=${app.gpsGapDays}&line=${encodeURIComponent(app.gpsGapLine)}${agencyQ}${modeQ}${bus}`;
    if (!app.gpsGapResponses) app.gpsGapResponses = new Map();
    const leafletReady = this.ensureLeafletLoaded();
    const seen = app.gpsGapResponses.get(url);
    if (seen && Date.now() - seen.at < 60000) {
      await leafletReady;
      if (reqId !== app._gpsGapReq) return;
      app.renderGpsGaps(seen.data);
      return;
    }
    if (summary) summary.textContent = app.t('dades.gpsLoading');
    app._gpsGapAbort?.abort();
    await new Promise(resolve => setTimeout(resolve, 200));
    if (reqId !== app._gpsGapReq) return;
    app._gpsGapAbort = new AbortController();
    let data = null;
    let retryAfter = 0;
    let unsupported = false;
    try {
      const r = await fetch(url, { signal: app._gpsGapAbort.signal });
      if (r.status === 429) retryAfter = Math.min(60, Math.max(1, Number(r.headers.get('Retry-After')) || 10));
      if (r.status === 400 || r.status === 404) unsupported = true;
      const res = await r.json();
      data = res && res.success ? res : null;
    } catch (err) {
      if (err?.name === 'AbortError' || reqId !== app._gpsGapReq) return;
      data = null;
    }
    await leafletReady;
    if (reqId !== app._gpsGapReq) return;
    if (data) {
      app.gpsGapResponses.set(url, { data, at: Date.now() });
      if (app.gpsGapResponses.size > 24) app.gpsGapResponses.delete(app.gpsGapResponses.keys().next().value);
      app.renderGpsGaps(data);
      return;
    }
    if (unsupported) {
      app.renderGpsGaps({ agency, gaps: [], cells: [], fleet: [], summary: {} });
      return;
    }
    if (!app._gpsGapShown) app.renderGpsGaps(null);
    const kept = app._gpsGapShown ? app.t('dades.gpsKeptPrev') : '';
    if (summary) {
      summary.innerHTML = retryAfter
        ? app.esc(app.t('dades.gpsRateLimited', { s: retryAfter, kept }))
        : `${app.esc(app.t('dades.gpsLoadError', { kept }))} <button type="button" class="observatori-pill-btn gps-bus-clear" data-gps-retry>${app.esc(app.t('dades.gpsRetry'))}</button>`;
    }
    if (retryAfter) {
      app._gpsGapRetry = setTimeout(() => {
        if (reqId === app._gpsGapReq) app.loadGpsGaps();
      }, retryAfter * 1000);
    }
  }

  gpsGapTileUrl() {
    return TransitUtils.getTileLayerUrl();
  }

  ensureLeafletLoaded() {
    const app = this.app;
    if (typeof L !== 'undefined') return Promise.resolve();
    if (app._leafletPromise) return app._leafletPromise;
    if (typeof document === 'undefined' || !document.head) return Promise.resolve();
    const cssHref = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.css';
    if (!document.querySelector(`link[href="${cssHref}"]`)) {
      const link = document.createElement('link');
      link.rel = 'stylesheet';
      link.href = cssHref;
      link.integrity = 'sha256-p4NxAoJBhIIN+hmNHrzRCf9tD/miZyoHS5obTRR9BMY=';
      link.crossOrigin = '';
      document.head.appendChild(link);
    }
    app._leafletPromise = new Promise((resolve) => {
      const jsSrc = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.js';
      const existing = document.querySelector(`script[src="${jsSrc}"]`);
      if (existing) {
        existing.addEventListener('load', () => resolve(), { once: true });
        existing.addEventListener('error', () => resolve(), { once: true });
        return;
      }
      const script = document.createElement('script');
      script.src = jsSrc;
      script.integrity = 'sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo=';
      script.crossOrigin = '';
      script.onload = () => resolve();
      script.onerror = () => resolve();
      document.head.appendChild(script);
    });
    return app._leafletPromise;
  }

  ensureGpsGapMap() {
    const app = this.app;
    if (app.gpsGapMap) return app.gpsGapMap;
    const el = document.getElementById('gps-gaps-map');
    if (!el) return null;
    if (typeof L === 'undefined') {
      this.ensureLeafletLoaded();
      return null;
    }
    const area = TransitUtils.serviceArea?.();
    const map = L.map(el, { preferCanvas: true }).setView(area?.center || [41.5405, 2.4445], area?.zoom || 14);
    app.gpsGapTiles = L.tileLayer(this.gpsGapTileUrl(), {
      attribution: '&copy; <a href="https://carto.com/">CARTO</a> &copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
      subdomains: 'abcd',
      maxZoom: 19
    }).addTo(map);
    app.gpsGapLayer = L.layerGroup().addTo(map);
    app.gpsGapPathLayer = L.layerGroup().addTo(map);
    app.gpsGapPathCache = new Map();
    app.gpsGapPassCache = new Map();
    map.on('click', () => app.clearGpsGapSelection());
    app._gpsGapThemeObserver?.disconnect();
    app._gpsGapThemeObserver = new MutationObserver(() => {
      app._gpsGapRingCache = null;
      app.gpsGapTiles.setUrl(this.gpsGapTileUrl());
      const sel = app.gpsGapSelected;
      if (sel !== null && sel !== undefined && app.gpsGapMarkers?.[sel] && app.gpsGapCells?.[sel]) {
        app.gpsGapMarkers[sel].setStyle(this.gpsGapMarkerStyle(app.gpsGapCells[sel], true));
      }
    });
    app._gpsGapThemeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    app.gpsGapMap = map;
    return map;
  }

  lineChip(code) {
    const app = this.app;
    const ag = app.gpsGapAgency || 'mataro';
    if (ag !== 'mataro') {
      return `<span class="line-chip" data-line="${app.esc(`${ag}:${code}`)}">${app.esc(code)}</span>`;
    }
    const n = /^L([1-8])$/.exec(String(code || '').toUpperCase());
    return n
      ? `<span class="line-chip line-chip-${n[1]}">L${n[1]}</span>`
      : `<span class="line-chip">${app.esc(code)}</span>`;
  }

  isGpsGapRailAgency(agency = this.app.gpsGapAgency) {
    return agency === 'renfe_rodalies' || agency === 'fgc';
  }

  syncGpsGapControls(data) {
    const app = this.app;
    const agency = (data && data.agency) || app.gpsGapAgency || 'mataro';
    const mode = (data && data.signalMode) || app.gpsGapMode || 'gps';
    const isRail = this.isGpsGapRailAgency(agency);
    const agencies = Array.isArray(data?.availableAgencies) ? data.availableAgencies : [];
    const locked = this.gpsGapScopeAgency();

    const agWrap = document.getElementById('gps-gaps-agency');
    if (agWrap) {
      if (!locked && agencies.length > 1) {
        agWrap.hidden = false;
        agWrap.innerHTML = agencies.map(a => `<button type="button" class="observatori-pill-btn${a.id === agency ? ' active' : ''}" data-gps-agency="${app.esc(a.id)}">${app.esc(a.name)}</button>`).join('');
      } else {
        agWrap.hidden = true;
      }
    }

    const activeAgencyMeta = agencies.find(a => a.id === agency);
    const supportsStop = Boolean(activeAgencyMeta?.supportsStopMode || agency === 'moventis');
    const modeWrap = document.getElementById('gps-gaps-mode');
    if (modeWrap) {
      modeWrap.hidden = !supportsStop;
      modeWrap.querySelectorAll('[data-gps-mode]').forEach(b => {
        b.classList.toggle('active', b.dataset.gpsMode === (supportsStop ? mode : 'gps'));
      });
    }

    const title = document.getElementById('gps-gaps-title');
    if (title) title.textContent = app.t(isRail ? 'dades.gpsTitleRail' : 'dades.gpsTitle');
    const subtitle = document.getElementById('gps-gaps-subtitle');
    if (subtitle) {
      subtitle.textContent = app.t(supportsStop && mode === 'stop' ? 'dades.gpsStopSubtitle' : (isRail ? 'dades.gpsSubtitleRail' : 'dades.gpsSubtitle'));
    }
    const legRec = document.getElementById('gps-gaps-legend-recurrent');
    if (legRec) legRec.textContent = app.t(isRail ? 'dades.gpsLegendRecurrentRail' : 'dades.gpsLegendRecurrent');
    const busTitle = document.getElementById('gps-gaps-buses-title');
    if (busTitle) busTitle.textContent = app.t(isRail ? 'dades.gpsTrainsTitle' : 'dades.gpsBusesTitle');
    const busIntro = document.getElementById('gps-gaps-buses-intro');
    if (busIntro) busIntro.textContent = app.t(isRail ? 'dades.gpsTrainsIntro' : 'dades.gpsBusesIntro');

    const hideWrap = document.getElementById('gps-gaps-hide');
    if (hideWrap) {
      hideWrap.hidden = agency !== 'mataro';
    }

    const linesWrap = document.getElementById('gps-gaps-lines');
    if (linesWrap) {
      const isMataro = agency === 'mataro';
      linesWrap.classList.toggle('is-dynamic-lines', !isMataro);
      const rawLines = isMataro
        ? ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8']
        : (Array.isArray(data?.lines) ? data.lines.slice(0, 18) : []);
      const curLine = String(app.gpsGapLine || 'all');
      const pills = [`<button type="button" class="observatori-pill-btn${curLine === 'all' ? ' active' : ''}" data-gps-line="all">${app.esc(app.t('dades.gpsAllLines'))}</button>`]
        .concat(rawLines.map(c => `<button type="button" class="observatori-pill-btn${curLine.toUpperCase() === String(c).toUpperCase() ? ' active' : ''}" data-gps-line="${app.esc(c)}">${app.esc(c)}</button>`));
      linesWrap.innerHTML = pills.join('');
    }
  }

  gpsGapRingColor() {
    const app = this.app;
    const key = document.documentElement.getAttribute('data-theme') || '';
    if (!app._gpsGapRingCache || app._gpsGapRingCache.key !== key) {
      app._gpsGapRingCache = {
        key,
        color: getComputedStyle(document.documentElement).getPropertyValue('--text-primary').trim()
      };
    }
    return app._gpsGapRingCache.color;
  }

  gpsGapMarkerStyle(c, selected) {
    const colour = c.recurrent ? '#f43f5e' : '#f59e0b';
    if (!selected) {
      return { color: colour, weight: 2, fillColor: colour, fillOpacity: c.recurrent ? 0.5 : 0.28 };
    }
    const ring = this.gpsGapRingColor() || colour;
    return { color: ring, weight: 3, fillColor: colour, fillOpacity: 0.75 };
  }
}
