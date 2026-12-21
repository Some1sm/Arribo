/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  setupFleetStream() {
    if (typeof EventSource === 'undefined') return; // older browsers: keep polling
    if (this.fleetSource) return;

    try {
      this.fleetSource = new EventSource('/api/fleet/events');
    } catch {
      this.fleetSource = null;
      return;
    }

    this.fleetSource.addEventListener('fleet', (ev) => {
      let snapshot;
      try {
        snapshot = JSON.parse(ev.data);
      } catch {
        return;
      }
      if (!snapshot || !Array.isArray(snapshot.vehicles)) return;
      this.fleetStreamOk = true;
      this.stopFleetPolling();
      this.applyFleetSnapshot(snapshot);
    });

    this.fleetSource.addEventListener('waiting', () => {
      // Stream is up but the worker has not produced a fleet snapshot yet.
      this.fleetStreamOk = true;
    });

    this.fleetSource.onerror = () => {
      // EventSource auto-reconnects; startAutoRefresh already shortens its cadence
      // to this.pollInterval whenever fleetStreamOk is false (avoid double polling).
      this.fleetStreamOk = false;
      if (!this.pollTimer) this.startFleetPolling();
    };
  },

  closeFleetStream() {
    if (this.fleetSource) {
      try { this.fleetSource.close(); } catch {}
      this.fleetSource = null;
    }
    this.fleetStreamOk = false;
  },

  applyFleetSnapshot(snapshot) {
    if (!this.isTabVisible) {
      if (this.soundEnabled && this.activeLineId && Array.isArray(snapshot?.vehicles)) {
        const lId = this.activeLineId;
        const dir = this.activeDirection;
        const routeKey = `${lId}_${dir}`;
        const targetId = this.targetStopsByLine?.[routeKey] || this.allStops?.[0]?.id || null;
        if (targetId) {
          const buses = snapshot.vehicles.filter(v =>
            String(v.lineId) === String(lId) &&
            (dir === 'both' || v.direction === undefined || String(v.direction) === String(dir))
          );
          this.checkArrivalAlerts({ activeBuses: buses }, targetId);
        }
      }
      return;
    }

    if (snapshot.anomaly !== undefined || snapshot.upstreamCanary !== undefined) {
      const isOutage = snapshot.anomaly === 'no_vehicles_during_service' || Boolean(snapshot.upstreamCanary && !snapshot.upstreamCanary.ok);
      this.renderUpstreamOutageBanner(isOutage);
    }

    // The landing page has no activeLineId, but its network map still wants the
    // live positions — and the stream is already open, so this costs no extra
    // request. The stream is physical-only, so this is a top-up over the ghosts
    // the network map's own per-line REST refresh already established.
    if (this.networkMap && this.networkMapInView && !this.activeLineId) {
      this.networkMap.applyVehicleSnapshot(snapshot.vehicles);
      this.updateNetworkMapBadge();
      this.wakeAnimationLoop();
    }

    const lId = this.activeLineId;
    if (!lId) return;
    // The stream carries Mataró's buses only: merging it into a rail line
    // would drop its trains, which come with the line's REST refresh.
    if (window.TransitUtils?.isRailLineId?.(lId)) return;

    const dir = this.activeDirection;
    const matchesView = v =>
      String(v.lineId) === String(lId) &&
      (dir === 'both' || v.direction === undefined || String(v.direction) === String(dir));
    const buses = snapshot.vehicles.filter(matchesView);

    // The SSE snapshot is physical-only by design (flightRecorder.getAllVehicles()
    // excludes ghosts), so replacing the list would drop every timetable-ghost
    // the 60s REST refresh had drawn. MERGE instead: keep the incoming physical
    // vehicles and carry over existing theoretical/timetable-only entries that
    // are still within their validity window. Direction + lineId filtering is
    // identical for both sets (matchesView), so semantics are unchanged.
    const lineData = this.activeLineData;
    const previous = Array.isArray(lineData?.activeBuses) && lineData.activeBuses.length
      ? lineData.activeBuses
      : (Array.isArray(this.activeBuses) ? this.activeBuses : []);

    const now = Date.now();
    const GHOST_TTL_MS = 150000; // > the 60s REST cadence, a safe staleness backstop
    const isTheoretical = b => Boolean(
      b.isGhostVehicle || b.isTheoretical ||
      (b.vehicleId && String(b.vehicleId).startsWith('EST_'))
    );
    const lastSeenMs = b => {
      const raw = b.lastUpdate || b.lastSeen || b.recordedAt || b.timestamp;
      if (raw === undefined || raw === null || raw === '') return NaN;
      const t = typeof raw === 'number' ? raw : Date.parse(raw);
      return Number.isFinite(t) ? t : NaN;
    };
    const isGhostValid = b => {
      const t = lastSeenMs(b);
      // No parseable timestamp: fall back to the marker hold budget rather than
      // dropping it, so a single malformed stamp cannot strobe the ghost off.
      return !Number.isFinite(t) || (now - t) <= GHOST_TTL_MS;
    };

    const incomingKeys = new Set(buses.map(b => String(b.vehicleId || b.tripId || '')));
    const carriedGhosts = previous.filter(b =>
      b && isTheoretical(b) && matchesView(b) && isGhostValid(b) &&
      !incomingKeys.has(String(b.vehicleId || b.tripId || ''))
    );

    const merged = [...buses, ...carriedGhosts];

    if (lineData && Array.isArray(lineData.activeBuses)) {
      lineData.activeBuses = merged;
    }
    this.activeBuses = merged;

    const lineColor = lineData?.color || '#009485';
    this.mapController?.updateBusMarkers(merged, lineColor, '#38bdf8', this.selectedVehicleId, null, lId);
    this.wakeAnimationLoop();
    this.updateActiveBusesCount(merged.length, lineData);
  },

  startFleetPolling() {
    if (this.fleetPollTimer || !this.activeLineId) return;
    this.fleetPollTimer = setInterval(() => {
      if (!this.isTabVisible) return;
      this.refreshAllData(false, { background: true });
    }, this.pollInterval * 1000);
  },

  stopFleetPolling() {
    if (this.fleetPollTimer) {
      clearInterval(this.fleetPollTimer);
      this.fleetPollTimer = null;
    }
  },

  startAutoRefresh() {
    if (this.pollTimer) clearInterval(this.pollTimer);
    this.pollTimer = setInterval(() => {
      // Inactive Tab Sleep: pause all polling when hidden unless an alarm is armed.
      if (!this.isTabVisible) {
        if (this.hasActiveAlarm?.() && this.soundEnabled && this.activeLineId) {
          const bgInterval = this.backgroundAlarmPollSec || 60;
          this._bgAlarmElapsed = (this._bgAlarmElapsed || 0) + 1;
          if (this._bgAlarmElapsed >= bgInterval) {
            this._bgAlarmElapsed = 0;
            this.refreshAllData(false, { background: true });
          }
        }
        return;
      }
      this._bgAlarmElapsed = 0;
      // On visible landing view, periodically refresh favorite stop departures in place.
      if (!this.activeLineId) {
        if (this.favoriteStops && this.favoriteStops.length > 0) {
          this._landingFavRefreshElapsed = (this._landingFavRefreshElapsed || 0) + 1;
          if (this._landingFavRefreshElapsed >= (this.landingFavRefreshSec || 60)) {
            this._landingFavRefreshElapsed = 0;
            this.fetchAndRenderFavArrivalsBatch(this.favoriteStops.map(stop => stop.id));
          }
        }
        return;
      }
      // While the SSE fleet stream is delivering snapshots, stretch the REST
      // refresh to a slow static-data cadence; the stream keeps vehicles live.
      const effectiveInterval = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
      this.secondsRemaining--;
      if (this.secondsRemaining <= 0) {
        this.secondsRemaining = effectiveInterval;
        this.updateCountdownLabel();
        this.refreshAllData(false, { background: true });
        this.checkUpstreamStatus();
      } else {
        this.updateCountdownLabel();
      }
    }, 1000);
  },

  updateCountdownLabel() {
    const label = document.getElementById('countdown-label');
    if (label) {
      label.textContent = window.TransitUtils.t('map.refreshIn', { n: this.secondsRemaining });
    }
  },

  updateActiveBusesCount(count, lData = null) {
    // The header counts are bold: the numbers are integers, so they go in as markup.
    const strong = (n) => `<strong>${n}</strong>`;
    const headerEl = document.getElementById('header-active-buses-text');
    const mapEl = document.getElementById('map-bus-counter-tag');

    // Count physical live GPS vs estimated/theoretical buses directly from the active bus list
    const buses = (lData && Array.isArray(lData.activeBuses)) ? lData.activeBuses : (this.activeBuses || []);
    let liveFromBuses = 0;
    let estFromBuses = 0;
    for (const b of buses) {
      if (b.isGhostVehicle || b.isEstimated || (b.vehicleId && String(b.vehicleId).startsWith('EST_'))) {
        estFromBuses++;
      } else {
        liveFromBuses++;
      }
    }

    const live = liveFromBuses;
    const est = estFromBuses;
    const total = live + est;

    if (total > 0) {
      if (live > 0 && est > 0) {
        if (headerEl) headerEl.innerHTML = window.TransitUtils.t('map.hdrMixed', { live: strong(live), est: strong(est), total });
        if (mapEl) mapEl.innerHTML = this.esc(window.TransitUtils.t(est === 1 ? 'map.mixedOne' : 'map.mixedMany', { live, est, total }));
        return;
      } else if (live > 0 && est === 0) {
        if (headerEl) headerEl.innerHTML = window.TransitUtils.t('map.hdrLive', { n: strong(live) });
        if (mapEl) mapEl.innerHTML = this.esc(window.TransitUtils.t(live === 1 ? 'map.liveOne' : 'map.liveMany', { n: live }));
        return;
      } else if (live === 0 && est > 0) {
        const fromPreds = lData?.agencyId === 'moventis' ||
          (Array.isArray(lData?.activeBuses) && lData.activeBuses.some(b => b?.positionSource === 'stop_predictions' || b?.positionSource === 'gps_extrapolated'));
        if (headerEl) headerEl.innerHTML = window.TransitUtils.t(est === 1 ? 'map.hdrEstOne' : 'map.hdrEstMany', { n: strong(est) });
        if (mapEl) mapEl.innerHTML = this.esc(window.TransitUtils.t(fromPreds ? (est === 1 ? 'map.estPredOne' : 'map.estPredMany') : (est === 1 ? 'map.estOne' : 'map.estMany'), { n: est }));
        return;
      }
    }

    // An operator that publishes no bus positions (AMB): say so, not
    // "no buses in service".
    const op = lData?.agencyId ? this.catalogOperators().find(o => o.id === String(lData.agencyId)) : null;
    if (op && op.positions === 'none') {
      const name = op.shortName || op.name;
      if (headerEl) headerEl.textContent = window.TransitUtils.t('map.noPositions', { op: name });
      if (mapEl) mapEl.textContent = window.TransitUtils.t('map.noPositions', { op: name });
      return;
    }
    if (headerEl) {
      headerEl.innerHTML = window.TransitUtils.t('map.hdrNone', { n: strong(0) });
    }
    if (mapEl) {
      mapEl.innerHTML = this.esc(window.TransitUtils.t('map.none'));
    }
  },

  setupAudio() {
    this.updateSoundIcons();
    this.renderAlarmBanner?.();
  },

  unlockAudio() {
    try {
      const AudioCtx = window.AudioContext || window.webkitAudioContext;
      if (!AudioCtx) return null;
      if (!this.audioContext) {
        this.audioContext = new AudioCtx();
      }
      if (this.audioContext.state === 'suspended' && typeof this.audioContext.resume === 'function') {
        const res = this.audioContext.resume();
        if (res && typeof res.catch === 'function') res.catch(() => {});
      }
      return this.audioContext;
    } catch {
      return null;
    }
  },

  toggleSound() {
    this.soundEnabled = !this.soundEnabled;
    localStorage.setItem('c10_sound', this.soundEnabled);
    if (this.soundEnabled) {
      this.unlockAudio();
      this._requestAlarmNotificationPermission?.();
      this.playChime();
    } else {
      this._alertedArrivalKeys?.clear?.();
      this._arrivalCountdownInfo = null;
      if (!this.isTabVisible && !this.hasActiveAlarm?.()) {
        this.closeFleetStream();
      }
    }
    this.updateSoundIcons();
    this.syncAlarmUI?.();
  },

  updateSoundIcons() {
    const btn = document.getElementById('btn-sound');
    if (btn && typeof btn.setAttribute === 'function') {
      btn.setAttribute('aria-pressed', this.soundEnabled ? 'true' : 'false');
    }
    const on = document.getElementById('sound-icon-on');
    const off = document.getElementById('sound-icon-off');
    if (on && off) {
      on.style.display = this.soundEnabled ? 'block' : 'none';
      off.style.display = this.soundEnabled ? 'none' : 'block';
    }
  },

  playChime() {
    try {
      if (!this.audioContext) {
        this.audioContext = new (window.AudioContext || window.webkitAudioContext)();
      }
      const ctx = this.audioContext;
      const startTone = () => {
        const osc = ctx.createOscillator();
        const gain = ctx.createGain();
        osc.type = 'sine';
        osc.frequency.setValueAtTime(587.33, ctx.currentTime);
        osc.frequency.exponentialRampToValueAtTime(880, ctx.currentTime + 0.3);
        gain.gain.setValueAtTime(0.15, ctx.currentTime);
        gain.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + 0.4);
        osc.connect(gain);
        gain.connect(ctx.destination);
        osc.start();
        osc.stop(ctx.currentTime + 0.4);
      };
      if (ctx.state === 'suspended' && typeof ctx.resume === 'function') {
        const res = ctx.resume();
        if (res && typeof res.then === 'function') {
          res.then(startTone).catch((e) => console.warn('Audio play error:', e));
          return;
        }
      }
      startTone();
    } catch (e) {
      console.warn('Audio play error:', e);
    }
  },

  checkArrivalAlerts(lineData, activeTargetId) {
    if (!this.soundEnabled || !activeTargetId) return;
    const targetKey = String(activeTargetId);
    const buses = Array.isArray(lineData?.activeBuses) ? lineData.activeBuses : [];
    const leadMinutes = this.getArrivalLeadTimeMinutes ? this.getArrivalLeadTimeMinutes() : 3;
    const thresholdSec = leadMinutes * 60;
    const now = Date.now();
    const KEY_TTL_MS = 15 * 60 * 1000;

    if (!(this._alertedArrivalKeys instanceof Map)) {
      this._alertedArrivalKeys = new Map();
    }

    const matchingForStop = buses.filter((b) =>
      b &&
      String(b.toStopId || b.nextStopId) === targetKey &&
      b.secondsToNextStop !== null &&
      b.secondsToNextStop !== undefined &&
      Number.isFinite(Number(b.secondsToNextStop)) &&
      Number(b.secondsToNextStop) >= 0
    );

    const activeCompositeKeys = new Set();
    let closestSec = Infinity;
    let closestVehicle = null;
    const newlyTriggered = [];

    for (const b of matchingForStop) {
      const sec = Number(b.secondsToNextStop);
      const vehicleKey = String(b.tripId || b.vehicleId || b.id || b.plate || 'unknown');
      const compositeKey = `${targetKey}::${vehicleKey}`;
      activeCompositeKeys.add(compositeKey);
      if (sec < closestSec) {
        closestSec = sec;
        closestVehicle = vehicleKey;
      }
      if (sec <= thresholdSec && !this._alertedArrivalKeys.has(compositeKey)) {
        this._alertedArrivalKeys.set(compositeKey, now);
        this.lastAlertedTrip = compositeKey;
        newlyTriggered.push({ compositeKey, sec, vehicleKey });
      }
    }

    // Expire keys for vehicles that have departed the target stop or aged out.
    for (const [key, ts] of this._alertedArrivalKeys.entries()) {
      const isSameStop = key.startsWith(`${targetKey}::`);
      if ((isSameStop && !activeCompositeKeys.has(key)) || (now - ts > KEY_TTL_MS)) {
        this._alertedArrivalKeys.delete(key);
      }
    }

    const stopObj = (this.allStops || []).find(s => String(s.id || s.mouteStopId || s.code) === targetKey);
    const stopName = stopObj?.name || this.currentTargetStopData?.targetStop?.name || window.TransitUtils.t('alarm.activeStopFallback');
    this._arrivalCountdownInfo = Number.isFinite(closestSec)
      ? { stopId: targetKey, stopName, seconds: closestSec, vehicleId: closestVehicle }
      : { stopId: targetKey, stopName, seconds: null, vehicleId: null };

    if (newlyTriggered.length > 0) {
      this.playChime();
      if (!this.isTabVisible && typeof Notification !== 'undefined' && Notification.permission === 'granted') {
        const minAway = Math.max(1, Math.ceil(newlyTriggered[0].sec / 60));
        try {
          new Notification(window.TransitUtils.t('alarm.arrivalNotifTitle'), {
            body: window.TransitUtils.t('alarm.arrivalNotifBody', { stop: stopName, min: minAway }),
            icon: '/favicon.ico'
          });
        } catch {}
      }
    }

    this.renderAlarmBanner?.();
  }
  });
})();
