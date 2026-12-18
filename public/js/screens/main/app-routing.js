/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  getInitialTheme() {
    if (typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.getStoredTheme === 'function') {
      return window.TransitUtils.getStoredTheme();
    }
    const saved = localStorage.getItem('arribo_theme') || localStorage.getItem('bad_amb_theme');
    if (saved === 'light' || saved === 'dark') return saved;
    if (window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches) {
      return 'light';
    }
    return 'dark';
  },

  initTheme() {
    document.documentElement.setAttribute('data-theme', this.currentTheme);
    this.updateThemeButton();
    if (window.matchMedia) {
      window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', (e) => {
        const hasSaved = localStorage.getItem('arribo_theme') || localStorage.getItem('bad_amb_theme');
        if (!hasSaved) {
          this.setTheme(e.matches ? 'dark' : 'light', false);
        }
      });
    }
  },

  setTheme(theme, save = true) {
    this.currentTheme = theme;
    if (save && typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.setStoredTheme === 'function') {
      window.TransitUtils.setStoredTheme(theme);
    } else {
      document.documentElement.setAttribute('data-theme', theme);
      if (save) {
        localStorage.setItem('arribo_theme', theme);
        localStorage.setItem('bad_amb_theme', theme);
      }
    }
    this.updateThemeButton();
    if (this.mapController) {
      this.mapController.setTheme(theme);
    }
    if (this.networkMap) {
      this.networkMap.setTheme(theme);
    }
  },

  toggleTheme() {
    this.setTheme(this.currentTheme === 'dark' ? 'light' : 'dark');
  },

  updateThemeButton() {
    const btn = document.getElementById('btn-theme-toggle');
    if (btn) {
      const key = this.currentTheme === 'dark' ? 'index.themeToLight' : 'index.themeToDark';
      const label = window.TransitUtils?.t ? window.TransitUtils.t(key) : key;
      if (label !== key) {
        btn.setAttribute('aria-label', label);
        btn.setAttribute('title', label);
      }
    }
  },

  parseUrlHash() {
    let rawHash = window.location.hash.replace(/^#/, '').trim();
    let queryPart = '';

    // Extract query parameters if appended to the hash (e.g. #l1?bus=2675 or #l1&bus=2675)
    if (rawHash.includes('?') || rawHash.includes('&')) {
      const sep = rawHash.includes('?') ? '?' : '&';
      const parts = rawHash.split(sep);
      rawHash = parts[0];
      queryPart = parts.slice(1).join('&');
    }

    const searchStr = queryPart || window.location.search.replace(/^\?/, '');
    const params = new URLSearchParams(searchStr);
    const lineParam = params.get('line') || params.get('lineId') || params.get('linia');
    const busParam = params.get('bus') || params.get('vehicle') || params.get('vehicleId');
    const stopParam = params.get('stop') || params.get('stopId');
    const dirParam = params.get('dir') || params.get('direction');
    const qParam = params.get('q') || params.get('cerca');

    if (busParam) this.pendingFocusBusId = String(busParam).trim();
    if (stopParam) this.pendingFocusStopId = String(stopParam).trim();
    if (dirParam) this.pendingDirection = String(dirParam).trim();
    if (qParam) this.pendingSearchQuery = String(qParam).trim();

    if (!rawHash && lineParam) {
      rawHash = String(lineParam).trim();
    }

    const hash = rawHash.toLowerCase().trim();
    if (!hash || ['home', 'inici', 'lines', 'linies', 'totes', 'index'].includes(hash)) {
      this.activeLineId = null;
      return;
    }

    if (hash.startsWith('mataro-l') || hash.startsWith('mataro-')) {
      const match = hash.match(/mataro-?l?(\d+)/);
      if (match && match[1]) {
        this.activeLineId = match[1];
        return;
      }
    }

    if (hash.startsWith('l') && /^\d+$/.test(hash.replace('l', ''))) {
      this.activeLineId = hash.replace('l', '');
      return;
    }

    if (/^\d+$/.test(hash)) {
      this.activeLineId = hash;
      return;
    }

    const cleanHash = hash.replace(/^#/, '').replace(/^line-/, '').replace(/^linia-/, '').replace(/^l(?=[a-zA-Z0-9])/, '');

    // A rail line ("#lfgc:L6"): its catalog lineRef, else as written (the
    // server matches it case-insensitively).
    if (window.TransitUtils?.isRailLineId?.(cleanHash)) {
      this.activeLineId = this.railCatalogLine(cleanHash)?.lineRef || cleanHash;
      return;
    }

    const matchedLine = this.availableLines.find(l => 
      String(l.id).toLowerCase() === hash || 
      String(l.code).toLowerCase() === hash || 
      String(l.code).toLowerCase() === cleanHash ||
      String(l.id).toLowerCase() === cleanHash ||
      String(l.id).toLowerCase().includes(`_${cleanHash}`)
    );

    if (matchedLine) {
      this.activeLineId = String(matchedLine.id);
    } else if (hash) {
      this.activeLineId = hash;
    } else {
      this.activeLineId = null;
    }
  },

  _getLineNotFoundCopy(lineId) {
    const i18n = window.ArriboI18n;
    const title = i18n ? i18n.t('app.lineNotFoundTitle') : 'app.lineNotFoundTitle';
    const body = i18n ? i18n.t('app.lineNotFoundBody', { lineId }) : 'app.lineNotFoundBody';
    const action = i18n ? i18n.t('app.lineNotFoundAction') : 'app.lineNotFoundAction';
    const isFallback = !i18n
      || title === 'app.lineNotFoundTitle'
      || body === 'app.lineNotFoundBody'
      || action === 'app.lineNotFoundAction';
    if (isFallback) {
      return {
        title: 'Línia no trobada',
        body: `La línia «${lineId}» no existeix o ja no està disponible.`,
        action: 'Veure totes les línies',
        isFallback: true
      };
    }
    return { title, body, action, isFallback: false };
  },

  _syncLineNotFoundModal(overlay = document.getElementById('line-not-found-overlay')) {
    if (!overlay || typeof overlay.querySelector !== 'function') return;
    const lineId = overlay.dataset?.lineId ?? '';
    const copy = this._getLineNotFoundCopy(lineId);
    const dialog = overlay.querySelector('[role="dialog"]');
    const titleEl = overlay.querySelector('#line-not-found-title');
    const descEl = overlay.querySelector('#line-not-found-desc');
    const actionEl = overlay.querySelector('#line-not-found-back');
    if (dialog) {
      if (copy.isFallback) dialog.setAttribute('lang', 'ca');
      else dialog.removeAttribute('lang');
    }
    if (titleEl) titleEl.textContent = copy.title;
    if (descEl) descEl.textContent = copy.body;
    if (actionEl) actionEl.textContent = copy.action;
  },

  showLineNotFoundModal(lineId) {
    if (document.getElementById('line-not-found-overlay')) return;
    const overlay = document.createElement('div');
    overlay.id = 'line-not-found-overlay';
    overlay.className = 'modal-backdrop line-not-found-backdrop';
    overlay.dataset.lineId = String(lineId ?? '');
    const copy = this._getLineNotFoundCopy(lineId);
    const langAttr = copy.isFallback ? ' lang="ca"' : '';
    overlay.innerHTML = `
      <div class="line-not-found-card" role="dialog" aria-modal="true" aria-labelledby="line-not-found-title" aria-describedby="line-not-found-desc"${langAttr}>
        <div class="line-not-found-icon" aria-hidden="true">🚏</div>
        <h2 id="line-not-found-title" class="line-not-found-title">${this.esc(copy.title)}</h2>
        <p id="line-not-found-desc" class="line-not-found-desc">${this.esc(copy.body)}</p>
        <button type="button" id="line-not-found-back" class="line-not-found-action">${this.esc(copy.action)}</button>
      </div>`;
    document.body.appendChild(overlay);
    const backBtn = overlay.querySelector('#line-not-found-back');
    const fallbackFocus = () => document.getElementById('landing-hero-search-input');
    let closed = false;
    const closeDialog = () => {
      if (closed) return;
      closed = true;
      this._closeModalBackdrop(overlay, { fallbackFocus });
      overlay.remove();
    };
    backBtn.addEventListener('click', () => {
      closeDialog();
      window.location.hash = '';
      history.replaceState(null, '', window.location.pathname);
      this.showLandingView();
      this.renderLandingLines();
    });
    this._openModalBackdrop(overlay, backBtn, { onClose: closeDialog, fallbackFocus });
  },

  showLandingView() {
    this.activeRequestSeq = (this.activeRequestSeq || 0) + 1;
    this._inFlightRefreshKey = null;
    this._lineDetailsReq?.cancel();
    this._targetEtaReq?.cancel();
    this._scheduleSeq = (this._scheduleSeq || 0) + 1;
    this._scheduleReq?.cancel();
    this._cancelRailStationRequest();

    const landingView = document.getElementById('view-landing');
    const activeLineView = document.getElementById('view-active-line');

    if (landingView) {
      landingView.classList.add('active');
      landingView.removeAttribute('style');
    }
    if (activeLineView) {
      activeLineView.classList.remove('active');
      activeLineView.removeAttribute('style');
    }
    document.body?.classList?.add('is-landing-view');
    this._setWorkspaceReordering?.(false);
    this._syncNetworkMapFullscreen?.();
    this.syncLandingOpRowOverflow?.();

    // Reset Header to Arribo! Brand State
    const badge = document.getElementById('header-line-badge');
    const modeBadge = document.getElementById('header-mode-badge');
    const subtitle = document.getElementById('header-subtitle');

    if (badge) {
      badge.innerHTML = `<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/>
        <path d="M9.3 17.5h5.4"/>
        <path d="M2 11.6h20"/>
        <path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/>
        <circle cx="7" cy="17.5" r="2.3"/>
        <circle cx="17" cy="17.5" r="2.3"/>
      </svg>`;
      badge.removeAttribute('style');
    }
    if (modeBadge) {
      modeBadge.textContent = 'Temps Real';
      modeBadge.className = 'header-mode-badge universal';
    }
    if (subtitle) {
      subtitle.textContent = 'Mataró Bus Urbà en directe';
    }

    document.title = "Arribo! | Transport públic en temps real";
    this._landingFavRefreshElapsed = 0;
    this.renderLandingHeader();
    this.renderLandingFavoriteLines();
    this.renderLandingFavorites();
    this.updateHeaderFavoritesBadge();

    this.resumeNetworkMap();
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(() => this.networkMap?.map?.invalidateSize?.());
    }
  },

  showActiveLineView() {
    this.ensureViewModeControlsExist();
    const landingView = document.getElementById('view-landing');
    const activeLineView = document.getElementById('view-active-line');

    if (landingView) {
      landingView.classList.remove('active');
      landingView.removeAttribute('style');
    }
    if (activeLineView) {
      activeLineView.classList.add('active');
      activeLineView.removeAttribute('style');
    }
    document.body?.classList?.remove('is-landing-view', 'is-map-explore', 'is-map-collapsed');
    this._scrollingToLandingTop = false;
    this.closeNetworkMapFilter?.({ restoreFocus: false });
    window.TransitUtils?.OverlayCoordinator?.dismissAll?.();
    this._syncNetworkMapFullscreen?.();
    this.setLandingForegroundInert(false);

    // The landing map is now off-screen; stop its poll and drop it out of the
    // animation loop so only the single-line map is doing per-frame work.
    this.pauseNetworkMap();

    if (this.mapController) {
      this.mapController.invalidateSize();
      setTimeout(() => {
        this.mapController?.invalidateSize();
        this.mapController?.fitRouteBounds();
      }, 100);
      setTimeout(() => {
        this.mapController?.invalidateSize();
        this.mapController?.fitRouteBounds();
      }, 350);
    }
  },

  _preferredScrollBehavior() {
    return window.TransitUtils?.prefersReducedMotion?.() ? 'auto' : 'smooth';
  },

  scrollToLandingTop() {
    document.body?.classList?.remove('is-map-collapsed');
    const y = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
    const behavior = this._preferredScrollBehavior();
    this._lastLandingScrollY = y;
    this._scrollingToLandingTop = behavior === 'smooth' && y > 0;
    if (typeof window.scrollTo === 'function') {
      window.scrollTo({ top: 0, behavior });
    }
    const afterY = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
    if (behavior !== 'smooth' || afterY <= 0) {
      this._scrollingToLandingTop = false;
      this._lastLandingScrollY = 0;
    }
  },

  navigateToLanding() {
    this.activeLineId = null;
    if (window.location.hash) {
      window.history.pushState(null, '', window.location.pathname);
    }
    this.showLandingView();
    this.renderLandingLines();
    this.scrollToLandingTop();
  }
  });
})();
