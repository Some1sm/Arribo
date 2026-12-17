import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';
import { buildDepartureRowsHtml } from './departures-rows.js';

export function renderTargetCardLoading(lData, stopName, stopCode = '...', destName = null) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  if (stopName === undefined) stopName = t('stop.selected');
  const titleEl = document.getElementById('target-stop-title');
  const codeEl = document.getElementById('target-stop-code');
  const dirSubEl = document.getElementById('target-direction-sub');
  const etaBigEl = document.getElementById('eta-big-display');
  const etaClockEl = document.getElementById('eta-clock-display');
  const etaPillEl = document.getElementById('eta-status-pill');
  const etaStatusText = document.getElementById('eta-status-text');
  const lineTagEl = document.getElementById('target-line-tag');
  const destEl = document.getElementById('next-bus-dest');
  const opEl = document.getElementById('target-operator-name');
  const depContainer = document.getElementById('departures-list-container');
  const depBadge = document.getElementById('dep-count-badge');

  if (titleEl) titleEl.textContent = stopName;
  if (codeEl) codeEl.textContent = stopCode;
  if (dirSubEl) dirSubEl.textContent = lData?.directions?.[0]?.name || t('stop.loadSchedules');
  if (lineTagEl && lData) {
    lineTagEl.textContent = lData.code || lData.id || 'C-10';
    lineTagEl.classList.add('target-line-pill');
    if (lData.color) {
      lineTagEl.style.background = lData.color;
      lineTagEl.style.color = TransitUtils?.contrastInk?.(lData.color, lData.textColor) || '#111315';
    }
  }
  if (destEl) destEl.textContent = destName || lData?.directions?.[0]?.name || t('stop.loadSync');
  if (opEl && lData) opEl.textContent = lData.agency || t('stop.operatorFallback');

  if (etaBigEl) {
    etaBigEl.classList.remove('is-empty-state');
    etaBigEl.innerHTML = `<span class="eta-loading-box"><span class="loading-spinner-inline"></span> ${this.esc(t('stop.loadSync'))}</span>`;
  }
  if (etaClockEl) {
    etaClockEl.innerHTML = `<span class="cockpit-val-loading"><span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;"></span> ${this.esc(t('stop.loadNext'))}</span>`;
  }
  if (etaPillEl && etaStatusText) {
    etaPillEl.className = 'eta-status-pill';
    etaPillEl.style.background = 'rgba(255,255,255,0.06)';
    etaPillEl.style.color = 'var(--text-secondary)';
    etaStatusText.innerHTML = `<span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;margin-right:4px;"></span> ${this.esc(t('stop.loadGps'))}`;
  }
  if (depContainer) {
    depContainer.innerHTML = `
      <div class="departures-loading-placeholder">
        <span class="loading-spinner-inline"></span>
        ${this.esc(t('stop.loadDepartures'))}
      </div>
    `;
  }
  if (depBadge) {
    depBadge.textContent = '...';
  }
}

export function getCurrentTargetStop() {
  if (this.currentTargetStop && (this.currentTargetStop.lat || this.currentTargetStop.id || this.currentTargetStop.code)) {
    if (this.currentTargetStop.lat && this.currentTargetStop.lon) return this.currentTargetStop;
  }
  const routeKey = `${this.activeLineId}_${this.activeDirection}`;
  const savedStopId = this.targetStopsByLine[routeKey] || this.targetStopsByLine[this.activeLineId];
  const selectVal = document.getElementById('target-stop-select')?.value;
  const targetId = savedStopId || selectVal || this.currentTargetStop?.id || this.currentTargetStop?.code;

  if (targetId) {
    const match = (this.activeLineData?.stops || []).find(s =>
      String(s.id) === String(targetId) || String(s.code) === String(targetId) || String(s.mouteStopId) === String(targetId)
    ) || (this.allStops || []).find(s =>
      String(s.id) === String(targetId) || String(s.code) === String(targetId) || String(s.mouteStopId) === String(targetId)
    );
    if (match) return match;
  }

  if (this.activeLineData?.targetStop) {
    return this.activeLineData.targetStop;
  }

  if (this.activeLineData?.stops && this.activeLineData.stops.length > 0) {
    return this.activeLineData.stops[0];
  }

  return this.currentTargetStop || null;
}

