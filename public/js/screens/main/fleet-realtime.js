import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export function setupFleetStream() {
  if (typeof EventSource === 'undefined') return;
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
    this.fleetStreamOk = true;
  });

  this.fleetSource.onerror = () => {
    this.fleetStreamOk = false;
    if (!this.pollTimer) this.startFleetPolling();
  };
}

export function closeFleetStream() {
  if (this.fleetSource) {
    try { this.fleetSource.close(); } catch {}
    this.fleetSource = null;
  }
  this.fleetStreamOk = false;
}

export function applyFleetSnapshot(snapshot) {
  if (!this.isTabVisible) return;

  if (snapshot.anomaly !== undefined || snapshot.upstreamCanary !== undefined) {
    const isOutage = snapshot.anomaly === 'no_vehicles_during_service' || Boolean(snapshot.upstreamCanary && !snapshot.upstreamCanary.ok);
    this.renderUpstreamOutageBanner(isOutage);
  }

  if (this.networkMap && this.networkMapInView && !this.activeLineId) {
    this.networkMap.applyVehicleSnapshot(snapshot.vehicles);
    this.updateNetworkMapBadge();
    this.wakeAnimationLoop();
  }

  const lId = this.activeLineId;
  if (!lId) return;
  if (TransitUtils?.isRailLineId?.(lId)) return;

  const dir = this.activeDirection;
  const matchesView = v =>
    String(v.lineId) === String(lId) &&
    (dir === 'both' || v.direction === undefined || String(v.direction) === String(dir));
  const buses = snapshot.vehicles.filter(matchesView);

  const lineData = this.activeLineData;
  const previous = Array.isArray(lineData?.activeBuses) && lineData.activeBuses.length
    ? lineData.activeBuses
    : (Array.isArray(this.activeBuses) ? this.activeBuses : []);

  const now = Date.now();
  const GHOST_TTL_MS = 150000;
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
}

export function startFleetPolling() {
  if (this.fleetPollTimer || !this.activeLineId) return;
  this.fleetPollTimer = setInterval(() => {
    if (!this.isTabVisible) return;
    this.refreshAllData(false, { background: true });
  }, this.pollInterval * 1000);
}

export function stopFleetPolling() {
  if (this.fleetPollTimer) {
    clearInterval(this.fleetPollTimer);
    this.fleetPollTimer = null;
  }
}

export function startAutoRefresh() {
  if (this.pollTimer) clearInterval(this.pollTimer);
  this.pollTimer = setInterval(() => {
    if (!this.isTabVisible) {
      return;
    }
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
}

export function updateCountdownLabel() {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const label = document.getElementById('countdown-label');
  if (label) {
    label.textContent = t('map.refreshIn', { n: this.secondsRemaining });
  }
}

export function updateActiveBusesCount(count, lData = null) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const strong = (n) => `<strong>${n}</strong>`;
  const headerEl = document.getElementById('header-active-buses-text');
  const mapEl = document.getElementById('map-bus-counter-tag');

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
      if (headerEl) headerEl.innerHTML = t('map.hdrMixed', { live: strong(live), est: strong(est), total });
      if (mapEl) mapEl.innerHTML = this.esc(t(est === 1 ? 'map.mixedOne' : 'map.mixedMany', { live, est, total }));
      return;
    } else if (live > 0 && est === 0) {
      if (headerEl) headerEl.innerHTML = t('map.hdrLive', { n: strong(live) });
      if (mapEl) mapEl.innerHTML = this.esc(t(live === 1 ? 'map.liveOne' : 'map.liveMany', { n: live }));
      return;
    } else if (live === 0 && est > 0) {
      const fromPreds = lData?.agencyId === 'moventis' ||
        (Array.isArray(lData?.activeBuses) && lData.activeBuses.some(b => b?.positionSource === 'stop_predictions' || b?.positionSource === 'gps_extrapolated'));
      if (headerEl) headerEl.innerHTML = t(est === 1 ? 'map.hdrEstOne' : 'map.hdrEstMany', { n: strong(est) });
      if (mapEl) mapEl.innerHTML = this.esc(t(fromPreds ? (est === 1 ? 'map.estPredOne' : 'map.estPredMany') : (est === 1 ? 'map.estOne' : 'map.estMany'), { n: est }));
      return;
    }
  }

  const op = lData?.agencyId ? this.catalogOperators().find(o => o.id === String(lData.agencyId)) : null;
  if (op && op.positions === 'none') {
    const name = op.shortName || op.name;
    if (headerEl) headerEl.textContent = t('map.noPositions', { op: name });
    if (mapEl) mapEl.textContent = t('map.noPositions', { op: name });
    return;
  }
  if (headerEl) {
    headerEl.innerHTML = t('map.hdrNone', { n: strong(0) });
  }
  if (mapEl) {
    mapEl.innerHTML = this.esc(t('map.none'));
  }
}

export function setupAudio() {
  this.updateSoundIcons();
}

export function toggleSound() {
  this.soundEnabled = !this.soundEnabled;
  localStorage.setItem('c10_sound', this.soundEnabled);
  this.updateSoundIcons();
  if (this.soundEnabled) this.playChime();
}

export function updateSoundIcons() {
  const on = document.getElementById('sound-icon-on');
  const off = document.getElementById('sound-icon-off');
  if (on && off) {
    on.style.display = this.soundEnabled ? 'block' : 'none';
    off.style.display = this.soundEnabled ? 'none' : 'block';
  }
}

export function playChime() {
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
}

export function checkArrivalAlerts(lineData, activeTargetId) {
  if (!this.soundEnabled) return;
  const buses = lineData.activeBuses || [];
  const approaching = buses.some(b => String(b.toStopId || b.nextStopId) === String(activeTargetId) && b.secondsToNextStop && b.secondsToNextStop <= 180);

  if (approaching && this.lastAlertedTrip !== activeTargetId) {
    this.lastAlertedTrip = activeTargetId;
    this.playChime();
  }
}

export const fleetRealtimeMethods = {
  setupFleetStream,
  closeFleetStream,
  applyFleetSnapshot,
  startFleetPolling,
  stopFleetPolling,
  startAutoRefresh,
  updateCountdownLabel,
  updateActiveBusesCount,
  setupAudio,
  toggleSound,
  updateSoundIcons,
  playChime,
  checkArrivalAlerts
};
