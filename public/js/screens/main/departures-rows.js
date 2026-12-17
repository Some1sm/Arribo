import { ArriboI18n } from '../../i18n/i18n.js';

export function buildDepartureRowsHtml(departures, options = {}) {
  if (!departures || departures.length === 0) return '';
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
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
      ? t('dep.late', { n: rawDelayMins })
      : (isEarlyBand ? t('dep.early', { n: Math.abs(rawDelayMins) }) : (rawDelayMins > 0 ? `+${rawDelayMins} min` : (rawDelayMins < 0 ? `${rawDelayMins} min` : t('dep.onTime'))));

    const isLiveOrEstimated = Boolean(dep.isRealTime || dep.isEstimated || dep.vehicleId);
    const matchedBus = isLiveOrEstimated ? this.resolveBusForDeparture(dep, stopSeq, stopId, idx) : null;
    const resolvedVehicleId = matchedBus?.vehicleId || matchedBus?.tripId || (dep.isRealTime ? dep.vehicleId : '');
    const resolvedLat = matchedBus?.lat || (dep.isRealTime ? dep.busCoords?.lat : '');
    const resolvedLon = matchedBus?.lon || (dep.isRealTime ? dep.busCoords?.lon : '');
    const hasActiveBus = Boolean(matchedBus && (resolvedVehicleId || (resolvedLat && resolvedLon)));

    const minsText = isFirstMorning
      ? `🌅 ${t('dep.tomorrow', { time: clockTime })}`
      : (isTomorrow
          ? t('dep.tomorrow', { time: clockTime })
          : (isFirstToday && (dep.minutesAway === undefined || dep.minutesAway > 180)
              ? `🌅 ${clockTime}`
              : ((dep.minutesAway !== undefined && dep.minutesAway >= 0 && dep.minutesAway <= 180)
                  ? (dep.minutesAway <= 0 ? t('common.now') : (dep.minutesAway === 1 ? '1 min' : `${dep.minutesAway} min`))
                  : `${clockTime}`)));

    const isRegulating = Boolean(dep.delayStatus === 'regulating' || dep.isRegulating || dep.isTerminalLayover || dep.arrivalTime);
    const arrTime = dep.arrivalTime ? this.formatTimeHHMM(String(dep.arrivalTime).trim()) : null;
    let depTime = (dep.departureTime && dep.departureTime !== '--:--') ? this.formatTimeHHMM(String(dep.departureTime).trim()) : clockTime;

    let hasValidLayoverInterval = false;
    let layoverMins = 0;
    let arrMinsAway = null;
    let depMinsAway = (dep.minutesAway !== undefined && dep.minutesAway !== null) ? Number(dep.minutesAway) : null;

    if (arrTime && depTime && depTime !== '--:--' && arrTime !== '--:--') {
      let aSec = this.timeStringToSeconds(arrTime);
      let dSec = this.timeStringToSeconds(depTime);
      if (dSec < aSec && aSec > 22 * 3600 && dSec < 3 * 3600) {
        dSec += 86400;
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
          ? `🌅 ${t('stop.firstService')}`
          : (isTomorrow ? t('dep.scheduled') : (dep.isEstimated ? `⚡ ${t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}` : (dep.isRealTime ? `🟢 ${t('dep.realtime')}` : t('dep.scheduled')))));

    let regBadgeText = '';
    let regBadgeTitle = '';
    if (isRegulating) {
      if (isParkedAtTerminal) {
        regBadgeText = `🅿️ ${t('dep.atStop')}`;
        regBadgeTitle = arrTime ? t('dep.atStopSince', { time: arrTime }) : t('dep.atStopReg');
      } else if (isApproachingTerminal) {
        regBadgeText = `⏱️ ${t('dep.onWay')}`;
        regBadgeTitle = `${t('dep.termArrival', { time: arrTime })}${arrMinsAway !== null ? ` (${arrMinsAway <= 0 ? t('common.now') : (arrMinsAway === 1 ? '1 min' : `${arrMinsAway} min`)})` : ''}`;
      } else if (dep.originTerminalName) {
        regBadgeText = `⏱️ ${t('dep.regulating')}`;
        regBadgeTitle = (dep.originDepartureTime ? t('dep.regAtDep', { name: dep.originTerminalName, time: dep.originDepartureTime }) : t('dep.regAt', { name: dep.originTerminalName }));
      } else {
        regBadgeText = `⏱️ ${t('dep.regulating')}`;
        regBadgeTitle = t('dep.regLine');
      }
      if (schedTime && isDiff) {
        regBadgeTitle += t('dep.officialSuffix', { time: schedTime });
      }
    }

    let pillLabel;
    if (isRegulating) {
      if (isDelayedBand) {
        pillLabel = delayText;
      } else if (isEarlyBand) {
        pillLabel = t('dep.early', { n: Math.abs(rawDelayMins) });
      } else {
        pillLabel = `⏱️ ${t('dep.regulation')}`;
      }
    } else if (isFirstMorning || isFirstToday) {
      pillLabel = t('stop.firstService');
    } else if (isTomorrow) {
      pillLabel = t('dep.scheduled');
    } else if (dep.isEstimated) {
      pillLabel = (isDelayedBand || isEarlyBand) ? delayText : `⚡ ${t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}`;
    } else if (dep.delayDiscarded) {
      pillLabel = t('trainPopup.delayDiscarded');
    } else if (dep.delayMins === null || dep.delayMins === undefined) {
      pillLabel = dep.isRealTime ? t('trainPopup.noDelay') : t('dep.scheduled');
    } else {
      pillLabel = delayText;
    }

    if (dep.isCancelled) pillLabel = t('dep.cancelled');

    const pillClass = isRegulating
      ? (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : 'regulating'))
      : ((isTomorrow || isFirstToday) ? 'scheduled' : (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : (dep.delayStatus || 'on-time'))));

    const cleanDest = (dep.destination || t('common.destination')).replace(/^Cap a\s+/i, '').trim() || t('common.destination');
    let subtextHtml = '';
    let subtextTitle = '';

    const minsLabel = (n) => (n <= 0 ? t('common.now') : (n === 1 ? '1 min' : `${n} min`));
    const offBr = (schedTime && isDiff) ? t('dep.officialBracket', { time: schedTime }) : '';
    const layPause = layoverMins > 0 ? t('dep.pause', { n: layoverMins }) : '';
    const layMins = layoverMins > 0 ? ` • ${this.esc(t('dep.regMins', { n: layoverMins }))}` : '';
    const inDep = depMinsAway !== null ? t('dep.inMin', { n: depMinsAway }) : '';
    const leavesFor = t('dep.leavesFor', { dest: cleanDest, time: depTime }) + inDep;

    if (isRegulating) {
      if (hasValidLayoverInterval) {
        if (isApproachingTerminal) {
          subtextHtml = `<span>⏱️ ${this.esc(t('dep.arrivalShort', { time: arrTime }))}${arrMinsAway !== null ? ` (${this.esc(minsLabel(arrMinsAway))})` : ''}${layMins}</span>`;
          subtextTitle = `${t('dep.tTermReg', { time: arrTime })}${arrMinsAway !== null ? t('dep.inMin', { n: arrMinsAway <= 0 ? '0' : arrMinsAway }) : ''}${layPause}${leavesFor}${offBr}`;
        } else {
          subtextHtml = `<span>⏱️ ${this.esc(t('dep.atStopSinceShort', { time: arrTime }))}${layMins}</span>`;
          subtextTitle = `${t('dep.tTermAtStop', { time: arrTime })}${layPause}${leavesFor}${offBr}`;
        }
      } else if (dep.originTerminalName) {
        subtextHtml = `<span>⏱️ ${this.esc(t('dep.regulatingAtShort', { name: dep.originTerminalName }))}${dep.originDepartureTime ? ` • ${this.esc(t('dep.leavesAt', { time: dep.originDepartureTime }))}` : ''}</span>`;
        subtextTitle = `${t('dep.tOriginReg', { name: dep.originTerminalName })}${dep.originDepartureTime ? t('dep.tOriginDep', { time: dep.originDepartureTime }) : ''}${t('dep.arrivesHereAt', { time: depTime })}${inDep}${offBr}`;
      } else {
        subtextHtml = `<span>⏱️ ${this.esc(t('dep.regAtTerminal', { time: depTime }))}</span>`;
        subtextTitle = `${t('dep.tRegTerminal', { time: depTime })}${inDep}${offBr}`;
      }
    } else if (isFirstMorning) {
      subtextHtml = `<span>📅 ${this.esc(t('dep.firstMorningSub', { time: clockTime }))}</span>`;
      subtextTitle = t('dep.firstMorningTitle', { time: clockTime });
    } else if (isFirstToday) {
      subtextHtml = `<span>📅 ${this.esc(t('dep.firstTodaySub', { time: clockTime }))}</span>`;
      subtextTitle = t('dep.firstTodayTitle', { time: clockTime });
    } else if (isTomorrow) {
      subtextHtml = `<span>📅 ${this.esc(t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(t('dep.tomorrowAt', { time: clockTime }))}</strong></span>`;
      subtextTitle = t('dep.tomorrowTitle', { time: clockTime });
    } else if (dep.isRealTime) {
      if (schedTime && isDiff) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(schedTime)}</strong> <span class="dep-delay-note ${isDelayedBand ? 'delay' : (isEarlyBand ? 'early' : 'on-time')}">(${this.esc(delayText)})</span></span>`;
        subtextTitle = t(this.rtSourceKey('dep.tRealDiff'), { time: schedTime, delay: delayText });
      } else {
        subtextHtml = `<span>🟢 ${this.esc(t(this.rtSourceKey('dep.realtimeSub')))}</span>`;
        subtextTitle = t(this.rtSourceKey('dep.realtimeTitle'));
      }
    } else if (dep.isEstimated) {
      if (dep.delaySource === 'upstream_propagated' && schedTime) {
        subtextHtml = `<span>⚡ ${this.esc(t('dep.estUpstreamSub', { time: schedTime, delay: delayText }))}</span>`;
        subtextTitle = t('dep.estUpstreamTitle', { time: schedTime, delay: delayText });
      } else {
        subtextHtml = `<span>⚡ ${this.esc(t('dep.estSub'))}</span>`;
        subtextTitle = t('dep.estTitle');
      }
    } else {
      subtextHtml = `<span>📅 ${this.esc(t('dep.schedSub'))}</span>`;
      subtextTitle = t('dep.schedTitle');
    }

    const safePillClass = /^[a-z0-9_-]+$/i.test(String(pillClass || '')) ? pillClass : 'scheduled';
    const effectiveLineId = dep.lineId || fallbackLineId;
    const linePrefix = effectiveLineId ? t('dep.linePrefix', { id: effectiveLineId }) : '';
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
           aria-label="${this.esc(t(hasActiveBus ? 'dep.ariaLocate' : 'dep.ariaPlain', { prefix: linePrefix, time: depTime, dest: cleanDest, eta: etaSuffix }))}"
           title="${hasActiveBus ? this.esc(t('dep.locateTitle')) : ''}">
        <div class="dep-time-group">
          <div class="dep-time-row">
            <span class="dep-clock">${this.esc(depTime)}</span>
            ${isRegulating
              ? `<span class="dep-regulating-pill" title="${this.esc(regBadgeTitle)}">${this.esc(regBadgeText)}</span>`
              : (isDiff ? `<span class="dep-sched-pill" title="${this.esc(t('dep.officialTitle', { time: schedTime }))}">${this.esc(t('dep.officialPill', { time: schedTime }))}</span>` : '')}
            ${(!isParkedAtTerminal && tagLabel) ? `<span class="dep-tag-sub ${(isFirstMorning || isFirstToday) ? 'first-service' : ''}" title="${this.esc(tagLabel)}">${this.esc(tagLabel)}</span>` : ''}
            ${this.platformChip(dep)}
            ${this.accessibleChip(dep)}
            ${this.turnaroundDelayChip(dep)}
          </div>
          ${showDestination ? `<div class="dep-dest" title="${this.esc(t('dep.towards'))} ${this.esc(cleanDest)}">
            ${lineBadgeHtml}
            ${this.esc(t('dep.towards'))} <strong>${this.esc(cleanDest)}</strong>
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
              ${this.esc(t('dep.viewMap'))}
            </span>
          ` : ''}
        </div>
      </div>
    `;
  }).join('');

  const footerHint = departures.length > 5 ? `
    <div class="dep-scroll-footer" style="text-align: center; padding: 0.6rem 0.5rem; font-size: 0.72rem; color: var(--text-muted); border-top: 1px dashed var(--border-subtle); margin-top: 0.25rem;">
      📜 ${this.esc(t('dep.footer'))}
    </div>
  ` : '';

  return itemsHtml + footerHint;
}
