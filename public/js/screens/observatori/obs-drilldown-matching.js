/**
 * Observatori incident drill-down trajectory matching and narrative helpers.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    /**
     * Find the Expedicions & Trajectòries card that describes this same episode,
     * and offer a jump to it. The drill-down and the trips tab are two different
     * aggregations of the same delay_logs rows -- one groups by a 5-minute gap
     * per bus, the other builds a stop-by-stop trajectory per bus -- so an
     * operator investigating a delay had no way to get from one to the other
     * without matching times by eye.
     *
     * Matching is deliberately strict: same vehicle, and the trip's window must
     * overlap the episode's. A loose match would link the wrong bus's card, which
     * is worse than offering no link.
     */
    _matchIncidentTrip(ep) {
      const key = ep && ep.tripKey;
      const trips = this.lastIncidentData && Array.isArray(this.lastIncidentData.incidentTrips)
        ? this.lastIncidentData.incidentTrips
        : null;
      if (!key || !trips || !trips.length) return '';
      if (!key.vehicleId) return '';

      // Match on the NUMERIC start, never on the display string. startTime is a
      // localized en-GB string and Date.parse cannot read it back --
      // Date.parse('24/09/2026, 12:05:00') is NaN -- so parsing it here silently
      // matched nothing and the link never rendered. The server sends startTs /
      // endTs for exactly this reason. A trip predating that field simply does
      // not link, which is the safe direction to fail in.
      const tripStart = (t) => (Number.isFinite(t.startTs) ? t.startTs : null);
      const match = trips.find(t => {
        if (t.vehicleId !== key.vehicleId) return false;
        if (String(t.lineCode || '').replace(/^L/i, '') !== String(key.lineCode || '').replace(/^L/i, '')) return false;
        const s = tripStart(t);
        if (s === null) return false;
        // The cluster window runs to endTs, but a trip still logging samples
        // after the episode began has an endTs at or after it, so a 10-minute
        // slack absorbs that without letting an hours-apart trip match.
        return s <= key.endTs + 10 * 60000 && s >= key.startTs - 10 * 60000;
      });
      if (!match) return '';

      const stops = (match.stopProgression && match.stopProgression.length
        ? match.stopProgression
        : (match.stopsTraversed || []).map(s => ({ stopName: s, delayMins: null, isRecovered: false })));
      const flow = stops.map((st, i, arr) => {
        const d = st.delayMins;
        const badge = d != null
          ? `<span class="drilldown-trip-delay ${st.isRecovered ? 'is-recovered' : (d >= 10 ? 'is-high' : 'is-mid')}">${this.formatSignedDelay(d, 'm')}${st.isRecovered ? ' ✓' : ''}</span>`
          : '';
        return `<span class="drilldown-trip-stop${st.isRecovered ? ' is-recovered' : ''}" title="${this.esc(st.stopName)}${d != null ? ` (${this.esc(this.t(st.isRecovered ? 'dades.dhConnRecoveredBadge' : 'dades.invColDelay'))}: ${this.formatSignedDelay(d)})` : ''}">${this.esc(st.stopName)}${badge}</span>${i < arr.length - 1 ? '<span class="drilldown-trip-arrow">→</span>' : ''}`;
      }).join('');

      const endClock = this._clockOf(match.endMomentTs);
      const metaText = window.ArriboI18n
        ? this.t('dades.matchTripMeta', {
          line: match.lineCode || '',
          bus: match.vehicleId,
          start: match.startTime || '',
          end: endClock ? this.t('dades.matchTripEnd', { time: endClock }) : '',
          n: match.sampleCount || 0
        })
        : `${match.lineCode || ''} · bus ${match.vehicleId} · inici ${match.startTime || ''}${endClock ? ` · fi ${endClock}` : ''} · ${match.sampleCount || 0} mostres`;
      return `
        <div class="drilldown-trip-card">
          <div class="drilldown-trip-head">
            <span class="drilldown-trip-label">${this.esc(this.t('dades.matchTripLabel'))}</span>
            <span class="drilldown-trip-meta">${this.esc(metaText)}</span>
          </div>
          <div class="drilldown-trip-flow">${flow || `<span class="u-text-muted">${this.esc(this.t('dades.matchTripNoStops'))}</span>`}</div>
          ${this._trajectoryOutcome(match) ? `<p class="drilldown-trip-outcome">${this._trajectoryOutcome(match)}</p>` : ''}
          <button type="button" class="btn-locate-incident-stop" data-incident-tab="trips" title="${this.esc(this.t('dades.matchTripBtnTitle'))}">
            <span>${this.esc(this.t('dades.matchTripBtn'))}</span>
          </button>
        </div>`;
    },

    /** HH:MM (Madrid) of an epoch-ms timestamp, '' when it is not one. */
    _clockOf(ts) {
      const n = Number(ts);
      return Number.isFinite(n) && n > 0
        ? new Date(n).toLocaleTimeString(this.locale(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
        : '';
    },

    /**
     * How a delayed trip's trajectory ended, in one sentence. The card used to show
     * only where the delay started; a trajectory that stops (end of line, signal
     * lost) looked like a recovery nobody had drawn, and a trip change was drawn
     * as a recovery.
     */
    _trajectoryOutcome(t) {
      const sg = n => (Number(n) > 0 ? `+${Number(n)}` : String(Number(n)));
      const rawStop = t.endStop || t.lastStop || '';
      const stop = this.esc(rawStop);
      const end = this._clockOf(t.endMomentTs);
      const next = t.nextTrip && Number.isFinite(Number(t.nextTrip.ts)) ? t.nextTrip : null;
      const atEnd = end ? this.esc(this.t('dades.invContextAt', { time: end })) : '';
      switch (t.endReason) {
        case 'recovered':
          return this.t('dades.outRecovered', { stop, at: atEnd, delay: sg(t.endDelayMins) });
        case 'trip_change': {
          const gap = next && Number.isFinite(Number(t.endMomentTs)) ? Math.round((Number(next.ts) - Number(t.endMomentTs)) / 60000) : null;
          return this.t('dades.outTripChange', {
            after: this._afterStop(rawStop),
            at: end ? ` (${end}, ${sg(t.endDelayMins)} min)` : '',
            gap: gap !== null && gap >= 2 ? this.esc(this.t('dades.outTripChangeGap', { n: gap })) : '',
            next: next ? this.t('dades.outTripChangeNext', { stop: this.esc(next.stopName), time: this._clockOf(next.ts), delay: sg(next.delayMins) }) : ''
          });
        }
        case 'end_of_line':
          return this.t('dades.outEndOfLine', {
            stop,
            at: atEnd,
            delay: sg(t.endDelayMins),
            next: next ? this.t('dades.outEndOfLineNext', { time: this._clockOf(next.ts), stop: this.esc(next.stopName), delay: sg(next.delayMins) }) : ''
          });
        case 'signal_lost':
          return this.t('dades.outSignalLost', { end: end || '--:--', stop, delay: sg(t.endDelayMins) });
        case 'ongoing':
          return this.esc(this.t('dades.outOngoing'));
        case 'relinked':
          return this.esc(this.t('dades.outRelinked'));
        case 'deadhead_return':
          return this.esc(this.t('dades.outDeadhead'));
        case 'backward_leg':
          return this.t('dades.outBackward', { stop, at: atEnd });
        default:
          return '';
      }
    },

    /**
     * "Per què el retard desapareix després?": a bus that joins its next trip mid-route has no
     * records for that trip's first stops. That alone does not say why: a short-turn, a GPS
     * signal loss that made the operator's system reassign the bus, and a stalled operator
     * feed all look the same. The server checks the silence between the two trips
     * (joinedMidRoute.evidence) and this says only what that found.
     */
    _shortTurnNote(trip, firstStop) {
      const j = trip.joinedMidRoute;
      const ev = j.evidence || { signal: 'unknown', gaps: [], snapshots: 0 };
      const skipped = this.t('dades.stSkipped', {
        n: j.skippedCount,
        span: j.firstSkipped ? ` (${this.esc(j.firstSkipped)} → ${this.esc(j.lastSkipped)})` : ''
      });
      const range = this._clockOf(ev.fromTs) && this._clockOf(ev.toTs)
        ? this.t('dades.stRangeBetween', { from: this._clockOf(ev.fromTs), to: this._clockOf(ev.toTs) })
        : this.t('dades.stRangeFallback');
      const gap = (ev.gaps || []).find(g => !g.feedWide && !g.atTerminal) || (ev.gaps || [])[0];
      let why;
      switch (ev.signal) {
        case 'lost':
          why = this.t('dades.stWhyLost', {
            range: this.esc(range),
            gap: gap ? ` (${gap.gapSec} s${gap.stopName ? this.t('dades.stWhyLostNear', { stop: this.esc(gap.stopName) }) : ''})` : ''
          });
          break;
        case 'feed_stalled':
          why = this.esc(this.t('dades.stWhyStalled', { rangeCap: `${range.charAt(0).toUpperCase()}${range.slice(1)}` }));
          break;
        case 'terminal':
          why = this.esc(this.t('dades.stWhyTerminal', { range }));
          break;
        case 'kept':
          why = this.esc(this.t('dades.stWhyKept', { range, n: ev.snapshots }));
          break;
        default:
          why = this.esc(this.t('dades.stWhyUnknown'));
      }
      return `<div class="drilldown-callout">
              <strong>${this.esc(this.t('dades.stTitle'))}</strong>
              ${this.t('dades.stIntro', {
                towards: trip.towards ? this.esc(this.t('dades.invTripTowards', { dest: trip.towards })) : '',
                stop: this.esc(firstStop)
              })} ${skipped}
              ${why}
            </div>`;
    }
  });
})();
