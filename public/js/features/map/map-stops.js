// Stop rendering, route overlays, and congestion heatmap controller for TransitMap.

import { TransitUtils } from '../../shared/utils.js';
import { escHtml, mapT, snapStopToPolyline } from './map-helpers.js';
import { getMapHandlers } from './map-store.js';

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
    else getMapHandlers().inspectStop?.(stopIdentifier, stop.name);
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

export class MapStopsController {
  constructor({ mapInstance, store }) {
    this.mapInstance = mapInstance;
    this.store = store;
  }

  renderStops(stops, targetStopId = '', onStopClick = null, shouldFitBounds = false, lineColor = '#009485', customPolyline = null, secondaryPolyline = null, secondaryStops = null, secondaryColor = '#38bdf8', lineId = '', direction = '', geometryInfo = null) {
    const inst = this.mapInstance;
    if (!inst.map || inst.isItineraryMode) return;
    inst.updateRouteSourceBadge(geometryInfo);

    // NOTE: targetStopId intentionally excluded from fingerprint so clicking a new
    // target stop toggles styling on cached markers instead of rebuilding them all.
    const safeLineColor = TransitUtils?.safeCssColor ? TransitUtils.safeCssColor(lineColor) : lineColor;
    const polyHeadTail = (p) => (Array.isArray(p) && p.length ? `${p.length}:${p[0]}:${p[p.length - 1]}` : '0');
    const stopIds = stops.map(s => `${s.mouteStopId || s.id || s.code || ''}:${s.isCancelled ? 1 : 0}`).join(',');
    const stopsFingerprint = `${lineId}_${direction}_${stops.length}_${stopIds}_${safeLineColor}_${polyHeadTail(customPolyline)}_${polyHeadTail(secondaryPolyline)}`;
    const alreadyRendered = inst.lastStopsFingerprint === stopsFingerprint && inst.stopMarkers.length > 0;

    if (!alreadyRendered) {
      inst.clearAllBusMarkers();
      inst.clearVehicleTrail();
      inst.clearRouteOverlays();

      const latLngs = [];

      // 1. Render Primary Direction Stops
      stops.forEach((stop, index) => {
        const pair = TransitUtils.parseCoordPair(stop.lat, stop.lon);
        if (!pair) return;
        const stopLat = pair.lat;
        const stopLon = pair.lon;
        const snapped = snapStopToPolyline(stopLat, stopLon, customPolyline, 120);
        latLngs.push([stopLat, stopLon]);

        const stopIdentifier = String(stop.mouteStopId || stop.id || stop.code || '');
        const isTarget = stopIdentifier === String(targetStopId);
        const isCancelled = Boolean(stop.isCancelled);
        const stopSeq = stop.seq || index + 1;
        const marker = createStopMarker(inst, snapped || [stopLat, stopLon], {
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
        inst.stopMarkers.push(marker);
      });

      // 2. Render Secondary Direction Stops (if showing both directions)
      if (secondaryStops && secondaryStops.length > 0) {
        const primaryStopIds = new Set(stops.map(s => String(s.mouteStopId || s.id || s.code || '')));
        const primaryCoords = new Set(stops.map(s => {
          const p = TransitUtils.parseCoordPair(s.lat, s.lon);
          return p ? `${p.lat.toFixed(5)},${p.lon.toFixed(5)}` : null;
        }).filter(Boolean));

        secondaryStops.forEach((stop, index) => {
          const pair = TransitUtils.parseCoordPair(stop.lat, stop.lon);
          if (!pair) return;
          const stopLat = pair.lat;
          const stopLon = pair.lon;
          const stopIdentifier = String(stop.mouteStopId || stop.id || stop.code || '');
          const coordKey = `${stopLat.toFixed(5)},${stopLon.toFixed(5)}`;
          const secSnapped = secondaryPolyline ? snapStopToPolyline(stopLat, stopLon, secondaryPolyline, 120) : null;
          if (primaryStopIds.has(stopIdentifier) && primaryCoords.has(coordKey)) return;

          const stopSeq = stop.seq || index + 1;
          const marker = createStopMarker(inst, secSnapped || [stopLat, stopLon], {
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
          inst.secondaryStopMarkers.push(marker);
        });
      }

      // 3. Save polyline coordinates & draw polylines + arrows
      inst.activePolylineCoords = (customPolyline && customPolyline.length > 1) ? customPolyline : latLngs;
      if (inst.activePolylineCoords.length > 1) {
        inst.routePolyline = L.polyline(inst.activePolylineCoords, {
          color: lineColor || '#009485',
          weight: 4.5,
          opacity: 0.9,
          lineCap: 'round',
          lineJoin: 'round'
        }).addTo(inst.map);
        inst.directionalArrowMarkers.push(...inst.createDirectionalArrows(inst.activePolylineCoords, lineColor || '#009485'));
      }
      if (secondaryPolyline && secondaryPolyline.length > 1) {
        inst.secondaryRoutePolyline = L.polyline(secondaryPolyline, {
          color: secondaryColor || '#38bdf8',
          weight: 4,
          opacity: 0.85,
          dashArray: '8, 8',
          lineCap: 'round',
          lineJoin: 'round'
        }).addTo(inst.map);
        inst.directionalArrowMarkers.push(...inst.createDirectionalArrows(secondaryPolyline, secondaryColor || '#38bdf8'));
      }

      if (shouldFitBounds || !inst._hasFittedInitialBounds) {
        inst._hasFittedInitialBounds = true;
        inst.fitRouteBounds();
      }
      inst.lastStopsFingerprint = stopsFingerprint;
    }

    inst.applyStopTargetStyles(targetStopId);
  }

  renderCongestionHeatmap(segments) {
    const inst = this.mapInstance;
    if (!inst.map || !inst.trafficLayerGroup) return;
    inst.trafficLayerGroup.clearLayers();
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
      inst.trafficLayerGroup.addLayer(poly);
    });
  }

  clearCongestionHeatmap() {
    if (this.mapInstance.trafficLayerGroup) this.mapInstance.trafficLayerGroup.clearLayers();
  }

  toggleTrafficHeatmap(enable, segments = []) {
    const inst = this.mapInstance;
    inst.isTrafficEnabled = Boolean(enable);
    if (!inst.isTrafficEnabled) inst.clearCongestionHeatmap();
    else if (segments && segments.length > 0) inst.renderCongestionHeatmap(segments);
  }

  applyStopTargetStyles(targetStopId = '') {
    const inst = this.mapInstance;
    if (!inst.stopMarkers || inst.stopMarkers.length === 0) return;
    const targetStr = String(targetStopId || '');
    inst.stopMarkers.forEach(marker => {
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
  }

  fitRouteBounds(attempt = 0) {
    const inst = this.mapInstance;
    if (!inst.map) return;
    if (inst._fitBoundsTimer) { clearTimeout(inst._fitBoundsTimer); inst._fitBoundsTimer = null; }
    inst.map.invalidateSize({ pan: false });
    const size = inst.map.getSize();
    if (!size || size.x === 0 || size.y === 0) {
      if (attempt < 20) inst._fitBoundsTimer = setTimeout(() => inst.fitRouteBounds(attempt + 1), 100);
      return;
    }
    const boundsGroup = [];
    if (inst.routePolyline?.getLatLngs?.()?.length > 0) boundsGroup.push(inst.routePolyline);
    if (inst.secondaryRoutePolyline?.getLatLngs?.()?.length > 0) boundsGroup.push(inst.secondaryRoutePolyline);
    if (boundsGroup.length > 0) {
      try { inst.map.fitBounds(new L.featureGroup(boundsGroup).getBounds(), { padding: [35, 35], maxZoom: 15 }); } catch {}
    } else if (inst.activePolylineCoords?.length > 0) {
      try { inst.map.fitBounds(L.latLngBounds(inst.activePolylineCoords), { padding: [35, 35], maxZoom: 15 }); } catch {}
    }
  }

  clearRouteOverlays() {
    const inst = this.mapInstance;
    if (!inst.map) return;
    const clearArr = (arr) => {
      if (Array.isArray(arr)) arr.forEach(m => inst.map.removeLayer(m));
      return [];
    };
    inst.stopMarkers = clearArr(inst.stopMarkers);
    inst.secondaryStopMarkers = clearArr(inst.secondaryStopMarkers);
    inst.directionalArrowMarkers = clearArr(inst.directionalArrowMarkers);
    if (inst.routePolyline) { inst.map.removeLayer(inst.routePolyline); inst.routePolyline = null; }
    if (inst.secondaryRoutePolyline) { inst.map.removeLayer(inst.secondaryRoutePolyline); inst.secondaryRoutePolyline = null; }
  }

  clearAll() {
    const inst = this.mapInstance;
    if (!inst.map) return;
    inst.clearAllBusMarkers();
    inst.clearVehicleTrail();
    inst.clearRouteOverlays();
    inst.lastStopsFingerprint = null;
    inst._hasFittedInitialBounds = false;
    inst.updateRouteSourceBadge(null);
  }

  updateRouteSourceBadge(geometryInfo) {
    const inst = this.mapInstance;
    if (!inst.map) return;
    inst._lastGeometryInfo = geometryInfo;
    let badge = document.getElementById('route-source-badge');
    if (!badge && inst.map.getContainer()) {
      badge = document.createElement('div');
      badge.id = 'route-source-badge';
      badge.className = 'route-source-badge';
      inst.map.getContainer().appendChild(badge);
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
}
