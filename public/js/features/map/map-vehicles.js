// Bus/vehicle marker management, LERP gliding, trails & focus controller for TransitMap.

import { TransitUtils } from '../../shared/utils.js';
import {
  applyDomRotation,
  renderVehicleTrail,
  clearVehicleTrail,
  focusTargetStop,
  invalidateSize
} from './map-camera.js';
import { vehicleIconForMode } from './map-helpers.js';
import {
  isTimetableGhost,
  resolveBusMode,
  bindGhostNoticeToggle,
  buildBusPopupHtml
} from './map-vehicle-popups.js';

function buildBusMarkerDom(bus, { isSelected, isGhost, isEst, bearingAngle, pinBg, pinInk }) {
  const isHeadingWest = bearingAngle > 180 && bearingAngle < 360;
  const iconHtml = isGhost ? '<span aria-hidden="true">⚡</span>' : vehicleIconForMode(resolveBusMode(bus));
  const html = bus.isTerminalLayover ? `<div class="live-bus-marker-wrap ${isSelected ? 'selected' : ''} ${isGhost ? 'ghost-bus' : ''}" aria-hidden="true"><div class="bus-selection-ring" style="${isSelected ? '' : 'display:none;'}"></div><div class="live-bus-pin" style="background: ${isGhost ? 'rgba(15, 23, 42, 0.88)' : 'linear-gradient(135deg, #3b82f6 0%, #1d4ed8 100%)'}; color: ${pinInk};"><span class="bus-icon-inner" aria-hidden="true">${isGhost ? '<span aria-hidden="true">⚡</span>' : '<span aria-hidden="true">🅿️</span>'}</span>${isGhost ? '<span class="bus-status-dot ghost"></span>' : ''}</div></div>`
    : `<div class="live-bus-marker-wrap ${isSelected ? 'selected' : ''} ${isGhost ? 'ghost-bus' : ''} ${(bus.positionSource === 'gtfsrt' || bus.positionSource === 'metro_predictions') ? 'is-train' : ''}" aria-hidden="true"><div class="bus-selection-ring" style="${isSelected ? '' : 'display:none;'}"></div><div class="bus-heading-cone" style="transform: rotate(${bearingAngle}deg);"><div class="bus-heading-arrow"></div></div><div class="live-bus-pin" style="background: ${pinBg}; color: ${pinInk};"><span class="bus-icon-inner" aria-hidden="true" style="transform: scaleX(${isHeadingWest ? -1 : 1});">${iconHtml}</span><span class="bus-status-dot ${isGhost ? 'ghost' : (isEst ? 'estimated' : 'live')}"></span></div></div>`;
  return { html, isHeadingWest };
}

function reconcileMissingMarkers(mapInst, activeBuses, currentTripIds, activePhysicalVehIds, activeDirsWithLiveGps, now) {
  for (const [tId, obj] of mapInst.busMarkersMap.entries()) {
    if (currentTripIds.has(tId)) continue;
    const elapsedSec = (now - (obj.lastUpdated || now)) / 1000;
    const objVehId = String(obj.busData?.vehicleId || '').trim();
    const objVehRef = String(obj.busData?.vehicleRef || '').trim();

    const isVehHandledByActiveKey = Boolean(
      (objVehId && activePhysicalVehIds.has(objVehId)) ||
      (objVehRef && !objVehRef.startsWith('EST_') && activePhysicalVehIds.has(objVehRef))
    );

    let isNearLiveBus = false;
    if (obj.marker && obj.marker.getLatLng) {
      const mPos = obj.marker.getLatLng();
      isNearLiveBus = activeBuses.some(b => {
        const bLat = b.lat !== undefined ? b.lat : b.latitude;
        const bLon = b.lon !== undefined ? b.lon : b.longitude;
        if (bLat === undefined || bLon === undefined) return false;
        return mapInst.calculateDistanceMeters(mPos.lat, mPos.lng, Number(bLat), Number(bLon)) < 800;
      });
    }

    const isDirectionCovered = Boolean(isTimetableGhost(obj.busData) && obj.busData?.direction !== undefined && activeDirsWithLiveGps.has(String(obj.busData.direction)));

    if (elapsedSec > 90 || isVehHandledByActiveKey || isNearLiveBus || isDirectionCovered) {
      mapInst.map.removeLayer(obj.marker);
      mapInst.busMarkersMap.delete(tId);
    } else {
      if (obj.busData) obj.busData.isEstimated = true;
      if (obj.popupCtx) obj.popupCtx.isEst = true;
      const pinEl = obj.marker.getElement()?.querySelector('.live-bus-pin');
      if (pinEl) pinEl.style.background = 'linear-gradient(135deg, #f59e0b 0%, #d97706 100%)';
      const dotEl = obj.marker.getElement()?.querySelector('.bus-status-dot');
      if (dotEl) dotEl.className = 'bus-status-dot estimated';
      if (obj.busData) {
        mapInst.applyMarkerAccessibleName(obj.marker, mapInst.buildVehicleAriaLabel(obj.busData, obj.popupCtx || { isEst: true }));
      }
    }
  }
}

