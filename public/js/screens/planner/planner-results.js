/**
 * planner-results.js — journey search, result cards and map selection.
 */

(() => {
  'use strict';
  Object.assign(globalThis.PlannerPageApp.prototype, {
  async runSearch(targetIndex = 0) {
    this.stopPolling();
    this.searchAbortController?.abort();
    this.searchAbortController = new AbortController();
    const requestId = this.searchGeneration = (this.searchGeneration || 0) + 1;

    const originEl = document.getElementById('page-planner-origin');
    const destEl = document.getElementById('page-planner-dest');
    const originVal = originEl?.value.trim();
    const destVal = destEl?.value.trim();
    const resultsContainer = document.getElementById('page-planner-results');
    if (!resultsContainer) return;

    if (!this.validateEndpoints()) {
      return;
    }

    this.lastResultView = null;
    if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
      this.mapController.clearItinerary();
    }
    this.setSecondaryOptionsVisibility(false);
    const calculatingMsg = this.t('plan.calculating');
    resultsContainer.innerHTML = `
      <div style="text-align:center; padding:3rem 1rem;">
        <div style="width:28px; height:28px; border:2px solid var(--border-subtle); border-top-color:var(--brand-primary); border-radius:50%; animation:spin 0.8s linear infinite; margin:0 auto;"></div>
        <div style="margin-top:0.75rem; font-weight:600; color:var(--text-primary); font-size:0.9rem;">${this.esc(calculatingMsg)}</div>
      </div>
    `;
    window.TransitUtils?.announceStatus?.(calculatingMsg, 'polite');

    try {
      const fromQuery = originEl?.dataset?.stopId || originVal.replace(/\s*\([^)]*\)$/, '').trim();
      const toQuery = destEl?.dataset?.stopId || destVal.replace(/\s*\([^)]*\)$/, '').trim();
      let url = `/api/mataro/plan?from=${encodeURIComponent(fromQuery)}&to=${encodeURIComponent(toQuery)}&fromName=${encodeURIComponent(originVal)}&toName=${encodeURIComponent(destVal)}&preference=${encodeURIComponent(this.selectedPreference || 'fastest')}`;
      if (this.timeMode === 'future') {
        const timeVal = document.getElementById('plan-time-val')?.value;
        const dateVal = document.getElementById('plan-date-val')?.value;
        if (timeVal) url += `&departureTime=${encodeURIComponent(timeVal)}`;
        if (dateVal) url += `&departureDate=${encodeURIComponent(dateVal)}`;
      }
      if (originEl?.dataset?.lat && originEl?.dataset?.lon) {
        url += `&fromLat=${originEl.dataset.lat}&fromLon=${originEl.dataset.lon}`;
      }
      if (destEl?.dataset?.lat && destEl?.dataset?.lon) {
        url += `&toLat=${destEl.dataset.lat}&toLon=${destEl.dataset.lon}`;
      }
      url += `&walkingSpeed=${encodeURIComponent(document.getElementById('plan-walking-speed')?.value || 80)}&maxWalkingDistance=${encodeURIComponent(document.getElementById('plan-max-walk')?.value || 2000)}`;
      const res = await fetch(url, { signal: this.searchAbortController.signal });
      if (!res.ok) {
        let serverErrorMsg = null;
        try {
          const errJson = await res.json();
          if (errJson.error) serverErrorMsg = errJson.error;
        } catch {}
        const httpErr = new Error(serverErrorMsg || this.t('plan.httpError', { status: res.status }));
        httpErr._httpStatus = serverErrorMsg ? null : res.status;
        throw httpErr;
      }

      const data = await res.json();
      if (requestId !== this.searchGeneration) return;

      if (!data.success) {
        this.currentItineraries = [];
        this._lastRenderedFingerprint = null;
        const scrollHint = document.getElementById('plan-scroll-hint');
        if (scrollHint) scrollHint.style.display = 'none';
        const searchBox = document.getElementById('plan-search-box');
        if (searchBox) searchBox.classList.remove('has-results');
        this.setSecondaryOptionsVisibility(false);
        this.lastResultView = { kind: 'not_found', serverMessage: data.error || data.message || null };
        this.renderResultErrorView(this.lastResultView);
        window.TransitUtils?.announceStatus?.(
          `${this.t('plan.notFoundTitle')}. ${this.lastResultView.serverMessage || this.t('plan.notFoundFallback')}`,
          'polite'
        );
        resultsContainer.scrollTop = 0;
        if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
          this.mapController.clearItinerary();
        }
        return;
      }

      this.currentItineraries = data.itineraries || [];
      this.journeyControls?.record();
      if (this.currentItineraries.length === 0) {
        this._lastRenderedFingerprint = null;
        const scrollHint = document.getElementById('plan-scroll-hint');
        if (scrollHint) scrollHint.style.display = 'none';
        const searchBox = document.getElementById('plan-search-box');
        if (searchBox) searchBox.classList.remove('has-results');
        this.setSecondaryOptionsVisibility(false);
        this.lastResultView = { kind: 'no_routes', serverMessage: data.message || null };
        this.renderResultErrorView(this.lastResultView);
        window.TransitUtils?.announceStatus?.(
          `${this.t('plan.noRoutesTitle')}. ${this.lastResultView.serverMessage || this.t('plan.noRoutesFallback')}`,
          'polite'
        );
        resultsContainer.scrollTop = 0;
        if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
          this.mapController.clearItinerary();
        }
        return;
      }

      // Hide secondary options (Horari, Paràmetres a peu, Els teus trajectes, Presets) so results take full prominence
      this.clearPickMarkers();
      this.setSecondaryOptionsVisibility(false);
      const searchBox = document.getElementById('plan-search-box');
      if (searchBox) searchBox.classList.add('has-results');

      // Save search state and reset polling backoff / idle timer
      const fetchCompletedAt = Date.now();
      this.lastSearchUrl = url;
      this.lastOriginStop = data.originStop;
      this.lastDestStop = data.destStop;
      this.lastResultView = null;
      this._lastPlanFetchAt = fetchCompletedAt;
      this.resetPollingState(fetchCompletedAt);

      // Update mobile trip summary text
      const sumFrom = document.getElementById('trip-summary-from');
      const sumTo = document.getElementById('trip-summary-to');
      if (sumFrom) sumFrom.textContent = originVal;
      if (sumTo) sumTo.textContent = destVal;

      const routesCountLabel = document.getElementById('label-sheet-routes');
      if (routesCountLabel) {
        routesCountLabel.textContent = this.t('plan.routesCount', { n: this.currentItineraries.length });
      }
      const floatBadge = document.getElementById('floating-routes-badge');
      if (floatBadge) {
        floatBadge.textContent = String(this.currentItineraries.length);
      }

      // Collapse search form on mobile so routes take up the entire sheet
      this.toggleSearchForm(false);

      // On mobile, automatically show the expanded routes view
      if (window.innerWidth <= 768) {
        this.setSheetState('expanded');
      }

      const scrollHint = document.getElementById('plan-scroll-hint');
      if (scrollHint) {
        scrollHint.style.display = this.currentItineraries.length > 1 ? 'flex' : 'none';
        scrollHint.style.opacity = '1';
      }

      // A live response from /api/plan proves connectivity is working; clear any stale offline banner.
      window.ArriboConnectivity?.markOnline?.();

      // Render Itineraries and scroll results to top
      this.renderItineraries(this.currentItineraries, data.originStop, data.destStop);
      window.TransitUtils?.announceStatus?.(
        this.t(this.currentItineraries.length === 1 ? 'plan.announceResultsOne' : 'plan.announceResultsMany', { n: this.currentItineraries.length }),
        'polite'
      );
      resultsContainer.scrollTop = 0;

      // Select target itinerary and paint on map
      const selectIdx = (targetIndex >= 0 && targetIndex < this.currentItineraries.length) ? targetIndex : 0;
      this.selectItinerary(selectIdx);
      this.startPolling();

      // Update URL without reload (uses originVal and destVal)
      const newUrl = `${window.location.pathname}?from=${encodeURIComponent(originVal)}&to=${encodeURIComponent(destVal)}&itin=${selectIdx}`;
      window.history.replaceState({}, '', newUrl);

    } catch (err) {
      if (err.name === 'AbortError' || requestId !== this.searchGeneration) return;
      console.error('Plan search error:', err);
      this.currentItineraries = [];
      this._lastRenderedFingerprint = null;
      const scrollHint = document.getElementById('plan-scroll-hint');
      if (scrollHint) scrollHint.style.display = 'none';
      const searchBox = document.getElementById('plan-search-box');
      if (searchBox) searchBox.classList.remove('has-results');
      this.setSecondaryOptionsVisibility(false);
      if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
        this.mapController.clearItinerary();
      }

      let errKind = 'connect';
      if (!navigator.onLine) {
        errKind = 'offline';
      } else if (err.name === 'TypeError' && String(err.message).toLowerCase().includes('fetch')) {
        errKind = 'unavailable';
      } else if (err._httpStatus) {
        errKind = 'http';
      }
      this.lastResultView = {
        kind: 'network_error',
        errKind,
        httpStatus: err._httpStatus || null,
        serverMessage: errKind === 'connect' && err.message ? err.message : null
      };
      this.renderResultErrorView(this.lastResultView);
      let errTitle = this.t('plan.connectErrTitle');
      let errDesc = this.t('plan.connectErrDesc');
      if (errKind === 'offline') {
        errTitle = this.t('plan.offlineErrTitle');
        errDesc = this.t('plan.offlineErrDesc');
      } else if (errKind === 'unavailable') {
        errTitle = this.t('plan.serverUnavailableTitle');
        errDesc = this.t('plan.serverUnavailableDesc');
      } else if (errKind === 'http' && err._httpStatus) {
        errDesc = this.t('plan.httpError', { status: err._httpStatus });
      } else if (this.lastResultView.serverMessage) {
        errDesc = this.lastResultView.serverMessage;
      }
      window.TransitUtils?.announceStatus?.(`${errTitle}. ${errDesc}`, 'assertive');
    }
  },

  renderResultErrorView(view) {
    const resultsContainer = document.getElementById('page-planner-results');
    if (!resultsContainer || !view) return;

    if (view.kind === 'not_found') {
      const errorReason = view.serverMessage || this.t('plan.notFoundFallback');
      resultsContainer.innerHTML = `
        <div style="text-align:center; padding:2.5rem 1rem;">
          <div style="width:36px; height:36px; border-radius:50%; background:rgba(239,68,68,0.12); color:#ef4444; display:flex; align-items:center; justify-content:center; margin:0 auto 0.75rem auto; font-size:1.1rem; font-weight:800;">!</div>
          <div style="font-weight:700; color:var(--text-primary); font-size:1.05rem; margin-bottom:0.4rem;">${this.esc(this.t('plan.notFoundTitle'))}</div>
          <div style="font-size:0.85rem; color:var(--text-secondary); max-width:340px; margin:0 auto 0.75rem auto; line-height:1.4;">${this.esc(errorReason)}</div>
          <div style="font-size:0.78rem; color:var(--text-muted); line-height:1.4;">${this.esc(this.t('plan.notFoundHint'))}</div>
        </div>
      `;
      return;
    }

    if (view.kind === 'no_routes') {
      resultsContainer.innerHTML = `
        <div style="text-align:center; padding:2.5rem 1rem; color:var(--text-secondary);">
          <div style="width:36px; height:36px; border-radius:50%; background:rgba(148,163,184,0.12); color:var(--text-muted); display:flex; align-items:center; justify-content:center; margin:0 auto 0.75rem auto; font-size:1rem; font-weight:800;">?</div>
          <div style="font-weight:700; color:var(--text-primary); font-size:1.05rem; margin-bottom:0.4rem;">${this.esc(this.t('plan.noRoutesTitle'))}</div>
          <div style="font-size:0.85rem; max-width:340px; margin:0 auto; line-height:1.4;">${this.esc(view.serverMessage || this.t('plan.noRoutesFallback'))}</div>
        </div>
      `;
      return;
    }

    let errorTitle = this.t('plan.connectErrTitle');
    let errorDesc = this.t('plan.connectErrDesc');
    if (view.errKind === 'offline') {
      errorTitle = this.t('plan.offlineErrTitle');
      errorDesc = this.t('plan.offlineErrDesc');
    } else if (view.errKind === 'unavailable') {
      errorTitle = this.t('plan.serverUnavailableTitle');
      errorDesc = this.t('plan.serverUnavailableDesc');
    } else if (view.errKind === 'http' && view.httpStatus) {
      errorDesc = this.t('plan.httpError', { status: view.httpStatus });
    } else if (view.serverMessage) {
      errorDesc = view.serverMessage;
    }

    resultsContainer.innerHTML = `
      <div class="planner-error-card">
        <div class="planner-error-icon">!</div>
        <div class="planner-error-title planner-error-title--lg">${this.esc(errorTitle)}</div>
        <div class="planner-error-desc planner-error-desc--spaced">${this.esc(errorDesc)}</div>
        <button type="button" class="btn-primary plan-retry-btn" style="display:inline-flex; align-items:center; gap:6px; font-size:0.85rem; padding:0.45rem 1.1rem; cursor:pointer;">
          <span>${this.esc(this.t('plan.retryConn'))}</span>
        </button>
      </div>
    `;
  },

  isOffline() {
    if (window.ArriboConnectivity && typeof window.ArriboConnectivity.isOffline === 'function') {
      return window.ArriboConnectivity.isOffline();
    }
    return navigator.onLine === false;
  },

  getResultsStatusLabel(offline = this.isOffline()) {
    if (offline) {
      return this.t('plan.statusOfflineCached');
    }
    return this.timeMode === 'future'
      ? this.t('plan.statusScheduled')
      : this.t('plan.statusUpdating');
  },

  updateConnectivityStatus(offline = this.isOffline()) {
    const labelEl = document.querySelector?.('[data-planner-status-label]');
    if (labelEl) {
      labelEl.textContent = this.getResultsStatusLabel(offline);
    }
    const dotEl = document.querySelector?.('[data-planner-status-dot]');
    if (dotEl) {
      dotEl.classList.toggle('is-offline', Boolean(offline));
    }
  },

  renderItineraries(itineraries, originStop, destStop) {
    const originVal = originStop?.name || document.getElementById('page-planner-origin')?.value || '';
    const destVal = destStop?.name || document.getElementById('page-planner-dest')?.value || '';
    const container = document.getElementById('page-planner-results');
    if (!container) return;
    this._lastRenderedFingerprint = this.computeItinerariesFingerprint(itineraries);

    const offline = this.isOffline();
    const statusLabel = this.getResultsStatusLabel(offline);

    container.innerHTML = `
      <div style="display:flex; justify-content:space-between; align-items:center; gap:0.5rem; flex-wrap:wrap; margin-bottom:6px;">
        <span style="font-size:0.82rem; color:var(--text-muted); font-weight:700;">
          ${this.esc(this.t(itineraries.length === 1 ? 'plan.optionsOne' : 'plan.optionsMany', { n: itineraries.length }))}
        </span>
        <span style="font-size:0.72rem; color:var(--text-muted); display:inline-flex; align-items:center; gap:4px;">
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
                <span class="planner-total-duration" style="display:flex; align-items:center; gap:8px; flex-wrap:wrap;">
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
                <div style="display:flex; align-items:center; gap:8px; padding:4px 0 6px 0; color:var(--text-secondary); font-size:0.83rem; border-bottom:1px dashed var(--border-subtle); margin-bottom:6px;">
                  <span style="font-size:0.75rem; color:var(--text-muted); font-weight:700;">${this.esc(this.t('plan.walkBadge'))}</span>
                  <div>
                    <span>${this.t('plan.walkFrom', { name: `<strong>${this.esc(originWalkName)}</strong>` })}</span>
                    <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${this.esc(this.t(it.walkToFirstStop.approximate ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkToFirstStop.walkingMinutes, dist: this.fmtMeters(it.walkToFirstStop.distanceMeters) }))}</span>
                  </div>
                </div>
              ` : ''}

              ${it.legs.map((leg, lIdx) => {
                const destText = leg.destination || (leg.toStop && leg.toStop.name) || '';
                const stopsN = Number(leg.stopsCount || leg.stopCount || 0);
                const rideMin = Math.round(leg.travelTimeMins || leg.durationMinutes || 0);
                return `
                  ${lIdx > 0 && it.transferWalk && it.transferWalk.distanceMeters > 15 ? `
                    <div style="display:flex; align-items:center; gap:8px; padding:4px 0 6px 0; color:var(--text-muted); font-size:0.8rem; margin-bottom:4px;">
                      <span style="font-size:0.75rem; color:var(--text-muted); font-weight:700;">${this.esc(this.t('plan.transferBadge'))}</span>
                      <span>${this.t(it.transferWalk.approximate ? 'plan.transferWalkToApprox' : 'plan.transferWalkTo', { stop: `<strong>${this.esc(leg.fromStop.name)}</strong>`, min: it.transferWalk.walkingMinutes, dist: this.esc(this.fmtMeters(it.transferWalk.distanceMeters)) })}</span>
                    </div>
                  ` : ''}
                  <div class="planner-leg-item">
                    <div>
                      <div style="display:flex; align-items:center; justify-content:space-between; gap:6px; margin-bottom:3px;">
                        <div style="display:flex; align-items:center; gap:6px;">
                          <span class="planner-leg-badge" style="background:${window.TransitUtils.safeCssColor(leg.lineColor)};">
                            ${this.esc(leg.lineCode)}
                          </span>
                          <span style="font-size:0.85rem; font-weight:700; color:var(--text-primary);">
                            ${destText ? this.esc(this.t('plan.towards', { dest: destText })) : ''}
                          </span>
                        </div>
                        ${leg.departureTime && leg.departureTime !== 'En breu' ? `
                          <span class="planner-status-badge ${leg.isRealTime ? 'is-live' : 'is-scheduled'}">
                            ${this.esc(leg.departureTime)}${this.esc(leg.isRealTime ? this.t('plan.legLive') : this.t('plan.legTimetable'))}
                          </span>
                        ` : ''}
                      </div>
                      <div style="font-size:0.82rem; color:var(--text-secondary); margin-top:3px;">
                        ${this.t('plan.boardAt', { stop: `<strong>${this.esc(leg.fromStop.name)}</strong>` })}
                      </div>
                      <div style="font-size:0.82rem; color:var(--text-secondary);">
                        ${this.t(stopsN === 1 ? 'plan.alightAtOne' : 'plan.alightAtMany', { stop: `<strong>${this.esc(leg.toStop.name)}</strong>`, n: stopsN, min: rideMin })}
                      </div>
                    </div>
                  </div>
                `;
              }).join('')}

              ${it.walkFromLastStop && it.walkFromLastStop.distanceMeters > 15 ? `
                <div style="display:flex; align-items:center; gap:8px; padding:6px 0 2px 0; color:var(--text-secondary); font-size:0.83rem; border-top:1px dashed var(--border-subtle); margin-top:6px;">
                  <span style="font-size:0.75rem; color:var(--text-muted); font-weight:700;">${this.esc(this.t('plan.walkBadge'))}</span>
                  <div>
                    <span>${this.t('plan.walkTo', { name: `<strong>${this.esc(destWalkName)}</strong>` })}</span>
                    <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${this.esc(this.t(it.walkFromLastStop.approximate ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkFromLastStop.walkingMinutes, dist: this.fmtMeters(it.walkFromLastStop.distanceMeters) }))}</span>
                  </div>
                </div>
              ` : ''}
            </div>

            ${Array.isArray(it.notices) && it.notices.length > 0 ? `
              <div class="planner-itinerary-notices" style="margin-top:0.75rem;">
                ${it.notices.map(notice => `
                  <div class="disruption-banner-card planner-service-notice">
                    <span class="disruption-banner-icon" style="font-size:1rem; margin-right:6px;">⚠️</span>
                    <div class="disruption-banner-content" style="flex:1;">
                      <strong class="planner-service-notice-title">${this.esc(this.t('plan.serviceNotice'))}</strong>
                      <span style="font-size:0.75rem; line-height:1.3;">
                        <a href="${this.safeUrl(notice.url || 'https://mataro.avanzagrupo.com/ca/avisos')}" target="_blank" rel="noopener noreferrer" style="color:inherit; text-decoration:underline; font-weight:600;">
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
              <span style="color:var(--text-muted); font-size:0.7rem; margin-left:auto;">${this.esc(this.t('plan.busDistance', { km: this.fmtKm(it.transitDistanceKm || 3.5) }))}</span>
            </div>

            ${this.fareHtml(it)}

            <div style="display:flex; justify-content:space-between; align-items:center; margin-top:0.75rem; border-top:1px solid var(--border-subtle); padding-top:0.6rem; gap:8px;">
              <button type="button" class="btn-start-guided-nav" data-itinerary-index="${idx}" title="${this.esc(this.t('plan.startTripTitle'))}">
                <span>${this.esc(this.t('plan.startTrip'))}</span>
              </button>
              <span class="planner-itinerary-status-hint" style="font-size:0.73rem; color:var(--text-muted); font-weight:600; text-align:right;">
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
