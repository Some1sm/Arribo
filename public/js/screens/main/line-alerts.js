/* global TransitApp, CANONICAL_BUS_ICON_SVG */
(() => {
  'use strict';
  const PREPARED_DISRUPTION = Symbol('preparedDisruption'), PREPARED_DISRUPTION_LIST = Symbol('preparedDisruptionList');
  let htmlDecoderEl = null;
  Object.assign(TransitApp.prototype, {
  platformChip(d) {
    if (!d || !d.platform) return '';
    let cls = 'dep-platform';
    let label = window.TransitUtils.t('dep.platform', { n: d.platform });
    let title = window.TransitUtils.t('dep.platformTimetable');
    if (d.platformChanged) {
      cls += ' is-changed';
      label = window.TransitUtils.t('dep.platformMoved', { n: d.platform });
      title = window.TransitUtils.t('dep.platformChanged', { from: d.scheduledPlatform });
    } else if (d.platformSource === 'usual') {
      cls += ' is-usual';
      label = window.TransitUtils.t('dep.platformUsual', { n: d.platform });
      title = window.TransitUtils.t('dep.platformUsualHint');
    } else if (d.platformSource === 'live') {
      title = window.TransitUtils.t('dep.platformLive');
    }
    return `<span class="${cls}" title="${this.esc(title)}">${this.esc(label)}</span>`;
  },

  accessibleChip(d) {
    if (!d || d.accessible !== true) return '';
    return `<span class="dep-accessible" title="${this.esc(window.TransitUtils.t('dep.accessibleTitle'))}" aria-label="${this.esc(window.TransitUtils.t('dep.accessibleTitle'))}">♿ ${this.esc(window.TransitUtils.t('dep.accessible'))}</span>`;
  },

  turnaroundDelayChip(d) {
    const late = Number(d?.turnaroundDelayMins);
    if (!Number.isFinite(late) || late < 2) return '';
    return `<span class="dep-turnaround-late" title="${this.esc(window.TransitUtils.t('dep.turnaroundLateTitle', { n: late }))}">${this.esc(window.TransitUtils.t('dep.turnaroundLate', { n: late }))}</span>`;
  },

  stopRestrictionChip(s) {
    if (!s || (!s.boardOnly && !s.alightOnly)) return '';
    const key = s.alightOnly ? 'stop.alightOnly' : 'stop.boardOnly';
    const cls = s.alightOnly ? 'is-alight-only' : 'is-board-only';
    return `<span class="stop-restriction-badge ${cls}">${this.esc(window.TransitUtils.t(key))}</span>`;
  },

  esc(value) {
    return window.TransitUtils.esc(value);
  },

  timeStringToSeconds(value) {
    if (typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.timeStringToSeconds === 'function') {
      return window.TransitUtils.timeStringToSeconds(value);
    }
    if (!value || typeof value !== 'string' || !value.includes(':')) return 0;
    const [h, m] = value.split(':').map(Number);
    return (isNaN(h) || isNaN(m)) ? 0 : (h * 3600 + m * 60);
  },

  formatTimeHHMM(value) {
    if (typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.formatTimeHHMM === 'function') {
      return window.TransitUtils.formatTimeHHMM(value);
    }
    if (!value || typeof value !== 'string') return value || '--:--';
    return value.replace(/^(\d{1,2}:\d{2}):\d{2}$/, '$1');
  },

  safeUrl(value) {
    return window.TransitUtils.safeUrl(value);
  },

  decodeHtml(str) {
    if (!str) return '';
    const raw = String(str);
    if (!raw.includes('&') && !raw.includes('<')) return raw.replace(/\s+/g, ' ').trim();
    htmlDecoderEl ||= document.createElement('textarea');
    htmlDecoderEl.innerHTML = raw;
    return htmlDecoderEl.value
      .replace(/&nbsp;/gi, ' ').replace(/&middot;/gi, '·').replace(/&#39;/g, "'")
      .replace(/<[^>]*>?/gm, ' ').replace(/\s+/g, ' ').trim();
  },

  renderDisruptionsBanner(lData) {
    const banner = document.getElementById('route-disruption-banner');
    const titleEl = document.getElementById('disruption-banner-title');
    const descEl = document.getElementById('disruption-banner-desc');

    // A train line shows its operator's GTFS-RT service alerts (railAlerts
    // from /api/line/<agency>:<code>), in the operator's own words.
    if (window.TransitUtils?.isRailLineId?.(this.activeLineId)) {
      this.renderRailAlertsBanner(lData, { banner, titleEl, descEl, t: window.TransitUtils.t });
      return;
    }

    const lId = String(lData.lineId || lData.id || this.activeLineId || '');
    const disruptions = (lData.disruptions || []).filter(d =>
      this.isDisruptionActive(d) &&
      d.severity === 'warning' && (
        (Array.isArray(d.linesAffected) && d.linesAffected.includes(lId)) ||
        (!d.linesAffected || d.linesAffected.length === 0)
      )
    );

    if (!banner || !titleEl || !descEl) return;

    if (disruptions.length > 0) {
      const d = disruptions[0];
      const sig = `${lId}|${disruptions.length}|${d.title || ''}`;
      if (this.bindDisruptionBannerDismiss?.(banner, sig)) return;
      const wasVisible = banner.style.display === 'flex';
      titleEl.textContent = window.TransitUtils.t('banner.alert', { title: this.decodeHtml(d.title) });
      descEl.textContent = this.decodeHtml(d.description || d.affectedStops || window.TransitUtils.t('banner.defaultDesc'));

      const btn = document.getElementById('btn-view-disruption-details');
      if (btn) {
        btn.textContent = window.TransitUtils.t('banner.details');
        btn.onclick = (e) => {
          e.preventDefault();
          this.openDisruptionsModal();
        };
      }
      banner.classList?.remove?.('u-hidden');
      banner.style.display = 'flex';
      this.syncLineBannerOffset?.();
      const announcement = [titleEl.textContent, descEl.textContent].filter(Boolean).join('. ');
      if (!wasVisible || this._lastDisruptionAnnouncement !== announcement) {
        this._lastDisruptionAnnouncement = announcement;
        window.TransitUtils?.announceStatus?.(announcement, 'assertive');
      }
    } else {
      banner.classList?.add?.('u-hidden');
      banner.style.display = 'none';
      this._lastDisruptionAnnouncement = null;
      this.syncLineBannerOffset?.();
    }
  },

  renderRailAlertsBanner(lData, { banner, titleEl, descEl, t }) {
    const alerts = Array.isArray(lData?.railAlerts) ? lData.railAlerts : [];
    if (!banner || !titleEl || !descEl) return;
    let drawer = document.getElementById('rail-alerts-drawer');
    if (alerts.length === 0) {
      banner.classList?.add?.('u-hidden');
      banner.style.display = 'none';
      banner.classList.remove('is-expanded');
      drawer?.remove();
      this._lastDisruptionAnnouncement = null;
      this.syncLineBannerOffset?.(); return;
    }
    const sig = `${String(this.activeLineId || '')}|${alerts.length}|${alerts[0].header || alerts[0].description || ''}`;
    if (this.bindDisruptionBannerDismiss?.(banner, sig)) return;
    const wasVisible = banner.style.display === 'flex';
    const lang = window.ArriboI18n?.lang || 'ca';
    const firstSentence = (s) => {
      const m = String(s || '').match(/^(.{20,140}?[.!?])(\s|$)/);
      return m ? m[1] : String(s || '').slice(0, 140);
    };
    const titleOf = (a) => a.header || firstSentence(a.description) || t('banner.defaultDesc');
    const langTag = (a) => (a.lang && a.lang !== lang ? ` [${String(a.lang).toUpperCase()}]` : '');
    const stopsOf = (a) => (Array.isArray(a.stops) && a.stops.length ? t('railAlert.stations', { names: a.stops.map(s => s.name).join(', ') }) : '');
    const extraDescOf = (a) => {
      const desc = String(a.description || '').trim();
      const hdr = String(a.header || '').trim();
      if (!desc) return '';
      if (hdr && hdr.toLowerCase().includes(desc.toLowerCase())) return '';
      if (!hdr && titleOf(a).toLowerCase() === desc.toLowerCase()) return '';
      return desc;
    };
    // The link comes from the operator's feed: web links only.
    const safeUrl = (u) => /^https?:\/\//i.test(String(u || ''));
    const first = alerts[0];
    titleEl.textContent = t('banner.alert', { title: titleOf(first) }) + langTag(first);
    descEl.textContent = [extraDescOf(first), stopsOf(first)].filter(Boolean).join(' · ');

    const contentEl = banner.querySelector('.disruption-banner-content');
    const wasOpen = Boolean(drawer && drawer.classList.contains('is-open'));
    if (!drawer && contentEl) {
      drawer = document.createElement('div');
      drawer.id = 'rail-alerts-drawer';
      drawer.className = 'rail-alerts-drawer';
      drawer.innerHTML = '<div class="rail-alerts-drawer-inner"><ul id="rail-alerts-list" class="rail-alerts-list"></ul></div>';
      contentEl.appendChild(drawer);
    }
    const list = drawer?.querySelector('#rail-alerts-list');
    if (list) {
      list.innerHTML = alerts.map(a => {
        const extra = extraDescOf(a);
        const stops = stopsOf(a);
        return `<li><strong>${this.esc(titleOf(a))}${this.esc(langTag(a))}</strong>${extra ? `<p>${this.esc(extra)}</p>` : ''}${stops ? `<p class="rail-alerts-stops">${this.esc(stops)}</p>` : ''}${safeUrl(a.url) ? `<a class="rail-alerts-link" href="${this.esc(a.url)}" target="_blank" rel="noopener noreferrer">${this.esc(t('railAlert.more'))}<span aria-hidden="true">↗</span></a>` : ''}</li>`;
      }).join('');
    }
    if (drawer) {
      drawer.classList.toggle('is-open', wasOpen);
      drawer.setAttribute('aria-hidden', wasOpen ? 'false' : 'true');
    }
    banner.classList.toggle('is-expanded', wasOpen);

    const btn = document.getElementById('btn-view-disruption-details');
    if (btn) {
      btn.hidden = false;
      const btnLabel = alerts.length > 1 ? t('railAlert.showAll', { n: alerts.length }) : t('banner.details');
      btn.innerHTML = `<span>${this.esc(btnLabel)}</span><svg class="disruption-banner-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg>`;
      btn.setAttribute('aria-expanded', wasOpen ? 'true' : 'false');
      btn.setAttribute('aria-controls', 'rail-alerts-drawer');
      btn.onclick = (e) => {
        e.preventDefault();
        const curDrawer = document.getElementById('rail-alerts-drawer');
        if (!curDrawer) return;
        const nextOpen = !curDrawer.classList.contains('is-open');
        curDrawer.classList.toggle('is-open', nextOpen);
        curDrawer.setAttribute('aria-hidden', nextOpen ? 'false' : 'true');
        banner.classList.toggle('is-expanded', nextOpen);
        btn.setAttribute('aria-expanded', nextOpen ? 'true' : 'false');
      };
    }
    banner.classList?.remove?.('u-hidden');
    banner.style.display = 'flex';
    this.syncLineBannerOffset?.();
    const announcement = [titleEl.textContent, descEl.textContent].filter(Boolean).join('. ');
    if (!wasVisible || this._lastDisruptionAnnouncement !== announcement) {
      this._lastDisruptionAnnouncement = announcement;
      window.TransitUtils?.announceStatus?.(announcement, 'assertive');
    }
  },

  renderUpstreamOutageBanner(isOutage) {
    const banner = document.getElementById('upstream-outage-banner');
    if (!banner) return;
    // The banner is about Mataró's bus feed; a rail line's data is its own.
    const onRail = window.TransitUtils?.isRailLineId?.(this.activeLineId);
    const wasVisible = banner.style.display === 'flex';
    const shouldShow = Boolean(isOutage && !onRail);
    banner.classList?.toggle?.('u-hidden', !shouldShow);
    banner.style.display = shouldShow ? 'flex' : 'none';
    this.syncLineBannerOffset?.();
    if (shouldShow && !wasVisible) {
      const title = document.getElementById('upstream-outage-banner-title')?.textContent?.trim() || window.TransitUtils.t('line.outageTitle');
      const desc = document.getElementById('upstream-outage-banner-desc')?.textContent?.trim() || window.TransitUtils.t('line.outageDesc');
      window.TransitUtils?.announceStatus?.([title, desc].filter(Boolean).join('. '), 'assertive');
    }
  },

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
      if (Array.isArray(deps) && deps.length) { this.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps.slice(0, 12)); } else {
        if (badge) badge.textContent = '0';
        if (failed && typeof window.TransitUtils?.renderErrorState === 'function') window.TransitUtils.renderErrorState(container, { message: t('rail.departuresError'), errorCode: 'rail_departures_failed', onRetry: () => this.renderRailPanel(lData), context: { screen: 'line', lineId, lineCode: lData?.code || '', stopId: stopId ? String(stopId) : '', stopName: stop?.name || '' } });
        else container.innerHTML = `<p class="rail-departures-note">${window.TransitUtils.esc(failed ? t('rail.departuresError') : t('rail.noDepartures'))}</p>`;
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
  },

  async checkUpstreamStatus() {
    try {
      if (!this._readyReq) this._readyReq = this._createRequest();
      const res = await this._readyReq.json('/api/ready');
      const isOutage = res.status === 'degraded' && (res.fleet?.anomaly === 'no_vehicles_during_service' || res.upstream?.canaryOk === false);
      this.renderUpstreamOutageBanner(isOutage);
    } catch {
      // Ignore network errors
    }
  },

  isDisruptionActive(d) {
    if (!d || d.active === false) return false;
    const now = Date.now();
    if (d.expiresAt) {
      const expTime = new Date(d.expiresAt).getTime();
      if (!isNaN(expTime) && expTime < now) return false;
    }
    const text = ((d.title || '') + ' ' + (d.description || '')).toLowerCase();
    if (/fins(?:\s+a)?\s+nou\s+av[ií]s|hasta\s+nuevo\s+aviso/i.test(text)) return true;

    const currentYear = new Date().getFullYear();
    const dates = [];
    // 'del 01/09 al 02/09'
    const rangeRegex = /(?:del|des de|des del)\s+(\d{1,2})[\/\.-](\d{1,2})(?:[\/\.-](\d{2,4}))?\s+(?:al|fins al|fins el|fins a|fins|a|fins les|hasta el)\s+(\d{1,2})[\/\.-](\d{1,2})(?:[\/\.-](\d{2,4}))?/gi;
    let m;
    while ((m = rangeRegex.exec(text)) !== null) {
      let year = m[6] ? parseInt(m[6], 10) : currentYear;
      if (year < 100) year += 2000;
      dates.push(new Date(year, parseInt(m[5], 10) - 1, parseInt(m[4], 10), 23, 59, 59));
    }
    // '05/09/2026'
    const standaloneRegex = /\b(\d{1,2})[\/\.-](\d{1,2})[\/\.-](\d{4})\b/g;
    while ((m = standaloneRegex.exec(text)) !== null) {
      dates.push(new Date(parseInt(m[3], 10), parseInt(m[2], 10) - 1, parseInt(m[1], 10), 23, 59, 59));
    }
    // Time check like 'a 22.30 hores'
    const timeRegex = /(?:a|fins a|fins les|fins a les)\s+(\d{1,2})[.:](\d{2})\s*(?:h|hores)?/gi;
    let lastTime = null;
    while ((m = timeRegex.exec(text)) !== null) lastTime = m;

    if (dates.length > 0) {
      dates.sort((a, b) => b.getTime() - a.getTime());
      const expiry = dates[0];
      if (lastTime) {
        const h = parseInt(lastTime[1], 10), min = parseInt(lastTime[2], 10);
        if (h >= 0 && h <= 23 && min >= 0 && min <= 59) expiry.setHours(h, min, 0, 0);
      }
      if (expiry.getTime() < now) return false;
    }
    return true;
  },

  _openModalBackdrop(backdrop, focusEl, opts = {}) {
    if (!backdrop) return;
    const mgr = window.TransitUtils?.ModalFocusManager;
    if (mgr) {
      mgr.open(backdrop, { initialFocus: focusEl || undefined, onClose: opts.onClose || (() => this._closeModalBackdrop(backdrop)), fallbackFocus: opts.fallbackFocus, trigger: opts.trigger });
      return;
    }
    backdrop.classList.add('active');
    const target = focusEl || backdrop.querySelector('.modal-close-btn, [tabindex], button, input, a');
    if (target && typeof target.focus === 'function') {
      if (typeof requestAnimationFrame === 'function') requestAnimationFrame(() => target.focus());
      else target.focus();
    }
  },

  _closeModalBackdrop(backdrop, opts = {}) {
    if (!backdrop) return;
    if (backdrop.id === 'disruptions-modal-backdrop') this._clearDisruptionsSearchDebounce();
    const mgr = window.TransitUtils?.ModalFocusManager;
    if (mgr) { mgr.close(backdrop, opts); return; }
    backdrop.classList.remove('active');
  },

  _clearDisruptionsSearchDebounce() {
    if (this._disruptionsSearchTimer) { clearTimeout(this._disruptionsSearchTimer); this._disruptionsSearchTimer = null; }
  },

  _prepareDisruptions(disruptions) {
    if (!Array.isArray(disruptions) || disruptions.length === 0) return [];
    if (disruptions[PREPARED_DISRUPTION_LIST]) return disruptions;
    const prepared = [];
    for (const d of disruptions) {
      if (!d) continue;
      if (d[PREPARED_DISRUPTION]) { prepared.push(d); continue; }
      if (!this.isDisruptionActive(d)) continue;
      const title = this.decodeHtml(d.title);
      const affectedCities = d.affectedCities ? this.decodeHtml(String(d.affectedCities).trim()) : '';
      const affectedLines = d.affectedLines ? this.decodeHtml(d.affectedLines) : '';
      const affectedStops = d.affectedStops ? this.decodeHtml(d.affectedStops) : '';
      const description = this.decodeHtml(d.description);
      const searchText = [title, affectedLines, affectedCities, description].join('\0').toLowerCase();
      const isRail = d.mode === 'rail' || d.mode === 'metro' || d.mode === 'tram' || /\b(rodalies|renfe|fgc|tram|metro)\b/i.test(`${affectedCities} ${title}`);
      const iconSvg = isRail ? '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="4" y="3" width="16" height="16" rx="2"/><path d="M4 11h16M12 3v8m-4 8-2 3m10 0-2-3"/></svg>' : CANONICAL_BUS_ICON_SVG;
      const opLabel = affectedCities || (/^L[1-8]\b/i.test(affectedLines) ? 'Mataró Bus' : '');
      const langAttr = /\b(circulaci[oó]n|ferroviaria|tramo|mediante|servicios de la l[ií]nea|hasta nuevo aviso)\b/i.test(`${title} ${description}`) ? ' lang="es"' : '';
      const cardHtml = `<div class="disruption-item-card">`
        + `<div class="disruption-header-row"><span class="disruption-title"${langAttr}>⚠️ ${this.esc(title)}</span>${opLabel ? `<span class="disruption-tag">${this.esc(opLabel)}</span>` : ''}</div>`
        + `${d.affectedLines ? `<div class="disruption-lines-badge">${iconSvg} ${this.esc(affectedLines)}</div>` : ''}${d.affectedStops ? `<div class="disruption-affected-stops">🚏 ${this.esc(affectedStops)}</div>` : ''}`
        + `<div class="disruption-body-text"${langAttr}>${this.esc(description)}</div></div>`;
      prepared.push({ ...d, [PREPARED_DISRUPTION]: { searchText, cardHtml } });
    }
    prepared[PREPARED_DISRUPTION_LIST] = true;
    return prepared;
  },

  async openDisruptionsModal(filterQuery = '') {
    const backdrop = document.getElementById('disruptions-modal-backdrop');
    const container = document.getElementById('disruptions-list-container');
    const searchInput = document.getElementById('disruptions-search-input');
    if (!backdrop || !container) return;

    this._clearDisruptionsSearchDebounce();
    this._openModalBackdrop(backdrop, searchInput);
    if (searchInput && filterQuery) searchInput.value = filterQuery;

    const reqId = (this._disruptionsReq = (this._disruptionsReq || 0) + 1);
    if (!this._disruptionsReqHandle) this._disruptionsReqHandle = this._createRequest();
    try {
      this._lastRenderedDisruptionCards = null;
      container.innerHTML = `<div class="u-state-box">${this.esc(window.TransitUtils.t('app.disruptionsLoading'))}</div>`;
      const res = await this._disruptionsReqHandle.json('/api/disruptions');
      if (reqId !== this._disruptionsReq) return;
      const mataroDisruptions = res.disruptions || [];
      const railAlerts = (this.activeLineId && Array.isArray(this.activeLineData?.railAlerts))
        ? this.activeLineData.railAlerts.map(a => ({
            title: a.header || a.title || '', description: a.description || '',
            affectedLines: Array.isArray(a.lines) && a.lines.length ? a.lines.join(', ') : (this.activeLineData?.code || ''),
            affectedCities: this.activeLineData?.agency || '', url: a.url || '', active: true
          }))
        : [];
      const seenKeys = new Set(railAlerts.map(a => `${a.title}|${a.description}`));
      const merged = [...railAlerts];
      for (const d of mataroDisruptions) {
        const k = `${d.title || ''}|${d.description || ''}`;
        if (seenKeys.has(k)) continue;
        seenKeys.add(k);
        merged.push(d);
      }
      const disruptions = this._prepareDisruptions(merged);
      this._lastDisruptions = disruptions;
      this.renderDisruptionsList(disruptions, searchInput ? searchInput.value : '');

      if (searchInput) {
        searchInput.oninput = (e) => {
          const val = e.target.value;
          this._clearDisruptionsSearchDebounce();
          if (!String(val || '').trim()) { this.renderDisruptionsList(disruptions, val); return; }
          this._disruptionsSearchTimer = setTimeout(() => {
            this._disruptionsSearchTimer = null;
            if (reqId !== this._disruptionsReq || !backdrop.classList.contains('active')) return;
            this.renderDisruptionsList(disruptions, val);
          }, 120);
        };
      }
    } catch (err) {
      if (err?.name === 'AbortError' || reqId !== this._disruptionsReq) return;
      this._lastRenderedDisruptionCards = null;
      if (typeof window.TransitUtils?.renderErrorState === 'function') window.TransitUtils.renderErrorState(container, { message: window.TransitUtils.t('app.disruptionsError', { err: err.message }), errorCode: 'disruptions_load_failed', onRetry: () => this.openDisruptionsModal(), context: { screen: this.activeLineId ? 'line' : 'landing', lineId: this.activeLineId || '' } });
      else container.innerHTML = `<div class="u-state-box">${this.esc(window.TransitUtils.t('app.disruptionsError', { err: err.message }))}</div>`;
    }
  },

  renderDisruptionsList(disruptions, query = '') {
    const container = document.getElementById('disruptions-list-container');
    if (!container) return;
    const prepared = this._prepareDisruptions(disruptions);
    const q = (query || '').toLowerCase().trim();
    const filtered = q ? prepared.filter(d => d[PREPARED_DISRUPTION].searchText.includes(q)) : prepared;

    if (filtered.length === 0) {
      this._lastRenderedDisruptionCards = null;
      this._lastRenderedDisruptionsContainer = container;
      container.innerHTML = `<div class="u-state-box">${this.esc(window.TransitUtils.t('app.disruptionsEmpty'))}</div>`;
      return;
    }

    const prev = this._lastRenderedDisruptionCards;
    if (this._lastRenderedDisruptionsContainer === container && Array.isArray(prev) &&
        prev.length === filtered.length && filtered.every((d, i) => d[PREPARED_DISRUPTION].cardHtml === prev[i])) {
      return;
    }
    const cardHtmls = filtered.map(d => d[PREPARED_DISRUPTION].cardHtml);
    container.innerHTML = cardHtmls.join('');
    this._lastRenderedDisruptionCards = cardHtmls;
    this._lastRenderedDisruptionsContainer = container;
  },

  openJournalismModal(hours = 24, initialFilter = null, agencyId = null) {
    const params = new URLSearchParams();
    if (hours && Number(hours) !== 24) params.set('h', String(hours));
    if (agencyId && agencyId !== 'mataro') {
      params.set('xarxa', String(agencyId));
    }
    if (initialFilter) params.set('q', String(initialFilter));
    const qs = params.toString() ? '?' + params.toString() : '';
    window.location.href = `/dades${qs}`;
  }
  });
})();
