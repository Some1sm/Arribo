/* global TransitApp */
(() => {
  'use strict';

  const doc = document;
  const MQ = '(max-width: 1080px)';
  const MW = '--mobile-map-window';
  const HH = '--mobile-header-h';
  const CT = '--mobile-map-ctrl-top';
  const DB = '#view-active-line .direction-bar';
  const $ = (id) => doc.getElementById(id);
  const qs = (s) => doc.querySelector?.(s);
  const sa = (el, o, p = '') => { for (const [k, v] of Object.entries(o)) el?.setAttribute?.(p + k, String(v)); };
  const ga = (el, k) => el?.getAttribute?.(k);
  const on = (el, t, f) => el?.addEventListener?.(t, f);
  const rect = (el) => el?.getBoundingClientRect?.();
  const cl = () => doc.body?.classList;
  const fin = Number.isFinite;
  const { max: mx, min: mn, round: rd } = Math;
  // Skips unchanged values: a custom property restyles everything below it.
  const setVar = (s, k, v) => { if (s?.setProperty && s.getPropertyValue?.(k) !== v) s.setProperty(k, v); };

  Object.assign(TransitApp.prototype, {
    isMobileLineView() {
      return Boolean(window?.matchMedia?.(MQ)?.matches && cl()?.contains?.('is-active-line-view'));
    },

    syncMobileLineMetrics({ aria = true } = {}) {
      const bs = doc.body?.style;
      if (!bs?.setProperty) return;
      const m = this.isMobileLineView();
      cl()?.toggle?.('is-mobile-line-view', m);
      // Only the map's controls read CT, so it lives there and not on <body>.
      const map = $('map-container')?.style;
      if (!m) { [HH, MW].forEach((k) => bs.removeProperty(k)); map?.removeProperty?.(CT); return; }
      const hb = mx(0, rd(rect(qs('.app-header'))?.bottom || 56));
      const dr = cl()?.contains?.('is-line-map-explore') ? null : qs('#view-active-line .direction-bar')?.getBoundingClientRect?.();
      setVar(bs, HH, `${hb}px`);
      setVar(map, CT, `${dr && dr.height > 0 ? Math.round(dr.bottom - hb + 12) : 12}px`);
      if (aria) this._syncMobileSheetAria?.();
    },

    setMobileSheetTab(tab) {
      const next = ['departures', 'schedule', 'stops'].includes(tab) ? tab : 'departures';
      if (doc.body?.dataset) doc.body.dataset.mobileSheetTab = next;
      for (const el of doc.querySelectorAll?.('#mobile-sheet-tabs .mobile-sheet-tab') || []) {
        const active = el.dataset?.sheetTab === next;
        el.classList?.toggle?.('active', active);
        sa(el, { 'aria-selected': active, tabindex: active ? 0 : -1 });
      }
    },

    setupMobileSheetTabs() {
      const wrap = $('mobile-sheet-tabs');
      if (!wrap || wrap.dataset?.bound === '1') return;
      if (wrap.dataset) wrap.dataset.bound = '1';
      if (!doc.body?.dataset?.mobileSheetTab) this.setMobileSheetTab('departures');
      on(wrap, 'click', (e) => {
        const btn = e.target?.closest?.('[data-sheet-tab]');
        if (btn) this.setMobileSheetTab(btn.dataset.sheetTab);
      });
      on(wrap, 'keydown', (e) => {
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
      // Scrolling only moves the controls (the sheet's ARIA range is
      // scroll-invariant): at most once a frame, without the ARIA pass.
      let raf = 0;
      const onS = () => { if (!raf) raf = requestAnimationFrame(() => { raf = 0; if (this.isMobileLineView()) this.syncMobileLineMetrics({ aria: false }); }); };
      if (typeof window?.addEventListener === 'function' && !this._mobileResizeBound) { this._mobileResizeBound = true; window.addEventListener('resize', onR); window.addEventListener('scroll', onS, { passive: true }); }
      this.setupMobileSheetDrag();
      if (typeof ResizeObserver === 'function' && !this._mobileBannerObserver) {
        const els = [qs('.app-header'), qs(DB), $('route-disruption-banner'), $('upstream-outage-banner')].filter(Boolean);
        if (els.length) { this._mobileBannerObserver = new ResizeObserver(onR); els.forEach((e) => this._mobileBannerObserver.observe(e)); }
      }
    },

    setupMobileSheetDrag() {
      const card = qs('#view-active-line .target-card');
      if (!card || card.dataset?.dragBound === '1') return;
      if (card.dataset) card.dataset.dragBound = '1';
      let h = card.querySelector?.('.mobile-sheet-drag-handle');
      if (!h && doc.createElement && (card.prepend || card.insertBefore)) {
        h = doc.createElement('div');
        h.className = 'mobile-sheet-drag-handle';
        const rb = $('map-resize-bar'), title = ga(rb, 'title') || rb?.title;
        sa(h, { role: 'separator', tabindex: 0, ...(title ? { title } : {}) });
        sa(h, { orientation: 'horizontal', controls: 'map-container', label: ga(rb, 'aria-label') || 'Alçada del mapa' }, 'aria-');
        if (card.prepend) card.prepend(h);
        else card.insertBefore(h, card.firstChild);
      }
      if (!h?.addEventListener) return;
      const bs = doc.body?.style, mob = () => this.isMobileLineView(), inv = () => this.mapController?.invalidateSize?.();
      const drg = (f) => card.classList?.toggle?.('is-sheet-dragging', f);
      const bnd = () => {
        const vh = window?.innerHeight || 800, rb = rect(qs(DB))?.bottom;
        const top = mx(56, mn(fin(rb) ? rb + (window?.scrollY || 0) : 220, vh * 0.55));
        return { min: 56, max: mx(136, mn(vh - 110, rd(vh - top - 110))) };
      };
      const cur = () => {
        const v = parseFloat(bs?.getPropertyValue?.(MW) || '');
        if (fin(v)) return v;
        const mt = typeof getComputedStyle === 'function' ? parseFloat(getComputedStyle(card).marginTop) : NaN;
        return fin(mt) ? mt : 200;
      };
      const syncAria = (px = cur()) => {
        const { min, max } = bnd(), c = mx(min, mn(max, rd(px)));
        sa(h, { valuemin: min, valuemax: max, valuenow: c, valuetext: `${c} px` }, 'aria-');
        return c;
      };
      this._syncMobileSheetAria = () => syncAria();
      const put = (px) => bs?.setProperty?.(MW, `${syncAria(px)}px`);
      const cycle = () => {
        const { min, max } = bnd(), ps = [min, rd((min + max) / 2), max], c = cur();
        put(ps.find((p) => p > c + 8) ?? min);
        inv();
      };
      syncAria();
      let d = false, drag = false, sc = false, st = null, y0 = 0, w0 = 0;
      const clr = () => { sc = false; clearTimeout(st); st = null; };
      const end = (e) => {
        if (!d) return;
        d = false;
        const moved = drag;
        drag = false;
        if (moved) { sc = true; clearTimeout(st); st = setTimeout(clr, 0); }
        h.releasePointerCapture?.(e.pointerId);
        drg(false);
        if (moved) inv();
      };
      on(h, 'pointerdown', (e) => {
        if (!mob() || (e.pointerType === 'mouse' && e.button !== 0)) return;
        d = true; drag = false; y0 = e.clientY; w0 = cur();
        h.setPointerCapture?.(e.pointerId);
        if (e.pointerType === 'mouse') e.preventDefault();
      });
      on(h, 'pointermove', (e) => {
        if (!d) return;
        const dy = e.clientY - y0;
        if (!drag && Math.abs(dy) >= 4) { drag = true; drg(true); }
        if (drag) put(w0 + dy);
      });
      on(h, 'pointerup', end);
      on(h, 'pointercancel', end);
      on(h, 'click', () => { if (mob()) { if (sc) clr(); else cycle(); } });
      on(h, 'dblclick', () => { if (!mob()) return; bs?.removeProperty?.(MW); syncAria(); inv(); });
      on(h, 'keydown', (e) => {
        if (!mob()) return;
        if (/^(Enter| |Spacebar)$/.test(e.key)) { e.preventDefault(); cycle(); return; }
        const { min, max } = bnd(), nx = { ArrowDown: cur() + 32, ArrowUp: cur() - 32, Home: min, End: max }[e.key];
        if (nx === undefined) return;
        e.preventDefault(); put(nx); inv();
      });
    },

    openVehicleModal(bus, ctx) {
      if (!bus || !this.mapController?.buildBusPopupHtml) return;
      const mid = 'vehicle-modal-backdrop', cid = 'vehicle-modal-close-btn';
      let m = $(mid);
      if (!m) {
        m = doc.createElement('div');
        m.id = mid; m.className = 'stop-modal-backdrop';
        sa(m, { role: 'dialog' }); sa(m, { modal: true, label: 'Bus' }, 'aria-');
        m.innerHTML = `<div class="stop-modal vehicle-modal"><button type="button" class="modal-close-btn vehicle-modal-close" id="${cid}">&times;</button><div class="vehicle-modal-body" id="vehicle-modal-body"></div></div>`;
        doc.body.appendChild(m);
        const cb = $(cid);
        cb?.setAttribute('aria-label', ga($('modal-close-btn'), 'aria-label') || 'Tancar finestra');
        on(m, 'click', (e) => { if (e.target === m) this.closeVehicleModal(); });
        on(cb, 'click', () => this.closeVehicleModal());
      }
      const body = $('vehicle-modal-body');
      body.innerHTML = this.mapController.buildBusPopupHtml(bus, ctx);
      window.TransitUtils?.bindMapPopupHandlers?.(body);
      this._openModalBackdrop?.(m, $(cid), { onClose: () => this.closeVehicleModal() });
    },

    closeVehicleModal() { const m = $('vehicle-modal-backdrop'); if (m) this._closeModalBackdrop?.(m); }
  });
})();
