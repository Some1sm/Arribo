/**
 * Camera, vehicle trail, and viewport helpers for TransitMap.
 */
import { TransitUtils } from '../../shared/utils.js';

export function applyDomRotation(obj, el, bearing) {
  const roundedAngle = Math.round(bearing);
  if (roundedAngle !== obj._lastRenderedAngle) {
    obj._lastRenderedAngle = roundedAngle;
    const cone = obj.coneEl || (obj.coneEl = el.querySelector('.bus-heading-cone'));
    if (cone) cone.style.transform = `rotate(${roundedAngle}deg)`;
  }
  if (bearing >= 200 && bearing <= 340) obj.isFacingWest = true;
  else if (bearing >= 20 && bearing <= 160) obj.isFacingWest = false;

  if (obj.isFacingWest !== obj._lastRenderedWest) {
    obj._lastRenderedWest = obj.isFacingWest;
    const icon = obj.iconEl || (obj.iconEl = el.querySelector('.bus-icon-inner'));
    if (icon) icon.style.transform = `scaleX(${obj.isFacingWest ? -1 : 1})`;
  }
}

export function renderVehicleTrail(inst, trailPoints = [], color = '#00f2fe') {
  inst.clearVehicleTrail();
  if (!inst.map || !Array.isArray(trailPoints) || trailPoints.length < 2) return;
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

  inst.vehicleTrailPolyline = L.polyline(segments[segments.length - 1], {
    color: color || '#38bdf8', weight: 4, opacity: 0.85, dashArray: '6, 6', lineCap: 'round', lineJoin: 'round'
  }).addTo(inst.map);
}

export function clearVehicleTrail(inst) {
  if (inst.vehicleTrailPolyline && inst.map) {
    inst.map.removeLayer(inst.vehicleTrailPolyline);
    inst.vehicleTrailPolyline = null;
  }
}

export function focusTargetStop(inst, lat, lon, stopId = null) {
  const pair = TransitUtils.parseCoordPair(lat, lon);
  if (!inst.map || !pair) return;
  const targetLat = pair.lat;
  const targetLon = pair.lon;
  if (TransitUtils?.prefersReducedMotion?.()) inst.map.setView([targetLat, targetLon], 16, { animate: false });
  else inst.map.flyTo([targetLat, targetLon], 16, { duration: 1.0 });
  inst.invalidateSize();

  setTimeout(() => {
    inst.invalidateSize();
    if (!inst.stopMarkers || inst.stopMarkers.length === 0) return;
    const match = inst.stopMarkers.find(m => {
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
}

export function invalidateSize(inst, options = { pan: false, debounceMoveend: true }) {
  if (!inst.map || !inst.map._loaded) return;
  const container = inst.map.getContainer ? inst.map.getContainer() : document.getElementById(inst.containerId);
  if (!container || !container.isConnected || container.offsetParent === null || container.clientWidth === 0 || container.clientHeight === 0) {
    return;
  }
  try {
    inst.map.invalidateSize(options);
    if (typeof inst.renderer?._update === 'function') inst.renderer._update();
    for (const layer of [inst.routePolyline, inst.secondaryRoutePolyline, inst.vehicleTrailPolyline]) {
      if (typeof layer?.redraw === 'function') layer.redraw();
    }
  } catch {
    // Benign layout timing exception during rapid container transitions
  }
}
