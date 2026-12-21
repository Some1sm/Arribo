/* global PlannerPageApp */
/**
 * planner-polling.js — real-time refresh loop for the current result set.
 */

(() => {
  'use strict';
  Object.assign(globalThis.PlannerPageApp.prototype, {
  hasRealTimeItineraries(itineraries = this.currentItineraries) {
    if (!Array.isArray(itineraries) || itineraries.length === 0) return false;
    return itineraries.some(it => {
      if (!it) return false;
      if (it.isRealTime) return true;
      return Array.isArray(it.legs) && it.legs.some(leg => Boolean(leg && leg.isRealTime));
    });
  },

  computeItinerariesFingerprint(itineraries) {
    if (!Array.isArray(itineraries) || itineraries.length === 0) return '';
    return JSON.stringify(itineraries.map(it => ({
      id: it?.id ?? null,
      totalDurationMins: it?.totalDurationMins ?? null,
      arrivalAt: it?.arrivalAt ?? null,
      waitMinutes: it?.waitMinutes ?? null,
      isRealTime: Boolean(it?.isRealTime),
      nextDepartureMins: it?.nextDepartureMinutes ?? it?.nextDepartureMins ?? null,
      notices: Array.isArray(it?.notices)
        ? it.notices.map(n => (n && typeof n === 'object' ? [n.title ?? '', n.url ?? ''] : String(n ?? '')))
        : [],
      legs: Array.isArray(it?.legs)
        ? it.legs.map(leg => ({
            departureTime: leg?.departureTime ?? null,
            nextDepartureMins: leg?.nextDepartureMins ?? null,
            isRealTime: Boolean(leg?.isRealTime)
          }))
        : []
    })));
  },

  resetPollingState(now = Date.now()) {
    this._pollBackoffStep = 0;
    this._lastInteractionAt = now;
  },

  getPollDelayMs() {
    if (!this.hasRealTimeItineraries()) {
      return PlannerPageApp.POLL_TIMETABLE_DELAY_MS;
    }
    const delays = PlannerPageApp.POLL_REALTIME_DELAYS_MS;
    const step = Math.max(0, Math.min(this._pollBackoffStep || 0, delays.length - 1));
    return delays[step];
  },

  handleVisibilityChange() {
    if (document.hidden) {
      this.stopPolling();
      return;
    }
    if (!this.lastSearchUrl || this.currentItineraries.length === 0 || this.timeMode === 'future' || this.isOffline()) {
      return;
    }
    this.stopPolling();
    const now = Date.now();
    const wasIdleStopped = typeof this._lastInteractionAt === 'number'
      && (now - this._lastInteractionAt) >= PlannerPageApp.POLL_IDLE_CAP_MS;
    if (wasIdleStopped) {
      this.resetPollingState(now);
    }
    const elapsedSinceFetch = typeof this._lastPlanFetchAt === 'number'
      ? Math.max(0, now - this._lastPlanFetchAt)
      : Infinity;
    if (elapsedSinceFetch >= PlannerPageApp.POLL_RESUME_COOLDOWN_MS) {
      this._lastInteractionAt = now;
      this.refreshLiveDepartures();
    } else {
      const remaining = Math.max(0, this.getPollDelayMs() - elapsedSinceFetch);
      this.startPolling(remaining);
    }
  },

  startPolling(overrideDelayMs = null) {
    if (this.pollTimer) {
      clearTimeout(this.pollTimer);
      this.pollTimer = null;
    }
    if (this.timeMode === 'future' || this.isOffline() || document.hidden || !this.lastSearchUrl || this.currentItineraries.length === 0) {
      return;
    }
    const now = Date.now();
    if (typeof this._lastInteractionAt !== 'number') {
      this._lastInteractionAt = now;
    }
    const idleElapsed = now - this._lastInteractionAt;
    const delay = typeof overrideDelayMs === 'number' ? Math.max(0, overrideDelayMs) : this.getPollDelayMs();
    if (idleElapsed >= PlannerPageApp.POLL_IDLE_CAP_MS || idleElapsed + delay >= PlannerPageApp.POLL_IDLE_CAP_MS) {
      return;
    }
    this.pollTimer = setTimeout(() => {
      this.pollTimer = null;
      if (document.hidden) return;
      if (typeof this._lastInteractionAt === 'number' && (Date.now() - this._lastInteractionAt) >= PlannerPageApp.POLL_IDLE_CAP_MS) {
        return;
      }
      this.refreshLiveDepartures();
    }, delay);
  },

  stopPolling() {
    if (this.pollTimer) {
      clearTimeout(this.pollTimer);
      this.pollTimer = null;
    }
    this._pollReq?.cancel();
  },

  async refreshLiveDepartures() {
    if (this._pollInFlight || !this.lastSearchUrl || this.currentItineraries.length === 0 || this.timeMode === 'future' || this.isOffline()) return;
    this._pollInFlight = true;
    const generation = this.searchGeneration;
    const selectedId = this.currentItineraries[this.activeItineraryIndex]?.id;
    const maxStep = PlannerPageApp.POLL_REALTIME_DELAYS_MS.length - 1;
    if (!this._pollReq) this._pollReq = new window.TransitRequest();
    let succeeded = false;
    try {
      const data = await this._pollReq.json(this.lastSearchUrl, { timeoutMs: 10000 });
      if (generation !== this.searchGeneration) return;
      if (!data.success || !Array.isArray(data.itineraries) || data.itineraries.length === 0) {
        this.setFreshnessState?.(this.isOffline() ? 'offline' : 'stale');
        return;
      }

      this._lastPlanFetchAt = Date.now();
      succeeded = true;
      this.setFreshnessState?.('live');
      window.ArriboConnectivity?.markOnline?.();
      this.updateConnectivityStatus?.(false);
      const selected = data.itineraries.findIndex(it => it.id === selectedId);
      const connectionLost = Boolean(selectedId && selected < 0);
      const nextFingerprint = this.computeItinerariesFingerprint(data.itineraries);
      const prevFingerprint = this._lastRenderedFingerprint ?? this.computeItinerariesFingerprint(this.currentItineraries);
      const unchanged = Boolean(nextFingerprint && nextFingerprint === prevFingerprint);

      this.activeItineraryIndex = Math.max(0, selected);
      this.currentItineraries = data.itineraries;
      this.lastOriginStop = data.originStop || this.lastOriginStop;
      this.lastDestStop = data.destStop || this.lastDestStop;

      if (unchanged && !connectionLost) {
        this._pollBackoffStep = Math.min((this._pollBackoffStep || 0) + 1, maxStep);
        return;
      }

      this._pollBackoffStep = 0;
      if (connectionLost) {
        this.closeGuidedNavigation();
      }

      // Re-render itinerary cards with fresh real-time/scheduled data
      this.renderItineraries(this.currentItineraries, this.lastOriginStop, this.lastDestStop);
      if (connectionLost) {
        const resultsEl = document.getElementById('page-planner-results');
        if (resultsEl) {
          const notice = document.createElement('div');
          notice.className = 'plan-refresh-notice';
          notice.setAttribute('role', 'status');
          notice.textContent = this.t('plan.connectionLostAlert');
          resultsEl.prepend(notice);
        }
      }

      // Preserve active card without re-fitting map bounds
      this.selectItinerary(this.activeItineraryIndex, false);
    } catch (err) {
      if (err?.name !== 'AbortError' && generation === this.searchGeneration) {
        this.setFreshnessState?.(this.isOffline() ? 'offline' : 'stale');
      }
    } finally {
      this._pollInFlight = false;
      if (generation === this.searchGeneration) {
        if (!succeeded) {
          this._pollBackoffStep = Math.min((this._pollBackoffStep || 0) + 1, maxStep);
        }
        if (!document.hidden) {
          this.startPolling();
        }
      }
    }
  }
  });
})();
