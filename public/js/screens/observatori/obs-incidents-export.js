/**
 * Observatori edge-case debug table and clipboard report exporters.
 */
(() => {
  'use strict';

  const STAMP_FORMAT_OPTIONS = {
    timeZone: 'Europe/Madrid',
    day: '2-digit',
    month: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23'
  };
  const _stampFormatters = new Map();

  function getStampFormatter(locale) {
    let fmt = _stampFormatters.get(locale);
    if (!fmt) {
      fmt = new Intl.DateTimeFormat(locale, STAMP_FORMAT_OPTIONS);
      _stampFormatters.set(locale, fmt);
    }
    return fmt;
  }

  Object.assign(globalThis.ObservatoriApp.prototype, {
    /** "02/10 18:23" (Madrid) of an epoch-ms timestamp, '' when it is not one. */
    _stampOf(ts) {
      const n = Number(ts);
      return Number.isFinite(n) && n > 0
        ? getStampFormatter(this.locale()).format(n).replace(',', '')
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
      const kindKeys = Object.keys(kinds);
      const countByKind = Object.create(null);
      for (const k of kindKeys) countByKind[k] = 0;
      for (const c of list) {
        if (c && Object.prototype.hasOwnProperty.call(countByKind, c.kind)) {
          countByKind[c.kind]++;
        }
      }
      const chips = kindKeys.map(k => `<span class="edge-kind edge-kind-${k}" title="${this.esc(kinds[k][1])}">${this.esc(kinds[k][0])} <strong>${countByKind[k]}</strong></span>`).join('');
      const rows = list.map(c => {
        const [label, meaning] = kinds[c.kind] || [c.kind, ''];
        const beforeDelay = this.formatSignedDelay(c.delayBefore, '', { empty: '' });
        const afterDelay = this.formatSignedDelay(c.delayAfter, '', { empty: '' });
        const delay = !beforeDelay
          ? '—'
          : (!afterDelay || afterDelay === beforeDelay
            ? this.formatSignedDelay(c.delayBefore)
            : `${beforeDelay} → ${this.formatSignedDelay(c.delayAfter)}`);
        return `
          <tr>
            <td><span class="edge-kind edge-kind-${this.esc(c.kind)}" title="${this.esc(meaning)}">${this.esc(label)}</span></td>
            <td>${this.esc(c.lineCode)}</td>
            <td>${this.esc(c.vehicleId || '—')}</td>
            <td class="edge-when">${this.esc(this._stampOf(c.fromTs))} → ${this.esc(this._stampOf(c.toTs))}</td>
            <td>${this.esc(c.fromStop || '—')} → ${this.esc(c.toStop || '—')}</td>
            <td class="edge-delay">${this.esc(delay)}</td>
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

    _renderInvestigationSection(investigationList, selectedHours, options = {}) {
      const wrapperClass = options.standalone ? 'inc-investigation-section inc-investigation-section--standalone' : 'inc-investigation-section';
      const statusBadgeHtml = `
        <span class="inc-status-pending">
          ${this.esc(this.t('dades.incStatusPending'))}
        </span>
      `;
      return `
        <div class="${wrapperClass}" id="section-investigation-incidents">
          <div class="inc-section-head">
            <div>
              <span class="chip chip-plain chip-danger">${this.esc(this.t('dades.incInvBadge'))}</span>
              <h4 class="inc-section-title">
                ${this.esc(this.t('dades.incInvTitle', { n: investigationList.length }))}
              </h4>
              <p class="inc-section-desc">
                ${this.t('dades.incInvDesc')}
              </p>
            </div>
            ${investigationList.length > 0 ? `
              <button type="button" class="btn-report-action btn-report-investigation" id="btn-copy-investigation-report" title="${this.esc(this.t('dades.incInvCopyTip'))}">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                <span>${this.esc(this.t('dades.incInvCopyBtn'))}</span>
              </button>
            ` : ''}
          </div>

          ${investigationList.length === 0 ? `
            <div class="inc-empty-box">
              ${this.esc(this.t('dades.incInvEmpty', { h: selectedHours }))}
            </div>
          ` : `
            ${this.renderAccessibleTable({
              className: 'observatori-table',
              caption: this.t('dades.incInvTitle', { n: investigationList.length }),
              columns: [
                { label: '#', className: 'inc-col-rank' },
                this.t('dades.incColDelaySent'),
                this.t('dades.contrastColLine'),
                this.t('dades.incColStop'),
                this.t('dades.incColDateTime'),
                this.t('dades.incColStatus'),
                { label: this.t('dades.invColSignal'), className: 'inc-col-signal', title: this.t('dades.incColSignalTip') },
                { label: this.t('dades.incColMap'), className: 'inc-col-center' }
              ],
              rowsHtml: investigationList.map((inc, i) => this._renderIncidentRow(inc, i, {
                delayColor: 'var(--accent-danger)',
                contextHtml: statusBadgeHtml,
                gpsTooltipKey: 'dades.incSigTipGps',
                estTooltipKey: 'dades.incSigTipEstShort'
              })).join(''),
              scrollable: true
            })}
          `}
        </div>
      `;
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
      return window.TransitUtils.copyTextWithFeedback(text, '#btn-copy-edge-cases', {
        feedbackText: this.t('dades.copied'),
        durationMs: 2500,
        promptLabel: this.t('dades.copyTablePrompt')
      });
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

      return window.TransitUtils.copyTextWithFeedback(text, '#btn-copy-anomalies-report', {
        feedbackHtml: `<span>${this.esc(this.t('dades.copiedClip'))}</span>`,
        durationMs: 3000,
        promptLabel: this.t('dades.copyAnomPrompt')
      });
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

      return window.TransitUtils.copyTextWithFeedback(text, '#btn-copy-investigation-report', {
        feedbackHtml: `<span>${this.esc(this.t('dades.copiedClip'))}</span>`,
        durationMs: 3000,
        promptLabel: this.t('dades.copyInvPrompt')
      });
    }
  });
})();
