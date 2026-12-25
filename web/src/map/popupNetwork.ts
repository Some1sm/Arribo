/** The popups only the network map needs: a train, a regional bus and the lines under a click. */
import { contrastInk, isHexColor } from '../shared/colors';
import { t } from '../shared/i18n/runtime';
import { creditText } from '../shared/i18n/serverText';
import { occupancyView, type TrainUnit } from '../shared/occupancy';
import { esc } from '../shared/text';
import { isPredictedPosition, positionOrigin } from '../shared/vehicles';
import { BUS_ICON, POPUP_ICONS, vehicleIconForMode } from './icons';
import { stopDistance } from './stopDistance';

export interface Train {
  id?: string;
  agencyId?: string;
  lineCode?: string;
  mode?: string;
  label?: string;
  lat?: number | null;
  lon?: number | null;
  latitude?: number | null;
  longitude?: number | null;
  stale?: boolean;
  isEstimated?: boolean | null;
  positionSource?: string;
  ageSec?: number | null;
  delayMins?: number | null;
  delayDiscarded?: boolean;
  delaySource?: string;
  currentStatus?: string;
  stopName?: string;
  platform?: string;
  unit?: TrainUnit | null;
  usualSeries?: string[];
  wheelchairAccessible?: boolean | null;
  wheelchairSource?: string;
  /** From Renfe's web map, not its official feed. */
  unofficial?: boolean;
}

export interface TrainOperator {
  id?: string;
  name?: string | undefined;
  attribution?: string | undefined;
}

export interface RegionalBus {
  id?: string;
  agencyId?: string;
  agency?: string;
  lineCode?: string;
  lineId?: string;
  lineRef?: string;
  lineName?: string;
  mode?: string;
  lat?: number;
  lon?: number;
  color?: string;
  textColor?: string;
  isRealTime?: boolean;
  isEstimated?: boolean;
  positionSource?: string;
  nextStopEtaSec?: number;
  /** Along the route, for a bus whose GPS we have; the operator predicts no time. */
  nextStopMeters?: number | null;
  predictionAgeSec?: number;
  stopName?: string;
  destination?: string;
  attribution?: string;
}

/** Operators' own credit line; in one we do not know, at least the warning is translated. */
function attributionText(raw: unknown): string {
  return raw ? creditText(String(raw)).replace(/font no oficial/gi, t('trainPopup.unofficialTag')) : '';
}

export function formatAge(sec: number): string | null {
  if (!Number.isFinite(sec)) return null;
  if (sec < 60) return t('trainPopup.ageSec', { n: Math.round(sec) });
  if (sec < 3600) return t('trainPopup.ageMin', { n: Math.round(sec / 60) });
  return t('trainPopup.ageHourMin', { h: Math.floor(sec / 3600), m: Math.round((sec % 3600) / 60) });
}

function tile(icon: string, label: string, value: string, cls = '', title = ''): string {
  return `<div class="map-popup-metric-tile"${title ? ` title="${esc(title)}"` : ''}><div class="map-popup-metric-header">${icon}<span>${esc(label)}</span></div><div class="map-popup-metric-val${cls ? ` ${cls}` : ''}"><span>${esc(value)}</span></div></div>`;
}

function openLineButton(lineRef: string | undefined, code: unknown): string {
  if (!lineRef) return '';
  return `<button type="button" class="map-popup-btn-share map-popup-btn-primary" data-open-rail-line="${esc(lineRef)}">${POPUP_ICONS.openLine}<span>${esc(t('trainPopup.openLine', { code: String(code ?? '') }))}</span></button>`;
}

const PIN_ICON = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 10c0 7-9 13-9 13S3 17 3 10a9 9 0 0 1 18 0z"/><circle cx="12" cy="10" r="3"/></svg>';

function unitChips(train: Train): string[] {
  const chips: string[] = [];
  const chip = (text: string, title: string, cls = ' nerd-only') => `<span class="train-popup-meta-chip${cls}" title="${esc(title)}">${esc(text)}</span>`;
  const unit = train.unit;
  const occ = occupancyView(unit);
  if (unit && (unit.series || unit.manufacturer)) {
    const series = unit.series
      ? Number(unit.coupledCount) > 1
        ? t('trainPopup.unitCoupled', { n: unit.coupledCount!, series: unit.series })
        : t('trainPopup.unitSeries', { series: unit.series })
      : '';
    const text = [series, unit.manufacturer || ''].filter(Boolean).join(' · ');
    if (text) chips.push(chip(text, unit.unofficial ? `${text} (${t('trainPopup.unofficialTag')})` : text));
  } else if (train.usualSeries?.length) {
    const list = train.usualSeries.join(', ');
    chips.push(chip(`🚆 ${list}`, t('trainPopup.usualSeries', { list })));
  }
  if (occ) {
    chips.push(`<span class="occ-chip ${occ.className}" title="${esc(occ.title)}">${esc(occ.shortText)}</span>`);
  }
  if (typeof train.wheelchairAccessible === 'boolean') {
    const full = [
      t(train.wheelchairAccessible ? 'trainPopup.wheelchairYes' : 'trainPopup.wheelchairNo'),
      train.wheelchairSource === 'renfe_visor_unofficial' ? t('trainPopup.unofficialTag') : '',
    ].filter(Boolean).join(' · ');
    chips.push(chip(train.wheelchairAccessible ? '♿ PMR' : '♿ No PMR', full, ''));
  }
  return chips;
}

