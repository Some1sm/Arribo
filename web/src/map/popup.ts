/**
 * The popup of a bus, shared by the line map and the network map. It is a string for Leaflet:
 * every value of the server is escaped. Measured, extrapolated and timetable-only buses have
 * their own badge, icon and notice.
 *
 * The first popup built also wires the two "where does this come from" toggles (one listener
 * on the document for the page), so a map needs nothing but `vehiclePopupHtml`.
 */
import { disclosureProps, syncDisclosureButton } from '../shared/a11y/disclosure';
import type { Vehicle } from '../shared/api/line';
import { contrastInk, isHexColor } from '../shared/colors';
import { t } from '../shared/i18n/runtime';
import { esc } from '../shared/text';
import { isPredictedPosition, positionOrigin } from '../shared/vehicles';
import { BUS_ICON, POPUP_ICONS } from './icons';
import { trainPopupHtml } from './popupNetwork';

export interface VehiclePopupContext {
  /** Timetable only: no GPS at all. */
  isGhost?: boolean | undefined;
  /** Extrapolated from earlier GPS or from stop predictions. */
  isEst?: boolean | undefined;
  /** Runs the second direction of a two-way line. */
  isSecDir?: boolean | undefined;
  /** The line's colour. */
  busColor?: string | null | undefined;
  /** Where the marker is drawn, when that is not the reported fix. */
  snapped?: { lat: number; lon: number } | null | undefined;
  bearingAngle?: number | undefined;
  /** When the vehicle does not name its line. */
  lineCode?: string | undefined;
  /** "Open the line" button (the network map). */
  showLineLink?: boolean | undefined;
  ghostNoticeOpen?: boolean | undefined;
  sourceNoticeOpen?: boolean | undefined;
}

/** What /api/line and /api/network/vehicles send on top of `Vehicle`. */
export type PopupVehicle = Vehicle & {
  agency?: string | undefined;
  attribution?: string | undefined;
  textColor?: string | undefined;
  delayFormatted?: string | undefined;
  delayStatus?: string | undefined;
  delayMinutes?: number | null | undefined;
  isSpecialService?: boolean | undefined;
  isTerminalLayover?: boolean | undefined;
  compass?: { label?: string } | null | undefined;
  totalProgress?: number | null | undefined;
  isAccessible?: boolean | undefined;
  isElectric?: boolean | undefined;
  isHybrid?: boolean | undefined;
  propulsion?: string | undefined;
  modelName?: string | undefined;
  offRoute?: boolean | undefined;
  offRouteM?: number | undefined;
  isHeldPosition?: boolean | undefined;
  /** How old the position is. */
  ageSec?: number | null | undefined;
};

/** A measured position is not "live" from this age on. */
const OLD_FIX_SEC = 120;

const ghostLabels = () => ({ expandLabel: t('map.popup.noGpsToggleExpand'), collapseLabel: t('map.popup.noGpsToggleCollapse') });
const sourceLabels = () => ({ expandLabel: t('map.popup.sourceInfoExpand'), collapseLabel: t('map.popup.sourceInfoCollapse') });

const attrs = (values: Record<string, string>) => Object.entries(values).map(([k, v]) => `${k}="${esc(v)}"`).join(' ');

function toggleNotice(event: Event): void {
  const target = event.target as Element | null;
  const button = target?.closest?.('[data-toggle-ghost-notice], [data-toggle-source-notice]');
  if (!button) return;
  const ghost = button.hasAttribute('data-toggle-ghost-notice');
  const notice = button.closest('.map-popup-card')?.querySelector<HTMLElement>(ghost ? '.map-popup-ghost-notice' : '.map-popup-source-notice');
  if (!notice) return;
  const open = !notice.classList.contains('is-open');
  notice.classList.toggle('is-open', open);
  syncDisclosureButton(button, {
    expanded: open,
    ...(ghost ? ghostLabels() : sourceLabels()),
    controlsId: notice.id || button.getAttribute('aria-controls') || '',
  });
}

/** Idempotent: the same function is registered once per document. */
function bindNotices(): void {
  if (typeof document !== 'undefined') document.addEventListener('click', toggleNotice);
}

function tile(title: string, icon: string, label: string, value: string, valueClass = '', extra = '', tileClass = ''): string {
  return `<div class="map-popup-metric-tile${tileClass ? ` ${tileClass}` : ''}" title="${esc(title)}"><div class="map-popup-metric-header">${icon}<span>${label}</span></div><div class="map-popup-metric-val${valueClass ? ` ${valueClass}` : ''}">${value}</div>${extra}</div>`;
}

