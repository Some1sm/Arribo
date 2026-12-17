/**
 * Observatori data-health panel controller (Mataró, Moventis, and Rail feeds).
 */

export class ObsHealthController {
  constructor(app) {
    this.app = app;
  }

  async fetchDataHealth() {
    const app = this.app;
    const grid = document.getElementById('data-health-grid');
    if (grid) grid.setAttribute('aria-busy', 'true');
    const seq = (app._healthSeq = (app._healthSeq || 0) + 1);
    app._healthAbort?.abort();
    app._healthAbort = new AbortController();
    try {
      const res = await fetch('/api/data-health', { signal: app._healthAbort.signal }).then(r => r.json());
      if (seq !== app._healthSeq) return;
      if (res && res.success) {
        app.renderDataHealth(res);
      } else {
        app.renderDataHealth(null);
      }
    } catch (err) {
      if (err?.name === 'AbortError' || seq !== app._healthSeq) return;
      app.renderDataHealth(null);
    } finally {
      if (seq === app._healthSeq && grid) grid.setAttribute('aria-busy', 'false');
    }
  }

  buildHealthItem(title, badgeClass, badgeText, description) {
    const app = this.app;
    const TONE = { 'status-success': 'ok', 'status-warning': 'warn', 'status-danger': 'bad', 'status-neutral': 'none' };
    const tone = TONE[badgeClass] || 'none';
    return {
      tone,
      html: `<div class="data-health-item dh-${tone}"><div class="data-health-header"><span class="data-health-title"><span class="dh-dot" aria-hidden="true"></span><span>${app.esc(title)}</span></span><span class="data-health-badge ${app.esc(badgeClass)}">${app.esc(badgeText)}</span></div><p class="data-health-desc">${app.esc(description)}</p></div>`
    };
  }

  renderHealthPanel(items, { includeUnknownSummary = false, threeColWhenDivisible = false, extraHtml = '' } = {}) {
    const app = this.app;
    const grid = document.getElementById('data-health-grid');
    if (!grid) return;
    const timeEl = document.getElementById('data-health-timestamp');
    if (timeEl) {
      timeEl.textContent = new Date().toLocaleTimeString(app.locale(), { hour: '2-digit', minute: '2-digit', second: '2-digit' });
    }
    const count = tone => items.filter(i => i.tone === tone).length;
    const problems = count('warn') + count('bad');
    const unknown = count('none');
    const summaryTone = count('bad')
      ? 'bad'
      : (problems ? 'warn' : (includeUnknownSummary && unknown === items.length ? 'none' : 'ok'));
    const summaryText = summaryTone === 'none'
      ? app.t('dades.dhSummaryNone')
      : problems
        ? app.t(problems === 1 ? 'dades.dhSummaryWarnOne' : 'dades.dhSummaryWarnMany', { n: problems })
        : app.t('dades.dhSummaryOk');
    const unknownText = includeUnknownSummary && unknown && summaryTone !== 'none'
      ? app.t('dades.dhSummaryUnknown', { n: unknown })
      : '';
    const listClass = threeColWhenDivisible && items.length > 0 && items.length % 3 === 0 ? 'dh-list dh-cols-3' : 'dh-list';
    grid.innerHTML = `<p class="dh-summary dh-${summaryTone}"><span class="dh-dot" aria-hidden="true"></span>${app.esc(summaryText + unknownText)}</p><div class="${listClass}">${items.map(i => i.html).join('')}</div>${extraHtml}`;
  }

