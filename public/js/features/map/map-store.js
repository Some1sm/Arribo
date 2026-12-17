// Explicit state store and app-callback registry for TransitMap.

import { createScreenStore } from '../../shared/screenStore.js';

const mapHandlers = {
  shareLiveBus: null,
  inspectStop: null,
  switchLine: null,
  openLineFromNetwork: null,
  isPlannerScreen: false
};

export function registerMapHandlers(handlers = {}) {
  Object.assign(mapHandlers, handlers);
}

export function getMapHandlers() {
  return mapHandlers;
}

export const MAP_STATE_KEYS = [
  'containerId',
  'map',
  'stopMarkers',
  'secondaryStopMarkers',
  'directionalArrowMarkers',
  'busMarkersMap',
  'routePolyline',
  'secondaryRoutePolyline',
  'vehicleTrailPolyline',
  'activePolylineCoords',
  'tileLayer',
  'renderer',
  'resizeObserver',
  'trafficLayerGroup',
  'itineraryLayerGroup',
  'isTrafficEnabled',
  'isItineraryMode',
  'currentTheme',
  'currentLineId',
  'selectedVehicleId',
  'lastStopsFingerprint',
  'userLocationMarker',
  'userLocationAccuracyCircle',
  '_lastLocHintState',
  '_lastGeometryInfo',
  '_lastItinerary',
  '_itineraryBadgeMarkers',
  '_itinStopPopupSeq',
  '_hasFittedInitialBounds',
  '_fitBoundsTimer',
  '_lastAnimSec',
  '_onLang'
];

export function createMapStore(overrides = {}) {
  const defaultTheme = (typeof document !== 'undefined' && document.documentElement?.getAttribute?.('data-theme')) || 'dark';
  return createScreenStore({
    containerId: '',
    map: null,
    stopMarkers: [],
    secondaryStopMarkers: [],
    directionalArrowMarkers: [],
    busMarkersMap: new Map(),
    routePolyline: null,
    secondaryRoutePolyline: null,
    vehicleTrailPolyline: null,
    activePolylineCoords: [],
    tileLayer: null,
    renderer: null,
    resizeObserver: null,
    trafficLayerGroup: null,
    itineraryLayerGroup: null,
    isTrafficEnabled: false,
    isItineraryMode: false,
    currentTheme: defaultTheme,
    currentLineId: null,
    selectedVehicleId: null,
    lastStopsFingerprint: null,
    userLocationMarker: null,
    userLocationAccuracyCircle: null,
    _lastLocHintState: null,
    _lastGeometryInfo: null,
    _lastItinerary: null,
    _itineraryBadgeMarkers: [],
    _itinStopPopupSeq: 0,
    _hasFittedInitialBounds: false,
    _fitBoundsTimer: null,
    _lastAnimSec: null,
    _onLang: null,
    ...overrides
  });
}
