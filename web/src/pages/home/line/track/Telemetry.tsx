/** The vehicle panel of nerd mode: what the feed says about one vehicle, and what it does not. */
import { createMemo, createSignal, For } from 'solid-js';
import type { Vehicle } from '../../../../shared/api/line';
import { isRailLineId } from '../../../../shared/colors';
import { t } from '../../../../shared/i18n/runtime';
import { arrivals, lineView, selectedVehicle, selectVehicle } from '../../state/line';
import { stopDistance } from '../../../../map/stopDistance';
import { busNumber } from '../../../../shared/vehicles';
import { withLineMap } from '../../state/lineMap';

const OPEN_KEY = 'arribo_telemetry_open';

function storedOpen(): boolean {
  try { return localStorage.getItem(OPEN_KEY) === '1'; } catch { return false; }
}

const isGhost = (v: Vehicle) => Boolean(v.isGhostVehicle || String(v.vehicleId ?? '').startsWith('EST_') || v.isTheoretical);
const keyOf = (v: Vehicle) => String(v.tripId || v.vehicleId || '');

function chipLabel(v: Vehicle, index: number): string {
  if (isGhost(v)) return t('veh.chipTimetableOnly', { time: v.departureTime || t('veh.chipTimetable') });
  const number = busNumber(v);
  return number ? `Bus #${number}` : `Bus ${index + 1}`;
}