export class MapVehiclesController {
  constructor({ mapInstance, store }) {
    this.mapInstance = mapInstance;
    this.store = store;
    bindGhostNoticeToggle();
  }

  clearAllBusMarkers() {
    const inst = this.mapInstance;
    if (!inst.map) return;
    inst.clearVehicleTrail();
    for (const [, obj] of inst.busMarkersMap.entries()) {
      if (obj.marker) inst.map.removeLayer(obj.marker);
    }
    inst.busMarkersMap.clear();
    inst.selectedVehicleId = null;
    inst.lastStopsFingerprint = null;
    inst._hasFittedInitialBounds = false;
  }

  // Stable identity across REST and SSE sources: prefer real vehicleId; fall back to tripId for EST_.
  busMarkerKey(bus) {
    const vehId = String(bus?.vehicleId || '').trim();
    if (vehId && !vehId.startsWith('EST_')) return vehId;
    const tripId = String(bus?.tripId || '').trim();
    if (tripId) return tripId;
    return vehId || `${bus?.lat}_${bus?.lon}`;
  }

  isBusSelected(bus, selectedId = this.mapInstance.selectedVehicleId) {
    if (!selectedId || !bus) return false;
    const s = String(selectedId).trim();
    return String(bus.tripId || '').trim() === s ||
           String(bus.vehicleId || '').trim() === s ||
           String(bus.id || '').trim() === s;
  }

  highlightBus(selectedVehicleId, shouldPan = false, coords = null) {
    const inst = this.mapInstance;
    inst.selectedVehicleId = selectedVehicleId;
    let targetLatLng = null;

    for (const [, obj] of inst.busMarkersMap.entries()) {
      const isSel = inst.isBusSelected(obj.busData, selectedVehicleId);
      const el = obj.marker.getElement();
      if (el) {
        const wrapEl = el.querySelector('.live-bus-marker-wrap');
        if (wrapEl) {
          wrapEl.classList.toggle('selected', isSel);
          const ringEl = el.querySelector('.bus-selection-ring');
          if (ringEl) ringEl.style.display = isSel ? 'block' : 'none';
        }
        obj.marker.setZIndexOffset(isSel ? 5000 : 2000);
      }
      if (isSel) targetLatLng = obj.marker.getLatLng();
    }

    if (!targetLatLng && coords) {
      const fallbackPair = TransitUtils.parseCoordPair(coords.lat, coords.lon);
      if (fallbackPair) targetLatLng = L.latLng(fallbackPair.lat, fallbackPair.lon);
    }

    if (shouldPan && targetLatLng && inst.map) {
      const currentZoom = inst.map.getZoom();
      const reduceMotion = !!TransitUtils?.prefersReducedMotion?.();
      inst.map.setView(targetLatLng, Math.max(currentZoom, 15), reduceMotion ? { animate: false } : { animate: true, duration: 0.6 });
    }
  }

