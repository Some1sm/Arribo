/**
 * planner-itinerary-render.js — HTML builders for planner itinerary cards and error views.
 */
import { TransitUtils } from '../../shared/utils.js';

export function buildResultErrorHtml(app, view) {
  if (view.kind === 'not_found') {
    const errorReason = view.serverMessage || app.t('plan.notFoundFallback');
    return `
      <div style="text-align:center; padding:2.5rem 1rem;">
        <div style="width:36px; height:36px; border-radius:50%; background:rgba(239,68,68,0.12); color:#ef4444; display:flex; align-items:center; justify-content:center; margin:0 auto 0.75rem auto; font-size:1.1rem; font-weight:800;">!</div>
        <div style="font-weight:700; color:var(--text-primary); font-size:1.05rem; margin-bottom:0.4rem;">${app.esc(app.t('plan.notFoundTitle'))}</div>
        <div style="font-size:0.85rem; color:var(--text-secondary); max-width:340px; margin:0 auto 0.75rem auto; line-height:1.4;">${app.esc(errorReason)}</div>
        <div style="font-size:0.78rem; color:var(--text-muted); line-height:1.4;">${app.esc(app.t('plan.notFoundHint'))}</div>
      </div>
    `;
  }

  if (view.kind === 'no_routes') {
    return `
      <div style="text-align:center; padding:2.5rem 1rem; color:var(--text-secondary);">
        <div style="width:36px; height:36px; border-radius:50%; background:rgba(148,163,184,0.12); color:var(--text-muted); display:flex; align-items:center; justify-content:center; margin:0 auto 0.75rem auto; font-size:1rem; font-weight:800;">?</div>
        <div style="font-weight:700; color:var(--text-primary); font-size:1.05rem; margin-bottom:0.4rem;">${app.esc(app.t('plan.noRoutesTitle'))}</div>
        <div style="font-size:0.85rem; max-width:340px; margin:0 auto; line-height:1.4;">${app.esc(view.serverMessage || app.t('plan.noRoutesFallback'))}</div>
      </div>
    `;
  }

  let errorTitle = app.t('plan.connectErrTitle');
  let errorDesc = app.t('plan.connectErrDesc');
  if (view.errKind === 'offline') {
    errorTitle = app.t('plan.offlineErrTitle');
    errorDesc = app.t('plan.offlineErrDesc');
  } else if (view.errKind === 'unavailable') {
    errorTitle = app.t('plan.serverUnavailableTitle');
    errorDesc = app.t('plan.serverUnavailableDesc');
  } else if (view.errKind === 'http' && view.httpStatus) {
    errorDesc = app.t('plan.httpError', { status: view.httpStatus });
  } else if (view.serverMessage) {
    errorDesc = view.serverMessage;
  }

  return `
    <div class="planner-error-card">
      <div class="planner-error-icon">!</div>
      <div class="planner-error-title planner-error-title--lg">${app.esc(errorTitle)}</div>
      <div class="planner-error-desc planner-error-desc--spaced">${app.esc(errorDesc)}</div>
      <button type="button" class="btn-primary plan-retry-btn" style="display:inline-flex; align-items:center; gap:6px; font-size:0.85rem; padding:0.45rem 1.1rem; cursor:pointer;">
        <span>${app.esc(app.t('plan.retryConn'))}</span>
      </button>
    </div>
  `;
}

