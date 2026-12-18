/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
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
