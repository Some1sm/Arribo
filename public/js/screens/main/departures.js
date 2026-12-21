/* global TransitApp */
(() => {
  'use strict';
  const tr = (k, v) => window.TransitUtils.t(k, v);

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
    if (stopName === undefined) stopName = tr('stop.selected');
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
    if (dirSubEl) dirSubEl.textContent = lData?.directions?.[0]?.name || tr('stop.loadSchedules');
    applyTargetLineTag(lineTagEl, lData);
    if (destEl) destEl.textContent = destName || lData?.directions?.[0]?.name || tr('stop.loadSync');
    if (opEl && lData) opEl.textContent = lData.agency || tr('stop.operatorFallback');

    if (etaBigEl) {
      etaBigEl.classList.remove('is-empty-state');
      etaBigEl.innerHTML = `<span class="eta-loading-box"><span class="loading-spinner-inline"></span> ${this.esc(tr('stop.loadSync'))}</span>`;
    }
    if (etaClockEl) {
      etaClockEl.innerHTML = `<span class="cockpit-val-loading"><span class="loading-spinner-inline loading-spinner-inline--xs"></span> ${this.esc(tr('stop.loadNext'))}</span>`;
    }
    if (etaPillEl && etaStatusText) {
      etaPillEl.className = 'eta-status-pill';
      etaPillEl.style.background = 'rgba(255,255,255,0.06)';
      etaPillEl.style.color = 'var(--text-secondary)';
      etaStatusText.innerHTML = `<span class="loading-spinner-inline loading-spinner-inline--xs loading-spinner-inline--gap-xs"></span> ${this.esc(tr('stop.loadGps'))}`;
    }
    if (depContainer) {
      depContainer.innerHTML = `
        <div class="departures-loading-placeholder">
          <span class="loading-spinner-inline"></span>
          ${this.esc(tr('stop.loadDepartures'))}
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

    if (titleEl) titleEl.textContent = stop.name || tr('stop.fallbackName');
    if (codeEl) codeEl.textContent = stop.code || stop.id || '--';
    if (dirSubEl) {
      if (data.calendarInfo?.calendarTag) {
        dirSubEl.innerHTML = `${this.esc(data.directionName || tr('common.inService'))}<span class="nerd-only"><span aria-hidden="true"> • </span><span class="calendar-tag-badge">📅 ${this.esc(data.calendarInfo.calendarTag)}</span></span>`;
      } else {
        dirSubEl.textContent = data.directionName || tr('common.inService');
      }
    }

    applyTargetLineTag(lineTagEl, lData);

    if (destEl) destEl.textContent = next?.destination || data.directionName || lData?.directions?.[0]?.name || '—';
    if (opEl && lData) opEl.textContent = lData.agency || tr('stop.operatorFallback');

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
      planAction.title = stop.name ? tr('stop.planFrom', { name: stop.name }) : tr('stop.planTitle');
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
      if (etaClockEl) etaClockEl.textContent = tr('stop.loadDepartures');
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
      textEl.textContent = tr('fav.label');
    }
    favBtn.title = isFav ? tr('fav.targetIsFav') : tr('fav.targetAdd');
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
        if (etaClockEl) etaClockEl.textContent = tr('stop.firstTomorrow', { time: clockTime });
        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill scheduled';
          etaStatusText.textContent = tr('stop.resumesMorning');
        }
      } else if (isFirstToday && (next.minutesAway === undefined || next.minutesAway > 180)) {
        if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
        if (etaClockEl) etaClockEl.textContent = tr('stop.firstToday', { time: clockTime });
        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill scheduled';
          etaStatusText.textContent = tr('stop.firstService');
        }
      } else {
        const mins = next.minutesAway;
        const minsDisplay = (mins !== undefined && mins !== null)
          ? (mins <= 0 ? tr('stop.imminent') : (mins === 1 ? '1 min' : `${mins} min`))
          : (next.formattedStatus || clockTime);

        const rawSched = next.aimedIso
          ? new Date(next.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
          : (next.departureTime || null);
        const schedTime = rawSched ? this.formatTimeHHMM(rawSched) : null;
        const isDiff = schedTime && schedTime !== clockTime && (next.isRealTime || next.isEstimated);

        if (etaBigEl) etaBigEl.textContent = minsDisplay;
        
        if (etaClockEl) {
          if (isDiff) {
            etaClockEl.innerHTML = `${this.esc(tr('stop.estTime'))} <strong>${this.esc(clockTime)}</strong> <span class="eta-sched-tag" title="${this.esc(tr('stop.officialTitle'))}">(${this.esc(tr('stop.official'))} <strong>${this.esc(schedTime)}</strong>)</span>`;
          } else {
            etaClockEl.textContent = `${tr('stop.estTime')} ${clockTime}`;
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
            etaStatusText.textContent = next.originTerminalName ? tr('stop.regulatingAt', { name: next.originTerminalName }) : tr('stop.regulatingTerminus');
            if (next.originTerminalName && next.originDepartureTime) {
              if (etaClockEl) {
                etaClockEl.innerHTML = `${this.esc(tr('stop.arrivesHere'))} <strong>${this.esc(this.formatTimeHHMM(next.departureTime))}</strong> <span class="u-text-regulating">(${this.esc(tr('stop.leavesFrom', { name: next.originTerminalName }))} <strong>${this.esc(this.formatTimeHHMM(next.originDepartureTime))}</strong>)</span>`;
              }
            } else if (next.arrivalTime && next.departureTime) {
              const cleanArr = this.formatTimeHHMM(next.arrivalTime);
              const cleanDep = this.formatTimeHHMM(next.departureTime);
              const aSec = this.timeStringToSeconds(cleanArr);
              const dSec = this.timeStringToSeconds(cleanDep);
              if (aSec < dSec) {
                if (etaClockEl) {
                  etaClockEl.innerHTML = `${this.esc(tr('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong> <span class="u-text-regulating">(${this.esc(tr('stop.arrivalLabel'))} <strong>${this.esc(cleanArr)}</strong>)</span>`;
                }
              } else {
                if (etaClockEl) {
                  etaClockEl.innerHTML = `${this.esc(tr('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong>`;
                }
              }
            }
          } else if (next.delayStatus === 'delayed') {
            etaPillEl.classList.add('delayed');
            const cleanDelay = (next.delayBadgeText || '+2 min').replace(/retard/gi, '').trim();
            etaStatusText.textContent = tr('stop.delayedTag', { delay: cleanDelay });
          } else if (next.delayStatus === 'early') {
            etaPillEl.classList.add('early');
            const cleanEarly = (next.delayBadgeText || '-2 min').replace(/avançat/gi, '').trim();
            etaStatusText.textContent = tr('stop.earlyTag', { delay: cleanEarly });
          } else if (next.isEstimated) {
            etaPillEl.classList.add('estimated');
            etaStatusText.textContent = tr('stop.estimatedOnRoute');
          } else if (next.isRealTime) {
            etaPillEl.classList.add(isStaleLive ? 'estimated' : 'live');
            etaStatusText.textContent = isStaleLive ? (fresh.label || tr('stop.lastKnown')) : tr('stop.liveActive');
          } else {
            etaPillEl.classList.add('scheduled');
            etaStatusText.textContent = tr('stop.theoretical');
          }
        }
      }
    } else {
      if (etaBigEl) etaBigEl.textContent = tr('stop.noBus');
      if (etaClockEl) etaClockEl.textContent = tr('stop.noService90');
      if (etaPillEl && etaStatusText) {
        etaPillEl.className = 'eta-status-pill scheduled';
        etaStatusText.textContent = tr('stop.noRuns');
      }
    }
  },

  buildDepartureRowsHtml(departures, options = {}) {
    if (!departures || departures.length === 0) return '';
    const {
      stopSeq = null,
      stopId = null,
      showLineBadge = false,
      showDestination = true,
      fallbackLineId = ''
    } = options;

    const U = window.TransitUtils;
    const itemsHtml = departures.map((dep, idx) => {
      const rawTime = (dep.expectedIso && !dep.expectedIso.startsWith('0001-') && !dep.expectedIso.startsWith('1970-'))
        ? new Date(dep.expectedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
        : (dep.departureTime || '--:--');
      const clockTime = this.formatTimeHHMM(String(rawTime).replace(/^[A-Za-zÀ-ÿ\.]+\s*(a\s*les\s*)?/i, '').trim());

      const rawSched = dep.scheduledTime ||
        ((dep.aimedIso && !dep.isEstimated && !dep.aimedIso.startsWith('0001-') && !dep.aimedIso.startsWith('1970-'))
          ? new Date(dep.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
          : (dep.isRealTime && dep.scheduledTime ? dep.scheduledTime : null));
      const schedTime = rawSched ? this.formatTimeHHMM(String(rawSched).replace(/^[A-Za-zÀ-ÿ\.]+\s*(a\s*les\s*)?/i, '').trim()) : null;

      const isTomorrow = dep.isToday === false && !dep.isRealTime && !dep.isEstimated;
      const isFirstMorning = isTomorrow && (dep.isFirstOfDay === true || idx === 0) && !dep.isRealTime && !dep.isEstimated;
      const isFirstToday = dep.isToday === true && dep.isFirstOfDay === true && !dep.isRealTime && !dep.isEstimated;
      const isDiff = schedTime && schedTime !== clockTime && (!dep.isEstimated || dep.delaySource === 'upstream_propagated');
      const provenance = U.classifyDepartureProvenance(dep, {
        mode: 'full',
        isFirstService: isFirstMorning || isFirstToday,
        isTomorrow
      });
      const { isDelayedBand, isEarlyBand, delayText, isRegulating } = provenance;
      const rawDelayMins = provenance.delayMins ?? 0;

      const isLiveOrEstimated = Boolean(dep.isRealTime || dep.isEstimated || dep.vehicleId);
      const matchedBus = isLiveOrEstimated ? this.resolveBusForDeparture(dep, stopSeq, stopId, idx) : null;
      const resolvedVehicleId = matchedBus?.vehicleId || matchedBus?.tripId || (dep.isRealTime ? dep.vehicleId : '');
      const resolvedLat = matchedBus?.lat || (dep.isRealTime ? dep.busCoords?.lat : '');
      const resolvedLon = matchedBus?.lon || (dep.isRealTime ? dep.busCoords?.lon : '');
      const hasActiveBus = Boolean(matchedBus && (resolvedVehicleId || (resolvedLat && resolvedLon)));

      const minsText = isFirstMorning
        ? `🌅 ${tr('dep.tomorrow', { time: clockTime })}`
        : (isTomorrow
            ? tr('dep.tomorrow', { time: clockTime })
            : (isFirstToday && (dep.minutesAway === undefined || dep.minutesAway > 180)
                ? `🌅 ${clockTime}`
                : ((dep.minutesAway !== undefined && dep.minutesAway >= 0 && dep.minutesAway <= 180)
                    ? (dep.minutesAway <= 0 ? tr('common.now') : (dep.minutesAway === 1 ? '1 min' : `${dep.minutesAway} min`))
                    : `${clockTime}`)));

      const arrTime = dep.arrivalTime ? this.formatTimeHHMM(String(dep.arrivalTime).trim()) : null;
      let depTime = (dep.departureTime && dep.departureTime !== '--:--') ? this.formatTimeHHMM(String(dep.departureTime).trim()) : clockTime;

      // Invariant: Departure time can NEVER be earlier than arrival time
      let hasValidLayoverInterval = false;
      let layoverMins = 0;
      let arrMinsAway = null;
      let depMinsAway = (dep.minutesAway !== undefined && dep.minutesAway !== null) ? Number(dep.minutesAway) : null;

      if (arrTime && depTime && depTime !== '--:--' && arrTime !== '--:--') {
        let aSec = this.timeStringToSeconds(arrTime);
        let dSec = this.timeStringToSeconds(depTime);
        if (dSec < aSec && aSec > 22 * 3600 && dSec < 3 * 3600) {
          dSec += 86400; // Midnight rollover
        }
        if (dSec < aSec) {
          depTime = arrTime;
        } else if (dSec >= aSec) {
          hasValidLayoverInterval = true;
          layoverMins = Math.round((dSec - aSec) / 60);
        }

        if (dep.arrivalMinutesAway !== undefined && dep.arrivalMinutesAway !== null) {
          arrMinsAway = Number(dep.arrivalMinutesAway);
        } else if (depMinsAway !== null && hasValidLayoverInterval) {
          arrMinsAway = depMinsAway - layoverMins;
        }
      }

      const isApproachingTerminal = isRegulating && arrMinsAway !== null && arrMinsAway > 0;
      const isParkedAtTerminal = isRegulating && arrMinsAway !== null && arrMinsAway <= 0;

      const tagLabel = isParkedAtTerminal
        ? ''
        : ((isFirstMorning || isFirstToday)
            ? `🌅 ${tr('stop.firstService')}`
            : (isTomorrow ? tr('dep.scheduled') : (dep.isEstimated ? `⚡ ${tr(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}` : (dep.isRealTime ? `🟢 ${tr('dep.realtime')}` : tr('dep.scheduled')))));

      let regBadgeText = '';
      let regBadgeTitle = '';
      if (isRegulating) {
        if (isParkedAtTerminal) {
          regBadgeText = `🅿️ ${tr('dep.atStop')}`;
          regBadgeTitle = arrTime ? tr('dep.atStopSince', { time: arrTime }) : tr('dep.atStopReg');
        } else if (isApproachingTerminal) {
          regBadgeText = `⏱️ ${tr('dep.onWay')}`;
          regBadgeTitle = `${tr('dep.termArrival', { time: arrTime })}${arrMinsAway !== null ? ` (${arrMinsAway <= 0 ? tr('common.now') : (arrMinsAway === 1 ? '1 min' : `${arrMinsAway} min`)})` : ''}`;
        } else if (dep.originTerminalName) {
          regBadgeText = `⏱️ ${tr('dep.regulating')}`;
          regBadgeTitle = (dep.originDepartureTime ? tr('dep.regAtDep', { name: dep.originTerminalName, time: dep.originDepartureTime }) : tr('dep.regAt', { name: dep.originTerminalName }));
        } else {
          regBadgeText = `⏱️ ${tr('dep.regulating')}`;
          regBadgeTitle = tr('dep.regLine');
        }
        if (schedTime && isDiff) {
          regBadgeTitle += tr('dep.officialSuffix', { time: schedTime });
        }
      }

      const pillLabel = provenance.label;
      const pillClass = provenance.pillClass;

      const cleanDest = (dep.destination || tr('common.destination')).replace(/^Cap a\s+/i, '').trim() || tr('common.destination');
      let subtextHtml = '';
      let subtextTitle = '';

      const minsLabel = (n) => (n <= 0 ? tr('common.now') : (n === 1 ? '1 min' : `${n} min`));
      const offBr = (schedTime && isDiff) ? tr('dep.officialBracket', { time: schedTime }) : '';
      const layPause = layoverMins > 0 ? tr('dep.pause', { n: layoverMins }) : '';
      const layMins = layoverMins > 0 ? ` • ${this.esc(tr('dep.regMins', { n: layoverMins }))}` : '';
      const inDep = depMinsAway !== null ? tr('dep.inMin', { n: depMinsAway }) : '';
      const leavesFor = tr('dep.leavesFor', { dest: cleanDest, time: depTime }) + inDep;

      if (isRegulating) {
        if (hasValidLayoverInterval) {
          if (isApproachingTerminal) {
            subtextHtml = `<span>⏱️ ${this.esc(tr('dep.arrivalShort', { time: arrTime }))}${arrMinsAway !== null ? ` (${this.esc(minsLabel(arrMinsAway))})` : ''}${layMins}</span>`;
            subtextTitle = `${tr('dep.tTermReg', { time: arrTime })}${arrMinsAway !== null ? tr('dep.inMin', { n: arrMinsAway <= 0 ? '0' : arrMinsAway }) : ''}${layPause}${leavesFor}${offBr}`;
          } else {
            subtextHtml = `<span>⏱️ ${this.esc(tr('dep.atStopSinceShort', { time: arrTime }))}${layMins}</span>`;
            subtextTitle = `${tr('dep.tTermAtStop', { time: arrTime })}${layPause}${leavesFor}${offBr}`;
          }
        } else if (dep.originTerminalName) {
          subtextHtml = `<span>⏱️ ${this.esc(tr('dep.regulatingAtShort', { name: dep.originTerminalName }))}${dep.originDepartureTime ? ` • ${this.esc(tr('dep.leavesAt', { time: dep.originDepartureTime }))}` : ''}</span>`;
          subtextTitle = `${tr('dep.tOriginReg', { name: dep.originTerminalName })}${dep.originDepartureTime ? tr('dep.tOriginDep', { time: dep.originDepartureTime }) : ''}${tr('dep.arrivesHereAt', { time: depTime })}${inDep}${offBr}`;
        } else {
          subtextHtml = `<span>⏱️ ${this.esc(tr('dep.regAtTerminal', { time: depTime }))}</span>`;
          subtextTitle = `${tr('dep.tRegTerminal', { time: depTime })}${inDep}${offBr}`;
        }
      } else if (isFirstMorning) {
        subtextHtml = `<span>📅 ${this.esc(tr('dep.firstMorningSub', { time: clockTime }))}</span>`;
        subtextTitle = tr('dep.firstMorningTitle', { time: clockTime });
      } else if (isFirstToday) {
        subtextHtml = `<span>📅 ${this.esc(tr('dep.firstTodaySub', { time: clockTime }))}</span>`;
        subtextTitle = tr('dep.firstTodayTitle', { time: clockTime });
      } else if (isTomorrow) {
        subtextHtml = `<span>📅 ${this.esc(tr('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(tr('dep.tomorrowAt', { time: clockTime }))}</strong></span>`;
        subtextTitle = tr('dep.tomorrowTitle', { time: clockTime });
      } else if (dep.isRealTime) {
        if (schedTime && isDiff) {
          subtextHtml = `<span>📅 ${this.esc(tr('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(schedTime)}</strong> <span class="dep-delay-note ${isDelayedBand ? 'delay' : (isEarlyBand ? 'early' : 'on-time')}">(${this.esc(delayText)})</span></span>`;
          subtextTitle = tr(this.rtSourceKey('dep.tRealDiff'), { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>🟢 ${this.esc(tr(this.rtSourceKey('dep.realtimeSub')))}</span>`;
          subtextTitle = tr(this.rtSourceKey('dep.realtimeTitle'));
        }
      } else if (dep.isEstimated) {
        if (dep.delaySource === 'upstream_propagated' && schedTime) {
          subtextHtml = `<span>⚡ ${this.esc(tr('dep.estUpstreamSub', { time: schedTime, delay: delayText }))}</span>`;
          subtextTitle = tr('dep.estUpstreamTitle', { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>⚡ ${this.esc(tr('dep.estSub'))}</span>`;
          subtextTitle = tr('dep.estTitle');
        }
      } else {
        subtextHtml = `<span>📅 ${this.esc(tr('dep.schedSub'))}</span>`;
        subtextTitle = tr('dep.schedTitle');
      }

      const safePillClass = /^[a-z0-9_-]+$/i.test(String(pillClass || '')) ? pillClass : 'scheduled';
      const effectiveLineId = dep.lineId || fallbackLineId;
      const linePrefix = effectiveLineId ? tr('dep.linePrefix', { id: effectiveLineId }) : '';
      const etaSuffix = minsText ? `, ${minsText}` : '';
      const lineBadgeHtml = (showLineBadge && dep.lineId)
        ? `<span class="line-badge-sm">${this.esc(dep.lineId)}</span>`
        : '';

      return `
        <div class="departure-item ${idx === 0 ? 'highlight-next' : ''} ${hasActiveBus ? 'clickable-bus-dep' : ''}"
             data-vehicle-id="${this.esc(resolvedVehicleId)}"
             data-bus-lat="${this.esc(resolvedLat)}"
             data-bus-lon="${this.esc(resolvedLon)}"
             data-stop-seq="${this.esc(stopSeq || '')}"
             data-stop-id="${this.esc(stopId || '')}"
             data-dep-index="${idx}"
             ${hasActiveBus ? 'tabindex="0" role="button"' : 'role="group"'}
             aria-label="${this.esc(tr(hasActiveBus ? 'dep.ariaLocate' : 'dep.ariaPlain', { prefix: linePrefix, time: depTime, dest: cleanDest, eta: etaSuffix }))}"
             title="${hasActiveBus ? this.esc(tr('dep.locateTitle')) : ''}">
          <div class="dep-time-group">
            <div class="dep-time-row">
              <span class="dep-clock">${this.esc(depTime)}</span>
              ${isRegulating
                ? `<span class="dep-regulating-pill" title="${this.esc(regBadgeTitle)}">${this.esc(regBadgeText)}</span>`
                : (isDiff ? `<span class="dep-sched-pill" title="${this.esc(tr('dep.officialTitle', { time: schedTime }))}">${this.esc(tr('dep.officialPill', { time: schedTime }))}</span>` : '')}
              ${(!isParkedAtTerminal && tagLabel) ? `<span class="dep-tag-sub ${(isFirstMorning || isFirstToday) ? 'first-service' : ''}" title="${this.esc(tagLabel)}">${this.esc(tagLabel)}</span>` : ''}
              ${this.platformChip(dep)}
              ${this.accessibleChip(dep)}
              ${this.turnaroundDelayChip(dep)}
            </div>
            ${showDestination ? `<div class="dep-dest" title="${this.esc(tr('dep.towards'))} ${this.esc(cleanDest)}">
              ${lineBadgeHtml}
              ${this.esc(tr('dep.towards'))} <strong>${this.esc(cleanDest)}</strong>
            </div>` : ''}
            <div class="dep-time-sub" title="${this.esc(subtextTitle)}">
              ${subtextHtml}
            </div>
          </div>
          <div class="dep-status">
            <span class="dep-mins${(isFirstMorning || isFirstToday) ? ' is-first-service' : (isTomorrow ? ' is-tomorrow' : '')}">${this.esc(minsText)}</span>
            <span class="dep-delay-pill ${safePillClass}" title="${this.esc((dep.isEstimated && rawDelayMins >= 2) ? pillLabel : (dep.delayBadgeText || pillLabel))}">
              ${this.esc(pillLabel)}
            </span>
            ${hasActiveBus ? `
              <span class="dep-map-cta">
                <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><circle cx="12" cy="12" r="10"/><polygon points="12 8 8 12 12 16 12 8"/></svg>
                ${this.esc(tr('dep.viewMap'))}
              </span>
            ` : ''}
          </div>
        </div>
      `;
    }).join('');

    const footerHint = departures.length > 5 ? `
      <div class="dep-scroll-footer">
        📜 ${this.esc(tr('dep.footer'))}
      </div>
    ` : '';

    return itemsHtml + footerHint;
  },

  renderDeparturesInto(containerId, badgeId, departures) {
    const container = document.getElementById(containerId);
    const badge = document.getElementById(badgeId);
    if (!container) return;

    if (badge) badge.textContent = tr(departures.length === 1 ? 'dep.countOne' : 'dep.count', { n: departures.length });

    if (!departures || departures.length === 0) {
      container.innerHTML = `
        <div class="departure-item departure-item--empty">
          ${this.esc(tr('dep.none'))}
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
        <div><strong>${this.esc(tr('dep.cancelledTitle'))}</strong> ${this.esc(tr('dep.cancelledText'))}</div>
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
  });
})();
