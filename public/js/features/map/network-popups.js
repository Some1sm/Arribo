// Popup HTML builders for Catalonia rail/metro/tram and regional bus vehicles.

import { TransitUtils } from '../../shared/utils.js';
import { ArriboI18n } from '../../i18n/i18n.js';
import {
  CANONICAL_BUS_ICON_INNER_SVG,
  TRAIN_ICON_INNER_SVG,
  vehicleIconForMode
} from './map-helpers.js';

function netT(key, vars, fallback) {
  return ArriboI18n && typeof ArriboI18n.t === 'function' ? ArriboI18n.t(key, vars) : fallback;
}

export function localizeAttribution(raw) {
  if (!raw) return '';
  let s = String(raw);
  const unofficial = netT('trainPopup.unofficialTag', null, 'font no oficial');
  if (unofficial && unofficial !== 'font no oficial') {
    s = s.replace(/font no oficial/gi, unofficial);
  }
  return s;
}

export function formatAge(sec) {
  if (!Number.isFinite(sec)) return null;
  if (sec < 60) return netT('trainPopup.ageSec', { n: Math.round(sec) }, `fa ${Math.round(sec)} s`);
  if (sec < 3600) return netT('trainPopup.ageMin', { n: Math.round(sec / 60) }, `fa ${Math.round(sec / 60)} min`);
  const h = Math.floor(sec / 3600);
  const m = Math.round((sec % 3600) / 60);
  return netT('trainPopup.ageHourMin', { h, m }, `fa ${h} h ${m} min`);
}

function netPopupTile(esc, icon, label, value, cls = '', titleAttr = '') {
  return `<div class="map-popup-metric-tile"${titleAttr ? ` title="${esc(titleAttr)}"` : ''}><div class="map-popup-metric-header">${icon}<span>${esc(label)}</span></div><div class="map-popup-metric-val${cls ? ` ${cls}` : ''}"><span>${esc(value)}</span></div></div>`;
}

function netPopupOpenLineBtn(esc, lineRef, lineCode) {
  if (!lineRef) return '';
  return `<button type="button" class="map-popup-btn-share map-popup-btn-primary" data-open-rail-line="${esc(lineRef)}"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polygon points="3 11 22 2 13 21 11 13 3 11"></polygon></svg><span>${esc(netT('trainPopup.openLine', { code: lineCode }, `Obre la línia ${lineCode}`))}</span></button>`;
}