export function renderTargetCard(data, lData) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const titleEl = document.getElementById('target-stop-title');
  const codeEl = document.getElementById('target-stop-code');
  const dirSubEl = document.getElementById('target-direction-sub');
  const etaBigEl = document.getElementById('eta-big-display');
  const etaClockEl = document.getElementById('eta-clock-display');
  const etaPillEl = document.getElementById('eta-status-pill');
  const etaStatusText = document.getElementById('eta-status-text');
  const lineTagEl = document.getElementById('target-line-tag');
  const destEl = document.getElementById('next-bus-dest');
  const opEl = document.getElementById('target-operator-name');
  const mapsLinkEl = document.getElementById('target-maps-link');

  const stop = data.targetStop || {};
  this.currentTargetStop = stop;
  this.currentTargetStopData = data;
  this.currentTargetLineData = lData;
  const next = data.nextBus || (data.upcomingDepartures && data.upcomingDepartures[0]) || null;

  if (titleEl) titleEl.textContent = stop.name || t('stop.fallbackName');
  if (codeEl) codeEl.textContent = stop.code || stop.id || '--';
  if (dirSubEl) {
    if (data.calendarInfo?.calendarTag) {
      dirSubEl.innerHTML = `${this.esc(data.directionName || t('common.inService'))}<span class="nerd-only"><span aria-hidden="true"> • </span><span class="calendar-tag-badge">📅 ${this.esc(data.calendarInfo.calendarTag)}</span></span>`;
    } else {
      dirSubEl.textContent = data.directionName || t('common.inService');
    }
  }

  if (lineTagEl && lData) {
    lineTagEl.textContent = lData.code || lData.id || 'C-10';
    lineTagEl.classList.add('target-line-pill');
    if (lData.color) {
      lineTagEl.style.background = lData.color;
      lineTagEl.style.color = TransitUtils?.contrastInk?.(lData.color, lData.textColor) || '#111315';
    }
  }

  if (destEl) destEl.textContent = next?.destination || data.directionName || lData?.directions?.[0]?.name || '—';
  if (opEl && lData) opEl.textContent = lData.agency || t('stop.operatorFallback');

  const targetSelect = document.getElementById('target-stop-select');
  if (targetSelect && (stop.id || stop.code)) {
    const matchOpt = Array.from(targetSelect.options).find(opt =>
      String(opt.value) === String(stop.id) ||
      String(opt.value) === String(stop.code) ||
      String(opt.value) === String(stop.mouteStopId)
    );
    if (matchOpt && targetSelect.value !== matchOpt.value) {
      targetSelect.value = matchOpt.value;
    }
  }

  if (mapsLinkEl) {
    if (stop.lat && stop.lon) {
      mapsLinkEl.href = `https://www.google.com/maps/search/?api=1&query=${stop.lat},${stop.lon}`;
    } else {
      const query = encodeURIComponent((stop.name || 'Mataró') + ' Mataró');
      mapsLinkEl.href = `https://www.google.com/maps/search/?api=1&query=${query}`;
    }
  }

  const planAction = document.getElementById('btn-target-plan-from');
  if (planAction) {
    planAction.href = `/plan?from=${encodeURIComponent(stop.name || '')}`;
    planAction.title = stop.name ? t('stop.planFrom', { name: stop.name }) : t('stop.planTitle');
  }
  this.updateTargetFavButton(stop.id || stop.code);

  if (!data._railPending) {
    this.renderEtaDisplay(next, etaBigEl, etaClockEl, etaPillEl, etaStatusText);
    this.renderDeparturesInto('departures-list-container', 'dep-count-badge', data.upcomingDepartures || []);
  } else {
    if (etaBigEl) {
      etaBigEl.classList.remove('is-empty-state');
      etaBigEl.innerHTML = '<span class="loading-spinner-inline" style="width:22px; height:22px; border-width:3px;"></span>';
    }
    if (etaClockEl) etaClockEl.textContent = t('stop.loadDepartures');
  }
  this.renderRailPanel(lData);
}

