/**
 * Shared vehicle provenance classifier for Arribo!.
 * Exposes pure classification helpers on window.VehicleProvenance so map
 * markers, popups, ARIA labels, telemetry cockpit, and fleet counters agree
 * on every backend positionSource and flag combination.
 */
(function (global) {
  'use strict';

  const PREDICTION_SOURCES = new Set([
    'stop_predictions',
    'girona_stop_predictions',
    'reus_stop_predictions',
    'tmb_stop_predictions',
    'moventis_lleida_predictions',
    'moventis_sarfa_predictions',
    'moventis_costa_predictions',
    'moventis_tcc_predictions',
    'moventis_sarbus_predictions',
    'moventis_valles_predictions',
    'metro_predictions',
    'tram_predictions'
  ]);

  const OPERATOR_GPS_SOURCES = new Set([
    'operator_gps',
    'sagales_gps_unofficial'
  ]);

  const RAIL_LIVE_SOURCES = new Set([
    'gtfsrt',
    'renfe_visor_unofficial'
  ]);

  const LIVE_GPS_SOURCES = new Set([
    'operator_gps',
    'sagales_gps_unofficial',
    'gtfsrt',
    'renfe_visor_unofficial',
    'siri'
  ]);

  function normalizeSource(vehicleOrSource) {
    if (!vehicleOrSource) return '';
    const raw = typeof vehicleOrSource === 'string'
      ? vehicleOrSource
      : vehicleOrSource.positionSource;
    return typeof raw === 'string' ? raw.trim().toLowerCase() : '';
  }

  function isPredictionSource(vehicleOrSource) {
    const src = normalizeSource(vehicleOrSource);
    if (!src) return false;
    return PREDICTION_SOURCES.has(src) || src.endsWith('_predictions');
  }

  function isExtrapolatedGps(vehicleOrSource) {
    return normalizeSource(vehicleOrSource) === 'gps_extrapolated';
  }

  function isOperatorGps(vehicleOrSource) {
    return OPERATOR_GPS_SOURCES.has(normalizeSource(vehicleOrSource));
  }

  function isLiveGpsSource(vehicleOrSource) {
    return LIVE_GPS_SOURCES.has(normalizeSource(vehicleOrSource));
  }

  function isGpsSource(vehicleOrSource) {
    return isLiveGpsSource(vehicleOrSource) || isExtrapolatedGps(vehicleOrSource);
  }

  function isTimetableGhost(vehicle) {
    if (!vehicle || typeof vehicle !== 'object') return false;
    if (vehicle.isGhostVehicle || vehicle.isTheoretical === true) return true;
    const vehId = vehicle.vehicleId ? String(vehicle.vehicleId) : '';
    if (vehId.startsWith('EST_') && vehicle.isTheoretical !== false && !isPredictionSource(vehicle) && !isGpsSource(vehicle)) {
      return true;
    }
    return false;
  }

  function isPredictionEstimated(vehicle) {
    if (!vehicle || typeof vehicle !== 'object') return false;
    return !isTimetableGhost(vehicle) && isPredictionSource(vehicle);
  }

  function isEstimated(vehicle) {
    if (!vehicle || typeof vehicle !== 'object') return false;
    if (isTimetableGhost(vehicle)) return false;
    return Boolean(vehicle.isEstimated) || isPredictionSource(vehicle) || isExtrapolatedGps(vehicle);
  }

  function isLiveGps(vehicle) {
    if (!vehicle || typeof vehicle !== 'object') return false;
    return Boolean(vehicle.isRealTime) && !isTimetableGhost(vehicle) && !isEstimated(vehicle);
  }

  function classify(vehicle, opts = {}) {
    if (!vehicle || typeof vehicle !== 'object') {
      return opts && opts.isGhost ? 'timetable_ghost' : (opts && opts.isEst ? 'dead_reckoning' : 'siri_gps');
    }
    const pred = isPredictionSource(vehicle);
    const extrap = isExtrapolatedGps(vehicle);
    const gps = isLiveGpsSource(vehicle);
    const ghost = isTimetableGhost(vehicle) || (Boolean(opts && opts.isGhost) && !pred && !extrap && !gps);
    if (ghost) return 'timetable_ghost';
    if (pred) return 'prediction_estimated';
    if (extrap) return 'gps_extrapolated';
    if (Boolean(vehicle.isEstimated) || Boolean(opts && opts.isEst)) return 'dead_reckoning';
    if (isOperatorGps(vehicle)) return 'operator_gps';
    if (RAIL_LIVE_SOURCES.has(normalizeSource(vehicle))) return 'rail_live';
    return 'siri_gps';
  }

  function classifyTrain(train) {
    const t = train && typeof train === 'object' ? train : {};
    const known = !(t.ageSec === null || t.ageSec === undefined);
    const stale = Boolean(t.stale);
    const estimated = isEstimated(t);
    let status = 'live';
    if (!known) status = 'unknown';
    else if (stale) status = 'stale';
    else if (estimated) status = 'estimated';
    return { known, stale, estimated, status };
  }

  global.VehicleProvenance = Object.freeze({
    PREDICTION_SOURCES: Object.freeze(Array.from(PREDICTION_SOURCES)),
    normalizeSource,
    isPredictionSource,
    isExtrapolatedGps,
    isOperatorGps,
    isLiveGpsSource,
    isGpsSource,
    isTimetableGhost,
    isPredictionEstimated,
    isEstimated,
    isLiveGps,
    classify,
    classifyTrain
  });
})(typeof window !== 'undefined' ? window : globalThis);
