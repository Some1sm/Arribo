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
      if (!this.isDesktopLineView() || cl()?.contains?.(EXPL)) { bs.removeProperty('--line-banner-offset'); this.syncMobileLineMetrics?.(); return; }
      const hb = qs('.app-header')?.getBoundingClientRect?.().bottom || 56;
      let mb = hb;
      for (const id of BN) {
        const el = $(id);
        if (!el || el.hidden || el.classList?.contains?.('u-hidden') || el.style?.display === 'none') continue;
        const r = el.getBoundingClientRect?.();
        if (r && r.height > 0 && r.bottom > mb) mb = r.bottom;
      }
      bs.setProperty('--line-banner-offset', `${Math.max(0, Math.round(mb - hb))}px`);
    },

    enterActiveLineDesktop() {
      const c = cl();
      c?.remove('is-landing-view', 'is-map-explore', 'is-map-collapsed', EXPL);
      c?.add(ACT);
      this.setLineExploreInert?.(false);
      this.setupMobileSheetTabs?.();
      clear($('map-container'));
      this.syncLineBannerOffset();
      this._applyMapExpandLabels?.();
    },

    exitActiveLineDesktop() {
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
        cl().toggle(EXPL, on); this.setLineExploreInert(on, btn); rf();
        if (!on) rs();
        return true;
      };
      window?.matchMedia?.(MQ)?.addEventListener?.('change', (ev) => {
        if (ev.matches && cl()?.contains?.(ACT)) clear(mc);
        this.syncLineBannerOffset(); this._applyMapExpandLabels?.(); this.mapController?.invalidateSize();
      });
      document.addEventListener?.('keydown', (e) => {
        if (e.key !== 'Escape' || e.defaultPrevented || !cl()?.contains?.(EXPL) || window.TransitUtils?.ModalFocusManager?.isOpen?.()) return;
        cl().remove(EXPL); this.setLineExploreInert(false); rf(); rs(); btn?.focus?.();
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
    },

    renderMapDirectionLegend(lData, isBoth, primaryColor, secondaryColor) {
      const legend = document.getElementById('map-direction-legend');
      if (!legend) return;
      const dirs = (lData?.allDirections && lData.allDirections.length >= 2)
        ? lData.allDirections
        : (lData?.directions || []);
      const hasTwoDirs = dirs.length >= 2 || Boolean(lData?.secondaryStops?.length || lData?.secondaryCoords?.length);
      if (!isBoth || !hasTwoDirs) {
        legend.hidden = true;
        legend.replaceChildren();
        return;
      }

      legend.hidden = false;
      legend.replaceChildren();

      const labelEl = document.createElement('span');
      labelEl.className = 'map-dir-legend-label';
      labelEl.textContent = window.TransitUtils.t('map.dirLegendLabel');
      legend.appendChild(labelEl);

      const items = [
        {
          name: dirs[0]?.name || window.TransitUtils.t('app.dirN', { id: 1 }),
          color: primaryColor || 'var(--c10-primary)'
        },
        {
          name: dirs[1]?.name || window.TransitUtils.t('app.dirN', { id: 2 }),
          color: secondaryColor || 'var(--brand)'
        }
      ];

      const itemsWrap = Object.assign(document.createElement('div'), { className: 'map-dir-legend-items' });
      for (const item of items) {
        const chip = document.createElement('span');
        chip.className = 'map-dir-legend-item';
        const dot = document.createElement('span');
        dot.className = 'map-dir-legend-dot';
        dot.setAttribute('aria-hidden', 'true');
        dot.style.setProperty('--dir-dot-color', item.color);
        const text = document.createElement('span');
        text.textContent = item.name;
        chip.append(dot, text);
        itemsWrap.appendChild(chip);
      }
      legend.appendChild(itemsWrap);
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
