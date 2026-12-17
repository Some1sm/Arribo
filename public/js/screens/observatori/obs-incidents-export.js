/**
 * Observatori edge-case debug table and clipboard report exporters.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    /** "02/10 18:23" (Madrid) of an epoch-ms timestamp, '' when it is not one. */
    _stampOf(ts) {
      const n = Number(ts);
      return Number.isFinite(n) && n > 0
        ? new Date(n).toLocaleString(this.locale(), { timeZone: 'Europe/Madrid', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).replace(',', '')
        : '';
    },

    /** The kinds in the edge-case table: label and one-line meaning. */
    _edgeCaseKinds() {
      return {
        relink: [this.t('dades.ecRelink'), this.t('dades.ecRelinkDesc')],
        deadhead_return: [this.t('dades.invDeadheadTitle'), this.t('dades.ecDeadheadDesc')],
        delay_jump: [this.t('dades.ecJump'), this.t('dades.ecJumpDesc')],
        backward_leg: [this.t('dades.ecBackward'), this.t('dades.ecBackwardDesc')],
        trip_change: [this.t('dades.ecTripChange'), this.t('dades.ecTripChangeDesc')]
      };
    },

    /** The detail column of one edge case, as plain text. */
    _edgeCaseDetail(c) {
      const d = c.detail || {};
      switch (c.kind) {
        case 'relink': return this.t('dades.ecDetRelink', { samples: d.samples || 0, stops: d.stops || 0 });
        case 'deadhead_return': return this.t('dades.ecDetDeadhead', { ret: d.returnMinutes, opp: d.oppositeTripMinutes, records: d.records || 0 });
        case 'delay_jump': return this.t('dades.ecDetJump', { elapsed: d.elapsedMins, samples: d.samples || 0 });
        case 'backward_leg': return this.t('dades.ecDetBackward', { steps: d.stepsBack, visits: d.visits });
        case 'trip_change': return this.t('dades.ecDetTripChange', { mins: d.silentMinutes });
        default: return '';
      }
    },

    /** The signal column: did the bus lose GPS in the silence that needs explaining? */
    _edgeCaseSignal(c) {
      switch (c.signal) {
        case 'lost': return this.t('dades.ecSigLost', { sec: c.signalGapSec });
        case 'feed_stalled': return this.t('dades.ecSigStalled');
        case 'terminal': return this.t('dades.ecSigTerminal');
        case 'kept': return this.t('dades.ecSigKept');
        default: return this.t('dades.dhFleetLineNoData');
      }
    },

    /** The GPS column: positions stored around the case, or why there are none. */
    _edgeCaseGps(c, keptHours) {
      if (c.gpsPoints > 0) return this.t('dades.ecGpsPoints', { n: c.gpsPoints });
      return c.gpsExpired ? this.t('dades.ecGpsExpired', { h: keptHours }) : this.t('dades.ecGpsNone');
    },

    /**
     * The debug table at the bottom of the incidents view: every moment where the
     * operator's data does not fit what a bus can do, one row each, with how many
     * stored GPS positions surround it and a button to investigate. Styles live in
     * classes (the design-system ratchet counts inline styles).
     */
    _renderEdgeCaseTable(data) {
      const list = Array.isArray(data && data.edgeCases) ? data.edgeCases : [];
      const kinds = this._edgeCaseKinds();
      const keptHours = Number(data && data.snapshotRetentionHours) || 6;
      const counts = Object.keys(kinds).map(k => [k, list.filter(c => c.kind === k).length]);
      const chips = counts.map(([k, n]) => `<span class="edge-kind edge-kind-${k}" title="${this.esc(kinds[k][1])}">${this.esc(kinds[k][0])} <strong>${n}</strong></span>`).join('');
      const rows = list.map(c => {
        const [label, meaning] = kinds[c.kind] || [c.kind, ''];
        const delay = c.delayBefore === null ? '—' : (c.delayAfter === null || c.delayAfter === c.delayBefore ? `+${c.delayBefore}` : `+${c.delayBefore} → ${c.delayAfter > 0 ? '+' : ''}${c.delayAfter}`);
        return `
          <tr>
            <td><span class="edge-kind edge-kind-${this.esc(c.kind)}" title="${this.esc(meaning)}">${this.esc(label)}</span></td>
            <td>${this.esc(c.lineCode)}</td>
            <td>${this.esc(c.vehicleId || '—')}</td>
            <td class="edge-when">${this.esc(this._stampOf(c.fromTs))} → ${this.esc(this._stampOf(c.toTs))}</td>
            <td>${this.esc(c.fromStop || '—')} → ${this.esc(c.toStop || '—')}</td>
            <td class="edge-delay">${this.esc(delay)} min</td>
            <td>${this.esc(this._edgeCaseDetail(c))}</td>
            <td class="edge-gps ${c.gpsPoints > 0 ? 'has-gps' : ''}">${this.esc(this._edgeCaseGps(c, keptHours))}</td>
            <td class="edge-signal edge-signal-${this.esc(c.signal || 'unknown')}">${this.esc(this._edgeCaseSignal(c))}</td>
            <td>
              <button type="button" class="btn-investigate-incident" data-investigate-line="${this.esc(c.lineCode)}" data-investigate-stop="${this.esc(c.stop)}" data-investigate-vehicle="${this.esc(c.vehicleId)}" data-investigate-at="${c.at || ''}" title="${this.esc(this.t('dades.ecInvTip'))}">
                <span>${this.esc(this.t('dades.incBtnInv'))}</span>
              </button>
            </td>
          </tr>`;
      }).join('');
      const capText = list.length >= 150 ? this.t('dades.ecNoteCap') : '';
      return `
        <section class="edge-cases" id="edge-cases-table" aria-labelledby="edge-cases-title">
          <div class="edge-cases-head">
            <div>
              <h4 id="edge-cases-title">${this.esc(this.t('dades.ecTitle'))}</h4>
              <p class="edge-cases-note">${this.esc(this.t('dades.ecNote', { h: keptHours, cap: capText }))}</p>
            </div>
            ${list.length ? `<button type="button" class="btn-secondary btn-sm" id="btn-copy-edge-cases" title="${this.esc(this.t('dades.ecCopyTip'))}">${this.esc(this.t('dades.ecCopyBtn'))}</button>` : ''}
          </div>
          <div class="edge-kinds">${chips}</div>
          ${list.length === 0 ? `<p class="edge-cases-note">${this.esc(this.t('dades.ecEmpty'))}</p>` : `
          ${this.renderAccessibleTable({
            className: 'observatori-table edge-cases-table',
            caption: this.t('dades.ecTitle'),
            columns: [
              this.t('dades.ecColCase'),
              this.t('dades.contrastColLine'),
              this.t('dades.invDtBus'),
              this.t('dades.ecColWhen'),
              this.t('dades.ecColStops'),
              this.t('dades.invColDelay'),
              this.t('dades.ecColDetail'),
              this.t('dades.viewSignalCompact'),
              this.t('dades.invColSignal'),
              { label: this.t('dades.ecColAction'), srOnly: true }
            ],
            rowsHtml: rows,
            scrollable: true
          })}`}
        </section>`;
    },

    /** Copy the edge-case table as tab-separated text. */
    copyEdgeCases() {
      const list = this.lastIncidentData && Array.isArray(this.lastIncidentData.edgeCases) ? this.lastIncidentData.edgeCases : [];
      if (!list.length) return;
      const kinds = this._edgeCaseKinds();
      const keptHours = Number(this.lastIncidentData.snapshotRetentionHours) || 6;
      const lines = [this.t('dades.ecTsvHeaders')];
      for (const c of list) {
        lines.push([
          (kinds[c.kind] || [c.kind])[0], c.lineCode, c.vehicleId, this._stampOf(c.fromTs), this._stampOf(c.toTs), c.fromStop, c.toStop,
          c.delayBefore === null ? '' : c.delayBefore, c.delayAfter === null ? '' : c.delayAfter, this._edgeCaseDetail(c), this._edgeCaseGps(c, keptHours), this._edgeCaseSignal(c)
        ].join('\t'));
      }
      const text = lines.join('\n');
      const btn = document.getElementById('btn-copy-edge-cases');
      const done = () => {
        if (!btn) return;
        const orig = btn.textContent;
        btn.textContent = this.t('dades.copied');
        setTimeout(() => { btn.textContent = orig; }, 2500);
      };
      const promptMsg = this.t('dades.copyTablePrompt');
      if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        navigator.clipboard.writeText(text).then(done).catch(() => prompt(promptMsg, text));
      } else {
        prompt(promptMsg, text);
      }
    },

    copyAnomaliesReport() {
      if (!this.lastIncidentData || !Array.isArray(this.lastIncidentData.telemetryAnomalies)) return;
      const list = this.lastIncidentData.telemetryAnomalies;
      if (list.length === 0) return;

      const lineLabel = (!this._currentIncidentLine || this._currentIncidentLine === 'all')
        ? this.t('dades.gpsAllLines')
        : this._currentIncidentLine;
      let text = `${this.t('dades.repAnomHead')}\n`;
      text += `${this.t('dades.repPeriodLine', { h: this._currentIncidentHours || 168, line: lineLabel })}\n`;
      text += `${this.t('dades.repExtracted', { date: new Date().toLocaleString(this.locale()) })}\n`;
      text += `${this.t('dades.repAnomTotal', { n: list.length })}\n\n`;
      text += `${this.t('dades.repAnomDesc')}\n\n`;
      text += `${this.t('dades.repAnomList')}\n`;

      list.forEach((item, idx) => {
        const sig = item.isRealTime ? this.t('dades.viewSignalCompact') : this.t('dades.repSigEst');
        const isMaint = item.anomalyType === 'maintenance' || (item.anomalyType !== 'startup_sae' && item.anomalyType !== 'trip_relink' && item.anomalyType !== 'deadhead_return' && item.anomalyType !== 'delay_jump' && item.anomalyType !== 'backward_leg');
        const stopInfo = isMaint ? this.t('dades.repAnomMaint') : this.t('dades.repAnomStop', { stop: item.stopName });
        const busTag = item.vehicleId && !item.vehicleId.toLowerCase().endsWith('bus') ? ` | Bus #${item.vehicleId.replace(/^mataro_\w+_/i, '')}` : '';
        text += `${this.t('dades.repAnomItem', {
          idx: idx + 1,
          line: item.lineCode,
          date: item.formattedDate,
          stopInfo,
          delay: item.delayMins,
          cause: item.trafficTag || item.diagnosticBadge || this.t('dades.incAnomFallback'),
          busTag,
          sig
        })}\n`;
      });

      text += `\n${this.t('dades.repAnomFoot')}`;

      const finish = () => {
        const btn = document.getElementById('btn-copy-anomalies-report');
        if (btn) {
          const orig = btn.innerHTML;
          btn.innerHTML = `<span>${this.esc(this.t('dades.copiedClip'))}</span>`;
          setTimeout(() => { btn.innerHTML = orig; }, 3000);
        }
      };
      const promptMsg = this.t('dades.copyAnomPrompt');

      if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        navigator.clipboard.writeText(text).then(finish).catch(() => {
          prompt(promptMsg, text);
        });
      } else {
        prompt(promptMsg, text);
      }
    },

    copyInvestigationReport() {
      if (!this.lastIncidentData || !Array.isArray(this.lastIncidentData.investigationIncidents)) return;
      const list = this.lastIncidentData.investigationIncidents;
      if (list.length === 0) return;

      const lineLabel = (!this._currentIncidentLine || this._currentIncidentLine === 'all')
        ? this.t('dades.gpsAllLines')
        : this._currentIncidentLine;
      let text = `${this.t('dades.repInvHead')}\n`;
      text += `${this.t('dades.repPeriodLine', { h: this._currentIncidentHours || 168, line: lineLabel })}\n`;
      text += `${this.t('dades.repExtracted', { date: new Date().toLocaleString(this.locale()) })}\n`;
      text += `${this.t('dades.repInvTotal', { n: list.length })}\n\n`;
      text += `${this.t('dades.repInvDesc')}\n\n`;
      text += `${this.t('dades.repInvList')}\n`;

      list.forEach((item, idx) => {
        const sig = item.isRealTime ? this.t('dades.viewSignalCompact') : this.t('dades.repSigEst');
        const busTag = item.vehicleId && !item.vehicleId.toLowerCase().endsWith('bus') ? ` | Bus #${item.vehicleId.replace(/^mataro_\w+_/i, '')}` : '';
        text += `${this.t('dades.repInvItem', {
          idx: idx + 1,
          line: item.lineCode,
          date: item.formattedDate,
          stop: item.stopName,
          delay: item.delayMins,
          busTag,
          sig
        })}\n`;
      });

      text += `\n${this.t('dades.repInvFoot')}`;

      const finish = () => {
        const btn = document.getElementById('btn-copy-investigation-report');
        if (btn) {
          const orig = btn.innerHTML;
          btn.innerHTML = `<span>${this.esc(this.t('dades.copiedClip'))}</span>`;
          setTimeout(() => { btn.innerHTML = orig; }, 3000);
        }
      };
      const promptMsg = this.t('dades.copyInvPrompt');

      if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        navigator.clipboard.writeText(text).then(finish).catch(() => {
          prompt(promptMsg, text);
        });
      } else {
        prompt(promptMsg, text);
      }
    }
  });
})();
