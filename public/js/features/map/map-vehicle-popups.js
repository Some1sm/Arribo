// Bus popup HTML template and delay/ghost helpers for TransitMap.

import {
  escHtml,
  mapT,
  CANONICAL_BUS_ICON_INNER_SVG,
  MAP_POPUP_SVGS
} from './map-helpers.js';
import { buildTrainPopupHtml } from './network-popups.js';

export const isTimetableGhost = b => Boolean(
  b && (b.isGhostVehicle || b.isTheoretical ||
    (b.vehicleId && String(b.vehicleId).startsWith('EST_') && b.positionSource !== 'stop_predictions' && b.positionSource !== 'gps_extrapolated'))
);

export const resolveBusMode = bus => bus.mode || (bus.positionSource === 'gtfsrt' ? 'rail' : (bus.positionSource === 'metro_predictions' ? 'metro' : 'bus'));

function popupMetricTile(title, iconSvg, label, valHtml, valClass = '', extraHtml = '', tileClass = '') {
  return `<div class="map-popup-metric-tile${tileClass ? ` ${tileClass}` : ''}" title="${escHtml(title)}"><div class="map-popup-metric-header">${iconSvg}<span>${label}</span></div><div class="map-popup-metric-val${valClass ? ` ${valClass}` : ''}">${valHtml}</div>${extraHtml}</div>`;
}

function popupShareButton(vehicleId, lineBadge, shareBusLabel) {
  return `<button type="button" class="map-popup-btn-share" data-share-vehicle="${escHtml(vehicleId)}"${lineBadge ? ` data-share-line="${escHtml(lineBadge)}"` : ''}>${MAP_POPUP_SVGS.share}<span>${shareBusLabel}</span></button>`;
}

function popupHeaderHtml({ iconCls, iconStyle, iconHtml, linePill, busDisplayId, subtitle, subtitleTitle, statusCls, statusBadgeText, statusTitle }) {
  const statusEl = statusCls === 'ghost'
    ? `<button type="button" class="map-popup-status-badge ghost is-toggle" data-toggle-ghost-notice="1" aria-expanded="false"${statusTitle ? ` title="${escHtml(statusTitle)}"` : ''}><span class="status-pulse-dot"></span><span>${escHtml(statusBadgeText)}</span></button>`
    : `<span class="map-popup-status-badge ${statusCls}"><span class="status-pulse-dot"></span><span>${escHtml(statusBadgeText)}</span></span>`;
  return `<div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon ${iconCls}"${iconStyle ? ` style="${iconStyle}"` : ''}>${iconHtml}</div><div class="map-popup-title-text"><div class="map-popup-title">${linePill}<span class="map-popup-bus-id">Bus ${busDisplayId ? `#${escHtml(busDisplayId)}` : ''}</span></div><div class="map-popup-subtitle" title="${escHtml(subtitleTitle)}">${subtitle}</div></div></div><div class="map-popup-header-status">${statusEl}</div></div>`;
}

let ghostNoticeBound = false;

export function bindGhostNoticeToggle() {
  if (typeof document === 'undefined' || ghostNoticeBound) return;
  ghostNoticeBound = true;
  document.addEventListener('click', (ev) => {
    const btn = ev.target?.closest?.('[data-toggle-ghost-notice]');
    if (!btn) return;
    const card = btn.closest('.map-popup-card');
    const notice = card?.querySelector('.map-popup-ghost-notice');
    if (!notice) return;
    const open = !notice.classList.contains('is-open');
    notice.classList.toggle('is-open', open);
    btn.setAttribute('aria-expanded', String(open));
  });
}

