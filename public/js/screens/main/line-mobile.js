/* global TransitApp */
(() => {
  'use strict';

  const MOBILE_MQ = '(max-width: 1080px)';
  const SHEET_TABS = ['departures', 'schedule', 'stops'];

  Object.assign(TransitApp.prototype, {
    isMobileLineView() {
      const mq = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia(MOBILE_MQ)
        : null;
      return Boolean(mq?.matches && document.body?.classList?.contains?.('is-active-line-view'));
    },

    syncMobileLineMetrics() {
      const body = document.body;
      if (!body?.style?.setProperty) return;
      const mobile = this.isMobileLineView();
      body.classList?.toggle?.('is-mobile-line-view', mobile);
      if (!mobile) {
        body.style.removeProperty('--mobile-header-h');
        body.style.removeProperty('--mobile-map-ctrl-top');
        return;
      }
      const header = document.querySelector?.('.app-header');
      const hdrRect = header?.getBoundingClientRect?.();
      const hdrBottom = Math.max(0, Math.round(hdrRect?.bottom || 56));
      body.style.setProperty('--mobile-header-h', `${hdrBottom}px`);

      if (body.classList?.contains?.('is-line-map-explore')) {
        body.style.setProperty('--mobile-map-ctrl-top', '8px');
        return;
      }
      const dirBar = document.querySelector?.('#view-active-line .direction-bar');
      const dirRect = dirBar?.getBoundingClientRect?.();
      const topBelow = dirRect && dirRect.height > 0
        ? Math.max(8, Math.round(dirRect.bottom - hdrBottom + 8))
        : 8;
      body.style.setProperty('--mobile-map-ctrl-top', `${topBelow}px`);
    },

    setMobileSheetTab(tabId) {
      const next = SHEET_TABS.includes(tabId) ? tabId : 'departures';
      if (document.body?.dataset) document.body.dataset.mobileSheetTab = next;
      const tabBtns = document.querySelectorAll?.('#mobile-sheet-tabs .mobile-sheet-tab') || [];
      for (const btn of tabBtns) {
        const active = btn.dataset?.sheetTab === next;
        btn.classList?.toggle?.('active', active);
        btn.setAttribute?.('aria-selected', active ? 'true' : 'false');
        btn.setAttribute?.('tabindex', active ? '0' : '-1');
      }
    },

    setupMobileSheetTabs() {
      const wrap = document.getElementById('mobile-sheet-tabs');
      if (!wrap || wrap.dataset?.bound === '1') return;
      if (wrap.dataset) wrap.dataset.bound = '1';
      if (!document.body?.dataset?.mobileSheetTab) this.setMobileSheetTab('departures');

      wrap.addEventListener?.('click', (e) => {
        const btn = e.target?.closest?.('[data-sheet-tab]');
        if (!btn) return;
        this.setMobileSheetTab(btn.dataset.sheetTab);
      });

      wrap.addEventListener?.('keydown', (e) => {
        const key = e.key;
        if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(key)) return;
        const buttons = [...wrap.querySelectorAll('[data-sheet-tab]')];
        const idx = buttons.indexOf(e.target);
        if (idx < 0 || !buttons.length) return;
        e.preventDefault();
        let nextIdx = idx;
        if (key === 'ArrowRight') nextIdx = (idx + 1) % buttons.length;
        else if (key === 'ArrowLeft') nextIdx = (idx - 1 + buttons.length) % buttons.length;
        else if (key === 'Home') nextIdx = 0;
        else if (key === 'End') nextIdx = buttons.length - 1;
        const target = buttons[nextIdx];
        this.setMobileSheetTab(target.dataset.sheetTab);
        target.focus?.();
      });

      const countSrc = document.getElementById('stops-total-count');
      const countDst = document.getElementById('mobile-sheet-stops-count');
      const syncCount = () => {
        if (!countDst) return;
        const txt = (countSrc?.textContent || '').trim();
        countDst.textContent = txt && txt !== '--' ? ` (${txt})` : '';
      };
      syncCount();
      if (countSrc && typeof MutationObserver === 'function') {
        this._mobileStopsCountObserver?.disconnect?.();
        this._mobileStopsCountObserver = new MutationObserver(syncCount);
        this._mobileStopsCountObserver.observe(countSrc, { childList: true, characterData: true, subtree: true });
      }

      if (typeof window !== 'undefined' && typeof window.addEventListener === 'function' && !this._mobileResizeBound) {
        this._mobileResizeBound = true;
        window.addEventListener('resize', () => {
          if (this.isMobileLineView()) this.syncMobileLineMetrics();
        });
      }

      if (typeof ResizeObserver === 'function' && !this._mobileBannerObserver) {
        const observed = [
          document.querySelector?.('.app-header'),
          document.querySelector?.('#view-active-line .direction-bar'),
          document.getElementById('route-disruption-banner'),
          document.getElementById('upstream-outage-banner')
        ].filter(Boolean);
        if (observed.length) {
          this._mobileBannerObserver = new ResizeObserver(() => {
            if (this.isMobileLineView()) this.syncMobileLineMetrics();
          });
          for (const el of observed) this._mobileBannerObserver.observe(el);
        }
      }
    }
  });
})();