  openBusPopup(selectedVehicleId) {
    const inst = this.mapInstance;
    if (!selectedVehicleId) return;
    const s = String(selectedVehicleId).trim();
    for (const [, obj] of inst.busMarkersMap.entries()) {
      if (inst.isBusSelected(obj.busData, s)) { obj.marker.openPopup(); break; }
    }
  }

  buildBusPopupHtml(bus, ctx = {}) {
    return buildBusPopupHtml(bus, ctx);
  }

  updateBusMarkers(activeBuses, lineColor = '#009485', secondaryColor = '#38bdf8', selectedVehicleId = null, onBusClick = null, lineId = null) {
    const inst = this.mapInstance;
    if (!inst.map || inst.isItineraryMode) {
      if (inst.isItineraryMode && inst.busMarkersMap.size > 0) inst.clearAllBusMarkers();
      return;
    }
    if (lineId && inst.currentLineId && String(inst.currentLineId) !== String(lineId)) inst.clearAllBusMarkers();
    if (lineId) inst.currentLineId = String(lineId);
    if (selectedVehicleId !== null) inst.selectedVehicleId = selectedVehicleId;

    if (!activeBuses || activeBuses.length === 0) {
      for (const [, obj] of inst.busMarkersMap.entries()) {
        if (obj.marker) inst.map.removeLayer(obj.marker);
      }
      inst.busMarkersMap.clear();
      return;
    }

    const now = Date.now();
    const currentTripIds = new Set(activeBuses.map(b => inst.busMarkerKey(b)));
    const activePhysicalVehIds = new Set();
    for (const b of activeBuses) {
      const vid = String(b.vehicleId || '').trim();
      const vref = String(b.vehicleRef || '').trim();
      if (vid) activePhysicalVehIds.add(vid);
      if (vref && !vref.startsWith('EST_')) activePhysicalVehIds.add(vref);
    }
    const activeDirsWithLiveGps = new Set(activeBuses.filter(b => !b.isEstimated).map(b => String(b.direction)));

    reconcileMissingMarkers(inst, activeBuses, currentTripIds, activePhysicalVehIds, activeDirsWithLiveGps, now);

    const secondaryCoords = (inst.secondaryRoutePolyline) ? inst.secondaryRoutePolyline.getLatLngs().map(p => [p.lat, p.lng]) : null;
    const markersByPhysId = new Map();
    const ghostMarkerKeys = new Set();
    const togglePhys = (id, key, add) => {
      if (!id) return;
      let keys = markersByPhysId.get(id);
      if (add) {
        if (!keys) { keys = new Set(); markersByPhysId.set(id, keys); }
        keys.add(key);
      } else if (keys) {
        keys.delete(key);
        if (keys.size === 0) markersByPhysId.delete(id);
      }
    };
    const indexMarker = (key, busData, add = true) => {
      const exVid = String(busData?.vehicleId || '').trim();
      const exVref = String(busData?.vehicleRef || '').trim();
      if (exVid) togglePhys(exVid, key, add);
      if (exVref && !exVref.startsWith('EST_')) togglePhys(exVref, key, add);
      if (add && isTimetableGhost(busData)) ghostMarkerKeys.add(key);
      else if (!add) ghostMarkerKeys.delete(key);
    };
    const removeBusMarker = (key) => {
      const existingObj = inst.busMarkersMap.get(key);
      if (!existingObj) { ghostMarkerKeys.delete(key); return; }
      inst.map.removeLayer(existingObj.marker);
      inst.busMarkersMap.delete(key);
      indexMarker(key, existingObj.busData, false);
    };
    for (const [existingKey, existingObj] of inst.busMarkersMap.entries()) {
      indexMarker(existingKey, existingObj.busData, true);
    }

    (activeBuses || []).forEach(bus => {
      const bLat = bus.lat !== undefined ? bus.lat : bus.latitude;
      const bLon = bus.lon !== undefined ? bus.lon : bus.longitude;
      if (bLat === undefined || bLon === undefined || bLat === null || bLon === null) return;
      bus.lat = Number(bLat);
      bus.lon = Number(bLon);

      const isSelected = inst.isBusSelected(bus, inst.selectedVehicleId);
      let isSecDir = (String(bus.direction) === '1' || bus.direction === 1) && secondaryCoords && secondaryCoords.length > 1;

      if (!isSecDir && secondaryCoords && secondaryCoords.length > 1 && inst.activePolylineCoords && inst.activePolylineCoords.length > 1) {
        if (bus.direction === undefined || bus.direction === null || bus.direction === '') {
          const snapPrimary = inst.snapToPolyline(bus.lat, bus.lon, inst.activePolylineCoords);
          const snapSecondary = inst.snapToPolyline(bus.lat, bus.lon, secondaryCoords);
          const brg = (bus.bearing !== undefined && bus.bearing !== null && Number.isFinite(Number(bus.bearing))) ? Number(bus.bearing) : null;
          const angPenalty = snapBearing => {
            if (brg === null || !Number.isFinite(Number(snapBearing))) return 0;
            let diff = Math.abs((brg - Number(snapBearing)) % 360);
            if (diff > 180) diff = 360 - diff;
            return diff > 100 ? 150 : (diff > 60 ? 40 : 0);
          };
          if ((snapSecondary.distanceMeters + angPenalty(snapSecondary.bearing)) < (snapPrimary.distanceMeters + angPenalty(snapPrimary.bearing))) {
            isSecDir = true;
          }
        }
      }

      const targetPolyline = isSecDir ? secondaryCoords : (inst.activePolylineCoords || []);
      const busColor = isSecDir ? secondaryColor : lineColor;
      const markerKey = inst.busMarkerKey(bus);
      const followRoute = !bus.offRoute && bus.positionSource !== 'gtfsrt' && targetPolyline && targetPolyline.length > 1;
      let snapped = { lat: bus.lat, lon: bus.lon, bearing: bus.bearing || 0 };
      if (followRoute) {
        const prevSeg = inst.busMarkersMap.get(markerKey)?._segIdx ?? -1;
        snapped = inst.snapToPolyline(bus.lat, bus.lon, targetPolyline, prevSeg);
      }

      const isGhost = isTimetableGhost(bus);
      const isEst = Boolean(bus.isEstimated);
      const reportedBearing = (bus.bearing !== undefined && bus.bearing !== null && Number.isFinite(Number(bus.bearing))) ? Number(bus.bearing) : null;
      const roadBearing = (snapped.bearing !== undefined && snapped.bearing !== null && Number.isFinite(Number(snapped.bearing))) ? Number(snapped.bearing) : null;
      const bearingAngle = Math.round(reportedBearing !== null ? reportedBearing : (roadBearing !== null ? roadBearing : 0));
      const popupCtx = { isGhost, isEst, isSecDir, busColor, snapped, bearingAngle, lineCode: inst.currentLineId, showLineLink: false };

      const pinBaseColor = isGhost ? '#0f172a' : (isEst ? '#f59e0b' : (bus.isTerminalLayover ? '#1d4ed8' : (busColor || '#10b981')));
      const pinBg = isGhost ? 'rgba(15, 23, 42, 0.88)' : (isEst ? 'linear-gradient(135deg, #f59e0b 0%, #d97706 100%)' : (bus.isTerminalLayover ? 'linear-gradient(135deg, #3b82f6 0%, #1d4ed8 100%)' : (busColor || 'linear-gradient(135deg, #10b981 0%, #059669 100%)')));
      const pinInk = isGhost ? '#fbbf24' : (TransitUtils?.contrastInk ? TransitUtils.contrastInk(pinBaseColor) : '#ffffff');

      const physRef = String(bus.vehicleRef || '').trim();
      const physId = String(bus.vehicleId || '').trim();
      const matchPhys = (!physRef.startsWith('EST_') && physRef) || (!physId.startsWith('EST_') && physId) || '';
      if (matchPhys) {
        for (const existingKey of markersByPhysId.get(matchPhys) || []) {
          if (existingKey !== markerKey) removeBusMarker(existingKey);
        }
        if (physId && physId !== matchPhys) {
          for (const existingKey of markersByPhysId.get(physId) || []) {
            if (existingKey !== markerKey && String(inst.busMarkersMap.get(existingKey)?.busData?.vehicleId || '').trim() === physId) {
              removeBusMarker(existingKey);
            }
          }
        }
        if (!bus.isEstimated && ghostMarkerKeys.size > 0) {
          for (const existingKey of ghostMarkerKeys) {
            if (existingKey === markerKey) continue;
            const existingObj = inst.busMarkersMap.get(existingKey);
            if (!existingObj) { ghostMarkerKeys.delete(existingKey); continue; }
            const exData = existingObj.busData;
            if (String(exData?.direction) === String(bus.direction) || inst.calculateDistanceMeters(snapped.lat, snapped.lon, Number(exData?.lat || 0), Number(exData?.lon || 0)) < 1200) {
              removeBusMarker(existingKey);
            }
          }
        }
      }

      const vehicleLabel = inst.buildVehicleAriaLabel(bus, popupCtx);

      if (inst.busMarkersMap.has(markerKey)) {
        const obj = inst.busMarkersMap.get(markerKey);
        indexMarker(markerKey, obj.busData, false);
        obj.busData = bus;
        indexMarker(markerKey, bus, true);
        obj.popupCtx = popupCtx;
        obj.targetLat = snapped.lat;
        obj.targetLon = snapped.lon;
        obj._segIdx = snapped.index ?? -1;
        obj.targetBearing = bearingAngle;
        obj.reportedBearing = reportedBearing;
        obj.targetPolyline = followRoute ? targetPolyline : null;
        obj.lastUpdated = now;
        inst.applyMarkerAccessibleName(obj.marker, vehicleLabel);
        if (obj.marker.isPopupOpen?.()) obj.marker.setPopupContent(inst.buildBusPopupHtml(bus, popupCtx));
        if (bus.isTerminalLayover) obj.marker.setLatLng([snapped.lat, snapped.lon]);

        const el = obj.marker.getElement();
        if (el) {
          const wrapEl = obj.wrapEl || (obj.wrapEl = el.querySelector('.live-bus-marker-wrap'));
          if (wrapEl) {
            wrapEl.classList.toggle('selected', isSelected);
            wrapEl.classList.toggle('ghost-bus', isGhost);
            const ringEl = obj.ringEl || (obj.ringEl = el.querySelector('.bus-selection-ring'));
            if (ringEl) ringEl.style.display = isSelected ? 'block' : 'none';
          }
          const pinEl = obj.pinEl || (obj.pinEl = el.querySelector('.live-bus-pin'));
          if (pinEl) { pinEl.style.background = pinBg; pinEl.style.color = pinInk; }
          const dotEl = obj.dotEl || (obj.dotEl = el.querySelector('.bus-status-dot'));
          if (dotEl) dotEl.className = `bus-status-dot ${isGhost ? 'ghost' : (isEst ? 'estimated' : 'live')}`;
          const iconInner = obj.iconEl || (obj.iconEl = el.querySelector('.bus-icon-inner'));
          if (iconInner) {
            const vMode = resolveBusMode(bus);
            const iconKey = isGhost ? 'ghost' : (bus.isTerminalLayover ? 'layover' : vMode);
            if (obj._lastIconKey !== iconKey) {
              obj._lastIconKey = iconKey;
              iconInner.setAttribute('aria-hidden', 'true');
              iconInner.innerHTML = isGhost ? '<span aria-hidden="true">⚡</span>' : (bus.isTerminalLayover ? '<span aria-hidden="true">🅿️</span>' : vehicleIconForMode(vMode));
            }
          }
          obj.marker.setZIndexOffset(isSelected ? 5000 : (isGhost ? 1500 : 2000));
        }
      } else {
        const { html: busHtml, isHeadingWest } = buildBusMarkerDom(bus, { isSelected, isGhost, isEst, bearingAngle, pinBg, pinInk });
        const marker = L.marker([snapped.lat, snapped.lon], {
          icon: L.divIcon({ html: busHtml, className: 'c10-live-bus-icon', iconSize: [44, 44], iconAnchor: [22, 22] }),
          title: vehicleLabel,
          zIndexOffset: isSelected ? 5000 : (isGhost ? 1500 : 2000)
        }).addTo(inst.map);
        inst.applyMarkerAccessibleName(marker, vehicleLabel);

        const busRoot = marker.getElement();
        const vModeInit = resolveBusMode(bus);
        const entry = {
          marker, busData: bus, popupCtx, targetLat: snapped.lat, targetLon: snapped.lon,
          _segIdx: snapped.index ?? -1, targetBearing: bearingAngle, reportedBearing,
          currentBearing: bearingAngle, isFacingWest: isHeadingWest, lastUpdated: now,
          targetPolyline: followRoute ? targetPolyline : null,
          _lastIconKey: isGhost ? 'ghost' : (bus.isTerminalLayover ? 'layover' : vModeInit),
          wrapEl: busRoot ? busRoot.querySelector('.live-bus-marker-wrap') : null,
          ringEl: busRoot ? busRoot.querySelector('.bus-selection-ring') : null,
          pinEl: busRoot ? busRoot.querySelector('.live-bus-pin') : null,
          dotEl: busRoot ? busRoot.querySelector('.bus-status-dot') : null,
          coneEl: busRoot ? busRoot.querySelector('.bus-heading-cone') : null,
          iconEl: busRoot ? busRoot.querySelector('.bus-icon-inner') : null
        };
        const isNarrowPopup = typeof window !== 'undefined' && window.innerWidth <= 640;
        marker.bindPopup(() => inst.buildBusPopupHtml(entry.busData, entry.popupCtx), {
          className: 'arribo-bus-popup',
          minWidth: isNarrowPopup ? 220 : 290,
          maxWidth: isNarrowPopup ? 276 : 350,
          maxHeight: 520,
          autoPan: true,
          autoPanPaddingTopLeft: isNarrowPopup ? [10, 56] : [24, 68],
          autoPanPaddingBottomRight: isNarrowPopup ? [10, 24] : [24, 52],
          keepInView: true,
          closeButton: true
        });
        if (onBusClick) marker.on('click', () => onBusClick(entry.busData));
        inst.busMarkersMap.set(markerKey, entry);
        indexMarker(markerKey, bus, true);
      }
    });
  }