export function resolveBusDelay(bus, isGhost) {
  let delayClass = 'on-time';
  let delayBadgeText = bus.delayFormatted || mapT('map.popup.onTime', null, 'Puntual');
  const hasDelayValue = (bus.delayMins !== undefined && bus.delayMins !== null) || (bus.delayMinutes !== undefined && bus.delayMinutes !== null);
  const dMins = Number(bus.delayMins !== undefined && bus.delayMins !== null ? bus.delayMins : (bus.delayMinutes !== undefined && bus.delayMinutes !== null ? bus.delayMinutes : 0));
  const isSpecial = Boolean(bus.isSpecialService);

  if (isSpecial) {
    delayClass = 'layover';
    delayBadgeText = mapT('map.popup.specialService', null, 'Servei especial');
  } else if (isGhost) {
    delayClass = 'ghost';
    delayBadgeText = mapT('map.popup.scheduledStatus', null, 'Horari teòric');
  } else if (bus.isTerminalLayover || bus.delayStatus === 'regulating') {
    delayClass = 'layover';
    delayBadgeText = mapT('map.popup.regulating', null, 'Regulant');
  } else if (bus.delayStatus === 'unknown' || !hasDelayValue) {
    delayClass = 'unknown';
    delayBadgeText = mapT('trainPopup.noDelay', null, 'Sense dada de retard');
  } else if (bus.delayStatus === 'delayed' || (bus.delayStatus !== 'on_time' && dMins >= 2)) {
    delayClass = dMins >= 5 ? 'critical' : 'delayed';
    delayBadgeText = mapT('map.popup.delayLate', { n: dMins }, `+${dMins} min retard`);
  } else if (bus.delayStatus === 'early' || dMins <= -1) {
    delayClass = 'early';
    delayBadgeText = mapT('map.popup.delayEarly', { n: dMins }, `${dMins} min avançat`);
  } else if (String(delayBadgeText).toLowerCase().includes('puntual')) {
    delayClass = 'on-time';
    delayBadgeText = mapT('map.popup.onTime', null, 'Puntual');
  }
  return { delayClass, delayBadgeText, isSpecial };
}

