/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  populateSelect(selectId, lineDataOrStops, selectedId) {
    const select = document.getElementById(selectId);
    if (!select) return;

    // Avoid rebuilding <select> options on 20-30s polling ticks when the stop
    // list hasn't changed, which otherwise snaps shut an open native dropdown.
    const lang = window.ArriboI18n?.lang || 'ca';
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
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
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
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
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

  isMapWidthExpanded() {
    const explorerGrid = document.querySelector('.explorer-grid');
    return Boolean(explorerGrid && explorerGrid.classList.contains('expanded-width'));
  },

  getActiveScheduleContainer() {
    return this.isMapWidthExpanded()
      ? document.getElementById('stops-schedule-scroll')
      : document.getElementById('line-schedule-under-map');
  },

  syncSchedulePlacement() {
    const expanded = this.isMapWidthExpanded();
    const underCard = document.getElementById('line-schedule-card');
    const schedTabBtn = document.getElementById('btn-stops-mode-schedule');
    if (underCard) underCard.hidden = expanded;
    if (schedTabBtn) schedTabBtn.hidden = !expanded;
    if (!expanded && this.stopsViewMode === 'schedule') {
      this.setStopsViewMode('schematic');
    }
    if (this._scheduleData) {
      this.renderLineSchedule();
    }
  },

  async loadLineSchedule(stopId = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const box = this.getActiveScheduleContainer();
    if (!box || !this.activeLineId) return;
    const reqStop = stopId !== null ? String(stopId) : (this._scheduleStopId || '');
    const reqLine = this.activeLineId;
    if (
      this._scheduleData &&
      this._scheduleData._reqLine === reqLine &&
      (this._scheduleData._reqStop ?? '') === reqStop &&
      this._scheduleStopId === reqStop
    ) {
      this._scheduleReq?.cancel();
      this.renderLineSchedule();
      return;
    }
    this._scheduleStopId = reqStop;
    this._scheduleReq ||= this._createRequest();
    const reqSeq = (this._scheduleSeq = (this._scheduleSeq || 0) + 1);
    box.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.loading'))}</div>`;
    try {
      const qs = reqStop ? `?stopId=${encodeURIComponent(reqStop)}` : '';
      const json = await this._scheduleReq.json(`/api/line/${encodeURIComponent(reqLine)}/schedule${qs}`);
      if (this._scheduleSeq !== reqSeq || this.activeLineId !== reqLine || this._scheduleStopId !== reqStop) return;
      const targetBox = this.getActiveScheduleContainer();
      if (!targetBox) return;
      if (!json?.success || !json.data || !Array.isArray(json.data.directions) || json.data.directions.length === 0) {
        targetBox.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.unavailable'))}</div>`;
        return;
      }
      json.data._reqLine = reqLine;
      json.data._reqStop = reqStop;
      this._scheduleData = json.data;
      if (!this._scheduleDayType) {
        this._scheduleDayType = json.data.todayDayType || 'weekday';
      }
      if (!this._scheduleDir || !json.data.directions.some(d => String(d.direction) === String(this._scheduleDir))) {
        const matchActive = json.data.directions.find(d => String(d.direction) === String(this.activeDirection));
        this._scheduleDir = String((matchActive || json.data.directions[0]).direction);
      }
      this.renderLineSchedule();
    } catch (err) {
      if (err?.name === 'AbortError') return;
      const targetBox = this.getActiveScheduleContainer();
      if (this._scheduleSeq === reqSeq && this.activeLineId === reqLine && this._scheduleStopId === reqStop && targetBox) {
        targetBox.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.unavailable'))}</div>`;
      }
    }
  },

  renderLineSchedule() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const box = this.getActiveScheduleContainer();
    const data = this._scheduleData;
    if (!box || !data || !Array.isArray(data.directions) || data.directions.length === 0) return;

    const dirObj = data.directions.find(d => String(d.direction) === String(this._scheduleDir)) || data.directions[0];
    const dayKey = this._scheduleDayType || data.todayDayType || 'weekday';
    const dayInfo = (dirObj.days && dirObj.days[dayKey]) || { times: [], count: 0 };

    const dayOrder = [
      { key: 'weekday', label: t('schedule.weekdayShort') },
      { key: 'saturday', label: t('schedule.saturday') },
      { key: 'sunday', label: t('schedule.sundayShort') }
    ];

    const dayTabsHtml = dayOrder.map(d => {
      const cnt = dirObj.days?.[d.key]?.count || 0;
      const active = d.key === dayKey ? ' active' : '';
      return `<button type="button" class="sched-seg-btn${active}" data-sched-day="${d.key}"><span>${this.esc(d.label)}</span><span class="sched-seg-count">${cnt}</span></button>`;
    }).join('');

    const dirOptionsHtml = data.directions.map(d => {
      const sel = String(d.direction) === String(dirObj.direction) ? ' selected' : '';
      return `<option value="${this.esc(String(d.direction))}"${sel}>→ ${this.esc(this.localizeDirName(d.name || d.direction))}</option>`;
    }).join('');

    const selStopId = dirObj.selectedStop?.id ? String(dirObj.selectedStop.id) : '';
    const stopOptionsHtml = (dirObj.stops || []).map((st, idx) => {
      const sel = String(st.id) === selStopId ? ' selected' : '';
      return `<option value="${this.esc(String(st.id))}"${sel}>#${idx + 1} ${this.esc(st.name)}</option>`;
    }).join('');

    let headwayText = '—';
    if (dayInfo.avgHeadwayMin) {
      const mins = Math.round(dayInfo.avgHeadwayMin);
      if (mins >= 60) {
        const h = Math.floor(mins / 60);
        const rem = mins % 60;
        headwayText = rem > 0 ? t('schedule.everyHM', { h, m: rem }) : t('schedule.everyH', { h });
      } else {
        headwayText = t('schedule.everyMin', { m: mins });
      }
    }

    const kpisHtml = `
      <div class="sched-kpis">
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.first'))}</span><span class="sched-kpi-val">${this.esc(dayInfo.first || '—')}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.last'))}</span><span class="sched-kpi-val">${this.esc(dayInfo.last || '—')}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.trips'))}</span><span class="sched-kpi-val">${dayInfo.count || 0}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.headway'))}</span><span class="sched-kpi-val">${this.esc(headwayText)}</span></div>
      </div>`;

    let expiredHtml = '';
    if (data.cutoverWarning) {
      const cw = data.cutoverWarning;
      const lang = window.ArriboI18n?.getLang?.() || 'ca';
      const msg = (cw.notices && (cw.notices[lang] || cw.notices.ca))
        || t(cw.noticeKey || 'schedule.cutoverNote', {
          agency: data.agency || '',
          date: cw.effectiveDate || '',
          feed: cw.feedLabel || 'GTFS'
        });
      const safeRefUrl = /^https?:\/\//i.test(String(cw.referenceUrl || '')) ? this.safeUrl(cw.referenceUrl) : '';
      const linkHtml = safeRefUrl
        ? ` <a class="sched-note-link" href="${safeRefUrl}" target="_blank" rel="noopener noreferrer">${this.esc(t('schedule.cutoverOfficialLink'))}</a>`
        : '';
      expiredHtml = `<div class="sched-note sched-note-cutover">${this.esc(msg)}${linkHtml}</div>`;
    } else if (data.calendarExpired) {
      expiredHtml = `<div class="sched-note">${this.esc(t('schedule.expiredNote'))}</div>`;
    }

    let gridHtml = '';
    const times = Array.isArray(dayInfo.times) ? dayInfo.times : [];
    if (times.length === 0) {
      gridHtml = `<div class="sched-empty">${this.esc(t('schedule.noService'))}</div>`;
    } else {
      const now = new Date();
      const nowMins = now.getHours() * 60 + now.getMinutes();
      const highlightToday = dayKey === data.todayDayType;
      let nextIdx = -1;
      if (highlightToday) {
        nextIdx = times.findIndex(hhmm => {
          const [h, m] = hhmm.split(':').map(Number);
          return Number.isFinite(h) && Number.isFinite(m) && (h * 60 + m) >= nowMins;
        });
      }
      const byHour = [];
      const hourMap = new Map();
      times.forEach((hhmm, idx) => {
        const hh = hhmm.slice(0, 2);
        if (!hourMap.has(hh)) {
          const row = { hh, items: [] };
          hourMap.set(hh, row);
          byHour.push(row);
        }
        hourMap.get(hh).items.push({ hhmm, isNext: idx === nextIdx });
      });
      const multiCol = !this.isMapWidthExpanded() && byHour.length >= 6 ? ' sched-grid-wide' : '';
      gridHtml = `<div class="sched-grid${multiCol}">${byHour.map(row => `
        <div class="sched-hour-row">
          <span class="sched-hour-label">${this.esc(row.hh)}h</span>
          <div class="sched-mins">${row.items.map(it =>
            `<span class="sched-time-chip${it.isNext ? ' is-next' : ''}"${it.isNext ? ` title="${this.esc(t('schedule.nextBadge'))}"` : ''}>${this.esc(it.hhmm)}</span>`
          ).join('')}</div>
        </div>`).join('')}</div>`;
    }

    const dirControlHtml = data.directions.length > 1
      ? `<div class="sched-field">
          <label class="sched-field-label" for="sched-dir-select">${this.esc(t('schedule.dirLabel'))}</label>
          <select id="sched-dir-select" class="sched-select">${dirOptionsHtml}</select>
        </div>`
      : '';

    box.innerHTML = `
      <div class="sched-toolbar">
        <div class="sched-day-segment" role="tablist">${dayTabsHtml}</div>
        <div class="sched-controls-row${data.directions.length > 1 ? ' has-dir' : ''}">
          ${dirControlHtml}
          <div class="sched-field">
            <label class="sched-field-label" for="sched-stop-select">${this.esc(t('schedule.stopLabel'))}</label>
            <select id="sched-stop-select" class="sched-select">${stopOptionsHtml}</select>
          </div>
        </div>
      </div>
      ${kpisHtml}
      ${expiredHtml}
      ${gridHtml}`;

    box.querySelectorAll('[data-sched-day]').forEach(btn => {
      btn.addEventListener('click', () => {
        this._scheduleDayType = btn.dataset.schedDay;
        this.renderLineSchedule();
      });
    });
    const dirSel = box.querySelector('#sched-dir-select');
    if (dirSel) {
      dirSel.addEventListener('change', () => {
        this._scheduleDir = dirSel.value;
        this._scheduleStopId = '';
        this.renderLineSchedule();
      });
    }
    const sel = box.querySelector('#sched-stop-select');
    if (sel) {
      sel.addEventListener('change', () => {
        this.loadLineSchedule(sel.value);
      });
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

  shareLiveBus(vehicleId, lineHint) {
    if (!vehicleId) return;
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    let resolvedLineId = (this.activeLineId !== null && this.activeLineId !== undefined && String(this.activeLineId).trim() !== '')
      ? String(this.activeLineId).trim()
      : '';
    if (!resolvedLineId && lineHint) {
      const rawHint = String(lineHint).trim();
      resolvedLineId = /^l\d+$/i.test(rawHint) ? rawHint.slice(1) : rawHint;
    }
    const line = this.activeLineData || {};
    const lineCode = line.code || (resolvedLineId ? (/^\d+$/.test(resolvedLineId) ? `L${resolvedLineId}` : resolvedLineId) : '');

    // Dynamically derive current origin and pathname (works on arribo.cat, localhost, or domain)
    const origin = window.location.origin || `${window.location.protocol}//${window.location.host}`;
    const shareUrl = resolvedLineId
      ? `${origin}${window.location.pathname}#l${resolvedLineId}?bus=${encodeURIComponent(vehicleId)}`
      : `${origin}${window.location.pathname}`;

    const shareTitle = lineCode ? `Arribo! — Bus #${vehicleId} (${lineCode})` : `Arribo! — Bus #${vehicleId}`;
    const shareText = t('app.shareText', { id: vehicleId, line: lineCode });

    if (navigator.share && /mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
      navigator.share({
        title: shareTitle,
        text: shareText,
        url: shareUrl
      }).then(() => {
        this.showToast(t('app.shareDone'));
      }).catch((err) => {
        if (err.name !== 'AbortError') {
          this.copyToClipboard(shareUrl, t('app.shareCopiedBus', { id: vehicleId }));
        }
      });
    } else {
      this.copyToClipboard(shareUrl, t('app.shareCopied'));
    }
  },

  copyToClipboard(text, successMsg) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const msg = successMsg || t('app.shareCopied');
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text)
        .then(() => this.showToast(msg))
        .catch(() => this.fallbackCopyText(text, msg));
    } else {
      this.fallbackCopyText(text, msg);
    }
  },

  fallbackCopyText(text, successMsg) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    try {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
      this.showToast(successMsg);
    } catch {
      prompt(t('app.sharePrompt'), text);
    }
  },

  showToast(message, duration = 3500) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    let toast = document.getElementById('app-toast-container');
    if (!toast) {
      toast = document.createElement('div');
      toast.id = 'app-toast-container';
      toast.className = 'app-toast-container';
      document.body.appendChild(toast);
    }
    const item = document.createElement('div');
    item.className = 'app-toast-item';
    item.innerHTML = `
      <span class="app-toast-msg">${this.esc(message)}</span>
      <button type="button" class="app-toast-close" aria-label="${this.esc(t('common.close'))}">✕</button>
    `;
    item.querySelector('.app-toast-close')?.addEventListener('click', () => {
      item.classList.add('hide');
      setTimeout(() => item.remove(), 250);
    });
    toast.appendChild(item);
    window.TransitUtils?.announceStatus?.(message, 'polite');
    requestAnimationFrame(() => item.classList.add('show'));
    setTimeout(() => {
      if (item.parentNode) {
        item.classList.remove('show');
        item.classList.add('hide');
        setTimeout(() => item.remove(), 300);
      }
    }, duration);
  },

  processPendingSharedFocus(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (this.pendingDirection && this.pendingDirection !== this.activeDirection) {
      const targetDir = this.pendingDirection;
      this.pendingDirection = null;
      this.switchLine(this.activeLineId, targetDir);
      return;
    }

    if (this.pendingFocusBusId) {
      const busId = this.pendingFocusBusId;
      this.pendingFocusBusId = null;
      setTimeout(() => {
        const found = (this.activeBuses || []).find(b => 
          String(b.vehicleId || b.tripId || '').trim() === String(busId).trim() ||
          String(b.vehicleId || '').replace(/[^0-9]/g, '') === String(busId).replace(/[^0-9]/g, '')
        );
        if (found) {
          const vId = found.vehicleId || found.tripId;
          this.focusBusOnMap(vId, { lat: found.lat, lon: found.lon });
          this.mapController?.openBusPopup(vId);
          this.highlightSchematicBus(vId);
          this.showToast(t('app.focusBusLive', { id: vId, line: lData?.code || t('timeline.lineFallback') }));
        } else {
          this.showToast(t('app.focusBusNotFound', { id: busId }));
        }
      }, 400);
    }

    if (this.pendingFocusStopId) {
      const rawTarget = this.pendingFocusStopId;
      const targetQuery = rawTarget.toLowerCase().trim();
      this.pendingFocusStopId = null;
      setTimeout(() => {
        const stopObj = (this.allStops || []).find(s => 
          String(s.id || '').toLowerCase() === targetQuery ||
          String(s.code || '').toLowerCase() === targetQuery ||
          String(s.name || '').toLowerCase() === targetQuery ||
          String(s.name || '').toLowerCase().includes(targetQuery) ||
          targetQuery.includes(String(s.name || '').toLowerCase())
        );

        const sId = stopObj ? String(stopObj.id || stopObj.code) : rawTarget;
        const sName = stopObj?.name || rawTarget;
        this.setTargetStop(sId);

        if (stopObj && stopObj.lat && stopObj.lon) {
          this.mapController?.focusTargetStop(stopObj.lat, stopObj.lon);
          this.inspectStop(sId, sName);
        }

        const sBlock = document.querySelector(`.schematic-stop-block [data-stop-id="${sId}"]`);
        if (sBlock) {
          sBlock.scrollIntoView({ behavior: 'smooth', block: 'center' });
        }
      }, 400);
    }

    if (this.pendingSearchQuery) {
      const q = this.pendingSearchQuery;
      this.pendingSearchQuery = null;
      const searchInput = document.getElementById('stop-search-input');
      if (searchInput) {
        searchInput.value = q;
        if (this.stopsViewMode === 'schematic') {
          this.filterSchematicStops(q);
        } else {
          this.filterListStops(q);
        }
      }
    }
  },

  highlightSchematicBus(busId) {
    if (!busId) return;
    const chips = document.querySelectorAll(`.schematic-bus-chip[data-vehicle-id="${busId}"]`);
    if (chips.length > 0) {
      chips.forEach(chip => {
        chip.classList.add('spotlight-active');
        chip.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      });
      setTimeout(() => {
        chips.forEach(chip => chip.classList.remove('spotlight-active'));
      }, 6000);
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
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this.ensureViewModeControlsExist();

    // Handle either lineData object or flat stops array
    const isLineDataObject = lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops);
    const lineData = isLineDataObject ? lineDataOrStops : null;
    const isBoth = this.activeDirection === 'both' || lineData?.direction === 'both';

    // If "both directions" is active and we have direction definitions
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

    // If schematic view mode is active, refresh only the thermometer
    if (this.stopsViewMode === 'schematic') {
      this.renderSchematicThermometer(lineDataOrStops, lineKey);
      return;
    }

    // Skip hidden list rendering when schedule view is active
    if (this.stopsViewMode === 'schedule') {
      return;
    }

    const container = document.getElementById('stops-list-scroll');
    if (!container) return;

    const lang = window.ArriboI18n?.lang || 'ca';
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
      // Render top direction jump bar + both direction sections stacked one below the other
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
      // Single direction mode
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

    // Instant SWR Target Card render from client cache if available (<0ms)
    const etaCacheKey = `${routeKey}_${resolvedId}`;
    const cachedEta = this.targetEtaCache.get(etaCacheKey);
    if (cachedEta && (Date.now() - cachedEta.ts < this.TARGET_ETA_TTL_MS)) {
      this.renderTargetCard(cachedEta.data, this.activeLineData);
    } else {
      const stopObj = foundStop || this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === resolvedId);
      if (stopObj) {
        const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
        const destName = this.activeLineData?.directions?.[0]?.name || this.activeLineData?.name || t('common.destination');
        this.renderTargetCardLoading(this.activeLineData, stopObj.name, stopObj.code || stopObj.id, destName);
      }
    }

    this.refreshAllData(false);
  }
  });
})();
