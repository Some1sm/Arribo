/**
 * planner-guide.js — step-by-step guided navigation sheet controller.
 */
import { TransitUtils } from '../../shared/utils.js';

export class PlannerGuideController {
  constructor({ app, store }) {
    this.app = app;
    this.store = store;
  }

  buildGuideSteps(itin) {
    const app = this.app;
    const originVal = document.getElementById('page-planner-origin')?.value.trim() || app.t('plan.originFallback');
    const destVal = document.getElementById('page-planner-dest')?.value.trim() || app.t('plan.destFallback');

    const steps = [];
    if (itin.walkToFirstStop && itin.walkToFirstStop.distanceMeters > 15) {
      const distStr = app.fmtMeters(itin.walkToFirstStop.distanceMeters);
      steps.push({
        type: 'walk',
        title: app.t('plan.guideWalkFirstTitle'),
        icon: '•',
        desc: app.t('plan.guideWalkFirstDesc', {
          from: `<strong>${app.esc(itin.walkToFirstStop.fromName || originVal)}</strong>`,
          stop: `<strong>${app.esc(itin.legs[0].fromStop.name)}</strong>`
        }),
        details: app.esc(app.t(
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
      const safeColor = TransitUtils.safeCssColor(leg.lineColor);
      const badgeHtml = `<span class="planner-leg-badge" style="background:${safeColor}; display:inline-block; padding:1px 6px; border-radius:4px; font-weight:700; color:#fff;">${app.esc(leg.lineCode)}</span>`;

      steps.push({
        type: 'bus_board',
        title: app.esc(app.t('plan.guideBoardTitle', { line: leg.lineCode })),
        icon: '•',
        lineColor: safeColor,
        lineCode: leg.lineCode,
        desc: app.t('plan.guideBoardDesc', {
          badge: badgeHtml,
          stop: `<strong>${app.esc(leg.fromStop.name)}</strong>`,
          dest: `<strong>${app.esc(destName)}</strong>`
        }),
        details: app.esc(app.t('plan.guideDeparture', {
          time: app.fmtDepartureTime(leg.departureTime),
          source: leg.isRealTime ? app.t('plan.guideSourceRt') : app.t('plan.guideSourceOfficial')
        })),
        coord: [leg.fromStop.lat, leg.fromStop.lon]
      });

      steps.push({
        type: 'bus_ride',
        title: app.t(stopsN === 1 ? 'plan.guideRideTitleOne' : 'plan.guideRideTitleMany', { n: stopsN }),
        icon: '•',
        desc: app.esc(app.t(stopsN === 1 ? 'plan.guideRideDescOne' : 'plan.guideRideDescMany', { n: stopsN, min: rideMin })),
        details: app.t('plan.guideAlightPrep', { stop: `<strong>${app.esc(leg.toStop.name)}</strong>` }),
        coord: [leg.toStop.lat, leg.toStop.lon]
      });

      if (!isLastLeg && itin.transferWalk && itin.transferWalk.distanceMeters > 10) {
        steps.push({
          type: 'transfer_walk',
          title: app.t('plan.guideTransferTitle'),
          icon: '•',
          desc: app.t(itin.transferWalk.approximate ? 'plan.guideTransferDescApprox' : 'plan.guideTransferDesc', {
            dist: app.esc(app.fmtMeters(itin.transferWalk.distanceMeters)),
            min: itin.transferWalk.walkingMinutes,
            from: `<strong>${app.esc(leg.toStop.name)}</strong>`,
            to: `<strong>${app.esc(itin.legs[lIdx + 1].fromStop.name)}</strong>`
          }),
          details: app.esc(app.t('plan.guideTransferDetails', { line: itin.legs[lIdx + 1].lineCode })),
          coord: itin.transferWalk.to
        });
      }
    });

    if (itin.walkFromLastStop && itin.walkFromLastStop.distanceMeters > 15) {
      steps.push({
        type: 'walk_dest',
        title: app.t('plan.guideDestTitle'),
        icon: '•',
        desc: app.t(itin.walkFromLastStop.approximate ? 'plan.guideDestDescApprox' : 'plan.guideDestDesc', {
          dist: app.esc(app.fmtMeters(itin.walkFromLastStop.distanceMeters)),
          min: itin.walkFromLastStop.walkingMinutes,
          from: `<strong>${app.esc(itin.walkFromLastStop.fromName)}</strong>`,
          to: `<strong>${app.esc(itin.walkFromLastStop.toName || destVal)}</strong>`
        }),
        details: app.esc(app.t('plan.guideDestDetails')),
        coord: itin.walkFromLastStop.to
      });
    }

    return steps;
  }

  startGuidedNavigation(index) {
    const itin = this.store.get('currentItineraries')[index];
    if (!itin) return;

    this.app.selectItinerary(index, true);
    this.store.patch({
      currentGuideItinerary: itin,
      currentGuideStepIdx: 0,
      guideSteps: this.buildGuideSteps(itin)
    });
    this.renderCurrentGuideStep(true);
    const modal = document.getElementById('nav-guide-modal');
    if (modal) {
      const closeBtn = document.getElementById('btn-close-nav-guide');
      if (TransitUtils?.ModalFocusManager) {
        TransitUtils.ModalFocusManager.open(modal, {
          initialFocus: closeBtn,
          onClose: () => this.closeGuidedNavigation(),
          fallbackFocus: () => document.querySelector('.itinerary-card.active .btn-start-guided-nav, .btn-start-guided-nav')
        });
      } else {
        modal.classList.add('active');
      }
    }
  }

  renderCurrentGuideStep(shouldPan = true) {
    const guideSteps = this.store.get('guideSteps');
    if (!guideSteps || guideSteps.length === 0) return;
    const idx = this.store.get('currentGuideStepIdx');
    const total = guideSteps.length;
    const step = guideSteps[idx];
    const app = this.app;

    const counterEl = document.getElementById('nav-guide-step-counter');
    const fillEl = document.getElementById('nav-guide-progress-fill');
    const bodyEl = document.getElementById('nav-guide-body');
    const prevBtn = document.getElementById('btn-nav-prev');
    const nextBtn = document.getElementById('btn-nav-next');

    if (counterEl) counterEl.textContent = app.t('plan.guideStepCounter', { cur: idx + 1, total });
    if (fillEl) fillEl.style.width = `${Math.round(((idx + 1) / total) * 100)}%`;

    if (bodyEl) {
      bodyEl.innerHTML = `
        <div class="nav-step-card">
          <div class="nav-step-icon-bubble">${step.icon}</div>
          <div class="nav-step-content">
            <h2 class="nav-step-title">${app.esc(step.title)}</h2>
            <div class="nav-step-desc">${step.desc}</div>
            <div class="nav-step-details">${step.details}</div>
          </div>
        </div>
      `;
    }

    if (prevBtn) {
      prevBtn.disabled = idx === 0;
    }

    if (nextBtn) {
      const label = idx === total - 1 ? app.t('plan.guideFinish') : app.t('plan.guideNext');
      nextBtn.innerHTML = `<span>${app.esc(label)}</span>`;
    }

    const mapController = this.store.get('mapController');
    if (shouldPan && step.coord && mapController && mapController.map) {
      try {
        const reduceMotion = !!TransitUtils?.prefersReducedMotion?.();
        mapController.map.panTo([step.coord[0], step.coord[1]], reduceMotion ? { animate: false } : { animate: true, duration: 0.6 });
      } catch {}
    }
  }

  nextGuideStep() {
    const idx = this.store.get('currentGuideStepIdx');
    const guideSteps = this.store.get('guideSteps');
    if (idx < guideSteps.length - 1) {
      this.store.set('currentGuideStepIdx', idx + 1);
      this.renderCurrentGuideStep();
    } else {
      this.closeGuidedNavigation();
    }
  }

  prevGuideStep() {
    const idx = this.store.get('currentGuideStepIdx');
    if (idx > 0) {
      this.store.set('currentGuideStepIdx', idx - 1);
      this.renderCurrentGuideStep();
    }
  }

  closeGuidedNavigation() {
    const modal = document.getElementById('nav-guide-modal');
    if (modal) {
      if (TransitUtils?.ModalFocusManager) {
        TransitUtils.ModalFocusManager.close(modal);
      } else {
        modal.classList.remove('active');
      }
    }
  }
}
