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
    if (!this.isTabVisible) return;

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

  // Periodic refreshes mostly produce the same markup. Skipping an identical
  // write keeps focus and avoids a repaint; comparing the end nodes detects
  // content another writer put there since.
  setHtmlIfChanged(el, html) {
    if (el._htmlSrc === html && el._htmlFirst === el.firstChild && el._htmlLast === el.lastChild) return;
    el.innerHTML = html;
    el._htmlSrc = html;
    el._htmlFirst = el.firstChild;
    el._htmlLast = el.lastChild;
  },

  startAutoRefresh() {
    if (this.pollTimer) clearInterval(this.pollTimer);
    // This timer covers polling from here on: drop the one a stream error may
    // have started while the page was still loading.
    this.stopFleetPolling();
    this.pollTimer = setInterval(() => {
      // Inactive Tab Sleep: pause all polling when hidden.
      if (!this.isTabVisible) {
        return;
      }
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
  },

  toggleSound() {
    this.soundEnabled = !this.soundEnabled;
    localStorage.setItem('c10_sound', this.soundEnabled);
    this.updateSoundIcons();
    if (this.soundEnabled) this.playChime();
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
    } catch (e) {
      console.warn('Audio play error:', e);
    }
  },

  checkArrivalAlerts(lineData, activeTargetId) {
    if (!this.soundEnabled) return;
    const buses = lineData.activeBuses || [];
    const approaching = buses.some(b => String(b.toStopId || b.nextStopId) === String(activeTargetId) && b.secondsToNextStop && b.secondsToNextStop <= 180);

    if (approaching && this.lastAlertedTrip !== activeTargetId) {
      this.lastAlertedTrip = activeTargetId;
      this.playChime();
    }
  }
  });
})();
