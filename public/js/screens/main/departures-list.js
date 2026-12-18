/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  buildDepartureRowsHtml(departures, options = {}) {
    if (!departures || departures.length === 0) return '';
    const {
      stopSeq = null,
      stopId = null,
      showLineBadge = false,
      showDestination = true,
      fallbackLineId = ''
    } = options;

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
      const rawDelayMins = dep.delayMins !== undefined && dep.delayMins !== null ? Number(dep.delayMins) : 0;
      const isDelayedBand = dep.delayStatus ? dep.delayStatus === 'delayed' : rawDelayMins >= 2;
      const isEarlyBand = dep.delayStatus ? dep.delayStatus === 'early' : rawDelayMins <= -1;
      const delayText = isDelayedBand
        ? window.TransitUtils.t('dep.late', { n: rawDelayMins })
        : (isEarlyBand ? window.TransitUtils.t('dep.early', { n: Math.abs(rawDelayMins) }) : (rawDelayMins > 0 ? `+${rawDelayMins} min` : (rawDelayMins < 0 ? `${rawDelayMins} min` : window.TransitUtils.t('dep.onTime'))));

      const isLiveOrEstimated = Boolean(dep.isRealTime || dep.isEstimated || dep.vehicleId);
      const matchedBus = isLiveOrEstimated ? this.resolveBusForDeparture(dep, stopSeq, stopId, idx) : null;
      const resolvedVehicleId = matchedBus?.vehicleId || matchedBus?.tripId || (dep.isRealTime ? dep.vehicleId : '');
      const resolvedLat = matchedBus?.lat || (dep.isRealTime ? dep.busCoords?.lat : '');
      const resolvedLon = matchedBus?.lon || (dep.isRealTime ? dep.busCoords?.lon : '');
      const hasActiveBus = Boolean(matchedBus && (resolvedVehicleId || (resolvedLat && resolvedLon)));

      const minsText = isFirstMorning
        ? `🌅 ${window.TransitUtils.t('dep.tomorrow', { time: clockTime })}`
        : (isTomorrow
            ? window.TransitUtils.t('dep.tomorrow', { time: clockTime })
            : (isFirstToday && (dep.minutesAway === undefined || dep.minutesAway > 180)
                ? `🌅 ${clockTime}`
                : ((dep.minutesAway !== undefined && dep.minutesAway >= 0 && dep.minutesAway <= 180)
                    ? (dep.minutesAway <= 0 ? window.TransitUtils.t('common.now') : (dep.minutesAway === 1 ? '1 min' : `${dep.minutesAway} min`))
                    : `${clockTime}`)));

      const isRegulating = Boolean(dep.delayStatus === 'regulating' || dep.isRegulating || dep.isTerminalLayover || dep.arrivalTime);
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
            ? `🌅 ${window.TransitUtils.t('stop.firstService')}`
            : (isTomorrow ? window.TransitUtils.t('dep.scheduled') : (dep.isEstimated ? `⚡ ${window.TransitUtils.t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}` : (dep.isRealTime ? `🟢 ${window.TransitUtils.t('dep.realtime')}` : window.TransitUtils.t('dep.scheduled')))));

      let regBadgeText = '';
      let regBadgeTitle = '';
      if (isRegulating) {
        if (isParkedAtTerminal) {
          regBadgeText = `🅿️ ${window.TransitUtils.t('dep.atStop')}`;
          regBadgeTitle = arrTime ? window.TransitUtils.t('dep.atStopSince', { time: arrTime }) : window.TransitUtils.t('dep.atStopReg');
        } else if (isApproachingTerminal) {
          regBadgeText = `⏱️ ${window.TransitUtils.t('dep.onWay')}`;
          regBadgeTitle = `${window.TransitUtils.t('dep.termArrival', { time: arrTime })}${arrMinsAway !== null ? ` (${arrMinsAway <= 0 ? window.TransitUtils.t('common.now') : (arrMinsAway === 1 ? '1 min' : `${arrMinsAway} min`)})` : ''}`;
        } else if (dep.originTerminalName) {
          regBadgeText = `⏱️ ${window.TransitUtils.t('dep.regulating')}`;
          regBadgeTitle = (dep.originDepartureTime ? window.TransitUtils.t('dep.regAtDep', { name: dep.originTerminalName, time: dep.originDepartureTime }) : window.TransitUtils.t('dep.regAt', { name: dep.originTerminalName }));
        } else {
          regBadgeText = `⏱️ ${window.TransitUtils.t('dep.regulating')}`;
          regBadgeTitle = window.TransitUtils.t('dep.regLine');
        }
        if (schedTime && isDiff) {
          regBadgeTitle += window.TransitUtils.t('dep.officialSuffix', { time: schedTime });
        }
      }

      let pillLabel;
      if (isRegulating) {
        if (isDelayedBand) {
          pillLabel = delayText;
        } else if (isEarlyBand) {
          pillLabel = window.TransitUtils.t('dep.early', { n: Math.abs(rawDelayMins) });
        } else {
          pillLabel = `⏱️ ${window.TransitUtils.t('dep.regulation')}`;
        }
      } else if (isFirstMorning || isFirstToday) {
        pillLabel = window.TransitUtils.t('stop.firstService');
      } else if (isTomorrow) {
        pillLabel = window.TransitUtils.t('dep.scheduled');
      } else if (dep.isEstimated) {
        pillLabel = (isDelayedBand || isEarlyBand) ? delayText : `⚡ ${window.TransitUtils.t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}`;
      } else if (dep.delayDiscarded) {
        // The operator published an impossible delay: say so, never "on time".
        pillLabel = window.TransitUtils.t('trainPopup.delayDiscarded');
      } else if (dep.delayMins === null || dep.delayMins === undefined) {
        // No live delay for this departure: timetable only, never "on time".
        pillLabel = dep.isRealTime ? window.TransitUtils.t('trainPopup.noDelay') : window.TransitUtils.t('dep.scheduled');
      } else {
        pillLabel = delayText;
      }

      // The operator cancelled this trip: say so whatever else is known.
      if (dep.isCancelled) pillLabel = window.TransitUtils.t('dep.cancelled');

      const pillClass = isRegulating
        ? (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : 'regulating'))
        : ((isTomorrow || isFirstToday) ? 'scheduled' : (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : (dep.delayStatus || 'on-time'))));

      const cleanDest = (dep.destination || window.TransitUtils.t('common.destination')).replace(/^Cap a\s+/i, '').trim() || window.TransitUtils.t('common.destination');
      let subtextHtml = '';
      let subtextTitle = '';

      const minsLabel = (n) => (n <= 0 ? window.TransitUtils.t('common.now') : (n === 1 ? '1 min' : `${n} min`));
      const offBr = (schedTime && isDiff) ? window.TransitUtils.t('dep.officialBracket', { time: schedTime }) : '';
      const layPause = layoverMins > 0 ? window.TransitUtils.t('dep.pause', { n: layoverMins }) : '';
      const layMins = layoverMins > 0 ? ` • ${this.esc(window.TransitUtils.t('dep.regMins', { n: layoverMins }))}` : '';
      const inDep = depMinsAway !== null ? window.TransitUtils.t('dep.inMin', { n: depMinsAway }) : '';
      const leavesFor = window.TransitUtils.t('dep.leavesFor', { dest: cleanDest, time: depTime }) + inDep;

      if (isRegulating) {
        if (hasValidLayoverInterval) {
          if (isApproachingTerminal) {
            subtextHtml = `<span>⏱️ ${this.esc(window.TransitUtils.t('dep.arrivalShort', { time: arrTime }))}${arrMinsAway !== null ? ` (${this.esc(minsLabel(arrMinsAway))})` : ''}${layMins}</span>`;
            subtextTitle = `${window.TransitUtils.t('dep.tTermReg', { time: arrTime })}${arrMinsAway !== null ? window.TransitUtils.t('dep.inMin', { n: arrMinsAway <= 0 ? '0' : arrMinsAway }) : ''}${layPause}${leavesFor}${offBr}`;
          } else {
            subtextHtml = `<span>⏱️ ${this.esc(window.TransitUtils.t('dep.atStopSinceShort', { time: arrTime }))}${layMins}</span>`;
            subtextTitle = `${window.TransitUtils.t('dep.tTermAtStop', { time: arrTime })}${layPause}${leavesFor}${offBr}`;
          }
        } else if (dep.originTerminalName) {
          subtextHtml = `<span>⏱️ ${this.esc(window.TransitUtils.t('dep.regulatingAtShort', { name: dep.originTerminalName }))}${dep.originDepartureTime ? ` • ${this.esc(window.TransitUtils.t('dep.leavesAt', { time: dep.originDepartureTime }))}` : ''}</span>`;
          subtextTitle = `${window.TransitUtils.t('dep.tOriginReg', { name: dep.originTerminalName })}${dep.originDepartureTime ? window.TransitUtils.t('dep.tOriginDep', { time: dep.originDepartureTime }) : ''}${window.TransitUtils.t('dep.arrivesHereAt', { time: depTime })}${inDep}${offBr}`;
        } else {
          subtextHtml = `<span>⏱️ ${this.esc(window.TransitUtils.t('dep.regAtTerminal', { time: depTime }))}</span>`;
          subtextTitle = `${window.TransitUtils.t('dep.tRegTerminal', { time: depTime })}${inDep}${offBr}`;
        }
      } else if (isFirstMorning) {
        subtextHtml = `<span>📅 ${this.esc(window.TransitUtils.t('dep.firstMorningSub', { time: clockTime }))}</span>`;
        subtextTitle = window.TransitUtils.t('dep.firstMorningTitle', { time: clockTime });
      } else if (isFirstToday) {
        subtextHtml = `<span>📅 ${this.esc(window.TransitUtils.t('dep.firstTodaySub', { time: clockTime }))}</span>`;
        subtextTitle = window.TransitUtils.t('dep.firstTodayTitle', { time: clockTime });
      } else if (isTomorrow) {
        subtextHtml = `<span>📅 ${this.esc(window.TransitUtils.t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(window.TransitUtils.t('dep.tomorrowAt', { time: clockTime }))}</strong></span>`;
        subtextTitle = window.TransitUtils.t('dep.tomorrowTitle', { time: clockTime });
      } else if (dep.isRealTime) {
        if (schedTime && isDiff) {
          subtextHtml = `<span>📅 ${this.esc(window.TransitUtils.t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(schedTime)}</strong> <span class="dep-delay-note ${isDelayedBand ? 'delay' : (isEarlyBand ? 'early' : 'on-time')}">(${this.esc(delayText)})</span></span>`;
          subtextTitle = window.TransitUtils.t(this.rtSourceKey('dep.tRealDiff'), { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>🟢 ${this.esc(window.TransitUtils.t(this.rtSourceKey('dep.realtimeSub')))}</span>`;
          subtextTitle = window.TransitUtils.t(this.rtSourceKey('dep.realtimeTitle'));
        }
      } else if (dep.isEstimated) {
        if (dep.delaySource === 'upstream_propagated' && schedTime) {
          subtextHtml = `<span>⚡ ${this.esc(window.TransitUtils.t('dep.estUpstreamSub', { time: schedTime, delay: delayText }))}</span>`;
          subtextTitle = window.TransitUtils.t('dep.estUpstreamTitle', { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>⚡ ${this.esc(window.TransitUtils.t('dep.estSub'))}</span>`;
          subtextTitle = window.TransitUtils.t('dep.estTitle');
        }
      } else {
        subtextHtml = `<span>📅 ${this.esc(window.TransitUtils.t('dep.schedSub'))}</span>`;
        subtextTitle = window.TransitUtils.t('dep.schedTitle');
      }

      const safePillClass = /^[a-z0-9_-]+$/i.test(String(pillClass || '')) ? pillClass : 'scheduled';
      const effectiveLineId = dep.lineId || fallbackLineId;
      const linePrefix = effectiveLineId ? window.TransitUtils.t('dep.linePrefix', { id: effectiveLineId }) : '';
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
             aria-label="${this.esc(window.TransitUtils.t(hasActiveBus ? 'dep.ariaLocate' : 'dep.ariaPlain', { prefix: linePrefix, time: depTime, dest: cleanDest, eta: etaSuffix }))}"
             title="${hasActiveBus ? this.esc(window.TransitUtils.t('dep.locateTitle')) : ''}">
          <div class="dep-time-group">
            <div class="dep-time-row">
              <span class="dep-clock">${this.esc(depTime)}</span>
              ${isRegulating
                ? `<span class="dep-regulating-pill" title="${this.esc(regBadgeTitle)}">${this.esc(regBadgeText)}</span>`
                : (isDiff ? `<span class="dep-sched-pill" title="${this.esc(window.TransitUtils.t('dep.officialTitle', { time: schedTime }))}">${this.esc(window.TransitUtils.t('dep.officialPill', { time: schedTime }))}</span>` : '')}
              ${(!isParkedAtTerminal && tagLabel) ? `<span class="dep-tag-sub ${(isFirstMorning || isFirstToday) ? 'first-service' : ''}" title="${this.esc(tagLabel)}">${this.esc(tagLabel)}</span>` : ''}
              ${this.platformChip(dep)}
              ${this.accessibleChip(dep)}
              ${this.turnaroundDelayChip(dep)}
            </div>
            ${showDestination ? `<div class="dep-dest" title="${this.esc(window.TransitUtils.t('dep.towards'))} ${this.esc(cleanDest)}">
              ${lineBadgeHtml}
              ${this.esc(window.TransitUtils.t('dep.towards'))} <strong>${this.esc(cleanDest)}</strong>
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
                ${this.esc(window.TransitUtils.t('dep.viewMap'))}
              </span>
            ` : ''}
          </div>
        </div>
      `;
    }).join('');

    const footerHint = departures.length > 5 ? `
      <div class="dep-scroll-footer">
        📜 ${this.esc(window.TransitUtils.t('dep.footer'))}
      </div>
    ` : '';

    return itemsHtml + footerHint;
  },

  renderDeparturesInto(containerId, badgeId, departures) {
    const container = document.getElementById(containerId);
    const badge = document.getElementById(badgeId);
    if (!container) return;

    if (badge) badge.textContent = window.TransitUtils.t(departures.length === 1 ? 'dep.countOne' : 'dep.count', { n: departures.length });

    if (!departures || departures.length === 0) {
      container.innerHTML = `
        <div class="departure-item departure-item--empty">
          ${this.esc(window.TransitUtils.t('dep.none'))}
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
        <div><strong>${this.esc(window.TransitUtils.t('dep.cancelledTitle'))}</strong> ${this.esc(window.TransitUtils.t('dep.cancelledText'))}</div>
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
