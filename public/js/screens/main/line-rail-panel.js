/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  renderRailPanel(lData) {
    // A bus line of the catalog uses its operator's wording first (".amb": no
    // positions at all, predicted times only), then the ".bus" wording
    // (Moventis: buses estimated from stop predictions), then the trains'.
    const busLine = lData?.mode === 'Bus';
    const opKey = String(lData?.agencyId || '');
    const t = (k, v) => {
      const i18n = window.ArriboI18n;
      if (!i18n) return k;
      if (busLine && opKey) {
        const ok = `${k}.${opKey}`;
        const r = i18n.t(ok, v);
        if (r !== ok) return r;
      }
      if (busLine) {
        const bk = `${k}.bus`;
        const r = i18n.t(bk, v);
        if (r !== bk) return r;
      }
      return i18n.t(k, v);
    };
    const rail = window.TransitUtils?.isRailLineId?.(this.activeLineId);
    const title = document.getElementById('departures-card-title');
    const telemetry = document.getElementById('telemetry-card');
    if (telemetry) telemetry.hidden = Boolean(rail);
    if (title) title.textContent = rail ? t('rail.trainsNow') : t('dep.nextTitle');
    const corridorSub = document.getElementById('corridor-subtitle-text');
    if (corridorSub) {
      corridorSub.textContent = rail
        ? t('timeline.subtitleRail', { approx: lData?.geometryEstimated ? t('timeline.approxTrace') : '' })
        : t('timeline.subtitleBus');
    }
    if (!rail) {
      this._cancelRailStationRequest();
      return;
    }
    this.renderUpstreamOutageBanner(false);

    const trains = (Array.isArray(lData?.activeBuses) ? lData.activeBuses : []).filter(b => b && !b.isGhostVehicle);
    const n = trains.length;
    const staleN = Number(lData?.railData?.staleTrains) || 0;
    const etaBigEl = document.getElementById('eta-big-display');
    const etaClockEl = document.getElementById('eta-clock-display');
    const etaPillEl = document.getElementById('eta-status-pill');
    const etaStatusText = document.getElementById('eta-status-text');
    const destEl = document.getElementById('next-bus-dest');
    const badge = document.getElementById('dep-count-badge');
    const container = document.getElementById('departures-list-container');

    // The trains on the line now, kept under the station's departures.
    const chipFor = (b) => {
      const cls = b.delayStatus === 'delayed' ? (Number(b.delayMins) > 15 ? 'chip-severe' : 'chip-late')
        : (b.delayStatus === 'on_time' ? 'chip-on-time' : (b.delayStatus === 'early' ? 'chip-on-time' : 'chip-neutral chip-plain'));
      return `<span class="chip ${cls}">${window.TransitUtils.esc(b.delayBadgeText || t('rail.noDelay'))}</span>`;
    };
    const ageText = (s) => (Number.isFinite(Number(s)) ? (Number(s) < 60 ? t('rail.ageSec', { n: Math.round(s) }) : t('rail.ageMin', { n: Math.round(s / 60) })) : t('rail.ageUnknown'));
    const ta = lData?.turnaround || null;
    const turnaroundHtml = (n === 0 && ta)
      ? `<div class="rail-turnaround-hint" role="status"><div class="rail-train-main"><strong>↩ ${window.TransitUtils.esc(t('rail.turnaroundTitle'))}</strong><span class="rail-train-sub">${window.TransitUtils.esc(t('rail.turnaroundSub', { dest: ta.fromDestination || '--', terminus: ta.terminusName || '--', mins: ta.etaMinutes ?? 0, time: ta.etaTime || '--' }))}</span></div><span class="chip chip-neutral chip-plain">${window.TransitUtils.esc(t('rail.turnaroundChip', { mins: ta.etaMinutes ?? 0 }))}</span></div>`
      : '';
    const trainsHtml = () => `<h4 class="rail-section-title">${window.TransitUtils.esc(t('rail.trainsOnLine', { n }))}</h4>` + (n === 0
      ? `<p class="rail-departures-note">${window.TransitUtils.esc(t('rail.listNone') + (staleN > 0 ? t(staleN === 1 ? 'rail.staleOne' : 'rail.staleMany', { n: staleN }) : ''))}</p>${turnaroundHtml}`
      : trains.map(b => `
      <div class="rail-train-row">
        <div class="rail-train-main">
          <strong>${window.TransitUtils.esc(b.toStop ? t(b.currentStatus === 'STOPPED_AT' ? 'rail.at' : 'rail.toward', { name: b.toStop }) : t('rail.noStation'))}${b.platform ? window.TransitUtils.esc(` · ${t('dep.platform', { n: b.platform })}`) : ''}</strong>
          <span class="rail-train-sub">${window.TransitUtils.esc(b.destination ? t('rail.dest', { name: b.destination }) : '')}${b.destination ? ' · ' : ''}${window.TransitUtils.esc(t('rail.position', { age: ageText(b.ageSec) }))}${b.delaySource === 'timetable' ? window.TransitUtils.esc(` · ${t('rail.delayTimetable')}`) : ''}</span>
        </div>
        ${chipFor(b)}
      </div>`).join('')) + (lData?.railData?.attribution ? `<p class="rail-departures-note nerd-only">${window.TransitUtils.esc(lData.railData.attribution)}</p>` : '');

    // The station the visitor picked: its next departures in this direction,
    // as the bus view shows the chosen stop's arrivals.
    const lineId = this.activeLineId;
    const stop = this.currentTargetStop || {};
    const stopId = stop.id || stop.code || null;
    const dir = String(this.activeDirection) === 'both' ? 'both' : String(this.activeDirection ?? '0');
    const key = `${lineId}|${stopId}|${dir}`;
    const draw = (deps, failed) => {
      // The next train that actually runs: a cancelled one stays in the list, marked.
      const next = Array.isArray(deps) ? (deps.find(d => !d.isCancelled) || null) : null;
      if (title) title.textContent = stop.name ? t('rail.departuresAt', { name: stop.name }) : t('rail.trainsNow');
      if (etaBigEl) {
        etaBigEl.classList.toggle('is-empty-state', !next);
        etaBigEl.textContent = next ? (Number(next.minutesAway) <= 0 ? t('common.now') : `${next.minutesAway} min`) : (failed ? '--' : t('rail.noDepartures'));
      }
      if (etaClockEl) {
        if (next) {
          etaClockEl.textContent = t('rail.nextAt', { time: next.departureTime, dest: next.destination || '--' }) + (next.scheduledTime && next.scheduledTime !== next.departureTime ? ` · ${t('dep.officialBracket', { time: next.scheduledTime }).trim()}` : '');
        } else {
          etaClockEl.innerHTML = `<span class="eta-notice-callout"><span class="eta-notice-icon" aria-hidden="true">!</span><span>${window.TransitUtils.esc(failed ? t('rail.departuresError') : t('rail.noDeparturesHint'))}</span></span>`;
        }
      }
      if (etaPillEl && etaStatusText) {
        // Live only with the operator's forecast; estimated if propagated from an upstream live bus; else timetable, or a discarded delay.
        const live = Boolean(next?.isRealTime);
        const est = Boolean(!live && next?.isEstimated);
        const rawDelay = next?.delayMins !== undefined && next?.delayMins !== null ? Number(next.delayMins) : 0;
        const pillCls = live ? 'live' : (est ? (rawDelay >= 2 ? 'delayed' : (rawDelay <= -1 ? 'early' : 'estimated')) : 'scheduled');
        etaPillEl.className = `eta-status-pill ${pillCls}`;
        etaStatusText.textContent = !next ? t('rail.noneReported')
          : (next.delayDiscarded ? t('trainPopup.delayDiscarded')
            : (live ? t('rail.forecast')
              : (est ? (next.delayBadgeText ? `${t('dep.estUpstreamTag')} (${next.delayBadgeText})` : t('dep.estUpstreamTag')) : t('rail.scheduled'))));
      }
      if (destEl) {
        const d = (lData?.directions || []).find(x => String(x.dirId) === String(this.activeDirection));
        destEl.textContent = next?.destination || (d ? d.name.replace(/^Cap a /, '') : t('line.both'));
      }
      if (!container) return;
      if (Array.isArray(deps) && deps.length) {
        this.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps.slice(0, 12));
      } else {
        if (badge) badge.textContent = '0';
        container.innerHTML = `<p class="rail-departures-note">${window.TransitUtils.esc(failed ? t('rail.departuresError') : t('rail.noDepartures'))}</p>`;
      }
      container.insertAdjacentHTML('beforeend', trainsHtml());
    };

    if (!stopId) {
      this._cancelRailStationRequest();
      draw(null, false);
      return;
    }
    // Redraw at once from the last answer for this station, then refresh.
    const cached = this._railStationCache?.key === key ? this._railStationCache.deps : null;
    if (cached) draw(cached, false);
    const seq = (this._railStationSeq = (this._railStationSeq || 0) + 1);
    this._railStationReq ||= this._createRequest();
    const isStillCurrent = () => {
      if (seq !== this._railStationSeq) return false;
      if (String(this.activeLineId ?? '') !== String(lineId ?? '')) return false;
      const curDir = String(this.activeDirection) === 'both' ? 'both' : String(this.activeDirection ?? '0');
      if (curDir !== dir) return false;
      const curStop = this.currentTargetStop || {};
      const curStopId = curStop.id || curStop.code || null;
      if (String(curStopId ?? '') !== String(stopId ?? '')) return false;
      return true;
    };
    this._railStationReq.json(
      `/api/line/${encodeURIComponent(lineId)}/stop/${encodeURIComponent(stopId)}/departures?direction=${dir}`
    )
      .then(res => {
        if (!isStillCurrent()) return; // another station, direction, line, or view since
        const deps = res?.success && Array.isArray(res.data?.departures) ? res.data.departures : null;
        if (deps) this._railStationCache = { key, deps };
        draw(deps, !deps);
      })
      .catch(err => {
        if (err?.name === 'AbortError') return;
        if (isStillCurrent() && !cached) draw(null, true);
      });
  }
  });
})();
