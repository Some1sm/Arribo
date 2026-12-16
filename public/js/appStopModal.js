// Arribo! — Stop inspection modal & hub connections (lazy-loaded)
(function () {
  'use strict';
  if (typeof TransitApp === 'undefined') return;

  Object.assign(TransitApp.prototype, {
  _stopModalModuleLoaded: true,

  async inspectStop(stopId, stopName, stopSeq = null, dirId = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this._inspectArgs = [stopId, stopName, stopSeq, dirId];
    this._resolvedStopDirection = dirId ? String(dirId) : null;
    const modal = document.getElementById('stop-modal-backdrop');
    const titleEl = document.getElementById('modal-stop-title');
    const subEl = document.getElementById('modal-stop-subtitle');
    const listEl = document.getElementById('modal-departures-list');
    const countBadge = document.getElementById('modal-departures-count-badge');
    const setTargetBtn = document.getElementById('modal-set-target-btn');
    
    const prevBtn = document.getElementById('modal-prev-stop-btn');
    const prevName = document.getElementById('modal-prev-stop-name');
    const nextBtn = document.getElementById('modal-next-stop-btn');
    const nextName = document.getElementById('modal-next-stop-name');
    const seqBadge = document.getElementById('modal-stop-seq-badge');

    if (!modal) return;

    let stopsList = this.allStops || [];
    let currIndex = -1;

    if (stopSeq !== null && stopSeq !== undefined && Number.isInteger(stopSeq) && stopSeq >= 1 && stopSeq <= stopsList.length) {
      currIndex = stopSeq - 1;
    } else {
      currIndex = stopsList.findIndex(s => String(s.id || s.mouteStopId || s.code) === String(stopId));
    }

    if (currIndex === -1 && this.availableLines) {
      for (const line of this.availableLines) {
        for (const dir of (line.directions || [])) {
          const idx = (dir.stops || []).findIndex(s => String(s.id || s.mouteStopId || s.code) === String(stopId));
          if (idx !== -1) {
            stopsList = dir.stops;
            currIndex = idx;
            // Remember which direction owns this stop so that in 'ambdós'
            // mode the departures fetch targets the correct direction.
            this._resolvedStopDirection = String(dir.dirId || dir.id || '');
            break;
          }
        }
        if (currIndex !== -1) break;
      }
    }

    const totalStops = stopsList.length;
    const currStop = currIndex >= 0 ? stopsList[currIndex] : null;

    const displayName = stopName || currStop?.name || t('stop.fallbackName');
    const displayCode = stopId || currStop?.code || currStop?.id || '--';

    if (titleEl) titleEl.textContent = displayName;
    if (subEl) subEl.textContent = t('inspect.codeId', { code: displayCode });

    // SWR Cache Lookup for Instant 0ms Rendering
    const stopCacheKey = `${this.activeLineId}_${this.activeDirection}_${stopId}`;
    const cachedEntry = this.stopDeparturesCache.get(stopCacheKey);

    if (cachedEntry && cachedEntry.data) {
      // 0ms Instant Optimistic Render from memory cache
      this.renderModalDepartures(cachedEntry.data, stopId, currIndex, stopsList);
    } else {
      if (countBadge) countBadge.innerHTML = '<span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;"></span>';
      if (listEl) listEl.innerHTML = `<div class="departures-loading-placeholder"><span class="loading-spinner-inline"></span> ${this.esc(t('stop.loadDepartures'))}</div>`;
    }

    if (seqBadge) {
      seqBadge.textContent = currIndex >= 0 ? t('inspect.seq', { n: currIndex + 1, total: totalStops }) : t('stop.fallbackName');
    }

    let prevStop = null;
    let prevSeq = null;
    let nextStop = null;
    let nextSeq = null;

    if (totalStops > 1 && currIndex >= 0) {
      // Find previous distinct stop
      for (let i = 1; i < totalStops; i++) {
        const pIdx = (currIndex - i + totalStops) % totalStops;
        const cand = stopsList[pIdx];
        if (cand && String(cand.id || cand.mouteStopId || cand.code) !== String(stopId)) {
          prevStop = cand;
          prevSeq = pIdx + 1;
          break;
        }
      }

      // Find next distinct stop
      for (let i = 1; i < totalStops; i++) {
        const nIdx = (currIndex + i) % totalStops;
        const cand = stopsList[nIdx];
        if (cand && String(cand.id || cand.mouteStopId || cand.code) !== String(stopId)) {
          nextStop = cand;
          nextSeq = nIdx + 1;
          break;
        }
      }
    }

    if (prevBtn && prevName) {
      if (prevStop) {
        prevBtn.disabled = false;
        prevName.textContent = prevStop.name.length > 14 ? `${prevStop.name.substring(0, 13)}…` : prevStop.name;
        prevBtn.onclick = (e) => {
          e.preventDefault();
          const pId = prevStop.id || prevStop.mouteStopId || prevStop.code;
          this.inspectStop(pId, prevStop.name, prevSeq);
          if (prevStop.lat && prevStop.lon) this.mapController.focusTargetStop(prevStop.lat, prevStop.lon);
        };
      } else {
        prevBtn.disabled = true;
        prevName.textContent = t('inspect.start');
        prevBtn.onclick = null;
      }
    }

    if (nextBtn && nextName) {
      if (nextStop) {
        nextBtn.disabled = false;
        nextName.textContent = nextStop.name.length > 14 ? `${nextStop.name.substring(0, 13)}…` : nextStop.name;
        nextBtn.onclick = (e) => {
          e.preventDefault();
          const nId = nextStop.id || nextStop.mouteStopId || nextStop.code;
          this.inspectStop(nId, nextStop.name, nextSeq);
          if (nextStop.lat && nextStop.lon) this.mapController.focusTargetStop(nextStop.lat, nextStop.lon);
        };
      } else {
        nextBtn.disabled = true;
        nextName.textContent = t('inspect.end');
        nextBtn.onclick = null;
      }
    }

    this._openModalBackdrop(modal, null, { onClose: () => this.closeStopModal() });
    this.loadModalHubConnections(currStop, stopId);

    if (setTargetBtn) {
      setTargetBtn.onclick = () => {
        this.setTargetStop(stopId);
        this.closeStopModal();
      };
    }

    const favBtn = document.getElementById('modal-toggle-fav-btn');
    const footerFavBtn = document.getElementById('modal-footer-fav-btn');
    const updateFavBtnState = () => {
      const isFav = this.isFavoriteStop(stopId);
      if (favBtn) {
        favBtn.classList.toggle('is-favorite', isFav);
        const starIcon = favBtn.querySelector('#modal-star-icon') || favBtn.querySelector('.star-icon');
        const starLabel = favBtn.querySelector('#modal-star-label') || favBtn.querySelector('.star-label');
        if (starIcon) starIcon.textContent = isFav ? '⭐' : '☆';
        if (starLabel) starLabel.textContent = t('fav.label');
        favBtn.setAttribute('title', t(isFav ? 'modal.favRemoveTitle' : 'modal.favAddTitle'));
      }
      if (footerFavBtn) {
        footerFavBtn.classList.toggle('is-favorite', isFav);
        const footerIcon = footerFavBtn.querySelector('#modal-footer-fav-icon') || footerFavBtn.querySelector('.fav-action-icon');
        const footerText = footerFavBtn.querySelector('#modal-footer-fav-text');
        if (footerIcon) footerIcon.textContent = isFav ? '⭐' : '☆';
        if (footerText) footerText.textContent = isFav ? t('fav.label') : t('modal.favAddText');
        footerFavBtn.setAttribute('title', t(isFav ? 'modal.favRemoveTitle' : 'modal.favAddTitle'));
      }
    };

    updateFavBtnState();

    const handleFavToggle = (e) => {
      e.preventDefault();
      this.toggleFavoriteStop(stopId, displayName);
      updateFavBtnState();
    };

    if (favBtn) {
      favBtn.onclick = handleFavToggle;
    }
    if (footerFavBtn) {
      footerFavBtn.onclick = handleFavToggle;
    }

    // Silent background fetch / SWR revalidation
    try {
      let fetchDirection = this.activeDirection || '0';
      if (String(fetchDirection) === 'both' && this._resolvedStopDirection) {
        fetchDirection = this._resolvedStopDirection;
      }
      const endpoint = this.activeLineId
        ? `/api/line/${this.activeLineId}/stop/${stopId}/departures?direction=${fetchDirection}`
        : `/api/mataro/stop/${stopId}/departures`;
      const res = await fetch(endpoint).then(r => r.json());

      // A rail station whose timetable cannot be read: say so, rather than
      // an error or an empty board, which would read as "no trains".
      if (!(res.success && res.data) && window.TransitUtils?.isRailLineId?.(this.activeLineId)) {
        if (listEl) listEl.innerHTML = `<p class="rail-departures-note">${this.esc(t('inspect.railError'))}</p>`;
        if (countBadge) countBadge.textContent = '—';
        return;
      }

      if (res.success && res.data) {
        // Save to cache for subsequent 0ms opens (bounded LRU-style, cap 50)
        if (this.stopDeparturesCache.size >= 50) {
          const oldestKey = this.stopDeparturesCache.keys().next().value;
          if (oldestKey !== undefined) this.stopDeparturesCache.delete(oldestKey);
        }
        this.stopDeparturesCache.set(stopCacheKey, { ts: Date.now(), data: res.data });

        // If modal is still open and displaying this stop, update seamlessly
        if (modal.classList.contains('active') && subEl && subEl.textContent.includes(String(displayCode))) {
          this.renderModalDepartures(res.data, stopId, currIndex, stopsList);
        }
      }
    } catch (e) {
      console.error('Stop departures fetch error:', e);
      if (!cachedEntry && listEl) {
        listEl.innerHTML = `<div style="color:var(--danger); font-size:0.85rem;">${this.esc(t('inspect.fetchError'))}</div>`;
      }
    }
  },

  renderModalDepartures(data, stopId, currIndex, stopsList) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const listEl = document.getElementById('modal-departures-list');
    const countBadge = document.getElementById('modal-departures-count-badge');
    const mapsLink = document.getElementById('modal-maps-link');
    if (!listEl) return;

    const deps = data?.departures || [];
    const stopObj = data?.stop || {};

    if (countBadge) countBadge.textContent = t(deps.length === 1 ? 'dep.countOne' : 'dep.count', { n: deps.length });

    if (mapsLink && stopObj.lat && stopObj.lon) {
      mapsLink.href = `https://www.google.com/maps/search/?api=1&query=${stopObj.lat},${stopObj.lon}`;
    }

    if (deps.length === 0) {
      listEl.innerHTML = `<div style="color:var(--text-muted); font-size:0.85rem; padding:0.5rem;">${this.esc(t('modal.none'))}</div>`;
      return;
    }

    const currStop = (currIndex >= 0 && stopsList) ? stopsList[currIndex] : null;
    const stopSeq = currStop?.seq || (currIndex >= 0 ? currIndex + 1 : null);

    const modalItemsHtml = deps.map((d, idx) => {
      const rawTime = (d.expectedIso && !d.expectedIso.startsWith('0001-') && !d.expectedIso.startsWith('1970-'))
        ? new Date(d.expectedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
        : (d.departureTime || '--:--');
      const estTime = this.formatTimeHHMM(String(rawTime).replace(/^[A-Za-zÀ-ÿ\.]+\s*(a\s*les\s*)?/i, '').trim());

      const rawSched = d.scheduledTime ||
        ((d.aimedIso && !d.isEstimated && !d.aimedIso.startsWith('0001-') && !d.aimedIso.startsWith('1970-'))
          ? new Date(d.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
          : (d.isRealTime && d.scheduledTime ? d.scheduledTime : null));
      const schedTime = rawSched ? this.formatTimeHHMM(String(rawSched).replace(/^[A-Za-zÀ-ÿ\.]+\s*(a\s*les\s*)?/i, '').trim()) : null;

      const isTomorrow = d.isToday === false && !d.isRealTime && !d.isEstimated;
      const isFirstMorning = isTomorrow && (d.isFirstOfDay === true || idx === 0) && !d.isRealTime && !d.isEstimated;
      const isFirstToday = d.isToday === true && d.isFirstOfDay === true && !d.isRealTime && !d.isEstimated;

      const isDiff = schedTime && schedTime !== estTime && (!d.isEstimated || d.delaySource === 'upstream_propagated');
      const rawDelayMins = d.delayMins !== undefined && d.delayMins !== null ? Number(d.delayMins) : 0;
      const isDelayedBand = d.delayStatus ? d.delayStatus === 'delayed' : rawDelayMins >= 2;
      const isEarlyBand = d.delayStatus ? d.delayStatus === 'early' : rawDelayMins <= -1;
      const delayText = isDelayedBand
        ? t('dep.late', { n: rawDelayMins })
        : (isEarlyBand ? t('dep.early', { n: Math.abs(rawDelayMins) }) : (rawDelayMins > 0 ? `+${rawDelayMins} min` : (rawDelayMins < 0 ? `${rawDelayMins} min` : t('dep.onTime'))));

      const isLiveOrEstimated = Boolean(d.isRealTime || d.isEstimated || d.vehicleId);
      const matchedBus = isLiveOrEstimated ? this.resolveBusForDeparture(d, stopSeq, stopId, idx) : null;
      const resolvedVehicleId = matchedBus?.vehicleId || matchedBus?.tripId || (d.isRealTime ? d.vehicleId : '');
      const resolvedLat = matchedBus?.lat || (d.isRealTime ? d.busCoords?.lat : '');
      const resolvedLon = matchedBus?.lon || (d.isRealTime ? d.busCoords?.lon : '');
      const hasActiveBus = Boolean(matchedBus && (resolvedVehicleId || (resolvedLat && resolvedLon)));

      const minsText = isFirstMorning
        ? `🌅 ${t('dep.tomorrow', { time: estTime })}`
        : (isTomorrow
            ? t('dep.tomorrow', { time: estTime })
            : (isFirstToday && (d.minutesAway === undefined || d.minutesAway > 180)
                ? `🌅 ${estTime}`
                : ((d.minutesAway !== undefined && d.minutesAway >= 0 && d.minutesAway <= 180)
                    ? (d.minutesAway <= 0 ? t('common.now') : (d.minutesAway === 1 ? '1 min' : `${d.minutesAway} min`))
                    : `${estTime}`)));

      const isRegulating = Boolean(d.delayStatus === 'regulating' || d.isRegulating || d.isTerminalLayover || d.arrivalTime);
      const arrTime = d.arrivalTime ? this.formatTimeHHMM(String(d.arrivalTime).trim()) : null;
      let depTime = (d.departureTime && d.departureTime !== '--:--') ? this.formatTimeHHMM(String(d.departureTime).trim()) : estTime;

      // Invariant: Departure time can NEVER be earlier than arrival time
      let hasValidLayoverInterval = false;
      let layoverMins = 0;
      let arrMinsAway = null;
      let depMinsAway = (d.minutesAway !== undefined && d.minutesAway !== null) ? Number(d.minutesAway) : null;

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

        if (d.arrivalMinutesAway !== undefined && d.arrivalMinutesAway !== null) {
          arrMinsAway = Number(d.arrivalMinutesAway);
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
            : (isTomorrow ? t('dep.scheduled') : (d.isEstimated ? `⚡ ${t(d.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}` : (d.isRealTime ? `🟢 ${t('dep.realtime')}` : t('dep.scheduled')))));

      let regBadgeText = '';
      let regBadgeTitle = '';
      if (isRegulating) {
        if (isParkedAtTerminal) {
          regBadgeText = `🅿️ ${t('dep.atStop')}`;
          regBadgeTitle = arrTime ? t('dep.atStopSince', { time: arrTime }) : t('dep.atStopReg');
        } else if (isApproachingTerminal) {
          regBadgeText = `⏱️ ${t('dep.onWay')}`;
          regBadgeTitle = `${t('dep.termArrival', { time: arrTime })}${arrMinsAway !== null ? ` (${arrMinsAway <= 0 ? t('common.now') : (arrMinsAway === 1 ? '1 min' : `${arrMinsAway} min`)})` : ''}`;
        } else if (d.originTerminalName) {
          regBadgeText = `⏱️ ${t('dep.regulating')}`;
          regBadgeTitle = (d.originDepartureTime ? t('dep.regAtDep', { name: d.originTerminalName, time: d.originDepartureTime }) : t('dep.regAt', { name: d.originTerminalName }));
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
      } else if (d.isEstimated) {
        pillLabel = (isDelayedBand || isEarlyBand) ? delayText : `⚡ ${t(d.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}`;
      } else if (d.delayDiscarded) {
        // The operator published an impossible delay: say so, never "on time".
        pillLabel = t('trainPopup.delayDiscarded');
      } else if (d.delayMins === null || d.delayMins === undefined) {
        // No live delay for this departure: timetable only, never "on time".
        pillLabel = d.isRealTime ? t('trainPopup.noDelay') : t('dep.scheduled');
      } else {
        pillLabel = delayText;
      }

      // The operator cancelled this trip: say so whatever else is known.
      if (d.isCancelled) pillLabel = t('dep.cancelled');

      const pillClass = isRegulating
        ? (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : 'regulating'))
        : ((isTomorrow || isFirstToday) ? 'scheduled' : (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : (d.delayStatus || 'on-time'))));

      const cleanDest = (d.destination || t('common.destination')).replace(/^Cap a\s+/i, '').trim() || t('common.destination');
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
        } else if (d.originTerminalName) {
          subtextHtml = `<span>⏱️ ${this.esc(t('dep.regulatingAtShort', { name: d.originTerminalName }))}${d.originDepartureTime ? ` • ${this.esc(t('dep.leavesAt', { time: d.originDepartureTime }))}` : ''}</span>`;
          subtextTitle = `${t('dep.tOriginReg', { name: d.originTerminalName })}${d.originDepartureTime ? t('dep.tOriginDep', { time: d.originDepartureTime }) : ''}${t('dep.arrivesHereAt', { time: depTime })}${inDep}${offBr}`;
        } else {
          subtextHtml = `<span>⏱️ ${this.esc(t('dep.regAtTerminal', { time: depTime }))}</span>`;
          subtextTitle = `${t('dep.tRegTerminal', { time: depTime })}${inDep}${offBr}`;
        }
      } else if (isFirstMorning) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.firstMorningSub', { time: estTime }))}</span>`;
        subtextTitle = t('dep.firstMorningTitle', { time: estTime });
      } else if (isFirstToday) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.firstTodaySub', { time: estTime }))}</span>`;
        subtextTitle = t('dep.firstTodayTitle', { time: estTime });
      } else if (isTomorrow) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(t('dep.tomorrowAt', { time: estTime }))}</strong></span>`;
        subtextTitle = t('dep.tomorrowTitle', { time: estTime });
      } else if (d.isRealTime) {
        if (schedTime && isDiff) {
          subtextHtml = `<span>📅 ${this.esc(t('dep.timetableLabel'))} <strong class="sched-strong">${schedTime}</strong> <span class="dep-delay-note ${isDelayedBand ? 'delay' : (isEarlyBand ? 'early' : 'on-time')}">(${this.esc(delayText)})</span></span>`;
          subtextTitle = t(this.rtSourceKey('dep.tRealDiff'), { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>🟢 ${this.esc(t(this.rtSourceKey('dep.realtimeSub')))}</span>`;
          subtextTitle = t(this.rtSourceKey('dep.realtimeTitle'));
        }
      } else if (d.isEstimated) {
        if (d.delaySource === 'upstream_propagated' && schedTime) {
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

const linePrefix = d.lineId ? t('dep.linePrefix', { id: d.lineId }) : '';
      const etaSuffix = minsText ? `, ${minsText}` : '';

      return `
        <div class="departure-item ${idx === 0 ? 'highlight-next' : ''} ${hasActiveBus ? 'clickable-bus-dep' : ''}"
             data-vehicle-id="${this.esc(resolvedVehicleId)}"
             data-bus-lat="${this.esc(resolvedLat)}"
             data-bus-lon="${this.esc(resolvedLon)}"
             data-stop-seq="${stopSeq || ''}"
             data-stop-id="${this.esc(stopId || '')}"
             data-dep-index="${idx}"
             ${hasActiveBus ? 'tabindex="0" role="button"' : 'role="listitem"'}
             aria-label="${this.esc(t(hasActiveBus ? 'dep.ariaLocate' : 'dep.ariaPlain', { prefix: linePrefix, time: depTime, dest: cleanDest, eta: etaSuffix }))}"
             title="${hasActiveBus ? this.esc(t('dep.locateTitle')) : ''}">
          <div class="dep-time-group">
            <div class="dep-time-row">
              <span class="dep-clock">${depTime}</span>
              ${isRegulating
                ? `<span class="dep-regulating-pill" title="${this.esc(regBadgeTitle)}">${this.esc(regBadgeText)}</span>`
                : (isDiff ? `<span class="dep-sched-pill" title="${this.esc(t('dep.officialTitle', { time: schedTime }))}">${this.esc(t('dep.officialPill', { time: schedTime }))}</span>` : '')}
              ${(!isParkedAtTerminal && tagLabel) ? `<span class="dep-tag-sub ${(isFirstMorning || isFirstToday) ? 'first-service' : ''}" title="${this.esc(tagLabel)}">${this.esc(tagLabel)}</span>` : ''}
              ${this.platformChip(d)}
              ${this.accessibleChip(d)}
              ${this.turnaroundDelayChip(d)}
            </div>
            
            <div class="dep-dest" title="${this.esc(t('dep.towards'))} ${this.esc(cleanDest)}">
              ${d.lineId ? `<span class="line-badge-sm" style="font-size:0.68rem; padding:1px 5px; margin-right:4px; background:var(--c10-primary);">${this.esc(d.lineId)}</span>` : ''}
              ${this.esc(t('dep.towards'))} <strong>${this.esc(cleanDest)}</strong>
            </div>

            <div class="dep-time-sub" title="${this.esc(subtextTitle)}">
              ${subtextHtml}
            </div>
          </div>

          <div class="dep-status">
            <span class="dep-mins" style="${(isFirstMorning || isFirstToday) ? 'color:#fbbf24;' : (isTomorrow ? 'color:#94a3b8;' : '')}">${this.esc(minsText)}</span>
            <span class="dep-delay-pill ${pillClass}" title="${this.esc((d.isEstimated && rawDelayMins >= 2) ? pillLabel : (d.delayBadgeText || pillLabel))}">${this.esc(pillLabel)}</span>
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

    const modalFooterHint = deps.length > 5 ? `
      <div class="dep-scroll-footer" style="text-align: center; padding: 0.6rem 0.5rem; font-size: 0.72rem; color: var(--text-muted); border-top: 1px dashed var(--border-subtle); margin-top: 0.25rem;">
        📜 ${this.esc(t('dep.footer'))}
      </div>
    ` : '';

    listEl.innerHTML = modalItemsHtml + modalFooterHint;

    // Configure Proximity Wake-Up Alarm Button
    const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
    const alarmBtnText = document.getElementById('modal-alarm-btn-text');
    if (alarmBtn && alarmBtnText) {
      const isAlarmActive = this.activeProximityAlarm && this.activeProximityAlarm.stopId === String(stopId);
      alarmBtn.classList.toggle('active', Boolean(isAlarmActive));
      alarmBtnText.textContent = isAlarmActive ? t('modal.alarmOn') : t('modal.alarmOff');
      alarmBtn.onclick = (e) => {
        e.preventDefault();
        this.toggleProximityAlarm({
          id: String(stopId),
          name: currStop?.name || stopObj?.name || t('stop.fallbackName'),
          lat: stopObj?.lat || currStop?.lat,
          lon: stopObj?.lon || currStop?.lon
        });
      };
    }
  },


  closeStopModal() {
    this._closeModalBackdrop(document.getElementById('stop-modal-backdrop'));
  },

  async loadModalHubConnections(currStop, stopId) {
    const box = document.getElementById('modal-hub-connections');
    if (!box) return;
    box.hidden = true;
    box.innerHTML = '';
    const lat = Number(currStop?.lat ?? currStop?.latitude);
    const lon = Number(currStop?.lon ?? currStop?.longitude);
    if (!Number.isFinite(lat) || !Number.isFinite(lon) || (lat === 0 && lon === 0)) return;
    const reqSeq = (this._hubConnSeq = (this._hubConnSeq || 0) + 1);
    const exclude = this.activeLineId ? `&excludeLineId=${encodeURIComponent(this.activeLineId)}` : '';
    try {
      const res = await fetch(`/api/hub/connections?lat=${lat.toFixed(6)}&lon=${lon.toFixed(6)}&radius=180${exclude}`);
      if (!res.ok) return;
      const data = await res.json();
      if (this._hubConnSeq !== reqSeq) return;
      const conns = Array.isArray(data?.connections) ? data.connections : [];
      if (conns.length === 0) return;

      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      const heading = document.createElement('div');
      heading.className = 'modal-hub-heading';
      heading.textContent = `⇄ ${t('modal.hubConnections')} (${conns.length})`;
      const pills = document.createElement('div');
      pills.className = 'modal-hub-pills';

      for (const c of conns.slice(0, 12)) {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'modal-hub-pill';
        const distTxt = Number.isFinite(Number(c.distanceMeters)) ? ` · ${Math.round(Number(c.distanceMeters))} m` : '';
        btn.title = `${c.agency || ''} — ${c.stopName || ''}${distTxt}`;

        const badge = document.createElement('span');
        badge.className = 'modal-hub-pill-code';
        badge.textContent = c.code || c.lineId;
        const bg = c.color || '#0ea5e9';
        badge.style.background = bg;
        badge.style.color = window.TransitUtils?.contrastInk?.(bg, c.textColor) || '#ffffff';

        const meta = document.createElement('span');
        meta.className = 'modal-hub-pill-meta';
        meta.textContent = c.agency || '';

        btn.appendChild(badge);
        btn.appendChild(meta);
        btn.addEventListener('click', () => {
          this.closeStopModal();
          if (c.lineId) {
            this.switchLine(c.lineId, c.stopId || null);
          }
        });
        pills.appendChild(btn);
      }

      box.appendChild(heading);
      box.appendChild(pills);
      box.hidden = false;
    } catch {
      // Non-critical enhancement; ignore network errors.
    }
  }

  });
})();
