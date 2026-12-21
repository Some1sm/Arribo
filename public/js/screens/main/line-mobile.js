/* global TransitApp */
(() => {
  'use strict';

  const MQ = '(max-width: 1080px)';
  const $ = (id) => document.getElementById(id);
  const qs = (s) => document.querySelector?.(s);
  const sa = (el, o) => { for (const [k, v] of Object.entries(o)) el?.setAttribute?.(k, v); };
  const cl = () => document.body?.classList;
  const bindAria = (el, key, ca, fb) => {
    sa(el, { 'data-i18n-aria-label': key, 'aria-label': ca });
    if (el.dataset) el.dataset.i18nAriaLabel = key;
    if (window.ArriboI18n?.apply) window.ArriboI18n.apply(el);
    else el.setAttribute?.('aria-label', window.ArriboI18n?.t?.(key) || fb || ca);
  };

  Object.assign(TransitApp.prototype, {
    isMobileLineView() {
      return Boolean(window?.matchMedia?.(MQ)?.matches && cl()?.contains?.('is-active-line-view'));
    },

    syncMobileLineMetrics() {
      const b = document.body, bs = b?.style;
      if (!bs?.setProperty) return;
      const m = this.isMobileLineView();
      cl()?.toggle?.('is-mobile-line-view', m);
      if (!m) { ['--mobile-header-h', '--mobile-map-ctrl-top', '--mobile-map-window'].forEach((k) => bs.removeProperty(k)); return; }
      const hb = Math.max(0, Math.round(qs('.app-header')?.getBoundingClientRect?.().bottom || 56));
      bs.setProperty('--mobile-header-h', `${hb}px`);
      const dr = cl()?.contains?.('is-line-map-explore') ? null : qs('#view-active-line .direction-bar')?.getBoundingClientRect?.();
      bs.setProperty('--mobile-map-ctrl-top', `${dr && dr.height > 0 ? Math.max(8, Math.round(dr.bottom - hb + 8)) : 8}px`);
    },

    setMobileSheetTab(tab) {
      const next = ['departures', 'schedule', 'stops'].includes(tab) ? tab : 'departures';
      if (document.body?.dataset) document.body.dataset.mobileSheetTab = next;
      for (const el of document.querySelectorAll?.('#mobile-sheet-tabs .mobile-sheet-tab') || []) {
        const on = el.dataset?.sheetTab === next;
        el.classList?.toggle?.('active', on);
        sa(el, { 'aria-selected': String(on), tabindex: on ? '0' : '-1' });
      }
    },

    setupMobileSheetTabs() {
      const wrap = $('mobile-sheet-tabs');
      if (!wrap || wrap.dataset?.bound === '1') return;
      if (wrap.dataset) wrap.dataset.bound = '1';
      if (!document.body?.dataset?.mobileSheetTab) this.setMobileSheetTab('departures');
      wrap.addEventListener?.('click', (e) => {
        const btn = e.target?.closest?.('[data-sheet-tab]');
        if (btn) this.setMobileSheetTab(btn.dataset.sheetTab);
      });
      wrap.addEventListener?.('keydown', (e) => {
        const bs = [...wrap.querySelectorAll('[data-sheet-tab]')], i = bs.indexOf(e.target), n = bs.length;
        const j = { ArrowRight: (i + 1) % n, ArrowLeft: (i - 1 + n) % n, Home: 0, End: n - 1 }[e.key];
        if (i < 0 || !n || j === undefined) return;
        e.preventDefault(); this.setMobileSheetTab(bs[j].dataset.sheetTab); bs[j].focus?.();
      });
      const src = $('stops-total-count'), dst = $('mobile-sheet-stops-count');
      const sync = () => { const v = (src?.textContent || '').trim(); if (dst) dst.textContent = v && v !== '--' ? ` (${v})` : ''; };
      sync();
      if (src && typeof MutationObserver === 'function') {
        this._mobileStopsCountObserver?.disconnect?.();
        (this._mobileStopsCountObserver = new MutationObserver(sync)).observe(src, { childList: true, characterData: true, subtree: true });
      }
      const onR = () => { if (this.isMobileLineView()) this.syncMobileLineMetrics(); };
      if (typeof window?.addEventListener === 'function' && !this._mobileResizeBound) { this._mobileResizeBound = true; window.addEventListener('resize', onR); }
      this.setupMobileSheetDrag();
      if (typeof ResizeObserver === 'function' && !this._mobileBannerObserver) {
        const els = [qs('.app-header'), qs('#view-active-line .direction-bar'), $('route-disruption-banner'), $('upstream-outage-banner')].filter(Boolean);
        if (els.length) { this._mobileBannerObserver = new ResizeObserver(onR); els.forEach((e) => this._mobileBannerObserver.observe(e)); }
      }
    },

    setupMobileSheetDrag() {
      const card = qs('#view-active-line .target-card');
      if (!card || card.dataset?.dragBound === '1') return;
      if (card.dataset) card.dataset.dragBound = '1';
      let h = card.querySelector?.('.mobile-sheet-drag-handle');
      if (!h && document.createElement && card.appendChild) {
        h = document.createElement('div');
        h.className = 'mobile-sheet-drag-handle';
        sa(h, { role: 'separator', 'aria-orientation': 'horizontal', tabindex: '0' });
        card.appendChild(h);
        bindAria(h, 'line.resizeAria', 'Alçada del mapa', $('map-resize-bar')?.getAttribute('aria-label'));
      }
      if (!h?.addEventListener) return;
      const bs = document.body?.style, inv = () => this.mapController?.invalidateSize?.();
      const bnd = () => { const vh = window?.innerHeight || 800, db = qs('#view-active-line .direction-bar')?.getBoundingClientRect?.().bottom || 220; return { min: 56, max: Math.max(136, Math.round(vh - Math.min(db, vh * 0.55) - 110)) }; };
      const cur = () => { const v = parseFloat(bs?.getPropertyValue?.('--mobile-map-window') || ''); if (Number.isFinite(v)) return v; const mt = typeof getComputedStyle === 'function' ? parseFloat(getComputedStyle(card).marginTop) : NaN; return Number.isFinite(mt) ? mt : 200; };
      const put = (px) => { const { min, max } = bnd(), c = Math.max(min, Math.min(max, Math.round(px))); bs?.setProperty?.('--mobile-map-window', `${c}px`); sa(h, { 'aria-valuemin': String(min), 'aria-valuemax': String(max), 'aria-valuenow': String(c) }); };
      let d = false, y0 = 0, w0 = 0;
      const end = (e) => { if (!d) return; d = false; h.releasePointerCapture?.(e.pointerId); card.classList?.remove?.('is-sheet-dragging'); inv(); };
      h.addEventListener('pointerdown', (e) => { if (!this.isMobileLineView() || (e.pointerType === 'mouse' && e.button !== 0)) return; d = true; y0 = e.clientY; w0 = cur(); h.setPointerCapture?.(e.pointerId); card.classList?.add?.('is-sheet-dragging'); e.preventDefault(); });
      h.addEventListener('pointermove', (e) => { if (d) put(w0 + e.clientY - y0); });
      h.addEventListener('pointerup', end); h.addEventListener('pointercancel', end);
      h.addEventListener('dblclick', () => { bs?.removeProperty?.('--mobile-map-window'); inv(); });
      h.addEventListener('keydown', (e) => { if (!this.isMobileLineView()) return; const { min, max } = bnd(), nx = { ArrowDown: cur() + 32, ArrowUp: cur() - 32, Home: min, End: max }[e.key]; if (nx === undefined) return; e.preventDefault(); put(nx); inv(); });
    },

    _resolveVehicleModalLabel(bus, ctx = {}) {
      const mc = this.mapController;
      if ((bus?.lineCode || bus?.lineId || ctx?.lineCode || mc?.currentLineId || bus?.vehicleRef || bus?.vehicleId) && typeof mc?.buildVehicleAriaLabel === 'function') {
        return mc.buildVehicleAriaLabel(bus, ctx);
      }
      const mode = bus?.mode || (bus?.positionSource === 'gtfsrt' ? 'rail' : (bus?.positionSource === 'metro_predictions' ? 'metro' : ''));
      const key = { rail: 'netMap.modeRail', metro: 'netMap.modeMetro', tram: 'netMap.modeTram', bus: 'netMap.modeBus' }[mode] || 'line.vehicleAria';
      return window.ArriboI18n?.t ? window.ArriboI18n.t(key) : ({ rail: 'Tren', metro: 'Metro', tram: 'Tramvia', bus: 'Bus' }[mode] || 'Vehicle');
    },

    openVehicleModal(bus, ctx) {
      if (!bus || !this.mapController?.buildBusPopupHtml) return;
      this._activeVehicleModal = { bus, ctx };
      let m = $('vehicle-modal-backdrop');
      if (!m) {
        m = document.createElement('div');
        m.id = 'vehicle-modal-backdrop'; m.className = 'stop-modal-backdrop';
        sa(m, { role: 'dialog', 'aria-modal': 'true' });
        m.innerHTML = '<div class="stop-modal vehicle-modal"><button type="button" class="modal-close-btn vehicle-modal-close" id="vehicle-modal-close-btn">&times;</button><div class="vehicle-modal-body" id="vehicle-modal-body"></div></div>';
        document.body.appendChild(m);
        const cb = $('vehicle-modal-close-btn');
        if (cb) {
          bindAria(cb, 'common.closeWindow', 'Tancar finestra', $('modal-close-btn')?.getAttribute('aria-label'));
          cb.addEventListener('click', () => this.closeVehicleModal());
        }
        m.addEventListener('click', (e) => { if (e.target === m) this.closeVehicleModal(); });
      }
      m.setAttribute?.('aria-label', this._resolveVehicleModalLabel(bus, ctx));
      const body = $('vehicle-modal-body');
      body.innerHTML = this.mapController.buildBusPopupHtml(bus, ctx);
      window.TransitUtils?.bindMapPopupHandlers?.(body);
      this._openModalBackdrop?.(m, $('vehicle-modal-close-btn'), { onClose: () => this.closeVehicleModal() });
    },

    refreshVehicleModal() {
      const m = $('vehicle-modal-backdrop');
      if (!m?.classList?.contains?.('active') || !this._activeVehicleModal) return;
      const { bus, ctx } = this._activeVehicleModal;
      m.setAttribute?.('aria-label', this._resolveVehicleModalLabel(bus, ctx));
      const body = $('vehicle-modal-body');
      if (body && this.mapController?.buildBusPopupHtml) {
        body.innerHTML = this.mapController.buildBusPopupHtml(bus, ctx);
        window.TransitUtils?.bindMapPopupHandlers?.(body);
      }
    },

    closeVehicleModal() { this._activeVehicleModal = null; const m = $('vehicle-modal-backdrop'); if (m) this._closeModalBackdrop?.(m); }
  });
})();
