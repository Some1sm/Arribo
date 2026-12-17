import { TransitUtils } from '../../shared/utils.js';
import { TransitRequest } from '../../shared/requests.js';
import { TransitStopFeatures } from '../../features/stops/stopFeatures.js';
import { lineBannerMethods } from './line-banner.js';

export function handleNearbyStopsRequest(...args) { return TransitStopFeatures.handleNearbyStopsRequest.apply(this, args); }
export function openZonePicker(...args) { return TransitStopFeatures.openZonePicker.apply(this, args); }
export function closeZonePicker(...args) { return TransitStopFeatures.closeZonePicker.apply(this, args); }
export function loadNearbyStops(...args) { return TransitStopFeatures.loadNearbyStops.apply(this, args); }

export function resolveBusForDeparture(dep, stopSeq = null, stopId = null, depIndex = 0) {
  const buses = this.activeLineData?.activeBuses || [];
  if (buses.length === 0 || !dep) return null;

  const isLive = Boolean(dep.isRealTime || dep.isEstimated || dep.vehicleId || dep.tripId || dep.busCoords);
  if (!isLive) return null;

  if (stopSeq === null && stopId && this.activeLineData?.stops) {
    const sIndex = this.activeLineData.stops.findIndex(s =>
      String(s.id) === String(stopId) ||
      String(s.gtfsStopId) === String(stopId) ||
      String(s.code) === String(stopId) ||
      String(s.mouteStopId) === String(stopId)
    );
    if (sIndex !== -1) {
      stopSeq = this.activeLineData.stops[sIndex].seq || (sIndex + 1);
    }
  }

  if (dep?.vehicleId || dep?.tripId) {
    const targetId = String(dep.vehicleId || dep.tripId).trim();
    const explicitBus = buses.find(b => this.mapController?.isBusSelected(b, targetId));
    if (explicitBus) {
      return explicitBus;
    }
  }

  if (dep?.busCoords?.lat && dep?.busCoords?.lon) {
    const coordBus = buses.find(b =>
      Math.abs(b.lat - dep.busCoords.lat) < 0.001 &&
      Math.abs(b.lon - dep.busCoords.lon) < 0.001
    );
    if (coordBus) {
      return coordBus;
    }
  }

  if (stopSeq !== null) {
    const wantDir = (dep.direction !== undefined && dep.direction !== null && String(dep.direction) !== '') ? String(dep.direction) : null;
    const upstreamBuses = buses.filter(b => {
      if (wantDir && b.direction !== undefined && b.direction !== null && String(b.direction) !== '' && String(b.direction) !== wantDir) {
        return false;
      }
      const bSeq = Number(b.fromSeq || b.currentStopSeq || 0);
      return bSeq > 0 && bSeq <= stopSeq;
    }).sort((a, b) => {
      const aSeq = Number(a.fromSeq || a.currentStopSeq || 0);
      const bSeq = Number(b.fromSeq || b.currentStopSeq || 0);
      return bSeq - aSeq;
    });

    if (depIndex < upstreamBuses.length) {
      return upstreamBuses[depIndex];
    }
  }

  return null;
}

