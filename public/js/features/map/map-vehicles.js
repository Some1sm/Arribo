// Bus/vehicle marker management, DOM reconciliation, and selection for TransitMap.

(function () {
  'use strict';

  const { vehicleIconForMode } = window.TransitMapHelpers;

  const isTimetableGhost = b => Boolean(
    b && (b.isGhostVehicle || b.isTheoretical ||
      (b.vehicleId && String(b.vehicleId).startsWith('EST_') && b.positionSource !== 'stop_predictions' && b.positionSource !== 'gps_extrapolated'))
  );

  const resolveBusMode = bus => bus.mode || (bus.positionSource === 'gtfsrt' ? 'rail' : (bus.positionSource === 'metro_predictions' ? 'metro' : 'bus'));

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
        window.__ArriboShared?.clearMarkerPopupState?.(obj.marker);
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

  Object.assign(window.TransitMap.prototype, {
    clearAllBusMarkers() {
      if (!this.map) return;
      this.clearVehicleTrail();
      for (const [, obj] of this.busMarkersMap.entries()) {
        if (obj.marker) {
          window.__ArriboShared?.clearMarkerPopupState?.(obj.marker);
          this.map.removeLayer(obj.marker);
        }
      }
      this.busMarkersMap.clear();
      this.selectedVehicleId = null;
      this.lastStopsFingerprint = null;
      this._hasFittedInitialBounds = false;
    },

    // Stable identity across REST and SSE sources: prefer real vehicleId; fall back to tripId for EST_.
    busMarkerKey(bus) {
      const vehId = String(bus?.vehicleId || '').trim();
      if (vehId && !vehId.startsWith('EST_')) return vehId;
      const tripId = String(bus?.tripId || '').trim();
      if (tripId) return tripId;
      return vehId || `${bus?.lat}_${bus?.lon}`;
    },

    isBusSelected(bus, selectedId = this.selectedVehicleId) {
      if (!selectedId || !bus) return false;
      const s = String(selectedId).trim();
      return String(bus.tripId || '').trim() === s ||
             String(bus.vehicleId || '').trim() === s ||
             String(bus.id || '').trim() === s;
    },

    highlightBus(selectedVehicleId, shouldPan = false, coords = null) {
      this.selectedVehicleId = selectedVehicleId;
      let targetLatLng = null;

      for (const [, obj] of this.busMarkersMap.entries()) {
        const isSel = this.isBusSelected(obj.busData, selectedVehicleId);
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
        const fallbackPair = window.TransitUtils.parseCoordPair(coords.lat, coords.lon);
        if (fallbackPair) targetLatLng = L.latLng(fallbackPair.lat, fallbackPair.lon);
      }

      if (shouldPan && targetLatLng && this.map) {
        const currentZoom = this.map.getZoom();
        const reduceMotion = !!window.TransitUtils?.prefersReducedMotion?.();
        this.map.setView(targetLatLng, Math.max(currentZoom, 15), reduceMotion ? { animate: false } : { animate: true, duration: 0.6 });
      }
    },

    openBusPopup(selectedVehicleId) {
      if (!selectedVehicleId) return;
      const s = String(selectedVehicleId).trim();
      for (const [, obj] of this.busMarkersMap.entries()) {
        if (this.isBusSelected(obj.busData, s)) { obj.marker.openPopup(); break; }
      }
    },

    // Update active bus markers and attach road subpaths
    updateBusMarkers(activeBuses, lineColor = '#009485', secondaryColor = '#38bdf8', selectedVehicleId = null, onBusClick = null, lineId = null) {
      if (!this.map || this.isItineraryMode) {
        if (this.isItineraryMode && this.busMarkersMap.size > 0) this.clearAllBusMarkers();
        return;
      }
      if (lineId && this.currentLineId && String(this.currentLineId) !== String(lineId)) this.clearAllBusMarkers();
      if (lineId) this.currentLineId = String(lineId);
      if (selectedVehicleId !== null) this.selectedVehicleId = selectedVehicleId;

      if (!activeBuses || activeBuses.length === 0) {
        for (const [, obj] of this.busMarkersMap.entries()) {
          if (obj.marker) {
            window.__ArriboShared?.clearMarkerPopupState?.(obj.marker);
            this.map.removeLayer(obj.marker);
          }
        }
        this.busMarkersMap.clear();
        return;
      }

      const now = Date.now();
      const currentTripIds = new Set(activeBuses.map(b => this.busMarkerKey(b)));
      const activePhysicalVehIds = new Set();
      for (const b of activeBuses) {
        const vid = String(b.vehicleId || '').trim();
        const vref = String(b.vehicleRef || '').trim();
        if (vid) activePhysicalVehIds.add(vid);
        if (vref && !vref.startsWith('EST_')) activePhysicalVehIds.add(vref);
      }
      const activeDirsWithLiveGps = new Set(activeBuses.filter(b => !b.isEstimated).map(b => String(b.direction)));

      reconcileMissingMarkers(this, activeBuses, currentTripIds, activePhysicalVehIds, activeDirsWithLiveGps, now);

      const secondaryCoords = (this.secondaryRoutePolyline) ? this.secondaryRoutePolyline.getLatLngs().map(p => [p.lat, p.lng]) : null;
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
        const existingObj = this.busMarkersMap.get(key);
        if (!existingObj) { ghostMarkerKeys.delete(key); return; }
        window.__ArriboShared?.clearMarkerPopupState?.(existingObj.marker);
        this.map.removeLayer(existingObj.marker);
        this.busMarkersMap.delete(key);
        indexMarker(key, existingObj.busData, false);
      };
      for (const [existingKey, existingObj] of this.busMarkersMap.entries()) {
        indexMarker(existingKey, existingObj.busData, true);
      }

      (activeBuses || []).forEach(bus => {
        const bLat = bus.lat !== undefined ? bus.lat : bus.latitude;
        const bLon = bus.lon !== undefined ? bus.lon : bus.longitude;
        if (bLat === undefined || bLon === undefined || bLat === null || bLon === null) return;
        bus.lat = Number(bLat);
        bus.lon = Number(bLon);

        const isSelected = this.isBusSelected(bus, this.selectedVehicleId);
        let isSecDir = (String(bus.direction) === '1' || bus.direction === 1) && secondaryCoords && secondaryCoords.length > 1;

        if (!isSecDir && secondaryCoords && secondaryCoords.length > 1 && this.activePolylineCoords && this.activePolylineCoords.length > 1) {
          if (bus.direction === undefined || bus.direction === null || bus.direction === '') {
            const snapPrimary = this.snapToPolyline(bus.lat, bus.lon, this.activePolylineCoords);
            const snapSecondary = this.snapToPolyline(bus.lat, bus.lon, secondaryCoords);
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

        const targetPolyline = isSecDir ? secondaryCoords : (this.activePolylineCoords || []);
        const busColor = isSecDir ? secondaryColor : lineColor;
        const markerKey = this.busMarkerKey(bus);
        const followRoute = !bus.offRoute && bus.positionSource !== 'gtfsrt' && targetPolyline && targetPolyline.length > 1;
        let snapped = { lat: bus.lat, lon: bus.lon, bearing: bus.bearing || 0 };
        if (followRoute) {
          const prevSeg = this.busMarkersMap.get(markerKey)?._segIdx ?? -1;
          snapped = this.snapToPolyline(bus.lat, bus.lon, targetPolyline, prevSeg);
        }

        const isGhost = isTimetableGhost(bus);
        const isEst = Boolean(bus.isEstimated);
        const reportedBearing = (bus.bearing !== undefined && bus.bearing !== null && Number.isFinite(Number(bus.bearing))) ? Number(bus.bearing) : null;
        const roadBearing = (snapped.bearing !== undefined && snapped.bearing !== null && Number.isFinite(Number(snapped.bearing))) ? Number(snapped.bearing) : null;
        const bearingAngle = Math.round(reportedBearing !== null ? reportedBearing : (roadBearing !== null ? roadBearing : 0));
        const popupCtx = { isGhost, isEst, isSecDir, busColor, snapped, bearingAngle, lineCode: this.currentLineId, showLineLink: false };

        const pinBaseColor = isGhost ? '#0f172a' : (isEst ? '#f59e0b' : (bus.isTerminalLayover ? '#1d4ed8' : (busColor || '#10b981')));
        const pinBg = isGhost ? 'rgba(15, 23, 42, 0.88)' : (isEst ? 'linear-gradient(135deg, #f59e0b 0%, #d97706 100%)' : (bus.isTerminalLayover ? 'linear-gradient(135deg, #3b82f6 0%, #1d4ed8 100%)' : (busColor || 'linear-gradient(135deg, #10b981 0%, #059669 100%)')));
        const pinInk = isGhost ? '#fbbf24' : (window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(pinBaseColor) : '#ffffff');

        const physRef = String(bus.vehicleRef || '').trim();
        const physId = String(bus.vehicleId || '').trim();
        const matchPhys = (!physRef.startsWith('EST_') && physRef) || (!physId.startsWith('EST_') && physId) || '';
        if (matchPhys) {
          for (const existingKey of markersByPhysId.get(matchPhys) || []) {
            if (existingKey !== markerKey) removeBusMarker(existingKey);
          }
          if (physId && physId !== matchPhys) {
            for (const existingKey of markersByPhysId.get(physId) || []) {
              if (existingKey !== markerKey && String(this.busMarkersMap.get(existingKey)?.busData?.vehicleId || '').trim() === physId) {
                removeBusMarker(existingKey);
              }
            }
          }
          if (!bus.isEstimated && ghostMarkerKeys.size > 0) {
            for (const existingKey of ghostMarkerKeys) {
              if (existingKey === markerKey) continue;
              const existingObj = this.busMarkersMap.get(existingKey);
              if (!existingObj) { ghostMarkerKeys.delete(existingKey); continue; }
              const exData = existingObj.busData;
              if (String(exData?.direction) === String(bus.direction) || this.calculateDistanceMeters(snapped.lat, snapped.lon, Number(exData?.lat || 0), Number(exData?.lon || 0)) < 1200) {
                removeBusMarker(existingKey);
              }
            }
          }
        }

        const vehicleLabel = this.buildVehicleAriaLabel(bus, popupCtx);

        if (this.busMarkersMap.has(markerKey)) {
          const obj = this.busMarkersMap.get(markerKey);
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
          this.applyMarkerAccessibleName(obj.marker, vehicleLabel);
          if (obj.marker.isPopupOpen?.()) this.refreshBusPopup(obj.marker, bus, popupCtx, { onlyIfOpen: true });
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
          }).addTo(this.map);
          this.applyMarkerAccessibleName(marker, vehicleLabel);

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
          marker.bindPopup(() => this.buildBusPopupHtml(entry.busData, entry.popupCtx), {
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
          this.busMarkersMap.set(markerKey, entry);
          indexMarker(markerKey, bus, true);
        }
      });
    }
  });
})();
