/**
 * Observatori edge-case debug table and clipboard report exporters controller.
 */

export class ObsIncidentsExportController {
  constructor(app) {
    this.app = app;
  }

  _stampOf(ts) {
    const n = Number(ts);
    return Number.isFinite(n) && n > 0
      ? new Date(n).toLocaleString(this.app.locale(), { timeZone: 'Europe/Madrid', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).replace(',', '')
      : '';
  }

  _edgeCaseKinds() {
    const app = this.app;
    return {
      relink: [app.t('dades.ecRelink'), app.t('dades.ecRelinkDesc')],
      deadhead_return: [app.t('dades.ecDeadhead'), app.t('dades.ecDeadheadDesc')],
      delay_jump: [app.t('dades.ecJump'), app.t('dades.ecJumpDesc')],
      backward_leg: [app.t('dades.ecBackward'), app.t('dades.ecBackwardDesc')],
      trip_change: [app.t('dades.ecTripChange'), app.t('dades.ecTripChangeDesc')]
    };
  }

  _edgeCaseDetail(c) {
    const app = this.app;
    const d = c.detail || {};
    switch (c.kind) {
      case 'relink': return app.t('dades.ecDetRelink', { samples: d.samples || 0, stops: d.stops || 0 });
      case 'deadhead_return': return app.t('dades.ecDetDeadhead', { ret: d.returnMinutes, opp: d.oppositeTripMinutes, records: d.records || 0 });
      case 'delay_jump': return app.t('dades.ecDetJump', { elapsed: d.elapsedMins, samples: d.samples || 0 });
      case 'backward_leg': return app.t('dades.ecDetBackward', { steps: d.stepsBack, visits: d.visits });
      case 'trip_change': return app.t('dades.ecDetTripChange', { mins: d.silentMinutes });
      default: return '';
    }
  }

  _edgeCaseSignal(c) {
    const app = this.app;
    switch (c.signal) {
      case 'lost': return app.t('dades.ecSigLost', { sec: c.signalGapSec });
      case 'feed_stalled': return app.t('dades.ecSigStalled');
      case 'terminal': return app.t('dades.ecSigTerminal');
      case 'kept': return app.t('dades.ecSigKept');
      default: return app.t('dades.ecSigUnknown');
    }
  }

  _edgeCaseGps(c, keptHours) {
    const app = this.app;
    if (c.gpsPoints > 0) return app.t('dades.ecGpsPoints', { n: c.gpsPoints });
    return c.gpsExpired ? app.t('dades.ecGpsExpired', { h: keptHours }) : app.t('dades.ecGpsNone');
  }

  _renderEdgeCaseTable(data) {
    const app = this.app;
    const list = Array.isArray(data && data.edgeCases) ? data.edgeCases : [];
    const kinds = this._edgeCaseKinds();
    const keptHours = Number(data && data.snapshotRetentionHours) || 6;
    const counts = Object.keys(kinds).map(k => [k, list.filter(c => c.kind === k).length]);
    const chips = counts.map(([k, n]) => `<span class="edge-kind edge-kind-${k}" title="${app.esc(kinds[k][1])}">${app.esc(kinds[k][0])} <strong>${n}</strong></span>`).join('');
    const rows = list.map(c => {
      const [label, meaning] = kinds[c.kind] || [c.kind, ''];
      const delay = c.delayBefore === null ? '—' : (c.delayAfter === null || c.delayAfter === c.delayBefore ? `+${c.delayBefore}` : `+${c.delayBefore} → ${c.delayAfter > 0 ? '+' : ''}${c.delayAfter}`);
      return `
        <tr>
          <td><span class="edge-kind edge-kind-${app.esc(c.kind)}" title="${app.esc(meaning)}">${app.esc(label)}</span></td>
          <td>${app.esc(c.lineCode)}</td>
          <td>${app.esc(c.vehicleId || '—')}</td>
          <td class="edge-when">${app.esc(this._stampOf(c.fromTs))} → ${app.esc(this._stampOf(c.toTs))}</td>
          <td>${app.esc(c.fromStop || '—')} → ${app.esc(c.toStop || '—')}</td>
          <td class="edge-delay">${app.esc(delay)} min</td>
          <td>${app.esc(this._edgeCaseDetail(c))}</td>
          <td class="edge-gps ${c.gpsPoints > 0 ? 'has-gps' : ''}">${app.esc(this._edgeCaseGps(c, keptHours))}</td>
          <td class="edge-signal edge-signal-${app.esc(c.signal || 'unknown')}">${app.esc(this._edgeCaseSignal(c))}</td>
          <td>
            <button type="button" class="btn-investigate-incident" data-investigate-line="${app.esc(c.lineCode)}" data-investigate-stop="${app.esc(c.stop)}" data-investigate-vehicle="${app.esc(c.vehicleId)}" data-investigate-at="${c.at || ''}" title="${app.esc(app.t('dades.ecInvTip'))}">
              <span>${app.esc(app.t('dades.incBtnInv'))}</span>
            </button>
          </td>
        </tr>`;
    }).join('');
    const capText = list.length >= 150 ? app.t('dades.ecNoteCap') : '';
    return `
      <section class="edge-cases" id="edge-cases-table" aria-labelledby="edge-cases-title">
        <div class="edge-cases-head">
          <div>
            <h4 id="edge-cases-title">${app.esc(app.t('dades.ecTitle'))}</h4>
            <p class="edge-cases-note">${app.esc(app.t('dades.ecNote', { h: keptHours, cap: capText }))}</p>
          </div>
          ${list.length ? `<button type="button" class="btn-secondary btn-sm" id="btn-copy-edge-cases" title="${app.esc(app.t('dades.ecCopyTip'))}">${app.esc(app.t('dades.ecCopyBtn'))}</button>` : ''}
        </div>
        <div class="edge-kinds">${chips}</div>
        ${list.length === 0 ? `<p class="edge-cases-note">${app.esc(app.t('dades.ecEmpty'))}</p>` : `
        ${app.renderAccessibleTable({
          className: 'observatori-table edge-cases-table',
          caption: app.t('dades.ecTitle'),
          columns: [
            app.t('dades.ecColCase'),
            app.t('dades.colLine'),
            app.t('dades.ecColBus'),
            app.t('dades.ecColWhen'),
            app.t('dades.ecColStops'),
            app.t('dades.incColDelay'),
            app.t('dades.ecColDetail'),
            app.t('dades.ecColGps'),
            app.t('dades.incColSignal'),
            { label: app.t('dades.ecColAction'), srOnly: true }
          ],
          rowsHtml: rows,
          scrollable: true
        })}`}
      </section>`;
  }

  copyEdgeCases() {
    const app = this.app;
    const list = app.lastIncidentData && Array.isArray(app.lastIncidentData.edgeCases) ? app.lastIncidentData.edgeCases : [];
    if (!list.length) return;
    const kinds = this._edgeCaseKinds();
    const keptHours = Number(app.lastIncidentData.snapshotRetentionHours) || 6;
    const lines = [app.t('dades.ecTsvHeaders')];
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
      btn.textContent = app.t('dades.copied');
      setTimeout(() => { btn.textContent = orig; }, 2500);
    };
    const promptMsg = app.t('dades.copyTablePrompt');
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(text).then(done).catch(() => prompt(promptMsg, text));
    } else {
      prompt(promptMsg, text);
    }
  }

  copyAnomaliesReport() {
    const app = this.app;
    if (!app.lastIncidentData || !Array.isArray(app.lastIncidentData.telemetryAnomalies)) return;
    const list = app.lastIncidentData.telemetryAnomalies;
    if (list.length === 0) return;

    const lineLabel = (!app._currentIncidentLine || app._currentIncidentLine === 'all')
      ? app.t('dades.allLines')
      : app._currentIncidentLine;
    let text = `${app.t('dades.repAnomHead')}\n`;
    text += `${app.t('dades.repPeriodLine', { h: app._currentIncidentHours || 168, line: lineLabel })}\n`;
    text += `${app.t('dades.repExtracted', { date: new Date().toLocaleString(app.locale()) })}\n`;
    text += `${app.t('dades.repAnomTotal', { n: list.length })}\n\n`;
    text += `${app.t('dades.repAnomDesc')}\n\n`;
    text += `${app.t('dades.repAnomList')}\n`;

    list.forEach((item, idx) => {
      const sig = item.isRealTime ? app.t('dades.sigGps') : app.t('dades.repSigEst');
      const isMaint = item.anomalyType === 'maintenance' || (item.anomalyType !== 'startup_sae' && item.anomalyType !== 'trip_relink' && item.anomalyType !== 'deadhead_return' && item.anomalyType !== 'delay_jump' && item.anomalyType !== 'backward_leg');
      const stopInfo = isMaint ? app.t('dades.repAnomMaint') : app.t('dades.repAnomStop', { stop: item.stopName });
      const busTag = item.vehicleId && !item.vehicleId.toLowerCase().endsWith('bus') ? ` | Bus #${item.vehicleId.replace(/^mataro_\w+_/i, '')}` : '';
      text += `${app.t('dades.repAnomItem', {
        idx: idx + 1,
        line: item.lineCode,
        date: item.formattedDate,
        stopInfo,
        delay: item.delayMins,
        cause: item.trafficTag || item.diagnosticBadge || app.t('dades.incAnomFallback'),
        busTag,
        sig
      })}\n`;
    });

    text += `\n${app.t('dades.repAnomFoot')}`;

    const finish = () => {
      const btn = document.getElementById('btn-copy-anomalies-report');
      if (btn) {
        const orig = btn.innerHTML;
        btn.innerHTML = `<span>${app.esc(app.t('dades.copiedClip'))}</span>`;
        setTimeout(() => { btn.innerHTML = orig; }, 3000);
      }
    };
    const promptMsg = app.t('dades.copyAnomPrompt');

    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(text).then(finish).catch(() => {
        prompt(promptMsg, text);
      });
    } else {
      prompt(promptMsg, text);
    }
  }

  copyInvestigationReport() {
    const app = this.app;
    if (!app.lastIncidentData || !Array.isArray(app.lastIncidentData.investigationIncidents)) return;
    const list = app.lastIncidentData.investigationIncidents;
    if (list.length === 0) return;

    const lineLabel = (!app._currentIncidentLine || app._currentIncidentLine === 'all')
      ? app.t('dades.allLines')
      : app._currentIncidentLine;
    let text = `${app.t('dades.repInvHead')}\n`;
    text += `${app.t('dades.repPeriodLine', { h: app._currentIncidentHours || 168, line: lineLabel })}\n`;
    text += `${app.t('dades.repExtracted', { date: new Date().toLocaleString(app.locale()) })}\n`;
    text += `${app.t('dades.repInvTotal', { n: list.length })}\n\n`;
    text += `${app.t('dades.repInvDesc')}\n\n`;
    text += `${app.t('dades.repInvList')}\n`;

    list.forEach((item, idx) => {
      const sig = item.isRealTime ? app.t('dades.sigGps') : app.t('dades.repSigEst');
      const busTag = item.vehicleId && !item.vehicleId.toLowerCase().endsWith('bus') ? ` | Bus #${item.vehicleId.replace(/^mataro_\w+_/i, '')}` : '';
      text += `${app.t('dades.repInvItem', {
        idx: idx + 1,
        line: item.lineCode,
        date: item.formattedDate,
        stop: item.stopName,
        delay: item.delayMins,
        busTag,
        sig
      })}\n`;
    });

    text += `\n${app.t('dades.repInvFoot')}`;

    const finish = () => {
      const btn = document.getElementById('btn-copy-investigation-report');
      if (btn) {
        const orig = btn.innerHTML;
        btn.innerHTML = `<span>${app.esc(app.t('dades.copiedClip'))}</span>`;
        setTimeout(() => { btn.innerHTML = orig; }, 3000);
      }
    };
    const promptMsg = app.t('dades.copyInvPrompt');

    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(text).then(finish).catch(() => {
        prompt(promptMsg, text);
      });
    } else {
      prompt(promptMsg, text);
    }
  }
}