export function focusBusOnMap(vehicleId, coords = null, stopSeq = null, stopId = null, depIndex = 0) {
  const buses = this.activeLineData?.activeBuses || [];
  let targetBus = null;

  if (this.activeLineData) {
    targetBus = this.resolveBusForDeparture(
      { vehicleId, busCoords: coords },
      stopSeq,
      stopId,
      depIndex
    );
  }

  if (targetBus) {
    vehicleId = targetBus.vehicleId || targetBus.tripId;
    coords = { lat: targetBus.lat, lon: targetBus.lon };
  } else if (!vehicleId && !coords && buses.length > 0) {
    targetBus = buses[0];
    vehicleId = targetBus.vehicleId || targetBus.tripId;
    coords = { lat: targetBus.lat, lon: targetBus.lon };
  }

  const stopModal = document.getElementById('stop-modal-backdrop');
  const modalMgr = TransitUtils?.ModalFocusManager;
  if (stopModal && (stopModal.classList.contains('active') || modalMgr?.isOpen?.(stopModal))) {
    this.closeStopModal();
  }

  if (!vehicleId && !coords) {
    if (stopId && this.allStops) {
      const sObj = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(stopId));
      if (sObj?.lat && sObj?.lon) {
        this.mapController?.focusTargetStop(sObj.lat, sObj.lon);
      }
    } else {
      this.mapController?.fitRouteBounds();
    }
    const mapSection = document.getElementById('map-container') || document.querySelector('.explorer-grid');
    if (mapSection) {
      mapSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
    return;
  }
  this.selectedVehicleId = vehicleId;

  this.mapController?.highlightBus(vehicleId, true, coords);
  this.mapController?.openBusPopup(vehicleId);

  if (vehicleId) {
    const requestedVehicleId = vehicleId;
    fetch(`/api/vehicle/${encodeURIComponent(vehicleId)}/trail`)
      .then(r => r.json())
      .then(res => {
        if (this.selectedVehicleId !== requestedVehicleId || !this.activeLineId) return;
        if (res.success && res.trail && res.trail.length > 1) {
          const lineColor = this.activeLineData?.color || '#38bdf8';
          this.mapController?.renderVehicleTrail(res.trail, lineColor);
        }
      })
      .catch(() => {});
  }

  const mapSection = document.getElementById('map-container') || document.querySelector('.explorer-grid');
  if (mapSection) {
    mapSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }

  if (this.activeLineData) {
    this.renderTelemetryCockpit(this.activeLineData);
  }
}

export function _cancelRailStationRequest() {
  this._railStationSeq = (this._railStationSeq || 0) + 1;
  this._railStationReq?.cancel();
}

export function _createRequest() {
  if (typeof TransitRequest === 'function') {
    return new TransitRequest();
  }
  let generation = 0;
  let controller = null;
  return {
    get controller() { return controller; },
    cancel() { generation++; controller?.abort(); controller = null; },
    async json(url) {
      this.cancel();
      const gen = generation;
      controller = new AbortController();
      const ctrl = controller;
      try {
        const res = await fetch(url, { signal: ctrl.signal });
        if (gen !== generation) {
          const err = new Error('Obsolete request');
          err.name = 'AbortError';
          throw err;
        }
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const body = await res.json();
        if (gen !== generation) {
          const err = new Error('Obsolete request');
          err.name = 'AbortError';
          throw err;
        }
        return body;
      } finally {
        if (controller === ctrl) controller = null;
      }
    },
    dispose() { this.cancel(); }
  };
}

