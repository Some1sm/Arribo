/* global TransitApp */
(() => {
  'use strict';

  const DESKTOP_MQ = '(min-width: 1081px)';

  Object.assign(TransitApp.prototype, {
    isDesktopLineView() {
      const mq = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia(DESKTOP_MQ)
        : null;
      return Boolean(mq?.matches && document.body?.classList?.contains?.('is-active-line-view'));
    },

    syncLineBannerOffset() {
      const body = document.body;
      if (!body?.style?.setProperty) return;
      if (!this.isDesktopLineView() || body.classList?.contains?.('is-line-map-explore')) {
        body.style.removeProperty('--line-banner-offset');
        this.syncMobileLineMetrics?.();
        return;
      }
      const header = document.querySelector?.('.app-header');
      const headerBottom = header?.getBoundingClientRect?.().bottom || 56;
      const banners = [
        document.getElementById('upstream-outage-banner'),
        document.getElementById('route-disruption-banner'),
        document.getElementById('reorder-mode-banner')
      ].filter(el => el && !el.hidden && !el.classList?.contains?.('u-hidden') && el.style?.display !== 'none');
      let maxBottom = headerBottom;
      for (const el of banners) {
        const rect = el.getBoundingClientRect?.();
        if (rect && rect.height > 0 && rect.bottom > maxBottom) maxBottom = rect.bottom;
      }
      const offset = Math.max(0, Math.round(maxBottom - headerBottom));
      body.style.setProperty('--line-banner-offset', `${offset}px`);
    },

    enterActiveLineDesktop() {
      document.body?.classList?.remove('is-landing-view', 'is-map-explore', 'is-map-collapsed', 'is-line-map-explore');
      document.body?.classList?.add('is-active-line-view');
      this.setLineExploreInert?.(false);
      this.setupMobileSheetTabs?.();
      const mc = document.getElementById('map-container');
      if (mc?.style) { mc.style.position = ''; mc.style.height = ''; mc.style.minHeight = ''; mc.style.maxHeight = ''; }
      this.syncLineBannerOffset();
      this._applyMapExpandLabels?.();
    },

    exitActiveLineDesktop() {
      document.body?.classList?.add('is-landing-view');
      document.body?.classList?.remove('is-active-line-view', 'is-line-map-explore');
      document.body?.style?.removeProperty?.('--line-banner-offset');
      this.syncMobileLineMetrics?.();
      this.setLineExploreInert?.(false);
    },

    setLineExploreInert(isInert, focusTarget = null) {
      const inert = Boolean(isInert);
      const containers = [
        document.querySelector('#view-active-line .line-selector-section'),
        document.querySelector('#view-active-line .direction-bar'),
        document.querySelector('#view-active-line .line-workspace-panel'),
        document.getElementById('mobile-sheet-tabs'),
        document.getElementById('line-schedule-card'),
        document.querySelector('#view-active-line .corridor-section'),
        document.getElementById('upstream-outage-banner'),
        document.getElementById('route-disruption-banner'),
        document.getElementById('reorder-mode-banner'),
        document.querySelector('.app-footer')
      ].filter(Boolean);
      const activeEl = document.activeElement;
      let focusTrapped = false;
      for (const el of containers) {
        if (inert && activeEl && typeof el.contains === 'function' && el.contains(activeEl)) {
          focusTrapped = true;
        }
        el.inert = inert;
      }
      if (inert && focusTrapped && focusTarget && typeof focusTarget.focus === 'function') {
        focusTarget.focus();
      }
    },

    setupLineDesktopExplore(expandWidthBtn, expandLabel, mapContainer) {
      const mq = typeof window.matchMedia === 'function' ? window.matchMedia(DESKTOP_MQ) : null;
      const syncLabels = () => {
        if (!this.isDesktopLineView() && !this.isMobileLineView?.()) return false;
        const exploring = Boolean(document.body?.classList?.contains?.('is-line-map-explore'));
        expandWidthBtn?.classList?.toggle?.('active', exploring);
        expandWidthBtn?.setAttribute?.('aria-pressed', exploring ? 'true' : 'false');
        if (expandLabel) expandLabel.textContent = window.TransitUtils.t(exploring ? 'map.showPanel' : 'map.wide');
        if (expandWidthBtn) expandWidthBtn.title = window.TransitUtils.t(exploring ? 'map.showPanelTitle' : 'map.exploreTitle');
        return true;
      };

      const toggleExplore = () => {
        if (!this.isDesktopLineView() && !this.isMobileLineView?.()) return false;
        const exploring = !document.body.classList.contains('is-line-map-explore');
        document.body.classList.toggle('is-line-map-explore', exploring);
        this.setLineExploreInert(exploring, expandWidthBtn);
        this.syncLineBannerOffset();
        syncLabels();
        this.mapController?.invalidateSize();
        this.mapController?.fitRouteBounds?.();
        return true;
      };

      if (mq && typeof mq.addEventListener === 'function') {
        mq.addEventListener('change', (ev) => {
          if (ev.matches && document.body?.classList?.contains?.('is-active-line-view') && mapContainer?.style) {
            mapContainer.style.position = '';
            mapContainer.style.height = '';
            mapContainer.style.minHeight = '';
            mapContainer.style.maxHeight = '';
          }
          this.syncLineBannerOffset();
          this._applyMapExpandLabels?.();
          this.mapController?.invalidateSize();
        });
      }

      if (typeof document.addEventListener === 'function') {
        document.addEventListener('keydown', (e) => {
          if (e.key !== 'Escape' || e.defaultPrevented) return;
          if (!document.body?.classList?.contains?.('is-line-map-explore')) return;
          if (window.TransitUtils?.ModalFocusManager?.isOpen?.()) return;
          document.body.classList.remove('is-line-map-explore');
          this.setLineExploreInert(false);
          this.syncLineBannerOffset();
          syncLabels();
          if (expandWidthBtn && typeof expandWidthBtn.focus === 'function') expandWidthBtn.focus();
          this.mapController?.invalidateSize();
          this.mapController?.fitRouteBounds?.();
        });
      }

      return { syncLabels, toggleExplore };
    },

    setupScheduleDockToggle() {
      const card = document.getElementById('line-schedule-card');
      const toggleBtn = document.getElementById('btn-toggle-schedule-dock');
      const handleBtn = document.getElementById('btn-schedule-dock-handle');
      const labelEl = document.getElementById('schedule-dock-toggle-label');
      if (!card || card.dataset.dockReady) return;
      card.dataset.dockReady = '1';

      const syncLabels = () => {
        const collapsed = card.classList.contains('is-collapsed');
        const expanded = collapsed ? 'false' : 'true';
        if (toggleBtn) toggleBtn.setAttribute('aria-expanded', expanded);
        if (handleBtn) handleBtn.setAttribute('aria-expanded', expanded);
        if (labelEl) labelEl.textContent = window.TransitUtils.t(collapsed ? 'schedule.show' : 'schedule.hide');
      };
      this._applyScheduleDockLabels = syncLabels;
      syncLabels();

      const toggleDock = () => {
        card.classList.toggle('is-collapsed');
        syncLabels();
        if (this.isDesktopLineView()) {
          this.mapController?.invalidateSize();
          this.mapController?.fitRouteBounds?.();
        }
      };

      toggleBtn?.addEventListener('click', toggleDock);
      handleBtn?.addEventListener('click', toggleDock);
    },

    updateScheduleDockSummary(dayInfo, headwayText) {
      const summaryEl = document.getElementById('line-schedule-summary');
      if (!summaryEl) return;
      const parts = [];
      if (dayInfo?.first && dayInfo?.last) parts.push(`${dayInfo.first}–${dayInfo.last}`);
      if (dayInfo?.avgHeadwayMin) parts.push(headwayText);
      summaryEl.textContent = parts.length ? `· ${parts.join(' · ')}` : '';
    },

    refreshLineDesktopI18n() {
      this._applyMapExpandLabels?.();
      this._applyScheduleDockLabels?.();
    },

    bindDisruptionBannerDismiss(banner, sig) {
      this._dismissedDisruptionSigs ||= new Set();
      const closeBtn = document.getElementById('btn-dismiss-disruption-banner');
      if (closeBtn) {
        closeBtn.onclick = (e) => {
          e.preventDefault();
          this._dismissedDisruptionSigs.add(sig);
          banner.classList?.add?.('u-hidden');
          banner.style.display = 'none';
          banner.classList?.remove?.('is-expanded');
          const drawer = document.getElementById('rail-alerts-drawer');
          if (drawer) { drawer.classList.remove('is-open'); drawer.setAttribute('aria-hidden', 'true'); }
          const detBtn = document.getElementById('btn-view-disruption-details');
          if (detBtn) detBtn.setAttribute('aria-expanded', 'false');
          this.syncLineBannerOffset();
          this.mapController?.invalidateSize?.();
        };
      }
      if (this._dismissedDisruptionSigs.has(sig)) {
        banner.classList?.add?.('u-hidden');
        banner.style.display = 'none';
        this.syncLineBannerOffset();
        return true;
      }
      return false;
    }
  });

  if (typeof window !== 'undefined') {
    window.ArriboLineDesktop = {
      getBoundsOptions(size) {
        const opts = { maxZoom: 15 };
        const isLine = typeof document !== 'undefined'
          && Boolean(document.body?.classList?.contains?.('is-active-line-view'))
          && !document.body.classList.contains('is-line-map-explore');
        const desktop = isLine
          && typeof window.matchMedia === 'function'
          && window.matchMedia(DESKTOP_MQ).matches;
        if (!isLine) {
          opts.padding = [35, 35];
          return opts;
        }
        if (!desktop) {
          if (!size || size.y < 140 || size.x < 120) {
            opts.padding = [35, 35];
            return opts;
          }
          const mapTop = document.getElementById('map-container')?.getBoundingClientRect?.().top || 0;
          const dirBot = document.querySelector('#view-active-line .direction-bar')?.getBoundingClientRect?.().bottom || mapTop;
          const sheetTop = document.querySelector('#view-active-line .target-card')?.getBoundingClientRect?.().top || (mapTop + size.y);
          let padTop = Math.max(48, Math.min(Math.round(dirBot - mapTop + 60), Math.floor(size.y * 0.38)));
          let padBot = Math.max(36, Math.min(Math.round(mapTop + size.y - sheetTop + 20), Math.floor(size.y * 0.38)));
          const maxSum = Math.floor(size.y * 0.65);
          if (padTop + padBot > maxSum) {
            const scale = maxSum / (padTop + padBot);
            padTop = Math.max(24, Math.floor(padTop * scale));
            padBot = Math.max(24, Math.floor(padBot * scale));
          }
          opts.paddingTopLeft = [32, padTop];
          opts.paddingBottomRight = [32, padBot];
          return opts;
        }
        const railW = Math.round(document.querySelector('#view-active-line .line-workspace-panel')?.getBoundingClientRect?.().width || 410);
        const dockEl = document.getElementById('line-schedule-card');
        const dockH = (dockEl && !dockEl.hidden && typeof dockEl.getBoundingClientRect === 'function')
          ? Math.round(dockEl.getBoundingClientRect().height)
          : 0;
        const telEl = document.getElementById('telemetry-card');
        const telH = (telEl && !telEl.hidden && typeof telEl.getBoundingClientRect === 'function')
          ? Math.round(telEl.getBoundingClientRect().height)
          : 0;
        opts.paddingTopLeft = [Math.min(railW + 48, Math.floor(size.x * 0.45)), 88];
        opts.paddingBottomRight = [48, Math.min(dockH + telH + 56, Math.floor(size.y * 0.62))];
        return opts;
      }
    };
  }
})();
