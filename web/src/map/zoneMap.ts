/** The zone picker's map: a draggable pin, the radius circle and the stops inside it. */
import L from 'leaflet';
import shadowUrl from 'leaflet/dist/images/marker-shadow.png?no-inline';
import retinaUrl from 'leaflet/dist/images/marker-icon-2x.png?no-inline';
import iconUrl from 'leaflet/dist/images/marker-icon.png?no-inline';
import { esc } from '../shared/text';
import { currentTheme, prefersReducedMotion, theme } from '../shared/settings';
import type { ZoneMapFactory } from '../shared/stops/zoneMap';
import { createBaseMap } from './base';
import { createEffect, createRoot } from 'solid-js';

/** Leaflet finds its own pin images by a CSS path the build does not keep. */
const pin = () =>
  L.icon({ iconUrl, iconRetinaUrl: retinaUrl, shadowUrl, iconSize: [25, 41], iconAnchor: [12, 41], popupAnchor: [1, -34], shadowSize: [41, 41] });

export const createZoneMap: ZoneMapFactory = async (element, { lat, lon, radius }) => {
  const base = createBaseMap(element, {
    theme: currentTheme(),
    center: [lat, lon],
    zoom: radius >= 3000 ? 12 : 13,
    zoomControl: true,
    attributionControl: false,
    // A circle and forty dots: plain elements.
    preferCanvas: false,
  });
  const map = base.map;
  const circle = L.circle([lat, lon], { radius, color: '#007a5a', weight: 2, fillColor: '#10b981', fillOpacity: 0.16 }).addTo(map);
  const stops = L.layerGroup().addTo(map);
  const marker = L.marker([lat, lon], { draggable: true, icon: pin() }).addTo(map);
  const stopTheme = createRoot((dispose) => {
    createEffect(theme, (next) => base.setTheme(next));
    return dispose;
  });

  return {
    setCenter(nextLat, nextLon, zoom) {
      marker.setLatLng([nextLat, nextLon]);
      circle.setLatLng([nextLat, nextLon]);
      if (zoom != null) map.setView([nextLat, nextLon], zoom, { animate: !prefersReducedMotion() });
    },
    zoom: () => map.getZoom(),
    setRadius: (meters) => { circle.setRadius(meters); },
    fitCircle(padding = 24) {
      map.fitBounds(circle.getBounds(), { padding: [padding, padding], maxZoom: 15, animate: !prefersReducedMotion() });
    },
    showStops(list) {
      stops.clearLayers();
      for (const stop of list) {
        const at: [number, number] = [Number(stop.lat), Number(stop.lon)];
        if (stop.lat == null || stop.lon == null || !at.every(Number.isFinite)) continue;
        L.circleMarker(at, { radius: 5, color: '#ffffff', weight: 1.5, fillColor: stop.lines?.[0]?.color || '#10b981', fillOpacity: 0.95 })
          .bindTooltip(`${esc(stop.name)} (${Number(stop.distanceMeters) || 0} m)`)
          .addTo(stops);
      }
    },
    invalidateSize: () => { map.invalidateSize({ animate: false }); },
    onPick(handler) {
      marker.off('dragend').on('dragend', () => {
        const at = marker.getLatLng();
        handler(at.lat, at.lng);
      });
      map.off('click').on('click', (event: L.LeafletMouseEvent) => handler(event.latlng.lat, event.latlng.lng));
    },
    destroy() {
      stopTheme();
      base.destroy();
    },
  };
};