function unitCarsHtml(train: Train): string {
  const occ = occupancyView(train.unit);
  if (!occ || occ.cars.length === 0) return '';
  const items = occ.cars
    .map((c) => `<span class="occ-car ${c.className}" title="${esc(c.title)}">${esc(c.car)}${c.percent !== null ? ` ${c.percent}%` : ''}</span>`)
    .join('');
  return `<div class="occ-cars" aria-label="${esc(occ.title)}">${items}</div>`;
}

/** Every statement is about what the operator's feed reported. */
export function trainPopupHtml(train: object, operator?: TrainOperator | null, lineRef?: string): string {
  const tr = train as Train;
  const lineKey = tr.lineCode ? `${tr.agencyId}:${tr.lineCode}` : '';
  const known = !(tr.ageSec === null || tr.ageSec === undefined);
  const age = formatAge(Number(tr.ageSec));
  const predicted = isPredictedPosition(tr.positionSource) || Boolean(tr.isEstimated);
  const badgeCls = !known || tr.stale ? 'ghost' : predicted ? 'estimated' : 'live';
  const badge = !known ? t('trainPopup.posUnknown') : tr.stale ? t('trainPopup.badgeStale') : t(predicted ? 'movPopup.estimated' : 'map.popup.statusLive');
  let delay: string;
  let delayCls = '';
  let delayNote = '';
  if (tr.delayDiscarded) {
    delay = t('trainPopup.delayDiscarded');
    delayNote = t('trainPopup.delayDiscardedNote');
  } else if (Number.isFinite(tr.delayMins)) {
    const m = tr.delayMins!;
    delayCls = m > 15 ? 'critical' : m > 5 ? 'delayed' : m < -1 ? 'early' : 'on-time';
    delay = m === 0 ? t('trainPopup.onTime') : `${m > 0 ? '+' : '−'}${Math.abs(m)} min`;
    delayNote = tr.delaySource === 'timetable' ? t('trainPopup.delayNoteTimetable')
      : tr.delaySource === 'inferred' ? t('dep.inferredTitle') : t('trainPopup.delayNoteOperator');
  } else {
    delay = t('trainPopup.noDelay');
  }
  const source = tr.delaySource === 'timetable' ? t('trainPopup.srcTimetable') : Number.isFinite(tr.delayMins) ? t('trainPopup.srcFeed') : '';
  const unofficial = tr.unofficial ? t('trainPopup.unofficialTag') : '';
  const mode = tr.mode || (tr.agencyId === 'tmb' ? 'metro' : 'rail');
  const modeLabel = mode === 'metro' ? t('trainPopup.metro') : mode === 'tram' ? t('trainPopup.tram') : t('trainPopup.train');
  const stop = tr.stopName
    ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest"></span><span class="map-popup-stop-name">${esc(tr.currentStatus === 'STOPPED_AT' ? t('trainPopup.atStop') : t('trainPopup.towards'))} ${esc(tr.stopName)}${tr.platform ? ` · ${esc(t('dep.platform', { n: tr.platform }))}` : ''}</span></div></div>`
    : '';
  const chips = unitChips(tr);
  const cars = unitCarsHtml(tr);
  const footer = [attributionText(operator?.attribution), source, unofficial].filter(Boolean);
  const dataLine = lineKey ? ` data-line="${esc(lineKey)}"` : '';
  const pill = tr.lineCode ? `<span class="map-popup-line-pill"${dataLine}>${esc(tr.lineCode)}</span>` : '';

  return `<div class="map-popup-card train-popup-card"${dataLine}><div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon is-train"${dataLine}>${vehicleIconForMode(mode)}</div><div class="map-popup-title-text"><div class="map-popup-title">${pill}<span class="map-popup-bus-id">${esc(modeLabel)}${tr.label ? ` ${esc(tr.label)}` : ''}</span></div><div class="map-popup-subtitle">${esc(operator?.name || tr.agencyId)}</div></div></div><div class="map-popup-header-status"><span class="map-popup-status-badge ${badgeCls}"><span class="status-pulse-dot"></span><span>${esc(badge)}</span></span></div></div>${stop}<div class="map-popup-metrics-grid">${tile(POPUP_ICONS.clock, t('trainPopup.tileStatus'), delay, delayCls, delayNote)}${tile(PIN_ICON, t(predicted ? 'movPopup.tileAge' : 'trainPopup.tilePosition'), known ? age ?? '' : '--')}</div>${predicted ? `<div class="train-popup-note">${esc(t('movPopup.note'))}</div>` : ''}${tr.delayDiscarded ? `<div class="train-popup-note">${esc(delayNote)}</div>` : ''}${unofficial ? `<div class="train-popup-note">${esc(unofficial)}</div>` : ''}${chips.length ? `<div class="train-popup-meta-row">${chips.join('')}</div>` : ''}${cars}${footer.length ? `<div class="map-popup-coords-footer nerd-only"><span class="source-tag">${esc(footer.join(' · '))}</span></div>` : ''}${openLineButton(lineRef, tr.lineCode)}</div>`;
}