export async function refreshAllData(shouldFitBounds = false, opts = {}) {
  const lId = this.activeLineId;
  const dir = this.activeDirection;
  if (!lId) return;

  const routeKey = `${lId}_${dir}`;
  const savedStopId = this.targetStopsByLine[routeKey] || null;
  const refreshKey = `${lId}|${dir}|${savedStopId ?? ''}`;

  if (opts && opts.background) {
    const hasInFlight = Boolean(this._lineDetailsReq?.controller || this._targetEtaReq?.controller);
    if (hasInFlight && this._inFlightRefreshKey === refreshKey) {
      return;
    }
  }

  this._lineDetailsReq ||= this._createRequest();
  this._targetEtaReq ||= this._createRequest();

  const reqSeq = (this.activeRequestSeq = (this.activeRequestSeq || 0) + 1);
  this._inFlightRefreshKey = refreshKey;

  this.secondsRemaining = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
  this.updateCountdownLabel();

  try {
    const cached = this.lineCache.get(routeKey);
    if (cached && !this.activeLineData) {
      this.activeLineData = cached;
      this.allStops = cached.stops || [];
      this.updateHeaderBrand(cached);
      this.renderLineBanner(cached);
      this.populateSelect('target-stop-select', this.allStops, savedStopId || this.allStops[0]?.id);
    }

    const linePromise = this._lineDetailsReq.json(`/api/line/${encodeURIComponent(lId)}?direction=${dir}`);
    const isRail = Boolean(TransitUtils?.isRailLineId?.(lId));
    let etaPromise;
    if (isRail) {
      this._targetEtaReq.cancel();
      etaPromise = Promise.resolve({ ok: true, data: { success: false } });
    } else {
      const etaUrl = `/api/line/${encodeURIComponent(lId)}/target-eta?direction=${dir}${savedStopId ? `&stopId=${encodeURIComponent(savedStopId)}` : ''}`;
      etaPromise = this._targetEtaReq.json(etaUrl)
        .then(data => ({ ok: true, data }))
        .catch(err => ({ ok: false, err }));
    }

    const lineRes = await linePromise;

    if (reqSeq !== this.activeRequestSeq || this.activeLineId !== lId || this.activeDirection !== dir) {
      return;
    }

    let activeTargetId = null;
    let lData = null;
    if (lineRes && lineRes.success && lineRes.data) {
      lData = lineRes.data;
      this.activeLineData = lData;
      const isBoth = this.activeDirection === 'both' || lData.direction === 'both';

      if (isBoth && lData.allDirections && lData.allDirections.length > 1) {
        const merged = [];
        for (const d of lData.allDirections) {
          for (const s of (d.stops || [])) {
            const last = merged[merged.length - 1];
            if (!last || String(last.id || last.mouteStopId || last.code) !== String(s.id || s.mouteStopId || s.code)) {
              merged.push(s);
            }
          }
        }
        this.allStops = merged.map((s, idx) => ({ ...s, seq: idx + 1 }));
      } else if (isBoth && lData.secondaryStops && lData.secondaryStops.length > 0) {
        const merged = [...(lData.stops || [])];
        for (const s of lData.secondaryStops) {
          const last = merged[merged.length - 1];
          if (!last || String(last.id || last.mouteStopId || last.code) !== String(s.id || s.mouteStopId || s.code)) {
            merged.push(s);
          }
        }
        this.allStops = merged.map((s, idx) => ({ ...s, seq: idx + 1 }));
      } else {
        this.allStops = lData.stops || [];
      }

      this.activeBuses = lData.activeBuses || [];
      this.setLineCache(routeKey, lData);

      const isSavedValid = savedStopId && this.allStops.some(s => String(s.id || s.mouteStopId || s.code) === String(savedStopId));
      activeTargetId = isSavedValid
        ? savedStopId
        : (this.allStops[0]?.id || this.allStops[0]?.mouteStopId || this.allStops[0]?.code || null);

      this.updateHeaderBrand(lData);
      this.renderLineBanner(lData);
      this.renderDisruptionsBanner(lData);

      const lineMeta = this.availableLines.find(l => String(l.id) === String(lId)) || lData;
      this.renderDirectionButtons(lineMeta.directions || lData.directions || [], this.activeDirection);
      this.populateSelect('target-stop-select', lData, activeTargetId);
      this.renderTelemetryCockpit(lData);
      this.renderRouteTimeline(lData, activeTargetId);
      this.renderStopsBrowser(lData, lId);

      this.updateActiveBusesCount(this.activeBuses.length, lData);
      const lineColor = lData.color || '#009485';
      const coords = lData.coords || lData.polyline || lData.allDirections?.[0]?.coords || lData.allDirections?.[0]?.polyline || [];
      const secondaryCoords = isBoth ? (lData.secondaryCoords || lData.allDirections?.[1]?.coords || lData.allDirections?.[1]?.polyline || null) : null;
      const secondaryStops = isBoth ? (lData.secondaryStops || lData.allDirections?.[1]?.stops || null) : null;
      const secondaryColor = isBoth ? (lData.secondaryColor || '#38bdf8') : '#38bdf8';
      const primaryStopsForMap = lData.stops || [];

      this.mapController.renderStops(
        primaryStopsForMap,
        activeTargetId,
        (s) => this.inspectStop(s.id || s.mouteStopId, s.name),
        shouldFitBounds,
        lineColor,
        coords,
        secondaryCoords,
        secondaryStops,
        secondaryColor,
        lId,
        dir,
        lData.geometryEstimated === undefined ? null : { estimated: Boolean(lData.geometryEstimated), source: String(lData.geometrySource || '') }
      );
      this.renderMapDirectionLegend(lData, isBoth, lineColor, secondaryColor);
      this.mapController.updateBusMarkers(
        this.activeBuses,
        lineColor,
        secondaryColor,
        this.selectedVehicleId,
        (bus) => {
          this.selectedVehicleId = bus.tripId || bus.vehicleId;
          this.renderTelemetryCockpit(lData);
          this.mapController?.highlightBus(this.selectedVehicleId, false);
        },
        lId
      );
      this.wakeAnimationLoop();

      this.processPendingSharedFocus(lData);

      if (this._autoPickActiveDirLine === String(lId) && !this.pendingDirection) {
        this._autoPickActiveDirLine = null;
        this.maybeAutoPickActiveDirection(lId, dir, lData, lineMeta);
      }
    }

    const trafficBtn = document.getElementById('btn-map-toggle-traffic');
    if (trafficBtn) {
      const isMataro = !TransitUtils?.isRailLineId?.(lId);
      trafficBtn.hidden = !isMataro;
      if (!isMataro && this.isTrafficVisible) {
        this.isTrafficVisible = false;
        trafficBtn.classList.remove('active');
        this.mapController?.toggleTrafficHeatmap(false);
      }
    }

    const expectedTargetStopId = savedStopId ?? activeTargetId;
    etaPromise.then(etaOutcome => {
      if (!etaOutcome.ok && etaOutcome.err?.name === 'AbortError') return;
      const currentSavedStopId = this.targetStopsByLine[routeKey] || null;
      const currentTargetStopId = currentSavedStopId ?? activeTargetId;
      if (
        reqSeq !== this.activeRequestSeq ||
        this.activeLineId !== lId ||
        this.activeDirection !== dir ||
        String(currentSavedStopId ?? '') !== String(savedStopId ?? '') ||
        String(currentTargetStopId ?? '') !== String(expectedTargetStopId ?? '')
      ) {
        return;
      }
      if (!etaOutcome.ok) {
        console.error('Target ETA async handler error:', etaOutcome.err);
      }
      const etaRes = etaOutcome.ok ? etaOutcome.data : null;
      const lineContext = this.activeLineData || lData;
      if (etaRes && etaRes.success && etaRes.data) {
        const targetStopId = activeTargetId || etaRes.data.targetStop?.id || savedStopId;
        if (targetStopId) {
          this.setTargetEtaCache(`${routeKey}_${targetStopId}`, etaRes.data);
        }
        this.renderTargetCard(etaRes.data, lineContext);
        this.renderTelemetryCockpit(lineContext, etaRes.data);
        this.checkArrivalAlerts(lineContext, activeTargetId);
      } else {
        const fallbackStop = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(activeTargetId)) || this.allStops[0];
        if (fallbackStop) {
          this.renderTargetCard({
            targetStop: fallbackStop,
            nextBus: null,
            upcomingDepartures: [],
            _railPending: Boolean(TransitUtils?.isRailLineId?.(lId))
          }, lineContext);
        }
      }
    }).catch(err => {
      if (err?.name === 'AbortError') return;
      console.error('Target ETA async handler error:', err);
    });

    this.secondsRemaining = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
    this.updateCountdownLabel();
  } catch (err) {
    if (err?.name === 'AbortError') return;
    console.error('Data refresh error:', err);
  }
}

