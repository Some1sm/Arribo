/**
 * planner-guide.js — step-by-step guided navigation sheet.
 */

(() => {
  'use strict';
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

      const liveUrl = typeof this.buildLiveTrackerUrl === 'function' ? this.buildLiveTrackerUrl(leg) : '';
      const liveTitle = this.t('plan.trackLiveTitle', { line: leg.lineCode || leg.lineId || '', stop: leg.fromStop?.name || '' });

      steps.push({
        type: 'bus_board',
        title: this.esc(this.t('plan.guideBoardTitle', { line: leg.lineCode })),
        icon: '•',
        lineColor: safeColor,
        lineCode: leg.lineCode,
        liveUrl,
        liveTitle,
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
        title: this.t(stopsN === 1 ? 'plan.guideRideTitleOne' : 'plan.guideRideTitleMany', { n: stopsN }),
        icon: '•',
        desc: this.esc(this.t(stopsN === 1 ? 'plan.guideRideDescOne' : 'plan.guideRideDescMany', { n: stopsN, min: rideMin })),
        details: this.t('plan.guideAlightPrep', { stop: `<strong>${this.esc(leg.toStop.name)}</strong>` }),
        coord: [leg.toStop.lat, leg.toStop.lon]
      });

      if (!isLastLeg && itin.transferWalk && itin.transferWalk.distanceMeters > 10) {
        steps.push({
          type: 'transfer_walk',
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

  startGuidedNavigation(index) {
    const itin = this.currentItineraries[index];
    if (!itin) return;

    this.selectItinerary(index, true);
    this.currentGuideItinerary = itin;
    this.currentGuideStepIdx = 0;
    this.guideSteps = this.buildGuideSteps(itin);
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
      bodyEl.innerHTML = `
        <div class="nav-step-card">
          <div class="nav-step-icon-bubble">${step.icon}</div>
          <div class="nav-step-content">
            <h2 class="nav-step-title">${this.esc(step.title)}</h2>
            <div class="nav-step-desc">${step.desc}</div>
            <div class="nav-step-details">${step.details}</div>
            ${step.liveUrl ? `
              <div class="nav-step-actions">
                <a href="${this.safeUrl(step.liveUrl)}" class="planner-leg-live-link nav-step-live-link" data-planner-live-link title="${this.esc(step.liveTitle || '')}">${this.esc(this.t('plan.trackLive'))} ↗</a>
              </div>
            ` : ''}
          </div>
        </div>
      `;
    }

    if (prevBtn) {
      prevBtn.disabled = idx === 0;
    }

    if (nextBtn) {
      const label = idx === total - 1 ? this.t('plan.guideFinish') : this.t('plan.guideNext');
      nextBtn.innerHTML = `<span>${this.esc(label)}</span>`;
    }

    // Pan map to step position if available
    if (shouldPan && step.coord && this.mapController && this.mapController.map) {
      try {
        const reduceMotion = !!window.TransitUtils?.prefersReducedMotion?.();
        this.mapController.map.panTo([step.coord[0], step.coord[1]], reduceMotion ? { animate: false } : { animate: true, duration: 0.6 });
      } catch {}
    }
  },

  nextGuideStep() {
    if (this.currentGuideStepIdx < this.guideSteps.length - 1) {
      this.currentGuideStepIdx++;
      this.renderCurrentGuideStep();
    } else {
      this.closeGuidedNavigation();
    }
  },

  prevGuideStep() {
    if (this.currentGuideStepIdx > 0) {
      this.currentGuideStepIdx--;
      this.renderCurrentGuideStep();
    }
  },

  closeGuidedNavigation() {
    const modal = document.getElementById('nav-guide-modal');
    if (modal) {
      if (window.TransitUtils?.ModalFocusManager) {
        window.TransitUtils.ModalFocusManager.close(modal);
      } else {
        modal.classList.remove('active');
      }
    }
  }
  });
})();
