/* global TransitApp, CANONICAL_BUS_ICON_SVG */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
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

      // 1. Direct direction ID match
      if (b.direction !== undefined && b.direction !== null && String(b.direction).trim() !== '') {
        const strDir = String(b.direction).trim();
        const matchDir = dirDescs.find(d => d.dirIdTrimmed === strDir);
        if (matchDir) {
          busesByDir.get(matchDir.dirId)?.push(b);
          continue;
        }
      }

      // 2. Destination matching
      if (b.destination) {
        const dest = b.destination.toLowerCase().trim();
        const matchDir = dirDescs.find(d => d.nameLower && (d.nameLower.includes(dest) || dest.includes(d.namePrefix)));
        if (matchDir) {
          busesByDir.get(matchDir.dirId)?.push(b);
          continue;
        }
      }

      // 3. Proximity fallback (squared meter distance; reuses closest stop index)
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

  _renderSchematicActiveCountHtml(count, t, vehicles = null) {
    const allEst = vehicles ? window.TransitUtils.allEstimatedVehicles(vehicles) : false;
    const key = allEst ? (count === 1 ? 'timeline.estOne' : 'timeline.estMany') : (count === 1 ? 'timeline.activeOne' : 'timeline.activeMany');
    return `${CANONICAL_BUS_ICON_SVG} ${this.esc(t(key, { n: count }))}`;
  },

  renderSingleSchematicTrack({ stops, dirName, dirId, lineColor, lineCode, activeVehicles, currentTargetId, isHubStop, isBoth, dirIndex, stopCoords, precomputedMatches, placementOut }) {
    if (!stops || stops.length === 0) {
      return `
        <div class="schematic-dir-section" id="schematic-group-${dirId}">
          <div class="stops-dir-header" style="border-left-color:${this.esc(lineColor)};">
            <strong class="stops-dir-name">${this.esc(dirName)}</strong>
          </div>
          <div class="schematic-empty-dir">${this.esc(window.TransitUtils.t('timeline.noStopsDir'))}</div>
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
    const activeEstClass = window.TransitUtils.allEstimatedVehicles(activeVehicles) ? ' is-estimated' : '';
    const activeCountHtml = this._renderSchematicActiveCountHtml(activeVehicles.length, window.TransitUtils.t, activeVehicles);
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
              <span class="stops-dir-count-pill">${this.esc(window.TransitUtils.t('stops.count', { n: stops.length }))}</span>
              ${isBoth ? `<span class="schematic-bus-active-count${activeEstClass}" data-dir-id="${escapedDirId}">${activeCountHtml}</span>` : ''}
            </div>
          </div>
          ${isBoth ? `
            <button type="button" class="btn-select-dir-view" data-dir-id="${dirId}" title="${this.esc(window.TransitUtils.t('timeline.filterDirTitle'))}">
              <span>${this.esc(window.TransitUtils.t('timeline.filterDir'))}</span>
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
        ? dockedBuses.map(b => this._renderSchematicBusChip(b, 'docked', window.TransitUtils.t)).join('')
        : '';
      const transitHtml = transitBuses.length > 0
        ? transitBuses.map(b => this._renderSchematicBusChip(b, 'in-transit', window.TransitUtils.t)).join('')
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
                  ${isTarget ? `<span class="schematic-target-badge">⭐ ${this.esc(window.TransitUtils.t('stop.selected'))}</span>` : ''}
                  ${isCancelled ? `<span class="schematic-cancelled-badge">${this.esc(window.TransitUtils.t(s.divertedBy ? 'timeline.divertedBadge' : 'timeline.cancelledBadge'))}</span>` : ''}
                </span>

                ${(hub && String(hub.label || '').trim().toLowerCase() !== String(s.name || '').trim().toLowerCase()) ? `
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
    const isSynth = window.TransitUtils.isEstimatedVehicle(b);
    const chipId = b.vehicleRef || b.vehicleId;
    const idHtml = isSynth ? `<strong class="schematic-bus-id schematic-friendly-id">${this.esc(window.TransitUtils.formatFriendlyBusLabel(b, t))}</strong><strong class="schematic-bus-id nerd-only">#${this.esc(chipId)}</strong>` : `<strong class="schematic-bus-id">#${this.esc(chipId)}</strong>`;
    const isHybrid = Boolean(b.isHybrid || b.propulsion === 'hybrid');
    const ecoBadge = b.propulsionBadge || (isHybrid ? t('timeline.hybridEco') : '');
    const busLatAttr = this.esc(window.TransitUtils.formatCoordAttr(window.TransitUtils.pickCoord(b, 'latitude', 'lat')));
    const busLonAttr = this.esc(window.TransitUtils.formatCoordAttr(window.TransitUtils.pickCoord(b, 'longitude', 'lon')));
    const leadingIndicator = isInTransit ? '<span class="schematic-transit-arrow">↓</span>' : '<span class="schematic-bus-pulse-dot"></span>';
    const speedSpan = !isInTransit ? '' : (isSynth ? (b.speedKmh ? `<span class="schematic-bus-speed nerd-only">~${this.esc(`${Math.round(b.speedKmh)} km/h`)}</span>` : '') : `<span class="schematic-bus-speed">${this.esc(b.speedKmh ? `${Math.round(b.speedKmh)} km/h` : t('timeline.inTransit'))}</span>`);
    const shareTitle = isSynth ? t('timeline.sharePlannedTitle') : t('timeline.shareTitle', { id: b.vehicleId });
    return `
      <div class="schematic-bus-chip ${modeClass} ${delayClass}" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${busLatAttr}" data-lon="${busLonAttr}">
        <button type="button" class="schematic-bus-chip-main" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${busLatAttr}" data-lon="${busLonAttr}" title="${this.esc(t('timeline.centreBusTitle'))}">
          ${leadingIndicator}
          ${idHtml}
          ${speedSpan}
          <span class="schematic-bus-badge">${this.esc(badgeText)}</span>
          ${ecoBadge ? `<span class="schematic-bus-eco is-hybrid">${this.esc(ecoBadge)}</span>` : ''}
        </button>
        <button type="button" class="btn-share-bus" data-share-bus="${this.esc(b.vehicleId)}" title="${this.esc(shareTitle)}" aria-label="${this.esc(shareTitle)}">
          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
        </button>
      </div>
    `;
  },

  _renderSchematicHeader({ lineColor, lineData, lineKey, titleText, activeCount, activeVehicles, t }) {
    const lineInk = window.TransitUtils?.contrastInk?.(lineColor, lineData?.textColor) || '#ffffff';
    const estClass = window.TransitUtils.allEstimatedVehicles(activeVehicles) ? ' is-estimated' : '';
    return `
      <div class="schematic-header-summary">
        <div class="schematic-header-title-group">
          <span class="schematic-line-tag" style="background:${this.esc(lineColor)}; color:${this.esc(lineInk)};">
            ${this.esc(lineData?.code || lineKey || t('timeline.lineFallback'))}
          </span>
          <span class="schematic-dir-title">${this.esc(titleText)}</span>
        </div>
        <span class="schematic-bus-active-count${estClass}" data-dir-id="__header__">${this._renderSchematicActiveCountHtml(activeCount, t, activeVehicles)}</span>
      </div>
    `;
  },

  _buildSchematicTopologyFingerprint({ lang, lineKey, lineData, isBoth, currentTargetId, lineColor, secondaryColor, allDirs, stops }) {
    const lineCode = lineData?.code || '';
    const textColor = lineData?.textColor || '';
    const stopKey = (s) => {
      const id = String(s.mouteStopId || s.id || s.code || '');
      const lat = s.latitude ?? s.lat ?? s.coords?.lat ?? '';
      const lon = s.longitude ?? s.lon ?? s.coords?.lon ?? '';
      return `${id}\x1f${s.name || ''}\x1f${s.code || ''}\x1f${s.zone || ''}\x1f${s.isCancelled ? 1 : 0}\x1f${s.divertedBy || ''}\x1f${lat}\x1f${lon}`;
    };
    const dirsPart = (isBoth && allDirs && allDirs.length > 1)
      ? `both:${allDirs.map((d, idx) => {
          const dirId = String(d.dirId !== undefined ? d.dirId : (d.id !== undefined ? d.id : idx));
          const dStops = d.stops || [];
          return `${dirId}\x1f${d.name || ''}\x1f${dStops.length}\x1f${dStops.map(stopKey).join('\x1e')}`;
        }).join('\x1d')}`
      : `single:${String(lineData?.direction !== undefined ? lineData.direction : (this.activeDirection || '1'))}\x1f${lineData?.directionName || ''}\x1f${stops.length}\x1f${stops.map(stopKey).join('\x1e')}`;

    return `${lang}|${lineKey ?? ''}|${lineCode}|${isBoth ? 1 : 0}|${currentTargetId}|${lineColor}|${secondaryColor}|${textColor}|${dirsPart}`;
  },

  _buildSchematicVehiclesFingerprint(allActiveVehicles) {
    const list = Array.isArray(allActiveVehicles) ? allActiveVehicles : [];
    const vehiclesPart = list.map(b => {
      const lat = b.latitude ?? b.lat ?? '';
      const lon = b.longitude ?? b.lon ?? '';
      return `${b.vehicleId ?? ''}\x1f${b.vehicleRef ?? ''}\x1f${lat}\x1f${lon}\x1f${b.direction ?? ''}\x1f${b.destination ?? ''}\x1f${b.delayMins ?? ''}\x1f${b.delayBadgeText ?? ''}\x1f${b.isRealTime ? 1 : 0}\x1f${b.isEstimated ? 1 : 0}\x1f${b.isGhostVehicle ? 1 : 0}\x1f${b.isTheoretical ? 1 : 0}\x1f${b.speedKmh ?? ''}\x1f${b.isHybrid ? 1 : 0}\x1f${b.propulsion ?? ''}\x1f${b.propulsionBadge ?? ''}`;
    }).join('\x1e');

    return `v:${list.length}:${vehiclesPart}`;
  },

  _buildSchematicFingerprint(args) {
    return `${this._buildSchematicTopologyFingerprint(args)}|${this._buildSchematicVehiclesFingerprint(args.allActiveVehicles)}`;
  },

  _captureSchematicPatchState(container, { isBothDirs, dirs, lastHeaderCountHtml }) {
    if (!container || typeof container.querySelectorAll !== 'function') return null;

    let headerCountEl = null;
    const dirCountEls = new Map();
    const countNodes = container.querySelectorAll('.schematic-bus-active-count[data-dir-id]');
    for (let i = 0; i < countNodes.length; i++) {
      const el = countNodes[i];
      const dId = el.getAttribute?.('data-dir-id');
      if (dId === '__header__') {
        headerCountEl = el;
      } else if (dId !== null && dId !== undefined) {
        dirCountEls.set(dId, el);
      }
    }

    const dockedSlotEls = new Map();
    const dockedNodes = container.querySelectorAll('.schematic-docked-buses-container[data-dir-id][data-stop-idx]');
    for (let i = 0; i < dockedNodes.length; i++) {
      const el = dockedNodes[i];
      const dId = el.getAttribute?.('data-dir-id');
      const idx = el.getAttribute?.('data-stop-idx');
      if (dId !== null && idx !== null) {
        dockedSlotEls.set(`${dId}\x1f${idx}`, el);
      }
    }

    const segmentSlotEls = new Map();
    const segNodes = container.querySelectorAll('.schematic-segment-buses[data-dir-id][data-stop-idx]');
    for (let i = 0; i < segNodes.length; i++) {
      const el = segNodes[i];
      const dId = el.getAttribute?.('data-dir-id');
      const idx = el.getAttribute?.('data-stop-idx');
      if (dId !== null && idx !== null) {
        segmentSlotEls.set(`${dId}\x1f${idx}`, el);
      }
    }

    let expectedDocked = 0;
    let expectedSegments = 0;
    for (let i = 0; i < dirs.length; i++) {
      const d = dirs[i];
      if (d.stopCount > 0) {
        if (isBothDirs && !dirCountEls.has(d.dirId)) return null;
        expectedDocked += d.stopCount;
        expectedSegments += Math.max(0, d.stopCount - 1);
      }
    }

    if (!headerCountEl || dockedSlotEls.size !== expectedDocked || segmentSlotEls.size !== expectedSegments) {
      return null;
    }

    return {
      isBothDirs,
      dirs,
      headerCountEl,
      dirCountEls,
      dockedSlotEls,
      segmentSlotEls,
      lastHeaderCountHtml
    };
  },

  _isSchematicPatchStateValid(container, state) {
    if (!state || !container || !container.innerHTML) return false;
    const isNodeAttached = (el) => {
      if (!el || el.isConnected === false) return false;
      if (typeof container.contains === 'function') return container.contains(el);
      return true;
    };
    if (!isNodeAttached(state.headerCountEl)) return false;
    if (state.isBothDirs) {
      for (let i = 0; i < state.dirs.length; i++) {
        const d = state.dirs[i];
        if (d.stopCount > 0 && !isNodeAttached(state.dirCountEls.get(d.dirId))) return false;
      }
    }
    return true;
  },

  _patchSchematicVehiclesInPlace(container, state, allActiveVehicles, t) {
    let busesByDir;
    let precomputedMatches = null;
    if (state.isBothDirs) {
      const assigned = this._assignSchematicVehiclesToDirs(state.dirs, allActiveVehicles);
      busesByDir = assigned.busesByDir;
      precomputedMatches = assigned.precomputedMatches;
    } else {
      busesByDir = new Map();
      if (state.dirs.length > 0) {
        busesByDir.set(state.dirs[0].dirId, allActiveVehicles);
      }
    }

    const nextHeaderHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, t, allActiveVehicles);
    if (nextHeaderHtml !== state.lastHeaderCountHtml) { state.headerCountEl.innerHTML = nextHeaderHtml; state.lastHeaderCountHtml = nextHeaderHtml; }
    state.headerCountEl.classList?.toggle?.('is-estimated', window.TransitUtils.allEstimatedVehicles(allActiveVehicles));
    for (let dIdx = 0; dIdx < state.dirs.length; dIdx++) {
      const d = state.dirs[dIdx];
      if (d.stopCount === 0) continue;
      const dirBuses = busesByDir.get(d.dirId) || [];
      if (state.isBothDirs) {
        const nextDirCountHtml = this._renderSchematicActiveCountHtml(dirBuses.length, t, dirBuses);
        const countEl = state.dirCountEls.get(d.dirId);
        if (!countEl || countEl.isConnected === false) return false;
        countEl.classList?.toggle?.('is-estimated', window.TransitUtils.allEstimatedVehicles(dirBuses));
        if (nextDirCountHtml !== d.lastActiveCountHtml) { countEl.innerHTML = nextDirCountHtml; d.lastActiveCountHtml = nextDirCountHtml; }
      }

      const { dockedBusesByStop, transitBusesBySegment } = this._placeSchematicVehicles(
        d.stopCount,
        dirBuses,
        d.stopCoords,
        precomputedMatches
      );

      // Clear docked slots that are no longer occupied
      for (const prevIdx of d.lastDockedHtml.keys()) {
        if (!dockedBusesByStop.has(prevIdx)) {
          const slotEl = state.dockedSlotEls.get(`${d.dirId}\x1f${prevIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = '';
          d.lastDockedHtml.delete(prevIdx);
        }
      }
      // Update newly occupied or changed docked slots
      for (const [stopIdx, buses] of dockedBusesByStop.entries()) {
        const nextHtml = buses.map(b => this._renderSchematicBusChip(b, 'docked', t)).join('');
        if (d.lastDockedHtml.get(stopIdx) !== nextHtml) {
          const slotEl = state.dockedSlotEls.get(`${d.dirId}\x1f${stopIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = nextHtml;
          d.lastDockedHtml.set(stopIdx, nextHtml);
        }
      }

      // Clear segment slots that are no longer occupied
      for (const prevIdx of d.lastSegmentHtml.keys()) {
        if (!transitBusesBySegment.has(prevIdx)) {
          const slotEl = state.segmentSlotEls.get(`${d.dirId}\x1f${prevIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = '';
          d.lastSegmentHtml.delete(prevIdx);
        }
      }
      // Update newly occupied or changed segment slots
      for (const [segIdx, buses] of transitBusesBySegment.entries()) {
        if (segIdx >= d.stopCount - 1) continue;
        const nextHtml = buses.map(b => this._renderSchematicBusChip(b, 'in-transit', t)).join('');
        if (d.lastSegmentHtml.get(segIdx) !== nextHtml) {
          const slotEl = state.segmentSlotEls.get(`${d.dirId}\x1f${segIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = nextHtml;
          d.lastSegmentHtml.set(segIdx, nextHtml);
        }
      }
    }

    return true;
  },

  renderSchematicThermometer(lineDataOrStops, lineKey) {
    const container = document.getElementById('stops-schematic-scroll');
    if (!container) return;

    const lang = window.ArriboI18n?.lang || 'ca';
    const isLineDataObject = lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops);
    const lineData = isLineDataObject ? lineDataOrStops : (this.activeLineData || null);
    const isBoth = this.activeDirection === 'both' || lineData?.direction === 'both';
    const currentTargetId = this.targetStopsByLine[lineKey] || this.targetStopsByLine[`${lineKey}_${this.activeDirection}`] || '';
    const lineColor = (lineData?.lineColor || lineData?.color || '#009485');
    const secondaryColor = (lineData?.secondaryColor || '#38bdf8');
    const allActiveVehicles = Array.isArray(this.activeBuses) ? this.activeBuses : (lineData?.activeBuses || []);

    const isHubStop = (s) => {
      const name = (s.name || '').toLowerCase();
      const code = String(s.code || s.id || '');
      if (name.includes('rodalies') || code === '1016' || code === '1015') return { type: 'train', icon: '🚆', label: 'Rodalies Renfe R1/RG1' };
      if (name.includes('hospital') || code === '1001') return { type: 'hospital', icon: '🏥', label: 'Hospital de Mataró' };
      if (name.includes('tereses') || code === '1060') return { type: 'hub', icon: '🏛️', label: window.TransitUtils.t('timeline.hubCentre') };
      if (name.includes('mataró parc') || name.includes('mataro parc')) return { type: 'mall', icon: '🛍️', label: 'Mataró Parc Comercial' };
      if (name.includes('estació d\'autobusos') || name.includes('estacio d\'autobusos')) return { type: 'bus', icon: '🚌', label: window.TransitUtils.t('timeline.hubBusStation') };
      return null;
    };

    // Check if both directions are present
    const allDirs = window.TransitUtils.resolveDirection(lineData, this.activeDirection, { primaryDirId: '0', secondaryDirId: '1' });

    const isBothDirs = Boolean(isBoth && allDirs && allDirs.length > 1);
    const singleStops = isBothDirs ? [] : (Array.isArray(lineDataOrStops) ? lineDataOrStops : (lineData?.stops || this.allStops || []));
    const topoFp = this._buildSchematicTopologyFingerprint({
      lang,
      lineKey,
      lineData,
      isBoth: isBothDirs,
      currentTargetId,
      lineColor,
      secondaryColor,
      allDirs,
      stops: singleStops
    });
    const vehiclesFp = this._buildSchematicVehiclesFingerprint(allActiveVehicles);
    const schematicFp = `${topoFp}|${vehiclesFp}`;

    if (
      container._lastSchematicTopoFp === topoFp &&
      container._lastSchematicVehiclesFp === vehiclesFp &&
      container.innerHTML
    ) {
      return;
    }

    if (container._lastSchematicTopoFp === topoFp && container.innerHTML) {
      if (!isBothDirs && (!singleStops || singleStops.length === 0)) {
        container._lastSchematicVehiclesFp = vehiclesFp;
        container._lastSchematicFp = schematicFp;
        return;
      }
      const patchState = container._schematicState;
      if (
        this._isSchematicPatchStateValid(container, patchState) &&
        this._patchSchematicVehiclesInPlace(container, patchState, allActiveVehicles, window.TransitUtils.t)
      ) {
        container._lastSchematicVehiclesFp = vehiclesFp;
        container._lastSchematicFp = schematicFp;
        return;
      }
    }

    container._lastSchematicTopoFp = topoFp;
    container._lastSchematicVehiclesFp = vehiclesFp;
    container._lastSchematicFp = schematicFp;
    container._schematicState = null;

    if (isBothDirs) {
      const dirDescs = allDirs.map((d, idx) => {
        const dirId = String(d.dirId !== undefined ? d.dirId : (d.id !== undefined ? d.id : idx));
        const dStops = d.stops || [];
        const nameLower = (d.name || '').toLowerCase().trim();
        return {
          dirId,
          dirIdTrimmed: dirId.trim(),
          nameLower,
          namePrefix: nameLower.substring(0, 8),
          stopCount: dStops.length,
          stopCoords: this._buildSchematicStopCoords(dStops),
          lastActiveCountHtml: '',
          lastDockedHtml: new Map(),
          lastSegmentHtml: new Map()
        };
      });

      const { busesByDir, precomputedMatches } = this._assignSchematicVehiclesToDirs(dirDescs, allActiveVehicles);
      const totalStops = allDirs.reduce((acc, d) => acc + (d.stops?.length || 0), 0);
      const lastHeaderCountHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, window.TransitUtils.t, allActiveVehicles);

      let html = `<div class="schematic-container" style="--schematic-line-color:${this.esc(lineColor)};">${this._renderSchematicHeader({ lineColor, lineData, lineKey, titleText: window.TransitUtils.t('timeline.bothSummary', { dirs: allDirs.length, stops: totalStops }), activeCount: allActiveVehicles.length, activeVehicles: allActiveVehicles, t: window.TransitUtils.t })}

          <!-- Direction Jump Navigator Bar for Schematic -->
          <div class="stops-directions-nav stops-directions-nav--spaced">
            <span class="stops-nav-label">${this.esc(window.TransitUtils.t('timeline.goTo'))}</span>
            <div class="stops-nav-buttons">
              ${allDirs.map((d, idx) => {
                const dirId = dirDescs[idx].dirId;
                const dirIcon = idx === 0 ? '➔' : '⬅';
                return `
                  <button type="button" class="btn-dir-jump" data-dir-target="schematic-group-${dirId}" title="${this.esc(window.TransitUtils.t('timeline.jumpTitle', { name: d.name }))}">
                    <span>${dirIcon} ${this.esc(d.name)}</span>
                    <span class="btn-dir-jump-badge">${this.esc(window.TransitUtils.t('stops.count', { n: (d.stops || []).length }))}</span>
                  </button>
                `;
              }).join('')}
            </div>
          </div>
      `;

      allDirs.forEach((d, dIdx) => {
        const desc = dirDescs[dIdx];
        const dirBuses = busesByDir.get(desc.dirId) || [];
        const dirColor = (dIdx === 0) ? lineColor : secondaryColor;
        const placementOut = {
          activeCountHtml: '',
          lastDockedHtml: desc.lastDockedHtml,
          lastSegmentHtml: desc.lastSegmentHtml
        };
        html += this.renderSingleSchematicTrack({
          stops: d.stops || [],
          dirName: d.name,
          dirId: desc.dirId,
          lineColor: dirColor,
          lineCode: lineData?.code || lineKey,
          activeVehicles: dirBuses,
          currentTargetId,
          isHubStop,
          isBoth: true,
          dirIndex: dIdx,
          stopCoords: desc.stopCoords,
          precomputedMatches,
          placementOut
        });
        desc.lastActiveCountHtml = placementOut.activeCountHtml;
      });

      html += `</div>`;
      container.innerHTML = html;
      container._schematicState = this._captureSchematicPatchState(container, {
        isBothDirs: true,
        dirs: dirDescs,
        lastHeaderCountHtml
      });
      const searchVal = document.getElementById('stop-search-input')?.value?.trim();
      if (searchVal) this.filterSchematicStops(searchVal);
      return;
    }

    // Single direction fallback
    const stops = singleStops;
    if (!stops || stops.length === 0) {
      container.innerHTML = `<div class="u-state-box">${this.esc(window.TransitUtils.t('timeline.noStops'))}</div>`;
      return;
    }

    const dirName = lineData?.directionName || window.TransitUtils.t('timeline.routeFallback');
    const dirId = String(lineData?.direction !== undefined ? lineData.direction : (this.activeDirection || '1'));
    const singleDesc = {
      dirId,
      dirIdTrimmed: dirId.trim(),
      nameLower: dirName.toLowerCase().trim(),
      namePrefix: dirName.toLowerCase().trim().substring(0, 8),
      stopCount: stops.length,
      stopCoords: this._buildSchematicStopCoords(stops),
      lastActiveCountHtml: '',
      lastDockedHtml: new Map(),
      lastSegmentHtml: new Map()
    };
    const lastHeaderCountHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, window.TransitUtils.t, allActiveVehicles);
    const placementOut = {
      activeCountHtml: '',
      lastDockedHtml: singleDesc.lastDockedHtml,
      lastSegmentHtml: singleDesc.lastSegmentHtml
    };

    let html = `
      <div class="schematic-container" style="--schematic-line-color:${this.esc(lineColor)};">
        ${this._renderSchematicHeader({
          lineColor,
          lineData,
          lineKey,
          titleText: dirName,
          activeCount: allActiveVehicles.length,
          activeVehicles: allActiveVehicles,
          t: window.TransitUtils.t
        })}
    `;

    html += this.renderSingleSchematicTrack({
      stops,
      dirName,
      dirId,
      lineColor,
      lineCode: lineData?.code || lineKey,
      activeVehicles: allActiveVehicles,
      currentTargetId,
      isHubStop,
      isBoth: false,
      dirIndex: 0,
      stopCoords: singleDesc.stopCoords,
      placementOut
    });
    singleDesc.lastActiveCountHtml = placementOut.activeCountHtml;

    html += `</div>`;
    container.innerHTML = html;
    container._schematicState = this._captureSchematicPatchState(container, {
      isBothDirs: false,
      dirs: [singleDesc],
      lastHeaderCountHtml
    });

    const searchInput = document.getElementById('stop-search-input');
    if (searchInput && searchInput.value) {
      this.filterSchematicStops(searchInput.value.toLowerCase().trim());
    }
  }
  });
})();