  renderDataHealth(data) {
    const app = this.app;
    app._lastDataHealth = data;
    if (document.body.dataset.dadesScope === 'est') {
      app.renderMovHealth(app.moventisData);
      return;
    }
    const railOp = app.railOpInScope();
    if (railOp) {
      app.renderRailHealth(railOp);
      return;
    }

    const items = [];
    let fleetHtml = '';
    const noData = app.t('dades.dhNoData');

    const canaryTitle = app.t('dades.dhCanaryTitle');
    if (!data || data.upstreamCanary === null || data.upstreamCanary === undefined) {
      items.push(this.buildHealthItem(canaryTitle, 'status-neutral', noData, app.t('dades.dhCanaryNoData')));
    } else if (data.upstreamCanary.ok === true) {
      const checkedMs = app.parseEpochMs(data.upstreamCanary.checkedAt);
      const ageStr = checkedMs !== null ? app.t('dades.dhAgoSec', { n: Math.round(Math.max(0, Date.now() - checkedMs) / 1000) }) : app.t('dades.dhRecently');
      items.push(this.buildHealthItem(canaryTitle, 'status-success', app.t('dades.dhCanaryOk'), app.t('dades.dhCanaryOkDesc', { age: ageStr })));
    } else {
      items.push(this.buildHealthItem(canaryTitle, 'status-danger', app.t('dades.dhCanaryFail'), app.t('dades.dhCanaryFailDesc', { err: data.upstreamCanary.error || app.t('dades.dhNoResponse') })));
    }

    const connTitle = app.t('dades.dhConnTitle');
    const ERROR_TEXT = {
      malformed: app.t('dades.dhErrMalformed'),
      auth: app.t('dades.dhErrAuth'),
      soap_fault: app.t('dades.dhErrSoap'),
      upstream_error: app.t('dades.dhErrUpstream'),
      network_error: app.t('dades.dhErrNetwork'),
      timeout: app.t('dades.dhErrTimeout')
    };
    const describeError = (code) => ERROR_TEXT[code] || (/^http_\d+$/.test(String(code)) ? app.t('dades.dhErrHttp', { code: String(code).slice(5) }) : String(code));
    if (!data || !data.upstreamKnown) {
      items.push(this.buildHealthItem(connTitle, 'status-neutral', noData, app.t('dades.dhConnNoData')));
    } else if (data.lastError === null || data.lastError === undefined) {
      items.push(this.buildHealthItem(connTitle, 'status-success', app.t('dades.dhConnOk'), app.t('dades.dhConnOkDesc')));
    } else {
      const errMs = app.parseEpochMs(data.lastErrorAt);
      const ageMin = errMs !== null ? Math.max(1, Math.round((Date.now() - errMs) / 60000)) : null;
      const when = ageMin === null ? '' : app.t('dades.dhAgoMinPrefix', { n: ageMin });
      const what = describeError(data.lastError);
      if (data.circuitOpen) {
        items.push(this.buildHealthItem(connTitle, 'status-danger', app.t('dades.dhConnCircuitBadge'), app.t('dades.dhConnCircuitDesc', { when, what })));
      } else if (ageMin !== null && ageMin >= 10) {
        items.push(this.buildHealthItem(connTitle, 'status-neutral', app.t('dades.dhConnRecoveredBadge'), app.t('dades.dhConnRecoveredDesc', { when, what })));
      } else {
        items.push(this.buildHealthItem(connTitle, 'status-warning', app.t('dades.dhConnRecentBadge'), app.t('dades.dhConnRecentDesc', { when, what })));
      }
    }

    const anomTitle = app.t('dades.dhAnomalyTitle');
    if (!data || data.fleetAnomaly === null || data.fleetAnomaly === undefined) {
      items.push(this.buildHealthItem(anomTitle, 'status-neutral', noData, app.t('dades.dhAnomalyNoData')));
    } else if (data.fleetAnomaly.detected === true) {
      items.push(this.buildHealthItem(anomTitle, 'status-warning', app.t('dades.dhAnomalyBadge'), data.fleetAnomaly.message || app.t('dades.dhAnomalyDefault')));
    } else {
      items.push(this.buildHealthItem(anomTitle, 'status-success', app.t('dades.dhNormalBadge'), app.t('dades.dhAnomalyOkDesc')));
    }

    const fleetTitle = app.t('dades.dhFleetTitle');
    if (!data || data.fleet === null || data.fleet === undefined) {
      const empty = this.buildHealthItem(fleetTitle, 'status-neutral', noData, app.t('dades.dhFleetNoData'));
      items.push({ tone: empty.tone, html: '' });
      fleetHtml = `<div class="dh-fleet">${empty.html}</div>`;
    } else {
      const { totalLiveGps = 0, totalEstimated = 0, totalScheduled = 0, complete = true, lines = [] } = data.fleet;
      const totalBuses = Number.isFinite(data.fleet.totalScheduledBuses) ? data.fleet.totalScheduledBuses : totalScheduled;
      const isOk = totalBuses > 0 && totalLiveGps >= Math.ceil(totalBuses * 0.7);
      const badgeClass = totalBuses > 0 ? (isOk ? 'status-success' : 'status-warning') : 'status-neutral';
      const badgeText = app.t('dades.dhFleetBadge', { gps: totalLiveGps, est: totalEstimated });
      const REASON = {
        terminal_ghost: app.t('dades.dhReasonTerminal'),
        line_cap: app.t('dades.dhReasonLineCap'),
        direction_allowance: app.t('dades.dhReasonDirAllow'),
        colocated: app.t('dades.dhReasonColocated'),
        no_position: app.t('dades.dhReasonNoPos')
      };
      const chips = lines.map(l => {
        const colour = app.getLineColor(l.lineCode);
        const code = `<span class="dh-line-code" style="background:${colour}; color:${app.chipInk(colour)};">${app.esc(l.lineCode)}</span>`;
        if (l.available === false) return `<div class="dh-line">${code}<span class="dh-line-count">${app.esc(app.t('dades.dhFleetLineNoData'))}</span></div>`;
        const buses = Number.isFinite(l.scheduledBuses) ? l.scheduledBuses : l.scheduledVehicles;
        const shown = l.liveGpsVehicles + (l.estimatedVehicles ?? 0);
        const gap = buses - shown;
        let note = '';
        if (gap > 0) {
          const reasons = Object.entries(l.notDrawn || {})
            .filter(([k, n]) => k !== 'terminal_bus' && n > 0)
            .map(([k, n]) => `${REASON[k] || k}${n > 1 ? ` ×${n}` : ''}`);
          note = `<span class="dh-line-note">${app.esc(app.t('dades.dhFleetNotDrawn', { n: gap }))}${reasons.length ? `: ${app.esc(reasons.join(', '))}` : ''}</span>`;
        }
        return `<div class="dh-line${gap > 0 ? ' has-gap' : ''}">${code}<span class="dh-line-count">${l.liveGpsVehicles}+${l.estimatedVehicles ?? 0}/${buses}</span>${note}</div>`;
      }).join('');
      const note = complete ? '' : app.t('dades.dhFleetIncomplete');
      const fleetItem = this.buildHealthItem(fleetTitle, badgeClass, badgeText,
        app.t('dades.dhFleetDesc', { shown: totalLiveGps + totalEstimated, need: totalBuses, note }));
      items.push({ tone: fleetItem.tone, html: '' });
      fleetHtml = `<div class="dh-fleet">${fleetItem.html}${chips ? `<div class="dh-lines">${chips}</div>` : ''}</div>`;
    }

    const driftTitle = app.t('dades.dhDriftTitle');
    if (!data || data.scheduleDrift === null || data.scheduleDrift === undefined) {
      items.push(this.buildHealthItem(driftTitle, 'status-neutral', noData, app.t('dades.dhDriftNoData')));
    } else if (data.scheduleDrift.drift === true && data.scheduleDrift.layoutError) {
      items.push(this.buildHealthItem(driftTitle, 'status-warning', app.t('dades.dhDriftLayoutBadge'), app.t('dades.dhDriftLayoutDesc', { err: data.scheduleDrift.layoutError })));
    } else if (data.scheduleDrift.drift === true) {
      items.push(this.buildHealthItem(driftTitle, 'status-warning', app.t('dades.dhDriftWarnBadge'), app.t('dades.dhDriftWarnDesc', { n: data.scheduleDrift.differencesCount || 1 })));
    } else {
      items.push(this.buildHealthItem(driftTitle, 'status-success', app.t('dades.dhDriftOkBadge'), app.t('dades.dhDriftOkDesc')));
    }

    const seasonTitle = app.t('dades.dhSeasonTitle');
    if (!data || data.season === null || data.season === undefined) {
      items.push(this.buildHealthItem(seasonTitle, 'status-neutral', noData, app.t('dades.dhSeasonNoData')));
    } else if (data.season.seasonKnown) {
      const label = data.season.season === 'summer' ? app.t('dades.dhSeasonSummer') : app.t('dades.dhSeasonWinter');
      const src = String(data.season.seasonSource || '');
      const localizedSrc = src === 'calendar' ? app.t('dades.dhSeasonSourceCalendar') : src;
      const srcText = src.startsWith('default')
        ? app.t('dades.dhSeasonDefaultWinter')
        : (src.startsWith('notice')
          ? app.t('dades.dhSeasonNotice', { src: src.replace(/^notice\s*/, '') })
          : app.t('dades.dhSeasonConfig', { src: localizedSrc || app.t('dades.dhSeasonConfigFallback') }));
      items.push(this.buildHealthItem(seasonTitle, 'status-success', label, srcText));
    } else {
      items.push(this.buildHealthItem(seasonTitle, 'status-warning', app.t('dades.dhSeasonUnverifiedBadge'), app.t('dades.dhSeasonUnverifiedDesc', { season: data.season.season })));
    }

    const outlookTitle = app.t('dades.dhOutlookTitle');
    if (!data || data.seasonOutlook === null || data.seasonOutlook === undefined) {
      items.push(this.buildHealthItem(outlookTitle, 'status-neutral', noData, app.t('dades.dhOutlookNoData')));
    } else if (!data.seasonOutlook.warning) {
      items.push(this.buildHealthItem(outlookTitle, 'status-success', app.t('dades.dhOutlookOkBadge'), app.t('dades.dhOutlookOkDesc')));
    } else {
      items.push(this.buildHealthItem(outlookTitle, 'status-warning', app.t('dades.dhAttentionBadge'), data.seasonOutlook.warning));
    }

    const holTitle = app.t('dades.dhHolidaysTitle');
    if (!data || data.holidaysKnownForYear === null || data.holidaysKnownForYear === undefined) {
      items.push(this.buildHealthItem(holTitle, 'status-neutral', noData, app.t('dades.dhHolidaysNoData')));
    } else if (data.holidaysKnownForYear === true) {
      if (data.holidayCoverage && data.holidayCoverage.warning) {
        items.push(this.buildHealthItem(holTitle, 'status-warning', app.t('dades.dhAttentionBadge'), data.holidayCoverage.warning));
      } else {
        items.push(this.buildHealthItem(holTitle, 'status-success', app.t('dades.dhVerifiedBadge'), app.t('dades.dhHolidaysOkDesc')));
      }
    } else {
      const warn = (data.holidayCoverage && data.holidayCoverage.warning) || app.t('dades.dhHolidaysIncompleteDefault');
      items.push(this.buildHealthItem(holTitle, 'status-warning', app.t('dades.dhIncompleteBadge'), warn + app.t('dades.dhHolidaysIncompleteSuffix')));
    }

    const freshTitle = app.t('dades.dhFreshTitle');
    if (!data || data.reportFreshness === null || data.reportFreshness === undefined || !Array.isArray(data.reportFreshness)) {
      items.push(this.buildHealthItem(freshTitle, 'status-neutral', noData, app.t('dades.dhFreshNoData')));
    } else if (data.reportFreshness.length > 0 && data.reportFreshness.every(r => r.fresh)) {
      items.push(this.buildHealthItem(freshTitle, 'status-success', app.t('dades.dhFreshOkBadge'), app.t('dades.dhFreshOkDesc')));
    } else {
      items.push(this.buildHealthItem(freshTitle, 'status-warning', app.t('dades.dhFreshWarnBadge'), app.t('dades.dhFreshWarnDesc')));
    }

    this.renderHealthPanel(items, {
      includeUnknownSummary: true,
      threeColWhenDivisible: false,
      extraHtml: fleetHtml
    });
  }

