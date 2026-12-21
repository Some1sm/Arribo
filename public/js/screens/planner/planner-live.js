/**
 * planner-live.js — client-side live GPS tracking, hysteresis step progression,
 * configurable alighting alerts, Screen Wake Lock, and filtered live vehicle SSE.
 * Rider GPS coordinates stay strictly client-side.
 */

(() => {
  'use strict';

  const DEFAULT_ALERT_RADIUS_M = 350;
  const WALK_ARRIVE_RADIUS_M = 45;
  const WALK_FAST_RADIUS_M = 25;
  const BOARD_ZONE_RADIUS_M = 75;
  const BOARD_DEPART_RADIUS_M = 130;
  const ALIGHT_ARRIVE_RADIUS_M = 60;
  const ALIGHT_FAST_RADIUS_M = 30;
  const ACCURATE_FIX_MAX_M = 35;
  const HYSTERESIS_FIXES = 2;
  const FLEET_POLL_FALLBACK_MS = 20000;

  const toFiniteCoord = (val) => (val === null || val === undefined || val === '' ? null : (Number.isFinite(Number(val)) ? Number(val) : null));
  const normalizeLineKey = (val) => String(val ?? '').trim().toUpperCase() || null;

  function extractCoordPair(coord) {
    if (!Array.isArray(coord) || coord.length < 2) return null;
    const lat = toFiniteCoord(coord[0]);
    const lon = toFiniteCoord(coord[1]);
    return (lat === null || lon === null) ? null : [lat, lon];
  }

  Object.assign(globalThis.PlannerPageApp.prototype, {
    initGuideLiveState() {
      this._guideActive = false;
      this._guideWatchId = null;
      this._guideGpsStatus = 'idle';
      this._guideLastCoords = null;
      this._guideLiveDistMeters = null;
      this._guideStepHits = 0;
      this._guideBoardZoneEntered = false;
      this._guideDestArrived = false;
      this._guideAlertRadiusM = DEFAULT_ALERT_RADIUS_M;
      this._guideAlertedLegs = new Set();
      this._guideAlightingBanner = null;
      this._guideDisruption = null;
      this._guideWakeLockSentinel = null;
      this._guideWakeLockActive = false;
      this._guideFleetSource = null;
      this._guideFleetStreamOk = false;
      this._guideFleetPollTimer = null;
      this._guideAnimRafId = null;
      this._savedGuideTrip = null;
    },

    calculateGuideDistMeters(lat1, lon1, lat2, lon2) {
      const a1 = toFiniteCoord(lat1);
      const o1 = toFiniteCoord(lon1);
      const a2 = toFiniteCoord(lat2);
      const o2 = toFiniteCoord(lon2);
      if (a1 === null || o1 === null || a2 === null || o2 === null) return Infinity;
      const dLat = (a2 - a1) * Math.PI / 180;
      const dLon = (o2 - o1) * Math.PI / 180;
      const a = Math.sin(dLat / 2) ** 2 + Math.cos(a1 * Math.PI / 180) * Math.cos(a2 * Math.PI / 180) * Math.sin(dLon / 2) ** 2;
      return 6371000 * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
    },

    isGuideOpen() {
      const modal = document.getElementById('nav-guide-modal');
      return Boolean(this._guideActive || modal?.classList?.contains('active'));
    },

    resetGuideStepHysteresis() {
      this._guideStepHits = 0;
      this._guideBoardZoneEntered = false;
      this._guideDestArrived = false;
    },

    startGuideLiveServices(itin) {
      this._guideActive = true;
      if (!(this._guideAlertedLegs instanceof Set)) this._guideAlertedLegs = new Set();
      if (typeof this._guideAlertRadiusM !== 'number') this._guideAlertRadiusM = DEFAULT_ALERT_RADIUS_M;
      this.resetGuideStepHysteresis();
      this.requestGuideNotificationPermission();
      this.startGuideGpsWatch();
      this.requestGuideWakeLock();
      this.startGuideVehicleStream(itin);
    },

    teardownGuideLiveServices({ clearStorage = false } = {}) {
      this._guideActive = false;
      this.stopGuideGpsWatch();
      this.releaseGuideWakeLock();
      this.stopGuideVehicleStream();
      this._guideAlightingBanner = null;
      this._guideDisruption = null;
      this._guideLiveDistMeters = null;
      this.resetGuideStepHysteresis();
      if (clearStorage) this.clearActiveGuideTrip?.();
    },

    requestGuideNotificationPermission() {
      try {
        if (typeof Notification !== 'undefined' && Notification.permission === 'default' && typeof Notification.requestPermission === 'function') {
          Notification.requestPermission()?.catch?.(() => {});
        }
      } catch {}
    },

    setGuideAlertRadius(meters) {
      const parsed = Number(meters);
      if (!Number.isFinite(parsed) || parsed < 0) return;
      this._guideAlertRadiusM = Math.round(parsed);
      if (this.isGuideOpen()) {
        this.saveActiveGuideTrip?.();
        this.renderCurrentGuideStep?.(false);
      }
    },

    dismissAlightingBanner() {
      this._guideAlightingBanner = null;
      if (this.isGuideOpen()) this.renderCurrentGuideStep?.(false);
    },

    startGuideGpsWatch() {
      this.stopGuideGpsWatch();
      if (!navigator?.geolocation?.watchPosition) {
        this._guideGpsStatus = 'unavailable';
        this.updateGuideLiveBadge();
        return;
      }
      this._guideGpsStatus = 'acquiring';
      this.updateGuideLiveBadge();
      try {
        this._guideWatchId = navigator.geolocation.watchPosition(
          (pos) => this.handleGuidePosition(pos),
          (err) => this.handleGuidePositionError(err),
          { enableHighAccuracy: true, timeout: 10000, maximumAge: 5000 }
        );
      } catch {
        this._guideGpsStatus = 'unavailable';
        this.updateGuideLiveBadge();
      }
    },

    stopGuideGpsWatch() {
      if (this._guideWatchId !== null && this._guideWatchId !== undefined) {
        try { navigator?.geolocation?.clearWatch?.(this._guideWatchId); } catch {}
        this._guideWatchId = null;
      }
    },

    handleGuidePositionError(err) {
      if (!this.isGuideOpen()) return;
      const code = err && err.code;
      this._guideGpsStatus = code === 1 ? 'denied' : (code === 3 ? 'timeout' : 'error');
      this.updateGuideLiveBadge();
      this.renderCurrentGuideStep?.(false);
    },

    handleGuidePosition(pos) {
      if (!this.isGuideOpen() || !pos?.coords) return;
      const lat = toFiniteCoord(pos.coords.latitude);
      const lon = toFiniteCoord(pos.coords.longitude);
      if (lat === null || lon === null) return;
      const accuracy = toFiniteCoord(pos.coords.accuracy) ?? 0;

      this._guideLastCoords = { lat, lon, accuracy, ts: Date.now() };
      this._guideGpsStatus = 'tracking';
      this.mapController?.renderUserLocationMarker?.(lat, lon, accuracy);

      const step = this.guideSteps?.[this.currentGuideStepIdx];
      const target = step ? extractCoordPair(step.coord) : null;
      if (!step || !target) {
        this._guideLiveDistMeters = null;
        this.updateGuideLiveBadge();
        return;
      }

      const dist = this.calculateGuideDistMeters(lat, lon, target[0], target[1]);
      this._guideLiveDistMeters = Number.isFinite(dist) ? Math.round(dist) : null;
      const isAccurate = accuracy > 0 ? accuracy <= ACCURATE_FIX_MAX_M : true;
      let shouldAdvance = false;

      if (step.type === 'walk' || step.type === 'transfer_walk') {
        if (dist <= WALK_FAST_RADIUS_M && isAccurate) shouldAdvance = true;
        else if (dist <= WALK_ARRIVE_RADIUS_M) shouldAdvance = (++this._guideStepHits >= HYSTERESIS_FIXES);
        else this._guideStepHits = 0;
      } else if (step.type === 'bus_board') {
        if (dist <= BOARD_ZONE_RADIUS_M) {
          this._guideBoardZoneEntered = true;
          this._guideStepHits = 0;
        } else if (this._guideBoardZoneEntered && dist >= BOARD_DEPART_RADIUS_M) {
          shouldAdvance = (++this._guideStepHits >= HYSTERESIS_FIXES);
        } else {
          this._guideStepHits = 0;
        }
      } else if (step.type === 'bus_ride') {
        const alertRadius = typeof this._guideAlertRadiusM === 'number' ? this._guideAlertRadiusM : DEFAULT_ALERT_RADIUS_M;
        if (alertRadius > 0 && dist <= alertRadius) this.triggerAlightingAlert(step, dist);
        if (dist <= ALIGHT_FAST_RADIUS_M && isAccurate) shouldAdvance = true;
        else if (dist <= ALIGHT_ARRIVE_RADIUS_M) shouldAdvance = (++this._guideStepHits >= HYSTERESIS_FIXES);
        else this._guideStepHits = 0;
      } else if (step.type === 'walk_dest' && dist <= WALK_ARRIVE_RADIUS_M) {
        this._guideDestArrived = true;
      }

      if (shouldAdvance && this.currentGuideStepIdx < this.guideSteps.length - 1) {
        this.currentGuideStepIdx++;
        this.resetGuideStepHysteresis();
        this._guideAlightingBanner = null;
        const nextTarget = extractCoordPair(this.guideSteps[this.currentGuideStepIdx]?.coord);
        const nextDist = nextTarget ? this.calculateGuideDistMeters(lat, lon, nextTarget[0], nextTarget[1]) : NaN;
        this._guideLiveDistMeters = Number.isFinite(nextDist) ? Math.round(nextDist) : null;
        this.saveActiveGuideTrip?.();
        this.renderCurrentGuideStep?.(true);
      } else {
        this.updateGuideLiveBadge();
        this.updateGuideLiveDistanceDom();
      }
    },

    triggerAlightingAlert(step, distMeters = 0) {
      if (!step) return;
      const legKey = step.legIndex !== undefined && step.legIndex !== null
        ? `leg:${step.legIndex}`
        : `stop:${step.stopId || step.stopName || this.currentGuideStepIdx}`;
      if (!(this._guideAlertedLegs instanceof Set)) this._guideAlertedLegs = new Set();
      if (this._guideAlertedLegs.has(legKey)) return;
      this._guideAlertedLegs.add(legKey);

      const stopName = step.stopName || this.t('plan.destFallback');
      const roundedDist = Math.max(0, Math.round(Number(distMeters) || 0));
      try { navigator?.vibrate?.([300, 150, 300, 150, 600]); } catch {}
      this.playGuideChime();

      this._guideAlightingBanner = { legKey, stopName, distMeters: roundedDist };
      try {
        if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
          new Notification(this.t('plan.guideAlightNotifTitle'), {
            body: this.t('plan.guideAlightNotifBody', { stop: stopName, dist: this.fmtMeters(roundedDist) }),
            icon: '/icons/icon-192.png'
          });
        }
      } catch {}

      window.TransitUtils?.announceStatus?.(
        this.t('plan.guideAlightBannerBody', { stop: stopName, dist: this.fmtMeters(roundedDist) }),
        'assertive'
      );
      this.saveActiveGuideTrip?.();
      this.renderCurrentGuideStep?.(false);
    },

    playGuideChime() {
      try {
        const AudioCtx = window.AudioContext || window.webkitAudioContext;
        if (typeof AudioCtx !== 'function') return;
        if (!this._guideAudioCtx) this._guideAudioCtx = new AudioCtx();
        const ctx = this._guideAudioCtx;
        const osc = ctx.createOscillator();
        const gain = ctx.createGain();
        osc.type = 'sine';
        osc.frequency.setValueAtTime(587.33, ctx.currentTime);
        osc.frequency.exponentialRampToValueAtTime(880, ctx.currentTime + 0.28);
        gain.gain.setValueAtTime(0.16, ctx.currentTime);
        gain.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + 0.42);
        osc.connect(gain);
        gain.connect(ctx.destination);
        osc.start();
        osc.stop(ctx.currentTime + 0.42);
      } catch {}
    },

    async requestGuideWakeLock() {
      if (!this.isGuideOpen() || document.hidden) return;
      if (!navigator?.wakeLock?.request) {
        this._guideWakeLockActive = false;
        this.updateGuideLiveBadge();
        return;
      }
      if (this._guideWakeLockSentinel && !this._guideWakeLockSentinel.released) {
        this._guideWakeLockActive = true;
        this.updateGuideLiveBadge();
        return;
      }
      try {
        const sentinel = await navigator.wakeLock.request('screen');
        if (!this.isGuideOpen()) {
          try { await sentinel.release(); } catch {}
          return;
        }
        this._guideWakeLockSentinel = sentinel;
        this._guideWakeLockActive = true;
        sentinel.addEventListener?.('release', () => {
          if (this._guideWakeLockSentinel === sentinel) {
            this._guideWakeLockSentinel = null;
            this._guideWakeLockActive = false;
            this.updateGuideLiveBadge();
          }
        });
        this.updateGuideLiveBadge();
      } catch {
        this._guideWakeLockActive = false;
        this.updateGuideLiveBadge();
      }
    },

    releaseGuideWakeLock() {
      const sentinel = this._guideWakeLockSentinel;
      this._guideWakeLockSentinel = null;
      this._guideWakeLockActive = false;
      try { sentinel?.release?.()?.catch?.(() => {}); } catch {}
      this.updateGuideLiveBadge();
    },

    getItineraryLineFilter(itin) {
      const lineSet = new Set();
      const colorMap = new Map();
      for (const leg of Array.isArray(itin?.legs) ? itin.legs : []) {
        const idKey = normalizeLineKey(leg?.lineId);
        const codeKey = normalizeLineKey(leg?.lineCode);
        const safeColor = window.TransitUtils?.safeCssColor ? window.TransitUtils.safeCssColor(leg?.lineColor) : '#009485';
        if (idKey) { lineSet.add(idKey); colorMap.set(idKey, safeColor); }
        if (codeKey) { lineSet.add(codeKey); colorMap.set(codeKey, safeColor); }
      }
      return { lineSet, colorMap };
    },

    startGuideVehicleStream(itin) {
      this.stopGuideVehicleStream();
      if (!itin || !this.mapController) return;
      const { lineSet, colorMap } = this.getItineraryLineFilter(itin);
      if (lineSet.size === 0) return;

      this._guideLineSet = lineSet;
      this._guideLineColorMap = colorMap;
      this.mapController.itineraryVehicleLines = lineSet;

      if (typeof EventSource !== 'undefined') {
        try {
          const es = new EventSource('/api/fleet/events');
          this._guideFleetSource = es;
          es.addEventListener('fleet', (ev) => {
            if (!this.isGuideOpen() || document.hidden) return;
            let snapshot;
            try { snapshot = JSON.parse(ev.data); } catch { return; }
            if (!Array.isArray(snapshot?.vehicles)) return;
            this._guideFleetStreamOk = true;
            this.stopGuideVehicleFallbackPoll();
            this.applyGuideVehicleSnapshot(snapshot.vehicles);
          });
          es.addEventListener('waiting', () => { this._guideFleetStreamOk = true; });
          es.onerror = () => {
            this._guideFleetStreamOk = false;
            if (this.isGuideOpen() && !document.hidden) this.scheduleGuideVehicleFallbackPoll(1000);
          };
          return;
        } catch {
          this._guideFleetSource = null;
        }
      }
      this.scheduleGuideVehicleFallbackPoll(0);
    },

    stopGuideVehicleStream() {
      if (this._guideFleetSource) {
        try { this._guideFleetSource.close(); } catch {}
        this._guideFleetSource = null;
      }
      this._guideFleetStreamOk = false;
      this.stopGuideVehicleFallbackPoll();
      this.stopGuideAnimationLoop();
      this._guideLineSet = null;
      this._guideLineColorMap = null;
      if (this.mapController) {
        this.mapController.itineraryVehicleLines = null;
        this.mapController.clearAllBusMarkers?.();
      }
    },

    scheduleGuideVehicleFallbackPoll(delayMs = FLEET_POLL_FALLBACK_MS) {
      this.stopGuideVehicleFallbackPoll();
      if (!this.isGuideOpen() || document.hidden || this._guideFleetStreamOk) return;
      this._guideFleetPollTimer = setTimeout(() => {
        this._guideFleetPollTimer = null;
        this.fetchGuideVehiclesFallback();
      }, Math.max(0, delayMs));
    },

    stopGuideVehicleFallbackPoll() {
      if (this._guideFleetPollTimer) {
        clearTimeout(this._guideFleetPollTimer);
        this._guideFleetPollTimer = null;
      }
      this._guideFleetReq?.cancel();
    },

    async fetchGuideVehiclesFallback() {
      if (!this.isGuideOpen() || document.hidden || this._guideFleetStreamOk || this.isOffline?.()) return;
      if (!this._guideFleetReq) this._guideFleetReq = new window.TransitRequest();
      try {
        const data = await this._guideFleetReq.json('/api/fleet/live', { timeoutMs: 8000 });
        if (this.isGuideOpen() && Array.isArray(data?.vehicles)) this.applyGuideVehicleSnapshot(data.vehicles);
      } catch {} finally {
        if (this.isGuideOpen() && !document.hidden && !this._guideFleetStreamOk) {
          this.scheduleGuideVehicleFallbackPoll(FLEET_POLL_FALLBACK_MS);
        }
      }
    },

    applyGuideVehicleSnapshot(vehicles) {
      if (!this.isGuideOpen() || typeof this.mapController?.updateBusMarkers !== 'function') return;
      const lineSet = this._guideLineSet;
      if (!lineSet?.size || !Array.isArray(vehicles)) return;

      const colorMap = this._guideLineColorMap || new Map();
      const filtered = [];
      for (const v of vehicles) {
        if (!v) continue;
        const idKey = normalizeLineKey(v.lineId);
        const codeKey = normalizeLineKey(v.lineCode);
        if ((idKey && lineSet.has(idKey)) || (codeKey && lineSet.has(codeKey))) {
          filtered.push({ ...v, _itineraryColor: colorMap.get(idKey) || colorMap.get(codeKey) || '#009485' });
        }
      }
      this.mapController.itineraryVehicleLines = lineSet;
      this.mapController.updateBusMarkers(filtered, '#009485', '#38bdf8', null, null, null);
      if (filtered.length > 0) this.wakeGuideAnimationLoop();
    },

    wakeGuideAnimationLoop() {
      if (this._guideAnimRafId || !this.isGuideOpen() || document.hidden || typeof requestAnimationFrame !== 'function') return;
      if (window.TransitUtils?.prefersReducedMotion?.()) return;
      const tick = () => {
        this._guideAnimRafId = null;
        if (!this.isGuideOpen() || document.hidden) return;
        if (this.mapController?.animateBuses?.()) this._guideAnimRafId = requestAnimationFrame(tick);
      };
      this._guideAnimRafId = requestAnimationFrame(tick);
    },

    stopGuideAnimationLoop() {
      if (this._guideAnimRafId && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(this._guideAnimRafId);
      this._guideAnimRafId = null;
    },

    handleGuideVisibilityChange() {
      if (!this.isGuideOpen()) return;
      if (document.hidden) {
        this.stopGuideVehicleFallbackPoll();
        this.stopGuideAnimationLoop();
      } else {
        this.requestGuideWakeLock();
        if (!this._guideFleetStreamOk) this.scheduleGuideVehicleFallbackPoll(500);
        this.wakeGuideAnimationLoop();
      }
    },

    updateGuideLiveBadge() {
      const badge = document.getElementById('nav-guide-live-status');
      if (!badge) return;
      const status = this._guideGpsStatus || 'idle';
      badge.classList.remove('is-tracking', 'is-warn', 'is-off');
      if (status === 'tracking') {
        badge.classList.add('is-tracking');
        badge.textContent = this.t(this._guideWakeLockActive ? 'plan.guideGpsLiveAwake' : 'plan.guideGpsLive');
      } else if (status === 'acquiring') {
        badge.classList.add('is-warn');
        badge.textContent = this.t('plan.guideGpsAcquiring');
      } else if (status === 'denied' || status === 'unavailable') {
        badge.classList.add('is-off');
        badge.textContent = this.t(status === 'denied' ? 'plan.guideGpsDenied' : 'plan.guideGpsUnavailable');
      } else {
        badge.classList.add('is-warn');
        badge.textContent = this.t('plan.guideGpsManual');
      }
    },

    updateGuideLiveDistanceDom() {
      const distEl = document.getElementById('nav-guide-live-dist');
      if (!distEl) return;
      if (this._guideDestArrived) {
        distEl.textContent = this.t('plan.guideArrivedDest');
        distEl.hidden = false;
      } else if (typeof this._guideLiveDistMeters === 'number' && Number.isFinite(this._guideLiveDistMeters)) {
        distEl.textContent = this.t('plan.guideDistToTarget', { dist: this.fmtMeters(this._guideLiveDistMeters) });
        distEl.hidden = false;
      } else {
        distEl.textContent = '';
        distEl.hidden = true;
      }
    }
  });
})();
