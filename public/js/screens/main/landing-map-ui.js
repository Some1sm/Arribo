/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  setLandingForegroundInert(isInert, focusTarget = null) {
    const inert = Boolean(isInert);
    const containers = [
      document.querySelector('#view-landing .landing-hero-card') || document.querySelector('.landing-hero-card'),
      document.getElementById('landing-discovery-sheet') || document.querySelector('.landing-discovery-sheet'),
      document.querySelector('.app-footer'),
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

  setupNetworkMapFullscreen() {
    const btn = document.getElementById('network-map-fullscreen');
    const frame = btn?.closest('.network-map-frame');
    if (!btn || !frame || btn.dataset.ready) return;
    btn.dataset.ready = '1';
    const native = typeof frame.requestFullscreen === 'function' && document.fullscreenEnabled !== false;
    const isLandingBg = () => Boolean(document.body?.classList?.contains('is-landing-view'));
    const isOn = () => (
      document.fullscreenElement === frame
      || frame.classList.contains('is-pseudo-fullscreen')
      || Boolean(document.body?.classList?.contains('is-map-explore'))
    );
    const syncWheelZoom = () => {
      const wheel = this.networkMap?.map?.scrollWheelZoom;
      if (!wheel) return;
      if (isLandingBg() && !document.body?.classList?.contains('is-map-explore')) {
        if (typeof wheel.disable === 'function') wheel.disable();
      } else if (typeof wheel.enable === 'function') {
        wheel.enable();
      }
    };
    const syncExploreOverlays = () => {
      const landingBg = isLandingBg();
      if (!landingBg && document.body?.classList?.contains('is-map-explore')) {
        document.body.classList.remove('is-map-explore');
      }
      const exploreActive = landingBg && Boolean(document.body?.classList?.contains('is-map-explore'));
      const overlays = [
        document.querySelector?.('.landing-hero-card'),
        document.querySelector?.('.landing-discovery-sheet'),
        document.querySelector?.('.app-footer')
      ];
      const activeEl = document.activeElement;
      const focusWasInOverlay = exploreActive && Boolean(
        activeEl && overlays.some((el) => el && typeof el.contains === 'function' && el.contains(activeEl))
      );
      for (const el of overlays) {
        if (!el) continue;
        try { el.inert = exploreActive; } catch { /* ignore unsupported inert */ }
      }
      if (focusWasInOverlay && typeof btn.focus === 'function') {
        try { btn.focus(); } catch { /* ignore focus errors */ }
      }
      const legend = document.getElementById('network-map-legend');
      if (legend) {
        const legendHidden = landingBg && !exploreActive;
        try { legend.inert = legendHidden; } catch { /* ignore unsupported inert */ }
        if (typeof legend.setAttribute === 'function') {
          legend.setAttribute('aria-hidden', String(legendHidden));
        }
      }
    };
    const sync = () => {
      syncExploreOverlays();
      const on = isOn();
      const key = on ? 'netMap.exitFullscreen' : 'netMap.fullscreen';
      btn.setAttribute('aria-pressed', String(on));
      // The i18n pass re-reads these keys when the language changes.
      btn.dataset.i18nTitle = key;
      btn.dataset.i18nAriaLabel = key;
      const label = window.TransitUtils?.t ? window.TransitUtils.t(key) : key;
      btn.title = label;
      btn.setAttribute('aria-label', label);
      document.body?.classList?.toggle('network-map-fullscreen-open', frame.classList.contains('is-pseudo-fullscreen'));
      this.setLandingForegroundInert(isLandingBg() && Boolean(document.body?.classList?.contains('is-map-explore')), btn);
      syncWheelZoom();
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => this.networkMap?.map?.invalidateSize?.());
      }
    };
    this._syncNetworkMapFullscreen = sync;
    const leavePseudo = () => frame.classList.remove('is-pseudo-fullscreen');
    btn.addEventListener('click', async () => {
      if (isLandingBg()) {
        document.body?.classList?.toggle('is-map-explore');
        if (document.body?.classList?.contains('is-map-explore')) {
          document.body.classList.remove('is-map-collapsed');
        }
        sync();
        return;
      }
      if (isOn()) {
        if (document.fullscreenElement === frame) {
          try { await document.exitFullscreen(); } catch { /* already left */ }
        }
        leavePseudo();
        document.body?.classList?.remove('is-map-explore');
      } else if (native) {
        // Some browsers refuse, or never settle the request (embedded views
        // without fullscreen permission): if the frame is not full screen
        // shortly after asking, the overlay takes over.
        try {
          await Promise.race([
            frame.requestFullscreen({ navigationUI: 'hide' }),
            new Promise((resolve) => setTimeout(resolve, 700)),
          ]);
        } catch { /* refused: overlay below */ }
        if (document.fullscreenElement !== frame) frame.classList.add('is-pseudo-fullscreen');
      } else {
        frame.classList.add('is-pseudo-fullscreen');
      }
      sync();
    });
    document.addEventListener('fullscreenchange', sync);
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        if (e.defaultPrevented
            || window.TransitUtils?.ModalFocusManager?.isOpen?.()
            || window.TransitUtils?.OverlayCoordinator?.hasOpen?.()) return;
        if (document.body?.classList?.contains('is-map-explore')) {
          document.body.classList.remove('is-map-explore');
          sync();
          if (typeof btn.focus === 'function') {
            try { btn.focus(); } catch { /* ignore focus errors */ }
          }
        } else if (frame.classList.contains('is-pseudo-fullscreen')) {
          leavePseudo();
          sync();
          if (typeof btn.focus === 'function') {
            try { btn.focus(); } catch { /* ignore focus errors */ }
          }
        }
      }
    });
    if (typeof window.matchMedia === 'function') {
      const mq = window.matchMedia('(min-width: 960px)');
      if (typeof mq?.addEventListener === 'function') {
        mq.addEventListener('change', () => {
          if (isLandingBg()) {
            if (document.fullscreenElement === frame && typeof document.exitFullscreen === 'function') {
              document.exitFullscreen().catch(() => {});
            }
            leavePseudo();
          }
          sync();
        });
      }
    }
    this.setupLandingMapCollapse?.();
    sync();
  },

  setupLandingMapCollapse() {
    if (this._landingMapCollapseBound) return;
    this._landingMapCollapseBound = true;
    this._scrollingToLandingTop = false;
    this._lastLandingScrollY = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);

    const onScroll = () => {
      const y = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
      const prevY = typeof this._lastLandingScrollY === 'number' ? this._lastLandingScrollY : y;
      this._lastLandingScrollY = y;

      const body = document.body;
      if (!body || !body.classList?.contains('is-landing-view')) {
        this._scrollingToLandingTop = false;
        return;
      }

      if (y <= 0) {
        this._scrollingToLandingTop = false;
      }

      const scrollingDown = y > prevY;
      if (this._scrollingToLandingTop) {
        if (!scrollingDown) return;
        this._scrollingToLandingTop = false;
      }

      if (body.classList.contains('is-map-explore') || body.classList.contains('is-map-collapsed')) return;
      if (scrollingDown && y > 40) {
        body.classList.add('is-map-collapsed');
      }
    };
    const onScrollEnd = () => {
      this._scrollingToLandingTop = false;
      this._lastLandingScrollY = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
    };
    if (typeof window.addEventListener === 'function') {
      window.addEventListener('scroll', onScroll, { passive: true });
      window.addEventListener('scrollend', onScrollEnd, { passive: true });
    }

    const expandBtn = document.getElementById('btn-landing-expand-map');
    if (expandBtn) {
      const isFocusableTarget = (el) => {
        if (!el || typeof el.focus !== 'function') return false;
        if (el.disabled || el.hidden || el.inert) return false;
        if (el.getAttribute?.('aria-hidden') === 'true') return false;
        if (typeof window.getComputedStyle === 'function' && typeof Element === 'function' && el instanceof Element) {
          const style = window.getComputedStyle(el);
          if (style.display === 'none' || style.visibility === 'hidden') return false;
        }
        return true;
      };
      const focusNoScroll = (el) => {
        if (!isFocusableTarget(el)) return false;
        try {
          el.focus({ preventScroll: true });
        } catch {
          try {
            el.focus();
          } catch {
            return false;
          }
        }
        return document.activeElement === el;
      };
      expandBtn.addEventListener('click', () => {
        const activeEl = document.activeElement;
        const hadFocus = Boolean(
          activeEl && (
            activeEl === expandBtn
            || (typeof expandBtn.contains === 'function' && expandBtn.contains(activeEl))
          )
        );
        this.scrollToLandingTop();
        if (hadFocus) {
          const fsBtn = document.getElementById('network-map-fullscreen');
          if (!focusNoScroll(fsBtn)) {
            const heroInput = document.getElementById('landing-hero-search-input');
            focusNoScroll(heroInput);
          }
        }
      });
    }

    const fleetPill = document.getElementById('network-map-fleet-pill');
    if (fleetPill && !fleetPill.dataset.ready) {
      fleetPill.dataset.ready = '1';
      const isDesktopViewport = () => (
        typeof window.matchMedia === 'function'
          ? Boolean(window.matchMedia('(min-width: 960px)')?.matches)
          : false
      );
      fleetPill.addEventListener('click', () => {
        if (isDesktopViewport()) return;
        const expanded = fleetPill.classList.toggle('is-expanded');
        fleetPill.setAttribute('aria-expanded', String(expanded));
      });
      if (typeof window.matchMedia === 'function') {
        const desktopMq = window.matchMedia('(min-width: 960px)');
        if (typeof desktopMq?.addEventListener === 'function') {
          desktopMq.addEventListener('change', (e) => {
            const isDesktop = e && typeof e.matches === 'boolean' ? e.matches : Boolean(desktopMq.matches);
            if (isDesktop) {
              fleetPill.classList.remove('is-expanded');
              fleetPill.setAttribute('aria-expanded', 'false');
            }
          });
        }
      }
    }
  }
  });
})();