/** Builds the bus popup card shared by the single-line map and the network map. */
export function buildBusPopupHtml(bus, ctx = {}) {
  if (bus && bus.positionSource === 'gtfsrt') {
    return buildTrainPopupHtml(bus, { name: bus.agency, attribution: bus.attribution });
  }
  const isPredEst = bus && (bus.positionSource === 'stop_predictions' || bus.positionSource === 'gps_extrapolated');
  const isGhost = Boolean(ctx.isGhost) && !isPredEst;
  const isEst = Boolean(ctx.isEst);
  const isSecDir = Boolean(ctx.isSecDir);
  const busColor = ctx.busColor;
  const snapped = ctx.snapped || { lat: Number(bus.lat), lon: Number(bus.lon) };
  const bearingAngle = Math.round(Number(ctx.bearingAngle) || 0);

  const compassDirs = ['N', 'NE', 'E', 'SE', 'S', 'SW', 'W', 'NW'];
  const compassLabel = bus.compass?.label || (Number.isFinite(bearingAngle) ? compassDirs[Math.round(((bearingAngle % 360) + 360) % 360 / 45) % 8] : 'N/A');
  const coordsText = `${snapped.lat.toFixed(5)}°, ${snapped.lon.toFixed(5)}°`;
  const lineBadge = bus.lineCode || bus.lineId || ctx.lineCode || '';
  const busDisplayId = bus.vehicleRef || bus.vehicleId || '';
  const fromStop = bus.fromStop ? escHtml(bus.fromStop) : '';
  const toStop = bus.toStop ? escHtml(bus.toStop) : (bus.destination ? escHtml(bus.destination) : '');
  const hasProgress = bus.totalProgress !== undefined && bus.totalProgress !== null && Number.isFinite(Number(bus.totalProgress));
  const progressNum = hasProgress ? Math.max(0, Math.min(100, Math.round(Number(bus.totalProgress)))) : 0;

  const hasMeasuredSpeed = bus.speedKmh !== undefined && bus.speedKmh !== null && Number.isFinite(Number(bus.speedKmh));
  let speedValue;
  if (isGhost) speedValue = mapT('map.popup.speedTimetable', null, '— (Horari teòric)');
  else if (isEst && !hasMeasuredSpeed) speedValue = mapT('map.popup.speedEst', null, '— (Estimat)');
  else if (hasMeasuredSpeed) speedValue = `${Math.round(Number(bus.speedKmh))} km/h`;
  else if (bus.isTerminalLayover) speedValue = mapT('map.popup.speedStopped', null, '0 km/h (Aturat)');
  else speedValue = mapT('map.popup.speedNoData', null, '— (Sense dada)');

  const { delayClass, delayBadgeText, isSpecial } = resolveBusDelay(bus, isGhost);
  const hasChips = Boolean(bus.isAccessible || bus.isElectric || bus.isHybrid || bus.propulsion || bus.modelName || bus.tripStartTime || bus.departureTime);
  const noGpsBadgeText = mapT('map.popup.noGpsBadge', null, '⚡ Sense GPS');
  const speedLabel = escHtml(mapT('map.popup.speedLabel', null, 'Velocitat'));
  const statusLabel = escHtml(mapT('map.popup.statusLabel', null, 'Estat'));
  const shareBusLabel = escHtml(mapT('map.popup.shareBus', null, "Compartir seguiment d'aquest bus"));
  const linePill = lineBadge ? `<span class="map-popup-line-pill" style="background:${busColor || (bus.isTerminalLayover ? '#3b82f6' : 'var(--c10-primary)')};">${escHtml(lineBadge)}</span>` : '';

  if (bus.isTerminalLayover) {
    const layoverSubtitle = mapT('map.popup.layoverTitle', null, 'Capçalera / Regulació');
    const layoverDepHtml = bus.departureTime ? mapT('map.popup.layoverGhostDep', { time: escHtml(bus.departureTime) }) : '';
    const regText = mapT('map.popup.regulatingSchedule', null, 'Regulant horari');
    const layoverGhostText = isGhost ? String(mapT('map.popup.layoverGhostNotice', { dep: layoverDepHtml })).replace(/<[^>]+>/g, '') : '';
    return `<div class="map-popup-card">${popupHeaderHtml({
      iconCls: isGhost ? 'ghost' : 'layover',
      iconHtml: `<span>${isGhost ? '⚡' : '🅿️'}</span>`,
      linePill,
      busDisplayId,
      subtitle: escHtml(layoverSubtitle),
      subtitleTitle: layoverSubtitle,
      statusCls: isGhost ? 'ghost' : 'layover',
      statusBadgeText: isGhost ? noGpsBadgeText : mapT('map.popup.stoppedBadge', null, 'Aturat'),
      statusTitle: layoverGhostText
    })}${isGhost ? `<div class="map-popup-ghost-notice"><span class="ghost-icon">⚡</span><span>${mapT('map.popup.layoverGhostNotice', { dep: layoverDepHtml })}</span></div>` : ''}<div class="map-popup-route-ribbon"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot"></span><span class="map-popup-stop-name">${((bus.totalProgress >= 90 && bus.toStop) ? toStop : fromStop) || escHtml(mapT('map.popup.terminusFallback', null, 'Capçalera de Línia'))}</span></div><div class="map-popup-route-badge-layover">${bus.departureTime ? escHtml(mapT('map.popup.departureTime', { time: bus.departureTime })) : escHtml(mapT('map.popup.servicePause', null, 'Pausa de servei'))}</div></div><div class="map-popup-metrics-grid">${popupMetricTile(mapT('map.popup.speedTitle', { val: '0 km/h' }), MAP_POPUP_SVGS.speed, speedLabel, '<span>0 km/h</span>', '', '', 'nerd-only')}${popupMetricTile(mapT('map.popup.statusTitle', { val: regText }), MAP_POPUP_SVGS.clock, statusLabel, `<span>${escHtml(regText)}</span>`, 'layover')}</div><div class="map-popup-coords-footer nerd-only"><div class="coords-item nerd-only"><span class="radar-dot"></span><span>${coordsText}</span></div><span class="source-tag">${escHtml(mapT('map.popup.terminusTag', null, 'Capçalera'))}</span></div><div class="map-popup-actions">${popupShareButton(bus.vehicleId, lineBadge, shareBusLabel)}</div></div>`;
  }

  const ghostDepHtml = bus.departureTime ? mapT('map.popup.ghostDep', { time: escHtml(bus.departureTime) }) : '';
  const statusValSubtitle = isSpecial
    ? (bus.destination ? mapT('map.popup.specialServiceTo', { dest: escHtml(bus.destination) }, `Servei especial · ${escHtml(bus.destination)}`) : mapT('map.popup.specialService', null, 'Servei especial'))
    : (isSecDir ? mapT('map.popup.oppositeDir', null, 'Sentit contrari') : (bus.destination ? mapT('map.popup.destPrefix', { dest: escHtml(bus.destination) }, `Dest: ${escHtml(bus.destination)}`) : mapT('map.popup.inService', null, 'En servei')));
  const statusBadgeText = isGhost ? noGpsBadgeText : (isEst ? mapT('map.popup.statusEstimated', null, 'Estimació') : mapT('map.popup.statusLive', null, 'En directe'));
  const sourceTagText = isGhost
    ? ''
    : (bus.positionSource === 'stop_predictions' ? mapT('map.popup.sourceStopPreds', null, 'Posició estimada (previsions)')
      : ((isEst || bus.positionSource === 'gps_extrapolated') ? mapT('map.popup.sourceDeadReckoning', null, 'Estimació per estima (GPS perdut)')
        : (bus.positionSource === 'operator_gps' ? mapT('map.popup.sourceAmbGps', null, 'GPS en directe (AMB)') : mapT('map.popup.sourceLiveGps', null, 'GPS Directe (SIRI)'))));
  const ribbonHtml = (fromStop && toStop)
    ? `<div class="map-popup-route-ribbon"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot"></span><span class="map-popup-stop-name" title="${fromStop}">${fromStop}</span></div><div class="map-popup-route-connector">${MAP_POPUP_SVGS.arrowRight}</div><div class="map-popup-route-stop to"><span class="map-popup-stop-dot dest" style="background:${busColor || 'var(--c10-primary-light)'}; box-shadow:0 0 6px ${busColor || 'var(--c10-primary-light)'};"></span><span class="map-popup-stop-name" title="${toStop}">${toStop}</span></div></div>`
    : (toStop || fromStop ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest" style="background:${busColor || 'var(--c10-primary-light)'};"></span><span class="map-popup-stop-name">${toStop || fromStop}</span></div></div>` : '');
  const propulsionChip = bus.isElectric
    ? `<span class="map-popup-chip electric nerd-only"><span class="chip-icon">⚡</span> ${escHtml(mapT('map.popup.chipElectric', null, '100% Elèctric'))}</span>`
    : (bus.isHybrid
      ? `<span class="map-popup-chip hybrid nerd-only"><span class="chip-icon">🌱</span> ${escHtml(mapT('map.popup.chipHybrid', null, 'Híbrid Eco'))}</span>`
      : (bus.propulsion ? `<span class="map-popup-chip propulsion nerd-only"><span class="chip-icon">${CANONICAL_BUS_ICON_INNER_SVG}</span> ${escHtml(bus.propulsion)}</span>` : ''));

  const ghostNoticePlain = isGhost ? String(mapT('map.popup.ghostNotice', { dep: ghostDepHtml })).replace(/<[^>]+>/g, '') : '';
  return `<div class="map-popup-card">${popupHeaderHtml({
    iconCls: isGhost ? 'ghost' : '',
    iconStyle: `border-color:${isGhost ? 'rgba(245, 158, 11, 0.5)' : (busColor ? busColor + '66' : 'rgba(14, 165, 233, 0.3)')}; color:${isGhost ? '#fbbf24' : (busColor || '#38bdf8')};`,
    iconHtml: MAP_POPUP_SVGS.bus18,
    linePill,
    busDisplayId,
    subtitle: statusValSubtitle,
    subtitleTitle: bus.destination || '',
    statusCls: isGhost ? 'ghost' : (isEst ? 'estimated' : 'live'),
    statusBadgeText,
    statusTitle: ghostNoticePlain
  })}${isGhost ? `<div class="map-popup-ghost-notice"><span class="ghost-icon">⚡</span><span>${mapT('map.popup.ghostNotice', { dep: ghostDepHtml })}</span></div>` : ''}${bus.offRoute ? `<div class="map-popup-offroute-notice"><span class="ghost-icon">↯</span><span>${mapT('map.popup.offRouteNotice', { m: Number(bus.offRouteM) || mapT('map.popup.offRouteFallback', null, 'més de 75') })}</span></div>` : ''}${ribbonHtml}<div class="map-popup-metrics-grid">${popupMetricTile(mapT('map.popup.speedTitle', { val: speedValue }), MAP_POPUP_SVGS.speed, speedLabel, `<span>${escHtml(speedValue)}</span>`, '', '', 'nerd-only')}${popupMetricTile(mapT('map.popup.statusTitle', { val: delayBadgeText }), MAP_POPUP_SVGS.clock, statusLabel, `<span>${escHtml(delayBadgeText)}</span>`, delayClass)}${popupMetricTile(mapT('map.popup.headingTitle', { compass: compassLabel, deg: bearingAngle }), MAP_POPUP_SVGS.compass, escHtml(mapT('map.popup.headingLabel', null, 'Rumb')), `<svg class="map-popup-compass-arrow" style="transform: rotate(${bearingAngle}deg);" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><polygon points="12 2 19 21 12 17 5 21 12 2"/></svg><span class="map-popup-compass-text">${escHtml(compassLabel)} <span class="map-popup-bearing-deg">(${bearingAngle}°)</span></span>`, 'map-popup-compass-val', '', 'nerd-only')}${(isSpecial || !hasProgress) ? '' : popupMetricTile(mapT('map.popup.progressTitle', { pct: progressNum }), MAP_POPUP_SVGS.progress, escHtml(mapT('map.popup.progressLabel', null, 'Progrés')), `<span>${progressNum}%</span>`, '', `<div class="map-popup-progress-track"><div class="map-popup-progress-fill" style="width: ${progressNum}%;"></div></div>`)}</div>${hasChips ? `<div class="map-popup-fleet-chips">${bus.isAccessible ? `<span class="map-popup-chip pmr" title="${escHtml(mapT('map.popup.chipPmrTitle', null, 'Vehicle Adaptat PMR'))}"><span class="chip-icon">♿</span> ${escHtml(mapT('map.popup.chipPmr', null, 'Adaptat PMR'))}</span>` : ''}${propulsionChip}${bus.modelName ? `<span class="map-popup-chip model nerd-only" title="${escHtml(bus.modelName)}"><span class="chip-icon">🚍</span> ${escHtml(bus.modelName)}</span>` : ''}${bus.tripStartTime || bus.departureTime ? `<span class="map-popup-chip start-time"><span class="chip-icon">🕐</span> ${escHtml(mapT('map.popup.chipDeparture', { time: bus.tripStartTime || bus.departureTime }))}</span>` : ''}</div>` : ''}<div class="map-popup-coords-footer nerd-only"><div class="coords-item nerd-only"><span class="radar-dot ${isGhost ? 'ghost' : (isEst ? 'estimated' : '')}"></span><span>${coordsText}</span></div>${sourceTagText ? `<span class="source-tag">${escHtml(sourceTagText)}</span>` : ''}</div><div class="map-popup-actions">${ctx.showLineLink && lineBadge ? `<button type="button" class="map-popup-btn-share map-popup-btn-primary" data-open-line="${escHtml(lineBadge)}">${MAP_POPUP_SVGS.openLine}<span>${escHtml(mapT('map.popup.openLine', { line: lineBadge }, `Obre la línia ${lineBadge}`))}</span></button>` : ''}${popupShareButton(bus.vehicleId, lineBadge, shareBusLabel)}</div></div>`;
}
