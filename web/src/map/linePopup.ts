/**
 * The card of a vehicle of the open line. Kept small on purpose: the shared popup markup of both
 * maps (./popup.ts) replaces `vehiclePopupHtml` when the two are merged.
 */
import type { Vehicle } from '../shared/api/line';
import { contrastInk, isHexColor } from '../shared/colors';
import { t } from '../shared/i18n/runtime';
import { esc } from '../shared/text';
import { isTimetableOnly } from './vehicleMarkers';

export interface VehiclePopupContext {
  isGhost: boolean;
  isEst: boolean;
  isSecDir: boolean;
  busColor: string;
  lineCode: string;
  snapped: { lat: number; lon: number };
  bearingAngle: number;
}

export function vehiclePopupHtml(vehicle: Vehicle, context: VehiclePopupContext): string {
  const ghost = context.isGhost && isTimetableOnly(vehicle) && vehicle.positionSource !== 'stop_predictions';
  const code = String(vehicle.lineCode || vehicle.lineId || context.lineCode || '');
  const id = String(vehicle.vehicleRef || vehicle.vehicleId || '');
  const color = isHexColor(context.busColor) ? context.busColor : '';
  const pill = code
    ? `<span class="map-popup-line-pill"${color ? ` style="background:${color}; color:${contrastInk(color)};"` : ''}>${esc(code)}</span>`
    : '';
  const status = ghost ? t('map.popup.noGpsBadge') : context.isEst ? t('map.popup.statusEstimated') : t('map.popup.statusLive');
  const look = ghost ? 'ghost' : context.isEst ? 'estimated' : 'live';
  const subtitle = context.isSecDir
    ? t('map.popup.oppositeDir')
    : vehicle.destination ? t('map.popup.destPrefix', { dest: vehicle.destination }) : t('map.popup.inService');
  const notice = ghost
    ? `<div class="map-popup-ghost-notice is-open"><span class="ghost-icon">⚡</span><span>${t('map.popup.ghostNotice', { dep: vehicle.departureTime ? t('map.popup.ghostDep', { time: esc(vehicle.departureTime) }) : '' })}</span></div>`
    : vehicle.isHeldPosition
      ? `<div class="map-popup-offroute-notice"><span class="ghost-icon">⚠️</span><span>${t('map.popup.heldNotice')}</span></div>`
      : '';
  const share = vehicle.vehicleId
    ? `<div class="map-popup-actions"><button type="button" class="map-popup-btn-share" data-share-vehicle="${esc(vehicle.vehicleId)}" data-share-line="${esc(code)}"><span>${esc(t('map.popup.shareBus'))}</span></button></div>`
    : '';
  return `<div class="map-popup-card"><div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-title-text"><div class="map-popup-title">${pill}<span class="map-popup-bus-id">Bus ${id ? `#${esc(id)}` : ''}</span></div><div class="map-popup-subtitle">${esc(subtitle)}</div></div></div><div class="map-popup-header-status"><span class="map-popup-status-badge ${look}"><span class="status-pulse-dot"></span><span>${esc(status)}</span></span></div></div>${notice}${share}</div>`;
}
