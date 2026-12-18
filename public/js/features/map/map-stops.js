// Stop rendering, route overlays, and congestion heatmap for TransitMap.

(function () {
  'use strict';

  const { escHtml, mapT, snapStopToPolyline } = window.TransitMapHelpers;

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
      ? `<div class="stop-marker-dot cancelled" aria-hidden="true"><span aria-hidden="true">✕</span></div>`
      : `<div class="stop-marker-dot${isTarget ? ' target' : ''}" aria-hidden="true"${isTarget ? ` style="--stop-color:${safeLineColor};"` : ''}></div>`;
    return L.divIcon({
      html,
      className: `c10-stop-marker ${isCancelled ? 'cancelled' : ''}`,
      iconSize: [24, 24],
      iconAnchor: [12, 12]
    });
  }

  function buildPrimaryStopTooltip(stop, stopSeq, safeLineColor, isCancelled) {
    if (isCancelled) {
      return `<div class="stop-tooltip-col"><div class="stop-tooltip-row"><span class="stop-tooltip-badge stop-tooltip-badge--cancelled">${escHtml(mapT('map.stop.outOfService', null, '❌ FORA DE SERVEI'))}</span><span class="stop-tooltip-name-cancelled">${escHtml(stop.name)}</span></div><div class="stop-tooltip-desc">${escHtml(mapT('map.stop.cancelledDesc', null, 'Parada anul·lada temporalment per obres/tall'))}</div></div>`;
    }
    return `<div class="stop-tooltip-row"><span class="stop-tooltip-badge" style="background:${safeLineColor};">#${escHtml(stopSeq)}</span><span>${escHtml(stop.name)}</span></div>`;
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
                html: `<div class="stop-marker-dot secondary" aria-hidden="true" style="--stop-color:${secondaryColor};"></div>`,
                className: 'c10-stop-marker secondary',
                iconSize: [24, 24],
                iconAnchor: [12, 12]
              }),
              tooltipHtml: `<div class="stop-tooltip-row"><span class="stop-tooltip-badge" style="background:${secondaryColor};">${escHtml(mapT('map.stop.dir2', null, 'Sentit 2'))}</span><span>${escHtml(stop.name)}</span></div>`,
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
