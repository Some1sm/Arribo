/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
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
    box.innerHTML = `<div class="sched-empty">${this.esc(window.TransitUtils.t('schedule.loading'))}</div>`;
    try {
      const qs = reqStop ? `?stopId=${encodeURIComponent(reqStop)}` : '';
      const json = await this._scheduleReq.json(`/api/line/${encodeURIComponent(reqLine)}/schedule${qs}`);
      if (this._scheduleSeq !== reqSeq || this.activeLineId !== reqLine || this._scheduleStopId !== reqStop) return;
      const targetBox = this.getActiveScheduleContainer();
      if (!targetBox) return;
      if (!json?.success || !json.data || !Array.isArray(json.data.directions) || json.data.directions.length === 0) {
        targetBox.innerHTML = `<div class="sched-empty">${this.esc(window.TransitUtils.t('schedule.unavailable'))}</div>`;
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
        targetBox.innerHTML = `<div class="sched-empty">${this.esc(window.TransitUtils.t('schedule.unavailable'))}</div>`;
      }
    }
  },

  renderLineSchedule() {
    const box = this.getActiveScheduleContainer();
    const data = this._scheduleData;
    if (!box || !data || !Array.isArray(data.directions) || data.directions.length === 0) return;

    const dirObj = data.directions.find(d => String(d.direction) === String(this._scheduleDir)) || data.directions[0];
    const dayKey = this._scheduleDayType || data.todayDayType || 'weekday';
    const dayInfo = (dirObj.days && dirObj.days[dayKey]) || { times: [], count: 0 };

    const dayOrder = [
      { key: 'weekday', label: window.TransitUtils.t('schedule.weekdayShort') },
      { key: 'saturday', label: window.TransitUtils.t('schedule.saturday') },
      { key: 'sunday', label: window.TransitUtils.t('schedule.sundayShort') }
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
        headwayText = rem > 0 ? window.TransitUtils.t('schedule.everyHM', { h, m: rem }) : window.TransitUtils.t('schedule.everyH', { h });
      } else {
        headwayText = window.TransitUtils.t('schedule.everyMin', { m: mins });
      }
    }

    const kpisHtml = `
      <div class="sched-kpis">
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(window.TransitUtils.t('schedule.first'))}</span><span class="sched-kpi-val">${this.esc(dayInfo.first || '—')}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(window.TransitUtils.t('schedule.last'))}</span><span class="sched-kpi-val">${this.esc(dayInfo.last || '—')}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(window.TransitUtils.t('schedule.trips'))}</span><span class="sched-kpi-val">${dayInfo.count || 0}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(window.TransitUtils.t('schedule.headway'))}</span><span class="sched-kpi-val">${this.esc(headwayText)}</span></div>
      </div>`;

    let expiredHtml = '';
    if (data.cutoverWarning) {
      const cw = data.cutoverWarning;
      const lang = window.ArriboI18n?.getLang?.() || 'ca';
      const msg = (cw.notices && (cw.notices[lang] || cw.notices.ca))
        || window.TransitUtils.t(cw.noticeKey || 'schedule.cutoverNote', {
          agency: data.agency || '',
          date: cw.effectiveDate || '',
          feed: cw.feedLabel || 'GTFS'
        });
      const safeRefUrl = /^https?:\/\//i.test(String(cw.referenceUrl || '')) ? this.safeUrl(cw.referenceUrl) : '';
      const linkHtml = safeRefUrl
        ? ` <a class="sched-note-link" href="${safeRefUrl}" target="_blank" rel="noopener noreferrer">${this.esc(window.TransitUtils.t('schedule.cutoverOfficialLink'))}</a>`
        : '';
      expiredHtml = `<div class="sched-note sched-note-cutover">${this.esc(msg)}${linkHtml}</div>`;
    } else if (data.calendarExpired) {
      expiredHtml = `<div class="sched-note">${this.esc(window.TransitUtils.t('schedule.expiredNote'))}</div>`;
    }

    let gridHtml = '';
    const times = Array.isArray(dayInfo.times) ? dayInfo.times : [];
    if (times.length === 0) {
      gridHtml = `<div class="sched-empty">${this.esc(window.TransitUtils.t('schedule.noService'))}</div>`;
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
            `<span class="sched-time-chip${it.isNext ? ' is-next' : ''}"${it.isNext ? ` title="${this.esc(window.TransitUtils.t('schedule.nextBadge'))}"` : ''}>${this.esc(it.hhmm)}</span>`
          ).join('')}</div>
        </div>`).join('')}</div>`;
    }

    const dirControlHtml = data.directions.length > 1
      ? `<div class="sched-field">
          <label class="sched-field-label" for="sched-dir-select">${this.esc(window.TransitUtils.t('schedule.dirLabel'))}</label>
          <select id="sched-dir-select" class="sched-select">${dirOptionsHtml}</select>
        </div>`
      : '';

    box.innerHTML = `
      <div class="sched-toolbar">
        <div class="sched-day-segment" role="tablist">${dayTabsHtml}</div>
        <div class="sched-controls-row${data.directions.length > 1 ? ' has-dir' : ''}">
          ${dirControlHtml}
          <div class="sched-field">
            <label class="sched-field-label" for="sched-stop-select">${this.esc(window.TransitUtils.t('schedule.stopLabel'))}</label>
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
  }
  });
})();