/** A Moventis (or other regional) bus: line, operator, next stop and where the position comes from. */
export function regionalPopupHtml(bus: RegionalBus, feed?: { attribution?: string } | null): string {
  const live = Boolean(bus.isRealTime && !bus.isEstimated);
  const origin = positionOrigin(bus);
  const extrapolated = origin === 'lastGps' && bus.positionSource === 'gps_extrapolated';
  const eta = bus.nextStopEtaSec ?? NaN;
  const metres = bus.nextStopMeters ?? NaN;
  const age = Number(bus.predictionAgeSec);
  const mins = (s: number) => (s < 60 ? t('movPopup.lessThanMin') : t('movPopup.minutes', { n: Math.round(s / 60) }));
  const note = live ? t(origin === 'ambApp' ? 'map.popup.sourceDetailAmbGps' : origin === 'operatorWeb' ? 'map.popup.sourceDetailWebGps' : 'movPopup.noteGps') : extrapolated ? t('movPopup.noteGpsExtrap') : t('movPopup.note');
  const byDistance = !Number.isFinite(eta) && Number.isFinite(metres);
  const next = Number.isFinite(eta) ? mins(eta) : byDistance ? stopDistance(metres) : '';
  const pill = isHexColor(bus.color) ? bus.color : '#007a5a';
  const lineRef = bus.lineRef || (bus.agencyId && bus.lineCode ? `${bus.agencyId}:${bus.lineCode}` : '');
  const attribution = attributionText(bus.attribution || feed?.attribution);
  const stop = bus.stopName
    ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest"></span><span class="map-popup-stop-name">${esc(t('trainPopup.towards'))} ${esc(bus.stopName)}</span></div></div>`
    : '';
  return `<div class="map-popup-card moventis-popup-card"><div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon">${BUS_ICON}</div><div class="map-popup-title-text"><div class="map-popup-title"><span class="map-popup-line-pill" style="background: ${esc(pill)}; color: ${esc(contrastInk(pill, bus.textColor))};">${esc(bus.lineCode)}</span><span class="map-popup-bus-id">${esc(t('movPopup.bus'))}</span></div><div class="map-popup-subtitle">${esc(bus.lineName || bus.agency || 'Moventis')}</div></div></div><div class="map-popup-header-status"><span class="map-popup-status-badge ${live ? 'live' : 'ghost'}"><span class="status-pulse-dot"></span><span>${esc(live ? t('movPopup.liveGps') : t('movPopup.estimated'))}</span></span></div></div>${stop}<div class="map-popup-metrics-grid">${next ? tile('', t('movPopup.tileNext'), next) : ''}${bus.destination ? tile('', t('movPopup.tileDest'), bus.destination) : ''}${tile('', t('trainPopup.tileOperator'), bus.agency || 'Moventis')}${tile('', live || extrapolated ? t('movPopup.tileGpsAge') : t('movPopup.tileAge'), Number.isFinite(age) ? mins(age) : '--')}</div><div class="train-popup-note">${esc(byDistance ? `${note} ${t('movPopup.noteNext')}` : note)}</div>${attribution ? `<div class="map-popup-coords-footer nerd-only"><span class="source-tag">${esc(attribution)}</span></div>` : ''}${openLineButton(lineRef, bus.lineCode)}</div>`;
}

export interface RouteHit {
  code: string;
  name: string;
  agency: string;
  color: string;
  /** What the button opens: a town bus code or a lineRef; null without a button. */
  openLine: string | null;
  openRailLine: string | null;
  /** Its published timetable is over. */
  ended?: boolean;
}

export function routePopupHtml(hits: readonly RouteHit[]): string {
  const head = hits.length > 1 ? `<div class="netmap-route-popup-head">${esc(t('netMap.routePopupMulti', { n: hits.length }))}</div>` : '';
  const rows = hits.map((h) => {
    const attr = h.openLine ? `data-open-line="${esc(h.openLine)}"` : h.openRailLine ? `data-open-rail-line="${esc(h.openRailLine)}"` : '';
    const action = attr ? `<button type="button" class="netmap-route-popup-open" ${attr}>${esc(t('netMap.routePopupOpen'))}</button>` : '';
    return `<div class="netmap-route-popup-row"><span class="netmap-route-popup-badge" style="background:${esc(h.color)};color:${esc(contrastInk(h.color))};">${esc(h.code)}</span><div class="netmap-route-popup-info"><div class="netmap-route-popup-name">${esc(h.name)}</div><div class="netmap-route-popup-agency">${esc(h.agency)}${h.ended ? ` <span class="line-ended">${esc(t('service.endedShort'))}</span>` : ''}</div></div>${action}</div>`;
  }).join('');
  return `<div class="netmap-route-popup">${head}${rows}</div>`;
}
