/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  renderTelemetryCockpit(lineData, targetData = null) {
    this._lastCockpitLineData = lineData;
    this._lastCockpitTargetData = targetData;
    const buses = lineData.activeBuses || [];
    const bar = document.getElementById('telemetry-vehicles-bar');
    const chipsContainer = document.getElementById('telemetry-vehicles-chips');

    if (buses.length > 0) {
      if (bar) bar.style.display = 'flex';

      const activeBus = buses.find(b => String(b.tripId || b.vehicleId) === String(this.selectedVehicleId)) || buses[0];
      this.selectedVehicleId = activeBus.tripId || activeBus.vehicleId;

      if (chipsContainer) {
        chipsContainer.innerHTML = buses.map((b, idx) => {
          const isSelected = String(b.tripId || b.vehicleId) === String(this.selectedVehicleId);
          const isGhost = Boolean(b.isGhostVehicle || (b.vehicleId && String(b.vehicleId).startsWith('EST_')) || b.isTheoretical);
          const label = isGhost ? window.TransitUtils.t('veh.chipTimetableOnly', { time: b.departureTime || window.TransitUtils.t('veh.chipTimetable') }) : (b.vehicleId ? `Bus #${b.vehicleId}` : `Bus ${idx + 1}`);
          const isParked = b.isTerminalLayover;
          const chipClass = `telemetry-bus-chip ${isSelected ? 'active' : ''} ${isGhost ? 'ghost-chip' : ''}`;
          return `
            <button type="button" class="${chipClass}" data-bus-trip="${this.esc(b.tripId || b.vehicleId)}">
              <span>${isGhost ? '⚡' : (isParked ? '🅿️' : '🚌')}</span>
              <span>${this.esc(label)}</span>
              <span class="telemetry-chip-dest">(${this.esc(b.toStop || b.destination || window.TransitUtils.t('veh.chipOnLine'))})</span>
            </button>
          `;
        }).join('');

        if (!chipsContainer._hasChipDelegation) {
          chipsContainer._hasChipDelegation = true;
          chipsContainer.addEventListener('click', (e) => {
            const btn = e.target.closest('.telemetry-bus-chip');
            if (!btn) return;
            e.preventDefault();
            this.selectedVehicleId = btn.getAttribute('data-bus-trip');
            if (this._lastCockpitLineData) {
              this.renderTelemetryCockpit(this._lastCockpitLineData, this._lastCockpitTargetData);
            }
            this.mapController?.highlightBus(this.selectedVehicleId, true);
          });
        }
      }

      this.renderTelemetryFields(activeBus, lineData, targetData);
    } else {
      if (bar) bar.style.display = 'none';
      this.renderTelemetryFields(null, lineData, targetData);
    }
  },

  setTelemetryExpanded(open) {
    const toggle = document.getElementById('telemetry-toggle');
    const body = document.getElementById('telemetry-body');
    const card = document.getElementById('telemetry-card');
    const label = document.getElementById('telemetry-toggle-label');
    if (toggle) toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (body) body.hidden = !open;
    if (card) card.classList.toggle('is-collapsed', !open);
    if (label) label.textContent = open ? window.TransitUtils.t('veh.hideDetails') : window.TransitUtils.t('veh.showDetails');
  },

  renderTelemetryFields(b, lineData, targetData = null) {
    const coordsEl = document.getElementById('telemetry-coords');
    const bearingEl = document.getElementById('telemetry-bearing');
    const speedEl = document.getElementById('telemetry-speed');
    const segmentEl = document.getElementById('telemetry-segment');
    const etaNextEl = document.getElementById('telemetry-eta-next');
    const tripStartEl = document.getElementById('telemetry-trip-start');
    const progressFill = document.getElementById('telemetry-progress-bar');
    const progressText = document.getElementById('telemetry-progress-text');
    const statusBadge = document.getElementById('telemetry-status-badge');
    const radarDot = document.getElementById('telemetry-radar-dot');
    const ghostNoticeEl = document.getElementById('telemetry-ghost-notice');

    const isGhostBus = Boolean(b && (b.isGhostVehicle || (b.vehicleId && String(b.vehicleId).startsWith('EST_')) || b.isTheoretical));

    if (ghostNoticeEl) {
      ghostNoticeEl.style.display = isGhostBus ? 'flex' : 'none';
    }

    if (!b) {
      const nextTime = targetData?.nextBus?.departureTime || lineData?.serviceStatus?.firstServiceTomorrow || '06:45';
      const targetName = targetData?.targetStop?.name || window.TransitUtils.t('stop.fallbackName');
      if (coordsEl) coordsEl.textContent = window.TransitUtils.t('veh.noBuses');
      if (bearingEl) bearingEl.textContent = '--';
      if (speedEl) speedEl.textContent = window.TransitUtils.t('veh.stopped');
      if (segmentEl) segmentEl.textContent = window.TransitUtils.t('veh.outOfHours');
      if (etaNextEl) etaNextEl.textContent = window.TransitUtils.t('veh.passAt', { name: targetName, time: nextTime });
      if (tripStartEl) { tripStartEl.textContent = '--'; tripStartEl.removeAttribute('title'); }
      if (progressFill) progressFill.style.width = '0%';
      if (progressText) progressText.textContent = '0%';
      if (statusBadge) { 
        statusBadge.textContent = window.TransitUtils.t('veh.night'); 
        statusBadge.className = 'telemetry-status-badge night'; 
      }
      if (radarDot) radarDot.className = 'telemetry-live-radar night';
      return;
    }

    const isGhost = isGhostBus;
    const isEst = Boolean(b.isEstimated);

    if (coordsEl) coordsEl.textContent = isGhost
      ? window.TransitUtils.t('veh.theoPos', { lat: `${b.lat.toFixed(5)}°`, lon: `${b.lon.toFixed(5)}°` })
      : (b.coordinatesFormatted || `${b.lat.toFixed(5)}° N, ${b.lon.toFixed(5)}° E`);
    if (bearingEl) bearingEl.textContent = `${b.compass?.label || 'N/A'} (${b.bearing || 0}°)`;
    // Speed honesty: only show a km/h figure for a real finite measurement;
    // synthetic/estimated vehicles or a missing speed read as unknown, never a
    // fabricated number. Source-side fabrication (mataroSiriClient.js:319) is
    // fixed separately.
    const cockpitHasSpeed = b.speedKmh !== undefined && b.speedKmh !== null && Number.isFinite(Number(b.speedKmh));
    if (speedEl) speedEl.textContent = (isGhost || (isEst && !cockpitHasSpeed))
      ? window.TransitUtils.t('veh.speedEst')
      : (cockpitHasSpeed ? `${Math.round(Number(b.speedKmh))} km/h` : window.TransitUtils.t('veh.noData'));
    if (segmentEl) segmentEl.textContent = `${b.fromStop || window.TransitUtils.t('veh.origin')} ➔ ${b.toStop || window.TransitUtils.t('common.destination')}`;
    if (etaNextEl) etaNextEl.textContent = b.secondsToNextStop ? `~${Math.round(b.secondsToNextStop / 60)} min (${b.toStop})` : `${b.toStop || window.TransitUtils.t('veh.enRoute')}`;
    if (tripStartEl) {
      // The feed never reports when a trip started. A timetable-only bus has
      // its departure; a live one carries the trip the server matched from its
      // reported delay. Both are timetable times, so both say so.
      const startTime = b.departureTime || b.tripStartTime;
      const startStop = b.tripStartStop || b.origin || '';
      if (startTime) {
        tripStartEl.textContent = window.TransitUtils.t('veh.tripStartSched', { time: startTime });
        tripStartEl.title = startStop ? window.TransitUtils.t('veh.tripStartTitleFrom', { stop: startStop, time: startTime }) : window.TransitUtils.t('veh.tripStartTitle', { time: startTime });
      } else if (b.isTerminalLayover) {
        tripStartEl.textContent = window.TransitUtils.t('veh.atTerminus');
        tripStartEl.title = window.TransitUtils.t('veh.atTerminusTitle');
      } else {
        tripStartEl.textContent = window.TransitUtils.t('veh.noData');
        tripStartEl.title = window.TransitUtils.t('veh.noTripTitle');
      }
    }
    
    const prog = Math.min(100, Math.max(0, b.totalProgress || 0));
    if (progressFill) progressFill.style.width = `${prog}%`;
    if (progressText) progressText.textContent = `${prog}%`;

    if (statusBadge) {
      if (isGhost) {
        statusBadge.textContent = window.TransitUtils.t('veh.ghostBadge');
        statusBadge.className = 'telemetry-status-badge ghost';
      } else {
        statusBadge.textContent = b.statusText || (b.isTerminalLayover ? window.TransitUtils.t('veh.layover') : isEst ? window.TransitUtils.t('veh.estimated') : window.TransitUtils.t('veh.gpsLive'));
        statusBadge.className = `telemetry-status-badge ${isEst ? 'estimated' : ''}`;
      }
    }

    if (radarDot) {
      radarDot.className = `telemetry-live-radar ${isGhost ? 'ghost' : (isEst ? 'dead-zone' : '')}`;
    }
  },

  _computeTimelineStopState(stop, idx, activeTargetId, buses, primaryBus) {
    const sId = String(stop.id || stop.mouteStopId || stop.code);
    const isTarget = sId === String(activeTargetId);
    const busOnStop = buses.find(b => b.fromSeq === stop.seq || b.toSeq === stop.seq);
    const isPassed = Boolean(primaryBus && stop.seq < (primaryBus.fromSeq || 0));

    let nodeClass = 'step-node';
    let iconContent = `${stop.seq || idx + 1}`;

    if (busOnStop) {
      nodeClass += ' has-bus';
      iconContent = '🚌';
    } else if (isPassed) {
      nodeClass += ' passed';
      iconContent = '✓';
    } else if (isTarget) {
      nodeClass += ' target';
      iconContent = '⭐';
    }

    return { sId, isPassed, nodeClass, iconContent };
  },

  _filterTimelineBusesForDirection(activeBuses, dir) {
    const dirNamePrefix = (dir.name || '').toLowerCase().substring(0, 8);
    return activeBuses.filter(
      b => String(b.direction) === String(dir.dirId)
        || (b.destination && dirNamePrefix && b.destination.toLowerCase().includes(dirNamePrefix))
    );
  },

  _patchTimelineTrack(track, stops, activeTargetId, buses, existingSteps = null) {
    const stepEls = existingSteps || track.querySelectorAll('.corridor-step');
    const primaryBus = buses[0] || null;

    stops.forEach((s, idx) => {
      const stepEl = stepEls[idx];
      if (!stepEl) return;
      const { isPassed, nodeClass, iconContent } = this._computeTimelineStopState(
        s, idx, activeTargetId, buses, primaryBus
      );

      const expectedClass = `corridor-step ${isPassed ? 'passed' : ''}`;
      if (stepEl.className !== expectedClass) stepEl.className = expectedClass;

      const nodeEl = stepEl.querySelector('.step-node');
      if (nodeEl) {
        if (nodeEl.className !== nodeClass) nodeEl.className = nodeClass;
        const span = nodeEl.querySelector('span');
        if (span && span.textContent !== iconContent) span.textContent = iconContent;
      }
    });
    this.updateTimelineScrollButtons(track);
  },

  _buildTimelineTrackWrapperHtml(stops, activeTargetId, buses, t) {
    const primaryBus = buses[0] || null;
    const stepsHtml = stops.map((s, idx) => {
      const { sId, isPassed, nodeClass, iconContent } = this._computeTimelineStopState(
        s, idx, activeTargetId, buses, primaryBus
      );

      return `
        <div class="corridor-step ${isPassed ? 'passed' : ''}" data-target-id="${this.esc(sId)}" title="${this.esc(t('timeline.pinStop', { name: s.name }))}">
          <div class="${nodeClass}">
            <span>${this.esc(iconContent)}</span>
          </div>
          <div class="step-info">
            <span class="step-name">${this.esc(s.name)}</span>
            <span class="step-zone">#${this.esc(s.seq || idx + 1)} • ${this.esc(s.zone || t('stop.fallbackName'))}</span>
          </div>
        </div>
      `;
    }).join('');

    return `
      <div class="corridor-timeline-wrapper">
        <button type="button" class="btn-timeline-scroll btn-timeline-scroll-left" title="${this.esc(t('timeline.scrollLeft'))}" aria-label="${this.esc(t('timeline.scrollLeft'))}">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="15 18 9 12 15 6"/></svg>
        </button>
        <div class="corridor-timeline-track">
          ${stepsHtml}
        </div>
        <button type="button" class="btn-timeline-scroll btn-timeline-scroll-right" title="${this.esc(t('timeline.scrollRight'))}" aria-label="${this.esc(t('timeline.scrollRight'))}">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
        </button>
      </div>
    `;
  },

  renderRouteTimeline(lineData, activeTargetId) {
    const container = document.getElementById('corridor-timeline-container');
    const titleEl = document.getElementById('corridor-title-text');

    if (titleEl) {
      titleEl.textContent = window.TransitUtils.t('timeline.title', { code: lineData.code || lineData.id || '', name: lineData.name || '' });
    }

    if (!container) return;

    const isBoth = this.activeDirection === 'both' || lineData.direction === 'both';
    const allDirs = window.TransitUtils.resolveDirection(lineData, this.activeDirection);

    const routeKey = `${lineData.id || this.activeLineId}_${this.activeDirection}`;

    if (isBoth && allDirs && allDirs.length > 1) {
      container.classList.add('multi-dir-grid');
      const activeBuses = lineData.activeBuses || [];
      const existingTracks = container.querySelectorAll('.corridor-timeline-track');
      const savedScrolls = Array.from(existingTracks).map(tr => tr.scrollLeft);

      const existingTrackSteps = existingTracks.length === allDirs.length && container.dataset.routeKey === routeKey
        ? allDirs.map((d, dIdx) => {
            const track = existingTracks[dIdx];
            const dirStops = d.stops || [];
            if (!track) return null;
            const stepEls = track.querySelectorAll('.corridor-step');
            return stepEls.length === dirStops.length ? stepEls : null;
          })
        : null;

      // In-place DOM update when tracking the same multi-direction route
      if (existingTrackSteps && existingTrackSteps.every(Boolean)) {
        allDirs.forEach((d, dIdx) => {
          const dirStops = d.stops || [];
          const dirBuses = this._filterTimelineBusesForDirection(activeBuses, d);
          this._patchTimelineTrack(existingTracks[dIdx], dirStops, activeTargetId, dirBuses, existingTrackSteps[dIdx]);
        });
        return;
      }

      container.dataset.routeKey = routeKey;
      container.innerHTML = allDirs.map((d, dIdx) => {
        const dirStops = d.stops || [];
        const dirBuses = this._filterTimelineBusesForDirection(activeBuses, d);

        return `
          <div class="timeline-dir-section">
            <div class="timeline-dir-header">
              <div class="timeline-dir-header-title">
                <span class="timeline-dir-icon">${dIdx === 0 ? '➔' : '⬅'}</span>
                <strong>${this.esc(d.name)}</strong>
                <span class="timeline-dir-badge">${this.esc(window.TransitUtils.t('stops.count', { n: dirStops.length }))}</span>
              </div>
              <button type="button" class="btn-timeline-select-dir" data-dir-id="${this.esc(d.dirId)}" title="${this.esc(window.TransitUtils.t('timeline.onlyDirTitle', { name: d.name }))}">
                <span>${this.esc(window.TransitUtils.t('timeline.onlyDir'))}</span>
                <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
              </button>
            </div>
            ${this._buildTimelineTrackWrapperHtml(dirStops, activeTargetId, dirBuses, window.TransitUtils.t)}
          </div>
        `;
      }).join('');

      const newTracks = container.querySelectorAll('.corridor-timeline-track');
      newTracks.forEach((tr, idx) => {
        if (savedScrolls[idx]) tr.scrollLeft = savedScrolls[idx];
        this.updateTimelineScrollButtons(tr);
      });
    } else {
      container.classList.remove('multi-dir-grid');
      const stops = lineData.stops || [];
      if (stops.length === 0) return;

      const activeBuses = lineData.activeBuses || [];
      const existingTrack = container.querySelector('.corridor-timeline-track');
      const existingSteps = existingTrack ? existingTrack.querySelectorAll('.corridor-step') : [];

      // In-place DOM update when tracking the same line & direction (zero DOM destruction, preserves scrollLeft completely)
      if (existingTrack && existingSteps.length === stops.length && container.dataset.routeKey === routeKey) {
        this._patchTimelineTrack(existingTrack, stops, activeTargetId, activeBuses, existingSteps);
        return;
      }

      // Initial or route-change render: preserve prior scroll position if any
      const savedScroll = existingTrack ? existingTrack.scrollLeft : 0;
      container.dataset.routeKey = routeKey;
      container.innerHTML = this._buildTimelineTrackWrapperHtml(stops, activeTargetId, activeBuses, window.TransitUtils.t);

      const newTrack = container.querySelector('.corridor-timeline-track');
      if (newTrack) {
        if (savedScroll > 0) newTrack.scrollLeft = savedScroll;
        this.updateTimelineScrollButtons(newTrack);
      }
    }
  },

  updateTimelineScrollButtons(track) {
    if (!track) return;
    const wrapper = track.closest('.corridor-timeline-wrapper');
    if (!wrapper) return;
    const leftBtn = wrapper.querySelector('.btn-timeline-scroll-left');
    const rightBtn = wrapper.querySelector('.btn-timeline-scroll-right');
    const canScroll = track.scrollWidth > track.clientWidth + 2;
    if (leftBtn) {
      const atStart = track.scrollLeft <= 5 || !canScroll;
      leftBtn.classList.toggle('is-disabled', atStart);
    }
    if (rightBtn) {
      const atEnd = Math.ceil(track.scrollLeft + track.clientWidth) >= (track.scrollWidth - 5) || !canScroll;
      rightBtn.classList.toggle('is-disabled', atEnd);
    }
  },

  setupTimelineInteractions() {
    // Timeline Horizontal Interaction (Mouse Wheel, Drag-to-Scroll, Arrow Navigation)
    const timelineContainer = document.getElementById('corridor-timeline-container');
    if (timelineContainer) {
      // 1. Mouse wheel horizontal scrolling (translates deltaY to scrollLeft)
      timelineContainer.addEventListener('wheel', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (!track) return;
        if (e.deltaY !== 0 && Math.abs(e.deltaY) >= Math.abs(e.deltaX)) {
          e.preventDefault();
          track.scrollLeft += e.deltaY * 1.2;
        }
      }, { passive: false });

      // 2. Mouse Drag-to-Scroll (Fluid pan)
      let isDragging = false;
      let startX = 0;
      let startScroll = 0;
      let activeTrack = null;

      const onMouseMove = (e) => {
        if (!isDragging || !activeTrack) return;
        const dx = e.pageX - startX;
        if (Math.abs(dx) > 4) {
          this._timelineDragged = true;
          e.preventDefault();
        }
        activeTrack.scrollLeft = startScroll - dx;
      };

      const onMouseUp = () => {
        if (isDragging && activeTrack) {
          activeTrack.classList.remove('is-dragging');
        }
        isDragging = false;
        activeTrack = null;
        window.removeEventListener('mousemove', onMouseMove);
        window.removeEventListener('mouseup', onMouseUp);
        setTimeout(() => { this._timelineDragged = false; }, 60);
      };

      timelineContainer.addEventListener('mousedown', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (!track || e.target.closest('button')) return;
        isDragging = true;
        activeTrack = track;
        startX = e.pageX;
        startScroll = track.scrollLeft;
        this._timelineDragged = false;
        track.classList.add('is-dragging');
        window.addEventListener('mousemove', onMouseMove);
        window.addEventListener('mouseup', onMouseUp);
      });

      // 3. Update arrow button states on scroll
      timelineContainer.addEventListener('scroll', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (track) this.updateTimelineScrollButtons(track);
      }, { capture: true, passive: true });
    }
  }
  });
})();
