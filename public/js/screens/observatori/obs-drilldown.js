/**
 * Observatori forensic incident drill-down panel and trajectory matching.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    closeIncidentDrilldown() {
      this._inspectSeq = (this._inspectSeq || 0) + 1;
      this._inspectReq?.cancel();
      this._lastIncidentInspect = null;
      const panel = document.getElementById('incident-drilldown-panel');
      if (panel) { panel.classList?.add('u-hidden'); panel.hidden = true; panel.style.display = 'none'; }
      const trigger = this._inspectTriggerEl;
      this._inspectTriggerEl = null;
      if (trigger && trigger.isConnected && typeof trigger.focus === 'function') {
        trigger.focus();
      } else if (typeof this._focusActiveIncidentSubTab === 'function') {
        this._focusActiveIncidentSubTab();
      }
    },

    async openIncidentDrilldown(lineCode, stopName, at, vehicleId = '') {
      const panel = document.getElementById('incident-drilldown-panel');
      const content = document.getElementById('drilldown-content');
      const summary = document.getElementById('drilldown-summary');
      if (!panel || !content || !summary) return;
      const wasOpen = typeof this.isIncidentDrilldownOpen === 'function'
        ? this.isIncidentDrilldownOpen(panel)
        : Boolean(!panel.hidden && !panel.classList?.contains('u-hidden') && panel.style.display !== 'none');
      if (!wasOpen) this._inspectTriggerEl = document.activeElement || null;
      const seq = (this._inspectSeq = (this._inspectSeq || 0) + 1);
      if (!this._inspectReq) this._inspectReq = new window.TransitRequest();
      this._lastIncidentInspect = null;
      panel.classList?.remove('u-hidden'); panel.hidden = false; panel.style.display = 'block';
      content.innerHTML = `<span class="u-text-muted">${this.esc(this.t('dades.invLoading'))}</span>`;
      summary.innerHTML = '';
      panel.scrollIntoView({ behavior: 'smooth' });
      document.getElementById('incident-drilldown-title')?.focus?.({ preventScroll: true });
      const retry = () => this.openIncidentDrilldown(lineCode, stopName, at, vehicleId);
      try {
        const params = new URLSearchParams({ line: lineCode, stop: stopName });
        if (at > 0) params.set('at', String(at));
        if (vehicleId) params.set('vehicle', vehicleId);
        const data = await this._inspectReq.json(`/api/analytics/incidents/inspect?${params}`);
        if (seq !== this._inspectSeq) return;
        if (!data || data.found === false) {
          this.renderObservatoriError(content, this.t('dades.invLoadError', { err: data?.error || '' }).trim(), { onRetry: retry, compact: true });
          summary.innerHTML = `<p class="drilldown-no-samples">${this.esc(this.t('dades.invNoSamples60', { line: lineCode, stop: stopName }))}</p>`;
          return;
        }
        this._lastIncidentInspect = { data, lineCode, stopName };
        this._renderIncidentDrilldown(data, lineCode, stopName, false);
      } catch (e) {
        if (e?.name === 'AbortError' || seq !== this._inspectSeq) return;
        this.renderObservatoriError(content, this.t('dades.invError', { err: this._formatObservatoriError(e) }), { onRetry: retry, compact: true });
      }
    },

    _renderIncidentDrilldown(data, lineCode, stopName, scrollIntoView = true) {
      const panel = document.getElementById('incident-drilldown-panel');
      const content = document.getElementById('drilldown-content');
      const summary = document.getElementById('drilldown-summary');
      if (!panel || !content || !summary || !data) return;
      panel.classList?.remove('u-hidden'); panel.hidden = false; panel.style.display = 'block';
      if (scrollIntoView) panel.scrollIntoView({ behavior: 'smooth' });

      const ep = data.episode || {};
      const ev = ep.evidence || {};
      // The bus's whole run around the clicked delay (server: episode.run), grouped
      // by trip. The clicked stop alone often holds a single sample, which read as
      // "the bus only sent one GPS ping" when it had reported all along its route.
      const run = ep.run && Array.isArray(ep.run.stops) && ep.run.stops.length ? ep.run : null;
      const trips = run && Array.isArray(run.trips) ? run.trips : [];
      const sum = run ? (run.summary || {}) : {};
      const bus = Array.isArray(ep.distinctVehicles) && ep.distinctVehicles.length === 1 ? ep.distinctVehicles[0] : '';
      const signed = v => (Number(v) > 0 ? `+${v}` : String(v));
      const hhmm = t => String(t || '').slice(0, 5);
      const range = sum.fromTime && sum.toTime ? ` (${hhmm(sum.fromTime)}–${hhmm(sum.toTime)})` : '';
      const stopsWord = n => (n === 1 ? this.t('dades.invStopOne') : this.t('dades.invStopMany', { n }));

      // What happened, in one plain sentence. Token colours only (light + dark).
      let headline;
      const dh = ep.deadheadReturn || null;
      if (ep.verdict === 'deadhead_return' && dh) {
        headline = {
          tone: 'var(--accent-warning)',
          title: this.esc(this.t('dades.invDeadheadTitle')),
          text: this.t('dades.invDeadheadText', {
            after: this._afterStop(dh.lastServedStop),
            lastTime: this.esc(dh.lastServedTime),
            bus: this.esc(dh.vehicleId),
            resumeStop: this.esc(dh.resumeStop),
            resumeTime: this.esc(dh.resumeTime)
          })
        };
      } else if (ep.verdict === 'backward_leg' && ep.backwardLeg) {
        const bl = ep.backwardLeg;
        headline = {
          tone: 'var(--accent-warning)',
          title: this.esc(this.t('dades.invBackwardTitle')),
          text: this.t('dades.invBackwardText', {
            after: this._afterStop(bl.lastServedStop),
            lastTime: this.esc(hhmm(bl.lastServedTime)),
            lastDelay: signed(bl.lastServedDelay),
            bus: this.esc(bl.vehicleId),
            lowestStop: this.esc(bl.lowestStop),
            steps: bl.stepsBack,
            visits: bl.visitCount,
            from: this.esc(hhmm(bl.fromTime)),
            to: this.esc(hhmm(bl.toTime))
          })
        };
      } else if (ep.tripRelink) {
        headline = {
          tone: 'var(--accent-warning)',
          title: this.esc(this.t('dades.invRelinkTitle')),
          text: this.t('dades.invRelinkText', {
            stop: this.esc(ep.tripRelink.stopName),
            before: ep.tripRelink.delayBefore,
            after: ep.tripRelink.delayAfter
          })
        };
      } else if (ep.verdict === 'delay_jump' && ep.delayJump) {
        const jp = ep.delayJump;
        headline = {
          tone: 'var(--accent-warning)',
          title: this.esc(this.t('dades.invJumpTitle')),
          text: this.t('dades.invJumpText', {
            bus: this.esc(jp.vehicleId),
            beforeDelay: signed(jp.delayBefore),
            beforeStop: this.esc(jp.beforeStop),
            beforeTime: this.esc(jp.beforeTime),
            afterDelay: signed(jp.delayAfter),
            jumpStop: this.esc(jp.jumpStop),
            jumpTime: this.esc(jp.jumpTime),
            elapsed: jp.elapsedMins
          })
        };
      } else if (!run) {
        headline = {
          tone: 'var(--text-muted)',
          title: this.esc(this.t('dades.invNoRunTitle')),
          text: this.esc(this.t('dades.invNoRunText'))
        };
      } else {
        const who = bus ? this.t('dades.invBus', { bus: this.esc(bus) }) : this.t('dades.invTheBus');
        const byPattern = {
          sustained: { tone: 'var(--accent-danger)', title: this.esc(this.t('dades.invPatSustainedTitle')), text: this.t('dades.invPatSustainedText', { who, min: signed(sum.minDelay), max: signed(sum.maxDelay), stops: this.esc(stopsWord(sum.stopCount)), range: this.esc(range) }) },
          building: { tone: 'var(--accent-danger)', title: this.esc(this.t('dades.invPatBuildingTitle')), text: this.t('dades.invPatBuildingText', { who, first: signed(sum.firstDelay), last: signed(sum.lastDelay), stops: this.esc(stopsWord(sum.stopCount)), range: this.esc(range) }) },
          recovering: { tone: 'var(--accent-warning)', title: this.esc(this.t('dades.invPatRecoveringTitle')), text: this.t('dades.invPatRecoveringText', { who, first: signed(sum.firstDelay), last: signed(sum.lastDelay), stops: this.esc(stopsWord(sum.stopCount)), range: this.esc(range) }) },
          variable: { tone: 'var(--accent-warning)', title: this.esc(this.t('dades.invPatVariableTitle')), text: this.t('dades.invPatVariableText', { who, min: signed(sum.minDelay), max: signed(sum.maxDelay), stops: this.esc(stopsWord(sum.stopCount)), range: this.esc(range) }) },
          isolated: { tone: 'var(--text-secondary)', title: this.esc(this.t('dades.invPatIsolatedTitle')), text: this.t('dades.invPatIsolatedText', { who }) }
        };
        headline = byPattern[sum.pattern] || byPattern.variable;
      }

      // The trip right after the clicked one, when the bus joined it mid-route: that
      // is why a large delay "disappears" from one stop to the next.
      const clickedTripIdx = trips.findIndex(t => t.isClickedTrip);
      const nextTrip = clickedTripIdx >= 0 ? trips[clickedTripIdx + 1] : null;
      const shortTurn = nextTrip && nextTrip.joinedMidRoute ? nextTrip : null;
      const shortTurnNote = shortTurn ? this._shortTurnNote(shortTurn, run.stops[shortTurn.startIndex].stopName) : '';

      // A deadhead return in the shown run: why the bus starts again so soon, why the
      // records in between do not count, and the wait it left on the skipped trip.
      const dhGap = dh && dh.unservedGap ? dh.unservedGap : null;
      const deadheadNote = dh
        ? `<div class="drilldown-callout">
            <strong>${this.esc(this.t('dades.invSkippedTitle'))}</strong>
            ${this.t('dades.invSkippedBody', {
              after: this._afterStop(dh.lastServedStop),
              lastTime: this.esc(dh.lastServedTime),
              lastDelay: signed(dh.lastServedDelay),
              dep: dh.skippedDeparture ? this.esc(this.t('dades.invSkippedDep', { time: dh.skippedDeparture })) : '',
              from: this.esc(dh.skippedFrom),
              to: this.esc(dh.skippedTo),
              opp: dh.oppositeTripMinutes,
              ret: dh.returnMinutes,
              resumeStop: this.esc(dh.resumeStop),
              resumeTime: this.esc(dh.resumeTime),
              phantoms: dh.phantoms.map(p => `${this.esc(p.stopName)} ${signed(p.delayMins)} min`).join(', ')
            })}
            ${dhGap ? this.esc(this.t('dades.invSkippedGap', {
              stop: dhGap.stopName,
              from: dhGap.fromTime,
              to: dhGap.toTime,
              mins: dhGap.minutes,
              headway: dhGap.plannedHeadwayMinutes ? this.t('dades.invSkippedHeadway', { n: dhGap.plannedHeadwayMinutes }) : ''
            })) : ''}
          </div>`
        : '';

      // Where the delay came from: back to the last stop without delay (often several
      // trips earlier), with the places where it grew most. Not for a record that is
      // not a real delay (deadhead return, trip relink).
      const origin = run && run.origin && ep.verdict !== 'deadhead_return' && ep.verdict !== 'delay_jump' && ep.verdict !== 'backward_leg' && !ep.tripRelink ? run.origin : null;
      const originPlace = e => {
        const span = `${this.esc(hhmm(e.fromTime))}–${this.esc(hhmm(e.toTime))}, ${signed(e.fromDelay)} → ${signed(e.toDelay)} min`;
        if (e.kind === 'between') return this.t('dades.invOriginBetween', { prev: this.esc(e.previousStop), stop: this.esc(e.stopName), span });
        if (e.kind === 'turn') return this.t('dades.invOriginTurn', { prev: this.esc(e.previousStop), stop: this.esc(e.stopName), span });
        return this.t('dades.invOriginAt', { stop: this.esc(e.stopName), span });
      };
      const originNote = origin && (origin.tripsBefore > 0 || origin.events.length)
        ? `<div class="drilldown-callout drilldown-origin">
            <strong>${this.esc(this.t('dades.invOriginTitle'))}</strong>
            ${origin.onTime
              ? this.t('dades.invOriginLastOnTime', {
                  time: this.esc(hhmm(origin.onTime.time)),
                  stop: this.esc(origin.onTime.stopName),
                  delay: signed(origin.onTime.delayMins),
                  before: origin.tripsBefore > 0 ? this.esc(origin.tripsBefore === 1 ? this.t('dades.invOriginPrevTrip') : this.t('dades.invOriginTripsBefore', { n: origin.tripsBefore })) : ''
                })
              : this.esc(this.t('dades.invOriginFirstAvail', { time: hhmm(origin.since.time), delay: signed(origin.since.delayMins) }))}
            ${origin.tripsBefore > 0 ? this.esc(this.t('dades.invOriginCascade')) : ''}
            ${origin.events.length ? this.t('dades.invOriginGrew', { places: origin.events.map(originPlace).join('; ') }) : this.esc(this.t('dades.invOriginGradual'))}
            <button type="button" class="btn-secondary btn-sm drilldown-jump">${this.esc(this.t('dades.invOriginJump'))}</button>
          </div>`
        : '';

      // Evidence, localized. The server's English verdictLabel stays in the API
      // for other consumers; the panel shows its own wording keyed on ep.verdict.
      const verdicts = {
        corroborated: ['var(--accent-live)', this.t('dades.verdictCorroborated'), this.t('dades.verdictCorroboratedText')],
        derived_only: ['var(--accent-regulating)', this.t('dades.verdictDerived'), this.t('dades.verdictDerivedText')],
        poll_inflated: ['var(--accent-warning)', this.t('dades.verdictPoll'), this.t('dades.verdictPollText')],
        unverifiable: ['var(--accent-danger)', this.t('dades.verdictUnverifiable'), this.t('dades.verdictUnverifiableText')],
        telemetry_anomaly: ['var(--text-muted)', this.t('dades.verdictAnomaly'), this.t('dades.verdictAnomalyText')],
        trip_relink: ['var(--accent-warning)', this.t('dades.invRelinkTitle'), this.t('dades.verdictRelinkText')],
        delay_jump: ['var(--accent-warning)', this.t('dades.invJumpTitle'), this.t('dades.verdictJumpText')],
        deadhead_return: ['var(--accent-warning)', this.t('dades.invDeadheadTitle'), this.t('dades.verdictDeadheadText')],
        backward_leg: ['var(--accent-warning)', this.t('dades.invBackwardTitle'), this.t('dades.verdictBackwardText')]
      };
      const [vTone, vTitle, vText] = verdicts[ep.verdict] || ['var(--text-primary)', this.t('dades.verdictNone'), ''];
      const busCell = Array.isArray(ep.distinctVehicles) && ep.distinctVehicles.length
        ? ep.distinctVehicles.map(v => `<span class="drilldown-bus-chip">${this.esc(v)}</span>`).join(' ')
        : ev.vehicleIdGapExplained
          ? `<span class="drilldown-fact-note">${this.esc(this.t('dades.invBusGapPre'))}</span>`
          : `<span class="u-text-danger">${this.esc(this.t('dades.invBusNoId'))}</span>`;
      const keptHours = Number(ev.snapshotRetentionHours) || 2;
      const endTs = ep.tripKey && Number.isFinite(Number(ep.tripKey.endTs)) ? Number(ep.tripKey.endTs) : null;
      const olderThanKept = endTs !== null && (Date.now() - endTs) > keptHours * 3600 * 1000;
      const gpsCell = ev.snapshotTrailPoints >= 2
        ? `<span class="u-text-live">${this.esc(this.t('dades.invGpsPoints', { n: ev.snapshotTrailPoints }))}</span>`
        : olderThanKept
          ? `<span>${this.esc(this.t('dades.invGpsExpired'))}</span><span class="drilldown-fact-note">${this.esc(this.t('dades.invGpsKept', { h: keptHours }))}</span>`
          : `<span class="u-text-warning">${this.esc(this.t('dades.invGpsNone'))}</span>`;
      summary.innerHTML = `
        <dl class="drilldown-facts">
          <div class="drilldown-fact"><dt>${this.esc(this.t('dades.invDtVerdict'))}</dt><dd><strong style="color:${vTone};">${this.esc(vTitle)}</strong><span class="drilldown-fact-note">${this.esc(vText)}</span></dd></div>
          <div class="drilldown-fact"><dt>${this.esc(this.t('dades.invDtBus'))}</dt><dd>${busCell}</dd></div>
          ${ep.vehicleAmbiguous ? `<div class="drilldown-fact"><dt>${this.esc(this.t('dades.invDtWarn'))}</dt><dd class="u-text-warning">${this.esc(this.t('dades.invAmbiguous'))}</dd></div>` : ''}
          <div class="drilldown-fact"><dt>${this.esc(this.t('dades.invDtSchedTime'))}</dt><dd>${this._timesProvenanceLabel(ep.timesProvenance || ev.timesProvenance)}</dd></div>
          <div class="drilldown-fact"><dt>${this.esc(this.t('dades.invDtGps'))}</dt><dd>${gpsCell}</dd></div>
        </dl>
      `;

      const runRows = run
        ? run.stops
        : (ep.rawRows || []).map(r => ({
          stopName: r.stopName, direction: r.direction, time: String(r.formattedDate || '').slice(11, 19),
          delayMins: r.delayMins, isRealTime: r.isRealTime, scheduledTime: r.scheduledTime, actualTime: r.actualTime,
          timesProvenance: r.timesProvenance, isClicked: true, newTrip: false
        }));
      // One header row per trip: where it was going, when, and how its delay moved.
      const tripByStart = new Map(trips.map((t, i) => [t.startIndex, { ...t, order: i }]));
      const tripHeader = (idx) => {
        const t = tripByStart.get(idx);
        if (!t) return '';
        if (t.isDeadhead) {
          return `
          <tr class="drilldown-trip-row is-deadhead${t.isClickedTrip ? ' is-clicked-trip' : ''}">
            <th colspan="5" scope="colgroup">
              <span class="drilldown-trip-name">${this.esc(this.t(t.phantomKind === 'backward' ? 'dades.invBackwardTitle' : 'dades.invDeadheadTitle'))}</span>
              <span class="drilldown-trip-meta">${this.esc(hhmm(t.fromTime))}–${this.esc(hhmm(t.toTime))}</span>
              <span class="drilldown-trip-join">${this.esc(this.t(t.phantomKind === 'backward' ? 'dades.invTripBackwardDesc' : 'dades.invTripDeadheadDesc'))}</span>
            </th>
          </tr>`;
        }
        const delays = t.firstDelay === t.lastDelay ? `${signed(t.firstDelay)} min` : `${signed(t.firstDelay)} → ${signed(t.lastDelay)} min`;
        const join = t.joinedMidRoute
          ? `<span class="drilldown-trip-join">${this.esc(this.t('dades.invTripJoined', {
              n: t.joinedMidRoute.skippedCount,
              span: t.joinedMidRoute.firstSkipped ? ` (${t.joinedMidRoute.firstSkipped} → ${t.joinedMidRoute.lastSkipped})` : ''
            }))}</span>`
          : '';
        return `
          <tr class="drilldown-trip-row${t.isClickedTrip ? ' is-clicked-trip' : ''}">
            <th colspan="5" scope="colgroup">
              <span class="drilldown-trip-name">${this.esc(this.t(t.order > 0 ? 'dades.invTripNew' : 'dades.invTripFirst'))}${t.towards ? this.esc(this.t('dades.invTripTowards', { dest: t.towards })) : ''}</span>
              <span class="drilldown-trip-meta">${this.esc(hhmm(t.fromTime))}–${this.esc(hhmm(t.toTime))} · ${delays}</span>
              ${join}
            </th>
          </tr>`;
      };
      // One row per stop visit, five fixed columns (see .drilldown-samples-table).
      const rowsHtml = runRows.map((s, idx) => {
        const header = tripHeader(idx);
        const times = s.scheduledTime && s.actualTime
          ? `${this.esc(hhmm(s.scheduledTime))} → ${this.esc(hhmm(s.actualTime))}${s.timesProvenance === 'derived_timetable_backfill' ? ' ≈' : ''}`
          : '—';
        const delayClass = s.phantom ? 'is-phantom' : (s.delayMins >= 20 ? 'is-high' : (s.delayMins >= 5 ? 'is-mid' : 'is-low'));
        const rowClass = [s.isClicked ? 'is-clicked' : '', s.phantom ? 'is-phantom' : '', s.originStart ? 'is-origin-start' : ''].filter(Boolean).join(' ');
        return `${header}
          <tr class="${rowClass}">
            <td class="drilldown-cell-time"${s.lastTime && s.lastTime !== s.time ? ` title="${this.esc(this.t('dades.invFirstRegTip', { time: hhmm(s.time) }))}"` : ''}>${this.esc(hhmm(s.lastTime || s.time))}</td>
            <td class="drilldown-cell-delay"><span class="drilldown-delay ${delayClass}">${signed(s.delayMins)} min</span>${s.delayGrowth ? ` <span class="drilldown-growth" title="${this.esc(this.t('dades.invGrowthTip', { n: s.delayGrowth }))}">▲${s.delayGrowth}</span>` : ''}</td>
            <td class="drilldown-cell-stop">${this.esc(s.stopName || '—')}${s.isClicked ? ` <span class="drilldown-clicked-tag">${this.esc(this.t('dades.invTagClicked'))}</span>` : ''}${s.originStart ? ` <span class="drilldown-origin-tag">${this.esc(this.t('dades.invTagOrigin'))}</span>` : ''}</td>
            <td class="drilldown-cell-times">${times}</td>
            <td class="drilldown-cell-src">${this.esc(this.t(s.isRealTime ? 'dades.viewSignalCompact' : 'dades.sigEst'))}</td>
          </tr>`;
      }).join('');
      const tripLink = this._matchIncidentTrip(ep);
      const clicked = runRows.find(s => s.isClicked) || null;
      const ctxDetail = ep.verdict === 'deadhead_return'
        ? this.t('dades.invContextDeadhead', { d: signed(ep.peakDelayMins) })
        : ep.verdict === 'delay_jump'
          ? this.t('dades.invContextJump', { d: signed(ep.peakDelayMins) })
          : ep.verdict === 'backward_leg'
            ? this.t('dades.invContextBackward', { d: signed(ep.peakDelayMins) })
            : this.t('dades.invContextMax', { d: signed(ep.peakDelayMins) });
      content.innerHTML = `
        <div class="drilldown-headline" style="--tone:${headline.tone};">
          <div class="drilldown-headline-title">${headline.title}</div>
          <p class="drilldown-headline-text">${headline.text}</p>
        </div>
        ${originNote}
        ${shortTurnNote}
        ${deadheadNote}
        <p class="drilldown-context">
          ${this.t('dades.invContextStop', {
            stop: this.esc(clicked ? clicked.stopName : (data.stopName || stopName)),
            at: clicked && clicked.time ? this.esc(this.t('dades.invContextAt', { time: hhmm(clicked.time) })) : '',
            detail: this.esc(ctxDetail),
            below: run ? this.esc(this.t('dades.invContextBelow', { from: hhmm(runRows[0].time), to: hhmm(runRows[runRows.length - 1].time) })) : ''
          })}
        </p>
        ${tripLink}
        ${this.renderAccessibleTable({
          className: 'drilldown-samples-table',
          caption: this.t('dades.invPanelTitle'),
          columns: ['Pas', 'Retard', 'Parada', 'Teòric → Real', 'Senyal'],
          rowsHtml: rowsHtml || `<tr><td colspan="5" class="u-text-muted">${this.esc(this.t('dades.invNoRows'))}</td></tr>`,
          scrollable: true,
          wrapperClass: 'drilldown-table-scroll'
        })}
        <p class="drilldown-legend">${this.esc(this.t('dades.invLegend'))}</p>
      `;
      this.initObservatoriTableScrolls();
      const thKeys = ['dades.invColPass', 'dades.invColDelay', 'dades.invColStop', 'dades.invColTimes', 'dades.invColSignal'];
      content.querySelectorAll('.drilldown-samples-table thead th[scope="col"]').forEach((th, idx) => {
        if (thKeys[idx]) th.textContent = this.t(thKeys[idx]);
      });
      // Show the clicked trip from its header row, directly under the sticky column header.
      const scroller = content.querySelector('.drilldown-table-scroll');
      const anchorRow = content.querySelector('tr.is-clicked-trip') || content.querySelector('tr.is-clicked');
      const headRow = content.querySelector('.drilldown-samples-table thead tr');
      if (scroller && anchorRow) scroller.scrollTop = Math.max(0, anchorRow.offsetTop - (headRow ? headRow.offsetHeight : 0));
      // "Veure-ho a la taula": scroll up to where the delay began, with its trip header.
      let originRow = content.querySelector('tr.is-origin-start') || content.querySelector('.drilldown-samples-table tbody tr');
      if (originRow && originRow.previousElementSibling && originRow.previousElementSibling.classList.contains('drilldown-trip-row')) originRow = originRow.previousElementSibling;
      const jump = content.querySelector('.drilldown-jump');
      if (jump && scroller && originRow) {
        jump.addEventListener('click', () => {
          scroller.scrollTop = Math.max(0, originRow.offsetTop - (headRow ? headRow.offsetHeight : 0));
        });
      }
    },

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
    },

    /** Localized label for the server-side times_provenance classification. */
    _timesProvenanceLabel(provenance) {
      switch (provenance) {
        case 'observed': return `<span class="u-text-live">${this.esc(this.t('dades.provObserved'))}</span>`;
        case 'derived_timetable': return `<span class="u-text-secondary">${this.esc(this.t('dades.provDerived'))}</span>`;
        case 'derived_timetable_backfill': return `<span class="u-text-warning">${this.esc(this.t('dades.provBackfill'))}</span>`;
        case 'mixed': return `<span class="u-text-secondary">${this.esc(this.t('dades.provMixed'))}</span>`;
        default: return `<span class="u-text-muted">${this.esc(this.t('dades.provNone'))}</span>`;
      }
    }
  });
})();
