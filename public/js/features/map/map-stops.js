// Stop rendering, route overlays, congestion heatmap, and itinerary geometry for TransitMap.

(function () {
  'use strict';

  const { escHtml, mapT, mapFmtMeters, snapStopToPolyline, safeLegColor } = window.TransitMapHelpers;

  function createStopMarker(mapInstance, latLng, { stop, stopIdentifier, stopSeq, icon, tooltipHtml, tooltipOffset, className, meta, onStopClick }) {
    const stopLabel = mapInstance.buildStopAriaLabel(stop, stopSeq, { isCancelled: meta.isCancelled, isSecondary: meta.isSecondary });
    const marker = L.marker(latLng, { icon, title: stopLabel }).addTo(mapInstance.map);
    mapInstance.applyMarkerAccessibleName(marker, stopLabel);
    marker.bindTooltip(tooltipHtml, {
      direction: 'top',
      offset: tooltipOffset,
      className: className || 'stop-hover-tooltip',
      opacity: 0.95
    });
    marker.on('click', () => {
      if (onStopClick) onStopClick(stop);
      else window.transitApp?.inspectStop(stopIdentifier, stop.name);
    });
    marker._stopMeta = meta;
    return marker;
  }

  function buildPrimaryStopIcon(isCancelled, isTarget, safeLineColor) {
    const html = isCancelled
      ? `<div class="stop-marker-dot cancelled" aria-hidden="true" style="width: 20px;height:20px;background:linear-gradient(135deg,#ef4444 0%,#b91c1c 100%);border:2px solid #ffffff;border-radius:50%;box-shadow:0 0 0 3px rgba(220,38,38,0.45),0 0 14px rgba(239,68,68,0.9);cursor:pointer;display:flex;align-items:center;justify-content:center;font-size:11px;color:#ffffff;font-weight:900;"><span aria-hidden="true">✕</span></div>`
      : `<div class="stop-marker-dot" aria-hidden="true" style="width: ${isTarget ? '22px' : '14px'};height:${isTarget ? '22px' : '14px'};background-color:${isTarget ? safeLineColor : '#06b6d4'};border:2px solid #ffffff;border-radius:50%;box-shadow:0 0 10px ${isTarget ? safeLineColor : 'rgba(0,0,0,0.5)'};cursor:pointer;transition:transform 0.2s cubic-bezier(0.34,1.56,0.64,1),filter 0.2s ease;${isTarget ? 'animation:pulse-dot 1.5s infinite;' : ''}"></div>`;
    return L.divIcon({
      html,
      className: `c10-stop-marker ${isCancelled ? 'cancelled' : ''}`,
      iconSize: [24, 24],
      iconAnchor: [12, 12]
    });
  }

  function buildPrimaryStopTooltip(stop, stopSeq, safeLineColor, isCancelled) {
    if (isCancelled) {
      return `<div style="display:flex;flex-direction:column;gap:2px;"><div style="display:flex;align-items:center;gap:6px;"><span style="background:#ef4444;color:#fff;font-size:10px;font-weight:800;padding:1px 5px;border-radius:3px;">${escHtml(mapT('map.stop.outOfService', null, '❌ FORA DE SERVEI'))}</span><span style="text-decoration:line-through;color:#f87171;font-weight:700;">${escHtml(stop.name)}</span></div><div style="font-size:10px;color:#cbd5e1;">${escHtml(mapT('map.stop.cancelledDesc', null, 'Parada anul·lada temporalment per obres/tall'))}</div></div>`;
    }
    return `<div style="display:flex;align-items:center;gap:6px;"><span style="background:${safeLineColor};color:#fff;font-size:10px;font-weight:800;padding:1px 5px;border-radius:3px;">#${escHtml(stopSeq)}</span><span>${escHtml(stop.name)}</span></div>`;
  }

  function addItineraryWalkSegment(mapInstance, walk, allPoints, opts) {
    if (!walk || !(walk.distanceMeters > 5)) return;
    const walkFrom = walk.from;
    const walkTo = walk.to;
    if (!Array.isArray(walkFrom) || !Array.isArray(walkTo) ||
        !Number.isFinite(walkFrom[0]) || !Number.isFinite(walkFrom[1]) ||
        !Number.isFinite(walkTo[0]) || !Number.isFinite(walkTo[1])) {
      return;
    }
    allPoints.push(walkFrom, walkTo);
    const walkLine = L.polyline(walk.polyline || [walkFrom, walkTo], {
      color: opts.color,
      weight: 4,
      opacity: 0.9,
      dashArray: '6, 8',
      lineCap: 'round'
    });
    const approx = Boolean(walk.approximate);
    const dist = mapFmtMeters(walk.distanceMeters);
    const min = walk.walkingMinutes;
    walkLine.bindTooltip(mapT(approx ? opts.tooltipApproxKey : opts.tooltipKey, { dist, min }), {
      sticky: true,
      className: 'stop-hover-tooltip'
    });
    mapInstance.itineraryLayerGroup.addLayer(walkLine);

    if (!opts.pin) return;
    const pinCoord = opts.pin.useTo ? walkTo : walkFrom;
    const pinIcon = L.divIcon({
      className: 'custom-itinerary-pin',
      html: `<div style="display:flex;align-items:center;justify-content:center;width:28px;height:28px;border-radius:50%;background:${opts.pin.bg};border:2.5px solid #ffffff;box-shadow:0 3px 12px rgba(0,0,0,0.55);cursor:pointer;"><span style="font-size:14px;line-height:1;">${opts.pin.emoji}</span></div>`,
      iconSize: [28, 28],
      iconAnchor: [14, 14]
    });
    const pinMarker = L.marker(pinCoord, { icon: pinIcon, zIndexOffset: 2500 });
    const pinHeader = mapT(opts.pin.headerKey, { name: escHtml(opts.pin.rawName || mapT(opts.pin.fallbackKey, null, opts.pin.fallbackText)) });
    const pinMeta = mapT(approx ? 'map.itin.walkPinMetaApprox' : 'map.itin.walkPinMeta', { dist, min });
    pinMarker.bindTooltip(`${pinHeader}<br><span style="color:#94a3b8; font-size:11px;">${escHtml(pinMeta)}</span>`, {
      direction: 'top',
      offset: [0, -12],
      className: 'stop-hover-tooltip'
    });
    mapInstance.itineraryLayerGroup.addLayer(pinMarker);
  }

  function addItineraryNodeBadge(mapInstance, allPoints, cfg) {
    if (!cfg.stop) return;
    const lat = window.TransitUtils.pickCoord(cfg.stop, 'lat', 'latitude');
    const lon = window.TransitUtils.pickCoord(cfg.stop, 'lon', 'longitude');
    if (lat === null || lon === null) return;
    allPoints.push([lat, lon]);

    let html;
    if (cfg.role === 'alight') {
      html = `<div class="itinerary-node-badge node-destination" style="--node-color:#ef4444"><span class="node-icon">🏁</span><div class="node-label"><div class="node-action">${escHtml(mapT('map.itin.alightLine', { line: cfg.leg.lineCode }, `Baixar de ${cfg.leg.lineCode}`))}</div><div class="node-name">${escHtml(cfg.stop.name)}</div></div></div>`;
    } else {
      const depTimeHtml = cfg.leg.departureTime && cfg.leg.departureTime !== 'En breu'
        ? `<span style="font-size:11px;font-weight:800;color:${cfg.timeColor};background:${cfg.timeBg};padding:1px 5px;border-radius:4px;margin-left:auto;">🕐 ${escHtml(cfg.leg.departureTime)}</span>`
        : '';
      const rtBadge = cfg.leg.isRealTime
        ? `<span style="font-size:10px;color:#10b981;font-weight:700;">${cfg.liveLabel}</span>`
        : `<span style="font-size:10px;color:#94a3b8;">${cfg.schedLabel}</span>`;
      html = `<div class="itinerary-node-badge ${cfg.nodeClass}" style="--node-color:${cfg.nodeColor};min-width:${cfg.iconSize[0]}px;"><span class="node-icon">${cfg.emoji}</span><div class="node-label"><div class="node-action" style="display:flex;align-items:center;justify-content:space-between;gap:6px;"><span>${escHtml(mapT('map.itin.boardLine', { line: cfg.leg.lineCode }, `Pujar a ${cfg.leg.lineCode}`))}</span>${depTimeHtml}</div><div class="node-name" style="display:flex;align-items:center;justify-content:space-between;gap:6px;"><span>${escHtml(cfg.stop.name)}</span>${rtBadge}</div></div></div>`;
    }

    const icon = L.divIcon({ className: 'custom-itinerary-marker', html, iconSize: cfg.iconSize, iconAnchor: cfg.iconAnchor });
    const m = L.marker([lat, lon], { icon, zIndexOffset: 2000 });
    m.on('click', () => {
      const info = { stop: cfg.stop, leg: cfg.leg, role: cfg.role };
      if (cfg.prevLeg) info.prevLeg = cfg.prevLeg;
      mapInstance.openItineraryStopPopup([lat, lon], info);
    });
    mapInstance.itineraryLayerGroup.addLayer(m);
    mapInstance._itineraryBadgeMarkers.push({ marker: m, anchorX: cfg.iconAnchor[0], anchorY: cfg.iconAnchor[1] });
  }

  Object.assign(window.TransitMap.prototype, {
    // Render stops and road polyline on map (with support for both directions simultaneously)
    renderStops(stops, targetStopId = '', onStopClick = null, shouldFitBounds = false, lineColor = '#009485', customPolyline = null, secondaryPolyline = null, secondaryStops = null, secondaryColor = '#38bdf8', lineId = '', direction = '', geometryInfo = null) {
      if (!this.map || this.isItineraryMode) return;
      this.updateRouteSourceBadge(geometryInfo);

      // NOTE: targetStopId intentionally excluded from fingerprint so clicking a new
      // target stop toggles styling on cached markers instead of rebuilding them all.
      const safeLineColor = window.TransitUtils?.safeCssColor ? window.TransitUtils.safeCssColor(lineColor) : lineColor;
      const polyHeadTail = (p) => (Array.isArray(p) && p.length ? `${p.length}:${p[0]}:${p[p.length - 1]}` : '0');
      const stopIds = stops.map(s => `${s.mouteStopId || s.id || s.code || ''}:${s.isCancelled ? 1 : 0}`).join(',');
      const stopsFingerprint = `${lineId}_${direction}_${stops.length}_${stopIds}_${safeLineColor}_${polyHeadTail(customPolyline)}_${polyHeadTail(secondaryPolyline)}`;
      const alreadyRendered = this.lastStopsFingerprint === stopsFingerprint && this.stopMarkers.length > 0;

      if (!alreadyRendered) {
        this.clearAllBusMarkers();
        this.clearVehicleTrail();
        this.clearRouteOverlays();

        const latLngs = [];

        // 1. Render Primary Direction Stops
        stops.forEach((stop, index) => {
          const pair = window.TransitUtils.parseCoordPair(stop.lat, stop.lon);
          if (!pair) return;
          const stopLat = pair.lat;
          const stopLon = pair.lon;
          const snapped = snapStopToPolyline(stopLat, stopLon, customPolyline, 120);
          latLngs.push([stopLat, stopLon]);

          const stopIdentifier = String(stop.mouteStopId || stop.id || stop.code || '');
          const isTarget = stopIdentifier === String(targetStopId);
          const isCancelled = Boolean(stop.isCancelled);
          const stopSeq = stop.seq || index + 1;
          const marker = createStopMarker(this, snapped || [stopLat, stopLon], {
            stop,
            stopIdentifier,
            stopSeq,
            icon: buildPrimaryStopIcon(isCancelled, isTarget, safeLineColor),
            tooltipHtml: buildPrimaryStopTooltip(stop, stopSeq, safeLineColor, isCancelled),
            tooltipOffset: [0, -8],
            meta: { id: stopIdentifier, seq: stopSeq, name: stop.name || '', lineColor, isCancelled, isSecondary: false },
            onStopClick
          });
          const dotRoot = marker.getElement();
          marker._dotEl = dotRoot ? dotRoot.querySelector('.stop-marker-dot') : null;
          this.stopMarkers.push(marker);
        });

        // 2. Render Secondary Direction Stops (if showing both directions)
        if (secondaryStops && secondaryStops.length > 0) {
          const primaryStopIds = new Set(stops.map(s => String(s.mouteStopId || s.id || s.code || '')));
          const primaryCoords = new Set(stops.map(s => {
            const p = window.TransitUtils.parseCoordPair(s.lat, s.lon);
            return p ? `${p.lat.toFixed(5)},${p.lon.toFixed(5)}` : null;
          }).filter(Boolean));

          secondaryStops.forEach((stop, index) => {
            const pair = window.TransitUtils.parseCoordPair(stop.lat, stop.lon);
            if (!pair) return;
            const stopLat = pair.lat;
            const stopLon = pair.lon;
            const stopIdentifier = String(stop.mouteStopId || stop.id || stop.code || '');
            const coordKey = `${stopLat.toFixed(5)},${stopLon.toFixed(5)}`;
            const secSnapped = secondaryPolyline ? snapStopToPolyline(stopLat, stopLon, secondaryPolyline, 120) : null;
            if (primaryStopIds.has(stopIdentifier) && primaryCoords.has(coordKey)) return;

            const stopSeq = stop.seq || index + 1;
            const marker = createStopMarker(this, secSnapped || [stopLat, stopLon], {
              stop,
              stopIdentifier,
              stopSeq,
              icon: L.divIcon({
                html: `<div class="stop-marker-dot secondary" aria-hidden="true" style="width: 12px;height:12px;background-color:${secondaryColor};border:1.5px solid #ffffff;border-radius:50%;box-shadow:0 0 8px ${secondaryColor};cursor:pointer;transition:transform 0.2s ease;"></div>`,
                className: 'c10-stop-marker secondary',
                iconSize: [24, 24],
                iconAnchor: [12, 12]
              }),
              tooltipHtml: `<div style="display:flex;align-items:center;gap:6px;"><span style="background:${secondaryColor};color:#fff;font-size:10px;font-weight:800;padding:1px 5px;border-radius:3px;">${escHtml(mapT('map.stop.dir2', null, 'Sentit 2'))}</span><span>${escHtml(stop.name)}</span></div>`,
              tooltipOffset: [0, -6],
              meta: { id: stopIdentifier, seq: stopSeq, name: stop.name || '', isCancelled: false, isSecondary: true },
              onStopClick
            });
            this.secondaryStopMarkers.push(marker);
          });
        }

        // 3. Save polyline coordinates & draw polylines + arrows
        this.activePolylineCoords = (customPolyline && customPolyline.length > 1) ? customPolyline : latLngs;
        if (this.activePolylineCoords.length > 1) {
          this.routePolyline = L.polyline(this.activePolylineCoords, {
            color: lineColor || '#009485',
            weight: 4.5,
            opacity: 0.9,
            lineCap: 'round',
            lineJoin: 'round'
          }).addTo(this.map);
          this.directionalArrowMarkers.push(...this.createDirectionalArrows(this.activePolylineCoords, lineColor || '#009485'));
        }
        if (secondaryPolyline && secondaryPolyline.length > 1) {
          this.secondaryRoutePolyline = L.polyline(secondaryPolyline, {
            color: secondaryColor || '#38bdf8',
            weight: 4,
            opacity: 0.85,
            dashArray: '8, 8',
            lineCap: 'round',
            lineJoin: 'round'
          }).addTo(this.map);
          this.directionalArrowMarkers.push(...this.createDirectionalArrows(secondaryPolyline, secondaryColor || '#38bdf8'));
        }

        if (shouldFitBounds || !this._hasFittedInitialBounds) {
          this._hasFittedInitialBounds = true;
          this.fitRouteBounds();
        }
        this.lastStopsFingerprint = stopsFingerprint;
      }

      this.applyStopTargetStyles(targetStopId);
    },

    // Dynamic Congestion & Traffic Heatmap Rendering
    renderCongestionHeatmap(segments) {
      if (!this.map || !this.trafficLayerGroup) return;
      this.trafficLayerGroup.clearLayers();
      if (!Array.isArray(segments) || segments.length === 0) return;
      segments.forEach(seg => {
        if (!seg.coords || seg.coords.length < 2) return;
        const poly = L.polyline(seg.coords, {
          color: seg.color || '#10b981',
          weight: 6,
          opacity: 0.85,
          lineCap: 'round',
          lineJoin: 'round'
        });
        poly.bindTooltip(`<strong>${escHtml(seg.label)}</strong> • ${escHtml(seg.avgSpeedKmh)} km/h`, { sticky: true, className: 'traffic-tooltip' });
        this.trafficLayerGroup.addLayer(poly);
      });
    },

    clearCongestionHeatmap() {
      if (this.trafficLayerGroup) this.trafficLayerGroup.clearLayers();
    },

    toggleTrafficHeatmap(enable, segments = []) {
      this.isTrafficEnabled = Boolean(enable);
      if (!this.isTrafficEnabled) this.clearCongestionHeatmap();
      else if (segments && segments.length > 0) this.renderCongestionHeatmap(segments);
    },

    renderItinerary(itinerary, opts = {}) {
      if (!this.map || !itinerary || !Array.isArray(itinerary.legs)) return;
      this.isItineraryMode = true;
      this._lastItinerary = itinerary;
      this.clearAll();
      if (this.itineraryLayerGroup) this.itineraryLayerGroup.clearLayers();

      const allPoints = [];

      itinerary.legs.forEach((leg, legIdx) => {
        const legColor = safeLegColor(leg.lineColor || leg.color, legIdx === 0 ? '#0ea5e9' : '#10b981');
        const rawPoly = Array.isArray(leg.polyline) ? leg.polyline : [];
        const polyline = rawPoly.filter(p => Array.isArray(p) && Number.isFinite(p[0]) && Number.isFinite(p[1]));

        if (polyline.length > 1) {
          allPoints.push(...polyline);
          this.itineraryLayerGroup.addLayer(L.polyline(polyline, { color: '#000000', weight: 8, opacity: 0.45, lineCap: 'round', lineJoin: 'round' }));
          const line = L.polyline(polyline, { color: legColor, weight: 5.5, opacity: 0.95, lineCap: 'round', lineJoin: 'round' });
          const stopsN = leg.stopsCount || leg.stopCount || 0;
          line.bindTooltip(mapT(stopsN === 1 ? 'map.itin.legTooltipOne' : 'map.itin.legTooltipMany', {
            line: `<strong>${escHtml(leg.lineCode)}</strong>`,
            dest: escHtml(leg.destination || ''),
            n: stopsN,
            min: leg.durationMinutes || leg.travelTimeMins || 0
          }), { sticky: true, className: 'stop-hover-tooltip' });
          this.itineraryLayerGroup.addLayer(line);
          this.createDirectionalArrows(polyline, legColor).forEach(a => this.itineraryLayerGroup.addLayer(a));
        }

        if (Array.isArray(leg.intermediateStops)) {
          const totalStops = leg.intermediateStops.length;
          leg.intermediateStops.slice(1, -1).forEach((s, idx) => {
            const sLat = window.TransitUtils.pickCoord(s, 'lat', 'latitude');
            const sLon = window.TransitUtils.pickCoord(s, 'lon', 'longitude');
            if (sLat === null || sLon === null) return;
            allPoints.push([sLat, sLon]);
            const dot = L.circleMarker([sLat, sLon], { radius: 5.5, fillColor: '#ffffff', fillOpacity: 0.92, color: legColor, weight: 2 });
            dot.bindTooltip(`<strong>${escHtml(s.name)}</strong><br><span class="itin-stop-tip-meta">${escHtml(leg.lineCode)} · ${escHtml(mapT('map.itin.stopClickHint', null, 'Clica per més info'))}</span>`, { direction: 'top', offset: [0, -5], className: 'stop-hover-tooltip' });
            dot.on('click', () => this.openItineraryStopPopup([sLat, sLon], { stop: s, leg, role: 'pass', stopNum: idx + 2, totalStops }));
            this.itineraryLayerGroup.addLayer(dot);
          });
        }
      });

      addItineraryWalkSegment(this, itinerary.walkToFirstStop, allPoints, {
        color: '#38bdf8',
        tooltipKey: 'map.itin.walkOrigin',
        tooltipApproxKey: 'map.itin.walkOriginApprox',
        pin: { useTo: false, bg: '#0284c7', emoji: '📍', headerKey: 'map.itin.originPin', rawName: itinerary.walkToFirstStop?.fromName, fallbackKey: 'map.itin.originFallback', fallbackText: "Punt d'origen" }
      });
      addItineraryWalkSegment(this, itinerary.transferWalk, allPoints, {
        color: '#f59e0b',
        tooltipKey: 'map.itin.walkTransfer',
        tooltipApproxKey: 'map.itin.walkTransferApprox'
      });
      addItineraryWalkSegment(this, itinerary.walkFromLastStop, allPoints, {
        color: '#f59e0b',
        tooltipKey: 'map.itin.walkDest',
        tooltipApproxKey: 'map.itin.walkDestApprox',
        pin: { useTo: true, bg: '#ef4444', emoji: '🏁', headerKey: 'map.itin.destPin', rawName: itinerary.walkFromLastStop?.toName, fallbackKey: 'map.itin.destFallback', fallbackText: 'Punt de destinació' }
      });

      this._itineraryBadgeMarkers = [];
      const legs = itinerary.legs;
      const firstLeg = legs[0];
      const lastLeg = legs[legs.length - 1];
      const liveLabel = escHtml(mapT('map.itin.live', null, '🟢 En viu'));
      const schedLabel = escHtml(mapT('map.itin.timetable', null, '📅 Horari'));

      if (firstLeg && firstLeg.fromStop) {
        addItineraryNodeBadge(this, allPoints, {
          stop: firstLeg.fromStop, leg: firstLeg, role: 'board', nodeClass: 'node-origin',
          nodeColor: safeLegColor(firstLeg.lineColor || firstLeg.color, '#10b981'),
          emoji: '🟢', timeColor: '#10b981', timeBg: 'rgba(16,185,129,0.15)',
          liveLabel, schedLabel, iconSize: [185, 42], iconAnchor: [20, 21]
        });
      }
      for (let i = 0; i < legs.length - 1; i++) {
        const curLeg = legs[i];
        const nextLeg = legs[i + 1];
        const tStop = curLeg.toStop || nextLeg.fromStop;
        if (tStop) {
          addItineraryNodeBadge(this, allPoints, {
            stop: tStop, leg: nextLeg, prevLeg: curLeg, role: 'transfer', nodeClass: 'node-transfer',
            nodeColor: '#f59e0b', emoji: '🔄', timeColor: '#f59e0b', timeBg: 'rgba(245,158,11,0.15)',
            liveLabel, schedLabel, iconSize: [195, 42], iconAnchor: [20, 21]
          });
        }
      }
      if (lastLeg && lastLeg.toStop) {
        addItineraryNodeBadge(this, allPoints, {
          stop: lastLeg.toStop, leg: lastLeg, role: 'alight', iconSize: [160, 36], iconAnchor: [20, 18]
        });
      }

      if (opts.fitBounds !== false && allPoints.length > 1) {
        const bounds = L.latLngBounds(allPoints);
        if (bounds && bounds.isValid()) this.map.fitBounds(bounds, { padding: [60, 60], maxZoom: 16 });
      }
      requestAnimationFrame(() => this.layoutItineraryBadges());
    },

    openItineraryStopPopup(latlng, info) {
      const { stop, leg, prevLeg, role, stopNum, totalStops } = info || {};
      if (!this.map || !stop) return;
      const seq = (this._itinStopPopupSeq = (this._itinStopPopupSeq || 0) + 1);
      const utils = window.TransitUtils;
      const lineId = leg?.lineId || '';
      const lineCode = leg?.lineCode || '';
      const stopId = stop.id || stop.mouteStopId || stop.code || '';
      const stopCode = stop.code && String(stop.code) !== String(stop.name) ? String(stop.code) : '';
      const lat = Number(latlng?.[0] ?? stop.lat ?? stop.latitude);
      const lon = Number(latlng?.[1] ?? stop.lon ?? stop.longitude);
      const safeColor = utils?.safeCssColor ? utils.safeCssColor(leg?.lineColor || leg?.color) : 'var(--c10-primary)';
      const inkColor = utils?.contrastInk && /^#/.test(safeColor) ? utils.contrastInk(safeColor) : 'var(--text-primary)';

      const roleMap = {
        board: mapT('map.itin.stopRoleBoard', null, 'Pujada'),
        transfer: mapT('map.itin.stopRoleTransfer', null, 'Transbord'),
        alight: mapT('map.itin.stopRoleAlight', null, 'Baixada')
      };
      let roleLabel = roleMap[role] || '';
      if (!roleLabel && Number.isFinite(stopNum) && Number.isFinite(totalStops)) {
        roleLabel = mapT('map.itin.stopRolePass', { n: stopNum, total: totalStops }, `Parada ${stopNum} de ${totalStops}`);
      }

      const prevBadgeHtml = (role === 'transfer' && prevLeg?.lineCode)
        ? `<span class="itin-stop-badge-muted">${escHtml(prevLeg.lineCode)}</span><span class="itin-stop-arrow">→</span>`
        : '';
      const destText = leg?.destination ? `→ ${escHtml(leg.destination)}` : '';
      const depTimeText = (role === 'board' || role === 'transfer') && leg?.departureTime && leg.departureTime !== 'En breu' ? leg.departureTime : '';

      const canFetchDeps = Boolean(lineId && stopId);
      const depsHead = `<div class="itin-stop-deps-head">${escHtml(mapT('map.itin.stopDepsHeading', null, 'Pròximes sortides'))}</div>`;
      const depsHtml = canFetchDeps
        ? `<div class="itin-stop-deps" data-popup-seq="${seq}">${depsHead}<div class="itin-stop-dep-empty">${escHtml(mapT('map.itin.stopDepsLoading', null, 'Carregant sortides...'))}</div></div>`
        : '';
      const lineLink = lineId ? `<a class="itin-stop-btn itin-stop-btn-primary" href="/#l${encodeURIComponent(lineId)}">${escHtml(mapT('map.itin.stopOpenLine', null, 'Veure línia'))}</a>` : '';
      const mapsLink = (Number.isFinite(lat) && Number.isFinite(lon))
        ? `<a class="itin-stop-btn" href="https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(`${lat},${lon}`)}" target="_blank" rel="noopener noreferrer">${escHtml(mapT('map.itin.stopMaps', null, 'Google Maps'))}</a>`
        : '';

      const html = `
        <div class="itin-stop-popup">
          <div class="itin-stop-head">
            <div class="itin-stop-title-wrap">
              <div class="itin-stop-title">${escHtml(stop.name || stopCode || stopId)}</div>
              ${stopCode ? `<span class="itin-stop-code">#${escHtml(stopCode)}</span>` : ''}
            </div>
            ${roleLabel ? `<span class="itin-stop-role">${escHtml(roleLabel)}</span>` : ''}
          </div>
          ${lineCode ? `<div class="itin-stop-line-row">${prevBadgeHtml}<span class="itin-stop-badge" style="background:${safeColor}; color:${inkColor};">${escHtml(lineCode)}</span><span class="itin-stop-dest">${destText}</span>${depTimeText ? `<span class="itin-stop-time">${escHtml(depTimeText)}</span>` : ''}</div>` : ''}
          ${depsHtml}
          ${(lineLink || mapsLink) ? `<div class="itin-stop-actions">${lineLink}${mapsLink}</div>` : ''}
        </div>`;

      L.popup({ maxWidth: 300, minWidth: 220, className: 'itin-stop-leaflet-popup' })
        .setLatLng([lat, lon]).setContent(html).openOn(this.map);

      if (!canFetchDeps) return;
      const dirParam = (leg?.direction !== undefined && leg?.direction !== null && leg?.direction !== '')
        ? `?direction=${encodeURIComponent(leg.direction)}` : '';
      const renderEmpty = () => {
        if (seq !== this._itinStopPopupSeq) return;
        const box = document.querySelector(`.itin-stop-deps[data-popup-seq="${seq}"]`);
        if (box) box.innerHTML = `${depsHead}<div class="itin-stop-dep-empty">${escHtml(mapT('map.itin.stopDepsEmpty', null, 'Sense sortides imminents'))}</div>`;
      };

      fetch(`/api/line/${encodeURIComponent(lineId)}/stop/${encodeURIComponent(stopId)}/departures${dirParam}`)
        .then(r => (r.ok ? r.json() : null))
        .then(payload => {
          if (seq !== this._itinStopPopupSeq) return;
          const box = document.querySelector(`.itin-stop-deps[data-popup-seq="${seq}"]`);
          if (!box) return;
          const list = Array.isArray(payload?.data?.departures) ? payload.data.departures
            : (Array.isArray(payload?.departures) ? payload.departures : []);
          if (list.length === 0) { renderEmpty(); return; }
          const rows = list.slice(0, 3).map(d => {
            const mins = Number(d.minutesAway);
            let etaStr = '';
            if (Number.isFinite(mins)) {
              etaStr = mins <= 0 ? mapT('map.itin.stopNow', null, 'Ara') : (mins < 1 ? '<1 min' : `${Math.round(mins)} min`);
            }
            const clock = d.clockTime || d.time || d.scheduledTime || '';
            const live = Boolean(d.isRealTime);
            return `<div class="itin-stop-dep-item"><span class="itin-stop-dep-eta ${live ? 'is-live' : ''}">${live ? '● ' : ''}${escHtml(etaStr || clock)}</span>${clock && etaStr ? `<span class="itin-stop-dep-clock">${escHtml(clock)}</span>` : ''}</div>`;
          }).join('');
          box.innerHTML = `${depsHead}<div class="itin-stop-deps-list">${rows}</div>`;
        })
        .catch(renderEmpty);
    },

    layoutItineraryBadges() {
      if (!this.map || !Array.isArray(this._itineraryBadgeMarkers) || this._itineraryBadgeMarkers.length === 0) return;
      const compact = this.map.getZoom() <= 10;
      const pad = 8;
      const placed = [];
      const overlapArea = (a, b) => Math.max(0, Math.min(a.r, b.r) - Math.max(a.l, b.l)) * Math.max(0, Math.min(a.b, b.b) - Math.max(a.t, b.t));

      for (const item of this._itineraryBadgeMarkers) {
        const root = item.marker?.getElement?.();
        const el = root ? root.querySelector('.itinerary-node-badge') : null;
        if (!el) continue;

        el.classList.toggle('is-compact', compact);
        const p = this.map.latLngToContainerPoint(item.marker.getLatLng());
        const w = el.offsetWidth || 190;
        const h = el.offsetHeight || 42;
        const stepY = h + 10;
        const leftX = -(w - item.anchorX * 2);
        const candidates = [
          [0, 0], [0, -stepY], [0, stepY], [leftX, 0], [leftX, -stepY],
          [leftX, stepY], [0, -stepY * 2], [0, stepY * 2], [leftX, -stepY * 2], [leftX, stepY * 2]
        ];

        let best = candidates[0];
        let bestScore = Infinity;
        let bestBox = null;
        for (const cand of candidates) {
          const l = p.x - item.anchorX + cand[0] - pad;
          const t = p.y - item.anchorY + cand[1] - pad;
          const box = { l, t, r: l + w + pad * 2, b: t + h + pad * 2 };
          let area = 0;
          for (const other of placed) area += overlapArea(box, other);
          if (area === 0) { best = cand; bestBox = box; break; }
          if (area < bestScore) { bestScore = area; best = cand; bestBox = box; }
        }
        el.style.setProperty('--badge-dx', `${Math.round(best[0])}px`);
        el.style.setProperty('--badge-dy', `${Math.round(best[1])}px`);
        if (bestBox) placed.push(bestBox);
      }
    },

    clearItinerary() {
      this.isItineraryMode = false;
      this._lastItinerary = null;
      this._itineraryBadgeMarkers = [];
      if (this.itineraryLayerGroup) this.itineraryLayerGroup.clearLayers();
    },

    // Applies/removes target styling on the cached stop markers by mutating existing DOM.
    applyStopTargetStyles(targetStopId = '') {
      if (!this.stopMarkers || this.stopMarkers.length === 0) return;
      const targetStr = String(targetStopId || '');
      this.stopMarkers.forEach(marker => {
        if (!marker || !marker._stopMeta) return;
        const meta = marker._stopMeta;
        const root = marker.getElement();
        let dot = (marker._dotEl && root && root.contains(marker._dotEl)) ? marker._dotEl : null;
        if (!dot && root) dot = root.querySelector('.stop-marker-dot');
        marker._dotEl = dot || null;
        if (!dot) return;

        if (meta.isCancelled) {
          dot.style.background = 'linear-gradient(135deg, #ef4444 0%, #b91c1c 100%)';
          dot.style.border = '2px solid #ffffff';
          dot.style.boxShadow = '0 0 0 3px rgba(220, 38, 38, 0.45), 0 0 14px rgba(239, 68, 68, 0.9)';
          dot.style.width = '20px';
          dot.style.height = '20px';
          return;
        }
        const isTarget = !!targetStr && meta.id === targetStr;
        dot.classList.toggle('target', isTarget);
        dot.style.width = isTarget ? '22px' : '14px';
        dot.style.height = isTarget ? '22px' : '14px';
        dot.style.backgroundColor = isTarget ? meta.lineColor : '#06b6d4';
        dot.style.boxShadow = isTarget ? `0 0 10px ${meta.lineColor}` : '0 0 10px rgba(0,0,0,0.5)';
        dot.style.animation = isTarget ? 'pulse-dot 1.5s infinite' : '';
      });
    },

    fitRouteBounds(attempt = 0) {
      if (!this.map) return;
      if (this._fitBoundsTimer) { clearTimeout(this._fitBoundsTimer); this._fitBoundsTimer = null; }
      this.map.invalidateSize({ pan: false });
      const size = this.map.getSize();
      if (!size || size.x === 0 || size.y === 0) {
        if (attempt < 20) this._fitBoundsTimer = setTimeout(() => this.fitRouteBounds(attempt + 1), 100);
        return;
      }
      const boundsGroup = [];
      if (this.routePolyline?.getLatLngs?.()?.length > 0) boundsGroup.push(this.routePolyline);
      if (this.secondaryRoutePolyline?.getLatLngs?.()?.length > 0) boundsGroup.push(this.secondaryRoutePolyline);
      if (boundsGroup.length > 0) {
        try { this.map.fitBounds(new L.featureGroup(boundsGroup).getBounds(), { padding: [35, 35], maxZoom: 15 }); } catch {}
      } else if (this.activePolylineCoords?.length > 0) {
        try { this.map.fitBounds(L.latLngBounds(this.activePolylineCoords), { padding: [35, 35], maxZoom: 15 }); } catch {}
      }
    },

    /** Remove route overlay layers and reset their collections. */
    clearRouteOverlays() {
      if (!this.map) return;
      const clearArr = (arr) => {
        if (Array.isArray(arr)) arr.forEach(m => this.map.removeLayer(m));
        return [];
      };
      this.stopMarkers = clearArr(this.stopMarkers);
      this.secondaryStopMarkers = clearArr(this.secondaryStopMarkers);
      this.directionalArrowMarkers = clearArr(this.directionalArrowMarkers);
      if (this.routePolyline) { this.map.removeLayer(this.routePolyline); this.routePolyline = null; }
      if (this.secondaryRoutePolyline) { this.map.removeLayer(this.secondaryRoutePolyline); this.secondaryRoutePolyline = null; }
    },

    clearAll() {
      if (!this.map) return;
      this.clearAllBusMarkers();
      this.clearVehicleTrail();
      this.clearRouteOverlays();
      this.lastStopsFingerprint = null;
      this._hasFittedInitialBounds = false;
      this.updateRouteSourceBadge(null);
    },

    /** Shows/hides the 'estimated route' badge inside the map container. */
    updateRouteSourceBadge(geometryInfo) {
      if (!this.map) return;
      this._lastGeometryInfo = geometryInfo;
      let badge = document.getElementById('route-source-badge');
      if (!badge && this.map.getContainer()) {
        badge = document.createElement('div');
        badge.id = 'route-source-badge';
        badge.className = 'route-source-badge';
        this.map.getContainer().appendChild(badge);
      }
      if (!badge) return;
      if (geometryInfo && geometryInfo.estimated) {
        badge.textContent = mapT('map.routeEst.badge', null, '⚠️ Traçat estimat');
        badge.title = mapT('map.routeEst.title', null, "Aquest traçat està calculat (OSRM o interpolació entre parades) i pot no coincidir exactament amb la ruta real de l'operador.");
        badge.style.display = 'block';
      } else {
        badge.style.display = 'none';
      }
    }
  });
})();
