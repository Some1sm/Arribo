import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export function renderPlannerResults(itineraries, originStop, destStop) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const container = document.getElementById('planner-results-container');
  if (!container) return;

  this._lastPlannedItineraries = itineraries;
  this._lastPlannerOrigin = originStop;
  this._lastPlannerDest = destStop;

  if (!Array.isArray(itineraries) || itineraries.length === 0) {
    container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('plannerModal.noCombo'))}</div>`;
    return;
  }

  const origName = originStop ? originStop.name : '';
  const destName = destStop ? destStop.name : '';

  container.innerHTML = `
    <div style="display:flex; justify-content:space-between; align-items:center; margin-bottom:10px; padding:0 4px;">
      <span style="font-size:0.8rem; font-weight:700; color:var(--text-muted);">${this.esc(t(itineraries.length === 1 ? 'plannerModal.optionOne' : 'plannerModal.optionMany', { n: itineraries.length }))}</span>
      <a href="/plan?from=${encodeURIComponent(origName)}&to=${encodeURIComponent(destName)}" target="_blank" rel="noopener noreferrer" class="maps-link" style="font-size:0.75rem; text-decoration:none; display:inline-flex; align-items:center; gap:4px;" title="${this.esc(t('plannerModal.fullPageTitle'))}">
        <span>${this.esc(t('plannerModal.fullPage'))}</span>
      </a>
    </div>
  ` + itineraries.map((it, idx) => {
    const isDirect = it.type === 'direct';
    const legs = Array.isArray(it.legs) ? it.legs : [];
    const firstLeg = legs[0];
    const waitMin = Number.isFinite(firstLeg?.nextDepartureMins)
      ? firstLeg.nextDepartureMins
      : (Number.isFinite(it.nextDepartureMinutes)
          ? it.nextDepartureMinutes
          : (Number.isFinite(it.nextDepartureMins) ? it.nextDepartureMins : null));
    const waitText = Number.isFinite(waitMin) ? t('plannerModal.leavesIn', { min: waitMin }) : '';
    const isWalkApprox = (w) => Boolean(w && (w.isApproximate || w.approximate || w.geometrySource === 'approximate'));

    return `
      <div class="planner-itinerary-card" data-itinerary-idx="${idx}">
        <button type="button" class="planner-itinerary-select-btn" data-itinerary-idx="${idx}" title="${this.esc(t('plannerModal.cardTitle'))}">
          <span class="planner-card-header">
            <span class="planner-total-duration">
              <span>⏱️ ~${it.totalDurationMins} min</span>
              <span style="font-size:0.85rem; font-weight:600; color:var(--text-secondary);">${this.esc(waitText)}</span>
            </span>
            <span class="${isDirect ? 'planner-tag-direct' : 'planner-tag-transfer'}">
              ${this.esc(isDirect ? t('plannerModal.directRoute') : t('plannerModal.oneTransfer'))}
            </span>
          </span>
        </button>

        <div class="planner-legs-flow">
          ${it.walkToFirstStop && it.walkToFirstStop.distanceMeters > 15 ? `
            <div style="display:flex; align-items:center; gap:8px; padding:3px 0 5px 0; color:var(--text-secondary); font-size:0.8rem; border-bottom:1px dashed var(--border-subtle); margin-bottom:5px;">
              <span style="font-size:1rem; line-height:1;">🚶</span>
              <div>
                <span>${this.esc(t('plan.walkFrom', { name: (it.walkToFirstStop.fromName && !/^\d+$/.test(it.walkToFirstStop.fromName.trim())) ? it.walkToFirstStop.fromName : (origName || t('plan.originFallback')) }))}</span>
                <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${this.esc(t(isWalkApprox(it.walkToFirstStop) ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkToFirstStop.walkingMinutes, dist: `${it.walkToFirstStop.distanceMeters} m` }))}</span>
              </div>
            </div>
          ` : ''}

          ${legs.map((leg, lIdx) => {
            const destText = leg.destination || (leg.toStop && leg.toStop.name) || '';
            const stopsN = leg.stopCount || leg.stopsCount || 0;
            const legMins = Math.round(leg.travelTimeMins || leg.durationMinutes || 0);
            return `
            ${lIdx > 0 && it.transferWalk && it.transferWalk.distanceMeters > 15 ? `
              <div style="display:flex; align-items:center; gap:8px; padding:3px 0 5px 0; color:var(--text-muted); font-size:0.78rem; margin-bottom:4px;">
                <span>🔄🚶</span>
                <span>${this.esc(t(isWalkApprox(it.transferWalk) ? 'plan.transferWalkToApprox' : 'plan.transferWalkTo', { stop: leg.fromStop.name, min: it.transferWalk.walkingMinutes, dist: `${it.transferWalk.distanceMeters} m` }))}</span>
              </div>
            ` : ''}
            <div class="planner-leg-item">
              <div>
                <div style="display:flex; align-items:center; justify-content:space-between; gap:6px; margin-bottom:2px;">
                  <div style="display:flex; align-items:center; gap:6px;">
                    <span class="planner-leg-badge" style="background:${TransitUtils.safeCssColor(leg.lineColor, '#009485')};">
                      ${this.esc(leg.lineCode)}
                    </span>
                    <span style="font-size:0.82rem; font-weight:700; color:var(--text-primary);">
                      ${destText ? this.esc(t('plan.towards', { dest: destText })) : ''}
                    </span>
                  </div>
                  ${leg.departureTime && leg.departureTime !== 'En breu' ? `
                    <span class="planner-status-badge ${leg.isRealTime ? 'is-live' : 'is-scheduled'}">
                      🕐 ${this.esc(leg.departureTime)}${this.esc(leg.isRealTime ? t('plan.legLive') : t('plan.legTimetable'))}
                    </span>
                  ` : ''}
                </div>
                <div style="font-size:0.82rem; color:var(--text-secondary); margin-top:2px;">
                  🟢 ${this.esc(t('plan.boardAt', { stop: leg.fromStop.name }))}
                </div>
                <div style="font-size:0.82rem; color:var(--text-secondary);">
                  ${lIdx === it.legs.length - 1 ? '🏁' : '🔄'} ${this.esc(t(stopsN === 1 ? 'plan.alightAtOne' : 'plan.alightAtMany', { stop: leg.toStop.name, n: stopsN, min: legMins }))}
                </div>
              </div>
            </div>
          `;
          }).join('')}

          ${it.walkFromLastStop && it.walkFromLastStop.distanceMeters > 15 ? `
            <div style="display:flex; align-items:center; gap:8px; padding:5px 0 2px 0; color:var(--text-secondary); font-size:0.8rem; border-top:1px dashed var(--border-subtle); margin-top:5px;">
              <span style="font-size:1rem; line-height:1;">🚶</span>
              <div>
                <span>${this.esc(t('plan.walkTo', { name: (it.walkFromLastStop.toName && !/^\d+$/.test(it.walkFromLastStop.toName.trim())) ? it.walkFromLastStop.toName : (destName || t('plan.destFallback')) }))}</span>
                <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${this.esc(t(isWalkApprox(it.walkFromLastStop) ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkFromLastStop.walkingMinutes, dist: `${it.walkFromLastStop.distanceMeters} m` }))}</span>
              </div>
            </div>
          ` : ''}
        </div>

        <div style="display:flex; justify-content:space-between; align-items:center; margin-top:0.75rem; border-top:1px solid var(--border-subtle); padding-top:0.6rem;">
          <span style="font-size:0.75rem; color:var(--text-muted); font-weight:600;">${this.esc(t('plannerModal.clickMap'))}</span>
          <button type="button" class="btn-primary btn-view-itinerary-map" data-itinerary-idx="${idx}" style="padding:0.35rem 0.8rem; font-size:0.82rem;">
            <span>${this.esc(t('plannerModal.viewMapBtn'))}</span>
          </button>
        </div>
      </div>
    `;
  }).join('');

  container.querySelectorAll('.planner-itinerary-card').forEach(card => {
    card.addEventListener('click', () => {
      const idx = parseInt(card.getAttribute('data-itinerary-idx'), 10);
      const orig = this._lastPlannerOrigin ? this._lastPlannerOrigin.name : (document.getElementById('planner-origin-input')?.value || '');
      const dest = this._lastPlannerDest ? this._lastPlannerDest.name : (document.getElementById('planner-dest-input')?.value || '');
      window.location.href = `/plan?from=${encodeURIComponent(orig)}&to=${encodeURIComponent(dest)}&itin=${idx}`;
    });
  });
}
