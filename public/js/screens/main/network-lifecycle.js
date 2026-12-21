/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  setupMapResizeControls() {
    const expandWidthBtn = document.getElementById('btn-map-expand-width');
    const expandLabel = document.getElementById('map-expand-label') || expandWidthBtn?.querySelector('span');
    const mapContainer = document.getElementById('map-container');
    const explorerGrid = document.querySelector('.explorer-grid');
    const resizeBar = document.getElementById('map-resize-bar');
    const decreaseHeightBtn = document.getElementById('btn-map-height-decrease');
    const increaseHeightBtn = document.getElementById('btn-map-height-increase');

    const MIN_HEIGHT = 260;
    const MAX_HEIGHT = 900;
    const DEFAULT_HEIGHT = 480;
    const EXPANDED_HEIGHT = 560;
    const KEY_STEP = 40;
    const PAGE_STEP = 120;
    const BUTTON_STEP = 80;
    const DRAG_THRESHOLD_PX = 4;
    const HEIGHT_PRESETS = [260, 480, 700, 900];

    const clampHeight = (heightPx) => Math.max(MIN_HEIGHT, Math.min(MAX_HEIGHT, Math.round(heightPx)));

    const getCurrentHeight = () => {
      const inline = parseInt(mapContainer?.style?.height, 10);
      if (Number.isFinite(inline) && inline > 0) return clampHeight(inline);
      const measured = Math.round(mapContainer?.getBoundingClientRect?.().height || mapContainer?.offsetHeight || 0);
      if (measured > 0) return clampHeight(measured);
      const ariaNow = parseInt(resizeBar?.getAttribute?.('aria-valuenow'), 10);
      if (Number.isFinite(ariaNow) && ariaNow > 0) return clampHeight(ariaNow);
      return DEFAULT_HEIGHT;
    };

    const syncResizeState = (heightPx) => {
      const clamped = clampHeight(heightPx);
      if (resizeBar) {
        resizeBar.setAttribute('aria-valuenow', String(clamped));
        resizeBar.setAttribute('aria-valuetext', `${clamped} px`);
      }
      if (decreaseHeightBtn) {
        decreaseHeightBtn.disabled = clamped <= MIN_HEIGHT;
      }
      if (increaseHeightBtn) {
        increaseHeightBtn.disabled = clamped >= MAX_HEIGHT;
      }
      return clamped;
    };

    const applyMapHeight = (heightPx) => {
      const clamped = clampHeight(heightPx);
      if (mapContainer) {
        mapContainer.style.height = `${clamped}px`;
        mapContainer.style.minHeight = `${Math.min(MIN_HEIGHT, clamped)}px`;
        mapContainer.style.maxHeight = 'none';
      }
      syncResizeState(clamped);
      this.mapController?.invalidateSize();
      return clamped;
    };

    const animateResize = (durationMs = 400) => {
      const startTime = performance.now();
      const tick = (now) => {
        this.mapController?.invalidateSize();
        if (now - startTime < durationMs) {
          requestAnimationFrame(tick);
        } else {
          this.mapController?.invalidateSize();
        }
      };
      requestAnimationFrame(tick);
    };

    let isExpanded = false;
    const desktopExplore = this.setupLineDesktopExplore?.(expandWidthBtn, expandLabel, mapContainer);
    const applyExpandLabels = () => {
      if (desktopExplore?.syncLabels?.()) return;
      const expanded = explorerGrid ? explorerGrid.classList.contains('expanded-width') : isExpanded;
      expandWidthBtn?.setAttribute?.('aria-pressed', expanded ? 'true' : 'false');
      if (expandLabel) expandLabel.textContent = expanded ? window.TransitUtils.t('map.normal') : window.TransitUtils.t('map.wide');
      if (expandWidthBtn) expandWidthBtn.title = expanded ? window.TransitUtils.t('map.shrinkTitle') : window.TransitUtils.t('map.expandTitle');
    };
    this._applyMapExpandLabels = applyExpandLabels;
    applyExpandLabels();
    expandWidthBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      if (desktopExplore?.toggleExplore?.()) return;
      isExpanded = !isExpanded;

      const performToggle = () => {
        explorerGrid?.classList.toggle('expanded-width', isExpanded);
        expandWidthBtn.classList.toggle('active', isExpanded);
        this.syncSchedulePlacement();
        applyExpandLabels();
        if (mapContainer) {
          mapContainer.style.height = isExpanded ? `${EXPANDED_HEIGHT}px` : '';
          if (!isExpanded) {
            mapContainer.style.minHeight = '';
            mapContainer.style.maxHeight = '';
          }
        }
        syncResizeState(isExpanded ? EXPANDED_HEIGHT : DEFAULT_HEIGHT);
      };

      if (typeof document.startViewTransition === 'function' && !window.TransitUtils?.prefersReducedMotion?.()) {
        const transition = document.startViewTransition(() => {
          performToggle();
        });
        animateResize(480);
        transition.finished.finally(() => {
          this.mapController?.invalidateSize();
        });
      } else {
        performToggle();
        animateResize(480);
      }
    });

    mapContainer?.addEventListener('transitionend', () => {
      this.mapController?.invalidateSize();
    });

    explorerGrid?.addEventListener('transitionend', () => {
      this.mapController?.invalidateSize();
    });

    if (resizeBar && mapContainer) {
      let isDragging = false;
      let didDrag = false;
      let suppressClick = false;
      let suppressClickTimer = null;
      let startY = 0;
      let startHeight = 0;

      syncResizeState(getCurrentHeight());

      const onStart = (e) => {
        if (e.type === 'mousedown') e.preventDefault();
        isDragging = true;
        didDrag = false;
        startY = (e.touches && e.touches.length > 0) ? e.touches[0].clientY : e.clientY;
        startHeight = getCurrentHeight();
        resizeBar.classList.add('dragging');
        mapContainer.classList.add('is-resizing');
        document.body.style.cursor = 'ns-resize';
        document.body.style.userSelect = 'none';
        window.addEventListener('mousemove', onMove);
        window.addEventListener('touchmove', onMove, { passive: false });
        window.addEventListener('mouseup', onEnd);
        window.addEventListener('touchend', onEnd);
        window.addEventListener('touchcancel', onEnd);
      };

      const onMove = (e) => {
        if (!isDragging) return;
        if (e.cancelable) e.preventDefault();
        const clientY = (e.touches && e.touches.length > 0) ? e.touches[0].clientY : e.clientY;
        if (typeof clientY !== 'number') return;

        const delta = clientY - startY;
        if (Math.abs(delta) >= DRAG_THRESHOLD_PX) {
          didDrag = true;
        }
        if (didDrag) {
          applyMapHeight(startHeight + delta);
        }
      };

      const onEnd = () => {
        if (isDragging) {
          isDragging = false;
          if (didDrag) {
            suppressClick = true;
            if (suppressClickTimer) clearTimeout(suppressClickTimer);
            suppressClickTimer = setTimeout(() => {
              suppressClick = false;
              suppressClickTimer = null;
            }, 0);
          }
          didDrag = false;
          resizeBar.classList.remove('dragging');
          mapContainer.classList.remove('is-resizing');
          document.body.style.cursor = '';
          document.body.style.userSelect = '';
          this.mapController?.invalidateSize();
          window.removeEventListener('mousemove', onMove);
          window.removeEventListener('touchmove', onMove);
          window.removeEventListener('mouseup', onEnd);
          window.removeEventListener('touchend', onEnd);
          window.removeEventListener('touchcancel', onEnd);
        }
      };

      resizeBar.addEventListener('mousedown', onStart);
      resizeBar.addEventListener('touchstart', onStart, { passive: true });

      resizeBar.addEventListener('click', () => {
        if (suppressClick) {
          suppressClick = false;
          if (suppressClickTimer) {
            clearTimeout(suppressClickTimer);
            suppressClickTimer = null;
          }
          return;
        }
        const current = getCurrentHeight();
        const nextPreset = HEIGHT_PRESETS.find((preset) => preset > current) ?? HEIGHT_PRESETS[0];
        applyMapHeight(nextPreset);
      });

      resizeBar.addEventListener('keydown', (e) => {
        const current = getCurrentHeight();
        if (e.key === 'ArrowDown') {
          e.preventDefault();
          applyMapHeight(current + KEY_STEP);
        } else if (e.key === 'ArrowUp') {
          e.preventDefault();
          applyMapHeight(current - KEY_STEP);
        } else if (e.key === 'PageDown') {
          e.preventDefault();
          applyMapHeight(current + PAGE_STEP);
        } else if (e.key === 'PageUp') {
          e.preventDefault();
          applyMapHeight(current - PAGE_STEP);
        } else if (e.key === 'Home') {
          e.preventDefault();
          applyMapHeight(MIN_HEIGHT);
        } else if (e.key === 'End') {
          e.preventDefault();
          applyMapHeight(MAX_HEIGHT);
        }
      });

      decreaseHeightBtn?.addEventListener('click', () => {
        applyMapHeight(getCurrentHeight() - BUTTON_STEP);
      });

      increaseHeightBtn?.addEventListener('click', () => {
        applyMapHeight(getCurrentHeight() + BUTTON_STEP);
      });
    }
  },

  setupPageVisibility() {
    this.isTabVisible = typeof document !== 'undefined' ? !document.hidden : true;
    document.addEventListener('visibilitychange', () => {
      const wasVisible = this.isTabVisible;
      this.isTabVisible = !document.hidden;

      if (this.isTabVisible && !wasVisible) {
        // User returned to tab: resume animation loop and perform fresh fetch immediately
        this.startAnimationLoop();
        this.setupFleetStream();
        if (this.activeLineId) {
          this.refreshAllData(false);
        } else if (this.networkMap && this.networkMapInView) {
          this.refreshNetworkMap(false);
          this.startNetworkMapTimer();
        }
      } else if (!this.isTabVisible) {
        // User switched to another of their 15 tabs: cancel RAF loop immediately to free up GPU & CPU RAM
        if (this.animFrameId) {
          cancelAnimationFrame(this.animFrameId);
          this.animFrameId = null;
        }
        // Suspend the SSE stream while hidden: the browser reopens it on
        // return with a full fresh snapshot.
        this.closeFleetStream();
        this.stopNetworkMapTimer();
      }
    });
  },

  wakeAnimationLoop() {
    if (this.animFrameId) return;
    this.startAnimationLoop();
  },

  startAnimationLoop() {
    if (this.animFrameId) {
      cancelAnimationFrame(this.animFrameId);
      this.animFrameId = null;
    }

    // The network map animates on the landing page, where activeLineId is null,
    // so it counts as live work for the deep-sleep guard.
    const networkLive = () => Boolean(!this.activeLineId && this.networkMap && this.networkMapInView);

    const step = () => {
      // Deep Sleep: Stop 60fps loop if tab is hidden and neither map has buses
      // to animate (landing page with the network map out of view, or no map).
      if (!this.isTabVisible || (!this.activeLineId && !networkLive())) {
        this.animFrameId = null;
        return;
      }
      const nowSec = Date.now() / 1000;
      let keepAnimating = false;
      if (this.activeLineId && this.mapController) {
        if (this.mapController.stepBusAnimation(nowSec)) {
          keepAnimating = true;
        }
      }
      if (networkLive()) {
        // Same inherited glider maths the single-line map uses; it walks this
        // map's own busMarkersMap, where each entry carries its own line's
        // polyline in `targetPolyline`.
        if (this.networkMap.stepBusAnimation(nowSec)) {
          keepAnimating = true;
        }
      }
      if (keepAnimating) {
        this.animFrameId = requestAnimationFrame(step);
      } else {
        this.animFrameId = null;
      }
    };

    if (this.isTabVisible && (this.activeLineId || networkLive())) {
      this.animFrameId = requestAnimationFrame(step);
    }
  },

  setupNetworkMapObserver() {
    const section = document.getElementById('landing-network-map-section');
    if (!section) return;

    if (typeof IntersectionObserver === 'undefined') {
      // No observer: build eagerly, but still only while the landing view is up.
      this.networkMapInView = true;
      this.ensureNetworkMap();
      return;
    }

    this.networkMapObserver = new IntersectionObserver((entries) => {
      const entry = entries[entries.length - 1];
      if (!entry) return;
      const inView = entry.isIntersecting;
      if (inView === this.networkMapInView) return;
      this.networkMapInView = inView;
      if (inView) {
        this.ensureNetworkMap();
      } else {
        // Off-screen: stop the poll, keep the built map so returning is instant.
        this.stopNetworkMapTimer();
        if (!this.activeLineId && this.animFrameId) {
          cancelAnimationFrame(this.animFrameId);
          this.animFrameId = null;
        }
      }
    }, { rootMargin: '200px 0px' });
    this.networkMapObserver.observe(section);
  },

  ensureNetworkMap() {
    if (this.networkMap) {
      this.startNetworkMapTimer();
      this.startAnimationLoop();
      return this.networkMap;
    }
    const container = document.getElementById('network-map-container');
    if (!container || typeof window.NetworkMap !== 'function') return null;

    const landingEl = document.getElementById('view-landing');
    if (landingEl?.classList?.contains('active')) {
      document.body?.classList?.add('is-landing-view');
    }

    this.networkMap = new window.NetworkMap('network-map-container');
    this.setupNetworkMapFullscreen();
    // Colours come from the same catalog the single-line map and the landing
    // line cards use, so a line can never be one colour here and another there.
    this.networkMap.setLineCatalog(this.availableLines || []);
    this.networkMap.setOperatorNames(this.catalogOperators());
    this.networkMap.setTrainCatalog(this.catalogAllLines || []);
    this.networkMapUserFilter = this.readNetworkMapFilter();
    this.networkMap.setUserFilter(this.networkMapUserFilter);
    this.loadNetworkRailRoutes();
    // Honour a filter the visitor picked before scrolling the map into view.
    this.networkMap.setLineFilter(this.landingFilter || 'all');
    if (this.currentTheme) this.networkMap.setTheme(this.currentTheme);
    this.renderNetworkTrainToggle();

    // Panning or zooming changes the area the trains are fetched for.
    this.networkTrainsSeq = this.networkTrainsSeq || 0;
    this._suppressNetworkMoveend = false;
    this.networkMap.map?.on('moveend', () => {
      if (this._suppressNetworkMoveend) return;
      clearTimeout(this._networkTrainsTimer);
      this._networkTrainsTimer = setTimeout(() => this.refreshNetworkTrains(), 400);
    });
    this.refreshNetworkMap(true);
    this.startNetworkMapTimer();
    this.startAnimationLoop();
    return this.networkMap;
  },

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

      const OVERSCROLL_BLOCK_SEL = '.modal-backdrop.active, .landing-search-results-dropdown, .landing-op-row.is-expanded, .network-map-filter-menu';
      const canExpandAtTop = (target) => {
        const body = document.body;
        if (!body || !body.classList?.contains('is-landing-view') || !body.classList?.contains('is-map-collapsed') || body.classList?.contains('is-map-explore')) return false;
        if (window.TransitUtils?.ModalFocusManager?.isOpen?.()) return false;
        if (target && typeof target.closest === 'function' && target.closest(OVERSCROLL_BLOCK_SEL)) return false;
        return (typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0)) <= 0;
      };
      const expandMapWindow = () => {
        const body = document.body;
        if (!body?.classList?.contains('is-map-collapsed')) return;
        body.classList.remove('is-map-collapsed');
        this._scrollingToLandingTop = false;
        this._lastLandingScrollY = 0;
        if (typeof requestAnimationFrame === 'function') requestAnimationFrame(() => this.networkMap?.map?.invalidateSize?.());
      };
      let touchStartY = null, wheelUpAcc = 0, wheelResetTimer = null;
      const clearTouch = () => { touchStartY = null; };
      const resetWheel = () => { wheelUpAcc = 0; clearTimeout(wheelResetTimer); wheelResetTimer = null; };
      window.addEventListener('touchstart', (e) => {
        touchStartY = (canExpandAtTop(e?.target) && e?.touches?.[0]) ? e.touches[0].clientY : null;
      }, { passive: true });
      window.addEventListener('touchmove', (e) => {
        const cy = e?.touches?.[0]?.clientY;
        if (typeof cy !== 'number' || !canExpandAtTop(e?.target)) return clearTouch();
        if (touchStartY === null) { touchStartY = cy; return; }
        if (cy - touchStartY >= 36) { clearTouch(); expandMapWindow(); }
      }, { passive: true });
      window.addEventListener('touchend', clearTouch, { passive: true });
      window.addEventListener('touchcancel', clearTouch, { passive: true });
      window.addEventListener('wheel', (e) => {
        const dy = Number(e?.deltaY);
        if (!Number.isFinite(dy) || dy >= 0 || !canExpandAtTop(e?.target)) return resetWheel();
        wheelUpAcc += -dy;
        clearTimeout(wheelResetTimer);
        wheelResetTimer = setTimeout(resetWheel, 300);
        if (wheelUpAcc >= 40) { resetWheel(); expandMapWindow(); }
      }, { passive: true });
      window.TransitMapHelpers?.bindLandingScrollUpZoom?.(this);
    }
    window.TransitMapHelpers?.bindLandingExpandMapButton?.(this);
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
  },

  startNetworkMapTimer() {
    if (this.networkMapTimer) return;
    this.networkMapTimer = setInterval(() => {
      if (!this.isTabVisible || !this.networkMapInView || this.activeLineId) return;
      this.refreshNetworkMap(false);
    }, this.networkRefreshSec * 1000);
  },

  stopNetworkMapTimer() {
    if (this.networkMapTimer) {
      clearInterval(this.networkMapTimer);
      this.networkMapTimer = null;
    }
  },

  pauseNetworkMap() {
    this.stopNetworkMapTimer();
    // Bump the sequence so an in-flight refresh cannot repaint behind the view.
    this.networkMapSeq++;
    this._isRefreshingNetwork = false;
  },

  resumeNetworkMap() {
    if (!this.networkMap || !this.networkMapInView) return;
    this.refreshNetworkMap(false);
    this.startNetworkMapTimer();
    this.startAnimationLoop();
  },

  openLineFromNetwork(code) {
    const cleanId = String(code || '').replace(/^L/i, '');
    if (!cleanId) return;
    this.switchLine(cleanId);
  }
  });
})();
