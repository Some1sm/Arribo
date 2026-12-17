/**
 * Observatori forensic incident drill-down panel controller.
 */
import {
  clockOf,
  matchIncidentTrip,
  shortTurnNote,
  timesProvenanceLabel,
  trajectoryOutcome
} from './obs-drilldown-helpers.js';

export class ObsDrilldownController {
  constructor(app) {
    this.app = app;
  }

  closeIncidentDrilldown() {
    const app = this.app;
    app._inspectAbort?.abort();
    app._lastIncidentInspect = null;
    const panel = document.getElementById('incident-drilldown-panel');
    if (panel) panel.style.display = 'none';
    const trigger = app._inspectTriggerEl;
    app._inspectTriggerEl = null;
    if (trigger && trigger.isConnected && typeof trigger.focus === 'function') {
      trigger.focus();
    }
  }

  async openIncidentDrilldown(lineCode, stopName, at, vehicleId = '') {
    const app = this.app;
    const panel = document.getElementById('incident-drilldown-panel');
    const content = document.getElementById('drilldown-content');
    const summary = document.getElementById('drilldown-summary');
    if (!panel || !content || !summary) return;
    if (panel.style.display === 'none') {
      app._inspectTriggerEl = document.activeElement || null;
    }
    const seq = (app._inspectSeq = (app._inspectSeq || 0) + 1);
    app._inspectAbort?.abort();
    app._inspectAbort = new AbortController();
    app._lastIncidentInspect = null;
    panel.style.display = 'block';
    content.innerHTML = `<span style="color:var(--text-muted);">${app.esc(app.t('dades.invLoading'))}</span>`;
    summary.innerHTML = '';
    panel.scrollIntoView({ behavior: 'smooth' });
    document.getElementById('incident-drilldown-title')?.focus?.({ preventScroll: true });
    try {
      const params = new URLSearchParams({ line: lineCode, stop: stopName });
      if (at > 0) params.set('at', String(at));
      // The vehicle is what makes the episode a single bus. Sending it is what
      // stops the drill-down from resolving to a neighbour that touched the
      // same stop inside the window.
      if (vehicleId) params.set('vehicle', vehicleId);
      const res = await fetch(`/api/analytics/incidents/inspect?${params}`, { signal: app._inspectAbort.signal });
      const data = await res.json();
      if (seq !== app._inspectSeq) return;
      if (!data || data.found === false) {
        content.innerHTML = `<span style="color:var(--accent-danger);">${app.esc(app.t('dades.invLoadError', { err: data?.error || '' }))}</span>`;
        summary.innerHTML = `<p style="color:var(--text-muted); font-size:0.82rem;">${app.esc(app.t('dades.invNoSamples60', { line: lineCode, stop: stopName }))}</p>`;
        return;
      }
      app._lastIncidentInspect = { data, lineCode, stopName };
      app._renderIncidentDrilldown(data, lineCode, stopName, false);
    } catch (e) {
      if (e?.name === 'AbortError' || seq !== app._inspectSeq) return;
      content.innerHTML = `<span style="color:var(--accent-danger);">${app.esc(app.t('dades.invError', { err: e.message }))}</span>`;
    }
  }

