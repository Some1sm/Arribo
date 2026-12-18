/**
 * planner-itinerary-render.js — itinerary card rendering and map selection.
 */

(() => {
  'use strict';
  Object.assign(globalThis.PlannerPageApp.prototype, {
  renderItineraries(itineraries, originStop, destStop) {
    const originVal = originStop?.name || document.getElementById('page-planner-origin')?.value || '';
    const destVal = destStop?.name || document.getElementById('page-planner-dest')?.value || '';
    const container = document.getElementById('page-planner-results');
    if (!container) return;
    this._lastRenderedFingerprint = this.computeItinerariesFingerprint(itineraries);

    const offline = this.isOffline();
    const statusLabel = this.getResultsStatusLabel(offline);

    container.innerHTML = `
      <div class="planner-results-header">
        <span class="planner-results-count">
          ${this.esc(this.t(itineraries.length === 1 ? 'plan.optionsOne' : 'plan.optionsMany', { n: itineraries.length }))}
        </span>
        <span class="planner-results-status">
          <span class="planner-live-dot${offline ? ' is-offline' : ''}" data-planner-status-dot></span>
          <span data-planner-status-label>${this.esc(statusLabel)}</span>
        </span>
      </div>
      ${itineraries.map((it, idx) => {
        const isDirect = it.type === 'direct';
        const transferCount = Math.max(1, (it.legs?.length || 2) - 1);
        const firstLeg = it.legs[0];
        const waitMin = Number.isFinite(firstLeg?.nextDepartureMins)
          ? firstLeg.nextDepartureMins
          : (Number.isFinite(it.nextDepartureMinutes)
              ? it.nextDepartureMinutes
              : (Number.isFinite(it.nextDepartureMins) ? it.nextDepartureMins : null));

        const isRealTime = Boolean(firstLeg?.isRealTime ?? it.isRealTime);
        const schedVal = firstLeg?.departureTime
          ? this.fmtDepartureTime(firstLeg.departureTime)
          : (Number.isFinite(waitMin) ? `${waitMin} min` : this.t('plan.theoretical'));
        const waitBadge = isRealTime
          ? `<span class="planner-status-badge planner-wait-badge is-live">
               <span class="planner-live-dot"></span>
               ${this.esc(Number.isFinite(waitMin) ? this.t('plan.rtInMins', { n: waitMin }) : this.t('plan.rtLabel'))}
             </span>`
          : `<span class="planner-status-badge planner-wait-badge is-scheduled">
               ${this.esc(this.t('plan.officialSched', { val: schedVal }))}
             </span>`;

        const tagText = isDirect
          ? this.t('plan.directRoute')
          : (transferCount === 1 ? this.t('plan.oneTransfer') : this.t('plan.nTransfers', { n: transferCount }));

        const hasApproxWalk = ['walkToFirstStop', 'transferWalk', 'walkFromLastStop'].some(key => it[key]?.approximate);
        const walkTimingLine = `${hasApproxWalk ? this.t('plan.approxWalkPrefix') : ''}${it.timingSource === 'heuristic' ? this.t('plan.timingHeuristic') : this.t('plan.timingAvailable')}`;
        const timelineLine = this.t('plan.timelineSummary', {
          time: this.fmtClock(it.arrivalAt),
          walk: it.walkingMinutes || 0,
          wait: it.waitMinutes || 0,
          ride: Math.ceil(it.rideMinutes || 0)
        });

        const originWalkName = (it.walkToFirstStop?.fromName && !/^\d+$/.test(it.walkToFirstStop.fromName.trim()))
          ? it.walkToFirstStop.fromName
          : (originVal || this.t('plan.originFallback'));
        const destWalkName = (it.walkFromLastStop?.toName && !/^\d+$/.test(it.walkFromLastStop.toName.trim()))
          ? it.walkFromLastStop.toName
          : (destVal || this.t('plan.destFallback'));

        const isActive = idx === this.activeItineraryIndex;
        return `
          <div class="planner-itinerary-card ${isActive ? 'plan-itinerary-active' : ''}" data-itinerary-index="${idx}">
            <button type="button" class="planner-itinerary-select-btn" data-itinerary-index="${idx}" aria-pressed="${isActive ? 'true' : 'false'}">
              <span class="planner-card-header">
                <span class="planner-total-duration planner-total-duration--wrap">
                  <span>~${it.totalDurationMins} min</span>
                  ${waitBadge}
                </span>
                <span class="${isDirect ? 'planner-tag-direct' : 'planner-tag-transfer'}">
                  ${this.esc(tagText)}
                </span>
              </span>
            </button>

            <p class="journey-timeline">${this.esc(timelineLine)}</p>
            <p>${this.esc(walkTimingLine)}</p>
            <div class="planner-legs-flow">
              ${it.walkToFirstStop && it.walkToFirstStop.distanceMeters > 15 ? `
                <div class="planner-walk-row planner-walk-row--start">
                  <span class="planner-walk-badge">${this.esc(this.t('plan.walkBadge'))}</span>
                  <div>
                    <span>${this.t('plan.walkFrom', { name: `<strong>${this.esc(originWalkName)}</strong>` })}</span>
                    <span class="planner-walk-meta">${this.esc(this.t(it.walkToFirstStop.approximate ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkToFirstStop.walkingMinutes, dist: this.fmtMeters(it.walkToFirstStop.distanceMeters) }))}</span>
                  </div>
                </div>
              ` : ''}

              ${it.legs.map((leg, lIdx) => {
                const destText = leg.destination || (leg.toStop && leg.toStop.name) || '';
                const stopsN = Number(leg.stopsCount || leg.stopCount || 0);
                const rideMin = Math.round(leg.travelTimeMins || leg.durationMinutes || 0);
                return `
                  ${lIdx > 0 && it.transferWalk && it.transferWalk.distanceMeters > 15 ? `
                    <div class="planner-transfer-walk">
                      <span class="planner-walk-badge">${this.esc(this.t('plan.transferBadge'))}</span>
                      <span>${this.t(it.transferWalk.approximate ? 'plan.transferWalkToApprox' : 'plan.transferWalkTo', { stop: `<strong>${this.esc(leg.fromStop.name)}</strong>`, min: it.transferWalk.walkingMinutes, dist: this.esc(this.fmtMeters(it.transferWalk.distanceMeters)) })}</span>
                    </div>
                  ` : ''}
                  <div class="planner-leg-item">
                    <div>
                      <div class="planner-leg-header">
                        <div class="planner-leg-title-group">
                          <span class="planner-leg-badge" style="background:${window.TransitUtils.safeCssColor(leg.lineColor)};">
                            ${this.esc(leg.lineCode)}
                          </span>
                          <span class="planner-leg-dest">
                            ${destText ? this.esc(this.t('plan.towards', { dest: destText })) : ''}
                          </span>
                        </div>
                        ${leg.departureTime && leg.departureTime !== 'En breu' ? `
                          <span class="planner-status-badge ${leg.isRealTime ? 'is-live' : 'is-scheduled'}">
                            ${this.esc(leg.departureTime)}${this.esc(leg.isRealTime ? this.t('plan.legLive') : this.t('plan.legTimetable'))}
                          </span>
                        ` : ''}
                      </div>
                      <div class="planner-leg-stop planner-leg-stop--board">
                        ${this.t('plan.boardAt', { stop: `<strong>${this.esc(leg.fromStop.name)}</strong>` })}
                      </div>
                      <div class="planner-leg-stop">
                        ${this.t(stopsN === 1 ? 'plan.alightAtOne' : 'plan.alightAtMany', { stop: `<strong>${this.esc(leg.toStop.name)}</strong>`, n: stopsN, min: rideMin })}
                      </div>
                    </div>
                  </div>
                `;
              }).join('')}

              ${it.walkFromLastStop && it.walkFromLastStop.distanceMeters > 15 ? `
                <div class="planner-walk-row planner-walk-row--end">
                  <span class="planner-walk-badge">${this.esc(this.t('plan.walkBadge'))}</span>
                  <div>
                    <span>${this.t('plan.walkTo', { name: `<strong>${this.esc(destWalkName)}</strong>` })}</span>
                    <span class="planner-walk-meta">${this.esc(this.t(it.walkFromLastStop.approximate ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkFromLastStop.walkingMinutes, dist: this.fmtMeters(it.walkFromLastStop.distanceMeters) }))}</span>
                  </div>
                </div>
              ` : ''}
            </div>

            ${Array.isArray(it.notices) && it.notices.length > 0 ? `
              <div class="planner-itinerary-notices">
                ${it.notices.map(notice => `
                  <div class="disruption-banner-card planner-service-notice">
                    <span class="disruption-banner-icon planner-service-notice-icon">⚠️</span>
                    <div class="disruption-banner-content planner-service-notice-content">
                      <strong class="planner-service-notice-title">${this.esc(this.t('plan.serviceNotice'))}</strong>
                      <span class="planner-service-notice-text">
                        <a href="${this.safeUrl(notice.url || 'https://mataro.avanzagrupo.com/ca/avisos')}" target="_blank" rel="noopener noreferrer" class="planner-service-notice-link">
                          ${this.esc(notice.title)}
                        </a>
                      </span>
                    </div>
                  </div>
                `).join('')}
              </div>
            ` : ''}

            <!-- Eco-Impact CO2 Savings Badge (clearly indicated as approximate) -->
            <div class="planner-eco-strip">
              <span>${this.t('plan.co2Savings', { amount: `<strong>${this.esc(this.fmtCo2(it))}</strong>` })}</span>
              <span class="planner-eco-distance">${this.esc(this.t('plan.busDistance', { km: this.fmtKm(it.transitDistanceKm || 3.5) }))}</span>
            </div>

            ${this.fareHtml(it)}

            <div class="planner-card-footer">
              <button type="button" class="btn-start-guided-nav" data-itinerary-index="${idx}" title="${this.esc(this.t('plan.startTripTitle'))}">
                <span>${this.esc(this.t('plan.startTrip'))}</span>
              </button>
              <span class="planner-itinerary-status-hint">
                ${this.esc(idx === this.activeItineraryIndex ? this.t('plan.showingOnMap') : this.t('plan.clickToView'))}
              </span>
            </div>
          </div>
        `;
      }).join('')}
    `;
  },

  selectItinerary(index, repaintMap = true) {
    if (!this.currentItineraries[index]) return;
    this.activeItineraryIndex = index;

    // Highlight active card and sync aria-pressed state
    document.querySelectorAll('.planner-itinerary-card').forEach((c, idx) => {
      const isSelected = idx === index;
      c.classList.toggle('plan-itinerary-active', isSelected);
      const selectBtn = c.querySelector('.planner-itinerary-select-btn');
      if (selectBtn) {
        selectBtn.setAttribute('aria-pressed', isSelected ? 'true' : 'false');
      }
      const statusHint = c.querySelector('.planner-itinerary-status-hint');
      if (statusHint) {
        statusHint.textContent = isSelected ? this.t('plan.showingOnMap') : this.t('plan.clickToView');
      }
    });

    if (repaintMap) {
      const it = this.currentItineraries[index];
      if (this.mapController && typeof this.mapController.renderItinerary === 'function') {
        this.mapController.renderItinerary(it);
      }
      // On mobile, if sheet was fully expanded, switch to split view so map route is clearly visible
      if (window.innerWidth <= 768 && this.currentSheetState === 'expanded') {
        this.setSheetState('split');
      }
      // Reset backoff and idle timer on user card selection, resuming polling if eligible
      this.resetPollingState();
      if (this.lastSearchUrl && this.currentItineraries.length > 0 && !this._pollInFlight && !document.hidden && this.timeMode !== 'future' && !this.isOffline()) {
        this.startPolling();
      }
    }
  }
  });
})();