/** Popup for one train. Every statement is about what the operator's feed reported. */
export function buildTrainPopupHtml(t, op, lineRef) {
  const esc = TransitUtils.esc;
  const lineKey = t.lineCode ? `${t.agencyId}:${t.lineCode}` : '';
  const age = formatAge(Number(t.ageSec));
  const known = !(t.ageSec === null || t.ageSec === undefined);
  const badgeCls = !known || t.stale ? 'ghost' : 'live';
  const badgeText = !known ? netT('trainPopup.posUnknown', null, 'Hora de la posició desconeguda')
    : (t.stale ? netT('trainPopup.badgeStale', null, 'Posició antiga') : netT('map.popup.statusLive', null, 'En directe'));
  let delayText;
  let delayCls = '';
  let delayNote = '';
  if (t.delayDiscarded) {
    delayText = netT('trainPopup.delayDiscarded', null, 'Retard descartat');
    delayNote = netT('trainPopup.delayDiscardedNote', null, "L'operador ha publicat un retard impossible (més de 10 min d'avançament o més de 3 h de retard).");
  } else if (Number.isFinite(t.delayMins)) {
    const m = t.delayMins;
    delayCls = m > 15 ? 'critical' : (m > 5 ? 'delayed' : (m < -1 ? 'early' : 'on-time'));
    delayText = m === 0 ? netT('trainPopup.onTime', null, "A l'hora") : `${m > 0 ? '+' : '−'}${Math.abs(m)} min`;
    delayNote = t.delaySource === 'timetable'
      ? netT('trainPopup.delayNoteTimetable', null, "Calculat amb l'hora prevista de l'operador i el seu horari oficial.")
      : netT('trainPopup.delayNoteOperator', null, "Retard publicat per l'operador.");
  } else {
    delayText = netT('trainPopup.noDelay', null, 'Sense dada de retard');
  }
  const source = t.delaySource === 'timetable' ? netT('trainPopup.srcTimetable', null, "Amb l'horari oficial")
    : (Number.isFinite(t.delayMins) ? netT('trainPopup.srcFeed', null, "Publicat per l'operador") : '');
  const name = op?.name || t.agencyId;
  const icClock = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/></svg>';
  const icPin = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 10c0 7-9 13-9 13S3 17 3 10a9 9 0 0 1 18 0z"/><circle cx="12" cy="10" r="3"/></svg>';
  const tMode = t.mode || (t.agencyId === 'tmb' ? 'metro' : 'rail');
  const modeLabel = tMode === 'metro'
    ? netT('trainPopup.metro', null, 'Metro')
    : (tMode === 'tram' ? netT('trainPopup.tram', null, 'Tramvia') : netT('trainPopup.train', null, 'Tren'));
  const headerIcon = vehicleIconForMode ? vehicleIconForMode(tMode) : TRAIN_ICON_INNER_SVG;

  const metaChips = [];
  if (t.unit && (t.unit.series || Number.isFinite(t.unit.occupancyPercent))) {
    const unitText = [
      t.unit.series
        ? (Number(t.unit.coupledCount) > 1
          ? netT('trainPopup.unitCoupled', { n: t.unit.coupledCount, series: t.unit.series }, `${t.unit.coupledCount} × sèrie ${t.unit.series}`)
          : netT('trainPopup.unitSeries', { series: t.unit.series }, `Unitat de la sèrie ${t.unit.series}`))
        : '',
      t.unit.manufacturer ? t.unit.manufacturer : '',
      Number.isFinite(t.unit.occupancyPercent) ? netT('trainPopup.unitOccupancy', { pct: t.unit.occupancyPercent }, `Ocupació segons FGC: ${t.unit.occupancyPercent}%`) : ''
    ].filter(Boolean).join(' · ');
    const unitTitle = t.unit.unofficial ? `${unitText} (${netT('trainPopup.unofficialTag', null, 'font no oficial')})` : unitText;
    if (unitText) metaChips.push(`<span class="train-popup-meta-chip nerd-only" title="${esc(unitTitle)}">${esc(unitText)}</span>`);
  } else if (Array.isArray(t.usualSeries) && t.usualSeries.length) {
    const usualFull = netT('trainPopup.usualSeries', { list: t.usualSeries.join(', ') }, `Sèries habituals en aquesta línia: ${t.usualSeries.join(', ')}. No se sap quina unitat fa aquest tren.`);
    metaChips.push(`<span class="train-popup-meta-chip nerd-only" title="${esc(usualFull)}">🚆 ${esc(t.usualSeries.join(', '))}</span>`);
  }
  if (typeof t.wheelchairAccessible === 'boolean') {
    const wcFull = [
      netT(t.wheelchairAccessible ? 'trainPopup.wheelchairYes' : 'trainPopup.wheelchairNo', null, t.wheelchairAccessible ? 'Tren accessible per a cadira de rodes' : 'Tren no accessible per a cadira de rodes'),
      t.wheelchairSource === 'renfe_visor_unofficial' ? netT('trainPopup.unofficialTag', null, 'font no oficial') : ''
    ].filter(Boolean).join(' · ');
    metaChips.push(`<span class="train-popup-meta-chip" title="${esc(wcFull)}">${esc(t.wheelchairAccessible ? '♿ PMR' : '♿ No PMR')}</span>`);
  }
  const footerParts = [localizeAttribution(op?.attribution), source].filter(Boolean);

  return `<div class="map-popup-card train-popup-card"${lineKey ? ` data-line="${esc(lineKey)}"` : ''}><div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon is-train"${lineKey ? ` data-line="${esc(lineKey)}"` : ''}>${headerIcon}</div><div class="map-popup-title-text"><div class="map-popup-title">${t.lineCode ? `<span class="map-popup-line-pill" data-line="${esc(lineKey)}">${esc(t.lineCode)}</span>` : ''}<span class="map-popup-bus-id">${esc(modeLabel)}${t.label ? ` ${esc(t.label)}` : ''}</span></div><div class="map-popup-subtitle">${esc(name)}</div></div></div><div class="map-popup-header-status"><span class="map-popup-status-badge ${badgeCls}"><span class="status-pulse-dot"></span><span>${esc(badgeText)}</span></span></div></div>${t.stopName ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest"></span><span class="map-popup-stop-name">${esc(t.currentStatus === 'STOPPED_AT' ? netT('trainPopup.atStop', null, 'A') : netT('trainPopup.towards', null, 'Cap a'))} ${esc(t.stopName)}${t.platform ? ` · ${esc(netT('dep.platform', { n: t.platform }, `Via ${t.platform}`))}` : ''}</span></div></div>` : ''}<div class="map-popup-metrics-grid">${netPopupTile(esc, icClock, netT('trainPopup.tileStatus', null, 'Estat'), delayText, delayCls, delayNote)}${netPopupTile(esc, icPin, netT('trainPopup.tilePosition', null, 'Posició'), known ? age : '--')}</div>${t.delayDiscarded && delayNote ? `<div class="train-popup-note">${esc(delayNote)}</div>` : ''}${metaChips.length ? `<div class="train-popup-meta-row">${metaChips.join('')}</div>` : ''}${footerParts.length ? `<div class="map-popup-coords-footer nerd-only"><span class="source-tag">${esc(footerParts.join(' · '))}</span></div>` : ''}${netPopupOpenLineBtn(esc, lineRef, t.lineCode)}</div>`;
}

/** A Moventis bus's popup: line, operator, next stop, and position provenance. */
export function buildMoventisPopupHtml(b, feed) {
  const esc = TransitUtils.esc;
  const isLiveGps = Boolean(b.isRealTime && !b.isEstimated);
  const isGpsExtrap = b.positionSource === 'gps_extrapolated';
  const eta = Number(b.nextStopEtaSec);
  const age = Number(b.predictionAgeSec);
  const mins = s => (s < 60 ? netT('movPopup.lessThanMin', null, 'menys d’1 min') : netT('movPopup.minutes', { n: Math.round(s / 60) }, `${Math.round(s / 60)} min`));
  const badgeCls = isLiveGps ? 'live' : 'ghost';
  const badgeLabel = isLiveGps ? netT('movPopup.liveGps', null, 'GPS en temps real') : netT('movPopup.estimated', null, 'Posició estimada');
  const ageLabel = (isLiveGps || isGpsExtrap) ? netT('movPopup.tileGpsAge', null, 'Últim GPS fa') : netT('movPopup.tileAge', null, 'Previsió de fa');
  const noteText = isLiveGps
    ? netT('movPopup.noteGps', null, "Posició GPS en temps real de l'operador.")
    : (isGpsExtrap
      ? netT('movPopup.noteGpsExtrap', null, "Posició estimada al llarg del recorregut a partir de l'últim GPS real rebut.")
      : netT('movPopup.note', null, "Posició estimada a partir de les previsions d'arribada que Moventis publica per a cada parada: no és una posició GPS."));
  const pillBg = (typeof b.color === 'string' && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(b.color)) ? b.color : '#007a5a';
  const pillInk = TransitUtils?.contrastInk ? TransitUtils.contrastInk(pillBg, b.textColor) : '#ffffff';
  const lineRef = b.lineRef || (b.agencyId && b.lineCode ? `${b.agencyId}:${b.lineCode}` : '');
  const attribution = localizeAttribution(b.attribution || feed?.attribution || '');
  return `<div class="map-popup-card moventis-popup-card"><div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon">${CANONICAL_BUS_ICON_INNER_SVG}</div><div class="map-popup-title-text"><div class="map-popup-title"><span class="map-popup-line-pill" style="background: ${esc(pillBg)}; color: ${esc(pillInk)};">${esc(b.lineCode)}</span><span class="map-popup-bus-id">${esc(netT('movPopup.bus', null, 'Bus'))}</span></div><div class="map-popup-subtitle">${esc(b.lineName || b.agency || 'Moventis')}</div></div></div><div class="map-popup-header-status"><span class="map-popup-status-badge ${badgeCls}"><span class="status-pulse-dot"></span><span>${esc(badgeLabel)}</span></span></div></div>${b.stopName ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest"></span><span class="map-popup-stop-name">${esc(netT('trainPopup.towards', null, 'Cap a'))} ${esc(b.stopName)}</span></div></div>` : ''}<div class="map-popup-metrics-grid">${netPopupTile(esc, '', netT('movPopup.tileNext', null, 'Propera parada'), Number.isFinite(eta) ? mins(eta) : '--')}${netPopupTile(esc, '', netT('movPopup.tileDest', null, 'Destinació'), b.destination || '--')}${netPopupTile(esc, '', netT('trainPopup.tileOperator', null, 'Operador'), b.agency || 'Moventis')}${netPopupTile(esc, '', ageLabel, Number.isFinite(age) ? mins(age) : '--')}</div><div class="train-popup-note">${esc(noteText)}</div>${attribution ? `<div class="map-popup-coords-footer nerd-only"><span class="source-tag">${esc(attribution)}</span></div>` : ''}${netPopupOpenLineBtn(esc, lineRef, b.lineCode)}</div>`;
}
