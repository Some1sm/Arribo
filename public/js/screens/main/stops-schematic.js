/* global TransitApp */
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
      const lastHeaderCountHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, window.TransitUtils.t);

      let html = `
        <div class="schematic-container" style="--schematic-line-color:${this.esc(lineColor)};">
          ${this._renderSchematicHeader({
            lineColor,
            lineData,
            lineKey,
            titleText: window.TransitUtils.t('timeline.bothSummary', { dirs: allDirs.length, stops: totalStops }),
            activeCount: allActiveVehicles.length,
            t: window.TransitUtils.t
          })}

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
    const lastHeaderCountHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, window.TransitUtils.t);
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
