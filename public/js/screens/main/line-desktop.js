/* global TransitApp */
(() => {
  'use strict';

  const DESKTOP_MQ = '(min-width: 1081px)';
  const $ = (id) => document.getElementById(id);
  const qs = (s) => document.querySelector?.(s);
  const clearInline = (el) => {
    if (el?.style) for (const k of ['position', 'height', 'minHeight', 'maxHeight']) el.style[k] = '';
  };
  const hOf = (el) => (el && !el.hidden ? Math.round(el.getBoundingClientRect?.().height || 0) : 0);
  const BANNERS = ['upstream-outage-banner', 'route-disruption-banner', 'reorder-mode-banner'];
  const INERT_QS = ['.line-selector-section', '.direction-bar', '.line-workspace-panel', '.corridor-section'];

  Object.assign(TransitApp.prototype, {
    isDesktopLineView() {
      return Boolean(window?.matchMedia?.(DESKTOP_MQ)?.matches && document.body?.classList?.contains?.('is-active-line-view'));
    },

    syncLineBannerOffset() {
      const b = document.body;
      if (!b?.style?.setProperty) return;
      if (!this.isDesktopLineView() || b.classList?.contains?.('is-line-map-explore')) {
        b.style.removeProperty('--line-banner-offset');
        this.syncMobileLineMetrics?.();
        return;
      }
      const hb = qs('.app-header')?.getBoundingClientRect?.().bottom || 56;
      let maxB = hb;
      for (const id of BANNERS) {
        const el = $(id);
        if (!el || el.hidden || el.classList?.contains?.('u-hidden') || el.style?.display === 'none') continue;
        const r = el.getBoundingClientRect?.();
        if (r && r.height > 0 && r.bottom > maxB) maxB = r.bottom;
      }
      b.style.setProperty('--line-banner-offset', `${Math.max(0, Math.round(maxB - hb))}px`);
    },

    enterActiveLineDesktop() {
      const cl = document.body?.classList;
      cl?.remove('is-landing-view', 'is-map-explore', 'is-map-collapsed', 'is-line-map-explore');
      cl?.add('is-active-line-view');
      this.setLineExploreInert?.(false);
      this.setupMobileSheetTabs?.();
      clearInline($('map-container'));
      this.syncLineBannerOffset();
      this._applyMapExpandLabels?.();
    },

    exitActiveLineDesktop() {
      const b = document.body;
      b?.classList?.add('is-landing-view');
      b?.classList?.remove('is-active-line-view', 'is-line-map-explore');
      b?.style?.removeProperty?.('--line-banner-offset');
      this.syncMobileLineMetrics?.();
      this.setLineExploreInert?.(false);
    },

    setLineExploreInert(isInert, focusTarget = null) {
      const inert = Boolean(isInert);
      const list = [
        ...INERT_QS.map((s) => qs(`#view-active-line ${s}`)),
        $('mobile-sheet-tabs'),
        $('line-schedule-card'),
        ...BANNERS.map($),
        qs('.app-footer')
      ].filter(Boolean);
      const active = document.activeElement;
      let trapped = false;
      for (const el of list) {
        if (inert && active && el.contains?.(active)) trapped = true;
        el.inert = inert;
      }
      if (inert && trapped) focusTarget?.focus?.();
    },

    setupLineDesktopExplore(btn, label, mc) {
      const mq = window?.matchMedia?.(DESKTOP_MQ);
      const t = (k) => window.TransitUtils.t(k);
      const syncLabels = () => {
        if (!this.isDesktopLineView() && !this.isMobileLineView?.()) return false;
        const on = Boolean(document.body?.classList?.contains?.('is-line-map-explore'));
        btn?.classList?.toggle?.('active', on);
        btn?.setAttribute?.('aria-pressed', String(on));
        if (label) label.textContent = t(on ? 'map.showPanel' : 'map.wide');
        if (btn) btn.title = t(on ? 'map.showPanelTitle' : 'map.exploreTitle');
        return true;
      };
      const refresh = () => { this.syncLineBannerOffset(); syncLabels(); this.mapController?.invalidateSize(); this.mapController?.fitRouteBounds?.(); };
      const toggleExplore = () => {
        if (!this.isDesktopLineView() && !this.isMobileLineView?.()) return false;
        const on = !document.body.classList.contains('is-line-map-explore');
        document.body.classList.toggle('is-line-map-explore', on);
        this.setLineExploreInert(on, btn);
        refresh();
        return true;
      };
      mq?.addEventListener?.('change', (ev) => {
        if (ev.matches && document.body?.classList?.contains?.('is-active-line-view')) clearInline(mc);
        this.syncLineBannerOffset();
        this._applyMapExpandLabels?.();
        this.mapController?.invalidateSize();
      });
      document.addEventListener?.('keydown', (e) => {
        if (e.key !== 'Escape' || e.defaultPrevented || !document.body?.classList?.contains?.('is-line-map-explore') || window.TransitUtils?.ModalFocusManager?.isOpen?.()) return;
        document.body.classList.remove('is-line-map-explore');
        this.setLineExploreInert(false);
        refresh();
        btn?.focus?.();
      });
      return { syncLabels, toggleExplore };
    },

    setupScheduleDockToggle() {
      const card = $('line-schedule-card');
      if (!card || card.dataset.dockReady) return;
      card.dataset.dockReady = '1';
      const toggleBtn = $('btn-toggle-schedule-dock');
      const handleBtn = $('btn-schedule-dock-handle');
      const labelEl = $('schedule-dock-toggle-label');
      const syncLabels = () => {
        const c = card.classList.contains('is-collapsed');
        const ex = c ? 'false' : 'true';
        toggleBtn?.setAttribute('aria-expanded', ex);
        handleBtn?.setAttribute('aria-expanded', ex);
        if (labelEl) labelEl.textContent = window.TransitUtils.t(c ? 'schedule.show' : 'schedule.hide');
      };
      this._applyScheduleDockLabels = syncLabels;
      syncLabels();
      const toggle = () => {
        card.classList.toggle('is-collapsed');
        syncLabels();
        if (this.isDesktopLineView()) { this.mapController?.invalidateSize(); this.mapController?.fitRouteBounds?.(); }
      };
      toggleBtn?.addEventListener('click', toggle);
      handleBtn?.addEventListener('click', toggle);
    },

    updateScheduleDockSummary(dayInfo, headwayText) {
      const el = $('line-schedule-summary');
      if (!el) return;
      const parts = [];
      if (dayInfo?.first && dayInfo?.last) parts.push(`${dayInfo.first}–${dayInfo.last}`);
      if (dayInfo?.avgHeadwayMin) parts.push(headwayText);
      el.textContent = parts.length ? `· ${parts.join(' · ')}` : '';
    },

    refreshLineDesktopI18n() {
      this._applyMapExpandLabels?.();
      this._applyScheduleDockLabels?.();
    },

    bindDisruptionBannerDismiss(banner, sig) {
      this._dismissedDisruptionSigs ||= new Set();
      const hide = () => { banner.classList?.add?.('u-hidden'); banner.style.display = 'none'; this.syncLineBannerOffset(); };
      const closeBtn = $('btn-dismiss-disruption-banner');
      if (closeBtn) {
        closeBtn.onclick = (e) => {
          e.preventDefault();
          this._dismissedDisruptionSigs.add(sig);
          hide();
          banner.classList?.remove?.('is-expanded');
          const d = $('rail-alerts-drawer');
          if (d) { d.classList.remove('is-open'); d.setAttribute('aria-hidden', 'true'); }
          $('btn-view-disruption-details')?.setAttribute('aria-expanded', 'false');
          this.mapController?.invalidateSize?.();
        };
      }
      if (this._dismissedDisruptionSigs.has(sig)) { hide(); return true; }
      return false;
    }
  });

  if (typeof window !== 'undefined') {
    window.ArriboLineDesktop = {
      getBoundsOptions(size) {
        const opts = { maxZoom: 15 };
        const isLine = Boolean(typeof document !== 'undefined' && document.body?.classList?.contains?.('is-active-line-view') && !document.body.classList.contains('is-line-map-explore'));
        if (!isLine) return { ...opts, padding: [35, 35] };
        if (!window.matchMedia?.(DESKTOP_MQ)?.matches) {
          if (!size || size.y < 140 || size.x < 120) return { ...opts, padding: [35, 35] };
          const mt = $('map-container')?.getBoundingClientRect?.().top || 0;
          const db = qs('#view-active-line .direction-bar')?.getBoundingClientRect?.().bottom || mt;
          const st = qs('#view-active-line .target-card')?.getBoundingClientRect?.().top || (mt + size.y);
          let pt = Math.max(48, Math.min(Math.round(db - mt + 60), Math.floor(size.y * 0.38)));
          let pb = Math.max(36, Math.min(Math.round(mt + size.y - st + 20), Math.floor(size.y * 0.38)));
          const ms = Math.floor(size.y * 0.65);
          if (pt + pb > ms) { const k = ms / (pt + pb); pt = Math.max(24, Math.floor(pt * k)); pb = Math.max(24, Math.floor(pb * k)); }
          return { ...opts, paddingTopLeft: [32, pt], paddingBottomRight: [32, pb] };
        }
        const rw = Math.round(qs('#view-active-line .line-workspace-panel')?.getBoundingClientRect?.().width || 410);
        return { ...opts, paddingTopLeft: [Math.min(rw + 48, Math.floor(size.x * 0.45)), 88], paddingBottomRight: [48, Math.min(hOf($('line-schedule-card')) + hOf($('telemetry-card')) + 56, Math.floor(size.y * 0.62))] };
      }
    };
  }
})();
