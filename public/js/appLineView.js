// Arribo! — Active-line view, telemetry, timeline, stops browser, thermometer, schedule & alarms (lazy-loaded)
(function () {
  'use strict';
  if (typeof TransitApp === 'undefined') return;

  Object.assign(TransitApp.prototype, {
  _lineViewModuleLoaded: true,

  ensureViewModeControlsExist() {
    // Ensure Stops Card Header Pills exist
    const headerRow = document.querySelector('.stops-card-header-row');
    if (headerRow && !document.getElementById('stops-view-mode-pills')) {
      const pillsDiv = document.createElement('div');
      pillsDiv.className = 'stops-view-mode-pills';
      pillsDiv.id = 'stops-view-mode-pills';
      pillsDiv.setAttribute('role', 'tablist');
      pillsDiv.setAttribute('aria-label', 'Mode de visualització de parades');
      pillsDiv.innerHTML = `
        <button type="button" class="btn-map-control btn-stops-view-mode ${this.stopsViewMode === 'schematic' ? 'active' : ''}" id="btn-stops-mode-schematic" data-mode="schematic" role="tab" aria-selected="${this.stopsViewMode === 'schematic'}" title="Veure termòmetre esquemàtic estil metro amb posició de busos en viu">
          <span>🚇 Termòmetre</span>
        </button>
        <button type="button" class="btn-map-control btn-stops-view-mode ${this.stopsViewMode === 'list' ? 'active' : ''}" id="btn-stops-mode-list" data-mode="list" role="tab" aria-selected="${this.stopsViewMode === 'list'}" title="Veure llista detallada de parades">
          <span>📋 Llista</span>
        </button>
      `;
      pillsDiv.addEventListener('click', (e) => {
        const btn = e.target.closest('.btn-stops-view-mode');
        if (!btn) return;
        e.preventDefault();
        const mode = btn.getAttribute('data-mode') || 'schematic';
        this.setStopsViewMode(mode);
      });
      const dirPills = document.getElementById('stops-card-dir-pills');
      if (dirPills) {
        headerRow.insertBefore(pillsDiv, dirPills);
      } else {
        headerRow.appendChild(pillsDiv);
      }
    }

    // 3. Ensure Stops Schematic Scroll container exists
    const browserCard = document.querySelector('.stops-browser-card');
    if (browserCard && !document.getElementById('stops-schematic-scroll')) {
      const schematicDiv = document.createElement('div');
      schematicDiv.className = 'stops-schematic-scroll';
      schematicDiv.id = 'stops-schematic-scroll';
      schematicDiv.style.display = this.stopsViewMode === 'schematic' ? 'block' : 'none';
      browserCard.appendChild(schematicDiv);
    }
  },


  showActiveLineView() {
    this.ensureViewModeControlsExist();
    const landingView = document.getElementById('view-landing');
    const activeLineView = document.getElementById('view-active-line');

    if (landingView) {
      landingView.classList.remove('active');
      landingView.removeAttribute('style');
    }
    if (activeLineView) {
      activeLineView.classList.add('active');
      activeLineView.removeAttribute('style');
    }

    // The landing map is now off-screen; stop its poll and drop it out of the
    // animation loop so only the single-line map is doing per-frame work.
    this.pauseNetworkMap();

    if (this.mapController) {
      this.mapController.invalidateSize();
      setTimeout(() => {
        this.mapController?.invalidateSize();
        this.mapController?.fitRouteBounds();
      }, 100);
      setTimeout(() => {
        this.mapController?.invalidateSize();
        this.mapController?.fitRouteBounds();
      }, 350);
    }
  },


  switchLine(lineId, direction = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this.activeLineId = String(lineId);
    this.selectedVehicleId = null;
    this._scheduleData = null;
    this._scheduleStopId = '';
    this._scheduleDayType = null;
    this._scheduleDir = null;
    this.mapController?.clearVehicleTrail();

    const lineObj = this.railCatalogLine(lineId) || this.availableLines.find(l => 
      String(l.id).toLowerCase() === String(lineId).toLowerCase() || 
      String(l.code).toLowerCase() === String(lineId).toLowerCase()
    );
    if (direction !== null) {
      this.activeDirection = String(direction);
      this._autoPickActiveDirLine = null;
    } else if (lineObj?.directions?.length > 0) {
      this.activeDirection = String(lineObj.directions[0].dirId !== undefined ? lineObj.directions[0].dirId : '0');
      this._autoPickActiveDirLine = String(lineId);
    } else {
      this.activeDirection = '0';
      this._autoPickActiveDirLine = String(lineId);
    }

    const hash = `#l${this.activeLineId}`;
    if (window.location.hash !== hash) {
      window.history.pushState(null, '', hash);
    }

    this.showActiveLineView();
    this.updateActiveLineFavButton();
    this.syncSchedulePlacement();
    if (!this.isMapWidthExpanded() || this.stopsViewMode === 'schedule') {
      this.loadLineSchedule();
    }

    // Instant optimistic render if line header info exists
    if (lineObj) {
      this.updateHeaderBrand(lineObj);
      this.renderLineBanner(lineObj);
      this.renderDirectionButtons(lineObj.directions || [], this.activeDirection);
    }

    const routeKey = `${this.activeLineId}_${this.activeDirection}`;
    const cached = this.lineCache.get(routeKey);
    let activeTargetId = null;
    if (cached) {
      this.activeLineData = cached;
      this.allStops = cached.stops || [];
      const savedStopId = this.targetStopsByLine[routeKey] || null;
      activeTargetId = savedStopId || this.allStops[0]?.id || null;
      this.populateSelect('target-stop-select', this.allStops, activeTargetId);
      this.renderRouteTimeline(cached, activeTargetId);
      this.renderStopsBrowser(cached, this.activeLineId);
    } else {
      this.mapController?.clearAll();
      this.activeLineData = null;
    }

    // Instant SWR Target Card render from client cache if available (<0ms)
    const etaCacheKey = activeTargetId ? `${routeKey}_${activeTargetId}` : null;
    const cachedEta = etaCacheKey ? this.targetEtaCache.get(etaCacheKey) : null;
    if (cachedEta && (Date.now() - cachedEta.ts < this.TARGET_ETA_TTL_MS)) {
      this.renderTargetCard(cachedEta.data, cached || lineObj);
    } else {
      const activeStop = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(activeTargetId)) || this.allStops[0];
      const stopName = activeStop?.name || t('stop.selected');
      const stopCode = activeStop?.code || activeStop?.id || '...';
      const activeDirObj = (lineObj?.directions || []).find(d => String(d.dirId ?? d.id) === String(this.activeDirection)) || lineObj?.directions?.[0];
      const destName = activeDirObj?.name || lineObj?.name || t('common.destination');
      this.renderTargetCardLoading(cached || lineObj, stopName, stopCode, destName);
    }

    this.secondsRemaining = this.pollInterval;
    this.updateCountdownLabel();
    this.refreshAllData(true);
    // Restart the glider animation loop: it self-suspends on the Landing view,
    // so navigating Landing -> Line needs an idempotent kick (cancels any prior rAF).
    this.startAnimationLoop();
    window.scrollTo({ top: 0, behavior: 'smooth' });
  },

  switchDirection(dirId, opts = {}) {
    if (!dirId || dirId === this.activeDirection) return;
    if (this.activeDirection !== 'both') {
      this._lastSingleDir = this.activeDirection;
    }
    if (!opts.auto) {
      this._autoPickActiveDirLine = null;
    }
    this.activeDirection = String(dirId);
    if (this.activeDirection !== 'both') {
      this._scheduleDir = this.activeDirection;
      if (this._scheduleData) {
        this._scheduleStopId = '';
        this.renderLineSchedule();
      }
    }
    this.selectedVehicleId = null;
    this.mapController?.clearVehicleTrail();

    // 1. Immediately toggle active and loading classes on all direction buttons & tabs (0ms response)
    const dirButtons = document.querySelectorAll('.btn-direction, .btn-stops-dir-tab');
    dirButtons.forEach(btn => {
      const bDir = btn.getAttribute('data-dir-id') || btn.getAttribute('data-direction');
      const isMatch = String(bDir) === String(dirId);
      btn.classList.toggle('active', isMatch);
      if (isMatch) {
        btn.classList.add('loading');
      } else {
        btn.classList.remove('loading');
      }
    });

    // 2. Instant Optimistic Render from cached route data if available
    const lId = this.activeLineId;
    const routeKey = `${lId}_${this.activeDirection}`;
    const cached = this.lineCache.get(routeKey);
    if (cached) {
      this.activeLineData = cached;
      const isBoth = this.activeDirection === 'both' || cached.direction === 'both';
      if (isBoth && cached.allDirections && cached.allDirections.length > 1) {
        const merged = [];
        for (const dir of cached.allDirections) {
          for (const s of (dir.stops || [])) {
            const last = merged[merged.length - 1];
            if (!last || String(last.id || last.mouteStopId || last.code) !== String(s.id || s.mouteStopId || s.code)) {
              merged.push(s);
            }
          }
        }
        this.allStops = merged.map((s, idx) => ({ ...s, seq: idx + 1 }));
      } else {
        this.allStops = cached.stops || [];
      }

      const savedStopId = this.targetStopsByLine[routeKey] || null;
      const isSavedValid = savedStopId && this.allStops.some(s => String(s.id || s.mouteStopId || s.code) === String(savedStopId));
      const activeTargetId = isSavedValid ? savedStopId : (this.allStops[0]?.id || this.allStops[0]?.mouteStopId || this.allStops[0]?.code || null);

      this.updateHeaderBrand(cached);
      this.renderLineBanner(cached);
      this.populateSelect('target-stop-select', cached, activeTargetId);
      this.renderRouteTimeline(cached, activeTargetId);
      this.renderStopsBrowser(cached, lId);

      const lineColor = cached.color || '#009485';
      const coords = cached.coords || cached.polyline || cached.allDirections?.[0]?.coords || cached.allDirections?.[0]?.polyline || [];
      const secondaryCoords = isBoth ? (cached.secondaryCoords || cached.allDirections?.[1]?.coords || cached.allDirections?.[1]?.polyline || null) : null;
      const secondaryStops = isBoth ? (cached.secondaryStops || cached.allDirections?.[1]?.stops || null) : null;
      const secondaryColor = isBoth ? (cached.secondaryColor || '#38bdf8') : '#38bdf8';

      this.mapController.renderStops(
        cached.stops || [],
        activeTargetId,
        (s) => this.inspectStop(s.id || s.mouteStopId, s.name),
        true,
        lineColor,
        coords,
        secondaryCoords,
        secondaryStops,
        secondaryColor,
        lId,
        this.activeDirection,
        cached.geometryEstimated === undefined ? null : { estimated: Boolean(cached.geometryEstimated), source: String(cached.geometrySource || '') }
      );
      this.renderMapDirectionLegend(cached, isBoth, lineColor, secondaryColor);
    } else if (this.activeLineData) {
      const etaMins = document.getElementById('target-countdown');
      if (etaMins) {
        etaMins.innerHTML = '<span class="loading-spinner-inline" style="width:22px; height:22px; border-width:3px; margin-right:6px;"></span>';
      }
    }

    // 3. Fetch fresh data
    this.refreshAllData(true).finally(() => {
      document.querySelectorAll('.btn-direction.loading, .btn-stops-dir-tab.loading').forEach(b => b.classList.remove('loading'));
    });
  },

  renderMapDirectionLegend(lData, isBoth, primaryColor, secondaryColor) {
    const legend = document.getElementById('map-direction-legend');
    if (!legend) return;
    const dirs = (lData?.allDirections && lData.allDirections.length >= 2)
      ? lData.allDirections
      : (lData?.directions || []);
    const hasTwoDirs = dirs.length >= 2 || Boolean(lData?.secondaryStops?.length || lData?.secondaryCoords?.length);
    if (!isBoth || !hasTwoDirs) {
      legend.hidden = true;
      legend.replaceChildren();
      return;
    }

    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    legend.hidden = false;
    legend.replaceChildren();

    const labelEl = document.createElement('span');
    labelEl.className = 'map-dir-legend-label';
    labelEl.textContent = t('map.dirLegendLabel');
    legend.appendChild(labelEl);

    const items = [
      {
        name: dirs[0]?.name || t('app.dirN', { id: 1 }),
        color: primaryColor || 'var(--c10-primary)'
      },
      {
        name: dirs[1]?.name || t('app.dirN', { id: 2 }),
        color: secondaryColor || 'var(--brand)'
      }
    ];

    for (const item of items) {
      const chip = document.createElement('span');
      chip.className = 'map-dir-legend-item';
      const dot = document.createElement('span');
      dot.className = 'map-dir-legend-dot';
      dot.setAttribute('aria-hidden', 'true');
      dot.style.setProperty('--dir-dot-color', item.color);
      const text = document.createElement('span');
      text.textContent = item.name;
      chip.appendChild(dot);
      chip.appendChild(text);
      legend.appendChild(chip);
    }
  },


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

    // If stop modal is currently open, close it cleanly
    const stopModal = document.getElementById('stop-modal-backdrop');
    if (stopModal && stopModal.classList.contains('active')) {
      stopModal.classList.remove('active');
    }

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

  // ==========================================
  // 2. DATA REFRESH ENGINE (POLYMORPHIC)
  // ==========================================


  async refreshAllData(shouldFitBounds = false) {
    if (this._isRefreshingData) return;
    this._isRefreshingData = true;
    this.secondsRemaining = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
    this.updateCountdownLabel();
    try {
      if (!this.mapController && typeof this.ensureLineMap === 'function') {
        await this.ensureLineMap();
      }
      ++this.activeRequestSeq;
      const lId = this.activeLineId;
      const dir = this.activeDirection;
      if (!lId) return;

      const routeKey = `${lId}_${dir}`;
      const savedStopId = this.targetStopsByLine[routeKey] || null;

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
      const linePromise = fetch(`/api/line/${lId}?direction=${dir}`).then(r => r.json()).catch(() => ({ success: false }));
      // Rail lines have no stop ETA yet; their panel is built from the live trains.
      const etaPromise = window.TransitUtils?.isRailLineId?.(lId)
        ? Promise.resolve({ success: false })
        : fetch(`/api/line/${lId}/target-eta?direction=${dir}${savedStopId ? `&stopId=${savedStopId}` : ''}`).then(r => r.json()).catch(() => ({ success: false }));

      // 2. Process Line details immediately (<5ms)
      const lineRes = await linePromise;

      // Guard: Discard stale responses only if user navigated to a different line or direction
      if (this.activeLineId !== lId || this.activeDirection !== dir) {
        return;
      }

      let activeTargetId = null;
      let lData = null;
      if (lineRes.success && lineRes.data) {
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
      etaPromise.then(etaRes => {
        if (this.activeLineId !== lId || this.activeDirection !== dir) return;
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
        console.error('Target ETA async handler error:', err);
      });

      this.secondsRemaining = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
      this.updateCountdownLabel();
    } catch (err) {
      console.error('Data refresh error:', err);
    } finally {
      this._isRefreshingData = false;
    }
  },

  updateHeaderBrand(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const code = lData.code || lData.id || 'C-10';
    const mapTitle = document.getElementById('map-line-title');
    if (mapTitle) {
      mapTitle.textContent = t('map.lineTitle', { code });
    }
  },

  renderLineBanner(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const badge = document.getElementById('active-line-badge');
    const city = document.getElementById('active-line-city-name');
    const title = document.getElementById('active-line-title');

    const code = lData.code || lData.id || 'C-10';
    const color = lData.color || '#009485';
    const calTag = lData.calendarInfo?.calendarTag || lData.serviceStatus?.calendarTag || '';

    if (badge) {
      badge.textContent = code;
      badge.style.background = color;
      badge.style.color = this.getContrastColor(color);
    }

    if (city) {
      const agencyName = lData.agency || t('banner.agency');
      const text = calTag ? `${agencyName} • 📅 ${calTag}` : agencyName;
      if (lData.operatorWebsite) {
        city.innerHTML = `${this.esc(text)} • <a href="${this.safeUrl(lData.operatorWebsite)}" target="_blank" rel="noopener noreferrer" class="line-website-link" style="color:var(--brand-primary, #38bdf8); text-decoration:underline; font-weight:600; cursor:pointer;" title="${this.esc(t('banner.pdfTitle'))}">${this.esc(t('banner.pdfLink'))}</a>`;
      } else {
        city.textContent = text;
      }
    }

    if (title) {
      const name = lData.name || '';
      if (!name || name.toLowerCase() === code.toLowerCase()) {
        title.textContent = code;
      } else if (name.toLowerCase().startsWith(code.toLowerCase())) {
        title.textContent = name;
      } else {
        title.textContent = `${code} — ${name}`;
      }
    }

    // Render 24h Delay & Reliability Telemetry Metric
    this.renderLineDelayStats(lData);
  },

  async renderLineDelayStats(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const pillEl = document.getElementById('line-stat-pill');
    const delayValEl = document.getElementById('line-stat-delay-val');
    const avgValEl = document.getElementById('line-stat-avg-val');
    const statsContainer = document.getElementById('line-selector-stats');
    if (!delayValEl) return;

    if (statsContainer) {
      statsContainer._currentLineQuery = lData?.code || lData?.id || this.activeLineId || '';
      statsContainer._currentAgencyId = lData?.agencyId || '';
      if (!statsContainer._boundClick) {
        statsContainer._boundClick = true;
        statsContainer.addEventListener('click', () => {
          this.openJournalismModal(24, statsContainer._currentLineQuery, statsContainer._currentAgencyId);
        });
        statsContainer.addEventListener('keydown', (e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            this.openJournalismModal(24, statsContainer._currentLineQuery, statsContainer._currentAgencyId);
          }
        });
      }
    }

    let stats = lData?.delayStats || null;
    // A rail catalog entry's id is its bare code ("L6"), which is Mataró's L6:
    // address it by its lineRef.
    const lId = lData?.lineRef || lData?.id || lData?.code || this.activeLineId;
    if (!lId) return;

    if (!stats) {
      this._lineStatsCache = this._lineStatsCache || new Map();
      const cacheKey = String(lId).toLowerCase();
      const cached = this._lineStatsCache.get(cacheKey);
      if (cached && (Date.now() - cached.at) < 5 * 60 * 1000) {
        stats = cached.stats;
      } else {
        try {
          const res = await fetch(`/api/line/${encodeURIComponent(lId)}/stats`).then(r => r.json());
          // Discard stale response if the user switched lines while fetching
          if (String(this.activeLineId || '').toLowerCase() !== cacheKey) return;
          stats = (res.success && res.stats) ? res.stats : null;
          this._lineStatsCache.set(cacheKey, { at: Date.now(), stats });
        } catch {
          // Silently continue
        }
      }
    }

    // A share of a handful of stop visits is noise, and no data is not 0 %:
    // below LINE_STATS_MIN_VISITS the page says "--" rather than "0%".
    const LINE_STATS_MIN_VISITS = 20;
    const visits = stats ? Number(stats.totalVisits ?? stats.totalSamples ?? 0) || 0 : 0;
    const enough = visits >= LINE_STATS_MIN_VISITS;
    const latePct = enough && typeof stats.latePct === 'number' ? stats.latePct : null;
    const avgDelay = enough && typeof stats.avgDelayMins === 'number' ? `${stats.avgDelayMins} min` : '-- min';

    delayValEl.textContent = latePct === null ? '--' : `${latePct}%`;
    if (avgValEl) avgValEl.textContent = avgDelay;

    if (pillEl) {
      pillEl.classList.remove('moderate', 'severe');
      pillEl.title = enough ? '' : t('banner.lowData', { n: visits });
      if (latePct !== null && latePct > 25) {
        pillEl.classList.add('severe');
      } else if (latePct !== null && latePct > 10) {
        pillEl.classList.add('moderate');
      }
    }
  },

  /**
   * HTML-escapes an upstream/user-derived string so it can never break out of
   * its element context when interpolated into innerHTML templates.
   */
  // The platform chip of a rail departure: the timetable's or the live
  // one, a change marked as such, and Renfe's usual platform (before the
  // train announces one) labelled "habitual" so it is never read as confirmed.

  renderDisruptionsBanner(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const banner = document.getElementById('route-disruption-banner');
    const titleEl = document.getElementById('disruption-banner-title');
    const descEl = document.getElementById('disruption-banner-desc');
    const chipCount = document.getElementById('incidents-count-text');

    // A train line shows its operator's GTFS-RT service alerts (railAlerts
    // from /api/line/<agency>:<code>), in the operator's own words.
    if (window.TransitUtils?.isRailLineId?.(this.activeLineId)) {
      this.renderRailAlertsBanner(lData, { banner, titleEl, descEl, chipCount, t });
      return;
    }

    const lId = String(lData.lineId || lData.id || this.activeLineId || '');
    const disruptions = (lData.disruptions || []).filter(d =>
      this.isDisruptionActive(d) &&
      d.severity === 'warning' && (
        (Array.isArray(d.linesAffected) && d.linesAffected.includes(lId)) ||
        (!d.linesAffected || d.linesAffected.length === 0)
      )
    );

    if (chipCount) {
      chipCount.textContent = disruptions.length > 0
        ? t(disruptions.length === 1 ? 'banner.noticesOne' : 'banner.noticesMany', { n: disruptions.length })
        : t('banner.notices');
    }

    if (!banner || !titleEl || !descEl) return;

    if (disruptions.length > 0) {
      const wasVisible = banner.style.display === 'flex';
      const d = disruptions[0];
      titleEl.textContent = t('banner.alert', { title: this.decodeHtml(d.title) });
      descEl.textContent = this.decodeHtml(d.description || d.affectedStops || t('banner.defaultDesc'));

      const btn = document.getElementById('btn-view-disruption-details');
      if (btn) {
        btn.textContent = t('banner.details');
        btn.onclick = (e) => {
          e.preventDefault();
          this.openDisruptionsModal();
        };
      }
      banner.style.display = 'flex';
      const announcement = [titleEl.textContent, descEl.textContent].filter(Boolean).join('. ');
      if (!wasVisible || this._lastDisruptionAnnouncement !== announcement) {
        this._lastDisruptionAnnouncement = announcement;
        window.TransitUtils?.announceStatus?.(announcement, 'assertive');
      }
    } else {
      banner.style.display = 'none';
      this._lastDisruptionAnnouncement = null;
    }
  },

  /**
   * The disruption banner on a train line: the first active alert, and a
   * button that lists them all inside the banner. Text is the operator's,
   * marked with its language when it is not the visitor's.
   */
  renderRailAlertsBanner(lData, { banner, titleEl, descEl, chipCount, t }) {
    const alerts = Array.isArray(lData?.railAlerts) ? lData.railAlerts : [];
    if (chipCount) {
      chipCount.textContent = alerts.length > 0
        ? t(alerts.length === 1 ? 'banner.noticesOne' : 'banner.noticesMany', { n: alerts.length })
        : t('banner.notices');
    }
    if (!banner || !titleEl || !descEl) return;
    let drawer = document.getElementById('rail-alerts-drawer');
    if (alerts.length === 0) {
      banner.style.display = 'none';
      banner.classList.remove('is-expanded');
      drawer?.remove();
      this._lastDisruptionAnnouncement = null;
      return;
    }
    const wasVisible = banner.style.display === 'flex';
    const lang = window.ArriboI18n?.lang || 'ca';
    const firstSentence = (s) => {
      const m = String(s || '').match(/^(.{20,140}?[.!?])(\s|$)/);
      return m ? m[1] : String(s || '').slice(0, 140);
    };
    const titleOf = (a) => a.header || firstSentence(a.description) || t('banner.defaultDesc');
    const langTag = (a) => (a.lang && a.lang !== lang ? ` [${String(a.lang).toUpperCase()}]` : '');
    const stopsOf = (a) => (Array.isArray(a.stops) && a.stops.length ? t('railAlert.stations', { names: a.stops.map(s => s.name).join(', ') }) : '');
    const extraDescOf = (a) => {
      const desc = String(a.description || '').trim();
      const hdr = String(a.header || '').trim();
      if (!desc) return '';
      if (hdr && hdr.toLowerCase().includes(desc.toLowerCase())) return '';
      if (!hdr && titleOf(a).toLowerCase() === desc.toLowerCase()) return '';
      return desc;
    };
    // The link comes from the operator's feed: web links only.
    const safeUrl = (u) => /^https?:\/\//i.test(String(u || ''));
    const first = alerts[0];
    titleEl.textContent = t('banner.alert', { title: titleOf(first) }) + langTag(first);
    descEl.textContent = [extraDescOf(first), stopsOf(first)].filter(Boolean).join(' · ');

    const contentEl = banner.querySelector('.disruption-banner-content');
    const wasOpen = Boolean(drawer && drawer.classList.contains('is-open'));
    if (!drawer && contentEl) {
      drawer = document.createElement('div');
      drawer.id = 'rail-alerts-drawer';
      drawer.className = 'rail-alerts-drawer';
      drawer.innerHTML = '<div class="rail-alerts-drawer-inner"><ul id="rail-alerts-list" class="rail-alerts-list"></ul></div>';
      contentEl.appendChild(drawer);
    }
    const list = drawer?.querySelector('#rail-alerts-list');
    if (list) {
      list.innerHTML = alerts.map(a => {
        const extra = extraDescOf(a);
        const stops = stopsOf(a);
        return `<li><strong>${this.esc(titleOf(a))}${this.esc(langTag(a))}</strong>${extra ? `<p>${this.esc(extra)}</p>` : ''}${stops ? `<p class="rail-alerts-stops">${this.esc(stops)}</p>` : ''}${safeUrl(a.url) ? `<a class="rail-alerts-link" href="${this.esc(a.url)}" target="_blank" rel="noopener noreferrer">${this.esc(t('railAlert.more'))}<span aria-hidden="true">↗</span></a>` : ''}</li>`;
      }).join('');
    }
    if (drawer) {
      drawer.classList.toggle('is-open', wasOpen);
      drawer.setAttribute('aria-hidden', wasOpen ? 'false' : 'true');
    }
    banner.classList.toggle('is-expanded', wasOpen);

    const btn = document.getElementById('btn-view-disruption-details');
    if (btn) {
      btn.hidden = false;
      const btnLabel = alerts.length > 1 ? t('railAlert.showAll', { n: alerts.length }) : t('banner.details');
      btn.innerHTML = `<span>${this.esc(btnLabel)}</span><svg class="disruption-banner-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg>`;
      btn.setAttribute('aria-expanded', wasOpen ? 'true' : 'false');
      btn.setAttribute('aria-controls', 'rail-alerts-drawer');
      btn.onclick = (e) => {
        e.preventDefault();
        const curDrawer = document.getElementById('rail-alerts-drawer');
        if (!curDrawer) return;
        const nextOpen = !curDrawer.classList.contains('is-open');
        curDrawer.classList.toggle('is-open', nextOpen);
        curDrawer.setAttribute('aria-hidden', nextOpen ? 'false' : 'true');
        banner.classList.toggle('is-expanded', nextOpen);
        btn.setAttribute('aria-expanded', nextOpen ? 'true' : 'false');
      };
    }
    banner.style.display = 'flex';
    const announcement = [titleEl.textContent, descEl.textContent].filter(Boolean).join('. ');
    if (!wasVisible || this._lastDisruptionAnnouncement !== announcement) {
      this._lastDisruptionAnnouncement = announcement;
      window.TransitUtils?.announceStatus?.(announcement, 'assertive');
    }
  },

  async maybeAutoPickActiveDirection(lId, currentDir, lData, lineMeta) {
    const countActive = (buses) => (Array.isArray(buses) ? buses.filter(b => b && !b.stale).length : 0);
    if (countActive(lData?.activeBuses) > 0) return;
    const dirs = (lineMeta?.directions || lData?.directions || [])
      .map(d => (d && d.dirId !== undefined ? String(d.dirId) : null))
      .filter((d, i, arr) => d !== null && d !== 'both' && arr.indexOf(d) === i);
    const others = dirs.filter(d => d !== String(currentDir));
    if (others.length === 0) return;

    const results = await Promise.all(others.map(async (otherDir) => {
      try {
        const res = await fetch(`/api/line/${lId}?direction=${otherDir}`).then(r => r.json());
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
  },


  renderRailPanel(lData) {
    // A bus line of the catalog uses its operator's wording first (".amb": no
    // positions at all, predicted times only), then the ".bus" wording
    // (Moventis: buses estimated from stop predictions), then the trains'.
    const busLine = lData?.mode === 'Bus';
    const opKey = String(lData?.agencyId || '');
    const t = (k, v) => {
      const i18n = window.ArriboI18n;
      if (!i18n) return k;
      if (busLine && opKey) {
        const ok = `${k}.${opKey}`;
        const r = i18n.t(ok, v);
        if (r !== ok) return r;
      }
      if (busLine) {
        const bk = `${k}.bus`;
        const r = i18n.t(bk, v);
        if (r !== bk) return r;
      }
      return i18n.t(k, v);
    };
    const rail = window.TransitUtils?.isRailLineId?.(this.activeLineId);
    const title = document.getElementById('departures-card-title');
    const telemetry = document.getElementById('telemetry-card');
    if (telemetry) telemetry.hidden = Boolean(rail);
    if (title) title.textContent = rail ? t('rail.trainsNow') : t('dep.nextTitle');
    const corridorSub = document.getElementById('corridor-subtitle-text');
    if (corridorSub) {
      corridorSub.textContent = rail
        ? t('timeline.subtitleRail', { approx: lData?.geometryEstimated ? t('timeline.approxTrace') : '' })
        : t('timeline.subtitleBus');
    }
    if (!rail) return;
    this.renderUpstreamOutageBanner(false);

    const esc = (v) => this.esc(v);
    const trains = (Array.isArray(lData?.activeBuses) ? lData.activeBuses : []).filter(b => b && !b.isGhostVehicle);
    const n = trains.length;
    const staleN = Number(lData?.railData?.staleTrains) || 0;
    const etaBigEl = document.getElementById('eta-big-display');
    const etaClockEl = document.getElementById('eta-clock-display');
    const etaPillEl = document.getElementById('eta-status-pill');
    const etaStatusText = document.getElementById('eta-status-text');
    const destEl = document.getElementById('next-bus-dest');
    const badge = document.getElementById('dep-count-badge');
    const container = document.getElementById('departures-list-container');

    // The trains on the line now, kept under the station's departures.
    const chipFor = (b) => {
      const cls = b.delayStatus === 'delayed' ? (Number(b.delayMins) > 15 ? 'chip-severe' : 'chip-late')
        : (b.delayStatus === 'on_time' ? 'chip-on-time' : (b.delayStatus === 'early' ? 'chip-on-time' : 'chip-neutral chip-plain'));
      return `<span class="chip ${cls}">${esc(b.delayBadgeText || t('rail.noDelay'))}</span>`;
    };
    const ageText = (s) => (Number.isFinite(Number(s)) ? (Number(s) < 60 ? t('rail.ageSec', { n: Math.round(s) }) : t('rail.ageMin', { n: Math.round(s / 60) })) : t('rail.ageUnknown'));
    const ta = lData?.turnaround || null;
    const turnaroundHtml = (n === 0 && ta)
      ? `<div class="rail-turnaround-hint" role="status"><div class="rail-train-main"><strong>↩ ${esc(t('rail.turnaroundTitle'))}</strong><span class="rail-train-sub">${esc(t('rail.turnaroundSub', { dest: ta.fromDestination || '--', terminus: ta.terminusName || '--', mins: ta.etaMinutes ?? 0, time: ta.etaTime || '--' }))}</span></div><span class="chip chip-neutral chip-plain">${esc(t('rail.turnaroundChip', { mins: ta.etaMinutes ?? 0 }))}</span></div>`
      : '';
    const trainsHtml = () => `<h4 class="rail-section-title">${esc(t('rail.trainsOnLine', { n }))}</h4>` + (n === 0
      ? `<p class="rail-departures-note">${esc(t('rail.listNone') + (staleN > 0 ? t(staleN === 1 ? 'rail.staleOne' : 'rail.staleMany', { n: staleN }) : ''))}</p>${turnaroundHtml}`
      : trains.map(b => `
      <div class="rail-train-row">
        <div class="rail-train-main">
          <strong>${esc(b.toStop ? t(b.currentStatus === 'STOPPED_AT' ? 'rail.at' : 'rail.toward', { name: b.toStop }) : t('rail.noStation'))}${b.platform ? esc(` · ${t('dep.platform', { n: b.platform })}`) : ''}</strong>
          <span class="rail-train-sub">${esc(b.destination ? t('rail.dest', { name: b.destination }) : '')}${b.destination ? ' · ' : ''}${esc(t('rail.position', { age: ageText(b.ageSec) }))}${b.delaySource === 'timetable' ? esc(` · ${t('rail.delayTimetable')}`) : ''}</span>
        </div>
        ${chipFor(b)}
      </div>`).join('')) + (lData?.railData?.attribution ? `<p class="rail-departures-note">${esc(lData.railData.attribution)}</p>` : '');

    // The station the visitor picked: its next departures in this direction,
    // as the bus view shows the chosen stop's arrivals.
    const stop = this.currentTargetStop || {};
    const stopId = stop.id || stop.code || null;
    const dir = String(this.activeDirection) === 'both' ? 'both' : String(this.activeDirection ?? '0');
    const key = `${this.activeLineId}|${stopId}|${dir}`;
    const draw = (deps, failed) => {
      // The next train that actually runs: a cancelled one stays in the list, marked.
      const next = Array.isArray(deps) ? (deps.find(d => !d.isCancelled) || null) : null;
      if (title) title.textContent = stop.name ? t('rail.departuresAt', { name: stop.name }) : t('rail.trainsNow');
      if (etaBigEl) {
        etaBigEl.classList.toggle('is-empty-state', !next);
        etaBigEl.textContent = next ? (Number(next.minutesAway) <= 0 ? t('common.now') : `${next.minutesAway} min`) : (failed ? '--' : t('rail.noDepartures'));
      }
      if (etaClockEl) {
        if (next) {
          etaClockEl.textContent = t('rail.nextAt', { time: next.departureTime, dest: next.destination || '--' }) + (next.scheduledTime && next.scheduledTime !== next.departureTime ? ` · ${t('dep.officialBracket', { time: next.scheduledTime }).trim()}` : '');
        } else {
          etaClockEl.innerHTML = `<span class="eta-notice-callout"><span class="eta-notice-icon" aria-hidden="true">!</span><span>${esc(failed ? t('rail.departuresError') : t('rail.noDeparturesHint'))}</span></span>`;
        }
      }
      if (etaPillEl && etaStatusText) {
        // Live only with the operator's forecast; estimated if propagated from an upstream live bus; else timetable, or a discarded delay.
        const live = Boolean(next?.isRealTime);
        const est = Boolean(!live && next?.isEstimated);
        const rawDelay = next?.delayMins !== undefined && next?.delayMins !== null ? Number(next.delayMins) : 0;
        const pillCls = live ? 'live' : (est ? (rawDelay >= 2 ? 'delayed' : (rawDelay <= -1 ? 'early' : 'estimated')) : 'scheduled');
        etaPillEl.className = `eta-status-pill ${pillCls}`;
        etaStatusText.textContent = !next ? t('rail.noneReported')
          : (next.delayDiscarded ? t('trainPopup.delayDiscarded')
            : (live ? t('rail.forecast')
              : (est ? (next.delayBadgeText ? `${t('dep.estUpstreamTag')} (${next.delayBadgeText})` : t('dep.estUpstreamTag')) : t('rail.scheduled'))));
      }
      if (destEl) {
        const d = (lData?.directions || []).find(x => String(x.dirId) === String(this.activeDirection));
        destEl.textContent = next?.destination || (d ? d.name.replace(/^Cap a /, '') : t('line.both'));
      }
      if (!container) return;
      if (Array.isArray(deps) && deps.length) {
        this.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps.slice(0, 12));
      } else {
        if (badge) badge.textContent = '0';
        container.innerHTML = `<p class="rail-departures-note">${esc(failed ? t('rail.departuresError') : t('rail.noDepartures'))}</p>`;
      }
      container.insertAdjacentHTML('beforeend', trainsHtml());
    };

    if (!stopId) { draw(null, false); return; }
    // Redraw at once from the last answer for this station, then refresh.
    const cached = this._railStationCache?.key === key ? this._railStationCache.deps : null;
    if (cached) draw(cached, false);
    const seq = (this._railStationSeq = (this._railStationSeq || 0) + 1);
    fetch(`/api/line/${encodeURIComponent(this.activeLineId)}/stop/${encodeURIComponent(stopId)}/departures?direction=${dir}`, { headers: { Accept: 'application/json' } })
      .then(r => (r.ok ? r.json() : null))
      .then(res => {
        if (seq !== this._railStationSeq) return; // another station, direction or line since
        const deps = res?.success && Array.isArray(res.data?.departures) ? res.data.departures : null;
        if (deps) this._railStationCache = { key, deps };
        draw(deps, !deps);
      })
      .catch(() => { if (seq === this._railStationSeq && !cached) draw(null, true); });
  },


  getDirectionsForLine(lineId, lineData) {
    if (lineData && Array.isArray(lineData.directions) && lineData.directions.length > 0) {
      return lineData.directions;
    }
    const meta = this.availableLines.find(l => String(l.id) === String(lineId));
    if (meta && Array.isArray(meta.directions) && meta.directions.length > 0) {
      return meta.directions;
    }

    return [];
  },

  localizeDirName(name) {
    if (!name || typeof name !== 'string') return name || '';
    const m = /^Cap a\s+(.+)$/i.exec(name.trim());
    if (m) {
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : `Cap a ${m[1]}`);
      return t('rail.toward', { name: m[1] });
    }
    return name;
  },

  renderDirectionButtons(directions, currentDir) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('direction-toggle-group');
    const toolbarContainer = document.getElementById('stops-card-dir-toolbar');
    const cardPillsContainer = document.getElementById('stops-card-dir-pills');

    const resolvedDirs = (directions && directions.length > 0) 
      ? directions 
      : this.getDirectionsForLine(this.activeLineId, this.activeLineData);

    if (container) {
      if (!resolvedDirs || resolvedDirs.length === 0) {
        container.innerHTML = `
          <button type="button" class="btn-direction active" data-dir-id="1">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="m9 18 6-6-6-6"/></svg>
            <span>${this.esc(t('line.singleDir'))}</span>
          </button>
        `;
      } else {
        let html = resolvedDirs.map((d, i) => {
          const dirId = String(d.dirId || d.id);
          const isActive = dirId === String(currentDir);
          const label = this.localizeDirName(d.name);
          return `
            <button type="button" class="btn-direction ${isActive ? 'active' : ''}" data-dir-id="${dirId}">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="${i === 0 ? 'm9 18 6-6-6-6' : 'm15 18-6-6 6-6'}"/></svg>
              <span>${this.esc(label)}</span>
            </button>
          `;
        }).join('');

        const isBothActive = String(currentDir) === 'both';
        html += `
          <button type="button" class="btn-direction ${isBothActive ? 'active' : ''}" data-dir-id="both" title="${this.esc(t('line.bothTitle'))}">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="17 1 21 5 17 9"/><path d="M3 11V9a4 4 0 0 1 4-4h14"/><polyline points="7 23 3 19 7 15"/><path d="M21 13v2a4 4 0 0 1-4 4H3"/></svg>
            <span>${this.esc(t('line.both'))}</span>
          </button>
        `;

        container.innerHTML = html;
      }
    }

    if (toolbarContainer) {
      if (!resolvedDirs || resolvedDirs.length === 0) {
        toolbarContainer.style.display = 'none';
        toolbarContainer.innerHTML = '';
      } else {
        let tabsHtml = resolvedDirs.map((d, i) => {
          const dirId = String(d.dirId || d.id);
          const isActive = dirId === String(currentDir);
          const icon = i === 0 ? '➔' : '⬅';
          const label = this.localizeDirName(d.name);
          return `
            <button type="button" class="btn-stops-dir-tab ${isActive ? 'active' : ''}" data-dir-id="${dirId}" title="${this.esc(t('line.stopsOfDir', { name: label }))}">
              <span>${icon} ${this.esc(label)}</span>
            </button>
          `;
        }).join('');

        const isBothActive = String(currentDir) === 'both';
        tabsHtml += `
          <button type="button" class="btn-stops-dir-tab ${isBothActive ? 'active' : ''}" data-dir-id="both" title="${this.esc(t('line.stopsBothTitle'))}">
            <span>⇄ ${this.esc(t('line.both'))}</span>
          </button>
        `;

        toolbarContainer.style.display = 'flex';
        toolbarContainer.innerHTML = tabsHtml;
      }
    }

    if (cardPillsContainer) {
      cardPillsContainer.innerHTML = '';
    }
  },

  renderTargetCardLoading(lData, stopName, stopCode = '...', destName = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (stopName === undefined) stopName = t('stop.selected');
    const titleEl = document.getElementById('target-stop-title');
    const codeEl = document.getElementById('target-stop-code');
    const dirSubEl = document.getElementById('target-direction-sub');
    const etaBigEl = document.getElementById('eta-big-display');
    const etaClockEl = document.getElementById('eta-clock-display');
    const etaPillEl = document.getElementById('eta-status-pill');
    const etaStatusText = document.getElementById('eta-status-text');
    const lineTagEl = document.getElementById('target-line-tag');
    const destEl = document.getElementById('next-bus-dest');
    const opEl = document.getElementById('target-operator-name');
    const depContainer = document.getElementById('departures-list-container');
    const depBadge = document.getElementById('dep-count-badge');

    if (titleEl) titleEl.textContent = stopName;
    if (codeEl) codeEl.textContent = stopCode;
    if (dirSubEl) dirSubEl.textContent = lData?.directions?.[0]?.name || t('stop.loadSchedules');
    if (lineTagEl && lData) {
      lineTagEl.textContent = lData.code || lData.id || 'C-10';
      lineTagEl.classList.add('target-line-pill');
      if (lData.color) {
        lineTagEl.style.background = lData.color;
        lineTagEl.style.color = window.TransitUtils?.contrastInk?.(lData.color, lData.textColor) || '#111315';
      }
    }
    if (destEl) destEl.textContent = destName || lData?.directions?.[0]?.name || t('stop.loadSync');
    if (opEl && lData) opEl.textContent = lData.agency || t('stop.operatorFallback');

    if (etaBigEl) {
      etaBigEl.classList.remove('is-empty-state');
      etaBigEl.innerHTML = `<span class="eta-loading-box"><span class="loading-spinner-inline"></span> ${this.esc(t('stop.loadSync'))}</span>`;
    }
    if (etaClockEl) {
      etaClockEl.innerHTML = `<span class="cockpit-val-loading"><span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;"></span> ${this.esc(t('stop.loadNext'))}</span>`;
    }
    if (etaPillEl && etaStatusText) {
      etaPillEl.className = 'eta-status-pill';
      etaPillEl.style.background = 'rgba(255,255,255,0.06)';
      etaPillEl.style.color = 'var(--text-secondary)';
      etaStatusText.innerHTML = `<span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;margin-right:4px;"></span> ${this.esc(t('stop.loadGps'))}`;
    }
    if (depContainer) {
      depContainer.innerHTML = `
        <div class="departures-loading-placeholder">
          <span class="loading-spinner-inline"></span>
          ${this.esc(t('stop.loadDepartures'))}
        </div>
      `;
    }
    if (depBadge) {
      depBadge.textContent = '...';
    }
  },

  getCurrentTargetStop() {
    if (this.currentTargetStop && (this.currentTargetStop.lat || this.currentTargetStop.id || this.currentTargetStop.code)) {
      if (this.currentTargetStop.lat && this.currentTargetStop.lon) return this.currentTargetStop;
    }
    const routeKey = `${this.activeLineId}_${this.activeDirection}`;
    const savedStopId = this.targetStopsByLine[routeKey] || this.targetStopsByLine[this.activeLineId];
    const selectVal = document.getElementById('target-stop-select')?.value;
    const targetId = savedStopId || selectVal || this.currentTargetStop?.id || this.currentTargetStop?.code;

    if (targetId) {
      const match = (this.activeLineData?.stops || []).find(s => 
        String(s.id) === String(targetId) || String(s.code) === String(targetId) || String(s.mouteStopId) === String(targetId)
      ) || (this.allStops || []).find(s => 
        String(s.id) === String(targetId) || String(s.code) === String(targetId) || String(s.mouteStopId) === String(targetId)
      );
      if (match) return match;
    }

    if (this.activeLineData?.targetStop) {
      return this.activeLineData.targetStop;
    }

    if (this.activeLineData?.stops && this.activeLineData.stops.length > 0) {
      return this.activeLineData.stops[0];
    }

    return this.currentTargetStop || null;
  },

  renderTargetCard(data, lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const titleEl = document.getElementById('target-stop-title');
    const codeEl = document.getElementById('target-stop-code');
    const dirSubEl = document.getElementById('target-direction-sub');
    const etaBigEl = document.getElementById('eta-big-display');
    const etaClockEl = document.getElementById('eta-clock-display');
    const etaPillEl = document.getElementById('eta-status-pill');
    const etaStatusText = document.getElementById('eta-status-text');
    const lineTagEl = document.getElementById('target-line-tag');
    const destEl = document.getElementById('next-bus-dest');
    const opEl = document.getElementById('target-operator-name');
    const mapsLinkEl = document.getElementById('target-maps-link');

    const stop = data.targetStop || {};
    this.currentTargetStop = stop;
    this.currentTargetStopData = data;
    this.currentTargetLineData = lData;
    const next = data.nextBus || (data.upcomingDepartures && data.upcomingDepartures[0]) || null;

    if (titleEl) titleEl.textContent = stop.name || t('stop.fallbackName');
    if (codeEl) codeEl.textContent = stop.code || stop.id || '--';
    if (dirSubEl) {
      if (data.calendarInfo?.calendarTag) {
        dirSubEl.innerHTML = `${this.esc(data.directionName || t('common.inService'))} • <span style="color:#38bdf8; font-weight:600;">📅 ${this.esc(data.calendarInfo.calendarTag)}</span>`;
      } else {
        dirSubEl.textContent = data.directionName || t('common.inService');
      }
    }

    if (lineTagEl && lData) {
      lineTagEl.textContent = lData.code || lData.id || 'C-10';
      lineTagEl.classList.add('target-line-pill');
      if (lData.color) {
        lineTagEl.style.background = lData.color;
        lineTagEl.style.color = window.TransitUtils?.contrastInk?.(lData.color, lData.textColor) || '#111315';
      }
    }

    if (destEl) destEl.textContent = next?.destination || data.directionName || lData?.directions?.[0]?.name || '—';
    if (opEl && lData) opEl.textContent = lData.agency || t('stop.operatorFallback');

    // Synchronize target-stop-select dropdown to match the target stop code/id
    const targetSelect = document.getElementById('target-stop-select');
    if (targetSelect && (stop.id || stop.code)) {
      const matchOpt = Array.from(targetSelect.options).find(opt => 
        String(opt.value) === String(stop.id) || 
        String(opt.value) === String(stop.code) ||
        String(opt.value) === String(stop.mouteStopId)
      );
      if (matchOpt && targetSelect.value !== matchOpt.value) {
        targetSelect.value = matchOpt.value;
      }
    }

    if (mapsLinkEl) {
      if (stop.lat && stop.lon) {
        mapsLinkEl.href = `https://www.google.com/maps/search/?api=1&query=${stop.lat},${stop.lon}`;
      } else {
        const query = encodeURIComponent((stop.name || 'Mataró') + ' Mataró');
        mapsLinkEl.href = `https://www.google.com/maps/search/?api=1&query=${query}`;
      }
    }

    // Update target stop quick actions
    const planAction = document.getElementById('btn-target-plan-from');
    if (planAction) {
      planAction.href = `/plan?from=${encodeURIComponent(stop.name || '')}`;
      planAction.title = stop.name ? t('stop.planFrom', { name: stop.name }) : t('stop.planTitle');
    }
    this.updateTargetFavButton(stop.id || stop.code);

    if (!data._railPending) {
      this.renderEtaDisplay(next, etaBigEl, etaClockEl, etaPillEl, etaStatusText);
      this.renderDeparturesInto('departures-list-container', 'dep-count-badge', data.upcomingDepartures || []);
    } else {
      if (etaBigEl) {
        etaBigEl.classList.remove('is-empty-state');
        etaBigEl.innerHTML = '<span class="loading-spinner-inline" style="width:22px; height:22px; border-width:3px;"></span>';
      }
      if (etaClockEl) etaClockEl.textContent = t('stop.loadDepartures');
    }
    this.renderRailPanel(lData);
  },

  updateTargetFavButton(stopId) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const favBtn = document.getElementById('btn-target-toggle-fav');
    if (!favBtn) return;
    const currentId = stopId || this.currentTargetStop?.id || this.currentTargetStop?.code || this.getCurrentTargetStop()?.id;
    const isFav = currentId ? this.isFavoriteStop(currentId) : false;
    favBtn.classList.toggle('is-favorite', isFav);
    favBtn.setAttribute('aria-pressed', isFav ? 'true' : 'false');
    const starEl = document.getElementById('target-fav-star');
    if (starEl) {
      starEl.textContent = isFav ? '⭐' : '☆';
    }
    const textEl = document.getElementById('target-fav-text');
    if (textEl) {
      textEl.textContent = t('fav.label');
    }
    favBtn.title = isFav ? t('fav.targetIsFav') : t('fav.targetAdd');
  },

  renderEtaDisplay(next, etaBigEl, etaClockEl, etaPillEl, etaStatusText) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (etaBigEl) etaBigEl.classList.toggle('is-empty-state', !next);
    if (next) {
      const rawClock = (next.expectedIso && !next.expectedIso.startsWith('0001-') && !next.expectedIso.startsWith('1970-'))
        ? new Date(next.expectedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
        : (next.departureTime || '--:--');
      const clockTime = this.formatTimeHHMM(rawClock);

      // A departure is ONLY the first service of tomorrow / morning resumption if explicitly tomorrow & not live/estimated
      const isTomorrow = next.isToday === false && !next.isRealTime && !next.isEstimated;
      const isFirstMorning = isTomorrow && (next.isFirstOfDay === true || next.isNextService === true);
      const isFirstToday = next.isToday === true && (next.isFirstOfDay === true || next.isNextService === true) && !next.isRealTime && !next.isEstimated;

      if (isFirstMorning) {
        if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
        if (etaClockEl) etaClockEl.textContent = t('stop.firstTomorrow', { time: clockTime });
        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill scheduled';
          etaStatusText.textContent = t('stop.resumesMorning');
        }
      } else if (isFirstToday && (next.minutesAway === undefined || next.minutesAway > 180)) {
        if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
        if (etaClockEl) etaClockEl.textContent = t('stop.firstToday', { time: clockTime });
        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill scheduled';
          etaStatusText.textContent = t('stop.firstService');
        }
      } else {
        const mins = next.minutesAway;
        const minsDisplay = (mins !== undefined && mins !== null)
          ? (mins <= 0 ? t('stop.imminent') : (mins === 1 ? '1 min' : `${mins} min`))
          : (next.formattedStatus || clockTime);

        const rawSched = next.aimedIso
          ? new Date(next.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
          : (next.departureTime || null);
        const schedTime = rawSched ? this.formatTimeHHMM(rawSched) : null;
        const isDiff = schedTime && schedTime !== clockTime && (next.isRealTime || next.isEstimated);

        if (etaBigEl) etaBigEl.textContent = minsDisplay;
        
        if (etaClockEl) {
          if (isDiff) {
            etaClockEl.innerHTML = `${this.esc(t('stop.estTime'))} <strong>${this.esc(clockTime)}</strong> <span class="eta-sched-tag" title="${this.esc(t('stop.officialTitle'))}">(${this.esc(t('stop.official'))} <strong>${this.esc(schedTime)}</strong>)</span>`;
          } else {
            etaClockEl.textContent = `${t('stop.estTime')} ${clockTime}`;
          }
        }

        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill';
          // Freshness provenance: when the upstream prediction is stale
          // (fallback data or old observation), say so in plain text instead
          // of presenting it as a live countdown.
          const fresh = window.TransitUtils?.freshness?.(next);
          const isStaleLive = Boolean(fresh?.stale && next.isRealTime);
          if (fresh) etaPillEl.title = fresh.label;
          if (next.delayStatus === 'regulating' || next.isRegulating || next.isTerminalLayover) {
            etaPillEl.classList.add('regulating');
            etaStatusText.textContent = next.originTerminalName ? t('stop.regulatingAt', { name: next.originTerminalName }) : t('stop.regulatingTerminus');
            if (next.originTerminalName && next.originDepartureTime) {
              if (etaClockEl) {
                etaClockEl.innerHTML = `${this.esc(t('stop.arrivesHere'))} <strong>${this.esc(this.formatTimeHHMM(next.departureTime))}</strong> <span style="color:var(--accent-regulating); font-weight:700; margin-left:6px;">(${this.esc(t('stop.leavesFrom', { name: next.originTerminalName }))} <strong>${this.esc(this.formatTimeHHMM(next.originDepartureTime))}</strong>)</span>`;
              }
            } else if (next.arrivalTime && next.departureTime) {
              const cleanArr = this.formatTimeHHMM(next.arrivalTime);
              const cleanDep = this.formatTimeHHMM(next.departureTime);
              const aSec = this.timeStringToSeconds(cleanArr);
              const dSec = this.timeStringToSeconds(cleanDep);
              if (aSec < dSec) {
                if (etaClockEl) {
                  etaClockEl.innerHTML = `${this.esc(t('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong> <span style="color:var(--accent-regulating); font-weight:700; margin-left:6px;">(${this.esc(t('stop.arrivalLabel'))} <strong>${this.esc(cleanArr)}</strong>)</span>`;
                }
              } else {
                if (etaClockEl) {
                  etaClockEl.innerHTML = `${this.esc(t('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong>`;
                }
              }
            }
          } else if (next.delayStatus === 'delayed') {
            etaPillEl.classList.add('delayed');
            const cleanDelay = (next.delayBadgeText || '+2 min').replace(/retard/gi, '').trim();
            etaStatusText.textContent = t('stop.delayedTag', { delay: cleanDelay });
          } else if (next.delayStatus === 'early') {
            etaPillEl.classList.add('early');
            const cleanEarly = (next.delayBadgeText || '-2 min').replace(/avançat/gi, '').trim();
            etaStatusText.textContent = t('stop.earlyTag', { delay: cleanEarly });
          } else if (next.isEstimated) {
            etaPillEl.classList.add('estimated');
            etaStatusText.textContent = t('stop.estimatedOnRoute');
          } else if (next.isRealTime) {
            etaPillEl.classList.add(isStaleLive ? 'estimated' : 'live');
            etaStatusText.textContent = isStaleLive ? (fresh.label || t('stop.lastKnown')) : t('stop.liveActive');
          } else {
            etaPillEl.classList.add('scheduled');
            etaStatusText.textContent = t('stop.theoretical');
          }
        }
      }
    } else {
      if (etaBigEl) etaBigEl.textContent = t('stop.noBus');
      if (etaClockEl) etaClockEl.textContent = t('stop.noService90');
      if (etaPillEl && etaStatusText) {
        etaPillEl.className = 'eta-status-pill scheduled';
        etaStatusText.textContent = t('stop.noRuns');
      }
    }
  },

  renderDeparturesInto(containerId, badgeId, departures) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById(containerId);
    const badge = document.getElementById(badgeId);
    if (!container) return;

    if (badge) badge.textContent = t(departures.length === 1 ? 'dep.countOne' : 'dep.count', { n: departures.length });

    if (!departures || departures.length === 0) {
      container.innerHTML = `
        <div class="departure-item" style="justify-content: center; color: var(--text-muted); font-size: 0.8rem; padding: 1.25rem;">
          ${this.esc(t('dep.none'))}
        </div>
      `;
      return;
    }

    const targetStopSeq = this.activeLineData?.targetStop?.seq || null;
    const targetStopId = this.targetStopId || this.activeLineData?.targetStop?.id || null;
    const targetStop = (this.activeLineData?.stops || []).find(s => String(s.id) === String(targetStopId)) || this.activeLineData?.targetStop || null;
    const cancelledBanner = targetStop?.isCancelled ? `
      <div style="background:rgba(239,68,68,0.15); border:1px solid rgba(239,68,68,0.4); border-radius:8px; padding:0.65rem 0.9rem; margin-bottom:0.85rem; font-size:0.82rem; color:#fca5a5; display:flex; align-items:center; gap:8px;">
        <span style="font-size:1.1rem;">⚠️</span>
        <div><strong>${this.esc(t('dep.cancelledTitle'))}</strong> ${this.esc(t('dep.cancelledText'))}</div>
      </div>
    ` : '';

    const itemsHtml = departures.map((dep, idx) => {
      const rawTime = (dep.expectedIso && !dep.expectedIso.startsWith('0001-') && !dep.expectedIso.startsWith('1970-'))
        ? new Date(dep.expectedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
        : (dep.departureTime || '--:--');
      const clockTime = this.formatTimeHHMM(String(rawTime).replace(/^[A-Za-zÀ-ÿ\.]+\s*(a\s*les\s*)?/i, '').trim());

      const rawSched = dep.scheduledTime ||
        ((dep.aimedIso && !dep.isEstimated && !dep.aimedIso.startsWith('0001-') && !dep.aimedIso.startsWith('1970-'))
          ? new Date(dep.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
          : (dep.isRealTime && dep.scheduledTime ? dep.scheduledTime : null));
      const schedTime = rawSched ? this.formatTimeHHMM(String(rawSched).replace(/^[A-Za-zÀ-ÿ\.]+\s*(a\s*les\s*)?/i, '').trim()) : null;

      const isTomorrow = dep.isToday === false && !dep.isRealTime && !dep.isEstimated;
      const isFirstMorning = isTomorrow && (dep.isFirstOfDay === true || idx === 0) && !dep.isRealTime && !dep.isEstimated;
      const isFirstToday = dep.isToday === true && dep.isFirstOfDay === true && !dep.isRealTime && !dep.isEstimated;
      const isDiff = schedTime && schedTime !== clockTime && (!dep.isEstimated || dep.delaySource === 'upstream_propagated');
      const rawDelayMins = dep.delayMins !== undefined && dep.delayMins !== null ? Number(dep.delayMins) : 0;
      const isDelayedBand = dep.delayStatus ? dep.delayStatus === 'delayed' : rawDelayMins >= 2;
      const isEarlyBand = dep.delayStatus ? dep.delayStatus === 'early' : rawDelayMins <= -1;
      const delayText = isDelayedBand
        ? t('dep.late', { n: rawDelayMins })
        : (isEarlyBand ? t('dep.early', { n: Math.abs(rawDelayMins) }) : (rawDelayMins > 0 ? `+${rawDelayMins} min` : (rawDelayMins < 0 ? `${rawDelayMins} min` : t('dep.onTime'))));

      const isLiveOrEstimated = Boolean(dep.isRealTime || dep.isEstimated || dep.vehicleId);
      const matchedBus = isLiveOrEstimated ? this.resolveBusForDeparture(dep, targetStopSeq, targetStopId, idx) : null;
      const resolvedVehicleId = matchedBus?.vehicleId || matchedBus?.tripId || (dep.isRealTime ? dep.vehicleId : '');
      const resolvedLat = matchedBus?.lat || (dep.isRealTime ? dep.busCoords?.lat : '');
      const resolvedLon = matchedBus?.lon || (dep.isRealTime ? dep.busCoords?.lon : '');
      const hasActiveBus = Boolean(matchedBus && (resolvedVehicleId || (resolvedLat && resolvedLon)));

      const minsText = isFirstMorning
        ? `🌅 ${t('dep.tomorrow', { time: clockTime })}`
        : (isTomorrow
            ? t('dep.tomorrow', { time: clockTime })
            : (isFirstToday && (dep.minutesAway === undefined || dep.minutesAway > 180)
                ? `🌅 ${clockTime}`
                : ((dep.minutesAway !== undefined && dep.minutesAway >= 0 && dep.minutesAway <= 180)
                    ? (dep.minutesAway <= 0 ? t('common.now') : (dep.minutesAway === 1 ? '1 min' : `${dep.minutesAway} min`))
                    : `${clockTime}`)));

      const isRegulating = Boolean(dep.delayStatus === 'regulating' || dep.isRegulating || dep.isTerminalLayover || dep.arrivalTime);
      const arrTime = dep.arrivalTime ? this.formatTimeHHMM(String(dep.arrivalTime).trim()) : null;
      let depTime = (dep.departureTime && dep.departureTime !== '--:--') ? this.formatTimeHHMM(String(dep.departureTime).trim()) : clockTime;

      // Invariant: Departure time can NEVER be earlier than arrival time
      let hasValidLayoverInterval = false;
      let layoverMins = 0;
      let arrMinsAway = null;
      let depMinsAway = (dep.minutesAway !== undefined && dep.minutesAway !== null) ? Number(dep.minutesAway) : null;

      if (arrTime && depTime && depTime !== '--:--' && arrTime !== '--:--') {
        let aSec = this.timeStringToSeconds(arrTime);
        let dSec = this.timeStringToSeconds(depTime);
        if (dSec < aSec && aSec > 22 * 3600 && dSec < 3 * 3600) {
          dSec += 86400; // Midnight rollover
        }
        if (dSec < aSec) {
          depTime = arrTime;
        } else if (dSec >= aSec) {
          hasValidLayoverInterval = true;
          layoverMins = Math.round((dSec - aSec) / 60);
        }

        if (dep.arrivalMinutesAway !== undefined && dep.arrivalMinutesAway !== null) {
          arrMinsAway = Number(dep.arrivalMinutesAway);
        } else if (depMinsAway !== null && hasValidLayoverInterval) {
          arrMinsAway = depMinsAway - layoverMins;
        }
      }

      const isApproachingTerminal = isRegulating && arrMinsAway !== null && arrMinsAway > 0;
      const isParkedAtTerminal = isRegulating && arrMinsAway !== null && arrMinsAway <= 0;

      const tagLabel = isParkedAtTerminal
        ? ''
        : ((isFirstMorning || isFirstToday)
            ? `🌅 ${t('stop.firstService')}`
            : (isTomorrow ? t('dep.scheduled') : (dep.isEstimated ? `⚡ ${t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}` : (dep.isRealTime ? `🟢 ${t('dep.realtime')}` : t('dep.scheduled')))));

      let regBadgeText = '';
      let regBadgeTitle = '';
      if (isRegulating) {
        if (isParkedAtTerminal) {
          regBadgeText = `🅿️ ${t('dep.atStop')}`;
          regBadgeTitle = arrTime ? t('dep.atStopSince', { time: arrTime }) : t('dep.atStopReg');
        } else if (isApproachingTerminal) {
          regBadgeText = `⏱️ ${t('dep.onWay')}`;
          regBadgeTitle = `${t('dep.termArrival', { time: arrTime })}${arrMinsAway !== null ? ` (${arrMinsAway <= 0 ? t('common.now') : (arrMinsAway === 1 ? '1 min' : `${arrMinsAway} min`)})` : ''}`;
        } else if (dep.originTerminalName) {
          regBadgeText = `⏱️ ${t('dep.regulating')}`;
          regBadgeTitle = (dep.originDepartureTime ? t('dep.regAtDep', { name: dep.originTerminalName, time: dep.originDepartureTime }) : t('dep.regAt', { name: dep.originTerminalName }));
        } else {
          regBadgeText = `⏱️ ${t('dep.regulating')}`;
          regBadgeTitle = t('dep.regLine');
        }
        if (schedTime && isDiff) {
          regBadgeTitle += t('dep.officialSuffix', { time: schedTime });
        }
      }

      let pillLabel;
      if (isRegulating) {
        if (isDelayedBand) {
          pillLabel = delayText;
        } else if (isEarlyBand) {
          pillLabel = t('dep.early', { n: Math.abs(rawDelayMins) });
        } else {
          pillLabel = `⏱️ ${t('dep.regulation')}`;
        }
      } else if (isFirstMorning || isFirstToday) {
        pillLabel = t('stop.firstService');
      } else if (isTomorrow) {
        pillLabel = t('dep.scheduled');
      } else if (dep.isEstimated) {
        pillLabel = (isDelayedBand || isEarlyBand) ? delayText : `⚡ ${t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}`;
      } else if (dep.delayDiscarded) {
        // The operator published an impossible delay: say so, never "on time".
        pillLabel = t('trainPopup.delayDiscarded');
      } else if (dep.delayMins === null || dep.delayMins === undefined) {
        // No live delay for this departure: timetable only, never "on time".
        pillLabel = dep.isRealTime ? t('trainPopup.noDelay') : t('dep.scheduled');
      } else {
        pillLabel = delayText;
      }

      // The operator cancelled this trip: say so whatever else is known.
      if (dep.isCancelled) pillLabel = t('dep.cancelled');

      const pillClass = isRegulating
        ? (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : 'regulating'))
        : ((isTomorrow || isFirstToday) ? 'scheduled' : (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : (dep.delayStatus || 'on-time'))));

      const cleanDest = (dep.destination || t('common.destination')).replace(/^Cap a\s+/i, '').trim() || t('common.destination');
      let subtextHtml = '';
      let subtextTitle = '';

      const minsLabel = (n) => (n <= 0 ? t('common.now') : (n === 1 ? '1 min' : `${n} min`));
      const offBr = (schedTime && isDiff) ? t('dep.officialBracket', { time: schedTime }) : '';
      const layPause = layoverMins > 0 ? t('dep.pause', { n: layoverMins }) : '';
      const layMins = layoverMins > 0 ? ` • ${this.esc(t('dep.regMins', { n: layoverMins }))}` : '';
      const inDep = depMinsAway !== null ? t('dep.inMin', { n: depMinsAway }) : '';
      const leavesFor = t('dep.leavesFor', { dest: cleanDest, time: depTime }) + inDep;

      if (isRegulating) {
        if (hasValidLayoverInterval) {
          if (isApproachingTerminal) {
            subtextHtml = `<span>⏱️ ${this.esc(t('dep.arrivalShort', { time: arrTime }))}${arrMinsAway !== null ? ` (${this.esc(minsLabel(arrMinsAway))})` : ''}${layMins}</span>`;
            subtextTitle = `${t('dep.tTermReg', { time: arrTime })}${arrMinsAway !== null ? t('dep.inMin', { n: arrMinsAway <= 0 ? '0' : arrMinsAway }) : ''}${layPause}${leavesFor}${offBr}`;
          } else {
            subtextHtml = `<span>⏱️ ${this.esc(t('dep.atStopSinceShort', { time: arrTime }))}${layMins}</span>`;
            subtextTitle = `${t('dep.tTermAtStop', { time: arrTime })}${layPause}${leavesFor}${offBr}`;
          }
        } else if (dep.originTerminalName) {
          subtextHtml = `<span>⏱️ ${this.esc(t('dep.regulatingAtShort', { name: dep.originTerminalName }))}${dep.originDepartureTime ? ` • ${this.esc(t('dep.leavesAt', { time: dep.originDepartureTime }))}` : ''}</span>`;
          subtextTitle = `${t('dep.tOriginReg', { name: dep.originTerminalName })}${dep.originDepartureTime ? t('dep.tOriginDep', { time: dep.originDepartureTime }) : ''}${t('dep.arrivesHereAt', { time: depTime })}${inDep}${offBr}`;
        } else {
          subtextHtml = `<span>⏱️ ${this.esc(t('dep.regAtTerminal', { time: depTime }))}</span>`;
          subtextTitle = `${t('dep.tRegTerminal', { time: depTime })}${inDep}${offBr}`;
        }
      } else if (isFirstMorning) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.firstMorningSub', { time: clockTime }))}</span>`;
        subtextTitle = t('dep.firstMorningTitle', { time: clockTime });
      } else if (isFirstToday) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.firstTodaySub', { time: clockTime }))}</span>`;
        subtextTitle = t('dep.firstTodayTitle', { time: clockTime });
      } else if (isTomorrow) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(t('dep.tomorrowAt', { time: clockTime }))}</strong></span>`;
        subtextTitle = t('dep.tomorrowTitle', { time: clockTime });
      } else if (dep.isRealTime) {
        if (schedTime && isDiff) {
          subtextHtml = `<span>📅 ${this.esc(t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(schedTime)}</strong> <span class="dep-delay-note ${isDelayedBand ? 'delay' : (isEarlyBand ? 'early' : 'on-time')}">(${this.esc(delayText)})</span></span>`;
          subtextTitle = t(this.rtSourceKey('dep.tRealDiff'), { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>🟢 ${this.esc(t(this.rtSourceKey('dep.realtimeSub')))}</span>`;
          subtextTitle = t(this.rtSourceKey('dep.realtimeTitle'));
        }
      } else if (dep.isEstimated) {
        if (dep.delaySource === 'upstream_propagated' && schedTime) {
          subtextHtml = `<span>⚡ ${this.esc(t('dep.estUpstreamSub', { time: schedTime, delay: delayText }))}</span>`;
          subtextTitle = t('dep.estUpstreamTitle', { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>⚡ ${this.esc(t('dep.estSub'))}</span>`;
          subtextTitle = t('dep.estTitle');
        }
      } else {
        subtextHtml = `<span>📅 ${this.esc(t('dep.schedSub'))}</span>`;
        subtextTitle = t('dep.schedTitle');
      }

      const safePillClass = /^[a-z0-9_-]+$/i.test(String(pillClass || '')) ? pillClass : 'scheduled';
      const linePrefix = dep.lineId ? t('dep.linePrefix', { id: dep.lineId }) : (this.activeLineId ? t('dep.linePrefix', { id: this.activeLineId }) : '');
      const etaSuffix = minsText ? `, ${minsText}` : '';

      return `
        <div class="departure-item ${idx === 0 ? 'highlight-next' : ''} ${hasActiveBus ? 'clickable-bus-dep' : ''}"
             data-vehicle-id="${this.esc(resolvedVehicleId)}"
             data-bus-lat="${this.esc(resolvedLat)}"
             data-bus-lon="${this.esc(resolvedLon)}"
             data-stop-seq="${this.esc(targetStopSeq || '')}"
             data-stop-id="${this.esc(targetStopId || '')}"
             data-dep-index="${idx}"
             ${hasActiveBus ? 'tabindex="0" role="button"' : 'role="listitem"'}
             aria-label="${this.esc(t(hasActiveBus ? 'dep.ariaLocate' : 'dep.ariaPlain', { prefix: linePrefix, time: depTime, dest: cleanDest, eta: etaSuffix }))}"
             title="${hasActiveBus ? this.esc(t('dep.locateTitle')) : ''}">
          <div class="dep-time-group">
            <div class="dep-time-row">
              <span class="dep-clock">${this.esc(depTime)}</span>
              ${isRegulating
                ? `<span class="dep-regulating-pill" title="${this.esc(regBadgeTitle)}">${this.esc(regBadgeText)}</span>`
                : (isDiff ? `<span class="dep-sched-pill" title="${this.esc(t('dep.officialTitle', { time: schedTime }))}">${this.esc(t('dep.officialPill', { time: schedTime }))}</span>` : '')}
              ${(!isParkedAtTerminal && tagLabel) ? `<span class="dep-tag-sub ${(isFirstMorning || isFirstToday) ? 'first-service' : ''}" title="${this.esc(tagLabel)}">${this.esc(tagLabel)}</span>` : ''}
              ${this.platformChip(dep)}
              ${this.accessibleChip(dep)}
              ${this.turnaroundDelayChip(dep)}
            </div>
            <div class="dep-dest" title="${this.esc(t('dep.towards'))} ${this.esc(cleanDest)}">
              ${this.esc(t('dep.towards'))} <strong>${this.esc(cleanDest)}</strong>
            </div>
            <div class="dep-time-sub" title="${this.esc(subtextTitle)}">
              ${subtextHtml}
            </div>
          </div>
          <div class="dep-status">
            <span class="dep-mins" style="${(isFirstMorning || isFirstToday) ? 'color:#fbbf24;' : (isTomorrow ? 'color:#94a3b8;' : '')}">${this.esc(minsText)}</span>
            <span class="dep-delay-pill ${safePillClass}" title="${this.esc((dep.isEstimated && rawDelayMins >= 2) ? pillLabel : (dep.delayBadgeText || pillLabel))}">
              ${this.esc(pillLabel)}
            </span>
            ${hasActiveBus ? `
              <span class="dep-map-cta">
                <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><circle cx="12" cy="12" r="10"/><polygon points="12 8 8 12 12 16 12 8"/></svg>
                ${this.esc(t('dep.viewMap'))}
              </span>
            ` : ''}
          </div>
        </div>
      `;
    }).join('');

    const footerHint = departures.length > 5 ? `
      <div class="dep-scroll-footer" style="text-align: center; padding: 0.6rem 0.5rem; font-size: 0.72rem; color: var(--text-muted); border-top: 1px dashed var(--border-subtle); margin-top: 0.25rem;">
        📜 ${this.esc(t('dep.footer'))}
      </div>
    ` : '';

    container.innerHTML = cancelledBanner + itemsHtml + footerHint;
  },

  // ==========================================
  // 4. TELEMETRY COCKPIT & VEHICLE SWITCHER
  // ==========================================

  renderTelemetryCockpit(lineData, targetData = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this._lastCockpitLineData = lineData;
    this._lastCockpitTargetData = targetData;
    const buses = lineData.activeBuses || [];
    const bar = document.getElementById('telemetry-vehicles-bar');
    const chipsContainer = document.getElementById('telemetry-vehicles-chips');

    if (buses.length > 0) {
      if (bar) bar.style.display = 'flex';

      const activeBus = buses.find(b => String(b.tripId || b.vehicleId) === String(this.selectedVehicleId)) || buses[0];
      this.selectedVehicleId = activeBus.tripId || activeBus.vehicleId;

      if (chipsContainer) {
        chipsContainer.innerHTML = buses.map((b, idx) => {
          const isSelected = String(b.tripId || b.vehicleId) === String(this.selectedVehicleId);
          const isGhost = Boolean(b.isGhostVehicle || (b.vehicleId && String(b.vehicleId).startsWith('EST_')) || b.isTheoretical);
          const label = isGhost ? t('veh.chipTimetableOnly', { time: b.departureTime || t('veh.chipTimetable') }) : (b.vehicleId ? `Bus #${b.vehicleId}` : `Bus ${idx + 1}`);
          const isParked = b.isTerminalLayover;
          const chipClass = `telemetry-bus-chip ${isSelected ? 'active' : ''} ${isGhost ? 'ghost-chip' : ''}`;
          return `
            <button type="button" class="${chipClass}" data-bus-trip="${this.esc(b.tripId || b.vehicleId)}">
              <span>${isGhost ? '⚡' : (isParked ? '🅿️' : '🚌')}</span>
              <span>${this.esc(label)}</span>
              <span style="font-size:0.68rem; opacity:0.8;">(${this.esc(b.toStop || b.destination || t('veh.chipOnLine'))})</span>
            </button>
          `;
        }).join('');

        if (!chipsContainer._hasChipDelegation) {
          chipsContainer._hasChipDelegation = true;
          chipsContainer.addEventListener('click', (e) => {
            const btn = e.target.closest('.telemetry-bus-chip');
            if (!btn) return;
            e.preventDefault();
            this.selectedVehicleId = btn.getAttribute('data-bus-trip');
            if (this._lastCockpitLineData) {
              this.renderTelemetryCockpit(this._lastCockpitLineData, this._lastCockpitTargetData);
            }
            this.mapController?.highlightBus(this.selectedVehicleId, true);
          });
        }
      }

      this.renderTelemetryFields(activeBus, lineData, targetData);
    } else {
      if (bar) bar.style.display = 'none';
      this.renderTelemetryFields(null, lineData, targetData);
    }
  },

  setTelemetryExpanded(open) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const toggle = document.getElementById('telemetry-toggle');
    const body = document.getElementById('telemetry-body');
    const card = document.getElementById('telemetry-card');
    const label = document.getElementById('telemetry-toggle-label');
    if (toggle) toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (body) body.hidden = !open;
    if (card) card.classList.toggle('is-collapsed', !open);
    if (label) label.textContent = open ? t('veh.hideDetails') : t('veh.showDetails');
  },

  renderTelemetryFields(b, lineData, targetData = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const coordsEl = document.getElementById('telemetry-coords');
    const bearingEl = document.getElementById('telemetry-bearing');
    const speedEl = document.getElementById('telemetry-speed');
    const segmentEl = document.getElementById('telemetry-segment');
    const etaNextEl = document.getElementById('telemetry-eta-next');
    const tripStartEl = document.getElementById('telemetry-trip-start');
    const progressFill = document.getElementById('telemetry-progress-bar');
    const progressText = document.getElementById('telemetry-progress-text');
    const statusBadge = document.getElementById('telemetry-status-badge');
    const radarDot = document.getElementById('telemetry-radar-dot');
    const ghostNoticeEl = document.getElementById('telemetry-ghost-notice');

    const isGhostBus = Boolean(b && (b.isGhostVehicle || (b.vehicleId && String(b.vehicleId).startsWith('EST_')) || b.isTheoretical));

    if (ghostNoticeEl) {
      ghostNoticeEl.style.display = isGhostBus ? 'flex' : 'none';
    }

    if (!b) {
      const nextTime = targetData?.nextBus?.departureTime || lineData?.serviceStatus?.firstServiceTomorrow || '06:45';
      const targetName = targetData?.targetStop?.name || t('stop.fallbackName');
      if (coordsEl) coordsEl.textContent = t('veh.noBuses');
      if (bearingEl) bearingEl.textContent = '--';
      if (speedEl) speedEl.textContent = t('veh.stopped');
      if (segmentEl) segmentEl.textContent = t('veh.outOfHours');
      if (etaNextEl) etaNextEl.textContent = t('veh.passAt', { name: targetName, time: nextTime });
      if (tripStartEl) { tripStartEl.textContent = '--'; tripStartEl.removeAttribute('title'); }
      if (progressFill) progressFill.style.width = '0%';
      if (progressText) progressText.textContent = '0%';
      if (statusBadge) { 
        statusBadge.textContent = t('veh.night'); 
        statusBadge.className = 'telemetry-status-badge night'; 
      }
      if (radarDot) radarDot.className = 'telemetry-live-radar night';
      return;
    }

    const isGhost = isGhostBus;
    const isEst = Boolean(b.isEstimated);

    if (coordsEl) coordsEl.textContent = isGhost
      ? t('veh.theoPos', { lat: `${b.lat.toFixed(5)}°`, lon: `${b.lon.toFixed(5)}°` })
      : (b.coordinatesFormatted || `${b.lat.toFixed(5)}° N, ${b.lon.toFixed(5)}° E`);
    if (bearingEl) bearingEl.textContent = `${b.compass?.label || 'N/A'} (${b.bearing || 0}°)`;
    // Speed honesty: only show a km/h figure for a real finite measurement;
    // synthetic/estimated vehicles or a missing speed read as unknown, never a
    // fabricated number. Source-side fabrication (mataroSiriClient.js:319) is
    // fixed separately.
    const cockpitHasSpeed = b.speedKmh !== undefined && b.speedKmh !== null && Number.isFinite(Number(b.speedKmh));
    if (speedEl) speedEl.textContent = (isGhost || (isEst && !cockpitHasSpeed))
      ? t('veh.speedEst')
      : (cockpitHasSpeed ? `${Math.round(Number(b.speedKmh))} km/h` : t('veh.noData'));
    if (segmentEl) segmentEl.textContent = `${b.fromStop || t('veh.origin')} ➔ ${b.toStop || t('common.destination')}`;
    if (etaNextEl) etaNextEl.textContent = b.secondsToNextStop ? `~${Math.round(b.secondsToNextStop / 60)} min (${b.toStop})` : `${b.toStop || t('veh.enRoute')}`;
    if (tripStartEl) {
      // The feed never reports when a trip started. A timetable-only bus has
      // its departure; a live one carries the trip the server matched from its
      // reported delay. Both are timetable times, so both say so.
      const startTime = b.departureTime || b.tripStartTime;
      const startStop = b.tripStartStop || b.origin || '';
      if (startTime) {
        tripStartEl.textContent = t('veh.tripStartSched', { time: startTime });
        tripStartEl.title = startStop ? t('veh.tripStartTitleFrom', { stop: startStop, time: startTime }) : t('veh.tripStartTitle', { time: startTime });
      } else if (b.isTerminalLayover) {
        tripStartEl.textContent = t('veh.atTerminus');
        tripStartEl.title = t('veh.atTerminusTitle');
      } else {
        tripStartEl.textContent = t('veh.noData');
        tripStartEl.title = t('veh.noTripTitle');
      }
    }
    
    const prog = Math.min(100, Math.max(0, b.totalProgress || 0));
    if (progressFill) progressFill.style.width = `${prog}%`;
    if (progressText) progressText.textContent = `${prog}%`;

    if (statusBadge) {
      if (isGhost) {
        statusBadge.textContent = t('veh.ghostBadge');
        statusBadge.className = 'telemetry-status-badge ghost';
      } else {
        statusBadge.textContent = b.statusText || (b.isTerminalLayover ? t('veh.layover') : isEst ? t('veh.estimated') : t('veh.gpsLive'));
        statusBadge.className = `telemetry-status-badge ${isEst ? 'estimated' : ''}`;
      }
    }

    if (radarDot) {
      radarDot.className = `telemetry-live-radar ${isGhost ? 'ghost' : (isEst ? 'dead-zone' : '')}`;
    }
  },

  // ==========================================
  // 5. ROUTE PROGRESSION TIMELINE (UNIVERSAL)
  // ==========================================

  renderRouteTimeline(lineData, activeTargetId) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('corridor-timeline-container');
    const titleEl = document.getElementById('corridor-title-text');

    if (titleEl) {
      titleEl.textContent = t('timeline.title', { code: lineData.code || lineData.id || '', name: lineData.name || '' });
    }

    if (!container) return;

    const isBoth = this.activeDirection === 'both' || lineData.direction === 'both';
    const allDirs = (isBoth && lineData.allDirections && lineData.allDirections.length > 1) 
      ? lineData.allDirections 
      : ((isBoth && lineData.secondaryStops && lineData.secondaryStops.length > 0)
          ? [
              { dirId: '1', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
              { dirId: '0', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
            ]
          : null);

    const routeKey = `${lineData.id || this.activeLineId}_${this.activeDirection}`;

    if (isBoth && allDirs && allDirs.length > 1) {
      container.classList.add('multi-dir-grid');
      const activeBuses = lineData.activeBuses || [];
      const existingTracks = container.querySelectorAll('.corridor-timeline-track');
      const savedScrolls = Array.from(existingTracks).map(t => t.scrollLeft);

      // In-place DOM update when tracking the same multi-direction route
      if (existingTracks.length === allDirs.length && container.dataset.routeKey === routeKey) {
        allDirs.forEach((d, dIdx) => {
          const track = existingTracks[dIdx];
          if (!track) return;
          const dirStops = d.stops || [];
          const dirBuses = activeBuses.filter(b => String(b.direction) === String(d.dirId) || (b.destination && b.destination.toLowerCase().includes(d.name.toLowerCase().substring(0, 8))));
          const primaryBus = dirBuses[0] || null;
          const stepEls = track.querySelectorAll('.corridor-step');
          if (stepEls.length !== dirStops.length) return;

          dirStops.forEach((s, idx) => {
            const stepEl = stepEls[idx];
            if (!stepEl) return;
            const sId = String(s.id || s.mouteStopId || s.code);
            const isTarget = sId === String(activeTargetId);
            const busOnStop = dirBuses.find(b => b.fromSeq === s.seq || b.toSeq === s.seq);
            const isPassed = primaryBus && s.seq < (primaryBus.fromSeq || 0);

            let nodeClass = 'step-node';
            let iconContent = `${s.seq || idx + 1}`;

            if (busOnStop) {
              nodeClass += ' has-bus';
              iconContent = '🚌';
            } else if (isPassed) {
              nodeClass += ' passed';
              iconContent = '✓';
            } else if (isTarget) {
              nodeClass += ' target';
              iconContent = '⭐';
            }

            const expectedClass = `corridor-step ${isPassed ? 'passed' : ''}`;
            if (stepEl.className !== expectedClass) stepEl.className = expectedClass;

            const nodeEl = stepEl.querySelector('.step-node');
            if (nodeEl) {
              if (nodeEl.className !== nodeClass) nodeEl.className = nodeClass;
              const span = nodeEl.querySelector('span');
              if (span && span.textContent !== iconContent) span.textContent = iconContent;
            }
          });
          this.updateTimelineScrollButtons(track);
        });
        return;
      }

      container.dataset.routeKey = routeKey;
      container.innerHTML = allDirs.map((d, dIdx) => {
        const dirStops = d.stops || [];
        const dirBuses = activeBuses.filter(b => String(b.direction) === String(d.dirId) || (b.destination && b.destination.toLowerCase().includes(d.name.toLowerCase().substring(0, 8))));
        const primaryBus = dirBuses[0] || null;

        return `
          <div class="timeline-dir-section">
            <div class="timeline-dir-header">
              <div class="timeline-dir-header-title">
                <span class="timeline-dir-icon">${dIdx === 0 ? '➔' : '⬅'}</span>
                <strong>${this.esc(d.name)}</strong>
                <span class="timeline-dir-badge">${this.esc(t('stops.count', { n: dirStops.length }))}</span>
              </div>
              <button type="button" class="btn-timeline-select-dir" data-dir-id="${this.esc(d.dirId)}" title="${this.esc(t('timeline.onlyDirTitle', { name: d.name }))}">
                <span>${this.esc(t('timeline.onlyDir'))}</span>
                <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
              </button>
            </div>
            <div class="corridor-timeline-wrapper">
              <button type="button" class="btn-timeline-scroll btn-timeline-scroll-left" title="${this.esc(t('timeline.scrollLeft'))}" aria-label="${this.esc(t('timeline.scrollLeft'))}">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="15 18 9 12 15 6"/></svg>
              </button>
              <div class="corridor-timeline-track">
                ${dirStops.map((s, idx) => {
                  const sId = String(s.id || s.mouteStopId || s.code);
                  const isTarget = sId === String(activeTargetId);
                  const busOnStop = dirBuses.find(b => b.fromSeq === s.seq || b.toSeq === s.seq);
                  const isPassed = primaryBus && s.seq < (primaryBus.fromSeq || 0);

                  let nodeClass = 'step-node';
                  let iconContent = `${s.seq || idx + 1}`;

                  if (busOnStop) {
                    nodeClass += ' has-bus';
                    iconContent = '🚌';
                  } else if (isPassed) {
                    nodeClass += ' passed';
                    iconContent = '✓';
                  } else if (isTarget) {
                    nodeClass += ' target';
                    iconContent = '⭐';
                  }

                  return `
                    <div class="corridor-step ${isPassed ? 'passed' : ''}" data-target-id="${sId}" style="cursor:pointer;" title="${this.esc(t('timeline.pinStop', { name: s.name }))}">
                      <div class="${nodeClass}">
                        <span>${iconContent}</span>
                      </div>
                      <div class="step-info">
                        <span class="step-name">${this.esc(s.name)}</span>
                        <span class="step-zone">#${s.seq || idx + 1} • ${this.esc(s.zone || t('stop.fallbackName'))}</span>
                      </div>
                    </div>
                  `;
                }).join('')}
              </div>
              <button type="button" class="btn-timeline-scroll btn-timeline-scroll-right" title="${this.esc(t('timeline.scrollRight'))}" aria-label="${this.esc(t('timeline.scrollRight'))}">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
              </button>
            </div>
          </div>
        `;
      }).join('');

      const newTracks = container.querySelectorAll('.corridor-timeline-track');
      newTracks.forEach((t, idx) => {
        if (savedScrolls[idx]) t.scrollLeft = savedScrolls[idx];
        this.updateTimelineScrollButtons(t);
      });
    } else {
      container.classList.remove('multi-dir-grid');
      const stops = lineData.stops || [];
      if (stops.length === 0) return;

      const activeBuses = lineData.activeBuses || [];
      const primaryBus = activeBuses[0] || null;

      const existingTrack = container.querySelector('.corridor-timeline-track');
      const existingSteps = existingTrack ? existingTrack.querySelectorAll('.corridor-step') : [];

      // In-place DOM update when tracking the same line & direction (zero DOM destruction, preserves scrollLeft completely)
      if (existingTrack && existingSteps.length === stops.length && container.dataset.routeKey === routeKey) {
        stops.forEach((s, idx) => {
          const stepEl = existingSteps[idx];
          if (!stepEl) return;
          const sId = String(s.id || s.mouteStopId || s.code);
          const isTarget = sId === String(activeTargetId);
          const busOnStop = activeBuses.find(b => b.fromSeq === s.seq || b.toSeq === s.seq);
          const isPassed = primaryBus && s.seq < (primaryBus.fromSeq || 0);

          let nodeClass = 'step-node';
          let iconContent = `${s.seq || idx + 1}`;

          if (busOnStop) {
            nodeClass += ' has-bus';
            iconContent = '🚌';
          } else if (isPassed) {
            nodeClass += ' passed';
            iconContent = '✓';
          } else if (isTarget) {
            nodeClass += ' target';
            iconContent = '⭐';
          }

          const expectedClass = `corridor-step ${isPassed ? 'passed' : ''}`;
          if (stepEl.className !== expectedClass) stepEl.className = expectedClass;

          const nodeEl = stepEl.querySelector('.step-node');
          if (nodeEl) {
            if (nodeEl.className !== nodeClass) nodeEl.className = nodeClass;
            const span = nodeEl.querySelector('span');
            if (span && span.textContent !== iconContent) span.textContent = iconContent;
          }
        });
        this.updateTimelineScrollButtons(existingTrack);
        return;
      }

      // Initial or route-change render: preserve prior scroll position if any
      const savedScroll = existingTrack ? existingTrack.scrollLeft : 0;
      container.dataset.routeKey = routeKey;
      container.innerHTML = `
        <div class="corridor-timeline-wrapper">
          <button type="button" class="btn-timeline-scroll btn-timeline-scroll-left" title="${this.esc(t('timeline.scrollLeft'))}" aria-label="${this.esc(t('timeline.scrollLeft'))}">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="15 18 9 12 15 6"/></svg>
          </button>
          <div class="corridor-timeline-track">
            ${stops.map((s, idx) => {
              const sId = String(s.id || s.mouteStopId || s.code);
              const isTarget = sId === String(activeTargetId);
              const busOnStop = activeBuses.find(b => b.fromSeq === s.seq || b.toSeq === s.seq);
              const isPassed = primaryBus && s.seq < (primaryBus.fromSeq || 0);

              let nodeClass = 'step-node';
              let iconContent = `${s.seq || idx + 1}`;

              if (busOnStop) {
                nodeClass += ' has-bus';
                iconContent = '🚌';
              } else if (isPassed) {
                nodeClass += ' passed';
                iconContent = '✓';
              } else if (isTarget) {
                nodeClass += ' target';
                iconContent = '⭐';
              }

              return `
                <div class="corridor-step ${isPassed ? 'passed' : ''}" data-target-id="${sId}" style="cursor:pointer;" title="${this.esc(t('timeline.pinStop', { name: s.name }))}">
                  <div class="${nodeClass}">
                    <span>${iconContent}</span>
                  </div>
                  <div class="step-info">
                    <span class="step-name">${this.esc(s.name)}</span>
                    <span class="step-zone">#${s.seq || idx + 1} • ${this.esc(s.zone || t('stop.fallbackName'))}</span>
                  </div>
                </div>
              `;
            }).join('')}
          </div>
          <button type="button" class="btn-timeline-scroll btn-timeline-scroll-right" title="${this.esc(t('timeline.scrollRight'))}" aria-label="${this.esc(t('timeline.scrollRight'))}">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
          </button>
        </div>
      `;

      const newTrack = container.querySelector('.corridor-timeline-track');
      if (newTrack) {
        if (savedScroll > 0) newTrack.scrollLeft = savedScroll;
        this.updateTimelineScrollButtons(newTrack);
      }
    }
  },

  updateTimelineScrollButtons(track) {
    if (!track) return;
    const wrapper = track.closest('.corridor-timeline-wrapper');
    if (!wrapper) return;
    const leftBtn = wrapper.querySelector('.btn-timeline-scroll-left');
    const rightBtn = wrapper.querySelector('.btn-timeline-scroll-right');
    const canScroll = track.scrollWidth > track.clientWidth + 2;
    if (leftBtn) {
      const atStart = track.scrollLeft <= 5 || !canScroll;
      leftBtn.classList.toggle('is-disabled', atStart);
    }
    if (rightBtn) {
      const atEnd = Math.ceil(track.scrollLeft + track.clientWidth) >= (track.scrollWidth - 5) || !canScroll;
      rightBtn.classList.toggle('is-disabled', atEnd);
    }
  },

  // ==========================================
  // 6. STOPS BROWSER & SELECTOR (UNIVERSAL)
  // ==========================================

  populateSelect(selectId, lineDataOrStops, selectedId) {
    const select = document.getElementById(selectId);
    if (!select) return;

    // Avoid rebuilding <select> options on 20-30s polling ticks when the stop
    // list hasn't changed, which otherwise snaps shut an open native dropdown.
    const lang = window.ArriboI18n?.getLang?.() || 'ca';
    let fp = `${lang}|${this.activeLineId}|${this.activeDirection}|`;
    if (lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops)) {
      const sArr = lineDataOrStops.stops || [];
      fp += `${sArr.length}:${sArr[0]?.id || sArr[0]?.code || ''}:${sArr[sArr.length - 1]?.id || sArr[sArr.length - 1]?.code || ''}:${(lineDataOrStops.allDirections || []).length}`;
    } else if (Array.isArray(lineDataOrStops)) {
      fp += `${lineDataOrStops.length}:${lineDataOrStops[0]?.id || lineDataOrStops[0]?.code || ''}`;
    }
    if (select._lastPopulateFp === fp) {
      if (selectedId !== undefined && selectedId !== null && select.value !== String(selectedId)) {
        select.value = String(selectedId);
      }
      return;
    }
    select._lastPopulateFp = fp;

    if (lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops)) {
      const lineData = lineDataOrStops;
      const isBoth = this.activeDirection === 'both' || lineData.direction === 'both';
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      const allDirs = (isBoth && lineData.allDirections && lineData.allDirections.length > 1) 
        ? lineData.allDirections 
        : ((isBoth && lineData.secondaryStops && lineData.secondaryStops.length > 0)
            ? [
                { dirId: '1', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '0', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null);

      if (isBoth && allDirs) {
        const prefDir = this._lastSingleDir ? String(this._lastSingleDir) : null;
        const hasPrefMatch = prefDir && allDirs.some(d => String(d.dirId ?? d.id) === prefDir && (d.stops || []).some(s => String(s.mouteStopId || s.id || s.code) === String(selectedId)));
        let selectedAssigned = false;
        select.innerHTML = allDirs.map(d => {
          const dId = String(d.dirId ?? d.id ?? '');
          const dirName = d.name || t('app.dirN', { id: d.dirId });
          const options = (d.stops || []).map(s => {
            const id = String(s.mouteStopId || s.id || s.code);
            const isSel = !selectedAssigned && id === String(selectedId) && (!hasPrefMatch || dId === prefDir);
            if (isSel) selectedAssigned = true;
            return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
          }).join('');
          return `<optgroup label="${this.esc(dirName)}">${options}</optgroup>`;
        }).join('');
        return;
      }

      const stops = lineData.stops || [];
      select.innerHTML = stops.map(s => {
        const id = String(s.mouteStopId || s.id || s.code);
        const isSel = id === String(selectedId);
        return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
      }).join('');
      return;
    }

    const stops = Array.isArray(lineDataOrStops) ? lineDataOrStops : [];
    select.innerHTML = stops.map(s => {
      const id = String(s.mouteStopId || s.id || s.code);
      const isSel = id === String(selectedId);
      return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
    }).join('');
  },

  setStopsViewMode(mode) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this.stopsViewMode = mode;
    const listBtn = document.getElementById('btn-stops-mode-list');
    const schematicBtn = document.getElementById('btn-stops-mode-schematic');
    const schedBtn = document.getElementById('btn-stops-mode-schedule');
    const listScroll = document.getElementById('stops-list-scroll');
    const schematicScroll = document.getElementById('stops-schematic-scroll');
    const schedScroll = document.getElementById('stops-schedule-scroll');
    const searchWrapper = document.querySelector('.stops-search-wrapper');
    const searchInput = document.getElementById('stop-search-input');

    const setActive = (btn, on) => {
      if (!btn) return;
      btn.classList.toggle('active', on);
      btn.setAttribute('aria-selected', on ? 'true' : 'false');
    };
    setActive(schematicBtn, mode === 'schematic');
    setActive(listBtn, mode === 'list');
    setActive(schedBtn, mode === 'schedule');

    if (mode === 'schedule') {
      if (listScroll) listScroll.style.display = 'none';
      if (schematicScroll) schematicScroll.style.display = 'none';
      if (schedScroll) schedScroll.hidden = false;
      if (searchWrapper) searchWrapper.hidden = true;
      this.loadLineSchedule();
      return;
    }

    if (schedScroll) schedScroll.hidden = true;
    if (searchWrapper) searchWrapper.hidden = false;

    if (mode === 'schematic') {
      if (listScroll) listScroll.style.display = 'none';
      if (schematicScroll) schematicScroll.style.display = 'block';
      if (searchInput) {
        searchInput.style.display = 'block';
        searchInput.placeholder = t('stops.searchSchematic');
        if (searchInput.value) this.filterSchematicStops(searchInput.value.toLowerCase().trim());
      }
      this.renderSchematicThermometer(this.activeLineData, this.activeLineId);
    } else {
      if (schematicScroll) schematicScroll.style.display = 'none';
      if (listScroll) listScroll.style.display = 'block';
      if (searchInput) {
        searchInput.style.display = 'block';
        searchInput.placeholder = t('stops.searchList');
        if (searchInput.value) this.filterListStops(searchInput.value.toLowerCase().trim());
      }
    }
  },

  isMapWidthExpanded() {
    const explorerGrid = document.querySelector('.explorer-grid');
    return Boolean(explorerGrid && explorerGrid.classList.contains('expanded-width'));
  },

  getActiveScheduleContainer() {
    return this.isMapWidthExpanded()
      ? document.getElementById('stops-schedule-scroll')
      : document.getElementById('line-schedule-under-map');
  },

  syncSchedulePlacement() {
    const expanded = this.isMapWidthExpanded();
    const underCard = document.getElementById('line-schedule-card');
    const schedTabBtn = document.getElementById('btn-stops-mode-schedule');
    if (underCard) underCard.hidden = expanded;
    if (schedTabBtn) schedTabBtn.hidden = !expanded;
    if (!expanded && this.stopsViewMode === 'schedule') {
      this.setStopsViewMode('schematic');
    }
    if (this._scheduleData) {
      this.renderLineSchedule();
    }
  },

  async loadLineSchedule(stopId = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const box = this.getActiveScheduleContainer();
    if (!box || !this.activeLineId) return;
    const reqStop = stopId !== null ? String(stopId) : (this._scheduleStopId || '');
    const reqLine = this.activeLineId;
    if (this._scheduleData && this._scheduleData._reqLine === reqLine && this._scheduleStopId === reqStop) {
      this.renderLineSchedule();
      return;
    }
    this._scheduleStopId = reqStop;
    box.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.loading'))}</div>`;
    try {
      const qs = reqStop ? `?stopId=${encodeURIComponent(reqStop)}` : '';
      const resp = await fetch(`/api/line/${encodeURIComponent(reqLine)}/schedule${qs}`);
      const json = await resp.json();
      if (this.activeLineId !== reqLine) return;
      const targetBox = this.getActiveScheduleContainer();
      if (!targetBox) return;
      if (!json?.success || !json.data || !Array.isArray(json.data.directions) || json.data.directions.length === 0) {
        targetBox.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.unavailable'))}</div>`;
        return;
      }
      json.data._reqLine = reqLine;
      this._scheduleData = json.data;
      if (!this._scheduleDayType) {
        this._scheduleDayType = json.data.todayDayType || 'weekday';
      }
      if (!this._scheduleDir || !json.data.directions.some(d => String(d.direction) === String(this._scheduleDir))) {
        const matchActive = json.data.directions.find(d => String(d.direction) === String(this.activeDirection));
        this._scheduleDir = String((matchActive || json.data.directions[0]).direction);
      }
      this.renderLineSchedule();
    } catch {
      const targetBox = this.getActiveScheduleContainer();
      if (this.activeLineId === reqLine && targetBox) {
        targetBox.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.unavailable'))}</div>`;
      }
    }
  },

  renderLineSchedule() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const box = this.getActiveScheduleContainer();
    const data = this._scheduleData;
    if (!box || !data || !Array.isArray(data.directions) || data.directions.length === 0) return;

    const dirObj = data.directions.find(d => String(d.direction) === String(this._scheduleDir)) || data.directions[0];
    const dayKey = this._scheduleDayType || data.todayDayType || 'weekday';
    const dayInfo = (dirObj.days && dirObj.days[dayKey]) || { times: [], count: 0 };

    const dayOrder = [
      { key: 'weekday', label: t('schedule.weekdayShort') },
      { key: 'saturday', label: t('schedule.saturday') },
      { key: 'sunday', label: t('schedule.sundayShort') }
    ];

    const dayTabsHtml = dayOrder.map(d => {
      const cnt = dirObj.days?.[d.key]?.count || 0;
      const active = d.key === dayKey ? ' active' : '';
      return `<button type="button" class="sched-seg-btn${active}" data-sched-day="${d.key}"><span>${this.esc(d.label)}</span><span class="sched-seg-count">${cnt}</span></button>`;
    }).join('');

    const dirOptionsHtml = data.directions.map(d => {
      const sel = String(d.direction) === String(dirObj.direction) ? ' selected' : '';
      return `<option value="${this.esc(String(d.direction))}"${sel}>→ ${this.esc(this.localizeDirName(d.name || d.direction))}</option>`;
    }).join('');

    const selStopId = dirObj.selectedStop?.id ? String(dirObj.selectedStop.id) : '';
    const stopOptionsHtml = (dirObj.stops || []).map((st, idx) => {
      const sel = String(st.id) === selStopId ? ' selected' : '';
      return `<option value="${this.esc(String(st.id))}"${sel}>#${idx + 1} ${this.esc(st.name)}</option>`;
    }).join('');

    let headwayText = '—';
    if (dayInfo.avgHeadwayMin) {
      const mins = Math.round(dayInfo.avgHeadwayMin);
      if (mins >= 60) {
        const h = Math.floor(mins / 60);
        const rem = mins % 60;
        headwayText = rem > 0 ? t('schedule.everyHM', { h, m: rem }) : t('schedule.everyH', { h });
      } else {
        headwayText = t('schedule.everyMin', { m: mins });
      }
    }

    const kpisHtml = `
      <div class="sched-kpis">
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.first'))}</span><span class="sched-kpi-val">${this.esc(dayInfo.first || '—')}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.last'))}</span><span class="sched-kpi-val">${this.esc(dayInfo.last || '—')}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.trips'))}</span><span class="sched-kpi-val">${dayInfo.count || 0}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.headway'))}</span><span class="sched-kpi-val">${this.esc(headwayText)}</span></div>
      </div>`;

    const expiredHtml = data.calendarExpired
      ? `<div class="sched-note">${this.esc(t('schedule.expiredNote'))}</div>`
      : '';

    let gridHtml = '';
    const times = Array.isArray(dayInfo.times) ? dayInfo.times : [];
    if (times.length === 0) {
      gridHtml = `<div class="sched-empty">${this.esc(t('schedule.noService'))}</div>`;
    } else {
      const now = new Date();
      const nowMins = now.getHours() * 60 + now.getMinutes();
      const highlightToday = dayKey === data.todayDayType;
      let nextIdx = -1;
      if (highlightToday) {
        nextIdx = times.findIndex(hhmm => {
          const [h, m] = hhmm.split(':').map(Number);
          return Number.isFinite(h) && Number.isFinite(m) && (h * 60 + m) >= nowMins;
        });
      }
      const byHour = [];
      const hourMap = new Map();
      times.forEach((hhmm, idx) => {
        const hh = hhmm.slice(0, 2);
        if (!hourMap.has(hh)) {
          const row = { hh, items: [] };
          hourMap.set(hh, row);
          byHour.push(row);
        }
        hourMap.get(hh).items.push({ hhmm, isNext: idx === nextIdx });
      });
      const multiCol = !this.isMapWidthExpanded() && byHour.length >= 6 ? ' sched-grid-wide' : '';
      gridHtml = `<div class="sched-grid${multiCol}">${byHour.map(row => `
        <div class="sched-hour-row">
          <span class="sched-hour-label">${this.esc(row.hh)}h</span>
          <div class="sched-mins">${row.items.map(it =>
            `<span class="sched-time-chip${it.isNext ? ' is-next' : ''}"${it.isNext ? ` title="${this.esc(t('schedule.nextBadge'))}"` : ''}>${this.esc(it.hhmm)}</span>`
          ).join('')}</div>
        </div>`).join('')}</div>`;
    }

    const dirControlHtml = data.directions.length > 1
      ? `<div class="sched-field">
          <label class="sched-field-label" for="sched-dir-select">${this.esc(t('schedule.dirLabel'))}</label>
          <select id="sched-dir-select" class="sched-select">${dirOptionsHtml}</select>
        </div>`
      : '';

    box.innerHTML = `
      <div class="sched-toolbar">
        <div class="sched-day-segment" role="tablist">${dayTabsHtml}</div>
        <div class="sched-controls-row${data.directions.length > 1 ? ' has-dir' : ''}">
          ${dirControlHtml}
          <div class="sched-field">
            <label class="sched-field-label" for="sched-stop-select">${this.esc(t('schedule.stopLabel'))}</label>
            <select id="sched-stop-select" class="sched-select">${stopOptionsHtml}</select>
          </div>
        </div>
      </div>
      ${kpisHtml}
      ${expiredHtml}
      ${gridHtml}`;

    box.querySelectorAll('[data-sched-day]').forEach(btn => {
      btn.addEventListener('click', () => {
        this._scheduleDayType = btn.dataset.schedDay;
        this.renderLineSchedule();
      });
    });
    const dirSel = box.querySelector('#sched-dir-select');
    if (dirSel) {
      dirSel.addEventListener('change', () => {
        this._scheduleDir = dirSel.value;
        this._scheduleStopId = '';
        this.renderLineSchedule();
      });
    }
    const sel = box.querySelector('#sched-stop-select');
    if (sel) {
      sel.addEventListener('change', () => {
        this.loadLineSchedule(sel.value);
      });
    }
  },

  filterSchematicStops(q) {
    const blocks = document.querySelectorAll('#stops-schematic-scroll .schematic-stop-block');
    const clearBtn = document.getElementById('btn-clear-stop-search');
    if (clearBtn) clearBtn.style.display = q ? 'flex' : 'none';

    if (!q) {
      blocks.forEach(b => {
        b.classList.remove('schematic-match', 'schematic-dimmed');
      });
      return;
    }

    let firstMatch = null;
    blocks.forEach(block => {
      const name = (block.querySelector('.schematic-stop-name')?.textContent || '').toLowerCase();
      const meta = (block.querySelector('.schematic-stop-meta')?.textContent || '').toLowerCase();
      const stopId = String(block.querySelector('.schematic-station-item')?.getAttribute('data-stop-id') || '').toLowerCase();
      
      const isMatch = name.includes(q) || meta.includes(q) || stopId.includes(q);
      if (isMatch) {
        block.classList.add('schematic-match');
        block.classList.remove('schematic-dimmed');
        if (!firstMatch) firstMatch = block;
      } else {
        block.classList.remove('schematic-match');
        block.classList.add('schematic-dimmed');
      }
    });

    if (firstMatch) {
      firstMatch.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }
  },

  filterListStops(q) {
    const clearBtn = document.getElementById('btn-clear-stop-search');
    if (clearBtn) clearBtn.style.display = q ? 'flex' : 'none';

    const sections = document.querySelectorAll('#stops-list-scroll .stops-dir-section');
    if (sections.length > 0) {
      sections.forEach(sec => {
        let visibleInSec = 0;
        sec.querySelectorAll('.stop-row-item').forEach(row => {
          const text = row.textContent.toLowerCase();
          const matches = !q || text.includes(q);
          row.style.display = matches ? 'flex' : 'none';
          if (matches) visibleInSec++;
        });
        sec.style.display = (visibleInSec > 0 || !q) ? 'flex' : 'none';
      });
    } else {
      document.querySelectorAll('#stops-list-scroll .stop-row-item').forEach(row => {
        const text = row.textContent.toLowerCase();
        row.style.display = (!q || text.includes(q)) ? 'flex' : 'none';
      });
    }
  },

  shareLiveBus(vehicleId) {
    if (!vehicleId) return;
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const line = this.activeLineData || {};
    const lineCode = line.code || (this.activeLineId ? `L${this.activeLineId}` : '');
    const lineHash = `l${this.activeLineId}`;
    
    // Dynamically derive current origin and pathname (works on 87.106.33.66:3000, localhost, or domain)
    const origin = window.location.origin || `${window.location.protocol}//${window.location.host}`;
    const shareUrl = `${origin}${window.location.pathname}#${lineHash}?bus=${encodeURIComponent(vehicleId)}`;

    const shareTitle = `Arribo! — Bus #${vehicleId} (${lineCode})`;
    const shareText = t('app.shareText', { id: vehicleId, line: lineCode });

    if (navigator.share && /mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
      navigator.share({
        title: shareTitle,
        text: shareText,
        url: shareUrl
      }).then(() => {
        this.showToast(t('app.shareDone'));
      }).catch((err) => {
        if (err.name !== 'AbortError') {
          this.copyToClipboard(shareUrl, t('app.shareCopiedBus', { id: vehicleId }));
        }
      });
    } else {
      this.copyToClipboard(shareUrl, t('app.shareCopied'));
    }
  },


  processPendingSharedFocus(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (this.pendingDirection && this.pendingDirection !== this.activeDirection) {
      const targetDir = this.pendingDirection;
      this.pendingDirection = null;
      this.switchLine(this.activeLineId, targetDir);
      return;
    }

    if (this.pendingFocusBusId) {
      const busId = this.pendingFocusBusId;
      this.pendingFocusBusId = null;
      setTimeout(() => {
        const found = (this.activeBuses || []).find(b => 
          String(b.vehicleId || b.tripId || '').trim() === String(busId).trim() ||
          String(b.vehicleId || '').replace(/[^0-9]/g, '') === String(busId).replace(/[^0-9]/g, '')
        );
        if (found) {
          const vId = found.vehicleId || found.tripId;
          this.focusBusOnMap(vId, { lat: found.lat, lon: found.lon });
          this.mapController?.openBusPopup(vId);
          this.highlightSchematicBus(vId);
          this.showToast(t('app.focusBusLive', { id: vId, line: lData?.code || t('timeline.lineFallback') }));
        } else {
          this.showToast(t('app.focusBusNotFound', { id: busId }));
        }
      }, 400);
    }

    if (this.pendingFocusStopId) {
      const rawTarget = this.pendingFocusStopId;
      const targetQuery = rawTarget.toLowerCase().trim();
      this.pendingFocusStopId = null;
      setTimeout(() => {
        const stopObj = (this.allStops || []).find(s => 
          String(s.id || '').toLowerCase() === targetQuery ||
          String(s.code || '').toLowerCase() === targetQuery ||
          String(s.name || '').toLowerCase() === targetQuery ||
          String(s.name || '').toLowerCase().includes(targetQuery) ||
          targetQuery.includes(String(s.name || '').toLowerCase())
        );

        const sId = stopObj ? String(stopObj.id || stopObj.code) : rawTarget;
        const sName = stopObj?.name || rawTarget;
        this.setTargetStop(sId);

        if (stopObj && stopObj.lat && stopObj.lon) {
          this.mapController?.focusTargetStop(stopObj.lat, stopObj.lon);
          this.inspectStop(sId, sName);
        }

        const sBlock = document.querySelector(`.schematic-stop-block [data-stop-id="${sId}"]`);
        if (sBlock) {
          sBlock.scrollIntoView({ behavior: 'smooth', block: 'center' });
        }
      }, 400);
    }

    if (this.pendingSearchQuery) {
      const q = this.pendingSearchQuery;
      this.pendingSearchQuery = null;
      const searchInput = document.getElementById('stop-search-input');
      if (searchInput) {
        searchInput.value = q;
        if (this.stopsViewMode === 'schematic') {
          this.filterSchematicStops(q);
        } else {
          this.filterListStops(q);
        }
      }
    }
  },

  highlightSchematicBus(busId) {
    if (!busId) return;
    const chips = document.querySelectorAll(`.schematic-bus-chip[data-vehicle-id="${busId}"]`);
    if (chips.length > 0) {
      chips.forEach(chip => {
        chip.classList.add('spotlight-active');
        chip.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      });
      setTimeout(() => {
        chips.forEach(chip => chip.classList.remove('spotlight-active'));
      }, 6000);
    }
  },

  renderSingleSchematicTrack({ stops, dirName, dirId, lineColor, lineCode, activeVehicles, currentTargetId, isHubStop, isBoth, dirIndex }) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (!stops || stops.length === 0) {
      return `
        <div class="schematic-dir-section" id="schematic-group-${dirId}">
          <div class="stops-dir-header" style="border-left-color:${this.esc(lineColor)};">
            <strong class="stops-dir-name">${this.esc(dirName)}</strong>
          </div>
          <div style="text-align:center; padding:1.5rem; color:var(--text-muted); font-size:0.8rem;">${this.esc(t('timeline.noStopsDir'))}</div>
        </div>
      `;
    }

    // Map each vehicle to its nearest stop or segment along this direction
    const dockedBusesByStop = new Map();
    const transitBusesBySegment = new Map();

    activeVehicles.forEach(b => {
      const bLat = parseFloat(b.latitude ?? b.lat);
      const bLon = parseFloat(b.longitude ?? b.lon);
      if (!Number.isFinite(bLat) || !Number.isFinite(bLon)) return;

      let closestIdx = -1;
      let minDistance = Infinity;

      for (let i = 0; i < stops.length; i++) {
        const s = stops[i];
        const sLat = parseFloat(s.latitude ?? s.lat ?? (s.coords && s.coords.lat));
        const sLon = parseFloat(s.longitude ?? s.lon ?? (s.coords && s.coords.lon));
        if (!Number.isFinite(sLat) || !Number.isFinite(sLon)) continue;

        const dLat = (bLat - sLat) * 111320;
        const dLon = (bLon - sLon) * 111320 * Math.cos(bLat * Math.PI / 180);
        const dist = Math.sqrt(dLat * dLat + dLon * dLon);

        if (dist < minDistance) {
          minDistance = dist;
          closestIdx = i;
        }
      }

      if (closestIdx !== -1) {
        if (minDistance <= 70) {
          // Bus is docked at stop
          if (!dockedBusesByStop.has(closestIdx)) dockedBusesByStop.set(closestIdx, []);
          dockedBusesByStop.get(closestIdx).push({ ...b, dist: minDistance });
        } else {
          // Bus is progressing along segment between stops
          const segIdx = (closestIdx < stops.length - 1) ? closestIdx : Math.max(0, closestIdx - 1);
          if (!transitBusesBySegment.has(segIdx)) transitBusesBySegment.set(segIdx, []);
          transitBusesBySegment.get(segIdx).push({ ...b, dist: minDistance });
        }
      }
    });

    const dirIcon = dirIndex === 0 ? '➔' : (dirIndex === 1 ? '⬅' : '⇄');

    let html = `
      <div class="schematic-dir-section" id="schematic-group-${dirId}">
        <div class="stops-dir-header" style="border-left-color:${this.esc(lineColor)};">
          <div class="stops-dir-header-info">
            <div class="stops-dir-header-title-row">
              <span class="stops-dir-icon">${dirIcon}</span>
              <strong class="stops-dir-name">${this.esc(dirName)}</strong>
              <span class="stops-dir-count-pill">${this.esc(t('stops.count', { n: stops.length }))}</span>
              <span class="schematic-bus-active-count">
                ${CANONICAL_BUS_ICON_SVG} ${this.esc(t(activeVehicles.length === 1 ? 'timeline.activeOne' : 'timeline.activeMany', { n: activeVehicles.length }))}
              </span>
            </div>
          </div>
          ${isBoth ? `
            <button type="button" class="btn-select-dir-view" data-dir-id="${dirId}" title="${this.esc(t('timeline.filterDirTitle'))}">
              <span>${this.esc(t('timeline.filterDir'))}</span>
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
            </button>
          ` : ''}
        </div>

        <div class="schematic-spine-wrapper">
          <div class="schematic-spine-line" style="background:${this.esc(lineColor)};"></div>
    `;

    stops.forEach((s, idx) => {
      const sId = String(s.mouteStopId || s.id || s.code);
      const isTarget = sId === String(currentTargetId);
      const hub = isHubStop(s);
      const isFirst = idx === 0;
      const isLast = idx === stops.length - 1;
      const isTerminus = isFirst || isLast;
      const isCancelled = Boolean(s.isCancelled);

      const dockedBuses = dockedBusesByStop.get(idx) || [];
      const transitBuses = transitBusesBySegment.get(idx) || [];

      html += `
        <div class="schematic-stop-block">
          <div class="schematic-station-item ${isTarget ? 'is-target' : ''} ${hub ? 'is-hub' : ''} ${isTerminus ? 'is-terminus' : ''}" data-stop-id="${this.esc(sId)}" data-stop-name="${this.esc(s.name)}" data-dir-id="${dirId}">
            <div class="schematic-node-col" aria-hidden="true">
              <div class="schematic-node-circle ${hub ? 'hub-circle' : ''} ${isTarget ? 'target-circle' : ''} ${isCancelled ? 'cancelled-circle' : ''}" style="border-color:${this.esc(lineColor)};">
                ${hub ? `<span class="schematic-node-hub-icon">${hub.icon}</span>` : `<span class="schematic-node-num">${idx + 1}</span>`}
              </div>
            </div>

            <div class="schematic-content-col">
              <button type="button" class="schematic-station-btn" data-stop-id="${this.esc(sId)}" data-stop-name="${this.esc(s.name)}" data-dir-id="${dirId}">
                <span class="schematic-stop-name-row">
                  <span class="schematic-stop-name ${isCancelled ? 'is-cancelled' : ''}">${this.esc(s.name)}</span>
                  ${isTarget ? `<span class="schematic-target-badge">⭐ ${this.esc(t('stop.selected'))}</span>` : ''}
                  ${isCancelled ? `<span class="schematic-cancelled-badge">${this.esc(t(s.divertedBy ? 'timeline.divertedBadge' : 'timeline.cancelledBadge'))}</span>` : ''}
                </span>

                ${hub ? `
                  <span class="schematic-hub-badge">
                    <span>${hub.icon}</span>
                    <span>${this.esc(hub.label)}</span>
                  </span>
                ` : ''}

                <span class="schematic-stop-meta">
                  <span>#${this.esc(s.code || sId)}</span>
                  ${s.zone ? `<span>• ${this.esc(s.zone)}</span>` : ''}
                </span>
              </button>

              ${dockedBuses.length > 0 ? `
                <div class="schematic-docked-buses-container">
                  ${dockedBuses.map(b => {
                    const hasDelay = b.delayMins !== undefined && b.delayMins !== null;
                    const delayClass = !hasDelay ? 'delay-neutral' : ((b.delayMins > 3) ? 'delay-late' : (b.delayMins > 0 ? 'delay-warning' : 'delay-on-time'));
                    const badgeText = hasDelay
                      ? (b.delayBadgeText || (b.delayMins > 0 ? `+${b.delayMins} min` : t('timeline.onTime')))
                      : (b.isRealTime ? t('map.popup.statusLive') : t('map.popup.statusEstimated'));
                    const chipId = b.vehicleRef || b.vehicleId;
                    const isHybrid = Boolean(b.isHybrid || b.propulsion === 'hybrid');
                    // Only a sourced fact gets a chip (see the fleet registry in app/schedules.go).
                    const ecoBadge = b.propulsionBadge || (isHybrid ? t('timeline.hybridEco') : '');
                    return `
                      <div class="schematic-bus-chip docked ${delayClass}" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${b.latitude || b.lat}" data-lon="${b.longitude || b.lon}">
                        <button type="button" class="schematic-bus-chip-main" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${b.latitude || b.lat}" data-lon="${b.longitude || b.lon}" title="${this.esc(t('timeline.centreBusTitle'))}">
                          <span class="schematic-bus-pulse-dot"></span>
                          <strong class="schematic-bus-id">#${this.esc(chipId)}</strong>
                          <span class="schematic-bus-badge">${this.esc(badgeText)}</span>
                          ${ecoBadge ? `<span class="schematic-bus-eco is-hybrid">${this.esc(ecoBadge)}</span>` : ''}
                        </button>
                        <button type="button" class="btn-share-bus" data-share-bus="${this.esc(b.vehicleId)}" title="${this.esc(t('timeline.shareTitle', { id: b.vehicleId }))}" aria-label="${this.esc(t('timeline.shareTitle', { id: b.vehicleId }))}">
                          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
                        </button>
                      </div>
                    `;
                  }).join('')}
                </div>
              ` : ''}
            </div>
          </div>

          ${!isLast ? `
            <div class="schematic-segment-row">
              <div class="schematic-segment-line" style="background:${this.esc(lineColor)};"></div>
              <div class="schematic-segment-buses">
                ${transitBuses.map(b => {
                  const hasDelay = b.delayMins !== undefined && b.delayMins !== null;
                  const delayClass = !hasDelay ? 'delay-neutral' : ((b.delayMins > 3) ? 'delay-late' : (b.delayMins > 0 ? 'delay-warning' : 'delay-on-time'));
                  const badgeText = hasDelay
                    ? (b.delayBadgeText || (b.delayMins > 0 ? `+${b.delayMins} min` : t('timeline.onTime')))
                    : (b.isRealTime ? t('map.popup.statusLive') : t('map.popup.statusEstimated'));
                  const chipId = b.vehicleRef || b.vehicleId;
                  const speedText = b.speedKmh ? `${Math.round(b.speedKmh)} km/h` : t('timeline.inTransit');
                  const isHybrid = Boolean(b.isHybrid || b.propulsion === 'hybrid');
                  const ecoBadge = b.propulsionBadge || (isHybrid ? t('timeline.hybridEco') : '');
                  return `
                    <div class="schematic-bus-chip in-transit ${delayClass}" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${b.latitude || b.lat}" data-lon="${b.longitude || b.lon}">
                      <button type="button" class="schematic-bus-chip-main" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${b.latitude || b.lat}" data-lon="${b.longitude || b.lon}" title="${this.esc(t('timeline.centreBusTitle'))}">
                        <span class="schematic-transit-arrow">↓</span>
                        <strong class="schematic-bus-id">#${this.esc(chipId)}</strong>
                        <span class="schematic-bus-speed">${this.esc(speedText)}</span>
                        <span class="schematic-bus-badge">${this.esc(badgeText)}</span>
                        ${ecoBadge ? `<span class="schematic-bus-eco is-hybrid">${this.esc(ecoBadge)}</span>` : ''}
                      </button>
                      <button type="button" class="btn-share-bus" data-share-bus="${this.esc(b.vehicleId)}" title="${this.esc(t('timeline.shareTitle', { id: b.vehicleId }))}" aria-label="${this.esc(t('timeline.shareTitle', { id: b.vehicleId }))}">
                        <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
                      </button>
                    </div>
                  `;
                }).join('')}
              </div>
            </div>
          ` : ''}
        </div>
      `;
    });

    html += `
        </div>
      </div>
    `;

    return html;
  },

  renderSchematicThermometer(lineDataOrStops, lineKey) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('stops-schematic-scroll');
    if (!container) return;

    const isLineDataObject = lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops);
    const lineData = isLineDataObject ? lineDataOrStops : (this.activeLineData || null);
    const isBoth = this.activeDirection === 'both' || lineData?.direction === 'both';
    const currentTargetId = this.targetStopsByLine[lineKey] || this.targetStopsByLine[`${lineKey}_${this.activeDirection}`] || '';
    const lineColor = (lineData?.lineColor || lineData?.color || '#009485');
    const secondaryColor = (lineData?.secondaryColor || '#38bdf8');
    const allActiveVehicles = Array.isArray(this.activeBuses) ? this.activeBuses : (lineData?.activeBuses || []);

    const isHubStop = (s) => {
      const name = (s.name || '').toLowerCase();
      const code = String(s.code || s.id || '');
      if (name.includes('rodalies') || code === '1016' || code === '1015') return { type: 'train', icon: '🚆', label: 'Rodalies Renfe R1/RG1' };
      if (name.includes('hospital') || code === '1001') return { type: 'hospital', icon: '🏥', label: 'Hospital de Mataró' };
      if (name.includes('tereses') || code === '1060') return { type: 'hub', icon: '🏛️', label: t('timeline.hubCentre') };
      if (name.includes('mataró parc') || name.includes('mataro parc')) return { type: 'mall', icon: '🛍️', label: 'Mataró Parc Comercial' };
      if (name.includes('estació d\'autobusos') || name.includes('estacio d\'autobusos')) return { type: 'bus', icon: '🚌', label: t('timeline.hubBusStation') };
      return null;
    };

    // Check if both directions are present
    const allDirs = (isBoth && lineData) ? (
      (lineData.allDirections && lineData.allDirections.length > 1)
        ? lineData.allDirections
        : (lineData.secondaryStops && lineData.secondaryStops.length > 0
            ? [
                { dirId: '0', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '1', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null)
    ) : null;

    if (isBoth && allDirs && allDirs.length > 1) {
      // Split vehicles accurately across directions
      const busesByDir = new Map();
      allDirs.forEach(d => busesByDir.set(String(d.dirId !== undefined ? d.dirId : (d.id !== undefined ? d.id : '0')), []));

      allActiveVehicles.forEach(b => {
        const bLat = parseFloat(b.latitude ?? b.lat);
        const bLon = parseFloat(b.longitude ?? b.lon);

        // 1. Direct direction ID match
        if (b.direction !== undefined && b.direction !== null && String(b.direction).trim() !== '') {
          const strDir = String(b.direction).trim();
          const matchDir = allDirs.find(d => String(d.dirId !== undefined ? d.dirId : d.id).trim() === strDir);
          if (matchDir) {
            const mId = String(matchDir.dirId !== undefined ? matchDir.dirId : matchDir.id);
            busesByDir.get(mId)?.push(b);
            return;
          }
        }

        // 2. Destination matching
        if (b.destination) {
          const dest = b.destination.toLowerCase().trim();
          const matchDir = allDirs.find(d => {
            if (!d.name) return false;
            const dName = d.name.toLowerCase().trim();
            return dName.includes(dest) || dest.includes(dName.substring(0, 8));
          });
          if (matchDir) {
            const mId = String(matchDir.dirId !== undefined ? matchDir.dirId : matchDir.id);
            busesByDir.get(mId)?.push(b);
            return;
          }
        }

        // 3. Proximity fallback
        if (Number.isFinite(bLat) && Number.isFinite(bLon)) {
          let bestDirId = String(allDirs[0].dirId !== undefined ? allDirs[0].dirId : allDirs[0].id);
          let bestDist = Infinity;
          allDirs.forEach(d => {
            const currentDirId = String(d.dirId !== undefined ? d.dirId : d.id);
            (d.stops || []).forEach(s => {
              const sLat = parseFloat(s.latitude ?? s.lat ?? (s.coords && s.coords.lat));
              const sLon = parseFloat(s.longitude ?? s.lon ?? (s.coords && s.coords.lon));
              if (!Number.isFinite(sLat) || !Number.isFinite(sLon)) return;
              const dLat = (bLat - sLat) * 111320;
              const dLon = (bLon - sLon) * 111320 * Math.cos(bLat * Math.PI / 180);
              const dist = Math.sqrt(dLat * dLat + dLon * dLon);
              if (dist < bestDist) {
                bestDist = dist;
                bestDirId = currentDirId;
              }
            });
          });
          busesByDir.get(bestDirId)?.push(b);
        } else {
          const firstDirId = String(allDirs[0].dirId !== undefined ? allDirs[0].dirId : allDirs[0].id);
          busesByDir.get(firstDirId)?.push(b);
        }
      });

      const totalStops = allDirs.reduce((acc, d) => acc + (d.stops?.length || 0), 0);
      const lineInk = window.TransitUtils?.contrastInk?.(lineColor, lineData?.textColor) || this.getContrastColor?.(lineColor) || '#ffffff';

      let html = `
        <div class="schematic-container" style="--schematic-line-color:${this.esc(lineColor)};">
          <div class="schematic-header-summary">
            <div style="display:flex; align-items:center; gap:8px; min-width:0;">
              <span class="schematic-line-tag" style="background:${this.esc(lineColor)}; color:${this.esc(lineInk)};">
                ${this.esc(lineData?.code || lineKey || t('timeline.lineFallback'))}
              </span>
              <span class="schematic-dir-title">${this.esc(t('timeline.bothSummary', { dirs: allDirs.length, stops: totalStops }))}</span>
            </div>
            <span class="schematic-bus-active-count">
              ${CANONICAL_BUS_ICON_SVG} ${this.esc(t(allActiveVehicles.length === 1 ? 'timeline.activeOne' : 'timeline.activeMany', { n: allActiveVehicles.length }))}
            </span>
          </div>

          <!-- Direction Jump Navigator Bar for Schematic -->
          <div class="stops-directions-nav" style="margin-bottom:0.85rem;">
            <span class="stops-nav-label">${this.esc(t('timeline.goTo'))}</span>
            <div class="stops-nav-buttons">
              ${allDirs.map((d, idx) => {
                const dirId = String(d.dirId !== undefined ? d.dirId : (d.id !== undefined ? d.id : idx));
                const dirIcon = idx === 0 ? '➔' : '⬅';
                return `
                  <button type="button" class="btn-dir-jump" data-dir-target="schematic-group-${dirId}" title="${this.esc(t('timeline.jumpTitle', { name: d.name }))}">
                    <span>${dirIcon} ${this.esc(d.name)}</span>
                    <span class="btn-dir-jump-badge">${this.esc(t('stops.count', { n: (d.stops || []).length }))}</span>
                  </button>
                `;
              }).join('')}
            </div>
          </div>
      `;

      allDirs.forEach((d, dIdx) => {
        const dirId = String(d.dirId !== undefined ? d.dirId : (d.id !== undefined ? d.id : dIdx));
        const dirBuses = busesByDir.get(dirId) || [];
        const dirColor = (dIdx === 0) ? lineColor : secondaryColor;
        html += this.renderSingleSchematicTrack({
          stops: d.stops || [],
          dirName: d.name,
          dirId,
          lineColor: dirColor,
          lineCode: lineData?.code || lineKey,
          activeVehicles: dirBuses,
          currentTargetId,
          isHubStop,
          isBoth: true,
          dirIndex: dIdx
        });
      });

      html += `</div>`;
      container.innerHTML = html;
      const searchVal = document.getElementById('stop-search-input')?.value?.trim();
      if (searchVal) this.filterSchematicStops(searchVal);
      return;
    }

    // Single direction fallback
    const stops = Array.isArray(lineDataOrStops) ? lineDataOrStops : (lineData?.stops || this.allStops || []);
    if (!stops || stops.length === 0) {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('timeline.noStops'))}</div>`;
      return;
    }

    const dirName = lineData?.directionName || t('timeline.routeFallback');
    const dirId = String(lineData?.direction !== undefined ? lineData.direction : (this.activeDirection || '1'));
    const lineInk = window.TransitUtils?.contrastInk?.(lineColor, lineData?.textColor) || this.getContrastColor?.(lineColor) || '#ffffff';

    let html = `
      <div class="schematic-container" style="--schematic-line-color:${this.esc(lineColor)};">
        <div class="schematic-header-summary">
          <div style="display:flex; align-items:center; gap:8px; min-width:0;">
            <span class="schematic-line-tag" style="background:${this.esc(lineColor)}; color:${this.esc(lineInk)};">
              ${this.esc(lineData?.code || lineKey || t('timeline.lineFallback'))}
            </span>
            <span class="schematic-dir-title">${this.esc(dirName)}</span>
          </div>
          <span class="schematic-bus-active-count">
            ${CANONICAL_BUS_ICON_SVG} ${this.esc(t(allActiveVehicles.length === 1 ? 'timeline.activeOne' : 'timeline.activeMany', { n: allActiveVehicles.length }))}
          </span>
        </div>
    `;

    html += this.renderSingleSchematicTrack({
      stops,
      dirName,
      dirId,
      lineColor,
      lineCode: lineData?.code || lineKey,
      activeVehicles: allActiveVehicles,
      currentTargetId,
      isHubStop,
      isBoth: false,
      dirIndex: 0
    });

    html += `</div>`;
    container.innerHTML = html;

    const searchInput = document.getElementById('stop-search-input');
    if (searchInput && searchInput.value) {
      this.filterSchematicStops(searchInput.value.toLowerCase().trim());
    }
  },

  renderStopsBrowser(lineDataOrStops, lineKey) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this.ensureViewModeControlsExist();
    // If schematic view mode is active, refresh the thermometer
    if (this.stopsViewMode === 'schematic') {
      this.renderSchematicThermometer(lineDataOrStops, lineKey);
    }

    const container = document.getElementById('stops-list-scroll');
    const totalEl = document.getElementById('stops-total-count');
    if (!container) return;

    // Handle either lineData object or flat stops array
    const isLineDataObject = lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops);
    const lineData = isLineDataObject ? lineDataOrStops : null;
    const isBoth = this.activeDirection === 'both' || lineData?.direction === 'both';
    const currentTargetId = this.targetStopsByLine[lineKey] || this.targetStopsByLine[`${lineKey}_${this.activeDirection}`] || '';

    // If "both directions" is active and we have direction definitions
    const allDirs = (isBoth && lineData) ? (
      (lineData.allDirections && lineData.allDirections.length > 1)
        ? lineData.allDirections
        : (lineData.secondaryStops && lineData.secondaryStops.length > 0
            ? [
                { dirId: '1', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '0', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null)
    ) : null;

    if (isBoth && allDirs && allDirs.length > 1) {
      const totalStops = allDirs.reduce((acc, d) => acc + (d.stops?.length || 0), 0);
      if (totalEl) {
        totalEl.textContent = `${totalStops} (${allDirs.map(d => d.stops?.length || 0).join(' + ')})`;
      }

      // Render top direction jump bar + both direction sections stacked one below the other
      let html = `
        <div class="stops-directions-nav" id="stops-directions-nav">
          <span class="stops-nav-label">${this.esc(t('timeline.goTo'))}</span>
          <div class="stops-nav-buttons">
            ${allDirs.map((d, idx) => `
              <button type="button" class="btn-dir-jump" data-dir-target="stops-group-${this.esc(d.dirId)}" title="${this.esc(t('timeline.jumpTitle', { name: d.name }))}">
                <span>${idx === 0 ? '➔' : '⬅'} ${this.esc(d.name)}</span>
                <span class="btn-dir-jump-badge">${d.stops?.length || 0}</span>
              </button>
            `).join('')}
          </div>
        </div>
      `;

      html += allDirs.map((d, dIdx) => {
        const dirStops = d.stops || [];
        const dirIcon = dIdx === 0 ? '➔' : '⬅';
        return `
          <div class="stops-dir-section" id="stops-group-${this.esc(d.dirId)}" data-dir-id="${this.esc(d.dirId)}">
            <div class="stops-dir-header">
              <div class="stops-dir-header-info">
                <div class="stops-dir-header-title-row">
                  <span class="stops-dir-icon">${dirIcon}</span>
                  <strong class="stops-dir-name">${this.esc(d.name)}</strong>
                  <span class="stops-dir-count-pill">${this.esc(t('stops.count', { n: dirStops.length }))}</span>
                </div>
              </div>
              <button type="button" class="btn-select-dir-view" data-dir-id="${this.esc(d.dirId)}" title="${this.esc(t('stops.filterDirTitle'))}">
                <span>${this.esc(t('stops.filterDir'))}</span>
                <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
              </button>
            </div>
            
            <div class="stops-dir-items-list">
              ${dirStops.map((s, i) => {
                const id = String(s.mouteStopId || s.id || s.code);
                const isTarget = id === String(currentTargetId);
                const isCancelled = Boolean(s.isCancelled);
                return `
                  <div class="stop-row-item ${isTarget ? 'target-stop' : ''} ${isCancelled ? 'cancelled-stop' : ''}" data-stop-id="${this.esc(id)}" data-stop-name="${this.esc(s.name)}" data-dir-id="${this.esc(d.dirId)}">
                    <button type="button" class="stop-row-main stop-row-left" data-stop-id="${this.esc(id)}" data-stop-name="${this.esc(s.name)}" data-dir-id="${this.esc(d.dirId)}">
                      <span class="stop-seq-badge ${isCancelled ? 'cancelled' : ''}">#${i + 1}</span>
                      <span class="stop-row-text">
                        <span class="stop-row-name">
                          <span style="${isCancelled ? 'text-decoration:line-through; color:#f87171;' : ''}">${this.esc(s.name)}</span>
                          ${isTarget ? '⭐' : ''}
                          ${isCancelled ? '<span class="stop-status-badge cancelled" style="margin-left:6px; background:rgba(239,68,68,0.25); color:#fca5a5; font-size:0.65rem; font-weight:800; padding:1px 6px; border-radius:4px; display:inline-block;">' + this.esc(t(s.divertedBy ? 'stops.diverted' : 'stops.outOfService')) + '</span>' : ''}
                          ${this.stopRestrictionChip(s)}
                        </span>
                        <span class="stop-row-zone">${this.esc(s.zone || t('stop.fallbackName'))} ${s.code ? `• ${this.esc(t('stops.code', { code: s.code }))}` : ''}</span>
                      </span>
                    </button>
                    <button type="button" class="btn-icon btn-inspect-stop" style="width:34px; height:34px;" title="${this.esc(t('stops.viewArrivals'))}" aria-label="${this.esc(t('stops.viewArrivals'))}" data-stop-id="${id}" data-stop-name="${this.esc(s.name)}">
                      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="9 18 15 12 9 6"/></svg>
                    </button>
                  </div>
                `;
              }).join('')}
            </div>
          </div>
        `;
      }).join('');

      container.innerHTML = html;
    } else {
      // Single direction mode
      const stops = Array.isArray(lineDataOrStops) ? lineDataOrStops : (lineData?.stops || []);
      if (totalEl) totalEl.textContent = stops.length;

      container.innerHTML = stops.map((s, i) => {
        const id = String(s.mouteStopId || s.id || s.code);
        const isTarget = id === String(currentTargetId);
        const isCancelled = Boolean(s.isCancelled);
        return `
          <div class="stop-row-item ${isTarget ? 'target-stop' : ''} ${isCancelled ? 'cancelled-stop' : ''}" data-stop-id="${id}" data-stop-name="${this.esc(s.name)}">
            <button type="button" class="stop-row-main stop-row-left" data-stop-id="${id}" data-stop-name="${this.esc(s.name)}">
              <span class="stop-seq-badge ${isCancelled ? 'cancelled' : ''}">#${i + 1}</span>
              <span class="stop-row-text">
                <span class="stop-row-name">
                  <span style="${isCancelled ? 'text-decoration:line-through; color:#f87171;' : ''}">${this.esc(s.name)}</span>
                  ${isTarget ? '⭐' : ''}
                  ${isCancelled ? '<span class="stop-status-badge cancelled" style="margin-left:6px; background:rgba(239,68,68,0.25); color:#fca5a5; font-size:0.65rem; font-weight:800; padding:1px 6px; border-radius:4px; display:inline-block;">' + this.esc(t(s.divertedBy ? 'stops.diverted' : 'stops.outOfService')) + '</span>' : ''}
                </span>
                <span class="stop-row-zone">${this.esc(s.zone || t('stop.fallbackName'))} ${s.code ? `• ${this.esc(t('stops.code', { code: s.code }))}` : ''}</span>
              </span>
            </button>
            <button type="button" class="btn-icon btn-inspect-stop" style="width:34px; height:34px;" title="${this.esc(t('stops.viewArrivals'))}" aria-label="${this.esc(t('stops.viewArrivals'))}" data-stop-id="${id}" data-stop-name="${this.esc(s.name)}">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="9 18 15 12 9 6"/></svg>
            </button>
          </div>
        `;
      }).join('');
    }
    const listSearchVal = document.getElementById('stop-search-input')?.value?.trim();
    if (listSearchVal) this.filterListStops?.(listSearchVal);
  },

  setTargetStop(stopId) {
    const routeKey = `${this.activeLineId}_${this.activeDirection}`;
    const rawTarget = String(stopId || '').toLowerCase().trim();
    const foundStop = (this.allStops || []).find(s => 
      String(s.id || s.mouteStopId || s.code || '').toLowerCase() === rawTarget ||
      String(s.name || '').toLowerCase() === rawTarget ||
      String(s.name || '').toLowerCase().includes(rawTarget)
    );
    const resolvedId = foundStop ? String(foundStop.id || foundStop.code) : String(stopId);

    this.targetStopsByLine[routeKey] = resolvedId;
    this.targetStopsByLine[this.activeLineId] = resolvedId;
    localStorage.setItem('bad_amb_target_stops', JSON.stringify(this.targetStopsByLine));

    // Instant SWR Target Card render from client cache if available (<0ms)
    const etaCacheKey = `${routeKey}_${resolvedId}`;
    const cachedEta = this.targetEtaCache.get(etaCacheKey);
    if (cachedEta && (Date.now() - cachedEta.ts < this.TARGET_ETA_TTL_MS)) {
      this.renderTargetCard(cachedEta.data, this.activeLineData);
    } else {
      const stopObj = foundStop || this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === resolvedId);
      if (stopObj) {
        const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
        const destName = this.activeLineData?.directions?.[0]?.name || this.activeLineData?.name || t('common.destination');
        this.renderTargetCardLoading(this.activeLineData, stopObj.name, stopObj.code || stopObj.id, destName);
      }
    }

    this.refreshAllData(false);
  },

  // ==========================================
  // 7. STOP INSPECTION MODAL (UNIVERSAL)
  // ==========================================

  /** Real-time source labels: Mataró's buses come from Avanza's SIRI feed;
   *  a train line's times are the operator's GTFS-RT forecasts, not GPS. */

  setupWorkspaceCardOrder() {
    const grid = document.getElementById('view-explorer-grid');
    const toggleBtn = document.getElementById('btn-reorder-cards');
    if (!grid) return;

    const STORAGE_KEY = 'arribo_line_card_order_v2';
    const DEFAULT_ORDER = ['target', 'departures', 'map', 'schedule', 'telemetry', 'stops'];
    const LEFT_IDS = new Set(['target', 'departures', 'stops']);
    const RIGHT_IDS = new Set(['map', 'schedule', 'telemetry']);
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);

    const loadOrder = () => {
      try {
        const raw = JSON.parse(localStorage.getItem(STORAGE_KEY) || 'null');
        if (Array.isArray(raw) && raw.length === DEFAULT_ORDER.length && DEFAULT_ORDER.every(id => raw.includes(id))) {
          return raw;
        }
      } catch {}
      return [...DEFAULT_ORDER];
    };

    let order = loadOrder();
    const cards = Array.from(grid.querySelectorAll('[data-workspace-card]'));
    const cardMap = new Map(cards.map(c => [c.getAttribute('data-workspace-card'), c]));

    const isCardVisible = (id) => {
      const el = cardMap.get(id);
      if (!el || el.hidden) return false;
      const st = window.getComputedStyle(el);
      return st.display !== 'none' && st.visibility !== 'hidden';
    };

    const getGroupFor = (id) => {
      const singleCol = window.matchMedia('(max-width: 1080px)').matches;
      const pool = singleCol ? order : order.filter(x => (LEFT_IDS.has(id) ? LEFT_IDS.has(x) : RIGHT_IDS.has(x)));
      return pool.filter(isCardVisible);
    };

    const applyOrder = () => {
      cards.forEach(card => {
        const id = card.getAttribute('data-workspace-card');
        const idx = order.indexOf(id);
        if (idx >= 0) {
          card.style.order = String(idx + 1);
          const group = getGroupFor(id);
          const gIdx = group.indexOf(id);
          const upBtn = card.querySelector('[data-reorder-dir="up"]');
          const downBtn = card.querySelector('[data-reorder-dir="down"]');
          if (upBtn) upBtn.disabled = gIdx <= 0;
          if (downBtn) downBtn.disabled = gIdx < 0 || gIdx >= group.length - 1;
        }
      });
      this.mapController?.invalidateSize();
    };

    const saveOrder = () => {
      try { localStorage.setItem(STORAGE_KEY, JSON.stringify(order)); } catch {}
    };

    const labelFor = (id) => {
      const el = cardMap.get(id);
      const heading = el?.querySelector('h2, h3, strong')?.textContent?.trim();
      return heading || id;
    };

    cards.forEach(card => {
      const id = card.getAttribute('data-workspace-card');
      if (!id || card.querySelector('.card-reorder-bar')) return;
      const bar = document.createElement('div');
      bar.className = 'card-reorder-bar';
      bar.innerHTML = `
        <span class="card-reorder-label">${this.esc(labelFor(id))}</span>
        <div class="card-reorder-btns">
          <button type="button" class="card-reorder-btn" data-reorder-dir="up" title="${this.esc(t('line.moveUp'))}" aria-label="${this.esc(t('line.moveUp'))}">↑</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="down" title="${this.esc(t('line.moveDown'))}" aria-label="${this.esc(t('line.moveDown'))}">↓</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="reset" title="${this.esc(t('line.reorderReset'))}" aria-label="${this.esc(t('line.reorderReset'))}">↺</button>
        </div>
      `;
      bar.addEventListener('click', (e) => {
        const btn = e.target.closest('[data-reorder-dir]');
        if (!btn) return;
        const dir = btn.getAttribute('data-reorder-dir');
        if (dir === 'reset') {
          order = [...DEFAULT_ORDER];
        } else {
          const group = getGroupFor(id);
          const gIdx = group.indexOf(id);
          const neighborId = dir === 'up' ? group[gIdx - 1] : (dir === 'down' ? group[gIdx + 1] : null);
          if (!neighborId) return;
          const a = order.indexOf(id);
          const b = order.indexOf(neighborId);
          if (a < 0 || b < 0) return;
          [order[a], order[b]] = [order[b], order[a]];
        }
        saveOrder();
        applyOrder();
      });
      card.prepend(bar);
    });

    if (toggleBtn) {
      toggleBtn.addEventListener('click', () => {
        const active = grid.classList.toggle('is-reordering');
        toggleBtn.classList.toggle('active', active);
        toggleBtn.setAttribute('aria-pressed', active ? 'true' : 'false');
        const label = toggleBtn.querySelector('span');
        if (label) label.textContent = t(active ? 'line.reorderDone' : 'line.reorderBtn');
        if (active) {
          cards.forEach(c => {
            const lbl = c.querySelector('.card-reorder-label');
            if (lbl) lbl.textContent = labelFor(c.getAttribute('data-workspace-card'));
          });
          applyOrder();
        }
      });
    }

    window.addEventListener('resize', () => {
      if (grid.classList.contains('is-reordering')) applyOrder();
    });

    applyOrder();
  },


  setupMapResizeControls() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const expandWidthBtn = document.getElementById('btn-map-expand-width');
    const expandLabel = document.getElementById('map-expand-label') || expandWidthBtn?.querySelector('span');
    const mapContainer = document.getElementById('map-container');
    const explorerGrid = document.querySelector('.explorer-grid');
    const resizeBar = document.getElementById('map-resize-bar');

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
    // Label and title follow the state and the language (also redrawn on arribo:lang).
    const applyExpandLabels = () => {
      const expanded = explorerGrid ? explorerGrid.classList.contains('expanded-width') : isExpanded;
      if (expandLabel) expandLabel.textContent = expanded ? t('map.normal') : t('map.wide');
      if (expandWidthBtn) expandWidthBtn.title = expanded ? t('map.shrinkTitle') : t('map.expandTitle');
    };
    this._applyMapExpandLabels = applyExpandLabels;
    applyExpandLabels();
    expandWidthBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      isExpanded = !isExpanded;

      const performToggle = () => {
        explorerGrid?.classList.toggle('expanded-width', isExpanded);
        expandWidthBtn.classList.toggle('active', isExpanded);
        this.syncSchedulePlacement();
        applyExpandLabels();
        if (mapContainer) {
          mapContainer.style.height = isExpanded ? '560px' : '';
        }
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
      let startY = 0;
      let startHeight = 0;

      const onStart = (e) => {
        if (e.type === 'mousedown') e.preventDefault();
        isDragging = true;
        startY = (e.touches && e.touches.length > 0) ? e.touches[0].clientY : e.clientY;
        startHeight = mapContainer.getBoundingClientRect().height || mapContainer.offsetHeight;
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
        const newHeight = Math.max(260, Math.min(900, Math.round(startHeight + delta)));
        mapContainer.style.height = `${newHeight}px`;
        mapContainer.style.minHeight = `${Math.min(260, newHeight)}px`;
        mapContainer.style.maxHeight = 'none';
        this.mapController?.invalidateSize();
      };

      const onEnd = () => {
        if (isDragging) {
          isDragging = false;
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
    }
  },

  // ==========================================
  // 10. ANIMATION, AUDIO & UTILITIES (LOW-RAM OPTIMIZED)
  // ==========================================


  setupTrafficEvents() {
    const trafficBtn = document.getElementById('btn-map-toggle-traffic');
    if (!trafficBtn) return;

    trafficBtn.addEventListener('click', async (e) => {
      e.preventDefault();
      this.isTrafficVisible = !this.isTrafficVisible;
      trafficBtn.classList.toggle('active', this.isTrafficVisible);

      if (!this.isTrafficVisible) {
        this.mapController?.toggleTrafficHeatmap(false);
        return;
      }

      if (this.activeLineId) {
        this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
        if (this._scheduleData) this.renderLineSchedule?.();
      }
      if (!this.activeLineId) {
        this.mapController?.toggleTrafficHeatmap(false);
        trafficBtn.classList.remove('active');
        return;
      }

      // Traffic segments are measured from Mataró's buses only.
      if (window.TransitUtils?.isRailLineId?.(this.activeLineId)) {
        trafficBtn.classList.remove('active');
        return;
      }

      const targetLineId = this.activeLineId;
      const targetDir = this.activeDirection || '0';
      this._trafficAbort?.abort();
      this._trafficAbort = new AbortController();
      try {
        const res = await fetch(`/api/mataro/line/${encodeURIComponent(targetLineId)}/traffic?direction=${encodeURIComponent(targetDir)}`, { signal: this._trafficAbort.signal }).then(r => r.json());
        if (!trafficBtn.classList.contains('active') || this.activeLineId !== targetLineId || (this.activeDirection || '0') !== targetDir) return;
        if (res.success && Array.isArray(res.segments)) {
          this.mapController?.toggleTrafficHeatmap(true, res.segments);
        }
      } catch (err) {
        if (err?.name === 'AbortError') return;
        console.warn('Traffic fetch error:', err);
      }
    });
  },

  // ==========================================
  // PROXIMITY & WAKE-UP ALARM
  // ==========================================

  setupProximityAlarmEvents() {
    const dismissBtn = document.getElementById('btn-alarm-dismiss');
    dismissBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      this.dismissProximityAlert();
    });
  },

  toggleProximityAlarm(stop) {
    if (!stop || !stop.id) return;
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const sId = String(stop.id);

    if (this.activeProximityAlarm && this.activeProximityAlarm.stopId === sId) {
      this.clearProximityAlarm();
      const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
      const alarmBtnText = document.getElementById('modal-alarm-btn-text');
      if (alarmBtn) alarmBtn.classList.remove('active');
      if (alarmBtnText) alarmBtnText.textContent = t('modal.alarmOff');
      return;
    }

    // Clear any prior geolocation watch before starting a new stop alarm.
    if (this.activeProximityAlarm || this.alarmWatchId !== null && this.alarmWatchId !== undefined) {
      this.clearProximityAlarm();
    }

    if (typeof Notification !== 'undefined' && Notification.permission !== 'granted' && Notification.permission !== 'denied') {
      Notification.requestPermission();
    }

    this.activeProximityAlarm = {
      stopId: sId,
      stopName: stop.name || t('stop.fallbackName'),
      lat: stop.lat,
      lon: stop.lon
    };

    const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
    const alarmBtnText = document.getElementById('modal-alarm-btn-text');
    if (alarmBtn) alarmBtn.classList.add('active');
    if (alarmBtnText) alarmBtnText.textContent = t('modal.alarmOn');

    if (navigator.geolocation) {
      this.alarmWatchId = navigator.geolocation.watchPosition(
        (pos) => {
          if (!this.activeProximityAlarm) return;
          const userLat = pos.coords.latitude;
          const userLon = pos.coords.longitude;
          if (stop.lat && stop.lon) {
            const dist = this.calculateDistMeters(userLat, userLon, stop.lat, stop.lon);
            if (dist < 350) {
              this.triggerProximityAlert(this.activeProximityAlarm);
            }
          }
        },
        () => {},
        { enableHighAccuracy: true, timeout: 10000, maximumAge: 5000 }
      );
    }
  },

  calculateDistMeters(lat1, lon1, lat2, lon2) {
    const R = 6371000;
    const dLat = (lat2 - lat1) * Math.PI / 180;
    const dLon = (lon2 - lon1) * Math.PI / 180;
    const a = Math.sin(dLat / 2) * Math.sin(dLat / 2) +
              Math.cos(lat1 * Math.PI / 180) * Math.cos(lat2 * Math.PI / 180) *
              Math.sin(dLon / 2) * Math.sin(dLon / 2);
    return R * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
  },

  triggerProximityAlert(stop) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (navigator.vibrate) {
      try {
        navigator.vibrate([400, 200, 400, 200, 800, 200, 800]);
      } catch {}
    }

    this.playChime();

    const alertModal = document.getElementById('alarm-alert-backdrop');
    const stopNameEl = document.getElementById('alarm-alert-stop-name');
    const stopLabel = stop.stopName || stop.name || t('alarm.yourStop');
    if (stopNameEl) stopNameEl.textContent = stopLabel;
    if (alertModal) {
      const dismissBtn = document.getElementById('btn-alarm-dismiss');
      this._openModalBackdrop(alertModal, dismissBtn, {
        onClose: () => this.dismissProximityAlert()
      });
    }

    if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
      try {
        new Notification(t('alarm.notifTitle'), {
          body: t('alarm.notifBody', { stop: stopLabel }),
          icon: '/favicon.ico'
        });
      } catch {}
    }

    this.clearProximityAlarm();
  },

  dismissProximityAlert() {
    const alertModal = document.getElementById('alarm-alert-backdrop');
    if (alertModal) this._closeModalBackdrop(alertModal);
  },

  clearProximityAlarm() {
    if (this.alarmWatchId !== null && navigator.geolocation) {
      navigator.geolocation.clearWatch(this.alarmWatchId);
      this.alarmWatchId = null;
    }
    this.activeProximityAlarm = null;
  },

  _initLineViewControls() {
    const telemetryToggle = document.getElementById('telemetry-toggle');
    if (telemetryToggle) {
      let telemetryOpen = false;
      try { telemetryOpen = localStorage.getItem('arribo_telemetry_open') === '1'; } catch { telemetryOpen = false; }
      this.setTelemetryExpanded(telemetryOpen);
      telemetryToggle.addEventListener('click', () => {
        const open = telemetryToggle.getAttribute('aria-expanded') !== 'true';
        this.setTelemetryExpanded(open);
        try { localStorage.setItem('arribo_telemetry_open', open ? '1' : '0'); } catch { /* storage unavailable: still toggles */ }
      });
    }
    this.setupMapResizeControls();
    this.setupWorkspaceCardOrder();
    this.setupTrafficEvents();
    this.setupProximityAlarmEvents();
  }

  });
})();
