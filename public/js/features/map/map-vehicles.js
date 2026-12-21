// Bus/vehicle marker management, popup template, LERP gliding, trails & focus for TransitMap.

(function () {
  'use strict';

  const { escHtml, mapT, CANONICAL_BUS_ICON_INNER_SVG, vehicleIconForMode, MAP_POPUP_SVGS, sourceToggleLabels, resolveSourceInfo, sourceNoticeHtml, bindPopupNoticeToggle } = window.TransitMapHelpers;

  const isTimetableGhost = b => (window.VehicleProvenance?.isTimetableGhost
    ? window.VehicleProvenance.isTimetableGhost(b)
    : Boolean(b && (b.isGhostVehicle || b.isTheoretical || (b.vehicleId && String(b.vehicleId).startsWith('EST_') && b.isTheoretical !== false && b.positionSource !== 'stop_predictions' && b.positionSource !== 'gps_extrapolated'))));

  const resolveBusMode = bus => bus.mode || (bus.positionSource === 'gtfsrt' ? 'rail' : (bus.positionSource === 'metro_predictions' ? 'metro' : (bus.positionSource === 'tram_predictions' ? 'tram' : 'bus')));

  function popupMetricTile(title, iconSvg, label, valHtml, valClass = '', extraHtml = '', tileClass = '') {
    return `<div class="map-popup-metric-tile${tileClass ? ` ${tileClass}` : ''}" title="${escHtml(title)}"><div class="map-popup-metric-header">${iconSvg}<span>${label}</span></div><div class="map-popup-metric-val${valClass ? ` ${valClass}` : ''}">${valHtml}</div>${extraHtml}</div>`;
  }

  function popupShareButton(vehicleId, lineBadge, shareBusLabel) {
    return `<button type="button" class="map-popup-btn-share" data-share-vehicle="${escHtml(vehicleId)}"${lineBadge ? ` data-share-line="${escHtml(lineBadge)}"` : ''}>${MAP_POPUP_SVGS.share}<span>${shareBusLabel}</span></button>`;
  }

  function ghostToggleLabels() {
    return {
      expandLabel: mapT('map.popup.noGpsToggleExpand', null, "Mostrar explicació de l'horari teòric sense GPS"),
      collapseLabel: mapT('map.popup.noGpsToggleCollapse', null, "Amagar explicació de l'horari teòric sense GPS")
    };
  }

  function popupHeaderHtml({ iconCls, iconStyle, iconHtml, linePill, busDisplayId, subtitle, subtitleTitle, statusCls, statusBadgeText, ghostNoticeId = '', ghostNoticeOpen = false, sourceNoticeId = '', sourceNoticeOpen = false }) {
    let statusEl;
    if (statusCls === 'ghost') {
      const { expandLabel, collapseLabel } = ghostToggleLabels();
      const attrs = window.__ArriboShared?.disclosureAttrs
        ? window.__ArriboShared.disclosureAttrs({
          expanded: ghostNoticeOpen,
          expandLabel,
          collapseLabel,
          controlsId: ghostNoticeId
        })
        : `aria-expanded="${ghostNoticeOpen ? 'true' : 'false'}" aria-label="${escHtml(ghostNoticeOpen ? collapseLabel : expandLabel)}" title="${escHtml(ghostNoticeOpen ? collapseLabel : expandLabel)}"${ghostNoticeId ? ` aria-controls="${escHtml(ghostNoticeId)}"` : ''}`;
      statusEl = `<button type="button" class="map-popup-status-badge ghost is-toggle" data-toggle-ghost-notice="1" ${attrs}><span class="status-pulse-dot"></span><span>${escHtml(statusBadgeText)}</span></button>`;
    } else {
      const badgeHtml = `<span class="map-popup-status-badge ${statusCls}"><span class="status-pulse-dot"></span><span>${escHtml(statusBadgeText)}</span></span>`;
      if (sourceNoticeId) {
        const { expandLabel, collapseLabel } = sourceToggleLabels();
        const infoAttrs = window.__ArriboShared?.disclosureAttrs
          ? window.__ArriboShared.disclosureAttrs({
            expanded: sourceNoticeOpen,
            expandLabel,
            collapseLabel,
            controlsId: sourceNoticeId
          })
          : `aria-expanded="${sourceNoticeOpen ? 'true' : 'false'}" aria-label="${escHtml(sourceNoticeOpen ? collapseLabel : expandLabel)}" title="${escHtml(sourceNoticeOpen ? collapseLabel : expandLabel)}" aria-controls="${escHtml(sourceNoticeId)}"`;
        statusEl = `${badgeHtml}<button type="button" class="map-popup-source-info-btn" data-toggle-source-notice="1" ${infoAttrs}>i</button>`;
      } else {
        statusEl = badgeHtml;
      }
    }
    return `<div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon ${iconCls}"${iconStyle ? ` style="${iconStyle}"` : ''}>${iconHtml}</div><div class="map-popup-title-text"><div class="map-popup-title">${linePill}<span class="map-popup-bus-id">Bus ${busDisplayId ? `#${escHtml(busDisplayId)}` : ''}</span></div><div class="map-popup-subtitle" title="${escHtml(subtitleTitle)}">${subtitle}</div></div></div><div class="map-popup-header-status">${statusEl}</div></div>`;
  }

  if (typeof document !== 'undefined' && !window._arriboGhostNoticeBound) {
    window._arriboGhostNoticeBound = true;
    bindPopupNoticeToggle('[data-toggle-ghost-notice]', '.map-popup-ghost-notice', ghostToggleLabels);
    bindPopupNoticeToggle('[data-toggle-source-notice]', '.map-popup-source-notice', sourceToggleLabels);
  }

  function resolveBusDelay(bus, isGhost) {
    let delayClass = 'on-time';
    let delayBadgeText = bus.delayFormatted || mapT('map.popup.onTime', null, 'Puntual');
    const hasDelayValue = (bus.delayMins !== undefined && bus.delayMins !== null) || (bus.delayMinutes !== undefined && bus.delayMinutes !== null);
    const dMins = Number(bus.delayMins !== undefined && bus.delayMins !== null ? bus.delayMins : (bus.delayMinutes !== undefined && bus.delayMinutes !== null ? bus.delayMinutes : 0));
    const isSpecial = Boolean(bus.isSpecialService);

    if (isSpecial) {
      delayClass = 'layover';
      delayBadgeText = mapT('map.popup.specialService', null, 'Servei especial');
    } else if (isGhost) {
      delayClass = 'ghost';
      delayBadgeText = mapT('map.popup.scheduledStatus', null, 'Horari teòric');
    } else if (bus.isTerminalLayover || bus.delayStatus === 'regulating') {
      delayClass = 'layover';
      delayBadgeText = mapT('map.popup.regulating', null, 'Regulant');
    } else if (bus.delayStatus === 'unknown' || !hasDelayValue) {
      delayClass = 'unknown';
      delayBadgeText = mapT('trainPopup.noDelay', null, 'Sense dada de retard');
    } else if (bus.delayStatus === 'delayed' || (bus.delayStatus !== 'on_time' && dMins >= 2)) {
      delayClass = dMins >= 5 ? 'critical' : 'delayed';
      delayBadgeText = mapT('map.popup.delayLate', { n: dMins }, `+${dMins} min retard`);
    } else if (bus.delayStatus === 'early' || dMins <= -1) {
      delayClass = 'early';
      delayBadgeText = mapT('map.popup.delayEarly', { n: dMins }, `${dMins} min avançat`);
    } else if (String(delayBadgeText).toLowerCase().includes('puntual')) {
      delayClass = 'on-time';
      delayBadgeText = mapT('map.popup.onTime', null, 'Puntual');
    }
    return { delayClass, delayBadgeText, isSpecial };
  }

  function applyDomRotation(obj, el, bearing) {
    const roundedAngle = Math.round(bearing);
    if (roundedAngle !== obj._lastRenderedAngle) {
      obj._lastRenderedAngle = roundedAngle;
      const cone = obj.coneEl || (obj.coneEl = el.querySelector('.bus-heading-cone'));
      if (cone) cone.style.transform = `rotate(${roundedAngle}deg)`;
    }
    // Anti-flicker hysteresis: West (200°-340°), East (20°-160°); keep prior in deadbands.
    if (bearing >= 200 && bearing <= 340) obj.isFacingWest = true;
    else if (bearing >= 20 && bearing <= 160) obj.isFacingWest = false;

    if (obj.isFacingWest !== obj._lastRenderedWest) {
      obj._lastRenderedWest = obj.isFacingWest;
      const icon = obj.iconEl || (obj.iconEl = el.querySelector('.bus-icon-inner'));
      if (icon) icon.style.transform = `scaleX(${obj.isFacingWest ? -1 : 1})`;
    }
  }

  function buildBusMarkerDom(bus, { isSelected, isGhost, isEst, bearingAngle, pinBg, pinInk }) {
    const isHeadingWest = bearingAngle > 180 && bearingAngle < 360;
    const iconHtml = isGhost ? '<span aria-hidden="true">⚡</span>' : vehicleIconForMode(resolveBusMode(bus));
    const html = bus.isTerminalLayover ? `<div class="live-bus-marker-wrap ${isSelected ? 'selected' : ''} ${isGhost ? 'ghost-bus' : ''}" aria-hidden="true"><div class="bus-selection-ring" style="${isSelected ? '' : 'display:none;'}"></div><div class="live-bus-pin" style="background: ${isGhost ? 'rgba(15, 23, 42, 0.88)' : 'linear-gradient(135deg, #3b82f6 0%, #1d4ed8 100%)'}; color: ${pinInk};"><span class="bus-icon-inner" aria-hidden="true">${isGhost ? '<span aria-hidden="true">⚡</span>' : '<span aria-hidden="true">🅿️</span>'}</span>${isGhost ? '<span class="bus-status-dot ghost"></span>' : ''}</div></div>`
      : `<div class="live-bus-marker-wrap ${isSelected ? 'selected' : ''} ${isGhost ? 'ghost-bus' : ''} ${(bus.positionSource === 'gtfsrt' || bus.positionSource === 'metro_predictions' || bus.positionSource === 'tram_predictions') ? 'is-train' : ''}" aria-hidden="true"><div class="bus-selection-ring" style="${isSelected ? '' : 'display:none;'}"></div><div class="bus-heading-cone" style="transform: rotate(${bearingAngle}deg);"><div class="bus-heading-arrow"></div></div><div class="live-bus-pin" style="background: ${pinBg}; color: ${pinInk};"><span class="bus-icon-inner" aria-hidden="true" style="transform: scaleX(${isHeadingWest ? -1 : 1});">${iconHtml}</span><span class="bus-status-dot ${isGhost ? 'ghost' : (isEst ? 'estimated' : 'live')}"></span></div></div>`;
    return { html, isHeadingWest };
  }

  function reconcileMissingMarkers(mapInst, activeBuses, currentTripIds, activePhysicalVehIds, activeDirsWithLiveGps, now) {
    for (const [tId, obj] of mapInst.busMarkersMap.entries()) {
      if (currentTripIds.has(tId)) continue;
      const elapsedSec = (now - (obj.lastUpdated || now)) / 1000;
      const objVehId = String(obj.busData?.vehicleId || '').trim();
      const objVehRef = String(obj.busData?.vehicleRef || '').trim();

      const isVehHandledByActiveKey = Boolean(
        (objVehId && activePhysicalVehIds.has(objVehId)) ||
        (objVehRef && !objVehRef.startsWith('EST_') && activePhysicalVehIds.has(objVehRef))
      );

      let isNearLiveBus = false;
      if (obj.marker && obj.marker.getLatLng) {
        const mPos = obj.marker.getLatLng();
        isNearLiveBus = activeBuses.some(b => {
          const bLat = b.lat !== undefined ? b.lat : b.latitude;
          const bLon = b.lon !== undefined ? b.lon : b.longitude;
          if (bLat === undefined || bLon === undefined) return false;
          return mapInst.calculateDistanceMeters(mPos.lat, mPos.lng, Number(bLat), Number(bLon)) < 800;
        });
      }

      const isDirectionCovered = Boolean(isTimetableGhost(obj.busData) && obj.busData?.direction !== undefined && activeDirsWithLiveGps.has(String(obj.busData.direction)));

      if (elapsedSec > 90 || isVehHandledByActiveKey || isNearLiveBus || isDirectionCovered) {
        window.__ArriboShared?.clearMarkerPopupState?.(obj.marker);
        mapInst.map.removeLayer(obj.marker);
        mapInst.busMarkersMap.delete(tId);
      } else {
        if (obj.busData) obj.busData.isEstimated = true;
        if (obj.popupCtx) obj.popupCtx.isEst = true;
        const pinEl = obj.marker.getElement()?.querySelector('.live-bus-pin');
        if (pinEl) pinEl.style.background = 'linear-gradient(135deg, #f59e0b 0%, #d97706 100%)';
        const dotEl = obj.marker.getElement()?.querySelector('.bus-status-dot');
        if (dotEl) dotEl.className = 'bus-status-dot estimated';
        if (obj.busData) {
          mapInst.applyMarkerAccessibleName(obj.marker, mapInst.buildVehicleAriaLabel(obj.busData, obj.popupCtx || { isEst: true }));
        }
      }
    }
  }

  Object.assign(window.TransitMap.prototype, {
    clearAllBusMarkers() {
      if (!this.map) return;
      this.clearVehicleTrail();
      for (const [, obj] of this.busMarkersMap.entries()) {
        if (obj.marker) {
          window.__ArriboShared?.clearMarkerPopupState?.(obj.marker);
          this.map.removeLayer(obj.marker);
        }
      }
      this.busMarkersMap.clear();
      this.selectedVehicleId = null;
      this.lastStopsFingerprint = null;
      this._hasFittedInitialBounds = false;
    },

    // Stable identity across REST and SSE sources: prefer real vehicleId; fall back to tripId for EST_.
    busMarkerKey(bus) {
      const vehId = String(bus?.vehicleId || '').trim();
      if (vehId && !vehId.startsWith('EST_')) return vehId;
      const tripId = String(bus?.tripId || '').trim();
      if (tripId) return tripId;
      return vehId || `${bus?.lat}_${bus?.lon}`;
    },

    isBusSelected(bus, selectedId = this.selectedVehicleId) {
      if (!selectedId || !bus) return false;
      const s = String(selectedId).trim();
      return String(bus.tripId || '').trim() === s ||
             String(bus.vehicleId || '').trim() === s ||
             String(bus.id || '').trim() === s;
    },

    highlightBus(selectedVehicleId, shouldPan = false, coords = null) {
      this.selectedVehicleId = selectedVehicleId;
      let targetLatLng = null;

      for (const [, obj] of this.busMarkersMap.entries()) {
        const isSel = this.isBusSelected(obj.busData, selectedVehicleId);
        const el = obj.marker.getElement();
        if (el) {
          const wrapEl = el.querySelector('.live-bus-marker-wrap');
          if (wrapEl) {
            wrapEl.classList.toggle('selected', isSel);
            const ringEl = el.querySelector('.bus-selection-ring');
            if (ringEl) ringEl.style.display = isSel ? 'block' : 'none';
          }
          obj.marker.setZIndexOffset(isSel ? 5000 : 2000);
        }
        if (isSel) targetLatLng = obj.marker.getLatLng();
      }

      if (!targetLatLng && coords) {
        const fallbackPair = window.TransitUtils.parseCoordPair(coords.lat, coords.lon);
        if (fallbackPair) targetLatLng = L.latLng(fallbackPair.lat, fallbackPair.lon);
      }

      if (shouldPan && targetLatLng && this.map) {
        const currentZoom = this.map.getZoom();
        const reduceMotion = !!window.TransitUtils?.prefersReducedMotion?.();
        this.map.setView(targetLatLng, Math.max(currentZoom, 15), reduceMotion ? { animate: false } : { animate: true, duration: 0.6 });
      }
    },

    openBusPopup(selectedVehicleId) {
      if (!selectedVehicleId) return;
      const s = String(selectedVehicleId).trim();
      for (const [, obj] of this.busMarkersMap.entries()) {
        if (this.isBusSelected(obj.busData, s)) { obj.marker.openPopup(); break; }
      }
    },

    /** Builds the bus popup card shared by the single-line map and the network map. */
    buildBusPopupHtml(bus, ctx = {}) {
      if (bus && bus.positionSource === 'gtfsrt' && typeof window.buildTrainPopupHtml === 'function') {
        return window.buildTrainPopupHtml(bus, { name: bus.agency, attribution: bus.attribution });
      }
      const vp = window.VehicleProvenance;
      const isNonGhostSrc = vp ? (vp.isPredictionSource(bus) || vp.isGpsSource(bus)) : Boolean(bus && (bus.positionSource === 'stop_predictions' || bus.positionSource === 'gps_extrapolated'));
      const isGhost = (ctx.isGhost !== undefined ? Boolean(ctx.isGhost) : isTimetableGhost(bus)) && !isNonGhostSrc;
      const isEst = Boolean(ctx.isEst !== undefined ? ctx.isEst : (vp ? vp.isEstimated(bus) : bus?.isEstimated));
      const isSecDir = Boolean(ctx.isSecDir);
      const busColor = ctx.busColor;
      const snapped = ctx.snapped || { lat: Number(bus.lat), lon: Number(bus.lon) };
      const bearingAngle = Math.round(Number(ctx.bearingAngle) || 0);

      const compassDirs = ['N', 'NE', 'E', 'SE', 'S', 'SW', 'W', 'NW'];
      const compassLabel = bus.compass?.label || (Number.isFinite(bearingAngle) ? compassDirs[Math.round(((bearingAngle % 360) + 360) % 360 / 45) % 8] : 'N/A');
      const coordsText = `${snapped.lat.toFixed(5)}°, ${snapped.lon.toFixed(5)}°`;
      const lineBadge = bus.lineCode || bus.lineId || ctx.lineCode || '';
      const busDisplayId = bus.vehicleRef || bus.vehicleId || '';
      const fromStop = bus.fromStop ? escHtml(bus.fromStop) : '';
      const toStop = bus.toStop ? escHtml(bus.toStop) : (bus.destination ? escHtml(bus.destination) : '');
      const hasProgress = bus.totalProgress !== undefined && bus.totalProgress !== null && Number.isFinite(Number(bus.totalProgress));
      const progressNum = hasProgress ? Math.max(0, Math.min(100, Math.round(Number(bus.totalProgress)))) : 0;

      const hasMeasuredSpeed = bus.speedKmh !== undefined && bus.speedKmh !== null && Number.isFinite(Number(bus.speedKmh));
      let speedValue;
      if (isGhost) speedValue = mapT('map.popup.speedTimetable', null, '— (Horari teòric)');
      else if (isEst && !hasMeasuredSpeed) speedValue = mapT('map.popup.speedEst', null, '— (Estimat)');
      else if (hasMeasuredSpeed) speedValue = `${Math.round(Number(bus.speedKmh))} km/h`;
      else if (bus.isTerminalLayover) speedValue = mapT('map.popup.speedStopped', null, '0 km/h (Aturat)');
      else speedValue = mapT('map.popup.speedNoData', null, '— (Sense dada)');

      const { delayClass, delayBadgeText, isSpecial } = resolveBusDelay(bus, isGhost);
      const hasChips = Boolean(bus.isAccessible || bus.isElectric || bus.isHybrid || bus.propulsion || bus.modelName || bus.tripStartTime || bus.departureTime);
      const noGpsBadgeText = mapT('map.popup.noGpsBadge', null, '⚡ Sense GPS');
      const speedLabel = escHtml(mapT('map.popup.speedLabel', null, 'Velocitat'));
      const statusLabel = escHtml(mapT('map.popup.statusLabel', null, 'Estat'));
      const shareBusLabel = escHtml(mapT('map.popup.shareBus', null, "Compartir seguiment d'aquest bus"));
      const rawPillBg = busColor || (bus.isTerminalLayover ? '#3b82f6' : '');
      const hasHexPillBg = typeof rawPillBg === 'string' && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(rawPillBg.trim());
      const pillBg = hasHexPillBg ? rawPillBg.trim() : '';
      const pillInk = pillBg
        ? (window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(pillBg, bus.textColor) : '#ffffff')
        : '';
      const linePill = lineBadge
        ? `<span class="map-popup-line-pill"${pillBg ? ` style="background:${escHtml(pillBg)}; color:${escHtml(pillInk)};"` : ''}>${escHtml(lineBadge)}</span>`
        : '';

      const safeGhostKey = String(bus.vehicleId || bus.tripId || busDisplayId || 'bus').replace(/[^A-Za-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '') || 'bus';
      const ghostNoticeId = `map-popup-ghost-notice-${safeGhostKey}`;
      const ghostNoticeOpen = Boolean(ctx.ghostNoticeOpen);
      const sourceNoticeId = isGhost ? '' : `map-popup-source-notice-${safeGhostKey}`;
      const sourceNoticeOpen = Boolean(ctx.sourceNoticeOpen);
      const sourceInfo = resolveSourceInfo(bus, isEst, isGhost);
      const sourceTagText = sourceInfo.shortText;
      const sourceNotice = isGhost ? '' : sourceNoticeHtml(sourceNoticeId, sourceNoticeOpen, sourceInfo, bus.attribution || '');

      if (bus.isTerminalLayover) {
        const layoverSubtitle = mapT('map.popup.layoverTitle', null, 'Capçalera / Regulació');
        const layoverDepHtml = bus.departureTime ? mapT('map.popup.layoverGhostDep', { time: escHtml(bus.departureTime) }) : '';
        const regText = mapT('map.popup.regulatingSchedule', null, 'Regulant horari');
        return `<div class="map-popup-card">${popupHeaderHtml({
          iconCls: isGhost ? 'ghost' : 'layover',
          iconHtml: `<span>${isGhost ? '⚡' : '🅿️'}</span>`,
          linePill,
          busDisplayId,
          subtitle: escHtml(layoverSubtitle),
          subtitleTitle: layoverSubtitle,
          statusCls: isGhost ? 'ghost' : 'layover',
          statusBadgeText: isGhost ? noGpsBadgeText : mapT('map.popup.stoppedBadge', null, 'Aturat'),
          ghostNoticeId,
          ghostNoticeOpen,
          sourceNoticeId,
          sourceNoticeOpen
        })}${isGhost ? `<div id="${escHtml(ghostNoticeId)}" class="map-popup-ghost-notice${ghostNoticeOpen ? ' is-open' : ''}"><span class="ghost-icon">⚡</span><span>${mapT('map.popup.layoverGhostNotice', { dep: layoverDepHtml })}</span></div>` : sourceNotice}<div class="map-popup-route-ribbon"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot"></span><span class="map-popup-stop-name">${((bus.totalProgress >= 90 && bus.toStop) ? toStop : fromStop) || escHtml(mapT('map.popup.terminusFallback', null, 'Capçalera de Línia'))}</span></div><div class="map-popup-route-badge-layover">${bus.departureTime ? escHtml(mapT('map.popup.departureTime', { time: bus.departureTime })) : escHtml(mapT('map.popup.servicePause', null, 'Pausa de servei'))}</div></div><div class="map-popup-metrics-grid">${popupMetricTile(mapT('map.popup.speedTitle', { val: '0 km/h' }), MAP_POPUP_SVGS.speed, speedLabel, '<span>0 km/h</span>', '', '', 'nerd-only')}${popupMetricTile(mapT('map.popup.statusTitle', { val: regText }), MAP_POPUP_SVGS.clock, statusLabel, `<span>${escHtml(regText)}</span>`, 'layover')}</div><div class="map-popup-coords-footer nerd-only"><div class="coords-item nerd-only"><span class="radar-dot"></span><span>${coordsText}</span></div><span class="source-tag">${escHtml(mapT('map.popup.terminusTag', null, 'Capçalera'))}</span></div><div class="map-popup-actions">${popupShareButton(bus.vehicleId, lineBadge, shareBusLabel)}</div></div>`;
      }

      const ghostDepHtml = bus.departureTime ? mapT('map.popup.ghostDep', { time: escHtml(bus.departureTime) }) : '';
      const statusValSubtitle = isSpecial
        ? (bus.destination ? mapT('map.popup.specialServiceTo', { dest: escHtml(bus.destination) }, `Servei especial · ${escHtml(bus.destination)}`) : mapT('map.popup.specialService', null, 'Servei especial'))
        : (isSecDir ? mapT('map.popup.oppositeDir', null, 'Sentit contrari') : (bus.destination ? mapT('map.popup.destPrefix', { dest: escHtml(bus.destination) }, `Dest: ${escHtml(bus.destination)}`) : mapT('map.popup.inService', null, 'En servei')));
      const statusBadgeText = isGhost ? noGpsBadgeText : (isEst ? mapT('map.popup.statusEstimated', null, 'Estimació') : mapT('map.popup.statusLive', null, 'En directe'));
      const ribbonHtml = (fromStop && toStop)
        ? `<div class="map-popup-route-ribbon"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot"></span><span class="map-popup-stop-name" title="${fromStop}">${fromStop}</span></div><div class="map-popup-route-connector">${MAP_POPUP_SVGS.arrowRight}</div><div class="map-popup-route-stop to"><span class="map-popup-stop-dot dest" style="background:${busColor || 'var(--c10-primary-light)'}; box-shadow:0 0 6px ${busColor || 'var(--c10-primary-light)'};"></span><span class="map-popup-stop-name" title="${toStop}">${toStop}</span></div></div>`
        : (toStop || fromStop ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest" style="background:${busColor || 'var(--c10-primary-light)'};"></span><span class="map-popup-stop-name">${toStop || fromStop}</span></div></div>` : '');
      const propulsionChip = bus.isElectric
        ? `<span class="map-popup-chip electric nerd-only"><span class="chip-icon">⚡</span> ${escHtml(mapT('map.popup.chipElectric', null, '100% Elèctric'))}</span>`
        : (bus.isHybrid
          ? `<span class="map-popup-chip hybrid nerd-only"><span class="chip-icon">🌱</span> ${escHtml(mapT('map.popup.chipHybrid', null, 'Híbrid Eco'))}</span>`
          : (bus.propulsion ? `<span class="map-popup-chip propulsion nerd-only"><span class="chip-icon">${CANONICAL_BUS_ICON_INNER_SVG}</span> ${escHtml(bus.propulsion)}</span>` : ''));

      return `<div class="map-popup-card">${popupHeaderHtml({
        iconCls: isGhost ? 'ghost' : '',
        iconStyle: `border-color:${isGhost ? 'rgba(245, 158, 11, 0.5)' : (busColor ? busColor + '66' : 'rgba(14, 165, 233, 0.3)')}; color:${isGhost ? '#fbbf24' : (busColor || '#38bdf8')};`,
        iconHtml: MAP_POPUP_SVGS.bus18,
        linePill,
        busDisplayId,
        subtitle: statusValSubtitle,
        subtitleTitle: bus.destination || '',
        statusCls: isGhost ? 'ghost' : (isEst ? 'estimated' : 'live'),
        statusBadgeText,
        ghostNoticeId,
        ghostNoticeOpen,
        sourceNoticeId,
        sourceNoticeOpen
      })}${isGhost ? `<div id="${escHtml(ghostNoticeId)}" class="map-popup-ghost-notice${ghostNoticeOpen ? ' is-open' : ''}"><span class="ghost-icon">⚡</span><span>${mapT('map.popup.ghostNotice', { dep: ghostDepHtml })}</span></div>` : sourceNotice}${bus.offRoute ? `<div class="map-popup-offroute-notice"><span class="ghost-icon">↯</span><span>${mapT('map.popup.offRouteNotice', { m: Number(bus.offRouteM) || mapT('map.popup.offRouteFallback', null, 'més de 75') })}</span></div>` : ''}${ribbonHtml}<div class="map-popup-metrics-grid">${popupMetricTile(mapT('map.popup.speedTitle', { val: speedValue }), MAP_POPUP_SVGS.speed, speedLabel, `<span>${escHtml(speedValue)}</span>`, '', '', 'nerd-only')}${popupMetricTile(mapT('map.popup.statusTitle', { val: delayBadgeText }), MAP_POPUP_SVGS.clock, statusLabel, `<span>${escHtml(delayBadgeText)}</span>`, delayClass)}${popupMetricTile(mapT('map.popup.headingTitle', { compass: compassLabel, deg: bearingAngle }), MAP_POPUP_SVGS.compass, escHtml(mapT('map.popup.headingLabel', null, 'Rumb')), `<svg class="map-popup-compass-arrow" style="transform: rotate(${bearingAngle}deg);" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><polygon points="12 2 19 21 12 17 5 21 12 2"/></svg><span class="map-popup-compass-text">${escHtml(compassLabel)} <span class="map-popup-bearing-deg">(${bearingAngle}°)</span></span>`, 'map-popup-compass-val', '', 'nerd-only')}${(isSpecial || !hasProgress) ? '' : popupMetricTile(mapT('map.popup.progressTitle', { pct: progressNum }), MAP_POPUP_SVGS.progress, escHtml(mapT('map.popup.progressLabel', null, 'Progrés')), `<span>${progressNum}%</span>`, '', `<div class="map-popup-progress-track"><div class="map-popup-progress-fill" style="width: ${progressNum}%;"></div></div>`)}</div>${hasChips ? `<div class="map-popup-fleet-chips">${bus.isAccessible ? `<span class="map-popup-chip pmr" title="${escHtml(mapT('map.popup.chipPmrTitle', null, 'Vehicle Adaptat PMR'))}"><span class="chip-icon">♿</span> ${escHtml(mapT('map.popup.chipPmr', null, 'Adaptat PMR'))}</span>` : ''}${propulsionChip}${bus.modelName ? `<span class="map-popup-chip model nerd-only" title="${escHtml(bus.modelName)}"><span class="chip-icon">🚍</span> ${escHtml(bus.modelName)}</span>` : ''}${bus.tripStartTime || bus.departureTime ? `<span class="map-popup-chip start-time"><span class="chip-icon">🕐</span> ${escHtml(mapT('map.popup.chipDeparture', { time: bus.tripStartTime || bus.departureTime }))}</span>` : ''}</div>` : ''}<div class="map-popup-coords-footer nerd-only"><div class="coords-item nerd-only"><span class="radar-dot ${isGhost ? 'ghost' : (isEst ? 'estimated' : '')}"></span><span>${coordsText}</span></div>${sourceTagText ? `<span class="source-tag">${escHtml(sourceTagText)}</span>` : ''}</div><div class="map-popup-actions">${ctx.showLineLink && lineBadge ? `<button type="button" class="map-popup-btn-share map-popup-btn-primary" data-open-line="${escHtml(lineBadge)}">${MAP_POPUP_SVGS.openLine}<span>${escHtml(mapT('map.popup.openLine', { line: lineBadge }, `Obre la línia ${lineBadge}`))}</span></button>` : ''}${popupShareButton(bus.vehicleId, lineBadge, shareBusLabel)}</div></div>`;
    },

    // Update active bus markers and attach road subpaths
    updateBusMarkers(activeBuses, lineColor = '#009485', secondaryColor = '#38bdf8', selectedVehicleId = null, onBusClick = null, lineId = null) {
      if (!this.map || this.isItineraryMode) {
        if (this.isItineraryMode && this.busMarkersMap.size > 0) this.clearAllBusMarkers();
        return;
      }
      if (lineId && this.currentLineId && String(this.currentLineId) !== String(lineId)) this.clearAllBusMarkers();
      if (lineId) this.currentLineId = String(lineId);
      if (selectedVehicleId !== null) this.selectedVehicleId = selectedVehicleId;

      if (!activeBuses || activeBuses.length === 0) {
        for (const [, obj] of this.busMarkersMap.entries()) {
          if (obj.marker) {
            window.__ArriboShared?.clearMarkerPopupState?.(obj.marker);
            this.map.removeLayer(obj.marker);
          }
        }
        this.busMarkersMap.clear();
        return;
      }

      const now = Date.now();
      const currentTripIds = new Set(activeBuses.map(b => this.busMarkerKey(b)));
      const activePhysicalVehIds = new Set();
      for (const b of activeBuses) {
        const vid = String(b.vehicleId || '').trim();
        const vref = String(b.vehicleRef || '').trim();
        if (vid) activePhysicalVehIds.add(vid);
        if (vref && !vref.startsWith('EST_')) activePhysicalVehIds.add(vref);
      }
      const activeDirsWithLiveGps = new Set(activeBuses.filter(b => !b.isEstimated).map(b => String(b.direction)));

      reconcileMissingMarkers(this, activeBuses, currentTripIds, activePhysicalVehIds, activeDirsWithLiveGps, now);

      const secondaryCoords = (this.secondaryRoutePolyline) ? this.secondaryRoutePolyline.getLatLngs().map(p => [p.lat, p.lng]) : null;
      const markersByPhysId = new Map();
      const ghostMarkerKeys = new Set();
      const togglePhys = (id, key, add) => {
        if (!id) return;
        let keys = markersByPhysId.get(id);
        if (add) {
          if (!keys) { keys = new Set(); markersByPhysId.set(id, keys); }
          keys.add(key);
        } else if (keys) {
          keys.delete(key);
          if (keys.size === 0) markersByPhysId.delete(id);
        }
      };
      const indexMarker = (key, busData, add = true) => {
        const exVid = String(busData?.vehicleId || '').trim();
        const exVref = String(busData?.vehicleRef || '').trim();
        if (exVid) togglePhys(exVid, key, add);
        if (exVref && !exVref.startsWith('EST_')) togglePhys(exVref, key, add);
        if (add && isTimetableGhost(busData)) ghostMarkerKeys.add(key);
        else if (!add) ghostMarkerKeys.delete(key);
      };
      const removeBusMarker = (key) => {
        const existingObj = this.busMarkersMap.get(key);
        if (!existingObj) { ghostMarkerKeys.delete(key); return; }
        window.__ArriboShared?.clearMarkerPopupState?.(existingObj.marker);
        this.map.removeLayer(existingObj.marker);
        this.busMarkersMap.delete(key);
        indexMarker(key, existingObj.busData, false);
      };
      for (const [existingKey, existingObj] of this.busMarkersMap.entries()) {
        indexMarker(existingKey, existingObj.busData, true);
      }

      (activeBuses || []).forEach(bus => {
        const bLat = bus.lat !== undefined ? bus.lat : bus.latitude;
        const bLon = bus.lon !== undefined ? bus.lon : bus.longitude;
        if (bLat === undefined || bLon === undefined || bLat === null || bLon === null) return;
        bus.lat = Number(bLat);
        bus.lon = Number(bLon);

        const isSelected = this.isBusSelected(bus, this.selectedVehicleId);
        let isSecDir = (String(bus.direction) === '1' || bus.direction === 1) && secondaryCoords && secondaryCoords.length > 1;

        if (!isSecDir && secondaryCoords && secondaryCoords.length > 1 && this.activePolylineCoords && this.activePolylineCoords.length > 1) {
          if (bus.direction === undefined || bus.direction === null || bus.direction === '') {
            const snapPrimary = this.snapToPolyline(bus.lat, bus.lon, this.activePolylineCoords);
            const snapSecondary = this.snapToPolyline(bus.lat, bus.lon, secondaryCoords);
            const brg = (bus.bearing !== undefined && bus.bearing !== null && Number.isFinite(Number(bus.bearing))) ? Number(bus.bearing) : null;
            const angPenalty = snapBearing => {
              if (brg === null || !Number.isFinite(Number(snapBearing))) return 0;
              let diff = Math.abs((brg - Number(snapBearing)) % 360);
              if (diff > 180) diff = 360 - diff;
              return diff > 100 ? 150 : (diff > 60 ? 40 : 0);
            };
            if ((snapSecondary.distanceMeters + angPenalty(snapSecondary.bearing)) < (snapPrimary.distanceMeters + angPenalty(snapPrimary.bearing))) {
              isSecDir = true;
            }
          }
        }

        const targetPolyline = isSecDir ? secondaryCoords : (this.activePolylineCoords || []);
        const busColor = isSecDir ? secondaryColor : lineColor;
        const markerKey = this.busMarkerKey(bus);
        const followRoute = !bus.offRoute && bus.positionSource !== 'gtfsrt' && targetPolyline && targetPolyline.length > 1;
        let snapped = { lat: bus.lat, lon: bus.lon, bearing: bus.bearing || 0 };
        if (followRoute) {
          const prevSeg = this.busMarkersMap.get(markerKey)?._segIdx ?? -1;
          snapped = this.snapToPolyline(bus.lat, bus.lon, targetPolyline, prevSeg);
        }

        const isGhost = isTimetableGhost(bus);
        const isEst = window.VehicleProvenance?.isEstimated ? window.VehicleProvenance.isEstimated(bus) : Boolean(bus.isEstimated);
        const reportedBearing = (bus.bearing !== undefined && bus.bearing !== null && Number.isFinite(Number(bus.bearing))) ? Number(bus.bearing) : null;
        const roadBearing = (snapped.bearing !== undefined && snapped.bearing !== null && Number.isFinite(Number(snapped.bearing))) ? Number(snapped.bearing) : null;
        const bearingAngle = Math.round(reportedBearing !== null ? reportedBearing : (roadBearing !== null ? roadBearing : 0));
        const popupCtx = { isGhost, isEst, isSecDir, busColor, snapped, bearingAngle, lineCode: this.currentLineId, showLineLink: false };

        const pinBaseColor = isGhost ? '#0f172a' : (isEst ? '#f59e0b' : (bus.isTerminalLayover ? '#1d4ed8' : (busColor || '#10b981')));
        const pinBg = isGhost ? 'rgba(15, 23, 42, 0.88)' : (isEst ? 'linear-gradient(135deg, #f59e0b 0%, #d97706 100%)' : (bus.isTerminalLayover ? 'linear-gradient(135deg, #3b82f6 0%, #1d4ed8 100%)' : (busColor || 'linear-gradient(135deg, #10b981 0%, #059669 100%)')));
        const pinInk = isGhost ? '#fbbf24' : (window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(pinBaseColor) : '#ffffff');

        const physRef = String(bus.vehicleRef || '').trim();
        const physId = String(bus.vehicleId || '').trim();
        const matchPhys = (!physRef.startsWith('EST_') && physRef) || (!physId.startsWith('EST_') && physId) || '';
        if (matchPhys) {
          for (const existingKey of markersByPhysId.get(matchPhys) || []) {
            if (existingKey !== markerKey) removeBusMarker(existingKey);
          }
          if (physId && physId !== matchPhys) {
            for (const existingKey of markersByPhysId.get(physId) || []) {
              if (existingKey !== markerKey && String(this.busMarkersMap.get(existingKey)?.busData?.vehicleId || '').trim() === physId) {
                removeBusMarker(existingKey);
              }
            }
          }
          if (!bus.isEstimated && ghostMarkerKeys.size > 0) {
            for (const existingKey of ghostMarkerKeys) {
              if (existingKey === markerKey) continue;
              const existingObj = this.busMarkersMap.get(existingKey);
              if (!existingObj) { ghostMarkerKeys.delete(existingKey); continue; }
              const exData = existingObj.busData;
              if (String(exData?.direction) === String(bus.direction) || this.calculateDistanceMeters(snapped.lat, snapped.lon, Number(exData?.lat || 0), Number(exData?.lon || 0)) < 1200) {
                removeBusMarker(existingKey);
              }
            }
          }
        }

        const vehicleLabel = this.buildVehicleAriaLabel(bus, popupCtx);

        if (this.busMarkersMap.has(markerKey)) {
          const obj = this.busMarkersMap.get(markerKey);
          indexMarker(markerKey, obj.busData, false);
          obj.busData = bus;
          indexMarker(markerKey, bus, true);
          obj.popupCtx = popupCtx;
          obj.targetLat = snapped.lat;
          obj.targetLon = snapped.lon;
          obj._segIdx = snapped.index ?? -1;
          obj.targetBearing = bearingAngle;
          obj.reportedBearing = reportedBearing;
          obj.targetPolyline = followRoute ? targetPolyline : null;
          obj.lastUpdated = now;
          this.applyMarkerAccessibleName(obj.marker, vehicleLabel);
          if (obj.marker.isPopupOpen?.()) this.refreshBusPopup(obj.marker, bus, popupCtx, { onlyIfOpen: true });
          if (bus.isTerminalLayover) obj.marker.setLatLng([snapped.lat, snapped.lon]);

          const el = obj.marker.getElement();
          if (el) {
            const wrapEl = obj.wrapEl || (obj.wrapEl = el.querySelector('.live-bus-marker-wrap'));
            if (wrapEl) {
              wrapEl.classList.toggle('selected', isSelected);
              wrapEl.classList.toggle('ghost-bus', isGhost);
              const ringEl = obj.ringEl || (obj.ringEl = el.querySelector('.bus-selection-ring'));
              if (ringEl) ringEl.style.display = isSelected ? 'block' : 'none';
            }
            const pinEl = obj.pinEl || (obj.pinEl = el.querySelector('.live-bus-pin'));
            if (pinEl) { pinEl.style.background = pinBg; pinEl.style.color = pinInk; }
            const dotEl = obj.dotEl || (obj.dotEl = el.querySelector('.bus-status-dot'));
            if (dotEl) dotEl.className = `bus-status-dot ${isGhost ? 'ghost' : (isEst ? 'estimated' : 'live')}`;
            const iconInner = obj.iconEl || (obj.iconEl = el.querySelector('.bus-icon-inner'));
            if (iconInner) {
              const vMode = resolveBusMode(bus);
              const iconKey = isGhost ? 'ghost' : (bus.isTerminalLayover ? 'layover' : vMode);
              if (obj._lastIconKey !== iconKey) {
                obj._lastIconKey = iconKey;
                iconInner.setAttribute('aria-hidden', 'true');
                iconInner.innerHTML = isGhost ? '<span aria-hidden="true">⚡</span>' : (bus.isTerminalLayover ? '<span aria-hidden="true">🅿️</span>' : vehicleIconForMode(vMode));
              }
            }
            obj.marker.setZIndexOffset(isSelected ? 5000 : (isGhost ? 1500 : 2000));
          }
        } else {
          const { html: busHtml, isHeadingWest } = buildBusMarkerDom(bus, { isSelected, isGhost, isEst, bearingAngle, pinBg, pinInk });
          const marker = L.marker([snapped.lat, snapped.lon], {
            icon: L.divIcon({ html: busHtml, className: 'c10-live-bus-icon', iconSize: [44, 44], iconAnchor: [22, 22] }),
            title: vehicleLabel,
            zIndexOffset: isSelected ? 5000 : (isGhost ? 1500 : 2000)
          }).addTo(this.map);
          this.applyMarkerAccessibleName(marker, vehicleLabel);

          const busRoot = marker.getElement();
          const vModeInit = resolveBusMode(bus);
          const entry = {
            marker, busData: bus, popupCtx, targetLat: snapped.lat, targetLon: snapped.lon,
            _segIdx: snapped.index ?? -1, targetBearing: bearingAngle, reportedBearing,
            currentBearing: bearingAngle, isFacingWest: isHeadingWest, lastUpdated: now,
            targetPolyline: followRoute ? targetPolyline : null,
            _lastIconKey: isGhost ? 'ghost' : (bus.isTerminalLayover ? 'layover' : vModeInit),
            wrapEl: busRoot ? busRoot.querySelector('.live-bus-marker-wrap') : null,
            ringEl: busRoot ? busRoot.querySelector('.bus-selection-ring') : null,
            pinEl: busRoot ? busRoot.querySelector('.live-bus-pin') : null,
            dotEl: busRoot ? busRoot.querySelector('.bus-status-dot') : null,
            coneEl: busRoot ? busRoot.querySelector('.bus-heading-cone') : null,
            iconEl: busRoot ? busRoot.querySelector('.bus-icon-inner') : null
          };
          const isNarrowPopup = typeof window !== 'undefined' && window.innerWidth <= 640;
          marker.bindPopup(() => this.buildBusPopupHtml(entry.busData, entry.popupCtx), {
            className: 'arribo-bus-popup',
            minWidth: isNarrowPopup ? 220 : 290,
            maxWidth: isNarrowPopup ? 276 : 350,
            maxHeight: 520,
            autoPan: true,
            autoPanPaddingTopLeft: isNarrowPopup ? [10, 56] : [24, 68],
            autoPanPaddingBottomRight: isNarrowPopup ? [10, 24] : [24, 52],
            keepInView: true,
            closeButton: true
          });
          marker.on('popupopen', () => {
            if (document.body?.classList?.contains?.('is-active-line-view') && window.transitApp?.openVehicleModal) {
              marker.closePopup?.(); window.transitApp.openVehicleModal(entry.busData, entry.popupCtx);
            }
          });
          if (onBusClick) marker.on('click', () => onBusClick(entry.busData));
          this.busMarkersMap.set(markerKey, entry);
          indexMarker(markerKey, bus, true);
        }
      });
    },

    // Smooth continuous client-side gliding with dt-scaled LERP, local segment hint, and anti-flicker hysteresis
    stepBusAnimation(nowSec) {
      if (!this.busMarkersMap || this.busMarkersMap.size === 0) {
        this._lastAnimSec = null;
        return false;
      }

      const reducedMotion = Boolean(typeof window !== 'undefined' && window.TransitUtils?.prefersReducedMotion?.());
      const ts = Number.isFinite(nowSec) ? nowSec : (performance.now() / 1000);
      const dt = (!reducedMotion && this._lastAnimSec) ? Math.min(0.06, Math.max(0.004, ts - this._lastAnimSec)) : 0.0167;
      this._lastAnimSec = reducedMotion ? null : ts;
      const posAlpha = 1 - Math.exp(-5.0 * dt);
      const rotAlpha = 1 - Math.exp(-7.5 * dt);
      let hasActiveMotion = false;

      for (const [, obj] of this.busMarkersMap.entries()) {
        const bus = obj.busData;
        if (!bus || !obj.marker) continue;
        const currentPos = obj.marker.getLatLng();
        if (!currentPos) continue;

        if (bus.isTerminalLayover) {
          if (Math.abs(currentPos.lat - bus.lat) > 0.000002 || Math.abs(currentPos.lng - bus.lon) > 0.000002) {
            obj.marker.setLatLng([bus.lat, bus.lon]);
          }
          continue;
        }

        const targetLat = obj.targetLat !== undefined ? obj.targetLat : bus.lat;
        const targetLon = obj.targetLon !== undefined ? obj.targetLon : bus.lon;
        let targetBearing = obj.targetBearing !== undefined ? obj.targetBearing : (bus.bearing || 0);

        if (reducedMotion) {
          if (currentPos.lat !== targetLat || currentPos.lng !== targetLon) obj.marker.setLatLng([targetLat, targetLon]);
          if (targetBearing !== null && typeof obj.marker.getElement === 'function') {
            const snappedBearing = ((targetBearing % 360) + 360) % 360;
            obj.currentBearing = snappedBearing;
            const el = obj.marker.getElement();
            if (el) applyDomRotation(obj, el, snappedBearing);
          }
          continue;
        }

        const dLat = targetLat - currentPos.lat;
        const dLon = targetLon - currentPos.lng;
        const distDeg = Math.sqrt(dLat * dLat + dLon * dLon);

        if (distDeg > 0.005) {
          obj.marker.setLatLng([targetLat, targetLon]);
        } else if (distDeg > 0.000002) {
          const smoothLat = currentPos.lat + dLat * posAlpha;
          const smoothLon = currentPos.lng + dLon * posAlpha;
          let nextLat = smoothLat;
          let nextLon = smoothLon;

          if (obj.targetPolyline && obj.targetPolyline.length > 2 && distDeg < 0.003) {
            const snappedStep = this.snapToPolyline(smoothLat, smoothLon, obj.targetPolyline, obj._segIdx ?? -1);
            if (snappedStep && snappedStep.distanceMeters < 40) {
              obj._segIdx = snappedStep.index;
              nextLat = snappedStep.lat;
              nextLon = snappedStep.lon;
              if (obj.reportedBearing === null || obj.reportedBearing === undefined) {
                if (snappedStep.bearing !== undefined && Number.isFinite(snappedStep.bearing)) {
                  obj.targetBearing = snappedStep.bearing;
                  targetBearing = snappedStep.bearing;
                }
              }
            }
          }

          const remLat = targetLat - nextLat;
          const remLon = targetLon - nextLon;
          const remDistDeg = Math.sqrt(remLat * remLat + remLon * remLon);
          if (remDistDeg <= 0.000002 || remDistDeg >= distDeg - 1e-9) {
            obj.marker.setLatLng([targetLat, targetLon]);
          } else {
            obj.marker.setLatLng([nextLat, nextLon]);
            hasActiveMotion = true;
          }
        } else if (distDeg > 0) {
          obj.marker.setLatLng([targetLat, targetLon]);
        }

        if (targetBearing !== null && typeof obj.marker.getElement === 'function') {
          const el = obj.marker.getElement();
          if (el) {
            const normTarget = ((targetBearing % 360) + 360) % 360;
            let currentBearing = obj.currentBearing !== undefined ? obj.currentBearing : normTarget;
            const delta = (normTarget - currentBearing + 540) % 360 - 180;
            if (Math.abs(delta) >= 0.5 || obj._lastRenderedAngle === undefined) {
              currentBearing = (currentBearing + delta * rotAlpha + 360) % 360;
              const remainingDelta = (normTarget - currentBearing + 540) % 360 - 180;
              if (Math.abs(remainingDelta) < 0.5) currentBearing = normTarget;
              else hasActiveMotion = true;
              obj.currentBearing = currentBearing;
              applyDomRotation(obj, el, currentBearing);
            }
          }
        }
      }

      if (!hasActiveMotion) this._lastAnimSec = null;
      return hasActiveMotion;
    },

    renderVehicleTrail(trailPoints = [], color = '#00f2fe') {
      this.clearVehicleTrail();
      if (!this.map || !Array.isArray(trailPoints) || trailPoints.length < 2) return;
      const validPoints = trailPoints.filter(p => p && typeof p.lat === 'number' && typeof p.lon === 'number');
      if (validPoints.length < 2) return;

      const segments = [];
      let currentSegment = [[validPoints[0].lat, validPoints[0].lon]];
      for (let i = 1; i < validPoints.length; i++) {
        const prev = validPoints[i - 1];
        const curr = validPoints[i];
        const dLat = curr.lat - prev.lat;
        const dLon = curr.lon - prev.lon;
        if (dLat * dLat + dLon * dLon > 0.0004) {
          if (currentSegment.length > 1) segments.push(currentSegment);
          currentSegment = [[curr.lat, curr.lon]];
        } else {
          currentSegment.push([curr.lat, curr.lon]);
        }
      }
      if (currentSegment.length > 1) segments.push(currentSegment);
      if (segments.length === 0) return;

      this.vehicleTrailPolyline = L.polyline(segments[segments.length - 1], {
        color: color || '#38bdf8', weight: 4, opacity: 0.85, dashArray: '6, 6', lineCap: 'round', lineJoin: 'round'
      }).addTo(this.map);
    },

    clearVehicleTrail() {
      if (this.vehicleTrailPolyline && this.map) {
        this.map.removeLayer(this.vehicleTrailPolyline);
        this.vehicleTrailPolyline = null;
      }
    },

    focusTargetStop(lat, lon, stopId = null) {
      const pair = window.TransitUtils.parseCoordPair(lat, lon);
      if (!this.map || !pair) return;
      const targetLat = pair.lat;
      const targetLon = pair.lon;
      if (window.TransitUtils?.prefersReducedMotion?.()) this.map.setView([targetLat, targetLon], 16, { animate: false });
      else this.map.flyTo([targetLat, targetLon], 16, { duration: 1.0 });
      this.invalidateSize();

      setTimeout(() => {
        this.invalidateSize();
        if (!this.stopMarkers || this.stopMarkers.length === 0) return;
        const match = this.stopMarkers.find(m => {
          if (stopId && m._stopMeta?.id && String(m._stopMeta.id) === String(stopId)) return true;
          const ll = m.getLatLng();
          return Math.abs(ll.lat - targetLat) < 0.0006 && Math.abs(ll.lng - targetLon) < 0.0006;
        });
        if (!match) return;
        try { match.openTooltip(); } catch {}
        const dot = match._dotEl || (match.getElement() ? match.getElement().querySelector('.stop-marker-dot') : null);
        if (dot) {
          dot.style.transform = 'scale(2.2)';
          dot.style.boxShadow = '0 0 16px var(--c10-primary, #009485)';
          dot.style.transition = 'transform 0.4s ease, box-shadow 0.4s ease';
          setTimeout(() => { if (dot) { dot.style.transform = ''; dot.style.boxShadow = ''; } }, 3000);
        }
      }, 450);
    },

    invalidateSize(options = { pan: false, debounceMoveend: true }) {
      if (!this.map || !this.map._loaded) return;
      const container = this.map.getContainer ? this.map.getContainer() : document.getElementById(this.containerId);
      if (!container || !container.isConnected || container.offsetParent === null || container.clientWidth === 0 || container.clientHeight === 0) {
        return;
      }
      try {
        this.map.invalidateSize(options);
        if (typeof this.renderer?._update === 'function') this.renderer._update();
        for (const layer of [this.routePolyline, this.secondaryRoutePolyline, this.vehicleTrailPolyline]) {
          if (typeof layer?.redraw === 'function') layer.redraw();
        }
      } catch {
        // Benign layout timing exception during rapid container transitions
      }
    }
  });
})();
