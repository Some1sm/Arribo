/* global TransitApp */
(() => {
  'use strict';

  const MQ = '(max-width: 1080px)', MW = '--mobile-map-window', EX = 'is-line-map-explore', VM = 'vehicle-modal-';
  const D = document, W = window, M = Math, N = Number;
  const $ = (id) => D.getElementById(id), qs = (s) => D.querySelector?.(s), qv = (s) => qs(`#view-active-line ${s}`);
  const gr = (el) => el?.getBoundingClientRect?.(), cl = () => D.body?.classList, bs = () => D.body?.style;
  const sa = (el, o) => { for (const [k, v] of Object.entries(o)) el?.setAttribute?.(k, v); };
  const on = (el, ev, fn) => el?.addEventListener?.(ev, fn);
  const clp = (v, lo, hi) => M.max(lo, M.min(hi, M.round(v)));

  Object.assign(TransitApp.prototype, {
    isMobileLineView() {
      return Boolean(W?.matchMedia?.(MQ)?.matches && cl()?.contains?.('is-active-line-view'));
    },

    syncMobileLineMetrics() {
      const s = bs();
      if (!s?.setProperty) return;
      const m = this.isMobileLineView();
      cl()?.toggle?.('is-mobile-line-view', m);
      if (!m) { ['--mobile-header-h', '--mobile-map-ctrl-top', MW].forEach((k) => s.removeProperty(k)); return; }
      const hb = M.max(0, M.round(gr(qs('.app-header'))?.bottom || 56));
      s.setProperty('--mobile-header-h', `${hb}px`);
      const dr = cl()?.contains?.(EX) ? null : gr(qv('.direction-bar'));
      s.setProperty('--mobile-map-ctrl-top', `${dr && dr.height > 0 ? M.max(8, M.round(dr.bottom - hb + 8)) : 8}px`);
      this._sb?.();
    },

    setMobileSheetTab(tab) {
      const next = ['departures', 'schedule', 'stops'].includes(tab) ? tab : 'departures';
      if (D.body?.dataset) D.body.dataset.mobileSheetTab = next;
      for (const el of D.querySelectorAll?.('#mobile-sheet-tabs .mobile-sheet-tab') || []) {
        const a = el.dataset?.sheetTab === next;
        el.classList?.toggle?.('active', a);
        sa(el, { 'aria-selected': `${a}`, tabindex: a ? '0' : '-1' });
      }
    },

    setupMobileSheetTabs() {
      const wrap = $('mobile-sheet-tabs');
      if (!wrap || wrap.dataset?.bound === '1') return;
      if (wrap.dataset) wrap.dataset.bound = '1';
      if (!D.body?.dataset?.mobileSheetTab) this.setMobileSheetTab('departures');
      on(wrap, 'click', (e) => { const btn = e.target?.closest?.('[data-sheet-tab]'); if (btn) this.setMobileSheetTab(btn.dataset.sheetTab); });
      on(wrap, 'keydown', (e) => {
        const list = [...wrap.querySelectorAll('[data-sheet-tab]')], i = list.indexOf(e.target), n = list.length;
        const j = { ArrowRight: (i + 1) % n, ArrowLeft: (i - 1 + n) % n, Home: 0, End: n - 1 }[e.key];
        if (i < 0 || !n || j === undefined) return;
        e.preventDefault(); this.setMobileSheetTab(list[j].dataset.sheetTab); list[j].focus?.();
      });
      const src = $('stops-total-count'), dst = $('mobile-sheet-stops-count');
      const sync = () => { const v = (src?.textContent || '').trim(); if (dst) dst.textContent = v && v !== '--' ? ` (${v})` : ''; };
      sync();
      if (src && typeof MutationObserver === 'function') {
        this._so?.disconnect?.();
        (this._so = new MutationObserver(sync)).observe(src, { childList: true, characterData: true, subtree: true });
      }
      const onR = () => { if (this.isMobileLineView()) this.syncMobileLineMetrics(); };
      if (typeof W?.addEventListener === 'function' && !this._rb) {
        this._rb = true;
        on(W, 'resize', onR); on(W, 'orientationchange', onR);
      }
      this.setupMobileSheetDrag();
      if (typeof ResizeObserver === 'function' && !this._bo) {
        const els = [qs('.app-header'), qv('.direction-bar'), qv('.map-header'), $('map-direction-legend'), $('route-disruption-banner'), $('upstream-outage-banner')].filter(Boolean);
        if (els.length) { this._bo = new ResizeObserver(onR); els.forEach((e) => this._bo.observe(e)); }
      }
    },

    setupMobileSheetDrag() {
      const card = qv('.target-card');
      if (!card || card.dataset?.dragBound === '1') return;
      if (card.dataset) card.dataset.dragBound = '1';
      let h = card.querySelector?.('.mobile-sheet-drag-handle');
      if (!h && D.createElement && card.appendChild) {
        h = D.createElement('div');
        h.className = 'mobile-sheet-drag-handle';
        sa(h, { role: 'separator', 'aria-orientation': 'horizontal', tabindex: '0', 'aria-label': $('map-resize-bar')?.getAttribute('aria-label') || 'Alçada del mapa' });
        card.appendChild(h);
      }
      if (!h?.addEventListener) return;
      const s = bs(), inv = () => this.mapController?.invalidateSize?.();
      const gp = () => s?.getPropertyValue?.(MW) || '', sp = (v) => s?.setProperty?.(MW, v), rp = () => s?.removeProperty?.(MW);
      const def = () => {
        const p = gp();
        if (p) rp();
        const mt = typeof getComputedStyle === 'function' ? parseFloat(getComputedStyle(card).marginTop) : NaN;
        if (p) sp(p);
        return N.isFinite(mt) ? mt : ((W?.innerHeight || 800) <= 500 ? 68 : 200);
      };
      const bnd = () => {
        const vh = W?.innerHeight || 800, sy = W?.scrollY || 0, sh = vh <= 500;
        let hb = 0;
        for (const el of [qv('.direction-bar'), qv('.map-header'), $('map-direction-legend')]) {
          const r = el && !el.hidden ? gr(el) : null;
          if (r && (r.height === undefined || r.height > 0) && N.isFinite(r.bottom)) hb = M.max(hb, r.bottom + sy);
        }
        const d0 = def(), min = M.min(sh ? 16 : 56, M.max(0, M.round(d0)));
        return { min, max: M.max(min, M.round(d0), M.round(vh - (hb || 220) - (sh ? 80 : 110))), d0 };
      };
      const cur = () => { const v = parseFloat(gp()); return N.isFinite(v) ? v : def(); };
      const aria = (min, max, v) => sa(h, { 'aria-valuemin': `${min}`, 'aria-valuemax': `${max}`, 'aria-valuenow': `${v}` });
      const put = (px) => { const { min, max } = bnd(), c = clp(px, min, max); sp(`${c}px`); aria(min, max, c); };
      this._sb = () => {
        if (!this.isMobileLineView() || cl()?.contains?.(EX)) return;
        const { min, max, d0 } = bnd(), v = parseFloat(gp());
        if (N.isFinite(v)) { const c = clp(v, min, max); sp(`${c}px`); aria(min, max, c); }
        else aria(min, max, clp(d0, min, max));
      };
      let d = false, y0 = 0, w0 = 0;
      const end = (e) => { if (!d) return; d = false; h.releasePointerCapture?.(e.pointerId); card.classList?.remove?.('is-sheet-dragging'); inv(); };
      on(h, 'pointerdown', (e) => { if (!this.isMobileLineView() || (e.pointerType === 'mouse' && e.button !== 0)) return; d = true; y0 = e.clientY; w0 = cur(); h.setPointerCapture?.(e.pointerId); card.classList?.add?.('is-sheet-dragging'); e.preventDefault(); });
      on(h, 'pointermove', (e) => { if (d) put(w0 + e.clientY - y0); });
      on(h, 'pointerup', end); on(h, 'pointercancel', end);
      on(h, 'dblclick', () => { rp(); this._sb?.(); inv(); });
      on(h, 'keydown', (e) => { if (!this.isMobileLineView()) return; const { min, max } = bnd(), nx = { ArrowDown: cur() + 32, ArrowUp: cur() - 32, Home: min, End: max }[e.key]; if (nx === undefined) return; e.preventDefault(); put(nx); inv(); });
      this._sb();
    },

    openVehicleModal(bus, ctx) {
      if (!bus || !this.mapController?.buildBusPopupHtml) return;
      let m = $(`${VM}backdrop`);
      if (!m) {
        m = D.createElement('div');
        m.id = `${VM}backdrop`; m.className = 'stop-modal-backdrop';
        sa(m, { role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Bus' });
        m.innerHTML = `<div class="stop-modal vehicle-modal"><button type="button" class="modal-close-btn vehicle-modal-close" id="${VM}close-btn">&times;</button><div class="vehicle-modal-body" id="${VM}body"></div></div>`;
        D.body.appendChild(m);
        const cb = $(`${VM}close-btn`);
        cb?.setAttribute('aria-label', $('modal-close-btn')?.getAttribute('aria-label') || 'Tancar finestra');
        on(m, 'click', (e) => { if (e.target === m) this.closeVehicleModal(); });
        on(cb, 'click', () => this.closeVehicleModal());
      }
      const body = $(`${VM}body`);
      body.innerHTML = this.mapController.buildBusPopupHtml(bus, ctx);
      W.TransitUtils?.bindMapPopupHandlers?.(body);
      this._openModalBackdrop?.(m, $(`${VM}close-btn`), { onClose: () => this.closeVehicleModal() });
    },

    closeVehicleModal() { const m = $(`${VM}backdrop`); if (m) this._closeModalBackdrop?.(m); }
  });
})();
