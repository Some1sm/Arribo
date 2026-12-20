/* global TransitApp */
(() => {
  'use strict';

  const MOBILE_MQ = '(max-width: 1080px)';
  const SHEET_TABS = ['departures', 'schedule', 'stops'];
  const $ = (id) => document.getElementById(id);
  const qs = (s) => document.querySelector?.(s);

  Object.assign(TransitApp.prototype, {
    isMobileLineView() {
      return Boolean(window?.matchMedia?.(MOBILE_MQ)?.matches && document.body?.classList?.contains?.('is-active-line-view'));
    },

    syncMobileLineMetrics() {
      const b = document.body;
      if (!b?.style?.setProperty) return;
      const mobile = this.isMobileLineView();
      b.classList?.toggle?.('is-mobile-line-view', mobile);
      if (!mobile) {
        for (const k of ['--mobile-header-h', '--mobile-map-ctrl-top', '--mobile-map-window']) b.style.removeProperty(k);
        return;
      }
      const hdrBot = Math.max(0, Math.round(qs('.app-header')?.getBoundingClientRect?.().bottom || 56));
      b.style.setProperty('--mobile-header-h', `${hdrBot}px`);
      if (b.classList?.contains?.('is-line-map-explore')) {
        b.style.setProperty('--mobile-map-ctrl-top', '8px');
        return;
      }
      const dr = qs('#view-active-line .direction-bar')?.getBoundingClientRect?.();
      b.style.setProperty('--mobile-map-ctrl-top', `${dr && dr.height > 0 ? Math.max(8, Math.round(dr.bottom - hdrBot + 8)) : 8}px`);
    },

    setMobileSheetTab(tabId) {
      const next = SHEET_TABS.includes(tabId) ? tabId : 'departures';
      if (document.body?.dataset) document.body.dataset.mobileSheetTab = next;
      for (const btn of document.querySelectorAll?.('#mobile-sheet-tabs .mobile-sheet-tab') || []) {
        const on = btn.dataset?.sheetTab === next;
        btn.classList?.toggle?.('active', on);
        btn.setAttribute?.('aria-selected', String(on));
        btn.setAttribute?.('tabindex', on ? '0' : '-1');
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
        const btns = [...wrap.querySelectorAll('[data-sheet-tab]')];
        const i = btns.indexOf(e.target);
        if (i < 0 || !btns.length) return;
        const n = btns.length;
        const map = { ArrowRight: (i + 1) % n, ArrowLeft: (i - 1 + n) % n, Home: 0, End: n - 1 };
        if (!(e.key in map)) return;
        e.preventDefault();
        this.setMobileSheetTab(btns[map[e.key]].dataset.sheetTab);
        btns[map[e.key]].focus?.();
      });

      const src = $('stops-total-count');
      const dst = $('mobile-sheet-stops-count');
      const syncCount = () => {
        if (!dst) return;
        const t = (src?.textContent || '').trim();
        dst.textContent = t && t !== '--' ? ` (${t})` : '';
      };
      syncCount();
      if (src && typeof MutationObserver === 'function') {
        this._mobileStopsCountObserver?.disconnect?.();
        this._mobileStopsCountObserver = new MutationObserver(syncCount);
        this._mobileStopsCountObserver.observe(src, { childList: true, characterData: true, subtree: true });
      }
      if (typeof window?.addEventListener === 'function' && !this._mobileResizeBound) {
        this._mobileResizeBound = true;
        window.addEventListener('resize', () => { if (this.isMobileLineView()) this.syncMobileLineMetrics(); });
      }
      this.setupMobileSheetDrag();
      if (typeof ResizeObserver === 'function' && !this._mobileBannerObserver) {
        const els = [qs('.app-header'), qs('#view-active-line .direction-bar'), $('route-disruption-banner'), $('upstream-outage-banner')].filter(Boolean);
        if (els.length) {
          this._mobileBannerObserver = new ResizeObserver(() => { if (this.isMobileLineView()) this.syncMobileLineMetrics(); });
          for (const el of els) this._mobileBannerObserver.observe(el);
        }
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
        h.setAttribute('role', 'separator');
        h.setAttribute('aria-orientation', 'horizontal');
        h.setAttribute('tabindex', '0');
        h.setAttribute('aria-label', window.TransitUtils?.t?.('line.resizeAria') || 'Alçada del mapa');
        card.appendChild(h);
      }
      if (!h?.addEventListener) return;

      const bs = document.body?.style;
      const bounds = () => {
        const vh = window?.innerHeight || 800;
        const db = qs('#view-active-line .direction-bar')?.getBoundingClientRect?.().bottom || 220;
        return { min: 56, max: Math.max(136, Math.round(vh - Math.min(db, vh * 0.55) - 110)) };
      };
      const cur = () => {
        const v = parseFloat(bs?.getPropertyValue?.('--mobile-map-window') || '');
        if (Number.isFinite(v)) return v;
        const mt = typeof getComputedStyle === 'function' ? parseFloat(getComputedStyle(card).marginTop) : NaN;
        return Number.isFinite(mt) ? mt : 200;
      };
      const apply = (px) => {
        const { min, max } = bounds();
        const c = Math.max(min, Math.min(max, Math.round(px)));
        bs?.setProperty?.('--mobile-map-window', `${c}px`);
        h.setAttribute?.('aria-valuemin', String(min));
        h.setAttribute?.('aria-valuemax', String(max));
        h.setAttribute?.('aria-valuenow', String(c));
      };
      let drag = false, y0 = 0, w0 = 0;
      const end = (e) => {
        if (!drag) return;
        drag = false;
        h.releasePointerCapture?.(e.pointerId);
        card.classList?.remove?.('is-sheet-dragging');
        this.mapController?.invalidateSize?.();
      };
      h.addEventListener('pointerdown', (e) => {
        if (!this.isMobileLineView() || (e.pointerType === 'mouse' && e.button !== 0)) return;
        drag = true; y0 = e.clientY; w0 = cur();
        h.setPointerCapture?.(e.pointerId);
        card.classList?.add?.('is-sheet-dragging');
        e.preventDefault();
      });
      h.addEventListener('pointermove', (e) => { if (drag) apply(w0 + e.clientY - y0); });
      h.addEventListener('pointerup', end);
      h.addEventListener('pointercancel', end);
      h.addEventListener('dblclick', () => { bs?.removeProperty?.('--mobile-map-window'); this.mapController?.invalidateSize?.(); });
      h.addEventListener('keydown', (e) => {
        if (!this.isMobileLineView()) return;
        const { min, max } = bounds();
        const next = { ArrowDown: cur() + 32, ArrowUp: cur() - 32, Home: min, End: max }[e.key];
        if (next === undefined) return;
        e.preventDefault();
        apply(next);
        this.mapController?.invalidateSize?.();
      });
    }
  });
})();