export function Telemetry() {
  const [open, setOpen] = createSignal(storedOpen());
  const vehicles = createMemo(() => lineView()?.data.activeBuses ?? []);
  const vehicle = createMemo(() => {
    const wanted = selectedVehicle();
    return vehicles().find((v) => keyOf(v) === wanted || (wanted !== null && String(v.vehicleId) === wanted)) ?? vehicles()[0] ?? null;
  });

  function toggle(): void {
    const next = !open();
    setOpen(next);
    try { localStorage.setItem(OPEN_KEY, next ? '1' : '0'); } catch { /* still toggles */ }
  }

  function choose(v: Vehicle): void {
    const id = keyOf(v);
    selectVehicle(id);
    withLineMap((map) => map.selectVehicle(id, { pan: true }));
  }

  const fields = createMemo(() => describe(vehicle()));

  return (
    <div class={['telemetry-card', 'nerd-only', { 'is-collapsed': !open() }]} id="telemetry-card" hidden={isRailLineId(lineView()?.line)}>
      <button type="button" class="telemetry-header telemetry-toggle" id="telemetry-toggle" aria-expanded={open() ? 'true' : 'false'} aria-controls="telemetry-body" onClick={toggle}>
        <span class="telemetry-title-group">
          <span class={['telemetry-live-radar', fields().radar]} id="telemetry-radar-dot" />
          <strong>{t('veh.panelTitle')}</strong>
        </span>
        <span class="telemetry-header-end">
          <span class={['telemetry-status-badge', fields().badgeClass]} id="telemetry-status-badge">{fields().badge}</span>
          <span class="telemetry-toggle-hint">
            <span id="telemetry-toggle-label">{t(open() ? 'veh.hideDetails' : 'veh.showDetails')}</span>
            <svg class="telemetry-toggle-chevron" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
          </span>
        </span>
      </button>

      <div class="telemetry-body" id="telemetry-body" hidden={!open()}>
        <div class="telemetry-vehicles-bar u-hidden" id="telemetry-vehicles-bar" style={{ display: vehicles().length ? 'flex' : undefined }}>
          <span class="telemetry-vehicles-label">{t('veh.detected')}</span>
          <div class="telemetry-vehicles-chips" id="telemetry-vehicles-chips">
            <For each={vehicles()} keyed={(v) => keyOf(v)}>
              {(v, i) => (
                <button
                  type="button" class={['telemetry-bus-chip', { active: keyOf(v()) === (vehicle() ? keyOf(vehicle()!) : null), 'ghost-chip': isGhost(v()) }]}
                  data-bus-trip={keyOf(v())} onClick={() => choose(v())}
                >
                  <span>{isGhost(v()) ? '⚡' : v()['isTerminalLayover'] ? '🅿️' : '🚌'}</span>
                  <span>{chipLabel(v(), i())}</span>
                  <span class="telemetry-chip-dest">{`(${v().toStop || v().destination || t('veh.chipOnLine')})`}</span>
                </button>
              )}
            </For>
          </div>
        </div>

        <div class="telemetry-ghost-notice u-hidden" id="telemetry-ghost-notice" style={{ display: vehicle() && isGhost(vehicle()!) ? 'flex' : undefined }}>
          <span class="telemetry-ghost-icon">⚡</span>
          <span><strong>{t('veh.ghostTitle')}</strong> <span>{t('veh.ghostText')}</span></span>
        </div>

        <div class="telemetry-grid">
          <Item label={t('veh.lblCoords')} id="telemetry-coords" value={fields().coords} />
          <Item label={t('veh.lblBearing')} id="telemetry-bearing" value={fields().bearing} />
          <Item label={t('veh.lblSpeed')} id="telemetry-speed" value={fields().speed} />
          <Item label={t('veh.lblSegment')} id="telemetry-segment" value={fields().segment} />
          <Item label={t('veh.lblNextStop')} id="telemetry-eta-next" value={fields().next} />
          <Item label={t('veh.lblTripStart')} id="telemetry-trip-start" value={fields().start} title={fields().startTitle} />
          <div class="telemetry-item">
            <span class="telemetry-label">{t('veh.lblProgress')}</span>
            <div class="telemetry-progress-row">
              <div class="telemetry-progress-track">
                <div class="telemetry-progress-fill telemetry-progress-fill-init" id="telemetry-progress-bar" style={{ width: `${fields().progress}%` }} />
              </div>
              <span id="telemetry-progress-text" class="telemetry-progress-text">{`${fields().progress}%`}</span>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

function Item(props: { label: string; id: string; value: string; title?: string | undefined }) {
  return (
    <div class="telemetry-item">
      <span class="telemetry-label">{props.label}</span>
      <strong class="telemetry-val" id={props.id} title={props.title}>{props.value}</strong>
    </div>
  );
}

interface Fields {
  coords: string;
  bearing: string;
  speed: string;
  segment: string;
  next: string;
  start: string;
  startTitle?: string;
  progress: number;
  badge: string;
  badgeClass: string;
  radar: string;
}

/** With no vehicle: when the next one comes, as far as the arrivals know. */
function idle(): Fields {
  const known = arrivals();
  const eta = known.status === 'ready' ? known.eta : null;
  const service = lineView()?.data['serviceStatus'] as { firstServiceTomorrow?: string } | undefined;
  const time = eta?.nextBus?.departureTime || service?.firstServiceTomorrow || '--:--';
  return {
    coords: t('veh.noBuses'),
    bearing: '--',
    speed: t('veh.stopped'),
    segment: t('veh.outOfHours'),
    next: t('veh.passAt', { name: eta?.targetStop?.name || t('stop.fallbackName'), time }),
    start: '--',
    progress: 0,
    badge: t('veh.night'),
    badgeClass: 'night',
    radar: 'night',
  };
}

function tripStart(v: Vehicle): { start: string; startTitle: string } {
  // Both are timetable times: the feed never reports when a trip really started.
  const time = v.departureTime || v.tripStartTime;
  const stop = String(v['tripStartStop'] || v.origin || '');
  if (time) return { start: t('veh.tripStartSched', { time }), startTitle: stop ? t('veh.tripStartTitleFrom', { stop, time }) : t('veh.tripStartTitle', { time }) };
  if (v['isTerminalLayover']) return { start: t('veh.atTerminus'), startTitle: t('veh.atTerminusTitle') };
  return { start: t('veh.noData'), startTitle: t('veh.noTripTitle') };
}

function describe(v: Vehicle | null): Fields {
  if (!v) return idle();
  const ghost = isGhost(v);
  const estimated = Boolean(v.isEstimated);
  const lat = Number(v.lat).toFixed(5);
  const lon = Number(v.lon).toFixed(5);
  const compass = (v['compass'] as { label?: string } | undefined)?.label;
  // Only a real measurement gets a km/h figure.
  const measured = v.speedKmh !== undefined && v.speedKmh !== null && Number.isFinite(Number(v.speedKmh));
  return {
    coords: ghost ? t('veh.theoPos', { lat: `${lat}°`, lon: `${lon}°` }) : String(v['coordinatesFormatted'] || `${lat}° N, ${lon}° E`),
    bearing: `${compass || t('veh.noData')} (${v.bearing || 0}°)`,
    speed: ghost || (estimated && !measured) ? t('veh.speedEst') : measured ? `${Math.round(Number(v.speedKmh))} km/h` : t('veh.noData'),
    segment: `${v.fromStop || t('veh.origin')} ➔ ${v.toStop || t('common.destination')}`,
    next: v.secondsToNextStop ? `~${Math.round(v.secondsToNextStop / 60)} min (${v.toStop})` : !v.toStop ? t('veh.enRoute') : v.nextStopMeters == null ? v.toStop : `${v.toStop} (${stopDistance(v.nextStopMeters)})`,
    ...tripStart(v),
    progress: Math.min(100, Math.max(0, Number(v['totalProgress']) || 0)),
    badge: ghost ? t('veh.ghostBadge') : String(v['statusText'] || (v['isTerminalLayover'] ? t('veh.layover') : estimated ? t('veh.estimated') : t('veh.gpsLive'))),
    badgeClass: ghost ? 'ghost' : estimated ? 'estimated' : '',
    radar: ghost ? 'ghost' : estimated ? 'dead-zone' : '',
  };
}