function shareButton(vehicleId: unknown, line: string): string {
  return `<button type="button" class="map-popup-btn-share" data-share-vehicle="${esc(vehicleId)}"${line ? ` data-share-line="${esc(line)}"` : ''}>${POPUP_ICONS.share}<span>${esc(t('map.popup.shareBus'))}</span></button>`;
}

interface Header {
  iconCls: string;
  iconStyle?: string;
  iconHtml: string;
  linePill: string;
  busId: unknown;
  subtitle: string;
  subtitleTitle: string;
  statusCls: string;
  statusText: string;
  ghostNoticeId: string;
  ghostOpen: boolean;
  sourceNoticeId: string;
  sourceOpen: boolean;
}

function header(h: Header): string {
  let status: string;
  if (h.statusCls === 'ghost') {
    const toggle = attrs(disclosureProps({ expanded: h.ghostOpen, ...ghostLabels(), controlsId: h.ghostNoticeId }));
    status = `<button type="button" class="map-popup-status-badge ghost is-toggle" data-toggle-ghost-notice="1" ${toggle}><span class="status-pulse-dot"></span><span>${esc(h.statusText)}</span></button>`;
  } else {
    status = `<span class="map-popup-status-badge ${h.statusCls}"><span class="status-pulse-dot"></span><span>${esc(h.statusText)}</span></span>`;
    if (h.sourceNoticeId) {
      const info = attrs(disclosureProps({ expanded: h.sourceOpen, ...sourceLabels(), controlsId: h.sourceNoticeId }));
      status += `<button type="button" class="map-popup-source-info-btn" data-toggle-source-notice="1" ${info}>i</button>`;
    }
  }
  return `<div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon ${h.iconCls}"${h.iconStyle ? ` style="${h.iconStyle}"` : ''}>${h.iconHtml}</div><div class="map-popup-title-text"><div class="map-popup-title">${h.linePill}<span class="map-popup-bus-id">Bus ${h.busId ? `#${esc(h.busId)}` : ''}</span></div><div class="map-popup-subtitle" title="${esc(h.subtitleTitle)}">${h.subtitle}</div></div></div><div class="map-popup-header-status">${status}</div></div>`;
}

/** Where the position comes from: the short tag and the long explanation. */
function sourceInfo(bus: PopupVehicle, isEst: boolean): { short: string; detail: string } {
  switch (positionOrigin({ positionSource: bus.positionSource, isEstimated: isEst })) {
    case 'predictions': return { short: t('map.popup.sourceStopPreds'), detail: t('map.popup.sourceDetailStopPreds') };
    case 'lastGps': return { short: t('map.popup.sourceDeadReckoning'), detail: t('map.popup.sourceDetailDeadReckoning') };
    case 'ambApp': return { short: t('map.popup.sourceAmbGps'), detail: t('map.popup.sourceDetailAmbGps') };
    case 'operatorWeb': return { short: t('map.popup.sourceWebGps'), detail: t('map.popup.sourceDetailWebGps') };
    case 'feed': return { short: t('map.popup.sourceFeed'), detail: t('map.popup.sourceDetailFeed') };
    default: return { short: t('map.popup.sourceLiveGps'), detail: t('map.popup.sourceDetailLiveGps') };
  }
}

const present = (v: unknown) => v !== undefined && v !== null;

function delayState(bus: PopupVehicle, isGhost: boolean): { cls: string; text: string } {
  if (bus.isSpecialService) return { cls: 'layover', text: t('map.popup.specialService') };
  if (isGhost) return { cls: 'ghost', text: t('map.popup.scheduledStatus') };
  if (bus.isTerminalLayover || bus.delayStatus === 'regulating') return { cls: 'layover', text: t('map.popup.regulating') };
  const has = present(bus.delayMins) || present(bus.delayMinutes);
  if (bus.delayStatus === 'unknown' || !has) return { cls: 'unknown', text: t('trainPopup.noDelay') };
  const mins = Number(bus.delayMins ?? bus.delayMinutes ?? 0);
  if (bus.delayStatus === 'delayed' || (bus.delayStatus !== 'on_time' && mins >= 2)) {
    return { cls: mins >= 5 ? 'critical' : 'delayed', text: t('map.popup.delayLate', { n: mins }) };
  }
  if (bus.delayStatus === 'early' || mins <= -1) return { cls: 'early', text: t('map.popup.delayEarly', { n: mins }) };
  const text = bus.delayFormatted || t('map.popup.onTime');
  return { cls: 'on-time', text: text.toLowerCase().includes('puntual') ? t('map.popup.onTime') : text };
}

