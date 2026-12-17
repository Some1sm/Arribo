import { ArriboI18n } from '../../i18n/i18n.js';

export const stopsBrowserMethods = {
  populateSelect(selectId, lineDataOrStops, selectedId) {
    const select = document.getElementById(selectId);
    if (!select) return;

    const lang = ArriboI18n?.lang || 'ca';
    let fp = `${lang}|${this.activeLineId}|${this.activeDirection}|`;
    if (lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops)) {
      const sArr = lineDataOrStops.stops || [];
      fp += `${sArr.length}:${sArr[0]?.id || sArr[0]?.code || ''}:${sArr[sArr.length - 1]?.id || sArr[sArr.length - 1]?.code || ''}:${(lineDataOrStops.allDirections || []).length}`;
    } else if (Array.isArray(lineDataOrStops)) {
      fp += `${lineDataOrStops.length}:${lineDataOrStops[0]?.id || lineDataOrStops[0]?.code || ''}`;
    }
    if (select._lastPopulateFp === fp) {
      if (selectedId !== undefined && selectedId !== null && select.value !== String(selectedId)) {
        select.value = String(selectedId);
      }
      return;
    }
    select._lastPopulateFp = fp;

    if (lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops)) {
      const lineData = lineDataOrStops;
      const isBoth = this.activeDirection === 'both' || lineData.direction === 'both';
      const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
      const allDirs = (isBoth && lineData.allDirections && lineData.allDirections.length > 1)
        ? lineData.allDirections
        : ((isBoth && lineData.secondaryStops && lineData.secondaryStops.length > 0)
            ? [
                { dirId: '1', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '0', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null);

      if (isBoth && allDirs) {
        const prefDir = this._lastSingleDir ? String(this._lastSingleDir) : null;
        const hasPrefMatch = prefDir && allDirs.some(d => String(d.dirId ?? d.id) === prefDir && (d.stops || []).some(s => String(s.mouteStopId || s.id || s.code) === String(selectedId)));
        let selectedAssigned = false;
        select.innerHTML = allDirs.map(d => {
          const dId = String(d.dirId ?? d.id ?? '');
          const dirName = d.name || t('app.dirN', { id: d.dirId });
          const options = (d.stops || []).map(s => {
            const id = String(s.mouteStopId || s.id || s.code);
            const isSel = !selectedAssigned && id === String(selectedId) && (!hasPrefMatch || dId === prefDir);
            if (isSel) selectedAssigned = true;
            return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
          }).join('');
          return `<optgroup label="${this.esc(dirName)}">${options}</optgroup>`;
        }).join('');
        return;
      }

      const stops = lineData.stops || [];
      select.innerHTML = stops.map(s => {
        const id = String(s.mouteStopId || s.id || s.code);
        const isSel = id === String(selectedId);
        return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
      }).join('');
      return;
    }

    const stops = Array.isArray(lineDataOrStops) ? lineDataOrStops : [];
    select.innerHTML = stops.map(s => {
      const id = String(s.mouteStopId || s.id || s.code);
      const isSel = id === String(selectedId);
      return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
    }).join('');
  },

  setStopsViewMode(mode) {
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    this.stopsViewMode = mode;
    const listBtn = document.getElementById('btn-stops-mode-list');
    const schematicBtn = document.getElementById('btn-stops-mode-schematic');
    const schedBtn = document.getElementById('btn-stops-mode-schedule');
    const listScroll = document.getElementById('stops-list-scroll');
    const schematicScroll = document.getElementById('stops-schematic-scroll');
    const schedScroll = document.getElementById('stops-schedule-scroll');
    const searchWrapper = document.querySelector('.stops-search-wrapper');
    const searchInput = document.getElementById('stop-search-input');

    const setActive = (btn, on) => {
      if (!btn) return;
      btn.classList.toggle('active', on);
      btn.setAttribute('aria-selected', on ? 'true' : 'false');
      btn.setAttribute('tabindex', on ? '0' : '-1');
    };
    setActive(schematicBtn, mode === 'schematic');
    setActive(listBtn, mode === 'list');
    setActive(schedBtn, mode === 'schedule');

    if (mode === 'schedule') {
      if (listScroll) listScroll.style.display = 'none';
      if (schematicScroll) schematicScroll.style.display = 'none';
      if (schedScroll) schedScroll.hidden = false;
      if (searchWrapper) searchWrapper.hidden = true;
      this.loadLineSchedule();
      return;
    }

    if (schedScroll) schedScroll.hidden = true;
    if (searchWrapper) searchWrapper.hidden = false;

    if (mode === 'schematic') {
      if (listScroll) listScroll.style.display = 'none';
      if (schematicScroll) schematicScroll.style.display = 'block';
      if (searchInput) {
        searchInput.style.display = 'block';
        searchInput.placeholder = t('stops.searchSchematic');
        if (searchInput.value) this.filterSchematicStops(searchInput.value.toLowerCase().trim());
      }
      this.renderSchematicThermometer(this.activeLineData, this.activeLineId);
    } else {
      if (schematicScroll) schematicScroll.style.display = 'none';
      if (listScroll) listScroll.style.display = 'block';
      if (this.activeLineData) {
        this.renderStopsBrowser(this.activeLineData, this.activeLineId);
      }
      if (searchInput) {
        searchInput.style.display = 'block';
        searchInput.placeholder = t('stops.searchList');
        if (searchInput.value) this.filterListStops(searchInput.value.toLowerCase().trim());
      }
    }
  },

  filterSchematicStops(q) {
    const blocks = document.querySelectorAll('#stops-schematic-scroll .schematic-stop-block');
    const clearBtn = document.getElementById('btn-clear-stop-search');
    if (clearBtn) clearBtn.style.display = q ? 'flex' : 'none';

    if (!q) {
      blocks.forEach(b => {
        b.classList.remove('schematic-match', 'schematic-dimmed');
      });
      return;
    }

    let firstMatch = null;
    blocks.forEach(block => {
      const name = (block.querySelector('.schematic-stop-name')?.textContent || '').toLowerCase();
      const meta = (block.querySelector('.schematic-stop-meta')?.textContent || '').toLowerCase();
      const stopId = String(block.querySelector('.schematic-station-item')?.getAttribute('data-stop-id') || '').toLowerCase();

      const isMatch = name.includes(q) || meta.includes(q) || stopId.includes(q);
      if (isMatch) {
        block.classList.add('schematic-match');
        block.classList.remove('schematic-dimmed');
        if (!firstMatch) firstMatch = block;
      } else {
        block.classList.remove('schematic-match');
        block.classList.add('schematic-dimmed');
      }
    });

    if (firstMatch) {
      firstMatch.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }
  },

  filterListStops(q) {
    const clearBtn = document.getElementById('btn-clear-stop-search');
    if (clearBtn) clearBtn.style.display = q ? 'flex' : 'none';

    const sections = document.querySelectorAll('#stops-list-scroll .stops-dir-section');
    if (sections.length > 0) {
      sections.forEach(sec => {
        let visibleInSec = 0;
        sec.querySelectorAll('.stop-row-item').forEach(row => {
          const text = row.textContent.toLowerCase();
          const matches = !q || text.includes(q);
          row.style.display = matches ? 'flex' : 'none';
          if (matches) visibleInSec++;
        });
        sec.style.display = (visibleInSec > 0 || !q) ? 'flex' : 'none';
      });
    } else {
      document.querySelectorAll('#stops-list-scroll .stop-row-item').forEach(row => {
        const text = row.textContent.toLowerCase();
        row.style.display = (!q || text.includes(q)) ? 'flex' : 'none';
      });
    }
  },

  _renderStopRow(s, i, { currentTargetId, dirId, t }) {
    const id = String(s.mouteStopId || s.id || s.code);
    const escapedId = this.esc(id);
    const isTarget = id === String(currentTargetId);
    const isCancelled = Boolean(s.isCancelled);
    const dirAttr = (dirId !== undefined && dirId !== null && dirId !== '') ? ` data-dir-id="${this.esc(dirId)}"` : '';
    return `
      <div class="stop-row-item ${isTarget ? 'target-stop' : ''} ${isCancelled ? 'cancelled-stop' : ''}" data-stop-id="${escapedId}" data-stop-name="${this.esc(s.name)}"${dirAttr}>
        <button type="button" class="stop-row-main stop-row-left" data-stop-id="${escapedId}" data-stop-name="${this.esc(s.name)}"${dirAttr}>
          <span class="stop-seq-badge ${isCancelled ? 'cancelled' : ''}">#${i + 1}</span>
          <span class="stop-row-text">
            <span class="stop-row-name">
              <span${isCancelled ? ' class="stop-row-name-cancelled"' : ''}>${this.esc(s.name)}</span>
              ${isTarget ? '⭐' : ''}
              ${isCancelled ? '<span class="stop-status-badge cancelled">' + this.esc(t(s.divertedBy ? 'stops.diverted' : 'stops.outOfService')) + '</span>' : ''}
              ${this.stopRestrictionChip(s)}
            </span>
            <span class="stop-row-zone">${this.esc(s.zone || t('stop.fallbackName'))}${s.code ? `<span class="nerd-only"> • ${this.esc(t('stops.code', { code: s.code }))}</span>` : ''}</span>
          </span>
        </button>
        <button type="button" class="btn-icon btn-inspect-stop" style="width:34px; height:34px;" title="${this.esc(t('stops.viewArrivals'))}" aria-label="${this.esc(t('stops.viewArrivals'))}" data-stop-id="${escapedId}" data-stop-name="${this.esc(s.name)}">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="9 18 15 12 9 6"/></svg>
        </button>
      </div>
    `;
  },

  _buildStopsListFingerprint({ lang, lineKey, isBoth, currentTargetId, allDirs, stops }) {
    const stopKey = (s) => {
      const id = String(s.mouteStopId || s.id || s.code || '');
      return `${id}\x1f${s.name || ''}\x1f${s.code || ''}\x1f${s.zone || ''}\x1f${s.isCancelled ? 1 : 0}\x1f${s.divertedBy || ''}\x1f${s.boardOnly ? 1 : 0}\x1f${s.alightOnly ? 1 : 0}`;
    };
    const dirsPart = (isBoth && allDirs && allDirs.length > 1)
      ? `both:${allDirs.map(d => {
          const dStops = d.stops || [];
          return `${d.dirId ?? ''}\x1f${d.name || ''}\x1f${dStops.length}\x1f${dStops.map(stopKey).join('\x1e')}`;
        }).join('\x1d')}`
      : `single:${stops.length}\x1f${stops.map(stopKey).join('\x1e')}`;

    return `${lang}|${lineKey ?? ''}|${isBoth ? 1 : 0}|${currentTargetId}|${dirsPart}`;
  },

  renderStopsBrowser(lineDataOrStops, lineKey) {
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    this.ensureViewModeControlsExist();

    const isLineDataObject = lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops);
    const lineData = isLineDataObject ? lineDataOrStops : null;
    const isBoth = this.activeDirection === 'both' || lineData?.direction === 'both';

    const allDirs = (isBoth && lineData) ? (
      (lineData.allDirections && lineData.allDirections.length > 1)
        ? lineData.allDirections
        : (lineData.secondaryStops && lineData.secondaryStops.length > 0
            ? [
                { dirId: '1', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '0', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null)
    ) : null;

    const isBothDirs = Boolean(isBoth && allDirs && allDirs.length > 1);
    const stops = isBothDirs ? [] : (Array.isArray(lineDataOrStops) ? lineDataOrStops : (lineData?.stops || []));

    const totalEl = document.getElementById('stops-total-count');
    if (totalEl) {
      if (isBothDirs) {
        const totalStops = allDirs.reduce((acc, d) => acc + (d.stops?.length || 0), 0);
        totalEl.textContent = `${totalStops} (${allDirs.map(d => d.stops?.length || 0).join(' + ')})`;
      } else {
        totalEl.textContent = stops.length;
      }
    }

    if (this.stopsViewMode === 'schematic') {
      this.renderSchematicThermometer(lineDataOrStops, lineKey);
      return;
    }

    if (this.stopsViewMode === 'schedule') {
      return;
    }

    const container = document.getElementById('stops-list-scroll');
    if (!container) return;

    const lang = ArriboI18n?.lang || 'ca';
    const currentTargetId = this.targetStopsByLine[lineKey] || this.targetStopsByLine[`${lineKey}_${this.activeDirection}`] || '';
    const listFp = this._buildStopsListFingerprint({
      lang,
      lineKey,
      isBoth: isBothDirs,
      currentTargetId,
      allDirs,
      stops
    });
    if (container._lastStopsListFp === listFp && container.innerHTML) {
      return;
    }
    container._lastStopsListFp = listFp;

    if (isBothDirs) {
      let html = `
        <div class="stops-directions-nav" id="stops-directions-nav">
          <span class="stops-nav-label">${this.esc(t('timeline.goTo'))}</span>
          <div class="stops-nav-buttons">
            ${allDirs.map((d, idx) => `
              <button type="button" class="btn-dir-jump" data-dir-target="stops-group-${this.esc(d.dirId)}" title="${this.esc(t('timeline.jumpTitle', { name: d.name }))}">
                <span>${idx === 0 ? '➔' : '⬅'} ${this.esc(d.name)}</span>
                <span class="btn-dir-jump-badge">${d.stops?.length || 0}</span>
              </button>
            `).join('')}
          </div>
        </div>
      `;

      html += allDirs.map((d, dIdx) => {
        const dirStops = d.stops || [];
        const dirIcon = dIdx === 0 ? '➔' : '⬅';
        return `
          <div class="stops-dir-section" id="stops-group-${this.esc(d.dirId)}" data-dir-id="${this.esc(d.dirId)}">
            <div class="stops-dir-header">
              <div class="stops-dir-header-info">
                <div class="stops-dir-header-title-row">
                  <span class="stops-dir-icon">${dirIcon}</span>
                  <strong class="stops-dir-name">${this.esc(d.name)}</strong>
                  <span class="stops-dir-count-pill">${this.esc(t('stops.count', { n: dirStops.length }))}</span>
                </div>
              </div>
              <button type="button" class="btn-select-dir-view" data-dir-id="${this.esc(d.dirId)}" title="${this.esc(t('stops.filterDirTitle'))}">
                <span>${this.esc(t('stops.filterDir'))}</span>
                <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
              </button>
            </div>

            <div class="stops-dir-items-list">
              ${dirStops.map((s, i) => this._renderStopRow(s, i, { currentTargetId, dirId: d.dirId, t })).join('')}
            </div>
          </div>
        `;
      }).join('');

      container.innerHTML = html;
    } else {
      container.innerHTML = stops.map((s, i) => this._renderStopRow(s, i, { currentTargetId, t })).join('');
    }
    const listSearchVal = document.getElementById('stop-search-input')?.value?.trim();
    if (listSearchVal) this.filterListStops?.(listSearchVal);
  },

  setTargetStop(stopId) {
    this._cancelRailStationRequest();
    const routeKey = `${this.activeLineId}_${this.activeDirection}`;
    const rawTarget = String(stopId || '').toLowerCase().trim();
    const foundStop = (this.allStops || []).find(s =>
      String(s.id || s.mouteStopId || s.code || '').toLowerCase() === rawTarget ||
      String(s.name || '').toLowerCase() === rawTarget ||
      String(s.name || '').toLowerCase().includes(rawTarget)
    );
    const resolvedId = foundStop ? String(foundStop.id || foundStop.code) : String(stopId);

    this.targetStopsByLine[routeKey] = resolvedId;
    this.targetStopsByLine[this.activeLineId] = resolvedId;
    localStorage.setItem('bad_amb_target_stops', JSON.stringify(this.targetStopsByLine));

    const etaCacheKey = `${routeKey}_${resolvedId}`;
    const cachedEta = this.targetEtaCache.get(etaCacheKey);
    if (cachedEta && (Date.now() - cachedEta.ts < this.TARGET_ETA_TTL_MS)) {
      this.renderTargetCard(cachedEta.data, this.activeLineData);
    } else {
      const stopObj = foundStop || this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === resolvedId);
      if (stopObj) {
        const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
        const destName = this.activeLineData?.directions?.[0]?.name || this.activeLineData?.name || t('common.destination');
        this.renderTargetCardLoading(this.activeLineData, stopObj.name, stopObj.code || stopObj.id, destName);
      }
    }

    this.refreshAllData(false);
  }
};