export function updateTargetFavButton(stopId) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const favBtn = document.getElementById('btn-target-toggle-fav');
  if (!favBtn) return;
  const currentId = stopId || this.currentTargetStop?.id || this.currentTargetStop?.code || this.getCurrentTargetStop()?.id;
  const isFav = currentId ? this.isFavoriteStop(currentId) : false;
  favBtn.classList.toggle('is-favorite', isFav);
  favBtn.setAttribute('aria-pressed', isFav ? 'true' : 'false');
  const starEl = document.getElementById('target-fav-star');
  if (starEl) {
    starEl.textContent = isFav ? '⭐' : '☆';
  }
  const textEl = document.getElementById('target-fav-text');
  if (textEl) {
    textEl.textContent = t('fav.label');
  }
  favBtn.title = isFav ? t('fav.targetIsFav') : t('fav.targetAdd');
}

export function renderEtaDisplay(next, etaBigEl, etaClockEl, etaPillEl, etaStatusText) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  if (etaBigEl) etaBigEl.classList.toggle('is-empty-state', !next);
  if (next) {
    const rawClock = (next.expectedIso && !next.expectedIso.startsWith('0001-') && !next.expectedIso.startsWith('1970-'))
      ? new Date(next.expectedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
      : (next.departureTime || '--:--');
    const clockTime = this.formatTimeHHMM(rawClock);

    const isTomorrow = next.isToday === false && !next.isRealTime && !next.isEstimated;
    const isFirstMorning = isTomorrow && (next.isFirstOfDay === true || next.isNextService === true);
    const isFirstToday = next.isToday === true && (next.isFirstOfDay === true || next.isNextService === true) && !next.isRealTime && !next.isEstimated;

    if (isFirstMorning) {
      if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
      if (etaClockEl) etaClockEl.textContent = t('stop.firstTomorrow', { time: clockTime });
      if (etaPillEl && etaStatusText) {
        etaPillEl.className = 'eta-status-pill scheduled';
        etaStatusText.textContent = t('stop.resumesMorning');
      }
    } else if (isFirstToday && (next.minutesAway === undefined || next.minutesAway > 180)) {
      if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
      if (etaClockEl) etaClockEl.textContent = t('stop.firstToday', { time: clockTime });
      if (etaPillEl && etaStatusText) {
        etaPillEl.className = 'eta-status-pill scheduled';
        etaStatusText.textContent = t('stop.firstService');
      }
    } else {
      const mins = next.minutesAway;
      const minsDisplay = (mins !== undefined && mins !== null)
        ? (mins <= 0 ? t('stop.imminent') : (mins === 1 ? '1 min' : `${mins} min`))
        : (next.formattedStatus || clockTime);

      const rawSched = next.aimedIso
        ? new Date(next.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
        : (next.departureTime || null);
      const schedTime = rawSched ? this.formatTimeHHMM(rawSched) : null;
      const isDiff = schedTime && schedTime !== clockTime && (next.isRealTime || next.isEstimated);

      if (etaBigEl) etaBigEl.textContent = minsDisplay;

      if (etaClockEl) {
        if (isDiff) {
          etaClockEl.innerHTML = `${this.esc(t('stop.estTime'))} <strong>${this.esc(clockTime)}</strong> <span class="eta-sched-tag" title="${this.esc(t('stop.officialTitle'))}">(${this.esc(t('stop.official'))} <strong>${this.esc(schedTime)}</strong>)</span>`;
        } else {
          etaClockEl.textContent = `${t('stop.estTime')} ${clockTime}`;
        }
      }

      if (etaPillEl && etaStatusText) {
        etaPillEl.className = 'eta-status-pill';
        const fresh = TransitUtils?.freshness?.(next);
        const isStaleLive = Boolean(fresh?.stale && next.isRealTime);
        if (fresh) etaPillEl.title = fresh.label;
        if (next.delayStatus === 'regulating' || next.isRegulating || next.isTerminalLayover) {
          etaPillEl.classList.add('regulating');
          etaStatusText.textContent = next.originTerminalName ? t('stop.regulatingAt', { name: next.originTerminalName }) : t('stop.regulatingTerminus');
          if (next.originTerminalName && next.originDepartureTime) {
            if (etaClockEl) {
              etaClockEl.innerHTML = `${this.esc(t('stop.arrivesHere'))} <strong>${this.esc(this.formatTimeHHMM(next.departureTime))}</strong> <span style="color:var(--accent-regulating); font-weight:700; margin-left:6px;">(${this.esc(t('stop.leavesFrom', { name: next.originTerminalName }))} <strong>${this.esc(this.formatTimeHHMM(next.originDepartureTime))}</strong>)</span>`;
            }
          } else if (next.arrivalTime && next.departureTime) {
            const cleanArr = this.formatTimeHHMM(next.arrivalTime);
            const cleanDep = this.formatTimeHHMM(next.departureTime);
            const aSec = this.timeStringToSeconds(cleanArr);
            const dSec = this.timeStringToSeconds(cleanDep);
            if (aSec < dSec) {
              if (etaClockEl) {
                etaClockEl.innerHTML = `${this.esc(t('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong> <span style="color:var(--accent-regulating); font-weight:700; margin-left:6px;">(${this.esc(t('stop.arrivalLabel'))} <strong>${this.esc(cleanArr)}</strong>)</span>`;
              }
            } else if (etaClockEl) {
              etaClockEl.innerHTML = `${this.esc(t('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong>`;
            }
          }
        } else if (next.delayStatus === 'delayed') {
          etaPillEl.classList.add('delayed');
          const cleanDelay = (next.delayBadgeText || '+2 min').replace(/retard/gi, '').trim();
          etaStatusText.textContent = t('stop.delayedTag', { delay: cleanDelay });
        } else if (next.delayStatus === 'early') {
          etaPillEl.classList.add('early');
          const cleanEarly = (next.delayBadgeText || '-2 min').replace(/avançat/gi, '').trim();
          etaStatusText.textContent = t('stop.earlyTag', { delay: cleanEarly });
        } else if (next.isEstimated) {
          etaPillEl.classList.add('estimated');
          etaStatusText.textContent = t('stop.estimatedOnRoute');
        } else if (next.isRealTime) {
          etaPillEl.classList.add(isStaleLive ? 'estimated' : 'live');
          etaStatusText.textContent = isStaleLive ? (fresh.label || t('stop.lastKnown')) : t('stop.liveActive');
        } else {
          etaPillEl.classList.add('scheduled');
          etaStatusText.textContent = t('stop.theoretical');
        }
      }
    }
  } else {
    if (etaBigEl) etaBigEl.textContent = t('stop.noBus');
    if (etaClockEl) etaClockEl.textContent = t('stop.noService90');
    if (etaPillEl && etaStatusText) {
      etaPillEl.className = 'eta-status-pill scheduled';
      etaStatusText.textContent = t('stop.noRuns');
    }
  }
}

export function renderDeparturesInto(containerId, badgeId, departures) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const container = document.getElementById(containerId);
  const badge = document.getElementById(badgeId);
  if (!container) return;

  if (badge) badge.textContent = t(departures.length === 1 ? 'dep.countOne' : 'dep.count', { n: departures.length });

  if (!departures || departures.length === 0) {
    container.innerHTML = `
      <div class="departure-item" style="justify-content: center; color: var(--text-muted); font-size: 0.8rem; padding: 1.25rem;">
        ${this.esc(t('dep.none'))}
      </div>
    `;
    return;
  }

  const targetStopSeq = this.activeLineData?.targetStop?.seq || null;
  const targetStopId = this.targetStopId || this.activeLineData?.targetStop?.id || null;
  const targetStop = (this.activeLineData?.stops || []).find(s => String(s.id) === String(targetStopId)) || this.activeLineData?.targetStop || null;
  const cancelledBanner = targetStop?.isCancelled ? `
    <div class="cancelled-stop-banner">
      <span class="cancelled-stop-banner-icon">⚠️</span>
      <div><strong>${this.esc(t('dep.cancelledTitle'))}</strong> ${this.esc(t('dep.cancelledText'))}</div>
    </div>
  ` : '';

  container.innerHTML = cancelledBanner + this.buildDepartureRowsHtml(departures, {
    stopSeq: targetStopSeq,
    stopId: targetStopId,
    showLineBadge: false,
    showDestination: this.activeDirection === 'both' || this.activeLineData?.direction === 'both',
    fallbackLineId: this.activeLineId || ''
  });
}

export const departuresMethods = {
  renderTargetCardLoading,
  getCurrentTargetStop,
  renderTargetCard,
  updateTargetFavButton,
  renderEtaDisplay,
  buildDepartureRowsHtml,
  renderDeparturesInto
};