export function buildItinerariesHtml(app, { itineraries, originVal, destVal, activeIndex, offline, statusLabel }) {
  return `
    <div style="display:flex; justify-content:space-between; align-items:center; gap:0.5rem; flex-wrap:wrap; margin-bottom:6px;">
      <span style="font-size:0.82rem; color:var(--text-muted); font-weight:700;">
        ${app.esc(app.t(itineraries.length === 1 ? 'plan.optionsOne' : 'plan.optionsMany', { n: itineraries.length }))}
      </span>
      <span style="font-size:0.72rem; color:var(--text-muted); display:inline-flex; align-items:center; gap:4px;">
        <span class="planner-live-dot${offline ? ' is-offline' : ''}" data-planner-status-dot></span>
        <span data-planner-status-label>${app.esc(statusLabel)}</span>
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
        ? app.fmtDepartureTime(firstLeg.departureTime)
        : (Number.isFinite(waitMin) ? `${waitMin} min` : app.t('plan.theoretical'));
      const waitBadge = isRealTime
        ? `<span class="planner-status-badge planner-wait-badge is-live">
             <span class="planner-live-dot"></span>
             ${app.esc(Number.isFinite(waitMin) ? app.t('plan.rtInMins', { n: waitMin }) : app.t('plan.rtLabel'))}
           </span>`
        : `<span class="planner-status-badge planner-wait-badge is-scheduled">
             ${app.esc(app.t('plan.officialSched', { val: schedVal }))}
           </span>`;

      const tagText = isDirect
        ? app.t('plan.directRoute')
        : (transferCount === 1 ? app.t('plan.oneTransfer') : app.t('plan.nTransfers', { n: transferCount }));

      const hasApproxWalk = ['walkToFirstStop', 'transferWalk', 'walkFromLastStop'].some(key => it[key]?.approximate);
      const walkTimingLine = `${hasApproxWalk ? app.t('plan.approxWalkPrefix') : ''}${it.timingSource === 'heuristic' ? app.t('plan.timingHeuristic') : app.t('plan.timingAvailable')}`;
      const timelineLine = app.t('plan.timelineSummary', {
        time: app.fmtClock(it.arrivalAt),
        walk: it.walkingMinutes || 0,
        wait: it.waitMinutes || 0,
        ride: Math.ceil(it.rideMinutes || 0)
      });

      const originWalkName = (it.walkToFirstStop?.fromName && !/^\d+$/.test(it.walkToFirstStop.fromName.trim()))
        ? it.walkToFirstStop.fromName
        : (originVal || app.t('plan.originFallback'));
      const destWalkName = (it.walkFromLastStop?.toName && !/^\d+$/.test(it.walkFromLastStop.toName.trim()))
        ? it.walkFromLastStop.toName
        : (destVal || app.t('plan.destFallback'));

      const isActive = idx === activeIndex;
      return `
        <div class="planner-itinerary-card ${isActive ? 'plan-itinerary-active' : ''}" data-itinerary-index="${idx}">
          <button type="button" class="planner-itinerary-select-btn" data-itinerary-index="${idx}" aria-pressed="${isActive ? 'true' : 'false'}">
            <span class="planner-card-header">
              <span class="planner-total-duration" style="display:flex; align-items:center; gap:8px; flex-wrap:wrap;">
                <span>~${it.totalDurationMins} min</span>
                ${waitBadge}
              </span>
              <span class="${isDirect ? 'planner-tag-direct' : 'planner-tag-transfer'}">
                ${app.esc(tagText)}
              </span>
            </span>
          </button>

          <p class="journey-timeline">${app.esc(timelineLine)}</p>
          <p>${app.esc(walkTimingLine)}</p>
          <div class="planner-legs-flow">
            ${it.walkToFirstStop && it.walkToFirstStop.distanceMeters > 15 ? `
              <div style="display:flex; align-items:center; gap:8px; padding:4px 0 6px 0; color:var(--text-secondary); font-size:0.83rem; border-bottom:1px dashed var(--border-subtle); margin-bottom:6px;">
                <span style="font-size:0.75rem; color:var(--text-muted); font-weight:700;">${app.esc(app.t('plan.walkBadge'))}</span>
                <div>
                  <span>${app.t('plan.walkFrom', { name: `<strong>${app.esc(originWalkName)}</strong>` })}</span>
                  <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${app.esc(app.t(it.walkToFirstStop.approximate ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkToFirstStop.walkingMinutes, dist: app.fmtMeters(it.walkToFirstStop.distanceMeters) }))}</span>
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
                    <span style="font-size:0.75rem; color:var(--text-muted); font-weight:700;">${app.esc(app.t('plan.transferBadge'))}</span>
                    <span>${app.t(it.transferWalk.approximate ? 'plan.transferWalkToApprox' : 'plan.transferWalkTo', { stop: `<strong>${app.esc(leg.fromStop.name)}</strong>`, min: it.transferWalk.walkingMinutes, dist: app.esc(app.fmtMeters(it.transferWalk.distanceMeters)) })}</span>
                  </div>
                ` : ''}
                <div class="planner-leg-item">
                  <div>
                    <div style="display:flex; align-items:center; justify-content:space-between; gap:6px; margin-bottom:3px;">
                      <div style="display:flex; align-items:center; gap:6px;">
                        <span class="planner-leg-badge" style="background:${TransitUtils.safeCssColor(leg.lineColor)};">
                          ${app.esc(leg.lineCode)}
                        </span>
                        <span style="font-size:0.85rem; font-weight:700; color:var(--text-primary);">
                          ${destText ? app.esc(app.t('plan.towards', { dest: destText })) : ''}
                        </span>
                      </div>
                      ${leg.departureTime && leg.departureTime !== 'En breu' ? `
                        <span class="planner-status-badge ${leg.isRealTime ? 'is-live' : 'is-scheduled'}">
                          ${app.esc(leg.departureTime)}${app.esc(leg.isRealTime ? app.t('plan.legLive') : app.t('plan.legTimetable'))}
                        </span>
                      ` : ''}
                    </div>
                    <div style="font-size:0.82rem; color:var(--text-secondary); margin-top:3px;">
                      ${app.t('plan.boardAt', { stop: `<strong>${app.esc(leg.fromStop.name)}</strong>` })}
                    </div>
                    <div style="font-size:0.82rem; color:var(--text-secondary);">
                      ${app.t(stopsN === 1 ? 'plan.alightAtOne' : 'plan.alightAtMany', { stop: `<strong>${app.esc(leg.toStop.name)}</strong>`, n: stopsN, min: rideMin })}
                    </div>
                  </div>
                </div>
              `;
            }).join('')}

            ${it.walkFromLastStop && it.walkFromLastStop.distanceMeters > 15 ? `
              <div style="display:flex; align-items:center; gap:8px; padding:6px 0 2px 0; color:var(--text-secondary); font-size:0.83rem; border-top:1px dashed var(--border-subtle); margin-top:6px;">
                <span style="font-size:0.75rem; color:var(--text-muted); font-weight:700;">${app.esc(app.t('plan.walkBadge'))}</span>
                <div>
                  <span>${app.t('plan.walkTo', { name: `<strong>${app.esc(destWalkName)}</strong>` })}</span>
                  <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${app.esc(app.t(it.walkFromLastStop.approximate ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkFromLastStop.walkingMinutes, dist: app.fmtMeters(it.walkFromLastStop.distanceMeters) }))}</span>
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
                    <strong class="planner-service-notice-title">${app.esc(app.t('plan.serviceNotice'))}</strong>
                    <span style="font-size:0.75rem; line-height:1.3;">
                      <a href="${app.safeUrl(notice.url || 'https://mataro.avanzagrupo.com/ca/avisos')}" target="_blank" rel="noopener noreferrer" style="color:inherit; text-decoration:underline; font-weight:600;">
                        ${app.esc(notice.title)}
                      </a>
                    </span>
                  </div>
                </div>
              `).join('')}
            </div>
          ` : ''}

          <div class="planner-eco-strip">
            <span>${app.t('plan.co2Savings', { amount: `<strong>${app.esc(app.fmtCo2(it))}</strong>` })}</span>
            <span style="color:var(--text-muted); font-size:0.7rem; margin-left:auto;">${app.esc(app.t('plan.busDistance', { km: app.fmtKm(it.transitDistanceKm || 3.5) }))}</span>
          </div>

          ${app.fareHtml(it)}

          <div style="display:flex; justify-content:space-between; align-items:center; margin-top:0.75rem; border-top:1px solid var(--border-subtle); padding-top:0.6rem; gap:8px;">
            <button type="button" class="btn-start-guided-nav" data-itinerary-index="${idx}" title="${app.esc(app.t('plan.startTripTitle'))}">
              <span>${app.esc(app.t('plan.startTrip'))}</span>
            </button>
            <span class="planner-itinerary-status-hint" style="font-size:0.73rem; color:var(--text-muted); font-weight:600; text-align:right;">
              ${app.esc(idx === activeIndex ? app.t('plan.showingOnMap') : app.t('plan.clickToView'))}
            </span>
          </div>
        </div>
      `;
    }).join('')}
  `;
}