export async function maybeAutoPickActiveDirection(lId, currentDir, lData, lineMeta) {
  const countActive = (buses) => (Array.isArray(buses) ? buses.filter(b => b && !b.stale).length : 0);
  if (countActive(lData?.activeBuses) > 0) return;
  const dirs = (lineMeta?.directions || lData?.directions || [])
    .map(d => (d && d.dirId !== undefined ? String(d.dirId) : null))
    .filter((d, i, arr) => d !== null && d !== 'both' && arr.indexOf(d) === i);
  const others = dirs.filter(d => d !== String(currentDir));
  if (others.length === 0) return;

  const results = await Promise.all(others.map(async (otherDir) => {
    try {
      const res = await fetch(`/api/line/${encodeURIComponent(lId)}?direction=${otherDir}`).then(r => r.json());
      if (res && res.success && res.data) {
        this.setLineCache(`${lId}_${otherDir}`, res.data);
        return { dir: otherDir, count: countActive(res.data.activeBuses) };
      }
    } catch {
      // ignore probe error
    }
    return { dir: otherDir, count: 0 };
  }));

  if (this.activeLineId !== String(lId) || this.activeDirection !== String(currentDir)) return;
  const activeOthers = results.filter(r => r.count > 0);
  if (activeOthers.length === 1) {
    this.switchDirection(activeOthers[0].dir, { auto: true });
  }
}

export const lineStatusMethods = {
  handleNearbyStopsRequest,
  openZonePicker,
  closeZonePicker,
  loadNearbyStops,
  resolveBusForDeparture,
  focusBusOnMap,
  _cancelRailStationRequest,
  _createRequest,
  refreshAllData,
  maybeAutoPickActiveDirection,
  ...lineBannerMethods
};
