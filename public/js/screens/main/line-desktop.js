/* global TransitApp */
(() => {
  'use strict';

  const MQ = '(min-width: 1081px)';
  const $ = (id) => document.getElementById(id);
  const qs = (s) => document.querySelector?.(s);
  const clear = (el) => { if (el?.style) for (const k of ['position', 'height', 'minHeight', 'maxHeight']) el.style[k] = ''; };
  const hOf = (el) => (el && !el.hidden ? Math.round(el.getBoundingClientRect?.().height || 0) : 0);
  const BN = ['upstream-outage-banner', 'route-disruption-banner', 'reorder-mode-banner'];
  const cl = () => document.body?.classList;
  const EXPL = 'is-line-map-explore';
  const ACT = 'is-active-line-view';

  Object.assign(TransitApp.prototype, {
    isDesktopLineView() {
      return Boolean(window?.matchMedia?.(MQ)?.matches && cl()?.contains?.(ACT));
    },

    syncLineBannerOffset() {
      const bs = document.body?.style;
      if (!bs?.setProperty) return;
      if (!this.isDesktopLineView() || cl()?.contains?.(EXPL)) {
        this._lastLineBannerOffset = null;
        bs.removeProperty('--line-banner-offset');
        this.syncMobileLineMetrics?.();
        return;
      }
      const hb = qs('.app-header')?.getBoundingClientRect?.().bottom || 56;
      let mb = hb;
      for (const id of BN) {
        const el = $(id);
        if (!el || el.hidden || el.classList?.contains?.('u-hidden') || el.style?.display === 'none') continue;
        const r = el.getBoundingClientRect?.();
        if (r && r.height > 0 && r.bottom > mb) mb = r.bottom;
      }
      const next = `${Math.max(0, Math.round(mb - hb))}px`;
      if (this._lastLineBannerOffset === next) return;
      this._lastLineBannerOffset = next;
      bs.setProperty('--line-banner-offset', next);
    },

    _scheduleDesktopBannerSync() {
      if (!this.isDesktopLineView() || cl()?.contains?.(EXPL)) return;
      const raf = window?.requestAnimationFrame;
      if (typeof raf === 'function') {
        if (this._desktopBannerRaf) return;
        this._desktopBannerRaf = raf(() => {
          this._desktopBannerRaf = 0;
          this.syncLineBannerOffset();
        });
        return;
      }
      this.syncLineBannerOffset();
    },

    _bindDesktopBannerSync() {
      if (!this._desktopBannerSyncHandler && typeof window?.addEventListener === 'function') {
        this._desktopBannerSyncHandler = () => this._scheduleDesktopBannerSync();
        window.addEventListener('scroll', this._desktopBannerSyncHandler, { passive: true });
        window.addEventListener('resize', this._desktopBannerSyncHandler, { passive: true });
      }
      if (!this._desktopBannerObserver && typeof ResizeObserver === 'function') {
        const els = [qs('.app-header'), ...BN.map($)].filter(Boolean);
        if (els.length) {
          this._desktopBannerObserver = new ResizeObserver(() => this._scheduleDesktopBannerSync());
          els.forEach((el) => this._desktopBannerObserver.observe(el));
        }
      }
    },

    _unbindDesktopBannerSync() {
      if (this._desktopBannerSyncHandler && typeof window?.removeEventListener === 'function') {
        window.removeEventListener('scroll', this._desktopBannerSyncHandler);
        window.removeEventListener('resize', this._desktopBannerSyncHandler);
      }
      this._desktopBannerSyncHandler = null;
      if (this._desktopBannerObserver) {
        this._desktopBannerObserver.disconnect?.();
        this._desktopBannerObserver = null;
      }
      if (this._desktopBannerRaf) {
        window?.cancelAnimationFrame?.(this._desktopBannerRaf);
        this._desktopBannerRaf = 0;
      }
    },

    enterActiveLineDesktop() {
      const c = cl();
      c?.remove('is-landing-view', 'is-map-explore', 'is-map-collapsed', EXPL);
      c?.add(ACT);
      this.setLineExploreInert?.(false);
      this.setupMobileSheetTabs?.();
      clear($('map-container'));
      this._bindDesktopBannerSync();
      this.syncLineBannerOffset();
      this._applyMapExpandLabels?.();
    },

    exitActiveLineDesktop() {
      this._unbindDesktopBannerSync();
      this._lastLineBannerOffset = null;
      const c = cl();
      c?.add('is-landing-view'); c?.remove(ACT, EXPL);
      document.body?.style?.removeProperty?.('--line-banner-offset');
      this.syncMobileLineMetrics?.();
      this.closeVehicleModal?.();
      this.setLineExploreInert?.(false);
    },

    setLineExploreInert(v, focusEl = null) {
      const inert = Boolean(v), act = document.activeElement;
      const list = [...['.line-selector-section', '.direction-bar', '.line-workspace-panel', '.corridor-section'].map((s) => qs(`#view-active-line ${s}`)), $('mobile-sheet-tabs'), $('line-schedule-card'), ...BN.map($), qs('.app-footer')].filter(Boolean);
      let trp = false;
      for (const el of list) { if (inert && act && el.contains?.(act)) trp = true; el.inert = inert; }
      if (inert && trp) focusEl?.focus?.();
    },

    setupLineDesktopExplore(btn, label, mc) {
      const t = (k) => window.TransitUtils.t(k);
      const isLine = () => this.isDesktopLineView() || this.isMobileLineView?.();
      const syncLabels = () => {
        if (!isLine()) return false;
        const on = Boolean(cl()?.contains?.(EXPL));
        btn?.classList?.toggle?.('active', on);
        btn?.setAttribute?.('aria-pressed', String(on));
        if (label) label.textContent = t(on ? 'map.showPanel' : 'map.wide');
        if (btn) btn.title = t(on ? 'map.showPanelTitle' : 'map.exploreTitle');
        return true;
      };
      const rf = () => { this.syncLineBannerOffset(); syncLabels(); this.mapController?.invalidateSize(); this.mapController?.fitRouteBounds?.(); };
      const rs = () => { if (this._pey) { window.scrollTo?.(0, this._pey); this._pey = 0; } };
      const toggleExplore = () => {
        if (!isLine()) return false;
        const on = !cl().contains(EXPL);
        if (on) { this._pey = window.scrollY || 0; window.scrollTo?.(0, 0); }
        cl().toggle(EXPL, on); this.setLineExploreInert(on, btn);
        if (!on) rs();
        rf();
        return true;
      };
      window?.matchMedia?.(MQ)?.addEventListener?.('change', (ev) => {
        if (ev.matches && cl()?.contains?.(ACT)) clear(mc);
        this.syncLineBannerOffset(); this._applyMapExpandLabels?.(); this.mapController?.invalidateSize();
      });
      document.addEventListener?.('keydown', (e) => {
        if (e.key !== 'Escape' || e.defaultPrevented || !cl()?.contains?.(EXPL) || window.TransitUtils?.ModalFocusManager?.isOpen?.()) return;
        cl().remove(EXPL); this.setLineExploreInert(false); rs(); rf(); btn?.focus?.();
      });
      return { syncLabels, toggleExplore };
    },

    setupScheduleDockToggle() {
      const card = $('line-schedule-card');
      if (!card || card.dataset.dockReady) return;
      card.dataset.dockReady = '1';
      const tb = $('btn-toggle-schedule-dock'), hb = $('btn-schedule-dock-handle'), lb = $('schedule-dock-toggle-label');
      const sync = () => {
        const c = card.classList.contains('is-collapsed'), ex = String(!c);
        tb?.setAttribute('aria-expanded', ex); hb?.setAttribute('aria-expanded', ex);
        if (lb) lb.textContent = window.TransitUtils.t(c ? 'schedule.show' : 'schedule.hide');
      };
      this._applyScheduleDockLabels = sync; sync();
      const tog = () => { card.classList.toggle('is-collapsed'); sync(); if (this.isDesktopLineView()) { this.mapController?.invalidateSize(); this.mapController?.fitRouteBounds?.(); } };
      tb?.addEventListener('click', tog); hb?.addEventListener('click', tog);
    },

    updateScheduleDockSummary(d, hw) {
      const el = $('line-schedule-summary');
      if (!el) return;
      const p = [d?.first && d?.last ? `${d.first}–${d.last}` : '', d?.avgHeadwayMin ? hw : ''].filter(Boolean);
      el.textContent = p.length ? `· ${p.join(' · ')}` : '';
    },

    refreshLineDesktopI18n() { this._applyMapExpandLabels?.(); this._applyScheduleDockLabels?.(); },

    bindDisruptionBannerDismiss(bn, sig) {
      const s = (this._dds ||= new Set());
      const hide = () => { bn.classList?.add?.('u-hidden'); bn.style.display = 'none'; this.syncLineBannerOffset(); };
      const cb = $('btn-dismiss-disruption-banner');
      if (cb) cb.onclick = (e) => {
        e.preventDefault(); s.add(sig); hide(); bn.classList?.remove?.('is-expanded');
        const d = $('rail-alerts-drawer');
        if (d) { d.classList.remove('is-open'); d.setAttribute('aria-hidden', 'true'); }
        $('btn-view-disruption-details')?.setAttribute('aria-expanded', 'false');
        this.mapController?.invalidateSize?.();
      };
      if (s.has(sig)) { hide(); return true; }
      return false;
    }
  });

  if (typeof window !== 'undefined') {
    window.ArriboLineDesktop = {
      getBoundsOptions(size) {
        const opts = { maxZoom: 15 };
        if (typeof document === 'undefined' || !cl()?.contains?.(ACT) || cl().contains(EXPL)) return { ...opts, padding: [35, 35] };
        if (!window.matchMedia?.(MQ)?.matches) {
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