  renderMovHealth(m) {
    const app = this.app;
    const items = [];
    if (!m || !m.enabled) {
      items.push(this.buildHealthItem(app.t('dades.mhConnTitle'), 'status-neutral', app.t('dades.rhFeedOff'), app.t('dades.mhOffDesc')));
    } else {
      const st = m.status || {};
      const okMs = app.parseEpochMs(st.lastOkAt);
      const age = okMs !== null ? Math.round(Math.max(0, Date.now() - okMs) / 1000) : null;
      items.push(age === null
        ? this.buildHealthItem(app.t('dades.mhConnTitle'), 'status-neutral', app.t('dades.dhNoData'), app.t('dades.mhConnNone'))
        : (st.lastError && age > 300
          ? this.buildHealthItem(app.t('dades.mhConnTitle'), 'status-danger', app.t('dades.rhFeedErr'), app.t('dades.mhConnErr', { err: st.lastError }))
          : this.buildHealthItem(app.t('dades.mhConnTitle'), age <= 300 ? 'status-success' : 'status-warning', age <= 300 ? app.t('dades.rhFeedOk') : app.t('dades.rhFreshLate'), app.t('dades.mhConnDesc', { n: age }))));
      const backoff = Number(st.backoffSec) || 0;
      items.push(backoff > 0
        ? this.buildHealthItem(app.t('dades.mhLimitTitle'), 'status-warning', app.t('dades.mhLimitWait'), app.t('dades.mhLimitWaitDesc', { n: backoff, t: st.throttled || 0 }))
        : this.buildHealthItem(app.t('dades.mhLimitTitle'), 'status-success', app.t('dades.mhLimitOk'), app.t('dades.mhLimitOkDesc', { gap: st.requestGapSec || 11, t: st.throttled || 0 })));
      const stops = Number(st.sampledStops) || 0;
      const cycleMin = Math.max(1, Math.round(((st.lastCycleSec || stops * (st.requestGapSec || 11)) / 60)));
      items.push(stops > 0
        ? this.buildHealthItem(app.t('dades.mhStopsTitle'), 'status-success', String(stops), app.t('dades.mhStopsDesc', { min: cycleMin }))
        : this.buildHealthItem(app.t('dades.mhStopsTitle'), 'status-neutral', app.t('dades.dhNoData'), app.t('dades.mhLoading')));
      const lines = m.lines || [];
      const missing = lines.filter(l => !(l.routes || []).length);
      items.push(!lines.length
        ? this.buildHealthItem(app.t('dades.mhRoutesTitle'), 'status-neutral', app.t('dades.dhNoData'), app.t('dades.mhLoading'))
        : missing.length
          ? this.buildHealthItem(app.t('dades.mhRoutesTitle'), 'status-warning', `${lines.length - missing.length}/${lines.length}`, app.t('dades.mhRoutesMissing', { lines: missing.map(l => l.code).join(', ') }))
          : this.buildHealthItem(app.t('dades.mhRoutesTitle'), 'status-success', `${lines.length}/${lines.length}`, app.t('dades.mhRoutesOk')));
      const n = (typeof m.vehicleCount === 'number' && Number.isFinite(m.vehicleCount))
        ? m.vehicleCount
        : (m.vehicles || []).length;
      items.push(this.buildHealthItem(app.t('dades.mhBusesTitle'), n > 0 ? 'status-success' : 'status-neutral', String(n), app.t(n > 0 ? 'dades.mhBusesDesc' : 'dades.mhBusesNone')));
      items.push(this.buildHealthItem(app.t('dades.rhTierTitle'), 'status-neutral', app.t('tier.predicted'), app.t('tier.method.stop_predictions')));
    }
    this.renderHealthPanel(items, { includeUnknownSummary: false, threeColWhenDivisible: true });
  }

