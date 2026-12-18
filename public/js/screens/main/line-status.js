/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  handleNearbyStopsRequest(...args) { return window.TransitStopFeatures.handleNearbyStopsRequest.apply(this, args); },

  openZonePicker(...args) { return window.TransitStopFeatures.openZonePicker.apply(this, args); },

  closeZonePicker(...args) { return window.TransitStopFeatures.closeZonePicker.apply(this, args); },

  loadNearbyStops(...args) { return window.TransitStopFeatures.loadNearbyStops.apply(this, args); },

  resolveBusForDeparture(dep, stopSeq = null, stopId = null, depIndex = 0) {
    const buses = this.activeLineData?.activeBuses || [];
    if (buses.length === 0 || !dep) return null;

    // A departure can only be linked to a physical bus if it has active telemetry
    const isLive = Boolean(dep.isRealTime || dep.isEstimated || dep.vehicleId || dep.tripId || dep.busCoords);
    if (!isLive) return null;

    // Resolve stop sequence from stops array if not given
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

    // 1. If explicit vehicleId / tripId is provided on departure:
    if (dep?.vehicleId || dep?.tripId) {
      const targetId = String(dep.vehicleId || dep.tripId).trim();
      const explicitBus = buses.find(b => this.mapController?.isBusSelected(b, targetId));
      if (explicitBus) {
        return explicitBus;
      }
    }

    // 2. If coordinates are provided, find matching bus
    if (dep?.busCoords?.lat && dep?.busCoords?.lon) {
      const coordBus = buses.find(b => 
        Math.abs(b.lat - dep.busCoords.lat) < 0.001 && 
        Math.abs(b.lon - dep.busCoords.lon) < 0.001
      );
      if (coordBus) {
        return coordBus;
      }
    }

    // 3. Find upstream approaching buses strictly ordered by proximity to target stop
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
        return bSeq - aSeq; // Closest upstream bus first
      });

      if (depIndex < upstreamBuses.length) {
        return upstreamBuses[depIndex];
      }
    }

    return null;
  },

  focusBusOnMap(vehicleId, coords = null, stopSeq = null, stopId = null, depIndex = 0) {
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

    // If stop modal is currently open, close it cleanly before moving the viewport
    const stopModal = document.getElementById('stop-modal-backdrop');
    const modalMgr = window.TransitUtils?.ModalFocusManager;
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

    // Highlight marker and zoom/pan to it
    this.mapController?.highlightBus(vehicleId, true, coords);
    this.mapController?.openBusPopup(vehicleId);

    // Fetch and render historical GPS breadcrumb trail for this bus
    if (vehicleId) {
      const requestedVehicleId = vehicleId;
      fetch(`/api/vehicle/${encodeURIComponent(vehicleId)}/trail`)
        .then(r => r.json())
        .then(res => {
          // Discard stale trail responses if user switched vehicle or line meanwhile
          if (this.selectedVehicleId !== requestedVehicleId || !this.activeLineId) return;
          if (res.success && res.trail && res.trail.length > 1) {
            const lineColor = this.activeLineData?.color || '#38bdf8';
            this.mapController?.renderVehicleTrail(res.trail, lineColor);
          }
        })
        .catch(() => {});
    }

    // Scroll viewport to map container smoothly
    const mapSection = document.getElementById('map-container') || document.querySelector('.explorer-grid');
    if (mapSection) {
      mapSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }

    // Refresh telemetry cockpit selection
    if (this.activeLineData) {
      this.renderTelemetryCockpit(this.activeLineData);
    }
  },

  _cancelRailStationRequest() {
    this._railStationSeq = (this._railStationSeq || 0) + 1;
    this._railStationReq?.cancel();
  },

  _createRequest() {
    if (typeof window !== 'undefined' && typeof window.TransitRequest === 'function') {
      return new window.TransitRequest();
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
  },

  async refreshAllData(shouldFitBounds = false, opts = {}) {
    const lId = this.activeLineId;
    const dir = this.activeDirection;
    if (!lId) return;

    const routeKey = `${lId}_${dir}`;
    const savedStopId = this.targetStopsByLine[routeKey] || null;
    const refreshKey = `${lId}|${dir}|${savedStopId ?? ''}`;

    // Background poll ticks skip duplicate work only when an identical
    // line + direction + target stop refresh is already in flight.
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
      // 0. Instant Optimistic Render from in-memory cache if available
      const cached = this.lineCache.get(routeKey);
      if (cached && !this.activeLineData) {
        this.activeLineData = cached;
        this.allStops = cached.stops || [];
        this.updateHeaderBrand(cached);
        this.renderLineBanner(cached);
        this.populateSelect('target-stop-select', this.allStops, savedStopId || this.allStops[0]?.id);
      }

      // 1. Kick off Line details and Target ETA in parallel
      const linePromise = this._lineDetailsReq.json(`/api/line/${encodeURIComponent(lId)}?direction=${dir}`);
      const isRail = Boolean(window.TransitUtils?.isRailLineId?.(lId));
      // Rail lines have no stop ETA yet; their panel is built from the live trains.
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

      // 2. Process Line details immediately (<5ms)
      const lineRes = await linePromise;

      // Guard: Discard stale responses if superseded or user navigated elsewhere
      if (reqSeq !== this.activeRequestSeq || this.activeLineId !== lId || this.activeDirection !== dir) {
        return;
      }

      let activeTargetId = null;
      let lData = null;
      if (lineRes && lineRes.success && lineRes.data) {
        lData = lineRes.data;
        this.activeLineData = lData;
        const isBoth = this.activeDirection === 'both' || lData.direction === 'both';

        // Set this.allStops properly to include all stops for accurate lookups and inspections
        if (isBoth && lData.allDirections && lData.allDirections.length > 1) {
          const merged = [];
          for (const dir of lData.allDirections) {
            for (const s of (dir.stops || [])) {
              const last = merged[merged.length - 1];
              // Avoid inserting duplicate consecutive turnaround stops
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

        // Validate if savedStopId is in current route's stops; if not (or if not set), default to the 1st stop
        const isSavedValid = savedStopId && this.allStops.some(s => String(s.id || s.mouteStopId || s.code) === String(savedStopId));
        activeTargetId = isSavedValid 
          ? savedStopId 
          : (this.allStops[0]?.id || this.allStops[0]?.mouteStopId || this.allStops[0]?.code || null);

        // 1. Update Header, Banner & Directions immediately
        this.updateHeaderBrand(lData);
        this.renderLineBanner(lData);
        this.renderDisruptionsBanner(lData);

        const lineMeta = this.availableLines.find(l => String(l.id) === String(lId)) || lData;
        this.renderDirectionButtons(lineMeta.directions || lData.directions || [], this.activeDirection);
        this.populateSelect('target-stop-select', lData, activeTargetId);
        this.renderTelemetryCockpit(lData);
        this.renderRouteTimeline(lData, activeTargetId);
        this.renderStopsBrowser(lData, lId);

        // 2. Render Map Route & Bus Markers immediately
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

        // 2.1 Process pending shared link focus (bus, stop, or search query)
        this.processPendingSharedFocus(lData);

        // 2.2 When opening a line without an explicit direction, if the default
        // direction currently has no active transport, check if another single
        // direction is the only one with active transport and switch to it.
        if (this._autoPickActiveDirLine === String(lId) && !this.pendingDirection) {
          this._autoPickActiveDirLine = null;
          this.maybeAutoPickActiveDirection(lId, dir, lData, lineMeta);
        }
      }

      // Traffic segments are only measured for Mataró Bus lines.
      const trafficBtn = document.getElementById('btn-map-toggle-traffic');
      if (trafficBtn) {
        const isMataro = !window.TransitUtils?.isRailLineId?.(lId);
        trafficBtn.hidden = !isMataro;
        if (!isMataro && this.isTrafficVisible) {
          this.isTrafficVisible = false;
          trafficBtn.classList.remove('active');
          this.mapController?.toggleTrafficHeatmap(false);
        }
      }

      // 3. Asynchronously handle Target Stop ETA without delaying map transition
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
          // Fallback if target-eta returned unready or error
          const fallbackStop = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(activeTargetId)) || this.allStops[0];
          if (fallbackStop) {
            this.renderTargetCard({
              targetStop: fallbackStop,
              nextBus: null,
              upcomingDepartures: [],
              _railPending: Boolean(window.TransitUtils?.isRailLineId?.(lId))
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
  });
})();
