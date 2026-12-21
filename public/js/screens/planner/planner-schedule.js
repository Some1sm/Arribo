/**
 * planner-schedule.js — arrive-by scheduling, transit mode filters,
 * Earlier/Later time-window stepping, and live delay / leave-in helpers.
 */

(() => {
  'use strict';
  const ALL_MODES = ['bus', 'rail', 'metro', 'tram'];

  function formatMadridDateTimeParts(epochMs) {
    const dt = new Date(epochMs);
    try {
      const parts = new Intl.DateTimeFormat('en-GB', {
        timeZone: 'Europe/Madrid',
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false
      }).formatToParts(dt);
      const get = (type) => parts.find(p => p.type === type)?.value || '00';
      const hh = get('hour') === '24' ? '00' : get('hour');
      return {
        date: `${get('year')}-${get('month')}-${get('day')}`,
        time: `${hh}:${get('minute')}`
      };
    } catch {
      const yyyy = dt.getFullYear();
      const mo = String(dt.getMonth() + 1).padStart(2, '0');
      const dd = String(dt.getDate()).padStart(2, '0');
      const hh = String(dt.getHours()).padStart(2, '0');
      const mi = String(dt.getMinutes()).padStart(2, '0');
      return { date: `${yyyy}-${mo}-${dd}`, time: `${hh}:${mi}` };
    }
  }

  Object.assign(globalThis.PlannerPageApp.prototype, {
    getSelectedModes() {
      if (!(this.selectedModes instanceof Set) || this.selectedModes.size === 0) {
        return [...ALL_MODES];
      }
      return ALL_MODES.filter(m => this.selectedModes.has(m));
    },

    isAllModesSelected() {
      return this.getSelectedModes().length === ALL_MODES.length;
    },

    toggleModeFilter(mode) {
      if (!ALL_MODES.includes(mode)) return;
      if (!(this.selectedModes instanceof Set)) {
        this.selectedModes = new Set(ALL_MODES);
      }
      if (this.selectedModes.has(mode)) {
        if (this.selectedModes.size <= 1) return;
        this.selectedModes.delete(mode);
      } else {
        this.selectedModes.add(mode);
      }
      document.querySelectorAll('.plan-mode-pill').forEach(pill => {
        const active = this.selectedModes.has(pill.dataset.mode);
        pill.classList.toggle('active', active);
        pill.setAttribute('aria-pressed', active ? 'true' : 'false');
      });
      const originInput = document.getElementById('page-planner-origin');
      const destInput = document.getElementById('page-planner-dest');
      if (originInput?.value.trim() && destInput?.value.trim()) {
        this.runSearch();
      }
    },

    setTimeMode(mode, { runSearch = false } = {}) {
      const next = (mode === 'future' || mode === 'arrive_by') ? mode : 'now';
      this.timeMode = next;
      document.querySelectorAll('.plan-time-tab').forEach(t => {
        const active = (t.dataset.timeMode || 'now') === next;
        t.classList.toggle('active', active);
        t.setAttribute('aria-pressed', active ? 'true' : 'false');
      });
      const timeInputs = document.getElementById('planner-time-inputs');
      if (timeInputs) {
        const show = next === 'future' || next === 'arrive_by';
        timeInputs.classList?.toggle?.('u-hidden', !show);
        timeInputs.style.display = show ? 'block' : 'none';
      }
      const timeInputVal = document.getElementById('plan-time-val');
      const dateInputVal = document.getElementById('plan-date-val');
      if (timeInputVal) {
        timeInputVal.setAttribute('aria-label', this.t(next === 'arrive_by' ? 'plan.arriveHourAria' : 'plan.hourAria'));
      }
      if (dateInputVal) {
        dateInputVal.setAttribute('aria-label', this.t(next === 'arrive_by' ? 'plan.arriveDateAria' : 'plan.dateAria'));
      }
      if (runSearch) {
        const originInput = document.getElementById('page-planner-origin');
        const destInput = document.getElementById('page-planner-dest');
        if (originInput?.value.trim() && destInput?.value.trim()) {
          this.runSearch();
        }
      }
    },

    stepTimeWindow(direction) {
      const isEarlier = direction === 'earlier';
      const isArriveBy = this.timeMode === 'arrive_by';
      const itins = Array.isArray(this.currentItineraries) ? this.currentItineraries : [];

      let refMs = Date.now();
      const timeInputVal = document.getElementById('plan-time-val');
      const dateInputVal = document.getElementById('plan-date-val');
      if (dateInputVal?.value && timeInputVal?.value) {
        const parsed = Date.parse(`${dateInputVal.value}T${timeInputVal.value}:00`);
        if (Number.isFinite(parsed)) refMs = parsed;
      }

      if (isArriveBy) {
        const arrivals = itins
          .map(it => Date.parse(it?.arrivalAt))
          .filter(Number.isFinite);
        if (arrivals.length > 0) {
          refMs = isEarlier
            ? Math.min(...arrivals) - 15 * 60000
            : Math.max(...arrivals) + 30 * 60000;
        } else {
          refMs += (isEarlier ? -30 : 30) * 60000;
        }
      } else {
        const departures = itins
          .map(it => Date.parse(it?.legs?.[0]?.boardAt || it?.requestedDepartureAt))
          .filter(Number.isFinite);
        if (departures.length > 0) {
          refMs = isEarlier
            ? Math.min(...departures) - 30 * 60000
            : Math.max(...departures) + (departures.length > 1 ? 60000 : 15 * 60000);
        } else {
          refMs += (isEarlier ? -30 : 30) * 60000;
        }
      }

      const parts = formatMadridDateTimeParts(refMs);
      if (dateInputVal) dateInputVal.value = parts.date;
      if (timeInputVal) timeInputVal.value = parts.time;
      this.setTimeMode(isArriveBy ? 'arrive_by' : 'future', { runSearch: false });
      this.runSearch();
    },

    getTransferWalk(itin, transferIdx) {
      if (!itin || transferIdx < 0) return null;
      if (Array.isArray(itin.transferWalks)) {
        return itin.transferWalks[transferIdx] || null;
      }
      return itin.transferWalk || null;
    },

    buildLeaveInBadgeHtml(it, waitMin) {
      if (this.timeMode !== 'now' || it?.isFutureSchedule || !Number.isFinite(waitMin)) {
        return '';
      }
      const walkToFirstMin = Number(it?.walkToFirstStop?.walkingMinutes) || 0;
      const leaveInMin = Math.round(waitMin - walkToFirstMin);
      if (leaveInMin <= 0) {
        return `<span class="planner-leave-countdown is-urgent">${this.esc(this.t('plan.leaveNow'))}</span>`;
      }
      return `<span class="planner-leave-countdown">${this.esc(this.t('plan.leaveInMins', { n: leaveInMin }))}</span>`;
    },

    buildLegTimingHtml(leg) {
      if (!leg || !leg.departureTime || leg.departureTime === 'En breu') {
        return '';
      }
      const delayMin = Number(leg.delayMinutes);
      const hasDelay = Number.isFinite(delayMin) && delayMin !== 0;
      const showSchedCompare = hasDelay && leg.scheduledDepartureTime && leg.scheduledDepartureTime !== leg.departureTime;
      const delayBadge = hasDelay
        ? `<span class="planner-delay-badge ${delayMin > 0 ? 'is-delayed' : 'is-early'}">${this.esc(this.t('plan.delayMins', { sign: delayMin > 0 ? '+' : '', n: delayMin }))}</span>`
        : '';
      const schedCompare = showSchedCompare
        ? `<span class="planner-sched-compare" title="${this.esc(this.t('plan.scheduledTimeTitle', { time: leg.scheduledDepartureTime }))}">${this.esc(leg.scheduledDepartureTime)}</span>`
        : '';
      return `<span class="planner-leg-timing-group">
        ${schedCompare}
        <span class="planner-status-badge ${leg.isRealTime ? 'is-live' : 'is-scheduled'}">
          ${this.esc(leg.departureTime)}${this.esc(leg.isRealTime ? this.t('plan.legLive') : this.t('plan.legTimetable'))}
        </span>
        ${delayBadge}
      </span>`;
    }
  });
})();
