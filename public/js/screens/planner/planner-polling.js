/**
 * planner-polling.js — real-time refresh loop controller for the current result set.
 */
import { ArriboConnectivity } from '../../shared/pwa.js';
import {
  POLL_REALTIME_DELAYS_MS,
  POLL_TIMETABLE_DELAY_MS,
  POLL_IDLE_CAP_MS,
  POLL_RESUME_COOLDOWN_MS
} from './planner-store.js';

export class PlannerPollingController {
  constructor({ app, store }) {
    this.app = app;
    this.store = store;
  }

  hasRealTimeItineraries(itineraries = this.store.get('currentItineraries')) {
    if (!Array.isArray(itineraries) || itineraries.length === 0) return false;
    return itineraries.some(it => {
      if (!it) return false;
      if (it.isRealTime) return true;
      return Array.isArray(it.legs) && it.legs.some(leg => Boolean(leg && leg.isRealTime));
    });
  }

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
  }

  resetPollingState(now = Date.now()) {
    this.store.patch({
      _pollBackoffStep: 0,
      _lastInteractionAt: now
    });
  }

  getPollDelayMs() {
    if (!this.hasRealTimeItineraries()) {
      return POLL_TIMETABLE_DELAY_MS;
    }
    const step = Math.max(0, Math.min(this.store.get('_pollBackoffStep') || 0, POLL_REALTIME_DELAYS_MS.length - 1));
    return POLL_REALTIME_DELAYS_MS[step];
  }

  handleVisibilityChange() {
    if (document.hidden) {
      this.stopPolling();
      return;
    }
    if (!this.store.get('lastSearchUrl') || this.store.get('currentItineraries').length === 0 || this.store.get('timeMode') === 'future' || this.app.isOffline()) {
      return;
    }
    this.stopPolling();
    const now = Date.now();
    const lastInteractionAt = this.store.get('_lastInteractionAt');
    const wasIdleStopped = typeof lastInteractionAt === 'number'
      && (now - lastInteractionAt) >= POLL_IDLE_CAP_MS;
    if (wasIdleStopped) {
      this.resetPollingState(now);
    }
    const lastFetchAt = this.store.get('_lastPlanFetchAt');
    const elapsedSinceFetch = typeof lastFetchAt === 'number'
      ? Math.max(0, now - lastFetchAt)
      : Infinity;
    if (elapsedSinceFetch >= POLL_RESUME_COOLDOWN_MS) {
      this.store.set('_lastInteractionAt', now);
      this.refreshLiveDepartures();
    } else {
      const remaining = Math.max(0, this.getPollDelayMs() - elapsedSinceFetch);
      this.startPolling(remaining);
    }
  }

  startPolling(overrideDelayMs = null) {
    this.stopPolling();
    if (this.store.get('timeMode') === 'future' || this.app.isOffline() || document.hidden || !this.store.get('lastSearchUrl') || this.store.get('currentItineraries').length === 0) {
      return;
    }
    const now = Date.now();
    if (typeof this.store.get('_lastInteractionAt') !== 'number') {
      this.store.set('_lastInteractionAt', now);
    }
    const idleElapsed = now - this.store.get('_lastInteractionAt');
    const delay = typeof overrideDelayMs === 'number' ? Math.max(0, overrideDelayMs) : this.getPollDelayMs();
    if (idleElapsed >= POLL_IDLE_CAP_MS || idleElapsed + delay >= POLL_IDLE_CAP_MS) {
      return;
    }
    const timer = setTimeout(() => {
      this.store.set('pollTimer', null);
      if (document.hidden) return;
      const lastInt = this.store.get('_lastInteractionAt');
      if (typeof lastInt === 'number' && (Date.now() - lastInt) >= POLL_IDLE_CAP_MS) {
        return;
      }
      this.refreshLiveDepartures();
    }, delay);
    this.store.set('pollTimer', timer);
  }

  stopPolling() {
    const timer = this.store.get('pollTimer');
    if (timer) {
      clearTimeout(timer);
      this.store.set('pollTimer', null);
    }
  }

  async refreshLiveDepartures() {
    const store = this.store;
    const app = this.app;
    if (store.get('_pollInFlight') || !store.get('lastSearchUrl') || store.get('currentItineraries').length === 0 || store.get('timeMode') === 'future' || app.isOffline()) return;
    store.set('_pollInFlight', true);
    const generation = store.get('searchGeneration');
    const selectedId = store.get('currentItineraries')[store.get('activeItineraryIndex')]?.id;
    const maxStep = POLL_REALTIME_DELAYS_MS.length - 1;
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 10000);
    let succeeded = false;
    try {
      const res = await fetch(store.get('lastSearchUrl'), { signal: controller.signal });
      if (!res.ok) return;
      const data = await res.json();
      if (generation !== store.get('searchGeneration')) return;
      store.set('_lastPlanFetchAt', Date.now());
      if (!data.success || !Array.isArray(data.itineraries) || data.itineraries.length === 0) return;

      succeeded = true;
      ArriboConnectivity?.markOnline?.();
      app.updateConnectivityStatus?.(false);
      const selected = data.itineraries.findIndex(it => it.id === selectedId);
      const connectionLost = Boolean(selectedId && selected < 0);
      const nextFingerprint = this.computeItinerariesFingerprint(data.itineraries);
      const prevFingerprint = store.get('_lastRenderedFingerprint') ?? this.computeItinerariesFingerprint(store.get('currentItineraries'));
      const unchanged = Boolean(nextFingerprint && nextFingerprint === prevFingerprint);

      store.patch({
        activeItineraryIndex: Math.max(0, selected),
        currentItineraries: data.itineraries,
        lastOriginStop: data.originStop || store.get('lastOriginStop'),
        lastDestStop: data.destStop || store.get('lastDestStop')
      });

      if (unchanged && !connectionLost) {
        store.set('_pollBackoffStep', Math.min((store.get('_pollBackoffStep') || 0) + 1, maxStep));
        return;
      }

      store.set('_pollBackoffStep', 0);
      if (connectionLost) {
        app.closeGuidedNavigation();
      }

      app.renderItineraries(store.get('currentItineraries'), store.get('lastOriginStop'), store.get('lastDestStop'));
      if (connectionLost) {
        const resultsEl = document.getElementById('page-planner-results');
        if (resultsEl) {
          const notice = document.createElement('div');
          notice.className = 'plan-refresh-notice';
          notice.setAttribute('role', 'status');
          notice.textContent = app.t('plan.connectionLostAlert');
          resultsEl.prepend(notice);
        }
      }

      app.selectItinerary(store.get('activeItineraryIndex'), false);
    } catch {} finally {
      clearTimeout(timer);
      store.set('_pollInFlight', false);
      if (generation === store.get('searchGeneration')) {
        if (!succeeded) {
          store.set('_pollBackoffStep', Math.min((store.get('_pollBackoffStep') || 0) + 1, maxStep));
        }
        if (!document.hidden) {
          this.startPolling();
        }
      }
    }
  }
}