  _renderIncidentDrilldown(data, lineCode, stopName, scrollIntoView = true) {
    const app = this.app;
    const panel = document.getElementById('incident-drilldown-panel');
    const content = document.getElementById('drilldown-content');
    const summary = document.getElementById('drilldown-summary');
    if (!panel || !content || !summary || !data) return;
    panel.style.display = 'block';
    if (scrollIntoView) panel.scrollIntoView({ behavior: 'smooth' });

    const ep = data.episode || {};
    const ev = ep.evidence || {};
    const run = ep.run && Array.isArray(ep.run.stops) && ep.run.stops.length ? ep.run : null;
    const trips = run && Array.isArray(run.trips) ? run.trips : [];
    const sum = run ? (run.summary || {}) : {};
    const bus = Array.isArray(ep.distinctVehicles) && ep.distinctVehicles.length === 1 ? ep.distinctVehicles[0] : '';
    const signed = v => (Number(v) > 0 ? `+${v}` : String(v));
    const hhmm = t => String(t || '').slice(0, 5);
    const range = sum.fromTime && sum.toTime ? ` (${hhmm(sum.fromTime)}–${hhmm(sum.toTime)})` : '';
    const stopsWord = n => (n === 1 ? app.t('dades.invStopOne') : app.t('dades.invStopMany', { n }));

    let headline;
    const dh = ep.deadheadReturn || null;
    if (ep.verdict === 'deadhead_return' && dh) {
      headline = {
        tone: 'var(--accent-warning)',
        title: app.esc(app.t('dades.invDeadheadTitle')),
        text: app.t('dades.invDeadheadText', {
          after: app._afterStop(dh.lastServedStop),
          lastTime: app.esc(dh.lastServedTime),
          bus: app.esc(dh.vehicleId),
          resumeStop: app.esc(dh.resumeStop),
          resumeTime: app.esc(dh.resumeTime)
        })
      };
    } else if (ep.verdict === 'backward_leg' && ep.backwardLeg) {
      const bl = ep.backwardLeg;
      headline = {
        tone: 'var(--accent-warning)',
        title: app.esc(app.t('dades.invBackwardTitle')),
        text: app.t('dades.invBackwardText', {
          after: app._afterStop(bl.lastServedStop),
          lastTime: app.esc(hhmm(bl.lastServedTime)),
          lastDelay: signed(bl.lastServedDelay),
          bus: app.esc(bl.vehicleId),
          lowestStop: app.esc(bl.lowestStop),
          steps: bl.stepsBack,
          visits: bl.visitCount,
          from: app.esc(hhmm(bl.fromTime)),
          to: app.esc(hhmm(bl.toTime))
        })
      };
    } else if (ep.tripRelink) {
      headline = {
        tone: 'var(--accent-warning)',
        title: app.esc(app.t('dades.invRelinkTitle')),
        text: app.t('dades.invRelinkText', {
          stop: app.esc(ep.tripRelink.stopName),
          before: ep.tripRelink.delayBefore,
          after: ep.tripRelink.delayAfter
        })
      };
    } else if (ep.verdict === 'delay_jump' && ep.delayJump) {
      const jp = ep.delayJump;
      headline = {
        tone: 'var(--accent-warning)',
        title: app.esc(app.t('dades.invJumpTitle')),
        text: app.t('dades.invJumpText', {
          bus: app.esc(jp.vehicleId),
          beforeDelay: signed(jp.delayBefore),
          beforeStop: app.esc(jp.beforeStop),
          beforeTime: app.esc(jp.beforeTime),
          afterDelay: signed(jp.delayAfter),
          jumpStop: app.esc(jp.jumpStop),
          jumpTime: app.esc(jp.jumpTime),
          elapsed: jp.elapsedMins
        })
      };
    } else if (!run) {
      headline = {
        tone: 'var(--text-muted)',
        title: app.esc(app.t('dades.invNoRunTitle')),
        text: app.esc(app.t('dades.invNoRunText'))
      };
    } else {
      const who = bus ? app.t('dades.invBus', { bus: app.esc(bus) }) : app.t('dades.invTheBus');
      const byPattern = {
        sustained: { tone: 'var(--accent-danger)', title: app.esc(app.t('dades.invPatSustainedTitle')), text: app.t('dades.invPatSustainedText', { who, min: signed(sum.minDelay), max: signed(sum.maxDelay), stops: app.esc(stopsWord(sum.stopCount)), range: app.esc(range) }) },
        building: { tone: 'var(--accent-danger)', title: app.esc(app.t('dades.invPatBuildingTitle')), text: app.t('dades.invPatBuildingText', { who, first: signed(sum.firstDelay), last: signed(sum.lastDelay), stops: app.esc(stopsWord(sum.stopCount)), range: app.esc(range) }) },
        recovering: { tone: 'var(--accent-warning)', title: app.esc(app.t('dades.invPatRecoveringTitle')), text: app.t('dades.invPatRecoveringText', { who, first: signed(sum.firstDelay), last: signed(sum.lastDelay), stops: app.esc(stopsWord(sum.stopCount)), range: app.esc(range) }) },
        variable: { tone: 'var(--accent-warning)', title: app.esc(app.t('dades.invPatVariableTitle')), text: app.t('dades.invPatVariableText', { who, min: signed(sum.minDelay), max: signed(sum.maxDelay), stops: app.esc(stopsWord(sum.stopCount)), range: app.esc(range) }) },
        isolated: { tone: 'var(--text-secondary)', title: app.esc(app.t('dades.invPatIsolatedTitle')), text: app.t('dades.invPatIsolatedText', { who }) }
      };
      headline = byPattern[sum.pattern] || byPattern.variable;
    }

    const clickedTripIdx = trips.findIndex(t => t.isClickedTrip);
    const nextTrip = clickedTripIdx >= 0 ? trips[clickedTripIdx + 1] : null;
    const shortTurn = nextTrip && nextTrip.joinedMidRoute ? nextTrip : null;
    const shortTurnHtml = shortTurn ? this._shortTurnNote(shortTurn, run.stops[shortTurn.startIndex].stopName) : '';

    const dhGap = dh && dh.unservedGap ? dh.unservedGap : null;
    const deadheadNote = dh
      ? `<div class="drilldown-callout">
          <strong>${app.esc(app.t('dades.invSkippedTitle'))}</strong>
          ${app.t('dades.invSkippedBody', {
            after: app._afterStop(dh.lastServedStop),
            lastTime: app.esc(dh.lastServedTime),
            lastDelay: signed(dh.lastServedDelay),
            dep: dh.skippedDeparture ? app.esc(app.t('dades.invSkippedDep', { time: dh.skippedDeparture })) : '',
            from: app.esc(dh.skippedFrom),
            to: app.esc(dh.skippedTo),
            opp: dh.oppositeTripMinutes,
            ret: dh.returnMinutes,
            resumeStop: app.esc(dh.resumeStop),
            resumeTime: app.esc(dh.resumeTime),
            phantoms: dh.phantoms.map(p => `${app.esc(p.stopName)} ${signed(p.delayMins)} min`).join(', ')
          })}
          ${dhGap ? app.esc(app.t('dades.invSkippedGap', {
            stop: dhGap.stopName,
            from: dhGap.fromTime,
            to: dhGap.toTime,
            mins: dhGap.minutes,
            headway: dhGap.plannedHeadwayMinutes ? app.t('dades.invSkippedHeadway', { n: dhGap.plannedHeadwayMinutes }) : ''
          })) : ''}
        </div>`
      : '';

    const origin = run && run.origin && ep.verdict !== 'deadhead_return' && ep.verdict !== 'delay_jump' && ep.verdict !== 'backward_leg' && !ep.tripRelink ? run.origin : null;
    const originPlace = e => {
      const span = `${app.esc(hhmm(e.fromTime))}–${app.esc(hhmm(e.toTime))}, ${signed(e.fromDelay)} → ${signed(e.toDelay)} min`;
      if (e.kind === 'between') return app.t('dades.invOriginBetween', { prev: app.esc(e.previousStop), stop: app.esc(e.stopName), span });
      if (e.kind === 'turn') return app.t('dades.invOriginTurn', { prev: app.esc(e.previousStop), stop: app.esc(e.stopName), span });
      return app.t('dades.invOriginAt', { stop: app.esc(e.stopName), span });
    };
    const originNote = origin && (origin.tripsBefore > 0 || origin.events.length)
      ? `<div class="drilldown-callout drilldown-origin">
          <strong>${app.esc(app.t('dades.invOriginTitle'))}</strong>
          ${origin.onTime
            ? app.t('dades.invOriginLastOnTime', {
                time: app.esc(hhmm(origin.onTime.time)),
                stop: app.esc(origin.onTime.stopName),
                delay: signed(origin.onTime.delayMins),
                before: origin.tripsBefore > 0 ? app.esc(origin.tripsBefore === 1 ? app.t('dades.invOriginPrevTrip') : app.t('dades.invOriginTripsBefore', { n: origin.tripsBefore })) : ''
              })
            : app.esc(app.t('dades.invOriginFirstAvail', { time: hhmm(origin.since.time), delay: signed(origin.since.delayMins) }))}
          ${origin.tripsBefore > 0 ? app.esc(app.t('dades.invOriginCascade')) : ''}
          ${origin.events.length ? app.t('dades.invOriginGrew', { places: origin.events.map(originPlace).join('; ') }) : app.esc(app.t('dades.invOriginGradual'))}
          <button type="button" class="btn-secondary btn-sm drilldown-jump">${app.esc(app.t('dades.invOriginJump'))}</button>
        </div>`
      : '';

    const verdicts = {
      corroborated: ['var(--accent-live)', app.t('dades.verdictCorroborated'), app.t('dades.verdictCorroboratedText')],
      derived_only: ['var(--accent-regulating)', app.t('dades.verdictDerived'), app.t('dades.verdictDerivedText')],
      poll_inflated: ['var(--accent-warning)', app.t('dades.verdictPoll'), app.t('dades.verdictPollText')],
      unverifiable: ['var(--accent-danger)', app.t('dades.verdictUnverifiable'), app.t('dades.verdictUnverifiableText')],
      telemetry_anomaly: ['var(--text-muted)', app.t('dades.verdictAnomaly'), app.t('dades.verdictAnomalyText')],
      trip_relink: ['var(--accent-warning)', app.t('dades.verdictRelink'), app.t('dades.verdictRelinkText')],
      delay_jump: ['var(--accent-warning)', app.t('dades.verdictJump'), app.t('dades.verdictJumpText')],
      deadhead_return: ['var(--accent-warning)', app.t('dades.verdictDeadhead'), app.t('dades.verdictDeadheadText')],
      backward_leg: ['var(--accent-warning)', app.t('dades.verdictBackward'), app.t('dades.verdictBackwardText')]
    };
    const [vTone, vTitle, vText] = verdicts[ep.verdict] || ['var(--text-primary)', app.t('dades.verdictNone'), ''];
    const busCell = Array.isArray(ep.distinctVehicles) && ep.distinctVehicles.length
      ? ep.distinctVehicles.map(v => `<span class="drilldown-bus-chip">${app.esc(v)}</span>`).join(' ')
      : ev.vehicleIdGapExplained
        ? `<span class="drilldown-fact-note">${app.esc(app.t('dades.invBusGapPre'))}</span>`
        : `<span style="color:var(--accent-danger);">${app.esc(app.t('dades.invBusNoId'))}</span>`;
    const keptHours = Number(ev.snapshotRetentionHours) || 2;
    const endTs = ep.tripKey && Number.isFinite(Number(ep.tripKey.endTs)) ? Number(ep.tripKey.endTs) : null;
    const olderThanKept = endTs !== null && (Date.now() - endTs) > keptHours * 3600 * 1000;
    const gpsCell = ev.snapshotTrailPoints >= 2
      ? `<span style="color:var(--accent-live);">${app.esc(app.t('dades.invGpsPoints', { n: ev.snapshotTrailPoints }))}</span>`
      : olderThanKept
        ? `<span>${app.esc(app.t('dades.invGpsExpired'))}</span><span class="drilldown-fact-note">${app.esc(app.t('dades.invGpsKept', { h: keptHours }))}</span>`
        : `<span style="color:var(--accent-warning);">${app.esc(app.t('dades.invGpsNone'))}</span>`;
    summary.innerHTML = `
      <dl class="drilldown-facts">
        <div class="drilldown-fact"><dt>${app.esc(app.t('dades.invDtVerdict'))}</dt><dd><strong style="color:${vTone};">${app.esc(vTitle)}</strong><span class="drilldown-fact-note">${app.esc(vText)}</span></dd></div>
        <div class="drilldown-fact"><dt>${app.esc(app.t('dades.invDtBus'))}</dt><dd>${busCell}</dd></div>
        ${ep.vehicleAmbiguous ? `<div class="drilldown-fact"><dt>${app.esc(app.t('dades.invDtWarn'))}</dt><dd style="color:var(--accent-warning);">${app.esc(app.t('dades.invAmbiguous'))}</dd></div>` : ''}
        <div class="drilldown-fact"><dt>${app.esc(app.t('dades.invDtSchedTime'))}</dt><dd>${this._timesProvenanceLabel(ep.timesProvenance || ev.timesProvenance)}</dd></div>
        <div class="drilldown-fact"><dt>${app.esc(app.t('dades.invDtGps'))}</dt><dd>${gpsCell}</dd></div>
      </dl>
    `;

    const runRows = run
      ? run.stops
      : (ep.rawRows || []).map(r => ({
        stopName: r.stopName, direction: r.direction, time: String(r.formattedDate || '').slice(11, 19),
        delayMins: r.delayMins, isRealTime: r.isRealTime, scheduledTime: r.scheduledTime, actualTime: r.actualTime,
        timesProvenance: r.timesProvenance, isClicked: true, newTrip: false
      }));
    const tripByStart = new Map(trips.map((t, i) => [t.startIndex, { ...t, order: i }]));
    const tripHeader = (idx) => {
      const t = tripByStart.get(idx);
      if (!t) return '';
      if (t.isDeadhead) {
        return `
        <tr class="drilldown-trip-row is-deadhead${t.isClickedTrip ? ' is-clicked-trip' : ''}">
          <th colspan="5" scope="colgroup">
            <span class="drilldown-trip-name">${app.esc(app.t(t.phantomKind === 'backward' ? 'dades.invBackwardTitle' : 'dades.invDeadheadTitle'))}</span>
            <span class="drilldown-trip-meta">${app.esc(hhmm(t.fromTime))}–${app.esc(hhmm(t.toTime))}</span>
            <span class="drilldown-trip-join">${app.esc(app.t(t.phantomKind === 'backward' ? 'dades.invTripBackwardDesc' : 'dades.invTripDeadheadDesc'))}</span>
          </th>
        </tr>`;
      }
      const delays = t.firstDelay === t.lastDelay ? `${signed(t.firstDelay)} min` : `${signed(t.firstDelay)} → ${signed(t.lastDelay)} min`;
      const join = t.joinedMidRoute
        ? `<span class="drilldown-trip-join">${app.esc(app.t('dades.invTripJoined', {
            n: t.joinedMidRoute.skippedCount,
            span: t.joinedMidRoute.firstSkipped ? ` (${t.joinedMidRoute.firstSkipped} → ${t.joinedMidRoute.lastSkipped})` : ''
          }))}</span>`
        : '';
      return `
        <tr class="drilldown-trip-row${t.isClickedTrip ? ' is-clicked-trip' : ''}">
          <th colspan="5" scope="colgroup">
            <span class="drilldown-trip-name">${app.esc(app.t(t.order > 0 ? 'dades.invTripNew' : 'dades.invTripFirst'))}${t.towards ? app.esc(app.t('dades.invTripTowards', { dest: t.towards })) : ''}</span>
            <span class="drilldown-trip-meta">${app.esc(hhmm(t.fromTime))}–${app.esc(hhmm(t.toTime))} · ${delays}</span>
            ${join}
          </th>
        </tr>`;
    };
    const rowsHtml = runRows.map((s, idx) => {
      const header = tripHeader(idx);
      const times = s.scheduledTime && s.actualTime
        ? `${app.esc(hhmm(s.scheduledTime))} → ${app.esc(hhmm(s.actualTime))}${s.timesProvenance === 'derived_timetable_backfill' ? ' ≈' : ''}`
        : '—';
      const delayClass = s.phantom ? 'is-phantom' : (s.delayMins >= 20 ? 'is-high' : (s.delayMins >= 5 ? 'is-mid' : 'is-low'));
      const rowClass = [s.isClicked ? 'is-clicked' : '', s.phantom ? 'is-phantom' : '', s.originStart ? 'is-origin-start' : ''].filter(Boolean).join(' ');
      return `${header}
        <tr class="${rowClass}">
          <td class="drilldown-cell-time"${s.lastTime && s.lastTime !== s.time ? ` title="${app.esc(app.t('dades.invFirstRegTip', { time: hhmm(s.time) }))}"` : ''}>${app.esc(hhmm(s.lastTime || s.time))}</td>
          <td class="drilldown-cell-delay"><span class="drilldown-delay ${delayClass}">${signed(s.delayMins)} min</span>${s.delayGrowth ? ` <span class="drilldown-growth" title="${app.esc(app.t('dades.invGrowthTip', { n: s.delayGrowth }))}">▲${s.delayGrowth}</span>` : ''}</td>
          <td class="drilldown-cell-stop">${app.esc(s.stopName || '—')}${s.isClicked ? ` <span class="drilldown-clicked-tag">${app.esc(app.t('dades.invTagClicked'))}</span>` : ''}${s.originStart ? ` <span class="drilldown-origin-tag">${app.esc(app.t('dades.invTagOrigin'))}</span>` : ''}</td>
          <td class="drilldown-cell-times">${times}</td>
          <td class="drilldown-cell-src">${app.esc(app.t(s.isRealTime ? 'dades.sigGps' : 'dades.sigEst'))}</td>
        </tr>`;
    }).join('');
    const tripLink = this._matchIncidentTrip(ep);
    const clicked = runRows.find(s => s.isClicked) || null;
    const ctxDetail = ep.verdict === 'deadhead_return'
      ? app.t('dades.invContextDeadhead', { d: signed(ep.peakDelayMins) })
      : ep.verdict === 'delay_jump'
        ? app.t('dades.invContextJump', { d: signed(ep.peakDelayMins) })
        : ep.verdict === 'backward_leg'
          ? app.t('dades.invContextBackward', { d: signed(ep.peakDelayMins) })
          : app.t('dades.invContextMax', { d: signed(ep.peakDelayMins) });
    content.innerHTML = `
      <div class="drilldown-headline" style="--tone:${headline.tone};">
        <div class="drilldown-headline-title">${headline.title}</div>
        <p class="drilldown-headline-text">${headline.text}</p>
      </div>
      ${originNote}
      ${shortTurnHtml}
      ${deadheadNote}
      <p class="drilldown-context">
        ${app.t('dades.invContextStop', {
          stop: app.esc(clicked ? clicked.stopName : (data.stopName || stopName)),
          at: clicked && clicked.time ? app.esc(app.t('dades.invContextAt', { time: hhmm(clicked.time) })) : '',
          detail: app.esc(ctxDetail),
          below: run ? app.esc(app.t('dades.invContextBelow', { from: hhmm(runRows[0].time), to: hhmm(runRows[runRows.length - 1].time) })) : ''
        })}
      </p>
      ${tripLink}
      ${app.renderAccessibleTable({
        className: 'drilldown-samples-table',
        caption: app.t('dades.invPanelTitle'),
        columns: ['Pas', 'Retard', 'Parada', 'Teòric → Real', 'Senyal'],
        rowsHtml: rowsHtml || `<tr><td colspan="5" style="color:var(--text-muted);">${app.esc(app.t('dades.invNoRows'))}</td></tr>`,
        scrollable: true,
        wrapperClass: 'drilldown-table-scroll'
      })}
      <p class="drilldown-legend">${app.esc(app.t('dades.invLegend'))}</p>
    `;
    app.initObservatoriTableScrolls();
    const thKeys = ['dades.invColPass', 'dades.invColDelay', 'dades.invColStop', 'dades.invColTimes', 'dades.invColSignal'];
    content.querySelectorAll('.drilldown-samples-table thead th[scope="col"]').forEach((th, idx) => {
      if (thKeys[idx]) th.textContent = app.t(thKeys[idx]);
    });
    const scroller = content.querySelector('.drilldown-table-scroll');
    const anchorRow = content.querySelector('tr.is-clicked-trip') || content.querySelector('tr.is-clicked');
    const headRow = content.querySelector('.drilldown-samples-table thead tr');
    if (scroller && anchorRow) scroller.scrollTop = Math.max(0, anchorRow.offsetTop - (headRow ? headRow.offsetHeight : 0));
    let originRow = content.querySelector('tr.is-origin-start') || content.querySelector('.drilldown-samples-table tbody tr');
    if (originRow && originRow.previousElementSibling && originRow.previousElementSibling.classList.contains('drilldown-trip-row')) originRow = originRow.previousElementSibling;
    const jump = content.querySelector('.drilldown-jump');
    if (jump && scroller && originRow) {
      jump.addEventListener('click', () => {
        scroller.scrollTop = Math.max(0, originRow.offsetTop - (headRow ? headRow.offsetHeight : 0));
      });
    }
  }

  _matchIncidentTrip(ep) {
    return matchIncidentTrip(this.app, ep);
  }

  _clockOf(ts) {
    return clockOf(this.app, ts);
  }

  _trajectoryOutcome(t) {
    return trajectoryOutcome(this.app, t);
  }

  _shortTurnNote(trip, firstStop) {
    return shortTurnNote(this.app, trip, firstStop);
  }

  _timesProvenanceLabel(provenance) {
    return timesProvenanceLabel(this.app, provenance);
  }
}
