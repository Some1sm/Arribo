/* global TransitApp */
(() => {
  'use strict';

  function getTargetCardElements() {
    return {
      titleEl: document.getElementById('target-stop-title'),
      codeEl: document.getElementById('target-stop-code'),
      dirSubEl: document.getElementById('target-direction-sub'),
      etaBigEl: document.getElementById('eta-big-display'),
      etaClockEl: document.getElementById('eta-clock-display'),
      etaPillEl: document.getElementById('eta-status-pill'),
      etaStatusText: document.getElementById('eta-status-text'),
      lineTagEl: document.getElementById('target-line-tag'),
      destEl: document.getElementById('next-bus-dest'),
      opEl: document.getElementById('target-operator-name')
    };
  }

  function applyTargetLineTag(lineTagEl, lData) {
    if (!lineTagEl || !lData) return;
    lineTagEl.textContent = lData.code || lData.id || 'C-10';
    lineTagEl.classList.add('target-line-pill');
    if (lData.color) {
      lineTagEl.style.background = lData.color;
      lineTagEl.style.color = window.TransitUtils?.contrastInk?.(lData.color, lData.textColor) || '#111315';
    }
  }

  Object.assign(TransitApp.prototype, {
  renderTargetCardLoading(lData, stopName, stopCode = '...', destName = null) {
    if (stopName === undefined) stopName = window.TransitUtils.t('stop.selected');
    const {
      titleEl,
      codeEl,
      dirSubEl,
      etaBigEl,
      etaClockEl,
      etaPillEl,
      etaStatusText,
      lineTagEl,
      destEl,
      opEl
    } = getTargetCardElements();
    const depContainer = document.getElementById('departures-list-container');
    const depBadge = document.getElementById('dep-count-badge');

    if (titleEl) titleEl.textContent = stopName;
    if (codeEl) codeEl.textContent = stopCode;
    if (dirSubEl) dirSubEl.textContent = lData?.directions?.[0]?.name || window.TransitUtils.t('stop.loadSchedules');
    applyTargetLineTag(lineTagEl, lData);
    if (destEl) destEl.textContent = destName || lData?.directions?.[0]?.name || window.TransitUtils.t('stop.loadSync');
    if (opEl && lData) opEl.textContent = lData.agency || window.TransitUtils.t('stop.operatorFallback');

    if (etaBigEl) {
      etaBigEl.classList.remove('is-empty-state');
      etaBigEl.innerHTML = `<span class="eta-loading-box"><span class="loading-spinner-inline"></span> ${this.esc(window.TransitUtils.t('stop.loadSync'))}</span>`;
    }
    if (etaClockEl) {
      etaClockEl.innerHTML = `<span class="cockpit-val-loading"><span class="loading-spinner-inline loading-spinner-inline--xs"></span> ${this.esc(window.TransitUtils.t('stop.loadNext'))}</span>`;
    }
    if (etaPillEl && etaStatusText) {
      etaPillEl.className = 'eta-status-pill';
      etaPillEl.style.background = 'rgba(255,255,255,0.06)';
      etaPillEl.style.color = 'var(--text-secondary)';
      etaStatusText.innerHTML = `<span class="loading-spinner-inline loading-spinner-inline--xs loading-spinner-inline--gap-xs"></span> ${this.esc(window.TransitUtils.t('stop.loadGps'))}`;
    }
    if (depContainer) {
      depContainer.innerHTML = `
        <div class="departures-loading-placeholder">
          <span class="loading-spinner-inline"></span>
          ${this.esc(window.TransitUtils.t('stop.loadDepartures'))}
        </div>
      `;
    }
    if (depBadge) {
      depBadge.textContent = '...';
    }
  },

  getCurrentTargetStop() {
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
  },

  renderTargetCard(data, lData) {
    const {
      titleEl,
      codeEl,
      dirSubEl,
      etaBigEl,
      etaClockEl,
      etaPillEl,
      etaStatusText,
      lineTagEl,
      destEl,
      opEl
    } = getTargetCardElements();
    const mapsLinkEl = document.getElementById('target-maps-link');

    const stop = data.targetStop || {};
    this.currentTargetStop = stop;
    this.currentTargetStopData = data;
    this.currentTargetLineData = lData;
    const next = data.nextBus || (data.upcomingDepartures && data.upcomingDepartures[0]) || null;

    if (titleEl) titleEl.textContent = stop.name || window.TransitUtils.t('stop.fallbackName');
    if (codeEl) codeEl.textContent = stop.code || stop.id || '--';
    if (dirSubEl) {
      if (data.calendarInfo?.calendarTag) {
        dirSubEl.innerHTML = `${this.esc(data.directionName || window.TransitUtils.t('common.inService'))}<span class="nerd-only"><span aria-hidden="true"> • </span><span class="calendar-tag-badge">📅 ${this.esc(data.calendarInfo.calendarTag)}</span></span>`;
      } else {
        dirSubEl.textContent = data.directionName || window.TransitUtils.t('common.inService');
      }
    }

    applyTargetLineTag(lineTagEl, lData);

    if (destEl) destEl.textContent = next?.destination || data.directionName || lData?.directions?.[0]?.name || '—';
    if (opEl && lData) opEl.textContent = lData.agency || window.TransitUtils.t('stop.operatorFallback');

    // Synchronize target-stop-select dropdown to match the target stop code/id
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

    // Update target stop quick actions
    const planAction = document.getElementById('btn-target-plan-from');
    if (planAction) {
      planAction.href = `/plan?from=${encodeURIComponent(stop.name || '')}`;
      planAction.title = stop.name ? window.TransitUtils.t('stop.planFrom', { name: stop.name }) : window.TransitUtils.t('stop.planTitle');
    }
    this.updateTargetFavButton(stop.id || stop.code);

    if (!data._railPending) {
      this.renderEtaDisplay(next, etaBigEl, etaClockEl, etaPillEl, etaStatusText);
      this.renderDeparturesInto('departures-list-container', 'dep-count-badge', data.upcomingDepartures || []);
    } else {
      if (etaBigEl) {
        etaBigEl.classList.remove('is-empty-state');
        etaBigEl.innerHTML = '<span class="loading-spinner-inline loading-spinner-inline--lg"></span>';
      }
      if (etaClockEl) etaClockEl.textContent = window.TransitUtils.t('stop.loadDepartures');
    }
    this.renderRailPanel(lData);
  },

  updateTargetFavButton(stopId) {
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
      textEl.textContent = window.TransitUtils.t('fav.label');
    }
    favBtn.title = isFav ? window.TransitUtils.t('fav.targetIsFav') : window.TransitUtils.t('fav.targetAdd');
  },

  renderEtaDisplay(next, etaBigEl, etaClockEl, etaPillEl, etaStatusText) {
    if (etaBigEl) etaBigEl.classList.toggle('is-empty-state', !next);
    if (next) {
      const rawClock = (next.expectedIso && !next.expectedIso.startsWith('0001-') && !next.expectedIso.startsWith('1970-'))
        ? new Date(next.expectedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
        : (next.departureTime || '--:--');
      const clockTime = this.formatTimeHHMM(rawClock);

      // A departure is ONLY the first service of tomorrow / morning resumption if explicitly tomorrow & not live/estimated
      const isTomorrow = next.isToday === false && !next.isRealTime && !next.isEstimated;
      const isFirstMorning = isTomorrow && (next.isFirstOfDay === true || next.isNextService === true);
      const isFirstToday = next.isToday === true && (next.isFirstOfDay === true || next.isNextService === true) && !next.isRealTime && !next.isEstimated;

      if (isFirstMorning) {
        if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
        if (etaClockEl) etaClockEl.textContent = window.TransitUtils.t('stop.firstTomorrow', { time: clockTime });
        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill scheduled';
          etaStatusText.textContent = window.TransitUtils.t('stop.resumesMorning');
        }
      } else if (isFirstToday && (next.minutesAway === undefined || next.minutesAway > 180)) {
        if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
        if (etaClockEl) etaClockEl.textContent = window.TransitUtils.t('stop.firstToday', { time: clockTime });
        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill scheduled';
          etaStatusText.textContent = window.TransitUtils.t('stop.firstService');
        }
      } else {
        const mins = next.minutesAway;
        const minsDisplay = (mins !== undefined && mins !== null)
          ? (mins <= 0 ? window.TransitUtils.t('stop.imminent') : (mins === 1 ? '1 min' : `${mins} min`))
          : (next.formattedStatus || clockTime);

        const rawSched = next.aimedIso
          ? new Date(next.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
          : (next.departureTime || null);
        const schedTime = rawSched ? this.formatTimeHHMM(rawSched) : null;
        const isDiff = schedTime && schedTime !== clockTime && (next.isRealTime || next.isEstimated);

        if (etaBigEl) etaBigEl.textContent = minsDisplay;
        
        if (etaClockEl) {
          if (isDiff) {
            etaClockEl.innerHTML = `${this.esc(window.TransitUtils.t('stop.estTime'))} <strong>${this.esc(clockTime)}</strong> <span class="eta-sched-tag" title="${this.esc(window.TransitUtils.t('stop.officialTitle'))}">(${this.esc(window.TransitUtils.t('stop.official'))} <strong>${this.esc(schedTime)}</strong>)</span>`;
          } else {
            etaClockEl.textContent = `${window.TransitUtils.t('stop.estTime')} ${clockTime}`;
          }
        }

        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill';
          // Freshness provenance: when the upstream prediction is stale
          // (fallback data or old observation), say so in plain text instead
          // of presenting it as a live countdown.
          const fresh = window.TransitUtils?.freshness?.(next);
          const isStaleLive = Boolean(fresh?.stale && next.isRealTime);
          if (fresh) etaPillEl.title = fresh.label;
          if (next.delayStatus === 'regulating' || next.isRegulating || next.isTerminalLayover) {
            etaPillEl.classList.add('regulating');
            etaStatusText.textContent = next.originTerminalName ? window.TransitUtils.t('stop.regulatingAt', { name: next.originTerminalName }) : window.TransitUtils.t('stop.regulatingTerminus');
            if (next.originTerminalName && next.originDepartureTime) {
              if (etaClockEl) {
                etaClockEl.innerHTML = `${this.esc(window.TransitUtils.t('stop.arrivesHere'))} <strong>${this.esc(this.formatTimeHHMM(next.departureTime))}</strong> <span class="u-text-regulating">(${this.esc(window.TransitUtils.t('stop.leavesFrom', { name: next.originTerminalName }))} <strong>${this.esc(this.formatTimeHHMM(next.originDepartureTime))}</strong>)</span>`;
              }
            } else if (next.arrivalTime && next.departureTime) {
              const cleanArr = this.formatTimeHHMM(next.arrivalTime);
              const cleanDep = this.formatTimeHHMM(next.departureTime);
              const aSec = this.timeStringToSeconds(cleanArr);
              const dSec = this.timeStringToSeconds(cleanDep);
              if (aSec < dSec) {
                if (etaClockEl) {
                  etaClockEl.innerHTML = `${this.esc(window.TransitUtils.t('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong> <span class="u-text-regulating">(${this.esc(window.TransitUtils.t('stop.arrivalLabel'))} <strong>${this.esc(cleanArr)}</strong>)</span>`;
                }
              } else {
                if (etaClockEl) {
                  etaClockEl.innerHTML = `${this.esc(window.TransitUtils.t('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong>`;
                }
              }
            }
          } else if (next.delayStatus === 'delayed') {
            etaPillEl.classList.add('delayed');
            const cleanDelay = (next.delayBadgeText || '+2 min').replace(/retard/gi, '').trim();
            etaStatusText.textContent = window.TransitUtils.t('stop.delayedTag', { delay: cleanDelay });
          } else if (next.delayStatus === 'early') {
            etaPillEl.classList.add('early');
            const cleanEarly = (next.delayBadgeText || '-2 min').replace(/avançat/gi, '').trim();
            etaStatusText.textContent = window.TransitUtils.t('stop.earlyTag', { delay: cleanEarly });
          } else if (next.isEstimated) {
            etaPillEl.classList.add('estimated');
            etaStatusText.textContent = window.TransitUtils.t('stop.estimatedOnRoute');
          } else if (next.isRealTime) {
            etaPillEl.classList.add(isStaleLive ? 'estimated' : 'live');
            etaStatusText.textContent = isStaleLive ? (fresh.label || window.TransitUtils.t('stop.lastKnown')) : window.TransitUtils.t('stop.liveActive');
          } else {
            etaPillEl.classList.add('scheduled');
            etaStatusText.textContent = window.TransitUtils.t('stop.theoretical');
          }
        }
      }
    } else {
      if (etaBigEl) etaBigEl.textContent = window.TransitUtils.t('stop.noBus');
      if (etaClockEl) etaClockEl.textContent = window.TransitUtils.t('stop.noService90');
      if (etaPillEl && etaStatusText) {
        etaPillEl.className = 'eta-status-pill scheduled';
        etaStatusText.textContent = window.TransitUtils.t('stop.noRuns');
      }
    }
  }
  });
})();
