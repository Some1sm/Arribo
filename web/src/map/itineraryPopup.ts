/** The popup of a stop on the drawn route, with its next departures. */
import L from 'leaflet';
import { isAbortError, LatestRequest } from '../shared/api/client';
import type { PlanLeg, PlanStop } from '../shared/api/plan';
import { contrastInk, safeCssColor } from '../shared/colors';
import { t } from '../shared/i18n/runtime';
import { dayClock, isFarOff, roughly } from '../shared/laterDay';
import { esc } from '../shared/text';

export interface StopInfo {
  stop: PlanStop;
  leg: PlanLeg;
  role: 'board' | 'transfer' | 'alight' | 'pass';
  /** The leg left at a transfer. */
  prevLeg?: PlanLeg;
  stopNum?: number;
  totalStops?: number;
}

interface Departure {
  minutesAway?: number | string | null;
  isApproximate?: boolean;
  clockTime?: string;
  time?: string;
  scheduledTime?: string;
  isRealTime?: boolean;
  date?: string;
}

export function createStopPopups(map: L.Map) {
  const request = new LatestRequest();
  let sequence = 0;

  function open(latlng: [number, number], info: StopInfo): void {
    const { stop, leg, prevLeg, role, stopNum, totalStops } = info;
    const seq = ++sequence;
    const lineId = leg.lineId || '';
    const lineCode = leg.lineCode || '';
    const stopId = stop.id || stop.mouteStopId || String(stop.code || '');
    const stopCode = stop.code && String(stop.code) !== String(stop.name) ? String(stop.code) : '';
    const [lat, lon] = latlng;
    const color = safeCssColor(leg.lineColor || leg.color);
    const roleLabel = role !== 'pass'
      ? t(role === 'board' ? 'map.itin.stopRoleBoard' : role === 'transfer' ? 'map.itin.stopRoleTransfer' : 'map.itin.stopRoleAlight')
      : Number.isFinite(stopNum) && Number.isFinite(totalStops) ? t('map.itin.stopRolePass', { n: stopNum!, total: totalStops! }) : '';
    const previous = role === 'transfer' && prevLeg?.lineCode
      ? `<span class="itin-stop-badge-muted">${esc(prevLeg.lineCode)}</span><span class="itin-stop-arrow">→</span>`
      : '';
    const time = (role === 'board' || role === 'transfer') && leg.departureTime && leg.departureTime !== 'En breu' ? leg.departureTime : '';
    const canAsk = Boolean(lineId && stopId);
    const head = `<div class="itin-stop-deps-head">${esc(t('map.itin.stopDepsHeading'))}</div>`;
    const departures = canAsk
      ? `<div class="itin-stop-deps" data-popup-seq="${seq}">${head}<div class="itin-stop-dep-empty">${esc(t('map.itin.stopDepsLoading'))}</div></div>`
      : '';
    const lineLink = lineId ? `<a class="itin-stop-btn itin-stop-btn-primary" href="/#l${encodeURIComponent(lineId)}">${esc(t('map.itin.stopOpenLine'))}</a>` : '';
    const mapsLink = `<a class="itin-stop-btn" href="https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(`${lat},${lon}`)}" target="_blank" rel="noopener noreferrer">${esc(t('map.itin.stopMaps'))}</a>`;

    const html = `<div class="itin-stop-popup">
      <div class="itin-stop-head">
        <div class="itin-stop-title-wrap">
          <div class="itin-stop-title">${esc(stop.name || stopCode || stopId)}</div>
          ${stopCode ? `<span class="itin-stop-code">#${esc(stopCode)}</span>` : ''}
        </div>
        ${roleLabel ? `<span class="itin-stop-role">${esc(roleLabel)}</span>` : ''}
      </div>
      ${lineCode ? `<div class="itin-stop-line-row">${previous}<span class="itin-stop-badge" style="background:${color}; color:${contrastInk(color)};">${esc(lineCode)}</span><span class="itin-stop-dest">${leg.destination ? `→ ${esc(leg.destination)}` : ''}</span>${time ? `<span class="itin-stop-time">${esc(time)}</span>` : ''}</div>` : ''}
      ${departures}
      <div class="itin-stop-actions">${lineLink}${mapsLink}</div>
    </div>`;

    L.popup({ maxWidth: 300, minWidth: 220, className: 'itin-stop-leaflet-popup' }).setLatLng([lat, lon]).setContent(html).openOn(map);
    if (!canAsk) return;

    const show = (body: string) => {
      if (seq !== sequence) return;
      const box = map.getContainer().querySelector(`.itin-stop-deps[data-popup-seq="${seq}"]`);
      if (box) box.innerHTML = head + body;
    };
    const note = (text: string) => show(`<div class="itin-stop-dep-empty">${esc(text)}</div>`);
    const direction = leg.direction !== undefined && leg.direction !== null && leg.direction !== '' ? `?direction=${encodeURIComponent(leg.direction)}` : '';
    request
      .board<{ data?: { departures?: Departure[]; laterDepartures?: Departure[]; livePending?: boolean }; departures?: Departure[] }>(`/api/line/${encodeURIComponent(lineId)}/stop/${encodeURIComponent(stopId)}/departures${direction}`, (payload) => {
        const list = payload.data?.departures ?? payload.departures ?? [];
        if (!list.length) {
          const later = (payload.data?.laterDepartures ?? []).slice(0, 3).map((d) =>
            `<div class="itin-stop-dep-item"><span class="itin-stop-dep-eta">${esc(roughly(d, dayClock(d.date, d.scheduledTime ?? '')))}</span></div>`).join('');
          const none = `<div class="itin-stop-dep-empty">${esc(t('map.itin.stopDepsEmpty'))}</div>`;
          show(later ? `${none}<div class="itin-stop-dep-empty">${esc(t('later.title'))}</div><div class="itin-stop-deps-list">${later}</div>` : none);
          return;
        }
        const rows = list.slice(0, 3).map((d) => {
          const minutes = Number(d.minutesAway);
          const eta = isFarOff(d) ? dayClock(d.date, d.scheduledTime ?? '') : !Number.isFinite(minutes) ? '' : minutes <= 0 ? t('map.itin.stopNow') : minutes < 1 ? '<1 min' : `${Math.round(minutes)} min`;
          const clock = isFarOff(d) ? '' : d.clockTime || d.time || d.scheduledTime || '';
          const live = Boolean(d.isRealTime);
          return `<div class="itin-stop-dep-item"><span class="itin-stop-dep-eta ${live ? 'is-live' : ''}">${live ? '● ' : ''}${esc(eta || clock)}</span>${clock && eta ? `<span class="itin-stop-dep-clock">${esc(clock)}</span>` : ''}</div>`;
        }).join('');
        show(`<div class="itin-stop-deps-list">${rows}</div>`);
      })
      .catch((err: unknown) => {
        if (!isAbortError(err)) note(t('map.itin.stopDepsError'));
      });
  }

  return { open, destroy: () => request.dispose() };
}
