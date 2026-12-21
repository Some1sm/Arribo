/**
 * planner-guide.js — step-by-step guided navigation sheet, in-guide polling sync,
 * disruption rerouting, and localStorage session recovery via TransitStore.
 */

(() => {
  'use strict';

  const GUIDE_STORE_KEY = 'active_guide_trip';
  const GUIDE_TRIP_TTL_MS = 2 * 60 * 60 * 1000;

  Object.assign(globalThis.PlannerPageApp.prototype, {
    buildGuideSteps(itin) {
      const originVal = document.getElementById('page-planner-origin')?.value.trim() || this.t('plan.originFallback');
      const destVal = document.getElementById('page-planner-dest')?.value.trim() || this.t('plan.destFallback');

      const steps = [];
      if (itin.walkToFirstStop && itin.walkToFirstStop.distanceMeters > 15) {
        const distStr = this.fmtMeters(itin.walkToFirstStop.distanceMeters);
        steps.push({
          type: 'walk',
          title: this.t('plan.guideWalkFirstTitle'),
          icon: '•',
          stopName: itin.legs[0]?.fromStop?.name || '',
          desc: this.t('plan.guideWalkFirstDesc', {
            from: `<strong>${this.esc(itin.walkToFirstStop.fromName || originVal)}</strong>`,
            stop: `<strong>${this.esc(itin.legs[0].fromStop.name)}</strong>`
          }),
          details: this.esc(this.t(
            itin.walkToFirstStop.approximate ? 'plan.guideWalkFirstDetailsApprox' : 'plan.guideWalkFirstDetails',
            { dist: distStr, min: itin.walkToFirstStop.walkingMinutes }
          )),
          coord: itin.walkToFirstStop.to
        });
      }

      itin.legs.forEach((leg, lIdx) => {
        const isLastLeg = lIdx === itin.legs.length - 1;
        const destName = leg.destination || (leg.toStop && leg.toStop.name) || '';
        const stopsN = Number(leg.stopsCount || leg.stopCount || 0);
        const rideMin = Math.round(leg.travelTimeMins || leg.durationMinutes || 0);
        const safeColor = window.TransitUtils.safeCssColor(leg.lineColor);
        const badgeHtml = `<span class="planner-leg-badge planner-leg-badge-inline" style="background:${safeColor};">${this.esc(leg.lineCode)}</span>`;

        steps.push({
          type: 'bus_board',
          legIndex: lIdx,
          title: this.esc(this.t('plan.guideBoardTitle', { line: leg.lineCode })),
          icon: '•',
          lineColor: safeColor,
          lineId: leg.lineId,
          lineCode: leg.lineCode,
          stopId: leg.fromStop?.id || '',
          stopName: leg.fromStop?.name || '',
          isRealTime: Boolean(leg.isRealTime),
          departureTime: leg.departureTime,
          desc: this.t('plan.guideBoardDesc', {
            badge: badgeHtml,
            stop: `<strong>${this.esc(leg.fromStop.name)}</strong>`,
            dest: `<strong>${this.esc(destName)}</strong>`
          }),
          details: this.esc(this.t('plan.guideDeparture', {
            time: this.fmtDepartureTime(leg.departureTime),
            source: leg.isRealTime ? this.t('plan.guideSourceRt') : this.t('plan.guideSourceOfficial')
          })),
          coord: [leg.fromStop.lat, leg.fromStop.lon]
        });

        steps.push({
          type: 'bus_ride',
          legIndex: lIdx,
          lineId: leg.lineId,
          lineCode: leg.lineCode,
          stopId: leg.toStop?.id || '',
          stopName: leg.toStop?.name || '',
          title: this.t(stopsN === 1 ? 'plan.guideRideTitleOne' : 'plan.guideRideTitleMany', { n: stopsN }),
          icon: '•',
          desc: this.esc(this.t(stopsN === 1 ? 'plan.guideRideDescOne' : 'plan.guideRideDescMany', { n: stopsN, min: rideMin })),
          details: this.t('plan.guideAlightPrep', { stop: `<strong>${this.esc(leg.toStop.name)}</strong>` }),
          coord: [leg.toStop.lat, leg.toStop.lon]
        });

        if (!isLastLeg && itin.transferWalk && itin.transferWalk.distanceMeters > 10) {
          steps.push({
            type: 'transfer_walk',
            legIndex: lIdx,
            stopName: itin.legs[lIdx + 1]?.fromStop?.name || '',
            title: this.t('plan.guideTransferTitle'),
            icon: '•',
            desc: this.t(itin.transferWalk.approximate ? 'plan.guideTransferDescApprox' : 'plan.guideTransferDesc', {
              dist: this.esc(this.fmtMeters(itin.transferWalk.distanceMeters)),
              min: itin.transferWalk.walkingMinutes,
              from: `<strong>${this.esc(leg.toStop.name)}</strong>`,
              to: `<strong>${this.esc(itin.legs[lIdx + 1].fromStop.name)}</strong>`
            }),
            details: this.esc(this.t('plan.guideTransferDetails', { line: itin.legs[lIdx + 1].lineCode })),
            coord: itin.transferWalk.to
          });
        }
      });

      if (itin.walkFromLastStop && itin.walkFromLastStop.distanceMeters > 15) {
        steps.push({
          type: 'walk_dest',
          stopName: itin.walkFromLastStop.toName || destVal,
          title: this.t('plan.guideDestTitle'),
          icon: '•',
          desc: this.t(itin.walkFromLastStop.approximate ? 'plan.guideDestDescApprox' : 'plan.guideDestDesc', {
            dist: this.esc(this.fmtMeters(itin.walkFromLastStop.distanceMeters)),
            min: itin.walkFromLastStop.walkingMinutes,
            from: `<strong>${this.esc(itin.walkFromLastStop.fromName)}</strong>`,
            to: `<strong>${this.esc(itin.walkFromLastStop.toName || destVal)}</strong>`
          }),
          details: this.esc(this.t('plan.guideDestDetails')),
          coord: itin.walkFromLastStop.to
        });
      }

      return steps;
    },

    startGuidedNavigation(index, opts = {}) {
      const itin = this.currentItineraries[index];
      if (!itin) return;

      this.selectItinerary(index, true);
      this.currentGuideItinerary = itin;
      this.guideSteps = this.buildGuideSteps(itin);
      const requestedIdx = Number.isInteger(opts.stepIndex) ? opts.stepIndex : 0;
      this.currentGuideStepIdx = Math.max(0, Math.min(requestedIdx, Math.max(0, this.guideSteps.length - 1)));
      this._guideDisruption = null;
      this._guideAlightingBanner = null;
      this._guideLiveDistMeters = null;
      this._guideAlertedLegs = new Set(Array.isArray(opts.alertedLegs) ? opts.alertedLegs : []);
      if (typeof opts.alertRadiusM === 'number' && Number.isFinite(opts.alertRadiusM) && opts.alertRadiusM >= 0) {
        this._guideAlertRadiusM = Math.round(opts.alertRadiusM);
      }

      this.removeSavedTripBanner();
      this.renderCurrentGuideStep(true);

      const modal = document.getElementById('nav-guide-modal');
      if (modal) {
        const closeBtn = document.getElementById('btn-close-nav-guide');
        if (window.TransitUtils?.ModalFocusManager) {
          window.TransitUtils.ModalFocusManager.open(modal, {
            initialFocus: closeBtn,
            onClose: () => this.closeGuidedNavigation(),
            fallbackFocus: () => document.querySelector('.itinerary-card.active .btn-start-guided-nav, .btn-start-guided-nav')
          });
        } else {
          modal.classList.add('active');
        }
      }

      this.startGuideLiveServices?.(itin);
      this.saveActiveGuideTrip();
    },

    renderCurrentGuideStep(shouldPan = true) {
      if (!this.guideSteps || this.guideSteps.length === 0) return;
      const idx = this.currentGuideStepIdx;
      const total = this.guideSteps.length;
      const step = this.guideSteps[idx];

      const counterEl = document.getElementById('nav-guide-step-counter');
      const fillEl = document.getElementById('nav-guide-progress-fill');
      const bodyEl = document.getElementById('nav-guide-body');
      const prevBtn = document.getElementById('btn-nav-prev');
      const nextBtn = document.getElementById('btn-nav-next');

      if (counterEl) counterEl.textContent = this.t('plan.guideStepCounter', { cur: idx + 1, total });
      if (fillEl) fillEl.style.width = `${Math.round(((idx + 1) / total) * 100)}%`;

      if (bodyEl) {
        const disruptionHtml = this._guideDisruption ? `
          <div class="nav-guide-disruption" id="nav-guide-disruption" role="alert">
            <div class="nav-guide-disruption-text">
              <strong>${this.esc(this.t('plan.guideConnectionLostTitle'))}</strong>
              <span>${this.esc(this.t('plan.guideConnectionLostDesc'))}</span>
            </div>
            <div class="nav-guide-disruption-actions">
              ${this._guideDisruption.bestItinerary ? `
                <button type="button" class="btn-nav-reroute primary" data-guide-action="accept-reroute">
                  ${this.esc(this.t('plan.guideAcceptReroute'))}
                </button>
              ` : ''}
              <button type="button" class="btn-nav-reroute" data-guide-action="reroute-gps">
                ${this.esc(this.t('plan.guideRerouteFromGps'))}
              </button>
            </div>
          </div>
        ` : '';

        const alightBannerHtml = this._guideAlightingBanner ? `
          <div class="nav-guide-alight-banner" id="nav-guide-alight-banner" role="alert">
            <div class="nav-guide-alight-text">
              <strong>${this.esc(this.t('plan.guideAlightBannerTitle'))}</strong>
              <span>${this.esc(this.t('plan.guideAlightBannerBody', {
                stop: this._guideAlightingBanner.stopName,
                dist: this.fmtMeters(this._guideAlightingBanner.distMeters)
              }))}</span>
            </div>
            <button type="button" class="btn-nav-alight-dismiss" data-guide-action="dismiss-alight">
              ${this.esc(this.t('plan.guideAlightDismiss'))}
            </button>
          </div>
        ` : '';

        const alertRadius = typeof this._guideAlertRadiusM === 'number' ? this._guideAlertRadiusM : 350;
        const alertCtrlHtml = step.type === 'bus_ride' ? `
          <div class="nav-guide-alert-row">
            <label class="nav-guide-alert-label" for="nav-guide-alert-radius">${this.esc(this.t('plan.guideAlightRadiusLabel'))}</label>
            <select id="nav-guide-alert-radius" class="nav-guide-alert-select">
              <option value="200"${alertRadius === 200 ? ' selected' : ''}>${this.esc(this.t('plan.guideAlightRadiusOption', { m: 200 }))}</option>
              <option value="350"${alertRadius === 350 ? ' selected' : ''}>${this.esc(this.t('plan.guideAlightRadiusOption', { m: 350 }))}</option>
              <option value="500"${alertRadius === 500 ? ' selected' : ''}>${this.esc(this.t('plan.guideAlightRadiusOption', { m: 500 }))}</option>
              <option value="0"${alertRadius === 0 ? ' selected' : ''}>${this.esc(this.t('plan.guideAlightRadiusOff'))}</option>
            </select>
          </div>
        ` : '';

        const notices = Array.isArray(this.currentGuideItinerary?.notices) ? this.currentGuideItinerary.notices : [];
        const noticesHtml = notices.length > 0 ? `
          <div class="nav-guide-notices">
            ${notices.map(n => `
              <div class="nav-guide-notice-item">
                <span>${this.esc(n && typeof n === 'object' ? (n.title || '') : String(n || ''))}</span>
              </div>
            `).join('')}
          </div>
        ` : '';

        bodyEl.innerHTML = `
          ${disruptionHtml}
          ${alightBannerHtml}
          <div class="nav-step-card">
            <div class="nav-step-icon-bubble">${step.icon}</div>
            <div class="nav-step-content">
              <h2 class="nav-step-title">${this.esc(step.title)}</h2>
              <div class="nav-step-desc">${step.desc}</div>
              <div class="nav-step-details">${step.details}</div>
              <div class="nav-guide-live-dist" id="nav-guide-live-dist" hidden></div>
            </div>
          </div>
          ${alertCtrlHtml}
          ${noticesHtml}
        `;
      }

      this.updateGuideLiveBadge?.();
      this.updateGuideLiveDistanceDom?.();

      if (prevBtn) prevBtn.disabled = idx === 0;
      if (nextBtn) {
        const label = idx === total - 1 ? this.t('plan.guideFinish') : this.t('plan.guideNext');
        nextBtn.innerHTML = `<span>${this.esc(label)}</span>`;
      }
      if (shouldPan && step.coord && this.mapController?.map) {
        try {
          const reduceMotion = !!window.TransitUtils?.prefersReducedMotion?.();
          this.mapController.map.panTo([step.coord[0], step.coord[1]], reduceMotion ? { animate: false } : { animate: true, duration: 0.6 });
        } catch {}
      }
    },

    syncOpenGuideWithItinerary(updatedItin) {
      if (!updatedItin || !this.isGuideOpen?.()) return;
      this.currentGuideItinerary = updatedItin;
      this._guideDisruption = null;
      this.guideSteps = this.buildGuideSteps(updatedItin);
      if (this.guideSteps.length > 0) this.currentGuideStepIdx = Math.max(0, Math.min(this.currentGuideStepIdx, this.guideSteps.length - 1));
      this.saveActiveGuideTrip();
      this.renderCurrentGuideStep(false);
    },

    showGuideConnectionLost(itineraries = this.currentItineraries) {
      if (!this.isGuideOpen?.()) return;
      this._guideDisruption = { bestItinerary: Array.isArray(itineraries) && itineraries.length > 0 ? itineraries[0] : null };
      this.renderCurrentGuideStep(false);
    },

    acceptReroutedItinerary() {
      const nextItin = this._guideDisruption?.bestItinerary || this.currentItineraries[0];
      if (!nextItin) return;
      const idx = this.currentItineraries.indexOf(nextItin);
      this._guideDisruption = null;
      this._guideAlightingBanner = null;
      this._guideAlertedLegs = new Set();
      this._guideLiveDistMeters = null;
      this.resetGuideStepHysteresis?.();
      this.selectItinerary(idx >= 0 ? idx : 0, true);
      this.currentGuideItinerary = nextItin;
      this.guideSteps = this.buildGuideSteps(nextItin);
      this.currentGuideStepIdx = 0;
      this.startGuideVehicleStream?.(nextItin);
      this.saveActiveGuideTrip();
      this.renderCurrentGuideStep(true);
    },

    async rerouteFromCurrentGps() {
      const originEl = document.getElementById('page-planner-origin');
      if (!originEl) return;
      let coords = this._guideLastCoords;
      if (!coords && navigator?.geolocation?.getCurrentPosition) {
        coords = await new Promise((resolve) => {
          navigator.geolocation.getCurrentPosition(
            (pos) => resolve({ lat: pos.coords.latitude, lon: pos.coords.longitude }),
            () => resolve(null),
            { enableHighAccuracy: true, timeout: 8000, maximumAge: 10000 }
          );
        });
      }
      if (!coords || !Number.isFinite(Number(coords.lat)) || !Number.isFinite(Number(coords.lon))) {
        this._guideGpsStatus = 'error';
        this.updateGuideLiveBadge?.();
        return;
      }
      originEl.value = this.t('plan.guideCurrentLocation');
      originEl.dataset.lat = String(coords.lat);
      originEl.dataset.lon = String(coords.lon);
      delete originEl.dataset.stopId;
      delete originEl.dataset.direction;
      if (typeof this.runSearch === 'function') await this.runSearch(0);
      if (this.isGuideOpen?.() && this.currentItineraries.length > 0) {
        this._guideDisruption = { bestItinerary: this.currentItineraries[0] };
        this.acceptReroutedItinerary();
      }
    },

    nextGuideStep() {
      if (this.currentGuideStepIdx < this.guideSteps.length - 1) {
        this.currentGuideStepIdx++;
        this.resetGuideStepHysteresis?.();
        this._guideAlightingBanner = null;
        this._guideLiveDistMeters = null;
        this.saveActiveGuideTrip();
        this.renderCurrentGuideStep();
      } else {
        this.closeGuidedNavigation();
      }
    },

    prevGuideStep() {
      if (this.currentGuideStepIdx > 0) {
        this.currentGuideStepIdx--;
        this.resetGuideStepHysteresis?.();
        this._guideAlightingBanner = null;
        this._guideLiveDistMeters = null;
        this.saveActiveGuideTrip();
        this.renderCurrentGuideStep();
      }
    },

    closeGuidedNavigation() {
      this.teardownGuideLiveServices?.({ clearStorage: true });
      const modal = document.getElementById('nav-guide-modal');
      if (modal) {
        if (window.TransitUtils?.ModalFocusManager) window.TransitUtils.ModalFocusManager.close(modal);
        else modal.classList.remove('active');
      }
    },

    saveActiveGuideTrip() {
      const store = window.TransitStore;
      if (!store?.write || !this.currentGuideItinerary) return;
      store.write(GUIDE_STORE_KEY, [{
        id: 'active',
        savedAt: Date.now(),
        stepIndex: this.currentGuideStepIdx || 0,
        searchUrl: this.lastSearchUrl || null,
        originName: document.getElementById('page-planner-origin')?.value.trim() || this.lastOriginStop?.name || '',
        destName: document.getElementById('page-planner-dest')?.value.trim() || this.lastDestStop?.name || '',
        originStop: this.lastOriginStop || null,
        destStop: this.lastDestStop || null,
        alertRadiusM: typeof this._guideAlertRadiusM === 'number' ? this._guideAlertRadiusM : 350,
        alertedLegs: this._guideAlertedLegs instanceof Set ? [...this._guideAlertedLegs] : [],
        itinerary: this.currentGuideItinerary
      }], 1);
    },

    clearActiveGuideTrip() {
      this._savedGuideTrip = null;
      this.removeSavedTripBanner();
      window.TransitStore?.remove?.(GUIDE_STORE_KEY);
    },

    restoreSavedGuideTrip() {
      const store = window.TransitStore;
      if (!store?.read) return null;
      const entries = store.read(GUIDE_STORE_KEY, [], (e) => Boolean(e && typeof e.savedAt === 'number' && Array.isArray(e.itinerary?.legs) && e.itinerary.legs.length > 0), 1);
      if (!entries?.length) return null;
      const saved = entries[0];
      const ageMs = Date.now() - saved.savedAt;
      if (!Number.isFinite(ageMs) || ageMs < 0 || ageMs > GUIDE_TRIP_TTL_MS) {
        this.clearActiveGuideTrip();
        return null;
      }
      this._savedGuideTrip = saved;
      const originEl = document.getElementById('page-planner-origin');
      const destEl = document.getElementById('page-planner-dest');
      if (originEl && !originEl.value && saved.originName) originEl.value = saved.originName;
      if (destEl && !destEl.value && saved.destName) destEl.value = saved.destName;
      this.currentItineraries = [saved.itinerary];
      this.activeItineraryIndex = 0;
      this.lastSearchUrl = saved.searchUrl || null;
      this.lastOriginStop = saved.originStop || null;
      this.lastDestStop = saved.destStop || null;
      this.currentGuideItinerary = saved.itinerary;
      this.guideSteps = this.buildGuideSteps(saved.itinerary);
      this.currentGuideStepIdx = Math.max(0, Math.min(Number(saved.stepIndex) || 0, Math.max(0, this.guideSteps.length - 1)));
      if (typeof saved.alertRadiusM === 'number') this._guideAlertRadiusM = saved.alertRadiusM;
      this._guideAlertedLegs = new Set(Array.isArray(saved.alertedLegs) ? saved.alertedLegs : []);
      this.renderItineraries?.(this.currentItineraries, this.lastOriginStop, this.lastDestStop);
      this.selectItinerary?.(0, true);
      this.renderSavedTripBanner(saved);
      return saved;
    },

    renderSavedTripBanner(saved) {
      const resultsEl = document.getElementById('page-planner-results');
      if (!resultsEl || !saved) return;
      this.removeSavedTripBanner();
      const total = this.guideSteps?.length || 1;
      const cur = Math.min((Number(saved.stepIndex) || 0) + 1, total);
      const banner = document.createElement('div');
      banner.id = 'plan-resume-trip-banner';
      banner.className = 'plan-resume-trip-banner';
      banner.setAttribute('role', 'status');
      banner.innerHTML = `<div class="plan-resume-trip-text"><strong>${this.esc(this.t('plan.guideResumeTitle'))}</strong><span>${this.esc(this.t('plan.guideResumeDesc', { cur, total }))}</span></div><div class="plan-resume-trip-actions"><button type="button" class="btn-resume-trip primary" data-guide-action="resume-saved">${this.esc(this.t('plan.guideResumeBtn'))}</button><button type="button" class="btn-resume-trip" data-guide-action="dismiss-saved">${this.esc(this.t('plan.guideResumeDismiss'))}</button></div>`;
      if (typeof resultsEl.prepend === 'function') resultsEl.prepend(banner);
      else resultsEl.appendChild?.(banner);
    },

    removeSavedTripBanner() {
      const existing = document.getElementById('plan-resume-trip-banner');
      if (existing?.remove) existing.remove();
      else existing?.parentNode?.removeChild?.(existing);
    },

    resumeSavedGuideTrip() {
      const saved = this._savedGuideTrip;
      if (!saved?.itinerary) return;
      if (this.currentItineraries.length === 0) this.currentItineraries = [saved.itinerary];
      this.startGuidedNavigation(0, { stepIndex: saved.stepIndex || 0, alertedLegs: saved.alertedLegs || [], alertRadiusM: saved.alertRadiusM });
    },

    dismissSavedGuideTrip() { this.clearActiveGuideTrip(); }
  });
})();
