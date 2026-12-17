/**
 * Observatori data-health panel (Mataró, Moventis, and Rail feeds).
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    async fetchDataHealth() {
      const grid = document.getElementById('data-health-grid');
      if (grid) grid.setAttribute('aria-busy', 'true');
      const seq = (this._healthSeq = (this._healthSeq || 0) + 1);
      this._healthAbort?.abort();
      this._healthAbort = new AbortController();
      try {
        const res = await fetch('/api/data-health', { signal: this._healthAbort.signal }).then(r => r.json());
        if (seq !== this._healthSeq) return;
        if (res && res.success) {
          this.renderDataHealth(res);
        } else {
          this.renderDataHealth(null);
        }
      } catch (err) {
        if (err?.name === 'AbortError' || seq !== this._healthSeq) return;
        this.renderDataHealth(null);
      } finally {
        if (seq === this._healthSeq && grid) grid.setAttribute('aria-busy', 'false');
      }
    },

    buildHealthItem(title, badgeClass, badgeText, description) {
      const TONE = { 'status-success': 'ok', 'status-warning': 'warn', 'status-danger': 'bad', 'status-neutral': 'none' };
      const tone = TONE[badgeClass] || 'none';
      return {
        tone,
        html: `<div class="data-health-item dh-${tone}"><div class="data-health-header"><span class="data-health-title"><span class="dh-dot" aria-hidden="true"></span><span>${this.esc(title)}</span></span><span class="data-health-badge ${this.esc(badgeClass)}">${this.esc(badgeText)}</span></div><p class="data-health-desc">${this.esc(description)}</p></div>`
      };
    },

    renderHealthPanel(items, { includeUnknownSummary = false, threeColWhenDivisible = false, extraHtml = '' } = {}) {
      const grid = document.getElementById('data-health-grid');
      if (!grid) return;
      const timeEl = document.getElementById('data-health-timestamp');
      if (timeEl) {
        timeEl.textContent = new Date().toLocaleTimeString(this.locale(), { hour: '2-digit', minute: '2-digit', second: '2-digit' });
      }
      const count = tone => items.filter(i => i.tone === tone).length;
      const problems = count('warn') + count('bad');
      const unknown = count('none');
      const summaryTone = count('bad')
        ? 'bad'
        : (problems ? 'warn' : (includeUnknownSummary && unknown === items.length ? 'none' : 'ok'));
      const summaryText = summaryTone === 'none'
        ? this.t('dades.dhSummaryNone')
        : problems
          ? this.t(problems === 1 ? 'dades.dhSummaryWarnOne' : 'dades.dhSummaryWarnMany', { n: problems })
          : this.t('dades.dhSummaryOk');
      const unknownText = includeUnknownSummary && unknown && summaryTone !== 'none'
        ? this.t('dades.dhSummaryUnknown', { n: unknown })
        : '';
      const listClass = threeColWhenDivisible && items.length > 0 && items.length % 3 === 0 ? 'dh-list dh-cols-3' : 'dh-list';
      grid.innerHTML = `<p class="dh-summary dh-${summaryTone}"><span class="dh-dot" aria-hidden="true"></span>${this.esc(summaryText + unknownText)}</p><div class="${listClass}">${items.map(i => i.html).join('')}</div>${extraHtml}`;
    },

    renderDataHealth(data) {
      this._lastDataHealth = data;
      if (document.body.dataset.dadesScope === 'est') {
        this.renderMovHealth(this.moventisData);
        return;
      }
      const railOp = this.railOpInScope();
      if (railOp) {
        this.renderRailHealth(railOp);
        return;
      }

      const items = [];
      let fleetHtml = '';

      // One compact row per check: status dot, title, badge, one-line detail.
      // The tone travels with the item so the summary line can count it.
      const noData = this.t('dades.gpsNoDataShort');

      // 1. Canari SIRI (upstreamCanary)
      const canaryTitle = this.t('dades.dhCanaryTitle');
      if (!data || data.upstreamCanary === null || data.upstreamCanary === undefined) {
        items.push(this.buildHealthItem(canaryTitle, 'status-neutral', noData, this.t('dades.dhCanaryNoData')));
      } else if (data.upstreamCanary.ok === true) {
        const checkedMs = this.parseEpochMs(data.upstreamCanary.checkedAt);
        const ageStr = checkedMs !== null ? this.t('util.fresh.agoSec', { n: Math.round(Math.max(0, Date.now() - checkedMs) / 1000) }) : this.t('dades.dhRecently');
        items.push(this.buildHealthItem(canaryTitle, 'status-success', this.t('dades.dhCanaryOk'), this.t('dades.dhCanaryOkDesc', { age: ageStr })));
      } else {
        items.push(this.buildHealthItem(canaryTitle, 'status-danger', this.t('dades.dhCanaryFail'), this.t('dades.dhCanaryFailDesc', { err: data.upstreamCanary.error || this.t('dades.dhNoResponse') })));
      }

      // 2. Connexió operador (lastError)
      const connTitle = this.t('dades.dhConnTitle');
      const ERROR_TEXT = {
        malformed: this.t('dades.dhErrMalformed'),
        auth: this.t('dades.dhErrAuth'),
        soap_fault: this.t('dades.dhErrSoap'),
        upstream_error: this.t('dades.dhErrUpstream'),
        network_error: this.t('dades.dhErrNetwork'),
        timeout: this.t('dades.dhErrTimeout')
      };
      const describeError = (code) => ERROR_TEXT[code] || (/^http_\d+$/.test(String(code)) ? this.t('dades.dhErrHttp', { code: String(code).slice(5) }) : String(code));
      if (!data || !data.upstreamKnown) {
        items.push(this.buildHealthItem(connTitle, 'status-neutral', noData, this.t('dades.dhConnNoData')));
      } else if (data.lastError === null || data.lastError === undefined) {
        items.push(this.buildHealthItem(connTitle, 'status-success', this.t('dades.dhConnOk'), this.t('dades.dhConnOkDesc')));
      } else {
        const errMs = this.parseEpochMs(data.lastErrorAt);
        const ageMin = errMs !== null ? Math.max(1, Math.round((Date.now() - errMs) / 60000)) : null;
        const when = ageMin === null ? '' : this.t('dades.dhAgoMinPrefix', { n: ageMin });
        const what = describeError(data.lastError);
        if (data.circuitOpen) {
          items.push(this.buildHealthItem(connTitle, 'status-danger', this.t('dades.dhConnCircuitBadge'), this.t('dades.dhConnCircuitDesc', { when, what })));
        } else if (ageMin !== null && ageMin >= 10) {
          items.push(this.buildHealthItem(connTitle, 'status-neutral', this.t('dades.dhConnRecoveredBadge'), this.t('dades.dhConnRecoveredDesc', { when, what })));
        } else {
          items.push(this.buildHealthItem(connTitle, 'status-warning', this.t('dades.dhConnRecentBadge'), this.t('dades.dhConnRecentDesc', { when, what })));
        }
      }

      // 3. Anomalia de flota (fleetAnomaly)
      const anomTitle = this.t('dades.dhAnomalyTitle');
      if (!data || data.fleetAnomaly === null || data.fleetAnomaly === undefined) {
        items.push(this.buildHealthItem(anomTitle, 'status-neutral', noData, this.t('dades.dhAnomalyNoData')));
      } else if (data.fleetAnomaly.detected === true) {
        items.push(this.buildHealthItem(anomTitle, 'status-warning', this.t('dades.dhAnomalyBadge'), data.fleetAnomaly.message || this.t('dades.dhAnomalyDefault')));
      } else {
        items.push(this.buildHealthItem(anomTitle, 'status-success', this.t('dades.dhNormalBadge'), this.t('dades.dhAnomalyOkDesc')));
      }

      // 4. Flota en servei (fleet): its own full-width row with one chip per line.
      const fleetTitle = this.t('dades.dhFleetTitle');
      if (!data || data.fleet === null || data.fleet === undefined) {
        const empty = this.buildHealthItem(fleetTitle, 'status-neutral', noData, this.t('dades.dhFleetNoData'));
        items.push({ tone: empty.tone, html: '' });
        fleetHtml = `<div class="dh-fleet">${empty.html}</div>`;
      } else {
        const { totalLiveGps = 0, totalEstimated = 0, totalScheduled = 0, complete = true, lines = [] } = data.fleet;
        const totalBuses = Number.isFinite(data.fleet.totalScheduledBuses) ? data.fleet.totalScheduledBuses : totalScheduled;
        const isOk = totalBuses > 0 && totalLiveGps >= Math.ceil(totalBuses * 0.7);
        const badgeClass = totalBuses > 0 ? (isOk ? 'status-success' : 'status-warning') : 'status-neutral';
        const badgeText = this.t('dades.dhFleetBadge', { gps: totalLiveGps, est: totalEstimated });
        const REASON = {
          terminal_ghost: this.t('dades.dhReasonTerminal'),
          line_cap: this.t('dades.dhReasonLineCap'),
          direction_allowance: this.t('dades.dhReasonDirAllow'),
          colocated: this.t('dades.dhReasonColocated'),
          no_position: this.t('dades.dhReasonNoPos')
        };
        const chips = lines.map(l => {
          const colour = this.getLineColor(l.lineCode);
          const code = `<span class="dh-line-code" style="background:${colour}; color:${this.chipInk(colour)};">${this.esc(l.lineCode)}</span>`;
          if (l.available === false) return `<div class="dh-line">${code}<span class="dh-line-count">${this.esc(this.t('dades.dhFleetLineNoData'))}</span></div>`;
          const buses = Number.isFinite(l.scheduledBuses) ? l.scheduledBuses : l.scheduledVehicles;
          const shown = l.liveGpsVehicles + (l.estimatedVehicles ?? 0);
          const gap = buses - shown;
          let note = '';
          if (gap > 0) {
            const reasons = Object.entries(l.notDrawn || {})
              .filter(([k, n]) => k !== 'terminal_bus' && n > 0)
              .map(([k, n]) => `${REASON[k] || k}${n > 1 ? ` ×${n}` : ''}`);
            note = `<span class="dh-line-note">${this.esc(this.t('dades.dhFleetNotDrawn', { n: gap }))}${reasons.length ? `: ${this.esc(reasons.join(', '))}` : ''}</span>`;
          }
          return `<div class="dh-line${gap > 0 ? ' has-gap' : ''}">${code}<span class="dh-line-count">${l.liveGpsVehicles}+${l.estimatedVehicles ?? 0}/${buses}</span>${note}</div>`;
        }).join('');
        const note = complete ? '' : this.t('dades.dhFleetIncomplete');
        const fleetItem = this.buildHealthItem(fleetTitle, badgeClass, badgeText,
          this.t('dades.dhFleetDesc', { shown: totalLiveGps + totalEstimated, need: totalBuses, note }));
        items.push({ tone: fleetItem.tone, html: '' });
        fleetHtml = `<div class="dh-fleet">${fleetItem.html}${chips ? `<div class="dh-lines">${chips}</div>` : ''}</div>`;
      }

      // 5. Deriva horària (scheduleDrift)
      const driftTitle = this.t('dades.dhDriftTitle');
      if (!data || data.scheduleDrift === null || data.scheduleDrift === undefined) {
        items.push(this.buildHealthItem(driftTitle, 'status-neutral', noData, this.t('dades.dhDriftNoData')));
      } else if (data.scheduleDrift.drift === true && data.scheduleDrift.layoutError) {
        items.push(this.buildHealthItem(driftTitle, 'status-warning', this.t('dades.dhDriftLayoutBadge'), this.t('dades.dhDriftLayoutDesc', { err: data.scheduleDrift.layoutError })));
      } else if (data.scheduleDrift.drift === true) {
        items.push(this.buildHealthItem(driftTitle, 'status-warning', this.t('dades.dhDriftWarnBadge'), this.t('dades.dhDriftWarnDesc', { n: data.scheduleDrift.differencesCount || 1 })));
      } else {
        items.push(this.buildHealthItem(driftTitle, 'status-success', this.t('dades.dhDriftOkBadge'), this.t('dades.dhDriftOkDesc')));
      }

      // 6. Temporada de servei (season)
      const seasonTitle = this.t('dades.dhSeasonTitle');
      if (!data || data.season === null || data.season === undefined) {
        items.push(this.buildHealthItem(seasonTitle, 'status-neutral', noData, this.t('dades.dhSeasonNoData')));
      } else if (data.season.seasonKnown) {
        const label = data.season.season === 'summer' ? this.t('dades.dhSeasonSummer') : this.t('dades.dhSeasonWinter');
        const src = String(data.season.seasonSource || '');
        const localizedSrc = src === 'calendar' ? this.t('util.season.srcCalendar') : src;
        const srcText = src.startsWith('default')
          ? this.t('dades.dhSeasonDefaultWinter')
          : (src.startsWith('notice')
            ? this.t('dades.dhSeasonNotice', { src: src.replace(/^notice\s*/, '') })
            : this.t('dades.dhSeasonConfig', { src: localizedSrc || this.t('dades.dhSeasonConfigFallback') }));
        items.push(this.buildHealthItem(seasonTitle, 'status-success', label, srcText));
      } else {
        items.push(this.buildHealthItem(seasonTitle, 'status-warning', this.t('dades.dhSeasonUnverifiedBadge'), this.t('dades.dhSeasonUnverifiedDesc', { season: data.season.season })));
      }

      // 7. Previsió de temporada (seasonOutlook)
      const outlookTitle = this.t('dades.dhOutlookTitle');
      if (!data || data.seasonOutlook === null || data.seasonOutlook === undefined) {
        items.push(this.buildHealthItem(outlookTitle, 'status-neutral', noData, this.t('dades.dhOutlookNoData')));
      } else if (!data.seasonOutlook.warning) {
        items.push(this.buildHealthItem(outlookTitle, 'status-success', this.t('dades.dhOutlookOkBadge'), this.t('dades.dhOutlookOkDesc')));
      } else {
        items.push(this.buildHealthItem(outlookTitle, 'status-warning', this.t('dades.dhAttentionBadge'), data.seasonOutlook.warning));
      }

      // 8. Festius oficials (holidaysKnownForYear)
      const holTitle = this.t('dades.dhHolidaysTitle');
      if (!data || data.holidaysKnownForYear === null || data.holidaysKnownForYear === undefined) {
        items.push(this.buildHealthItem(holTitle, 'status-neutral', noData, this.t('dades.dhHolidaysNoData')));
      } else if (data.holidaysKnownForYear === true) {
        if (data.holidayCoverage && data.holidayCoverage.warning) {
          items.push(this.buildHealthItem(holTitle, 'status-warning', this.t('dades.dhAttentionBadge'), data.holidayCoverage.warning));
        } else {
          items.push(this.buildHealthItem(holTitle, 'status-success', this.t('dades.dhVerifiedBadge'), this.t('dades.dhHolidaysOkDesc')));
        }
      } else {
        const warn = (data.holidayCoverage && data.holidayCoverage.warning) || this.t('dades.dhHolidaysIncompleteDefault');
        items.push(this.buildHealthItem(holTitle, 'status-warning', this.t('dades.dhIncompleteBadge'), warn + this.t('dades.dhHolidaysIncompleteSuffix')));
      }

      // 9. Frescor dels informes (reportFreshness)
      const freshTitle = this.t('dades.dhFreshTitle');
      if (!data || data.reportFreshness === null || data.reportFreshness === undefined || !Array.isArray(data.reportFreshness)) {
        items.push(this.buildHealthItem(freshTitle, 'status-neutral', noData, this.t('dades.dhFreshNoData')));
      } else if (data.reportFreshness.length > 0 && data.reportFreshness.every(r => r.fresh)) {
        items.push(this.buildHealthItem(freshTitle, 'status-success', this.t('dades.dhFreshOkBadge'), this.t('dades.dhFreshOkDesc')));
      } else {
        items.push(this.buildHealthItem(freshTitle, 'status-warning', this.t('dades.dhFreshWarnBadge'), this.t('dades.dhFreshWarnDesc')));
      }

      this.renderHealthPanel(items, {
        includeUnknownSummary: true,
        threeColWhenDivisible: false,
        extraHtml: fleetHtml
      });
    },

    // The data-status panel for Moventis: the scraper's own checks.
    renderMovHealth(m) {
      const items = [];
      if (!m || !m.enabled) {
        items.push(this.buildHealthItem(this.t('dades.mhConnTitle'), 'status-neutral', this.t('dades.rhFeedOff'), this.t('dades.mhOffDesc')));
      } else {
        const st = m.status || {};
        const okMs = this.parseEpochMs(st.lastOkAt);
        const age = okMs !== null ? Math.round(Math.max(0, Date.now() - okMs) / 1000) : null;
        items.push(age === null
          ? this.buildHealthItem(this.t('dades.mhConnTitle'), 'status-neutral', this.t('dades.gpsNoDataShort'), this.t('dades.mhConnNone'))
          : (st.lastError && age > 300
            ? this.buildHealthItem(this.t('dades.mhConnTitle'), 'status-danger', this.t('dades.dhConnCircuitBadge'), this.t('dades.mhConnErr', { err: st.lastError }))
            : this.buildHealthItem(this.t('dades.mhConnTitle'), age <= 300 ? 'status-success' : 'status-warning', age <= 300 ? this.t('dades.rhFeedOk') : this.t('dades.rhFreshLate'), this.t('dades.mhConnDesc', { n: age }))));
        const backoff = Number(st.backoffSec) || 0;
        items.push(backoff > 0
          ? this.buildHealthItem(this.t('dades.mhLimitTitle'), 'status-warning', this.t('dades.mhLimitWait'), this.t('dades.mhLimitWaitDesc', { n: backoff, t: st.throttled || 0 }))
          : this.buildHealthItem(this.t('dades.mhLimitTitle'), 'status-success', this.t('dades.mhLimitOk'), this.t('dades.mhLimitOkDesc', { gap: st.requestGapSec || 11, t: st.throttled || 0 })));
        const stops = Number(st.sampledStops) || 0;
        const cycleMin = Math.max(1, Math.round(((st.lastCycleSec || stops * (st.requestGapSec || 11)) / 60)));
        items.push(stops > 0
          ? this.buildHealthItem(this.t('dades.mhStopsTitle'), 'status-success', String(stops), this.t('dades.mhStopsDesc', { min: cycleMin }))
          : this.buildHealthItem(this.t('dades.mhStopsTitle'), 'status-neutral', this.t('dades.gpsNoDataShort'), this.t('dades.mhLoading')));
        const lines = m.lines || [];
        const missing = lines.filter(l => !(l.routes || []).length);
        items.push(!lines.length
          ? this.buildHealthItem(this.t('dades.mhRoutesTitle'), 'status-neutral', this.t('dades.gpsNoDataShort'), this.t('dades.mhLoading'))
          : missing.length
          ? this.buildHealthItem(this.t('dades.mhRoutesTitle'), 'status-warning', `${lines.length - missing.length}/${lines.length}`, this.t('dades.mhRoutesMissing', { lines: missing.map(l => l.code).join(', ') }))
          : this.buildHealthItem(this.t('dades.mhRoutesTitle'), 'status-success', `${lines.length}/${lines.length}`, this.t('dades.mhRoutesOk')));
        const n = (typeof m.vehicleCount === 'number' && Number.isFinite(m.vehicleCount))
          ? m.vehicleCount
          : (m.vehicles || []).length;
        items.push(this.buildHealthItem(this.t('dades.movColBuses'), n > 0 ? 'status-success' : 'status-neutral', String(n), this.t(n > 0 ? 'dades.mhBusesDesc' : 'dades.mhBusesNone')));
        items.push(this.buildHealthItem(this.t('dades.rhTierTitle'), 'status-neutral', this.t('tier.predicted'), this.t('tier.method.stop_predictions')));
      }
      this.renderHealthPanel(items, { includeUnknownSummary: false, threeColWhenDivisible: true });
    },

    // The data-status panel for a train operator, from its live feed: the
    // same rows as Mataró's (dot, title, badge, one line), its own checks.
    renderRailHealth(op) {
      const f = op.feed;
      const items = [];
      if (!f) {
        items.push(this.buildHealthItem(this.t('dades.rhFeedTitle'), 'status-neutral', this.t('dades.rhFeedOff'), this.t('dades.rhFeedOffDesc')));
      } else {
        const err = f.vehiclesError || f.tripUpdatesError;
        items.push(err
          ? this.buildHealthItem(this.t('dades.rhFeedTitle'), 'status-danger', this.t('dades.dhConnCircuitBadge'), this.t('dades.rhFeedErrDesc', { err }))
          : this.buildHealthItem(this.t('dades.rhFeedTitle'), 'status-success', this.t('dades.rhFeedOk'), this.t('dades.rhFeedOkDesc')));
        const age = Number(f.fetchAgeSec);
        const bound = Number(op.staleAfterSec) || 180;
        items.push(Number.isFinite(age)
          ? (age <= bound
            ? this.buildHealthItem(this.t('dades.rhFreshTitle'), 'status-success', this.t('dades.dhFreshOkBadge'), this.t('dades.rhFreshDesc', { n: age, max: bound }))
            : this.buildHealthItem(this.t('dades.rhFreshTitle'), 'status-warning', this.t('dades.rhFreshLate'), this.t('dades.rhFreshDesc', { n: age, max: bound })))
          : this.buildHealthItem(this.t('dades.rhFreshTitle'), 'status-neutral', this.t('dades.gpsNoDataShort'), this.t('dades.rhFreshNone')));
        const n = Number(f.vehiclesNow) || 0;
        items.push(n > 0
          ? this.buildHealthItem(this.t('dades.rhTrainsTitle'), 'status-success', String(n), this.t('dades.rhTrainsDesc', { n }))
          : this.buildHealthItem(this.t('dades.rhTrainsTitle'), 'status-neutral', '0', this.t('dades.rhTrainsNone')));
        const dropped = Number(f.implausibleDropped) || 0;
        items.push(this.buildHealthItem(this.t('dades.rhDroppedTitle'), dropped > 0 ? 'status-warning' : 'status-success', String(dropped), this.t('dades.rhDroppedDesc')));
      }
      const cancelled = op.agencyStats?.cancelled;
      if (typeof cancelled === 'number') {
        // Cancellations describe the service, not our data: shown, not counted as a fault.
        items.push(this.buildHealthItem(this.t('dades.allKpiCancelled'), 'status-neutral', String(cancelled), this.t('dades.rhCancelDesc', { h: this.currentHours })));
      }
      items.push(this.buildHealthItem(this.t('dades.rhTierTitle'), 'status-success', this.t(`tier.${op.tier || 'measured'}`), this.t(`tier.method.${op.method}`)));
      this.renderHealthPanel(items, { includeUnknownSummary: false, threeColWhenDivisible: true });
    }
  });
})();
