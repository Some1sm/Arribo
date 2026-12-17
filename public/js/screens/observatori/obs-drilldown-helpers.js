/**
 * Observatori incident drill-down trajectory matching and provenance helpers.
 */
import { ArriboI18n } from '../../i18n/i18n.js';

export function clockOf(app, ts) {
  const n = Number(ts);
  return Number.isFinite(n) && n > 0
    ? new Date(n).toLocaleTimeString(app.locale(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
    : '';
}

export function trajectoryOutcome(app, t) {
  const sg = n => (Number(n) > 0 ? `+${Number(n)}` : String(Number(n)));
  const rawStop = t.endStop || t.lastStop || '';
  const stop = app.esc(rawStop);
  const end = app._clockOf(t.endMomentTs);
  const next = t.nextTrip && Number.isFinite(Number(t.nextTrip.ts)) ? t.nextTrip : null;
  const atEnd = end ? app.esc(app.t('dades.invContextAt', { time: end })) : '';
  switch (t.endReason) {
    case 'recovered':
      return app.t('dades.outRecovered', { stop, at: atEnd, delay: sg(t.endDelayMins) });
    case 'trip_change': {
      const gap = next && Number.isFinite(Number(t.endMomentTs)) ? Math.round((Number(next.ts) - Number(t.endMomentTs)) / 60000) : null;
      return app.t('dades.outTripChange', {
        after: app._afterStop(rawStop),
        at: end ? ` (${end}, ${sg(t.endDelayMins)} min)` : '',
        gap: gap !== null && gap >= 2 ? app.esc(app.t('dades.outTripChangeGap', { n: gap })) : '',
        next: next ? app.t('dades.outTripChangeNext', { stop: app.esc(next.stopName), time: app._clockOf(next.ts), delay: sg(next.delayMins) }) : ''
      });
    }
    case 'end_of_line':
      return app.t('dades.outEndOfLine', {
        stop,
        at: atEnd,
        delay: sg(t.endDelayMins),
        next: next ? app.t('dades.outEndOfLineNext', { time: app._clockOf(next.ts), stop: app.esc(next.stopName), delay: sg(next.delayMins) }) : ''
      });
    case 'signal_lost':
      return app.t('dades.outSignalLost', { end: end || '--:--', stop, delay: sg(t.endDelayMins) });
    case 'ongoing':
      return app.esc(app.t('dades.outOngoing'));
    case 'relinked':
      return app.esc(app.t('dades.outRelinked'));
    case 'deadhead_return':
      return app.esc(app.t('dades.outDeadhead'));
    case 'backward_leg':
      return app.t('dades.outBackward', { stop, at: atEnd });
    default:
      return '';
  }
}

export function matchIncidentTrip(app, ep) {
  const key = ep && ep.tripKey;
  const trips = app.lastIncidentData && Array.isArray(app.lastIncidentData.incidentTrips)
    ? app.lastIncidentData.incidentTrips
    : null;
  if (!key || !trips || !trips.length) return '';
  if (!key.vehicleId) return '';

  const tripStart = (t) => (Number.isFinite(t.startTs) ? t.startTs : null);
  const match = trips.find(t => {
    if (t.vehicleId !== key.vehicleId) return false;
    if (String(t.lineCode || '').replace(/^L/i, '') !== String(key.lineCode || '').replace(/^L/i, '')) return false;
    const s = tripStart(t);
    if (s === null) return false;
    return s <= key.endTs + 10 * 60000 && s >= key.startTs - 10 * 60000;
  });
  if (!match) return '';

  const stops = (match.stopProgression && match.stopProgression.length
    ? match.stopProgression
    : (match.stopsTraversed || []).map(s => ({ stopName: s, delayMins: null, isRecovered: false })));
  const flow = stops.map((st, i, arr) => {
    const d = st.delayMins;
    const badge = d != null
      ? `<span class="drilldown-trip-delay ${st.isRecovered ? 'is-recovered' : (d >= 10 ? 'is-high' : 'is-mid')}">${app.formatSignedDelay(d, 'm')}${st.isRecovered ? ' ✓' : ''}</span>`
      : '';
    return `<span class="drilldown-trip-stop${st.isRecovered ? ' is-recovered' : ''}" title="${app.esc(st.stopName)}${d != null ? ` (${app.esc(app.t(st.isRecovered ? 'dades.matchTripRecovered' : 'dades.matchTripDelay'))}: ${app.formatSignedDelay(d)})` : ''}">${app.esc(st.stopName)}${badge}</span>${i < arr.length - 1 ? '<span class="drilldown-trip-arrow">→</span>' : ''}`;
  }).join('');

  const endClock = app._clockOf(match.endMomentTs);
  const metaText = ArriboI18n
    ? app.t('dades.matchTripMeta', {
      line: match.lineCode || '',
      bus: match.vehicleId,
      start: match.startTime || '',
      end: endClock ? app.t('dades.matchTripEnd', { time: endClock }) : '',
      n: match.sampleCount || 0
    })
    : `${match.lineCode || ''} · bus ${match.vehicleId} · inici ${match.startTime || ''}${endClock ? ` · fi ${endClock}` : ''} · ${match.sampleCount || 0} mostres`;
  return `
    <div class="drilldown-trip-card">
      <div class="drilldown-trip-head">
        <span class="drilldown-trip-label">${app.esc(app.t('dades.matchTripLabel'))}</span>
        <span class="drilldown-trip-meta">${app.esc(metaText)}</span>
      </div>
      <div class="drilldown-trip-flow">${flow || `<span style="color:var(--text-muted);">${app.esc(app.t('dades.matchTripNoStops'))}</span>`}</div>
      ${app._trajectoryOutcome(match) ? `<p class="drilldown-trip-outcome">${app._trajectoryOutcome(match)}</p>` : ''}
      <button type="button" class="btn-locate-incident-stop" data-incident-tab="trips" title="${app.esc(app.t('dades.matchTripBtnTitle'))}">
        <span>${app.esc(app.t('dades.matchTripBtn'))}</span>
      </button>
    </div>`;
}

export function shortTurnNote(app, trip, firstStop) {
  const j = trip.joinedMidRoute;
  const ev = j.evidence || { signal: 'unknown', gaps: [], snapshots: 0 };
  const skipped = app.t('dades.stSkipped', {
    n: j.skippedCount,
    span: j.firstSkipped ? ` (${app.esc(j.firstSkipped)} → ${app.esc(j.lastSkipped)})` : ''
  });
  const range = app._clockOf(ev.fromTs) && app._clockOf(ev.toTs)
    ? app.t('dades.stRangeBetween', { from: app._clockOf(ev.fromTs), to: app._clockOf(ev.toTs) })
    : app.t('dades.stRangeFallback');
  const gap = (ev.gaps || []).find(g => !g.feedWide && !g.atTerminal) || (ev.gaps || [])[0];
  let why;
  switch (ev.signal) {
    case 'lost':
      why = app.t('dades.stWhyLost', {
        range: app.esc(range),
        gap: gap ? ` (${gap.gapSec} s${gap.stopName ? app.t('dades.stWhyLostNear', { stop: app.esc(gap.stopName) }) : ''})` : ''
      });
      break;
    case 'feed_stalled':
      why = app.esc(app.t('dades.stWhyStalled', { rangeCap: `${range.charAt(0).toUpperCase()}${range.slice(1)}` }));
      break;
    case 'terminal':
      why = app.esc(app.t('dades.stWhyTerminal', { range }));
      break;
    case 'kept':
      why = app.esc(app.t('dades.stWhyKept', { range, n: ev.snapshots }));
      break;
    default:
      why = app.esc(app.t('dades.stWhyUnknown'));
  }
  return `<div class="drilldown-callout">
          <strong>${app.esc(app.t('dades.stTitle'))}</strong>
          ${app.t('dades.stIntro', {
            towards: trip.towards ? app.esc(app.t('dades.invTripTowards', { dest: trip.towards })) : '',
            stop: app.esc(firstStop)
          })} ${skipped}
          ${why}
        </div>`;
}

export function timesProvenanceLabel(app, provenance) {
  switch (provenance) {
    case 'observed': return `<span style="color:var(--accent-live);">${app.esc(app.t('dades.provObserved'))}</span>`;
    case 'derived_timetable': return `<span style="color:var(--text-secondary);">${app.esc(app.t('dades.provDerived'))}</span>`;
    case 'derived_timetable_backfill': return `<span style="color:var(--accent-warning);">${app.esc(app.t('dades.provBackfill'))}</span>`;
    case 'mixed': return `<span style="color:var(--text-secondary);">${app.esc(app.t('dades.provMixed'))}</span>`;
    default: return `<span style="color:var(--text-muted);">${app.esc(app.t('dades.provNone'))}</span>`;
  }
}
