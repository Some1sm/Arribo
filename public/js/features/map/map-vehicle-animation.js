// Smooth vehicle LERP gliding, trail polylines, stop focus, and map resize for TransitMap.

(function () {
  'use strict';

  function applyDomRotation(obj, el, bearing) {
    const roundedAngle = Math.round(bearing);
    if (roundedAngle !== obj._lastRenderedAngle) {
      obj._lastRenderedAngle = roundedAngle;
      const cone = obj.coneEl || (obj.coneEl = el.querySelector('.bus-heading-cone'));
      if (cone) cone.style.transform = `rotate(${roundedAngle}deg)`;
    }
    // Anti-flicker hysteresis: West (200°-340°), East (20°-160°); keep prior in deadbands.
    if (bearing >= 200 && bearing <= 340) obj.isFacingWest = true;
    else if (bearing >= 20 && bearing <= 160) obj.isFacingWest = false;

    if (obj.isFacingWest !== obj._lastRenderedWest) {
      obj._lastRenderedWest = obj.isFacingWest;
      const icon = obj.iconEl || (obj.iconEl = el.querySelector('.bus-icon-inner'));
      if (icon) icon.style.transform = `scaleX(${obj.isFacingWest ? -1 : 1})`;
    }
  }

  Object.assign(window.TransitMap.prototype, {
    // Smooth continuous client-side gliding with dt-scaled LERP, local segment hint, and anti-flicker hysteresis
    stepBusAnimation(nowSec) {
      if (!this.busMarkersMap || this.busMarkersMap.size === 0) {
        this._lastAnimSec = null;
        return false;
      }

      const reducedMotion = Boolean(typeof window !== 'undefined' && window.TransitUtils?.prefersReducedMotion?.());
      const ts = Number.isFinite(nowSec) ? nowSec : (performance.now() / 1000);
      const dt = (!reducedMotion && this._lastAnimSec) ? Math.min(0.06, Math.max(0.004, ts - this._lastAnimSec)) : 0.0167;
      this._lastAnimSec = reducedMotion ? null : ts;
      const posAlpha = 1 - Math.exp(-5.0 * dt);
      const rotAlpha = 1 - Math.exp(-7.5 * dt);
      let hasActiveMotion = false;

      for (const [, obj] of this.busMarkersMap.entries()) {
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
            const snappedStep = this.snapToPolyline(smoothLat, smoothLon, obj.targetPolyline, obj._segIdx ?? -1);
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

      if (!hasActiveMotion) this._lastAnimSec = null;
      return hasActiveMotion;
    },

    renderVehicleTrail(trailPoints = [], color = '#00f2fe') {
      this.clearVehicleTrail();
      if (!this.map || !Array.isArray(trailPoints) || trailPoints.length < 2) return;
      const validPoints = trailPoints.filter(p => p && typeof p.lat === 'number' && typeof p.lon === 'number');
      if (validPoints.length < 2) return;

      const segments = [];
      let currentSegment = [[validPoints[0].lat, validPoints[0].lon]];
      for (let i = 1; i < validPoints.length; i++) {
        const prev = validPoints[i - 1];
        const curr = validPoints[i];
        const dLat = curr.lat - prev.lat;
        const dLon = curr.lon - prev.lon;
        if (dLat * dLat + dLon * dLon > 0.0004) {
          if (currentSegment.length > 1) segments.push(currentSegment);
          currentSegment = [[curr.lat, curr.lon]];
        } else {
          currentSegment.push([curr.lat, curr.lon]);
        }
      }
      if (currentSegment.length > 1) segments.push(currentSegment);
      if (segments.length === 0) return;

      this.vehicleTrailPolyline = L.polyline(segments[segments.length - 1], {
        color: color || '#38bdf8', weight: 4, opacity: 0.85, dashArray: '6, 6', lineCap: 'round', lineJoin: 'round'
      }).addTo(this.map);
    },

    clearVehicleTrail() {
      if (this.vehicleTrailPolyline && this.map) {
        this.map.removeLayer(this.vehicleTrailPolyline);
        this.vehicleTrailPolyline = null;
      }
    },

    focusTargetStop(lat, lon, stopId = null) {
      const pair = window.TransitUtils.parseCoordPair(lat, lon);
      if (!this.map || !pair) return;
      const targetLat = pair.lat;
      const targetLon = pair.lon;
      if (window.TransitUtils?.prefersReducedMotion?.()) this.map.setView([targetLat, targetLon], 16, { animate: false });
      else this.map.flyTo([targetLat, targetLon], 16, { duration: 1.0 });
      this.invalidateSize();

      setTimeout(() => {
        this.invalidateSize();
        if (!this.stopMarkers || this.stopMarkers.length === 0) return;
        const match = this.stopMarkers.find(m => {
          if (stopId && m._stopMeta?.id && String(m._stopMeta.id) === String(stopId)) return true;
          const ll = m.getLatLng();
          return Math.abs(ll.lat - targetLat) < 0.0006 && Math.abs(ll.lng - targetLon) < 0.0006;
        });
        if (!match) return;
        try { match.openTooltip(); } catch {}
        const dot = match._dotEl || (match.getElement() ? match.getElement().querySelector('.stop-marker-dot') : null);
        if (dot) {
          dot.style.transform = 'scale(2.2)';
          dot.style.boxShadow = '0 0 16px var(--c10-primary, #009485)';
          dot.style.transition = 'transform 0.4s ease, box-shadow 0.4s ease';
          setTimeout(() => { if (dot) { dot.style.transform = ''; dot.style.boxShadow = ''; } }, 3000);
        }
      }, 450);
    },

    invalidateSize(options = { pan: false, debounceMoveend: true }) {
      if (!this.map || !this.map._loaded) return;
      const container = this.map.getContainer ? this.map.getContainer() : document.getElementById(this.containerId);
      if (!container || !container.isConnected || container.offsetParent === null || container.clientWidth === 0 || container.clientHeight === 0) {
        return;
      }
      try {
        this.map.invalidateSize(options);
        if (typeof this.renderer?._update === 'function') this.renderer._update();
        for (const layer of [this.routePolyline, this.secondaryRoutePolyline, this.vehicleTrailPolyline]) {
          if (typeof layer?.redraw === 'function') layer.redraw();
        }
      } catch {
        // Benign layout timing exception during rapid container transitions
      }
    }
  });
})();