  renderRailHealth(op) {
    const app = this.app;
    const f = op.feed;
    const items = [];
    if (!f) {
      items.push(this.buildHealthItem(app.t('dades.rhFeedTitle'), 'status-neutral', app.t('dades.rhFeedOff'), app.t('dades.rhFeedOffDesc')));
    } else {
      const err = f.vehiclesError || f.tripUpdatesError;
      items.push(err
        ? this.buildHealthItem(app.t('dades.rhFeedTitle'), 'status-danger', app.t('dades.rhFeedErr'), app.t('dades.rhFeedErrDesc', { err }))
        : this.buildHealthItem(app.t('dades.rhFeedTitle'), 'status-success', app.t('dades.rhFeedOk'), app.t('dades.rhFeedOkDesc')));
      const age = Number(f.fetchAgeSec);
      const bound = Number(op.staleAfterSec) || 180;
      items.push(Number.isFinite(age)
        ? (age <= bound
          ? this.buildHealthItem(app.t('dades.rhFreshTitle'), 'status-success', app.t('dades.rhFreshOk'), app.t('dades.rhFreshDesc', { n: age, max: bound }))
          : this.buildHealthItem(app.t('dades.rhFreshTitle'), 'status-warning', app.t('dades.rhFreshLate'), app.t('dades.rhFreshDesc', { n: age, max: bound })))
        : this.buildHealthItem(app.t('dades.rhFreshTitle'), 'status-neutral', app.t('dades.dhNoData'), app.t('dades.rhFreshNone')));
      const n = Number(f.vehiclesNow) || 0;
      items.push(n > 0
        ? this.buildHealthItem(app.t('dades.rhTrainsTitle'), 'status-success', String(n), app.t('dades.rhTrainsDesc', { n }))
        : this.buildHealthItem(app.t('dades.rhTrainsTitle'), 'status-neutral', '0', app.t('dades.rhTrainsNone')));
      const dropped = Number(f.implausibleDropped) || 0;
      items.push(this.buildHealthItem(app.t('dades.rhDroppedTitle'), dropped > 0 ? 'status-warning' : 'status-success', String(dropped), app.t('dades.rhDroppedDesc')));
    }
    const cancelled = op.agencyStats?.cancelled;
    if (typeof cancelled === 'number') {
      items.push(this.buildHealthItem(app.t('dades.rhCancelTitle'), 'status-neutral', String(cancelled), app.t('dades.rhCancelDesc', { h: app.currentHours })));
    }
    items.push(this.buildHealthItem(app.t('dades.rhTierTitle'), 'status-success', app.t(`tier.${op.tier || 'measured'}`), app.t(`tier.method.${op.method}`)));
    this.renderHealthPanel(items, { includeUnknownSummary: false, threeColWhenDivisible: true });
  }
}
