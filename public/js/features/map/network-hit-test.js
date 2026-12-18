// Spatial route and bus click hit-testing with route popup builder for NetworkMap.

(function () {
  'use strict';

  Object.assign(window.NetworkMap.prototype, {
    /** Hit-tests visible route polylines on map click without enabling per-polyline
     *  mousemove hit-testing (keeps pan/zoom at 60 fps across 1,250+ routes). */
    handleRouteClick(e) {
      if (!this.map || !e?.latlng) return;
      if (Date.now() - this._lastPopupAt < 140) return;

      const clickPt = this.map.latLngToLayerPoint(e.latlng);

      if (this.busLayer && this.busMarkersMap.size > 0) {
        const hitRadius = (this._vehRadius || window.NetworkMapHelpers.vehicleRadiusForZoom(this.map.getZoom())) + 6;
        let bestBus = null;
        let bestDist = hitRadius;
        for (const obj of this.busMarkersMap.values()) {
          if (!obj?.marker || !this.busLayer.hasLayer(obj.marker)) continue;
          const ll = obj.marker.getLatLng?.();
          if (!ll) continue;
          const pt = this.map.latLngToLayerPoint(ll);
          const d = Math.hypot(clickPt.x - pt.x, clickPt.y - pt.y);
          if (d <= bestDist) {
            bestDist = d;
            bestBus = obj.marker;
          }
        }
        if (bestBus && typeof bestBus.openPopup === 'function') {
          bestBus.openPopup();
          return;
        }
      }

      const maxPx = 11;
      const pt2 = L.point(clickPt.x + maxPx, clickPt.y + maxPx);
      const ll2 = this.map.layerPointToLatLng(pt2);
      const dLat = Math.abs(ll2.lat - e.latlng.lat);
      const dLon = Math.abs(ll2.lng - e.latlng.lng);
      const clickBox = L.latLngBounds(
        [e.latlng.lat - dLat, e.latlng.lng - dLon],
        [e.latlng.lat + dLat, e.latlng.lng + dLon]
      );

      const minDistToPath = (pts) => {
        if (!Array.isArray(pts) || pts.length < 2) return Infinity;
        let best = Infinity;
        let prev = this.map.latLngToLayerPoint(pts[0]);
        for (let i = 1; i < pts.length; i++) {
          const cur = this.map.latLngToLayerPoint(pts[i]);
          const d = L.LineUtil.pointToSegmentDistance(clickPt, prev, cur);
          if (d < best) best = d;
          prev = cur;
        }
        return best;
      };

      const hits = [];
      const seen = new Set();

      // 1. Check visible Mataró Bus lines
      for (const [code, layers] of this.lineLayers.entries()) {
        if (!this.routeLayer.hasLayer(layers.routes)) continue;
        if (layers.bounds && !layers.bounds.intersects(clickBox)) continue;
        let dist = Infinity;
        for (const pts of layers.paths || []) {
          const d = minDistToPath(pts);
          if (d < dist) dist = d;
        }
        if (dist <= maxPx) {
          const key = `mataro:${code}`;
          if (!seen.has(key)) {
            seen.add(key);
            const meta = this.lineCatalog.find(l => l.code === code) || {};
            hits.push({
              dist,
              isMataro: true,
              code,
              name: meta.name || code,
              agency: 'Mataró Bus',
              color: meta.color || layers.color || '#007a5a',
              openKey: code
            });
          }
        }
      }

      // 2. Check visible Catalonia rail/metro/tram/bus lines
      for (const r of this.railRoutes || []) {
        if (!this.railRouteLayer.hasLayer(r.polyline)) continue;
        if (r.bounds && !r.bounds.intersects(clickBox)) continue;
        const dist = minDistToPath(r.path);
        if (dist <= maxPx) {
          const key = r.lineRef || `${r.agencyId}:${r.code}`;
          if (!seen.has(key)) {
            seen.add(key);
            const meta = this.catalogMeta.get(key) || this.catalogMeta.get(`${r.agencyId}:${r.code}`) || {};
            hits.push({
              dist,
              isMataro: false,
              code: meta.code || r.code,
              name: meta.name || r.code,
              agency: meta.agency || r.agencyId,
              color: meta.color || r.color || '#007a5a',
              openKey: meta.lineRef || key,
              openable: meta.openable !== false
            });
          }
        }
      }

      if (hits.length === 0) return;
      hits.sort((a, b) => a.dist - b.dist);
      const top = hits.slice(0, 6);

      const headerHtml = top.length > 1
        ? `<div class="netmap-route-popup-head">${window.TransitUtils.esc(window.TransitUtils.t('netMap.routePopupMulti', { n: top.length }))}</div>`
        : '';
      const rowsHtml = top.map(h => {
        const attr = h.isMataro
          ? `data-open-line="${window.TransitUtils.esc(h.openKey)}"`
          : (h.openable ? `data-open-rail-line="${window.TransitUtils.esc(h.openKey)}"` : '');
        const actionHtml = attr
          ? `<button type="button" class="netmap-route-popup-open" ${attr}>${window.TransitUtils.esc(window.TransitUtils.t('netMap.routePopupOpen'))}</button>`
          : '';
        const ink = window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(h.color) : '#ffffff';
        return `
          <div class="netmap-route-popup-row">
            <span class="netmap-route-popup-badge" style="background:${window.TransitUtils.esc(h.color)};color:${window.TransitUtils.esc(ink)};">${window.TransitUtils.esc(h.code)}</span>
            <div class="netmap-route-popup-info">
              <div class="netmap-route-popup-name">${window.TransitUtils.esc(h.name)}</div>
              <div class="netmap-route-popup-agency">${window.TransitUtils.esc(h.agency)}</div>
            </div>
            ${actionHtml}
          </div>`;
      }).join('');

      L.popup({ maxWidth: 300, className: 'netmap-route-leaflet-popup' })
        .setLatLng(e.latlng)
        .setContent(`<div class="netmap-route-popup">${headerHtml}${rowsHtml}</div>`)
        .openOn(this.map);
    }
  });
})();
