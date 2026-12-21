/**
 * planner-state.js — URL serialization/hydration, live-tracker deep links,
 * and result freshness state transitions for PlannerPageApp.
 */

(() => {
  'use strict';

  const PREFS = new Set(['fastest', 'least_walking', 'direct_only']);
  const STATES = new Set(['live', 'scheduled', 'stale', 'offline']);
  const trim = v => (v == null ? '' : String(v).trim());
  const isCoord = v => { const s = trim(v); return s !== '' && Number.isFinite(Number(s)); };

  function hydrateEndpoint(el, name, id, lat, lon) {
    if (!el || (!name && !id && !(isCoord(lat) && isCoord(lon)))) return;
    if (name) el.value = name;
    if (id) el.dataset.stopId = id;
    else delete el.dataset.stopId;
    if (isCoord(lat) && isCoord(lon)) {
      el.dataset.lat = trim(lat);
      el.dataset.lon = trim(lon);
    } else {
      delete el.dataset.lat;
      delete el.dataset.lon;
    }
  }

  Object.assign(globalThis.PlannerPageApp.prototype, {
    buildLiveTrackerUrl(leg) {
      if (!leg || typeof leg !== 'object') return '';
      const line = trim(leg.lineId) || trim(leg.lineCode);
      if (!line) return '';
      const parts = [`line=${encodeURIComponent(line)}`];
      const dir = trim(leg.direction);
      if (dir !== '') parts.push(`dir=${encodeURIComponent(dir)}`);
      const stopId = trim(leg.fromStop?.id ?? leg.fromStop?.code);
      if (stopId) parts.push(`stop=${encodeURIComponent(stopId)}`);
      return `/?${parts.join('&')}`;
    },

    buildPlannerUrl(selectIdx = this.activeItineraryIndex) {
      const originEl = document.getElementById('page-planner-origin');
      const destEl = document.getElementById('page-planner-dest');
      const pathname = (typeof window !== 'undefined' && window.location?.pathname) || '/plan';
      const pairs = [];
      const add = (k, v) => { const s = trim(v); if (s !== '') pairs.push(`${k}=${encodeURIComponent(s)}`); };

      add('from', originEl?.value);
      add('fromId', originEl?.dataset?.stopId);
      if (isCoord(originEl?.dataset?.lat) && isCoord(originEl?.dataset?.lon)) {
        add('fromLat', originEl.dataset.lat);
        add('fromLon', originEl.dataset.lon);
      }
      add('to', destEl?.value);
      add('toId', destEl?.dataset?.stopId);
      if (isCoord(destEl?.dataset?.lat) && isCoord(destEl?.dataset?.lon)) {
        add('toLat', destEl.dataset.lat);
        add('toLon', destEl.dataset.lon);
      }
      add('pref', PREFS.has(this.selectedPreference) ? this.selectedPreference : 'fastest');
      const mode = this.timeMode === 'future' ? 'future' : 'now';
      add('timeMode', mode);
      if (mode === 'future') {
        add('time', document.getElementById('plan-time-val')?.value);
        add('date', document.getElementById('plan-date-val')?.value);
      }
      add('walkSpeed', document.getElementById('plan-walking-speed')?.value);
      add('maxWalk', document.getElementById('plan-max-walk')?.value);
      const idx = parseInt(selectIdx, 10);
      pairs.push(`itin=${Number.isFinite(idx) && idx >= 0 ? idx : 0}`);
      return `${pathname}?${pairs.join('&')}`;
    },

    syncPlannerUrl(selectIdx = this.activeItineraryIndex) {
      if (!trim(document.getElementById('page-planner-origin')?.value) || !trim(document.getElementById('page-planner-dest')?.value)) return '';
      const nextUrl = this.buildPlannerUrl(selectIdx);
      window.history?.replaceState?.({}, '', nextUrl);
      return nextUrl;
    },

    hydrateFromUrl(search = window.location?.search || '') {
      const p = new URLSearchParams(search);
      const from = trim(p.get('from') || p.get('origin'));
      const to = trim(p.get('to') || p.get('dest') || p.get('destination'));
      const originInput = document.getElementById('page-planner-origin');
      const destInput = document.getElementById('page-planner-dest');

      hydrateEndpoint(originInput, from, trim(p.get('fromId') || p.get('originId')), p.get('fromLat'), p.get('fromLon'));
      hydrateEndpoint(destInput, to, trim(p.get('toId') || p.get('destId')), p.get('toLat'), p.get('toLon'));

      const pref = trim(p.get('pref') || p.get('preference'));
      if (PREFS.has(pref)) {
        this.selectedPreference = pref;
        document.querySelectorAll?.('.plan-pref-pill')?.forEach(el => {
          const on = el.dataset?.pref === pref;
          el.classList?.toggle?.('active', on);
          el.setAttribute?.('aria-pressed', on ? 'true' : 'false');
        });
      }

      const time = trim(p.get('time') || p.get('departureTime'));
      const date = trim(p.get('date') || p.get('departureDate'));
      const rawMode = trim(p.get('timeMode'));
      const mode = rawMode === 'future' || (!rawMode && (time || date)) ? 'future' : (rawMode === 'now' ? 'now' : null);
      if (mode) {
        this.timeMode = mode;
        document.querySelectorAll?.('.plan-time-tab')?.forEach(t => t.classList?.toggle?.('active', t.dataset?.timeMode === mode));
        const inputs = document.getElementById('planner-time-inputs');
        if (inputs) {
          inputs.style.display = mode === 'future' ? 'block' : 'none';
          inputs.classList?.toggle?.('u-hidden', mode !== 'future');
        }
      }

      const timeEl = document.getElementById('plan-time-val');
      if (time && timeEl) timeEl.value = time;
      const dateEl = document.getElementById('plan-date-val');
      if (date && dateEl) dateEl.value = date;

      const walkSpeed = trim(p.get('walkSpeed') || p.get('walkingSpeed'));
      const walkEl = document.getElementById('plan-walking-speed');
      if (walkSpeed && walkEl && Number.isFinite(Number(walkSpeed))) walkEl.value = walkSpeed;

      const maxWalk = trim(p.get('maxWalk') || p.get('maxWalkingDistance'));
      const maxWalkEl = document.getElementById('plan-max-walk');
      if (maxWalk && maxWalkEl && Number.isFinite(Number(maxWalk))) {
        maxWalkEl.value = String(Math.max(50, Math.min(5000, Math.round(Number(maxWalk)))));
      }

      const rawItin = parseInt(p.get('itin'), 10);
      const itinIdx = Number.isFinite(rawItin) && rawItin >= 0 ? rawItin : 0;
      if (from && to) this.runSearch(itinIdx);
      else if (from && typeof destInput?.focus === 'function') destInput.focus();
    },

    getFreshnessState(offlineOverride) {
      if (this.timeMode === 'future') return 'scheduled';
      if (offlineOverride !== undefined ? Boolean(offlineOverride) : this.isOffline()) return 'offline';
      return (this._pollStale || this.freshnessState === 'stale') ? 'stale' : 'live';
    },

    setFreshnessState(state) {
      const next = STATES.has(state) ? state : 'live';
      this.freshnessState = next;
      if (next === 'stale') this._pollStale = true;
      else if (next === 'live' || next === 'scheduled') this._pollStale = false;
      this.updateConnectivityStatus(next === 'offline');
      return next;
    },

    getResultsStatusLabel(offline = this.isOffline()) {
      const state = this.getFreshnessState(offline);
      if (state === 'scheduled') return offline ? this.t('plan.statusOfflineCached') : this.t('plan.statusScheduled');
      if (state === 'offline') return this.t('plan.statusOfflineCached');
      if (state === 'stale') return this.t('plan.statusStale', { time: this.fmtClock(this._lastPlanFetchAt) });
      return this.t('plan.statusUpdating');
    },

    getResultsUpdatedLabel(offline = this.isOffline()) {
      if (this.getFreshnessState(offline) !== 'offline') return '';
      if (!Number.isFinite(this._lastPlanFetchAt) || this._lastPlanFetchAt <= 0) return '';
      return this.t('plan.statusUpdatedAt', { time: this.fmtClock(this._lastPlanFetchAt) });
    },

    updateConnectivityStatus(offline = this.isOffline()) {
      if (offline) this.freshnessState = this.timeMode === 'future' ? 'scheduled' : 'offline';
      else if (this.timeMode === 'future') this.freshnessState = 'scheduled';
      else if (!this._pollStale) this.freshnessState = 'live';

      const state = this.getFreshnessState(offline);
      const isOffline = state === 'offline';
      const isStale = state === 'stale';

      const labelEl = document.querySelector?.('[data-planner-status-label]');
      if (labelEl) labelEl.textContent = this.getResultsStatusLabel(offline);

      const updatedEl = document.querySelector?.('[data-planner-status-updated]');
      if (updatedEl) {
        const text = this.getResultsUpdatedLabel(offline);
        updatedEl.textContent = text;
        updatedEl.hidden = !text;
      }

      const toggleClasses = el => {
        el.classList?.toggle?.('is-offline', isOffline);
        el.classList?.toggle?.('is-stale', isStale);
      };
      const dotEl = document.querySelector?.('[data-planner-status-dot]');
      if (dotEl) toggleClasses(dotEl);
      document.querySelectorAll?.('[data-planner-live-badge], [data-planner-live-dot]')?.forEach(toggleClasses);
    }
  });
})();