const COMPASS = ['N', 'NE', 'E', 'SE', 'S', 'SW', 'W', 'NW'];

function speedText(bus: PopupVehicle, isGhost: boolean, isEst: boolean): string {
  const measured = present(bus.speedKmh) && Number.isFinite(Number(bus.speedKmh));
  if (isGhost) return t('map.popup.speedTimetable');
  if (isEst && !measured) return t('map.popup.speedEst');
  if (measured) return `${Math.round(Number(bus.speedKmh))} km/h`;
  return bus.isTerminalLayover ? t('map.popup.speedStopped') : t('map.popup.speedNoData');
}

function chips(bus: PopupVehicle, isGhost: boolean): string {
  const start = bus.tripStartTime || bus.departureTime;
  // Nobody knows which bus runs a trip that is only on the timetable.
  const accessible = bus.isAccessible && !isGhost;
  if (!(accessible || bus.isElectric || bus.isHybrid || bus.propulsion || bus.modelName || start)) return '';
  const chip = (cls: string, icon: string, text: string, title = '') =>
    `<span class="map-popup-chip ${cls}"${title ? ` title="${esc(title)}"` : ''}><span class="chip-icon">${icon}</span> ${esc(text)}</span>`;
  const propulsion = bus.isElectric
    ? chip('electric nerd-only', '⚡', t('map.popup.chipElectric'))
    : bus.isHybrid
      ? chip('hybrid nerd-only', '🌱', t('map.popup.chipHybrid'))
      : bus.propulsion ? chip('propulsion nerd-only', BUS_ICON, bus.propulsion) : '';
  return `<div class="map-popup-fleet-chips">${accessible ? chip('pmr', '♿', t('map.popup.chipPmr'), t('map.popup.chipPmrTitle')) : ''}${propulsion}${bus.modelName ? chip('model nerd-only', '🚍', bus.modelName, bus.modelName) : ''}${start ? chip('start-time', '🕐', t('map.popup.chipDeparture', { time: start })) : ''}</div>`;
}

