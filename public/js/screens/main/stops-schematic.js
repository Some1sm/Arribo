import { ArriboI18n } from '../../i18n/i18n.js';

export const stopsSchematicMethods = {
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
      return `${b.vehicleId ?? ''}\x1f${b.vehicleRef ?? ''}\x1f${lat}\x1f${lon}\x1f${b.direction ?? ''}\x1f${b.destination ?? ''}\x1f${b.delayMins ?? ''}\x1f${b.delayBadgeText ?? ''}\x1f${b.isRealTime ? 1 : 0}\x1f${b.speedKmh ?? ''}\x1f${b.isHybrid ? 1 : 0}\x1f${b.propulsion ?? ''}\x1f${b.propulsionBadge ?? ''}`;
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
        if (!dirCountEls.has(d.dirId)) return null;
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
    for (let i = 0; i < state.dirs.length; i++) {
      const d = state.dirs[i];
      if (d.stopCount > 0 && !isNodeAttached(state.dirCountEls.get(d.dirId))) return false;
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

    const nextHeaderHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, t);
    if (nextHeaderHtml !== state.lastHeaderCountHtml) {
      state.headerCountEl.innerHTML = nextHeaderHtml;
      state.lastHeaderCountHtml = nextHeaderHtml;
    }

    for (let dIdx = 0; dIdx < state.dirs.length; dIdx++) {
      const d = state.dirs[dIdx];
      if (d.stopCount === 0) continue;

      const dirBuses = busesByDir.get(d.dirId) || [];
      const nextDirCountHtml = this._renderSchematicActiveCountHtml(dirBuses.length, t);
      if (nextDirCountHtml !== d.lastActiveCountHtml) {
        const countEl = state.dirCountEls.get(d.dirId);
        if (!countEl || countEl.isConnected === false) return false;
        countEl.innerHTML = nextDirCountHtml;
        d.lastActiveCountHtml = nextDirCountHtml;
      }

      const { dockedBusesByStop, transitBusesBySegment } = this._placeSchematicVehicles(
        d.stopCount,
        dirBuses,
        d.stopCoords,
        precomputedMatches
      );

      for (const prevIdx of d.lastDockedHtml.keys()) {
        if (!dockedBusesByStop.has(prevIdx)) {
          const slotEl = state.dockedSlotEls.get(`${d.dirId}\x1f${prevIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = '';
          d.lastDockedHtml.delete(prevIdx);
        }
      }
      for (const [stopIdx, buses] of dockedBusesByStop.entries()) {
        const nextHtml = buses.map(b => this._renderSchematicBusChip(b, 'docked', t)).join('');
        if (d.lastDockedHtml.get(stopIdx) !== nextHtml) {
          const slotEl = state.dockedSlotEls.get(`${d.dirId}\x1f${stopIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = nextHtml;
          d.lastDockedHtml.set(stopIdx, nextHtml);
        }
      }

      for (const prevIdx of d.lastSegmentHtml.keys()) {
        if (!transitBusesBySegment.has(prevIdx)) {
          const slotEl = state.segmentSlotEls.get(`${d.dirId}\x1f${prevIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = '';
          d.lastSegmentHtml.delete(prevIdx);
        }
      }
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
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const container = document.getElementById('stops-schematic-scroll');
    if (!container) return;

    const lang = ArriboI18n?.lang || 'ca';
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
      if (name.includes('tereses') || code === '1060') return { type: 'hub', icon: '🏛️', label: t('timeline.hubCentre') };
      if (name.includes('mataró parc') || name.includes('mataro parc')) return { type: 'mall', icon: '🛍️', label: 'Mataró Parc Comercial' };
      if (name.includes('estació d\'autobusos') || name.includes('estacio d\'autobusos')) return { type: 'bus', icon: '🚌', label: t('timeline.hubBusStation') };
      return null;
    };

    const allDirs = (isBoth && lineData) ? (
      (lineData.allDirections && lineData.allDirections.length > 1)
        ? lineData.allDirections
        : (lineData.secondaryStops && lineData.secondaryStops.length > 0
            ? [
                { dirId: '0', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '1', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null)
    ) : null;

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
        this._patchSchematicVehiclesInPlace(container, patchState, allActiveVehicles, t)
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
      const lastHeaderCountHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, t);

      let html = `
        <div class="schematic-container" style="--schematic-line-color:${this.esc(lineColor)};">
          ${this._renderSchematicHeader({
            lineColor,
            lineData,
            lineKey,
            titleText: t('timeline.bothSummary', { dirs: allDirs.length, stops: totalStops }),
            activeCount: allActiveVehicles.length,
            t
          })}

          <div class="stops-directions-nav" style="margin-bottom:0.85rem;">
            <span class="stops-nav-label">${this.esc(t('timeline.goTo'))}</span>
            <div class="stops-nav-buttons">
              ${allDirs.map((d, idx) => {
                const dirId = dirDescs[idx].dirId;
                const dirIcon = idx === 0 ? '➔' : '⬅';
                return `
                  <button type="button" class="btn-dir-jump" data-dir-target="schematic-group-${dirId}" title="${this.esc(t('timeline.jumpTitle', { name: d.name }))}">
                    <span>${dirIcon} ${this.esc(d.name)}</span>
                    <span class="btn-dir-jump-badge">${this.esc(t('stops.count', { n: (d.stops || []).length }))}</span>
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

    const stops = singleStops;
    if (!stops || stops.length === 0) {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('timeline.noStops'))}</div>`;
      return;
    }

    const dirName = lineData?.directionName || t('timeline.routeFallback');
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
    const lastHeaderCountHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, t);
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
          t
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
};
