/**
 * Explicit state store for the Planner screen (PlannerPageApp).
 */
import { createScreenStore } from '../../shared/screenStore.js';

export const POLL_REALTIME_DELAYS_MS = [30000, 60000, 120000];
export const POLL_TIMETABLE_DELAY_MS = 120000;
export const POLL_IDLE_CAP_MS = 15 * 60 * 1000;
export const POLL_RESUME_COOLDOWN_MS = 30000;

export function getInitialPlannerState() {
  return {
    mapController: null,
    currentItineraries: [],
    activeItineraryIndex: 0,
    selectedPreference: 'fastest',
    timeMode: 'now',
    guideSteps: [],
    currentGuideStepIdx: 0,
    currentGuideItinerary: null,
    searchAbortController: null,
    searchGeneration: 0,
    pollTimer: null,
    _pollBackoffStep: 0,
    _pollInFlight: false,
    _lastPlanFetchAt: null,
    _lastInteractionAt: null,
    _lastRenderedFingerprint: null,
    lastSearchUrl: null,
    lastOriginStop: null,
    lastDestStop: null,
    lastResultView: null,
    currentSheetState: 'split',
    mapPickMode: null,
    mapPickMarkers: { origin: null, dest: null },
    journeyControls: null,
    _gpsAbortController: null
  };
}

export const PLANNER_STATE_KEYS = Object.keys(getInitialPlannerState());

export function createPlannerStore() {
  return createScreenStore(getInitialPlannerState());
}