export function vehiclePopupHtml(vehicle: Vehicle, context: VehiclePopupContext = {}): string {
  const bus = vehicle as PopupVehicle;
  // Trains, trams and the metro, whether the operator places them or they are worked out.
  if (/^(gtfsrt|tram_predictions|metro_predictions)$/.test(bus.positionSource ?? '')) return trainPopupHtml(bus, { name: bus.agency, attribution: bus.attribution });
  bindNotices();

  // A position computed from predictions or earlier GPS is an estimate, never "timetable only".
  const predicted = isPredictedPosition(bus.positionSource) || bus.positionSource === 'gps_extrapolated';
  const isGhost = Boolean(context.isGhost) && !predicted;
  const isEst = Boolean(context.isEst);
  // Some operators' GPS arrives minutes late: then its age is said, not "live".
  const ageSec = Number(bus.ageSec) || 0;
  const old = ageSec >= OLD_FIX_SEC;
  const color = context.busColor || '';
  const snapped = context.snapped ?? { lat: Number(bus.lat), lon: Number(bus.lon) };
  const bearing = Math.round(Number(context.bearingAngle) || 0);
  const compass = bus.compass?.label || COMPASS[Math.round((((bearing % 360) + 360) % 360) / 45) % 8]!;
  const coords = `${snapped.lat.toFixed(5)}°, ${snapped.lon.toFixed(5)}°`;
  const line = bus.lineCode || bus.lineId || context.lineCode || '';
  // An "EST_…" or "GPS_…" id is ours: no bus has that number.
  const busId = [bus.vehicleRef, bus.vehicleId].find((id) => id && !/^(EST|GPS)_/.test(String(id))) || '';
  const from = bus.fromStop ? esc(bus.fromStop) : '';
  const to = bus.toStop || bus.destination ? esc(bus.toStop || bus.destination) : '';

  const rawPill = color || (bus.isTerminalLayover ? '#3b82f6' : '');
  const pill = isHexColor(rawPill) ? rawPill.trim() : '';
  const linePill = line
    ? `<span class="map-popup-line-pill"${pill ? ` style="background:${esc(pill)}; color:${esc(contrastInk(pill, bus.textColor))};"` : ''}>${esc(line)}</span>`
    : '';

  const key = String(bus.vehicleId || bus.tripId || busId || 'bus').replace(/[^A-Za-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '') || 'bus';
  const ghostNoticeId = `map-popup-ghost-notice-${key}`;
  const ghostOpen = Boolean(context.ghostNoticeOpen);
  const sourceNoticeId = isGhost ? '' : `map-popup-source-notice-${key}`;
  const sourceOpen = Boolean(context.sourceNoticeOpen);
  const source = isGhost ? null : sourceInfo(bus, isEst);
  const meta = bus.attribution ? `<span class="map-popup-source-meta">${esc(bus.attribution)}</span>` : '';
  const sourceNotice = source
    ? `<div id="${esc(sourceNoticeId)}" class="map-popup-source-notice${sourceOpen ? ' is-open' : ''}"><span class="map-popup-source-icon" aria-hidden="true">i</span><div class="map-popup-source-copy"><strong>${esc(t('map.popup.sourceDetailTitle'))}:</strong> ${esc(source.detail)}${meta}</div></div>`
    : '';
  const ghostNotice = (body: string) => `<div id="${esc(ghostNoticeId)}" class="map-popup-ghost-notice${ghostOpen ? ' is-open' : ''}"><span class="ghost-icon">⚡</span><span>${body}</span></div>`;
  const speedLabel = esc(t('map.popup.speedLabel'));
  const statusLabel = esc(t('map.popup.statusLabel'));
  const heads = { linePill, busId, ghostNoticeId, ghostOpen, sourceNoticeId, sourceOpen };

  if (bus.isTerminalLayover) {
    const subtitle = t('map.popup.layoverTitle');
    const dep = bus.departureTime ? t('map.popup.layoverGhostDep', { time: esc(bus.departureTime) }) : '';
    const regulating = t('map.popup.regulatingSchedule');
    const stop = (Number(bus.totalProgress) >= 90 && bus.toStop ? to : from) || esc(t('map.popup.terminusFallback'));
    const when = bus.departureTime ? t('map.popup.departureTime', { time: bus.departureTime }) : t('map.popup.servicePause');
    return `<div class="map-popup-card">${header({
      ...heads,
      iconCls: isGhost ? 'ghost' : 'layover',
      iconHtml: `<span>${isGhost ? '⚡' : '🅿️'}</span>`,
      subtitle: esc(subtitle),
      subtitleTitle: subtitle,
      statusCls: isGhost ? 'ghost' : 'layover',
      statusText: isGhost ? t('map.popup.noGpsBadge') : t('map.popup.stoppedBadge'),
    })}${isGhost ? ghostNotice(t('map.popup.layoverGhostNotice', { dep })) : sourceNotice}<div class="map-popup-route-ribbon"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot"></span><span class="map-popup-stop-name">${stop}</span></div><div class="map-popup-route-badge-layover">${esc(when)}</div></div><div class="map-popup-metrics-grid">${tile(t('map.popup.speedTitle', { val: '0 km/h' }), POPUP_ICONS.speed, speedLabel, '<span>0 km/h</span>', '', '', 'nerd-only')}${tile(t('map.popup.statusTitle', { val: regulating }), POPUP_ICONS.clock, statusLabel, `<span>${esc(regulating)}</span>`, 'layover')}</div><div class="map-popup-coords-footer nerd-only"><div class="coords-item nerd-only"><span class="radar-dot"></span><span>${coords}</span></div><span class="source-tag">${esc(t('map.popup.terminusTag'))}</span></div><div class="map-popup-actions">${shareButton(bus.vehicleId, line)}</div></div>`;
  }

  const speed = speedText(bus, isGhost, isEst);
  const delay = delayState(bus, isGhost);
  const special = Boolean(bus.isSpecialService);
  const dest = bus.destination ? esc(bus.destination) : '';
  const subtitle = special
    ? (dest ? t('map.popup.specialServiceTo', { dest }) : t('map.popup.specialService'))
    : context.isSecDir ? t('map.popup.oppositeDir') : dest ? t('map.popup.destPrefix', { dest }) : t('map.popup.inService');
  const dotColor = color || 'var(--c10-primary-light)';
  const ribbon = from && to
    ? `<div class="map-popup-route-ribbon"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot"></span><span class="map-popup-stop-name" title="${from}">${from}</span></div><div class="map-popup-route-connector">${POPUP_ICONS.arrowRight}</div><div class="map-popup-route-stop to"><span class="map-popup-stop-dot dest" style="background:${esc(dotColor)}; box-shadow:0 0 6px ${esc(dotColor)};"></span><span class="map-popup-stop-name" title="${to}">${to}</span></div></div>`
    : from || to ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest" style="background:${esc(dotColor)};"></span><span class="map-popup-stop-name">${to || from}</span></div></div>` : '';

  const offRoute = bus.offRoute
    ? `<div class="map-popup-offroute-notice"><span class="ghost-icon">↯</span><span>${t('map.popup.offRouteNotice', { m: Number(bus.offRouteM) || t('map.popup.offRouteFallback') })}</span></div>`
    : '';
  const held = bus.isHeldPosition ? `<div class="map-popup-offroute-notice"><span class="ghost-icon">⚠️</span><span>${t('map.popup.heldNotice')}</span></div>` : '';
  const hasProgress = present(bus.totalProgress) && Number.isFinite(Number(bus.totalProgress));
  const progress = hasProgress ? Math.max(0, Math.min(100, Math.round(Number(bus.totalProgress)))) : 0;
  const heading = `<svg class="map-popup-compass-arrow" style="transform: rotate(${bearing}deg);" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><polygon points="12 2 19 21 12 17 5 21 12 2"/></svg><span class="map-popup-compass-text">${esc(compass)} <span class="map-popup-bearing-deg">(${bearing}°)</span></span>`;
  const metrics = [
    tile(t('map.popup.speedTitle', { val: speed }), POPUP_ICONS.speed, speedLabel, `<span>${esc(speed)}</span>`, '', '', 'nerd-only'),
    tile(t('map.popup.statusTitle', { val: delay.text }), POPUP_ICONS.clock, statusLabel, `<span>${esc(delay.text)}</span>`, delay.cls),
    tile(t('map.popup.headingTitle', { compass, deg: bearing }), POPUP_ICONS.compass, esc(t('map.popup.headingLabel')), heading, 'map-popup-compass-val', '', 'nerd-only'),
    special || !hasProgress ? '' : tile(t('map.popup.progressTitle', { pct: progress }), POPUP_ICONS.progress, esc(t('map.popup.progressLabel')), `<span>${progress}%</span>`, '', `<div class="map-popup-progress-track"><div class="map-popup-progress-fill" style="width: ${progress}%;"></div></div>`),
  ].join('');
  const openLine = context.showLineLink && line
    ? `<button type="button" class="map-popup-btn-share map-popup-btn-primary" data-open-line="${esc(line)}">${POPUP_ICONS.openLine}<span>${esc(t('map.popup.openLine', { line }))}</span></button>`
    : '';
  const dep = bus.departureTime ? t('map.popup.ghostDep', { time: esc(bus.departureTime) }) : '';

  return `<div class="map-popup-card">${header({
    ...heads,
    iconCls: isGhost ? 'ghost' : '',
    iconStyle: esc(`border-color:${isGhost ? 'rgba(245, 158, 11, 0.5)' : color ? `${color}66` : 'rgba(14, 165, 233, 0.3)'}; color:${isGhost ? '#fbbf24' : color || '#38bdf8'};`),
    iconHtml: POPUP_ICONS.bus18,
    subtitle,
    subtitleTitle: bus.destination || '',
    statusCls: isGhost ? 'ghost' : isEst || old ? 'estimated' : 'live',
    statusText: isGhost ? t('map.popup.noGpsBadge') : isEst ? t('map.popup.statusEstimated') : old ? t('util.fresh.agoMin', { n: Math.round(ageSec / 60) }) : t('map.popup.statusLive'),
  })}${isGhost ? ghostNotice(t('map.popup.ghostNotice', { dep })) : sourceNotice}${offRoute}${held}${ribbon}<div class="map-popup-metrics-grid">${metrics}</div>${chips(bus, isGhost)}<div class="map-popup-coords-footer nerd-only"><div class="coords-item nerd-only"><span class="radar-dot ${isGhost ? 'ghost' : isEst ? 'estimated' : ''}"></span><span>${coords}</span></div>${source ? `<span class="source-tag">${esc(source.short)}</span>` : ''}</div><div class="map-popup-actions">${openLine}${shareButton(bus.vehicleId, line)}</div></div>`;
}
