// Planner itinerary geometry, walk pins, node badges, and stop popups for TransitMap.

(function () {
  'use strict';

  const { escHtml, mapT, mapFmtMeters, safeLegColor } = window.TransitMapHelpers;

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
      html: `<div class="itinerary-walk-pin" style="--pin-bg:${opts.pin.bg};"><span class="itinerary-walk-pin-emoji">${opts.pin.emoji}</span></div>`,
      iconSize: [28, 28],
      iconAnchor: [14, 14]
    });
    const pinMarker = L.marker(pinCoord, { icon: pinIcon, zIndexOffset: 2500 });
    const pinHeader = mapT(opts.pin.headerKey, { name: escHtml(opts.pin.rawName || mapT(opts.pin.fallbackKey, null, opts.pin.fallbackText)) });
    const pinMeta = mapT(approx ? 'map.itin.walkPinMetaApprox' : 'map.itin.walkPinMeta', { dist, min });
    pinMarker.bindTooltip(`${pinHeader}<br><span class="stop-tooltip-meta">${escHtml(pinMeta)}</span>`, {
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
      html = `<div class="itinerary-node-badge node-destination"><span class="node-icon">🏁</span><div class="node-label"><div class="node-action">${escHtml(mapT('map.itin.alightLine', { line: cfg.leg.lineCode }, `Baixar de ${cfg.leg.lineCode}`))}</div><div class="node-name">${escHtml(cfg.stop.name)}</div></div></div>`;
    } else {
      const depTimeHtml = cfg.leg.departureTime && cfg.leg.departureTime !== 'En breu'
        ? `<span class="itinerary-node-time" style="--time-color:${cfg.timeColor};--time-bg:${cfg.timeBg};">🕐 ${escHtml(cfg.leg.departureTime)}</span>`
        : '';
      const rtBadge = cfg.leg.isRealTime
        ? `<span class="itinerary-node-rt itinerary-node-rt--live">${cfg.liveLabel}</span>`
        : `<span class="itinerary-node-rt itinerary-node-rt--sched">${cfg.schedLabel}</span>`;
      html = `<div class="itinerary-node-badge ${cfg.nodeClass}" style="--node-color:${cfg.nodeColor};min-width:${cfg.iconSize[0]}px;"><span class="node-icon">${cfg.emoji}</span><div class="node-label"><div class="node-action node-action--row"><span>${escHtml(mapT('map.itin.boardLine', { line: cfg.leg.lineCode }, `Pujar a ${cfg.leg.lineCode}`))}</span>${depTimeHtml}</div><div class="node-name node-name--row"><span>${escHtml(cfg.stop.name)}</span>${rtBadge}</div></div></div>`;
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
    }
  });
})();
