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
      if (!this._vehicleTrailReq) this._vehicleTrailReq = this._createRequest();
      this._vehicleTrailReq.json(`/api/vehicle/${encodeURIComponent(vehicleId)}/trail`)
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
    return new window.TransitRequest();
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
        if (!etaOutcome.ok && (window.TransitErrorState?.isAbort?.(etaOutcome.err) || etaOutcome.err?.name === 'AbortError')) return;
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
          const preserve = Boolean(opts?.background && this.currentTargetStopData && !document.getElementById('eta-big-display')?.innerHTML?.includes('loading-spinner-inline'));
          this.renderTargetCardError?.(etaOutcome.err, () => this.refreshAllData(false), { titleKey: preserve ? 'error.refreshFailed' : 'error.etaLoad', preserve });
          return;
        }
        const etaRes = etaOutcome.data;
        const lineContext = this.activeLineData || lData;
        if (etaRes && etaRes.success && etaRes.data) {
          const targetStopId = activeTargetId || etaRes.data.targetStop?.id || savedStopId;
          if (targetStopId) this.setTargetEtaCache(`${routeKey}_${targetStopId}`, etaRes.data);
          this.renderTargetCard(etaRes.data, lineContext);
          this.renderTelemetryCockpit(lineContext, etaRes.data);
          this.checkArrivalAlerts(lineContext, activeTargetId);
        } else if (isRail) {
          const fallbackStop = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(activeTargetId)) || this.allStops[0];
          if (fallbackStop) this.renderTargetCard({ targetStop: fallbackStop, nextBus: null, upcomingDepartures: [], _railPending: true }, lineContext);
        } else {
          const preserve = Boolean(opts?.background && this.currentTargetStopData && !document.getElementById('eta-big-display')?.innerHTML?.includes('loading-spinner-inline'));
          this.renderTargetCardError?.(new Error(etaRes?.error || 'Target ETA unavailable'), () => this.refreshAllData(false), { titleKey: preserve ? 'error.refreshFailed' : 'error.etaLoad', preserve });
        }
      }).catch(err => {
        if (window.TransitErrorState?.isAbort?.(err) || err?.name === 'AbortError') return;
        console.error('Target ETA async handler error:', err);
      });

      this.secondsRemaining = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
      this.updateCountdownLabel();
    } catch (err) {
      if (window.TransitErrorState?.isAbort?.(err) || err?.name === 'AbortError') return;
      if (reqSeq !== this.activeRequestSeq || this.activeLineId !== lId || this.activeDirection !== dir) return;
      console.error('Data refresh error:', err);
      const preserve = Boolean(opts?.background && this.activeLineData && this.currentTargetStopData && !document.getElementById('eta-big-display')?.innerHTML?.includes('loading-spinner-inline'));
      this.renderTargetCardError?.(err, () => this.refreshAllData(shouldFitBounds), { titleKey: preserve ? 'error.refreshFailed' : 'error.lineLoad', preserve });
    }
  },

  updateHeaderBrand(lData) {
    const code = lData.code || lData.id || 'C-10';
    const mapTitle = document.getElementById('map-line-title');
    if (mapTitle) {
      mapTitle.textContent = window.TransitUtils.t('map.lineTitle', { code });
    }
    this.updateDocumentTitle?.(lData);
  },

  renderLineBanner(lData) {
    const badge = document.getElementById('active-line-badge');
    const city = document.getElementById('active-line-city-name');
    const title = document.getElementById('active-line-title');

    const code = lData.code || lData.id || 'C-10';
    const color = lData.color || '#009485';
    const calTag = lData.calendarInfo?.calendarTag || lData.serviceStatus?.calendarTag || '';

    if (badge) {
      badge.textContent = code;
      badge.style.background = color;
      badge.style.color = window.TransitUtils?.contrastInk
        ? window.TransitUtils.contrastInk(color, lData.textColor)
        : this.getContrastColor(color, lData.textColor);
    }

    if (city) {
      const agencyName = lData.agency || window.TransitUtils.t('banner.agency');
      const text = calTag ? `${agencyName} • 📅 ${calTag}` : agencyName;
      if (lData.operatorWebsite) {
        city.innerHTML = `${this.esc(text)} • <a href="${this.safeUrl(lData.operatorWebsite)}" target="_blank" rel="noopener noreferrer" class="line-website-link" title="${this.esc(window.TransitUtils.t('banner.pdfTitle'))}">${this.esc(window.TransitUtils.t('banner.pdfLink'))}</a>`;
      } else {
        city.textContent = text;
      }
    }

    if (title) {
      title.textContent = this.formatLineTitle ? this.formatLineTitle(lData, code) : (lData.name || code);
    }

    // Render 24h Delay & Reliability Telemetry Metric
    this.renderLineDelayStats(lData);
  },

  async renderLineDelayStats(lData) {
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
          if (!this._lineStatsReq) this._lineStatsReq = this._createRequest();
          const res = await this._lineStatsReq.json(`/api/line/${encodeURIComponent(lId)}/stats`);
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
      pillEl.title = enough ? '' : window.TransitUtils.t('banner.lowData', { n: visits });
      if (latePct !== null && latePct > 25) {
        pillEl.classList.add('severe');
      } else if (latePct !== null && latePct > 10) {
        pillEl.classList.add('moderate');
      }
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

    if (!this._autoDirReq) this._autoDirReq = this._createRequest();
    let settled = [];
    try {
      settled = await this._autoDirReq.allSettled(others.map((otherDir) => ({ json }) =>
        json(`/api/line/${encodeURIComponent(lId)}?direction=${otherDir}`).then((res) => {
          if (res && res.success && res.data) {
            this.setLineCache(`${lId}_${otherDir}`, res.data);
            return { dir: otherDir, count: countActive(res.data.activeBuses) };
          }
          return { dir: otherDir, count: 0 };
        })
      ));
    } catch {
      return;
    }
    const results = settled.map((item, idx) => (
      item.status === 'fulfilled' && item.value ? item.value : { dir: others[idx], count: 0 }
    ));

    if (this.activeLineId !== String(lId) || this.activeDirection !== String(currentDir)) return;
    const activeOthers = results.filter(r => r.count > 0);
    if (activeOthers.length === 1) {
      this.switchDirection(activeOthers[0].dir, { auto: true });
    }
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
      return window.TransitUtils.t('rail.toward', { name: m[1] }, `Cap a ${m[1]}`);
    }
    return name;
  },

  renderDirectionButtons(directions, currentDir) {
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
            <span>${this.esc(window.TransitUtils.t('line.singleDir'))}</span>
          </button>
        `;
      } else {
        let html = resolvedDirs.map((d, i) => {
          const dirId = String(d.dirId || d.id);
          const isActive = dirId === String(currentDir);
          const label = this.localizeDirName(d.name);
          return `
            <button type="button" class="btn-direction ${isActive ? 'active' : ''}" data-dir-id="${dirId}" title="${this.esc(label)}">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="${i === 0 ? 'm9 18 6-6-6-6' : 'm15 18-6-6 6-6'}"/></svg>
              <span>${this.esc(label)}</span>
            </button>
          `;
        }).join('');

        const isBothActive = String(currentDir) === 'both';
        html += `
          <button type="button" class="btn-direction ${isBothActive ? 'active' : ''}" data-dir-id="both" title="${this.esc(window.TransitUtils.t('line.bothTitle'))}">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="17 1 21 5 17 9"/><path d="M3 11V9a4 4 0 0 1 4-4h14"/><polyline points="7 23 3 19 7 15"/><path d="M21 13v2a4 4 0 0 1-4 4H3"/></svg>
            <span>${this.esc(window.TransitUtils.t('line.both'))}</span>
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
            <button type="button" class="btn-stops-dir-tab ${isActive ? 'active' : ''}" data-dir-id="${dirId}" title="${this.esc(window.TransitUtils.t('line.stopsOfDir', { name: label }))}">
              <span>${icon} ${this.esc(label)}</span>
            </button>
          `;
        }).join('');

        const isBothActive = String(currentDir) === 'both';
        tabsHtml += `
          <button type="button" class="btn-stops-dir-tab ${isBothActive ? 'active' : ''}" data-dir-id="both" title="${this.esc(window.TransitUtils.t('line.stopsBothTitle'))}">
            <span>⇄ ${this.esc(window.TransitUtils.t('line.both'))}</span>
          </button>
        `;

        toolbarContainer.style.display = 'flex';
        toolbarContainer.innerHTML = tabsHtml;
      }
    }

    if (cardPillsContainer) {
      cardPillsContainer.innerHTML = '';
    }
  }
  });
})();