  stepBusAnimation(nowSec) {
    const inst = this.mapInstance;
    if (!inst.busMarkersMap || inst.busMarkersMap.size === 0) {
      inst._lastAnimSec = null;
      return false;
    }

    const reducedMotion = Boolean(TransitUtils?.prefersReducedMotion?.());
    const ts = Number.isFinite(nowSec) ? nowSec : (performance.now() / 1000);
    const dt = (!reducedMotion && inst._lastAnimSec) ? Math.min(0.06, Math.max(0.004, ts - inst._lastAnimSec)) : 0.0167;
    inst._lastAnimSec = reducedMotion ? null : ts;
    const posAlpha = 1 - Math.exp(-5.0 * dt);
    const rotAlpha = 1 - Math.exp(-7.5 * dt);
    let hasActiveMotion = false;

    for (const [, obj] of inst.busMarkersMap.entries()) {
      const bus = obj.busData;
      if (!bus || !obj.marker) continue;
      const currentPos = obj.marker.getLatLng();
      if (!currentPos) continue;

      if (bus.isTerminalLayover) {
        if (Math.abs(currentPos.lat - bus.lat) > 0.000002 || Math.abs(currentPos.lng - bus.lon) > 0.000002) {
          obj.marker.setLatLng([bus.lat, bus.lon]);
        }
        continue;
      }

      const targetLat = obj.targetLat !== undefined ? obj.targetLat : bus.lat;
      const targetLon = obj.targetLon !== undefined ? obj.targetLon : bus.lon;
      let targetBearing = obj.targetBearing !== undefined ? obj.targetBearing : (bus.bearing || 0);

      if (reducedMotion) {
        if (currentPos.lat !== targetLat || currentPos.lng !== targetLon) obj.marker.setLatLng([targetLat, targetLon]);
        if (targetBearing !== null && typeof obj.marker.getElement === 'function') {
          const snappedBearing = ((targetBearing % 360) + 360) % 360;
          obj.currentBearing = snappedBearing;
          const el = obj.marker.getElement();
          if (el) applyDomRotation(obj, el, snappedBearing);
        }
        continue;
      }

      const dLat = targetLat - currentPos.lat;
      const dLon = targetLon - currentPos.lng;
      const distDeg = Math.sqrt(dLat * dLat + dLon * dLon);

      if (distDeg > 0.005) {
        obj.marker.setLatLng([targetLat, targetLon]);
      } else if (distDeg > 0.000002) {
        const smoothLat = currentPos.lat + dLat * posAlpha;
        const smoothLon = currentPos.lng + dLon * posAlpha;
        let nextLat = smoothLat;
        let nextLon = smoothLon;

        if (obj.targetPolyline && obj.targetPolyline.length > 2 && distDeg < 0.003) {
          const snappedStep = inst.snapToPolyline(smoothLat, smoothLon, obj.targetPolyline, obj._segIdx ?? -1);
          if (snappedStep && snappedStep.distanceMeters < 40) {
            obj._segIdx = snappedStep.index;
            nextLat = snappedStep.lat;
            nextLon = snappedStep.lon;
            if (obj.reportedBearing === null || obj.reportedBearing === undefined) {
              if (snappedStep.bearing !== undefined && Number.isFinite(snappedStep.bearing)) {
                obj.targetBearing = snappedStep.bearing;
                targetBearing = snappedStep.bearing;
              }
            }
          }
        }

        const remLat = targetLat - nextLat;
        const remLon = targetLon - nextLon;
        const remDistDeg = Math.sqrt(remLat * remLat + remLon * remLon);
        if (remDistDeg <= 0.000002 || remDistDeg >= distDeg - 1e-9) {
          obj.marker.setLatLng([targetLat, targetLon]);
        } else {
          obj.marker.setLatLng([nextLat, nextLon]);
          hasActiveMotion = true;
        }
      } else if (distDeg > 0) {
        obj.marker.setLatLng([targetLat, targetLon]);
      }

      if (targetBearing !== null && typeof obj.marker.getElement === 'function') {
        const el = obj.marker.getElement();
        if (el) {
          const normTarget = ((targetBearing % 360) + 360) % 360;
          let currentBearing = obj.currentBearing !== undefined ? obj.currentBearing : normTarget;
          const delta = (normTarget - currentBearing + 540) % 360 - 180;
          if (Math.abs(delta) >= 0.5 || obj._lastRenderedAngle === undefined) {
            currentBearing = (currentBearing + delta * rotAlpha + 360) % 360;
            const remainingDelta = (normTarget - currentBearing + 540) % 360 - 180;
            if (Math.abs(remainingDelta) < 0.5) currentBearing = normTarget;
            else hasActiveMotion = true;
            obj.currentBearing = currentBearing;
            applyDomRotation(obj, el, currentBearing);
          }
        }
      }
    }

    if (!hasActiveMotion) inst._lastAnimSec = null;
    return hasActiveMotion;
  }

  renderVehicleTrail(trailPoints = [], color = '#00f2fe') {
    return renderVehicleTrail(this.mapInstance, trailPoints, color);
  }

  clearVehicleTrail() {
    return clearVehicleTrail(this.mapInstance);
  }

  focusTargetStop(lat, lon, stopId = null) {
    return focusTargetStop(this.mapInstance, lat, lon, stopId);
  }

  invalidateSize(options = { pan: false, debounceMoveend: true }) {
    return invalidateSize(this.mapInstance, options);
  }
}
