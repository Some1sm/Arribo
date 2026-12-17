import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';
import { CANONICAL_BUS_ICON_SVG } from './app-store.js';

export const stopsSchematicRenderMethods = {
  _buildSchematicStopCoords(stops) {
    const coords = [];
    if (!Array.isArray(stops)) return coords;
    for (let i = 0; i < stops.length; i++) {
      const s = stops[i];
      if (!s) continue;
      const lat = parseFloat(s.latitude ?? s.lat ?? (s.coords && s.coords.lat));
      const lon = parseFloat(s.longitude ?? s.lon ?? (s.coords && s.coords.lon));
      if (!Number.isFinite(lat) || !Number.isFinite(lon)) continue;
      coords.push({ idx: i, lat, lon, cosLat: Math.cos(lat * Math.PI / 180) });
    }
    return coords;
  },

  _findClosestSchematicStop(bLat, bLon, stopCoords) {
    let closestIdx = -1;
    let minDistSq = Infinity;
    for (let i = 0; i < stopCoords.length; i++) {
      const entry = stopCoords[i];
      const dLat = (bLat - entry.lat) * 111320;
      const dLon = (bLon - entry.lon) * 111320 * entry.cosLat;
      const distSq = dLat * dLat + dLon * dLon;
      if (distSq < minDistSq) {
        minDistSq = distSq;
        closestIdx = entry.idx;
      }
    }
    return { closestIdx, minDistSq };
  },

  _placeSchematicVehicles(stopCount, activeVehicles, stopCoords, precomputedMatches) {
    const dockedBusesByStop = new Map();
    const transitBusesBySegment = new Map();
    if (!stopCount || !Array.isArray(activeVehicles) || activeVehicles.length === 0) {
      return { dockedBusesByStop, transitBusesBySegment };
    }
    const DOCKED_RADIUS_SQ = 70 * 70;

    for (let i = 0; i < activeVehicles.length; i++) {
      const b = activeVehicles[i];
      let match = precomputedMatches ? precomputedMatches.get(b) : null;
      if (!match) {
        const bLat = parseFloat(b.latitude ?? b.lat);
        const bLon = parseFloat(b.longitude ?? b.lon);
        if (!Number.isFinite(bLat) || !Number.isFinite(bLon)) continue;
        match = this._findClosestSchematicStop(bLat, bLon, stopCoords);
      }
      const { closestIdx, minDistSq } = match;
      if (closestIdx === -1) continue;

      if (minDistSq <= DOCKED_RADIUS_SQ) {
        if (!dockedBusesByStop.has(closestIdx)) dockedBusesByStop.set(closestIdx, []);
        dockedBusesByStop.get(closestIdx).push(b);
      } else {
        const segIdx = (closestIdx < stopCount - 1) ? closestIdx : Math.max(0, closestIdx - 1);
        if (!transitBusesBySegment.has(segIdx)) transitBusesBySegment.set(segIdx, []);
        transitBusesBySegment.get(segIdx).push(b);
      }
    }

    return { dockedBusesByStop, transitBusesBySegment };
  },

  _assignSchematicVehiclesToDirs(dirDescs, allActiveVehicles) {
    const busesByDir = new Map();
    const precomputedMatches = new Map();
    for (let i = 0; i < dirDescs.length; i++) {
      busesByDir.set(dirDescs[i].dirId, []);
    }
    if (dirDescs.length === 0 || !Array.isArray(allActiveVehicles) || allActiveVehicles.length === 0) {
      return { busesByDir, precomputedMatches };
    }

    const firstDirId = dirDescs[0].dirId;
    for (let i = 0; i < allActiveVehicles.length; i++) {
      const b = allActiveVehicles[i];

      if (b.direction !== undefined && b.direction !== null && String(b.direction).trim() !== '') {
        const strDir = String(b.direction).trim();
        const matchDir = dirDescs.find(d => d.dirIdTrimmed === strDir);
        if (matchDir) {
          busesByDir.get(matchDir.dirId)?.push(b);
          continue;
        }
      }

      if (b.destination) {
        const dest = b.destination.toLowerCase().trim();
        const matchDir = dirDescs.find(d => d.nameLower && (d.nameLower.includes(dest) || dest.includes(d.namePrefix)));
        if (matchDir) {
          busesByDir.get(matchDir.dirId)?.push(b);
          continue;
        }
      }

      const bLat = parseFloat(b.latitude ?? b.lat);
      const bLon = parseFloat(b.longitude ?? b.lon);
      if (Number.isFinite(bLat) && Number.isFinite(bLon)) {
        let bestDirId = firstDirId;
        let bestDistSq = Infinity;
        let bestStopIdx = -1;
        for (let dIdx = 0; dIdx < dirDescs.length; dIdx++) {
          const d = dirDescs[dIdx];
          if (d.stopCoords.length === 0) continue;
          const match = this._findClosestSchematicStop(bLat, bLon, d.stopCoords);
          if (match.minDistSq < bestDistSq) {
            bestDistSq = match.minDistSq;
            bestDirId = d.dirId;
            bestStopIdx = match.closestIdx;
          }
        }
        busesByDir.get(bestDirId)?.push(b);
        if (bestStopIdx !== -1) {
          precomputedMatches.set(b, { closestIdx: bestStopIdx, minDistSq: bestDistSq });
        }
      } else {
        busesByDir.get(firstDirId)?.push(b);
      }
    }

    return { busesByDir, precomputedMatches };
  },

  _renderSchematicActiveCountHtml(count, t) {
    return `${CANONICAL_BUS_ICON_SVG} ${this.esc(t(count === 1 ? 'timeline.activeOne' : 'timeline.activeMany', { n: count }))}`;
  },

  renderSingleSchematicTrack({ stops, dirName, dirId, lineColor, activeVehicles, currentTargetId, isHubStop, isBoth, dirIndex, stopCoords, precomputedMatches, placementOut }) {
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    if (!stops || stops.length === 0) {
      return `
        <div class="schematic-dir-section" id="schematic-group-${dirId}">
          <div class="stops-dir-header" style="border-left-color:${this.esc(lineColor)};">
            <strong class="stops-dir-name">${this.esc(dirName)}</strong>
          </div>
          <div style="text-align:center; padding:1.5rem; color:var(--text-muted); font-size:0.8rem;">${this.esc(t('timeline.noStopsDir'))}</div>
        </div>
      `;
    }

    const coords = stopCoords || this._buildSchematicStopCoords(stops);
    const { dockedBusesByStop, transitBusesBySegment } = this._placeSchematicVehicles(
      stops.length,
      activeVehicles,
      coords,
      precomputedMatches
    );

    const dirIcon = dirIndex === 0 ? '➔' : (dirIndex === 1 ? '⬅' : '⇄');
    const escapedDirId = this.esc(dirId);
    const activeCountHtml = this._renderSchematicActiveCountHtml(activeVehicles.length, t);
    if (placementOut) {
      placementOut.activeCountHtml = activeCountHtml;
    }

    let html = `
      <div class="schematic-dir-section" id="schematic-group-${dirId}">
        <div class="stops-dir-header" style="border-left-color:${this.esc(lineColor)};">
          <div class="stops-dir-header-info">
            <div class="stops-dir-header-title-row">
              <span class="stops-dir-icon">${dirIcon}</span>
              <strong class="stops-dir-name">${this.esc(dirName)}</strong>
              <span class="stops-dir-count-pill">${this.esc(t('stops.count', { n: stops.length }))}</span>
              <span class="schematic-bus-active-count" data-dir-id="${escapedDirId}">${activeCountHtml}</span>
            </div>
          </div>
          ${isBoth ? `
            <button type="button" class="btn-select-dir-view" data-dir-id="${dirId}" title="${this.esc(t('timeline.filterDirTitle'))}">
              <span>${this.esc(t('timeline.filterDir'))}</span>
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
            </button>
          ` : ''}
        </div>

        <div class="schematic-spine-wrapper">
          <div class="schematic-spine-line" style="background:${this.esc(lineColor)};"></div>
    `;

    stops.forEach((s, idx) => {
      const sId = String(s.mouteStopId || s.id || s.code);
      const isTarget = sId === String(currentTargetId);
      const hub = isHubStop(s);
      const isFirst = idx === 0;
      const isLast = idx === stops.length - 1;
      const isTerminus = isFirst || isLast;
      const isCancelled = Boolean(s.isCancelled);

      const dockedBuses = dockedBusesByStop.get(idx) || [];
      const transitBuses = transitBusesBySegment.get(idx) || [];
      const dockedHtml = dockedBuses.length > 0
        ? dockedBuses.map(b => this._renderSchematicBusChip(b, 'docked', t)).join('')
        : '';
      const transitHtml = transitBuses.length > 0
        ? transitBuses.map(b => this._renderSchematicBusChip(b, 'in-transit', t)).join('')
        : '';
      if (placementOut) {
        if (dockedHtml) placementOut.lastDockedHtml.set(idx, dockedHtml);
        if (!isLast && transitHtml) placementOut.lastSegmentHtml.set(idx, transitHtml);
      }

      html += `
        <div class="schematic-stop-block">
          <div class="schematic-station-item ${isTarget ? 'is-target' : ''} ${hub ? 'is-hub' : ''} ${isTerminus ? 'is-terminus' : ''}" data-stop-id="${this.esc(sId)}" data-stop-name="${this.esc(s.name)}" data-dir-id="${dirId}">
            <div class="schematic-node-col" aria-hidden="true">
              <div class="schematic-node-circle ${hub ? 'hub-circle' : ''} ${isTarget ? 'target-circle' : ''} ${isCancelled ? 'cancelled-circle' : ''}" style="border-color:${this.esc(lineColor)};">
                ${hub ? `<span class="schematic-node-hub-icon">${hub.icon}</span>` : `<span class="schematic-node-num">${idx + 1}</span>`}
              </div>
            </div>

            <div class="schematic-content-col">
              <button type="button" class="schematic-station-btn" data-stop-id="${this.esc(sId)}" data-stop-name="${this.esc(s.name)}" data-dir-id="${dirId}">
                <span class="schematic-stop-name-row">
                  <span class="schematic-stop-name ${isCancelled ? 'is-cancelled' : ''}">${this.esc(s.name)}</span>
                  ${isTarget ? `<span class="schematic-target-badge">⭐ ${this.esc(t('stop.selected'))}</span>` : ''}
                  ${isCancelled ? `<span class="schematic-cancelled-badge">${this.esc(t(s.divertedBy ? 'timeline.divertedBadge' : 'timeline.cancelledBadge'))}</span>` : ''}
                </span>

                ${hub ? `
                  <span class="schematic-hub-badge">
                    <span>${hub.icon}</span>
                    <span>${this.esc(hub.label)}</span>
                  </span>
                ` : ''}

                <span class="schematic-stop-meta">
                  <span class="nerd-only">#${this.esc(s.code || sId)}</span>
                  ${s.zone ? `<span>${this.esc(s.zone)}</span>` : ''}
                </span>
              </button>

              <div class="schematic-docked-buses-container" data-dir-id="${escapedDirId}" data-stop-idx="${idx}">${dockedHtml}</div>
            </div>
          </div>

          ${!isLast ? `
            <div class="schematic-segment-row">
              <div class="schematic-segment-line" style="background:${this.esc(lineColor)};"></div>
              <div class="schematic-segment-buses" data-dir-id="${escapedDirId}" data-stop-idx="${idx}">${transitHtml}</div>
            </div>
          ` : ''}
        </div>
      `;
    });

    html += `
        </div>
      </div>
    `;

    return html;
  },

  _renderSchematicBusChip(b, mode, t) {
    const isInTransit = mode === 'in-transit';
    const modeClass = isInTransit ? 'in-transit' : 'docked';
    const hasDelay = b.delayMins !== undefined && b.delayMins !== null;
    const delayClass = !hasDelay ? 'delay-neutral' : ((b.delayMins > 3) ? 'delay-late' : (b.delayMins > 0 ? 'delay-warning' : 'delay-on-time'));
    const badgeText = hasDelay
      ? (b.delayBadgeText || (b.delayMins > 0 ? `+${b.delayMins} min` : t('timeline.onTime')))
      : (b.isRealTime ? t('map.popup.statusLive') : t('map.popup.statusEstimated'));
    const chipId = b.vehicleRef || b.vehicleId;
    const isHybrid = Boolean(b.isHybrid || b.propulsion === 'hybrid');
    const ecoBadge = b.propulsionBadge || (isHybrid ? t('timeline.hybridEco') : '');
    const busLatAttr = this.esc(TransitUtils.formatCoordAttr(TransitUtils.pickCoord(b, 'latitude', 'lat')));
    const busLonAttr = this.esc(TransitUtils.formatCoordAttr(TransitUtils.pickCoord(b, 'longitude', 'lon')));
    const leadingIndicator = isInTransit
      ? '<span class="schematic-transit-arrow">↓</span>'
      : '<span class="schematic-bus-pulse-dot"></span>';
    const speedSpan = isInTransit
      ? `<span class="schematic-bus-speed">${this.esc(b.speedKmh ? `${Math.round(b.speedKmh)} km/h` : t('timeline.inTransit'))}</span>`
      : '';
    return `
      <div class="schematic-bus-chip ${modeClass} ${delayClass}" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${busLatAttr}" data-lon="${busLonAttr}">
        <button type="button" class="schematic-bus-chip-main" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${busLatAttr}" data-lon="${busLonAttr}" title="${this.esc(t('timeline.centreBusTitle'))}">
          ${leadingIndicator}
          <strong class="schematic-bus-id">#${this.esc(chipId)}</strong>
          ${speedSpan}
          <span class="schematic-bus-badge">${this.esc(badgeText)}</span>
          ${ecoBadge ? `<span class="schematic-bus-eco is-hybrid">${this.esc(ecoBadge)}</span>` : ''}
        </button>
        <button type="button" class="btn-share-bus" data-share-bus="${this.esc(b.vehicleId)}" title="${this.esc(t('timeline.shareTitle', { id: b.vehicleId }))}" aria-label="${this.esc(t('timeline.shareTitle', { id: b.vehicleId }))}">
          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
        </button>
      </div>
    `;
  },

  _renderSchematicHeader({ lineColor, lineData, lineKey, titleText, activeCount, t }) {
    const lineInk = TransitUtils?.contrastInk?.(lineColor, lineData?.textColor) || this.getContrastColor?.(lineColor) || '#ffffff';
    return `
      <div class="schematic-header-summary">
        <div style="display:flex; align-items:center; gap:8px; min-width:0;">
          <span class="schematic-line-tag" style="background:${this.esc(lineColor)}; color:${this.esc(lineInk)};">
            ${this.esc(lineData?.code || lineKey || t('timeline.lineFallback'))}
          </span>
          <span class="schematic-dir-title">${this.esc(titleText)}</span>
        </div>
        <span class="schematic-bus-active-count" data-dir-id="__header__">${this._renderSchematicActiveCountHtml(activeCount, t)}</span>
      </div>
    `;
  }
};
