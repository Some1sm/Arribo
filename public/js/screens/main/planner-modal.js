/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  cancelPlannerRequests() {
    this._plannerRouteSeq = (this._plannerRouteSeq || 0) + 1;
    this._plannerRouteReq?.cancel();
    if (Array.isArray(this._plannerCancelFns)) {
      for (const fn of this._plannerCancelFns) fn();
    }
  },

  closePlannerModal() {
    this.cancelPlannerRequests();
    this._closeModalBackdrop(document.getElementById('planner-modal-backdrop'));
  },

  setupPlannerEvents() {
    const modal = document.getElementById('planner-modal-backdrop');
    const openBtns = [document.getElementById('btn-header-planner'), document.getElementById('btn-hero-planner')];
    const closeBtn = document.getElementById('planner-modal-close-btn');
    const swapBtn = document.getElementById('btn-planner-swap');
    const submitBtn = document.getElementById('btn-planner-submit');
    const originInput = document.getElementById('planner-origin-input');
    const destInput = document.getElementById('planner-dest-input');
    const originGeoBtn = document.getElementById('btn-planner-origin-geo');
    const resultsContainer = document.getElementById('planner-results-container');
    this._plannerCancelFns = [];

    openBtns.forEach(b => {
      if (b && b.tagName !== 'A') {
        b.addEventListener('click', (e) => {
          e.preventDefault();
          this._openModalBackdrop(modal, originInput, { onClose: () => this.closePlannerModal() });
        });
      }
    });

    closeBtn?.addEventListener('click', () => {
      this.closePlannerModal();
    });

    const backToPlannerBtn = document.getElementById('btn-itinerary-back-to-planner');
    const closeItineraryBtn = document.getElementById('btn-itinerary-close');
    const floatingBar = document.getElementById('itinerary-floating-bar');

    backToPlannerBtn?.addEventListener('click', () => {
      this._openModalBackdrop(modal, originInput, { onClose: () => this.closePlannerModal() });
    });

    closeItineraryBtn?.addEventListener('click', () => {
      if (floatingBar) floatingBar.classList.remove('active');
      const busCounter = document.getElementById('map-bus-counter-tag');
      if (busCounter) busCounter.style.display = '';
      const mapTitle = document.getElementById('map-line-title');
      if (mapTitle && this._savedMapTitle) mapTitle.textContent = this._savedMapTitle;
      if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
        this.mapController.clearItinerary();
      }
      this.refreshAllData(false);
    });

    modal?.addEventListener('click', (e) => {
      if (e.target === modal) this.closePlannerModal();
    });

    swapBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      if (Array.isArray(this._plannerCancelFns)) {
        for (const fn of this._plannerCancelFns) fn();
      }
      if (originInput && destInput) {
        const tmp = originInput.value;
        originInput.value = destInput.value;
        destInput.value = tmp;
        const tmpCoords = this._plannerOriginCoords;
        this._plannerOriginCoords = this._plannerDestCoords;
        this._plannerDestCoords = tmpCoords;
        const tmpGps = this._plannerOriginIsGps;
        this._plannerOriginIsGps = this._plannerDestIsGps;
        this._plannerDestIsGps = tmpGps;
      }
    });

    originGeoBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      const showModalGeoError = (msg) => {
        if (resultsContainer) {
          resultsContainer.innerHTML = `<div class="planner-error-box" role="alert"><div class="planner-error-desc">${this.esc(msg)}</div></div>`;
        }
        window.TransitUtils?.announceStatus?.(msg, 'assertive');
        if (originInput && typeof originInput.focus === 'function') originInput.focus();
      };
      if (!navigator.geolocation) {
        showModalGeoError(window.TransitUtils.t('plannerModal.geoUnsupported'));
        return;
      }
      originGeoBtn.textContent = '⌛ ...';
      navigator.geolocation.getCurrentPosition(
        (pos) => {
          this._plannerOriginCoords = { lat: pos.coords.latitude, lon: pos.coords.longitude };
          this._plannerOriginIsGps = true;
          if (originInput) originInput.value = window.TransitUtils.t('plannerModal.myLocation');
          originGeoBtn.textContent = '📍 GPS';
        },
        () => {
          originGeoBtn.textContent = '📍 GPS';
          showModalGeoError(window.TransitUtils.t('plannerModal.geoError'));
        },
        { timeout: 8000 }
      );
    });

    submitBtn?.addEventListener('click', async (e) => {
      e.preventDefault();
      const origin = originInput?.value?.trim();
      const dest = destInput?.value?.trim();
      if (!origin || !dest) {
        alert(window.TransitUtils.t('plannerModal.missingInputs'));
        return;
      }

      if (Array.isArray(this._plannerCancelFns)) {
        for (const fn of this._plannerCancelFns) fn();
      }

      if (resultsContainer) {
        resultsContainer.innerHTML = `<div style="text-align:center; padding:2rem;"><span class="loading-spinner-inline"></span> ${this.esc(window.TransitUtils.t('plannerModal.calculating'))}</div>`;
      }

      const fromQuery = originInput?.dataset?.stopId || origin.replace(/\s*\([^)]*\)$/, '').trim();
      const toQuery = destInput?.dataset?.stopId || dest.replace(/\s*\([^)]*\)$/, '').trim();
      let url = `/api/mataro/plan?from=${encodeURIComponent(fromQuery)}&to=${encodeURIComponent(toQuery)}&fromName=${encodeURIComponent(origin)}&toName=${encodeURIComponent(dest)}`;
      if (originInput?.dataset?.lat && originInput?.dataset?.lon) {
        url += `&fromLat=${originInput.dataset.lat}&fromLon=${originInput.dataset.lon}`;
      } else if (this._plannerOriginCoords && (this._plannerOriginIsGps || origin === window.TransitUtils.t('plannerModal.myLocation'))) {
        url += `&fromLat=${this._plannerOriginCoords.lat}&fromLon=${this._plannerOriginCoords.lon}`;
      }
      if (destInput?.dataset?.lat && destInput?.dataset?.lon) {
        url += `&toLat=${destInput.dataset.lat}&toLon=${destInput.dataset.lon}`;
      } else if (this._plannerDestCoords && (this._plannerDestIsGps || dest === window.TransitUtils.t('plannerModal.myLocation'))) {
        url += `&toLat=${this._plannerDestCoords.lat}&toLon=${this._plannerDestCoords.lon}`;
      }

      this._plannerRouteReq ||= this._createRequest();
      const reqSeq = (this._plannerRouteSeq = (this._plannerRouteSeq || 0) + 1);

      try {
        const res = await this._plannerRouteReq.json(url, { parseErrorBody: true });
        if (this._plannerRouteSeq !== reqSeq || (modal && !modal.classList.contains('active'))) return;

        if (!res.success || !res.itineraries || res.itineraries.length === 0) {
          if (resultsContainer) {
            resultsContainer.innerHTML = `
              <div style="text-align:center; padding:2rem; color:var(--text-secondary);">
                <div style="font-size:1.8rem; margin-bottom:0.4rem;">🔍</div>
                <div style="font-weight:700; color:var(--text-primary); margin-bottom:0.25rem;">${this.esc(window.TransitUtils.t('plannerModal.noRouteTitle'))}</div>
                <div style="font-size:0.85rem; max-width:340px; margin:0 auto;">${this.esc(res.message || res.error || window.TransitUtils.t('plannerModal.noRouteDefault'))}</div>
                <div style="font-size:0.75rem; color:var(--text-muted); margin-top:0.4rem;">${this.esc(window.TransitUtils.t('plannerModal.noRouteTip'))}</div>
              </div>
            `;
          }
          return;
        }

        this.renderPlannerResults(res.itineraries, res.originStop, res.destStop);
      } catch (err) {
        if (err?.name === 'AbortError') return;
        if (this._plannerRouteSeq !== reqSeq || (modal && !modal.classList.contains('active'))) return;

        let errTitle = window.TransitUtils.t('plannerModal.errConnectTitle');
        let errDetail = window.TransitUtils.t('plannerModal.errConnectDetail');

        if (!navigator.onLine) {
          errTitle = window.TransitUtils.t('plannerModal.errOfflineTitle');
          errDetail = window.TransitUtils.t('plannerModal.errOfflineDetail');
        } else if (err.name === 'TypeError' && String(err.message).toLowerCase().includes('fetch')) {
          errTitle = window.TransitUtils.t('plannerModal.errUnavailableTitle');
          errDetail = window.TransitUtils.t('plannerModal.errUnavailableDetail');
        } else if (err.body && (err.body.error || err.body.message)) {
          errDetail = err.body.error || err.body.message;
        } else if (err.status) {
          errDetail = window.TransitUtils.t('plannerModal.httpError', { status: err.status });
        } else if (err.message) {
          errDetail = err.message;
        }

        if (resultsContainer) {
          resultsContainer.innerHTML = `
            <div class="planner-error-card planner-error-card--compact">
              <div class="planner-error-emoji">⚠️</div>
              <div class="planner-error-title">${this.esc(errTitle)}</div>
              <div class="planner-error-desc">${this.esc(errDetail)}</div>
            </div>
          `;
        }
      }
    });

    this.setupPlannerAutocomplete(originInput, 'planner-origin-dropdown', () => {
      this._plannerOriginCoords = null;
      this._plannerOriginIsGps = false;
    });
    this.setupPlannerAutocomplete(destInput, 'planner-dest-dropdown', () => {
      this._plannerDestCoords = null;
      this._plannerDestIsGps = false;
    });
  },

  setupPlannerAutocomplete(inputEl, dropdownId, onSelect) {
    if (!inputEl) return null;
    const dropdown = document.getElementById(dropdownId);
    if (!dropdown) return null;
    let debounceTimer = null;
    const acReq = this._createRequest();
    let acSeq = 0;

    const cancelPending = () => {
      clearTimeout(debounceTimer);
      debounceTimer = null;
      acSeq++;
      acReq.cancel();
    };

    this._plannerCancelFns ||= [];
    this._plannerCancelFns.push(cancelPending);

    const selectItem = (item) => {
      if (!item) return;
      cancelPending();
      const isStreet = item.getAttribute('data-type') === 'street';
      const id = item.getAttribute('data-id');
      const name = item.getAttribute('data-name');
      const direction = item.getAttribute('data-direction');
      const lat = item.getAttribute('data-lat');
      const lon = item.getAttribute('data-lon');
      const nearestId = item.getAttribute('data-nearest-id');

      if (isStreet) {
        const streetCoords = window.TransitUtils.parseCoordPair(lat, lon);
        inputEl.value = name;
        inputEl.dataset.stopId = nearestId || '';
        inputEl.dataset.lat = streetCoords ? String(streetCoords.lat) : '';
        inputEl.dataset.lon = streetCoords ? String(streetCoords.lon) : '';
        delete inputEl.dataset.direction;
      } else {
        const stopCoords = window.TransitUtils.parseCoordPair(lat, lon);
        inputEl.value = direction ? `${name} (${direction})` : name;
        inputEl.dataset.stopId = id;
        inputEl.dataset.direction = direction || '';
        if (stopCoords) {
          inputEl.dataset.lat = String(stopCoords.lat);
          inputEl.dataset.lon = String(stopCoords.lon);
        } else {
          delete inputEl.dataset.lat;
          delete inputEl.dataset.lon;
        }
      }
      if (onSelect) onSelect({ id, name, direction, isStreet, lat, lon });
    };

    const combobox = window.TransitUtils?.attachCombobox
      ? window.TransitUtils.attachCombobox({
          input: inputEl,
          listbox: dropdown,
          optionSelector: '.planner-dropdown-item[data-name]',
          activeClass: 'is-active',
          useDisplayToggle: true,
          selectFirstOnEnter: false,
          onSelect: selectItem
        })
      : null;

    const closeDropdown = (clearStatus = false) => {
      if (combobox) combobox.close({ clearStatus });
      else dropdown.style.display = 'none';
    };

    inputEl.addEventListener('input', () => {
      cancelPending();
      delete inputEl.dataset.stopId;
      delete inputEl.dataset.direction;
      delete inputEl.dataset.lat;
      delete inputEl.dataset.lon;
      const q = inputEl.value.trim().toLowerCase();
      if (!q || q.length < 2) {
        dropdown.innerHTML = '';
        closeDropdown(true);
        return;
      }

      const reqSeq = ++acSeq;
      const reqQuery = q;
      debounceTimer = setTimeout(async () => {
        if (acSeq !== reqSeq || inputEl.value.trim().toLowerCase() !== reqQuery) return;
        const seen = new Set();
        const matches = [];

        const pois = [
          { name: 'Estació Rodalies Mataró (Renfe)', id: '1016', directionText: window.TransitUtils.t('plannerModal.poiRail') },
          { name: 'Plaça de les Tereses (Centre)', id: '1060', directionText: window.TransitUtils.t('plannerModal.poiCentre') },
          { name: 'Hospital de Mataró', id: '1001', directionText: window.TransitUtils.t('plannerModal.poiHospital') },
          { name: 'Mataró Parc (Centre Comercial)', id: '1002', directionText: window.TransitUtils.t('plannerModal.poiMall') },
          { name: 'TecnoCampus Mataró', id: '1080', directionText: window.TransitUtils.t('plannerModal.poiCampus') },
          { name: 'Parc Central', id: '1015', directionText: 'Parc Central' }
        ];

        for (const poi of pois) {
          if (poi.name.toLowerCase().includes(q)) {
            matches.push({ name: poi.name, id: poi.id, isPoi: true, directionText: poi.directionText });
            seen.add(poi.id);
          }
        }

        try {
          const res = await acReq.json(`/api/search/stops?q=${encodeURIComponent(q)}`);
          if (acSeq !== reqSeq || inputEl.value.trim().toLowerCase() !== reqQuery) return;
          const stops = Array.isArray(res.stops)
            ? res.stops
            : (Array.isArray(res.results)
                ? res.results.filter(r => r.type === 'stop').map(r => ({ id: r.stopId || r.code, name: r.stopName, code: r.code || r.stopId, directionText: r.directionText, lat: r.lat, lon: r.lon }))
                : []);

          for (const s of stops) {
            const sId = String(s.id || s.code || '');
            const sName = String(s.name || s.stopName || '');
            if (!seen.has(sId)) {
              seen.add(sId);
              matches.push({ name: sName, id: sId, directionText: s.directionText || '', lat: s.lat, lon: s.lon, type: 'stop' });
              if (matches.length >= 6) break;
            }
          }

          if (Array.isArray(res.streets)) {
            for (const st of res.streets.slice(0, 4)) {
              matches.push({
                name: st.name,
                id: st.id,
                isStreet: true,
                lat: st.lat,
                lon: st.lon,
                nearestId: st.nearestStop?.id,
                subtitle: st.subtitle,
                cityName: st.cityName,
                type: 'street'
              });
            }
          }
        } catch (err) {
          if (err?.name === 'AbortError') return;
        }

        if (acSeq !== reqSeq || inputEl.value.trim().toLowerCase() !== reqQuery) return;

        if (matches.length === 0) {
          const emptyMsg = window.TransitUtils.t('plan.noStopsOrStreets');
          dropdown.innerHTML = `<div class="planner-dropdown-empty">${this.esc(emptyMsg)}</div>`;
          if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
          else dropdown.style.display = 'block';
          return;
        }

        dropdown.innerHTML = matches.map(m => {
          if (m.isStreet) {
            return `
              <div class="planner-dropdown-item" data-id="${this.esc(m.id)}" data-name="${this.esc(m.name)}" data-type="street" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(m.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(m.lon))}" data-nearest-id="${this.esc(m.nearestId || '')}">
                <div class="planner-item-main">
                  <span class="planner-item-title"><span class="planner-item-icon planner-item-icon--street" aria-hidden="true">🛣️</span> <strong>${this.esc(m.name)}</strong></span>
                  <span class="planner-item-sub planner-item-sub--indent">${this.esc(m.subtitle || window.TransitUtils.t('plannerModal.streetIn', { city: m.cityName || 'Mataró' }))}</span>
                </div>
                <span class="planner-item-badge planner-item-badge--street-modal">${this.esc(window.TransitUtils.t('plannerModal.streetBadge'))}</span>
              </div>
            `;
          }
          return `
            <div class="planner-dropdown-item" data-id="${this.esc(m.id)}" data-name="${this.esc(m.name)}" data-direction="${this.esc(m.directionText || '')}" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(m.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(m.lon))}">
              <div class="planner-item-main">
                <span class="planner-item-title"><span class="planner-item-icon" aria-hidden="true">${m.isPoi ? '📍' : '🚏'}</span> <strong>${this.esc(m.name)}</strong></span>
                ${m.directionText ? `
                  <span class="planner-item-dir"><span aria-hidden="true">➔</span> ${this.esc(m.directionText)}</span>
                ` : ''}
              </div>
              <span class="planner-item-code-plain">#${this.esc(m.id)}</span>
            </div>
          `;
        }).join('');
        if (combobox) combobox.open({ announce: true });
        else dropdown.style.display = 'block';
      }, 120);
    });

    return combobox;
  },

  renderPlannerResults(itineraries, originStop, destStop) {
    const container = document.getElementById('planner-results-container');
    if (!container) return;

    this._lastPlannedItineraries = itineraries;
    this._lastPlannerOrigin = originStop;
    this._lastPlannerDest = destStop;

    if (!Array.isArray(itineraries) || itineraries.length === 0) {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(window.TransitUtils.t('plannerModal.noCombo'))}</div>`;
      return;
    }

    const origName = originStop ? originStop.name : '';
    const destName = destStop ? destStop.name : '';

    container.innerHTML = `
      <div style="display:flex; justify-content:space-between; align-items:center; margin-bottom:10px; padding:0 4px;">
        <span style="font-size:0.8rem; font-weight:700; color:var(--text-muted);">${this.esc(window.TransitUtils.t(itineraries.length === 1 ? 'plannerModal.optionOne' : 'plannerModal.optionMany', { n: itineraries.length }))}</span>
        <a href="/plan?from=${encodeURIComponent(origName)}&to=${encodeURIComponent(destName)}" target="_blank" rel="noopener noreferrer" class="maps-link" style="font-size:0.75rem; text-decoration:none; display:inline-flex; align-items:center; gap:4px;" title="${this.esc(window.TransitUtils.t('plannerModal.fullPageTitle'))}">
          <span>${this.esc(window.TransitUtils.t('plannerModal.fullPage'))}</span>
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
      const waitText = Number.isFinite(waitMin) ? window.TransitUtils.t('plannerModal.leavesIn', { min: waitMin }) : '';
      const isWalkApprox = (w) => Boolean(w && (w.isApproximate || w.approximate || w.geometrySource === 'approximate'));

      return `
        <div class="planner-itinerary-card" data-itinerary-idx="${idx}">
          <button type="button" class="planner-itinerary-select-btn" data-itinerary-idx="${idx}" title="${this.esc(window.TransitUtils.t('plannerModal.cardTitle'))}">
            <span class="planner-card-header">
              <span class="planner-total-duration">
                <span>⏱️ ~${it.totalDurationMins} min</span>
                <span style="font-size:0.85rem; font-weight:600; color:var(--text-secondary);">${this.esc(waitText)}</span>
              </span>
              <span class="${isDirect ? 'planner-tag-direct' : 'planner-tag-transfer'}">
                ${this.esc(isDirect ? window.TransitUtils.t('plannerModal.directRoute') : window.TransitUtils.t('plannerModal.oneTransfer'))}
              </span>
            </span>
          </button>

          <div class="planner-legs-flow">
            ${it.walkToFirstStop && it.walkToFirstStop.distanceMeters > 15 ? `
              <div style="display:flex; align-items:center; gap:8px; padding:3px 0 5px 0; color:var(--text-secondary); font-size:0.8rem; border-bottom:1px dashed var(--border-subtle); margin-bottom:5px;">
                <span style="font-size:1rem; line-height:1;">🚶</span>
                <div>
                  <span>${this.esc(window.TransitUtils.t('plan.walkFrom', { name: (it.walkToFirstStop.fromName && !/^\d+$/.test(it.walkToFirstStop.fromName.trim())) ? it.walkToFirstStop.fromName : (origName || window.TransitUtils.t('plan.originFallback')) }))}</span>
                  <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${this.esc(window.TransitUtils.t(isWalkApprox(it.walkToFirstStop) ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkToFirstStop.walkingMinutes, dist: `${it.walkToFirstStop.distanceMeters} m` }))}</span>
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
                  <span>${this.esc(window.TransitUtils.t(isWalkApprox(it.transferWalk) ? 'plan.transferWalkToApprox' : 'plan.transferWalkTo', { stop: leg.fromStop.name, min: it.transferWalk.walkingMinutes, dist: `${it.transferWalk.distanceMeters} m` }))}</span>
                </div>
              ` : ''}
              <div class="planner-leg-item">
                <div>
                  <div style="display:flex; align-items:center; justify-content:space-between; gap:6px; margin-bottom:2px;">
                    <div style="display:flex; align-items:center; gap:6px;">
                      <span class="planner-leg-badge" style="background:${window.TransitUtils.safeCssColor(leg.lineColor, '#009485')};">
                        ${this.esc(leg.lineCode)}
                      </span>
                      <span style="font-size:0.82rem; font-weight:700; color:var(--text-primary);">
                        ${destText ? this.esc(window.TransitUtils.t('plan.towards', { dest: destText })) : ''}
                      </span>
                    </div>
                    ${leg.departureTime && leg.departureTime !== 'En breu' ? `
                      <span class="planner-status-badge ${leg.isRealTime ? 'is-live' : 'is-scheduled'}">
                        🕐 ${this.esc(leg.departureTime)}${this.esc(leg.isRealTime ? window.TransitUtils.t('plan.legLive') : window.TransitUtils.t('plan.legTimetable'))}
                      </span>
                    ` : ''}
                  </div>
                  <div style="font-size:0.82rem; color:var(--text-secondary); margin-top:2px;">
                    🟢 ${this.esc(window.TransitUtils.t('plan.boardAt', { stop: leg.fromStop.name }))}
                  </div>
                  <div style="font-size:0.82rem; color:var(--text-secondary);">
                    ${lIdx === it.legs.length - 1 ? '🏁' : '🔄'} ${this.esc(window.TransitUtils.t(stopsN === 1 ? 'plan.alightAtOne' : 'plan.alightAtMany', { stop: leg.toStop.name, n: stopsN, min: legMins }))}
                  </div>
                </div>
              </div>
            `;
            }).join('')}

            ${it.walkFromLastStop && it.walkFromLastStop.distanceMeters > 15 ? `
              <div style="display:flex; align-items:center; gap:8px; padding:5px 0 2px 0; color:var(--text-secondary); font-size:0.8rem; border-top:1px dashed var(--border-subtle); margin-top:5px;">
                <span style="font-size:1rem; line-height:1;">🚶</span>
                <div>
                  <span>${this.esc(window.TransitUtils.t('plan.walkTo', { name: (it.walkFromLastStop.toName && !/^\d+$/.test(it.walkFromLastStop.toName.trim())) ? it.walkFromLastStop.toName : (destName || window.TransitUtils.t('plan.destFallback')) }))}</span>
                  <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${this.esc(window.TransitUtils.t(isWalkApprox(it.walkFromLastStop) ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkFromLastStop.walkingMinutes, dist: `${it.walkFromLastStop.distanceMeters} m` }))}</span>
                </div>
              </div>
            ` : ''}
          </div>

          <div style="display:flex; justify-content:space-between; align-items:center; margin-top:0.75rem; border-top:1px solid var(--border-subtle); padding-top:0.6rem;">
            <span style="font-size:0.75rem; color:var(--text-muted); font-weight:600;">${this.esc(window.TransitUtils.t('plannerModal.clickMap'))}</span>
            <button type="button" class="btn-primary btn-view-itinerary-map" data-itinerary-idx="${idx}" style="padding:0.35rem 0.8rem; font-size:0.82rem;">
              <span>${this.esc(window.TransitUtils.t('plannerModal.viewMapBtn'))}</span>
            </button>
          </div>
        </div>
      `;
    }).join('');

    container.querySelectorAll('.planner-itinerary-card').forEach(card => {
      card.addEventListener('click', () => {
        const idx = parseInt(card.getAttribute('data-itinerary-idx'), 10);
        const origName = this._lastPlannerOrigin ? this._lastPlannerOrigin.name : (document.getElementById('planner-origin-input')?.value || '');
        const destName = this._lastPlannerDest ? this._lastPlannerDest.name : (document.getElementById('planner-dest-input')?.value || '');
        // Navigate directly to the dedicated /plan page without confusion!
        window.location.href = `/plan?from=${encodeURIComponent(origName)}&to=${encodeURIComponent(destName)}&itin=${idx}`;
      });
    });
  },

  setupTrafficEvents() {
    const trafficBtn = document.getElementById('btn-map-toggle-traffic');
    if (!trafficBtn) return;

    trafficBtn.addEventListener('click', async (e) => {
      e.preventDefault();
      this.isTrafficVisible = !this.isTrafficVisible;
      trafficBtn.classList.toggle('active', this.isTrafficVisible);

      if (!this.isTrafficVisible) {
        this.mapController?.toggleTrafficHeatmap(false);
        return;
      }

      if (this.activeLineId) {
        this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
        if (this._scheduleData) this.renderLineSchedule?.();
      }
      if (!this.activeLineId) {
        this.mapController?.toggleTrafficHeatmap(false);
        trafficBtn.classList.remove('active');
        return;
      }

      // Traffic segments are measured from Mataró's buses only.
      if (window.TransitUtils?.isRailLineId?.(this.activeLineId)) {
        trafficBtn.classList.remove('active');
        return;
      }

      const targetLineId = this.activeLineId;
      const targetDir = this.activeDirection || '0';
      this._trafficAbort?.abort();
      this._trafficAbort = new AbortController();
      try {
        const res = await fetch(`/api/mataro/line/${encodeURIComponent(targetLineId)}/traffic?direction=${encodeURIComponent(targetDir)}`, { signal: this._trafficAbort.signal }).then(r => r.json());
        if (!trafficBtn.classList.contains('active') || this.activeLineId !== targetLineId || (this.activeDirection || '0') !== targetDir) return;
        if (res.success && Array.isArray(res.segments)) {
          this.mapController?.toggleTrafficHeatmap(true, res.segments);
        }
      } catch (err) {
        if (err?.name === 'AbortError') return;
        console.warn('Traffic fetch error:', err);
      }
    });
  },

  setupProximityAlarmEvents() {
    const dismissBtn = document.getElementById('btn-alarm-dismiss');
    dismissBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      this.dismissProximityAlert();
    });
  },

  toggleProximityAlarm(stop) {
    if (!stop || !stop.id) return;
    const sId = String(stop.id);

    if (this.activeProximityAlarm && this.activeProximityAlarm.stopId === sId) {
      this.clearProximityAlarm();
      const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
      const alarmBtnText = document.getElementById('modal-alarm-btn-text');
      if (alarmBtn) alarmBtn.classList.remove('active');
      if (alarmBtnText) alarmBtnText.textContent = window.TransitUtils.t('modal.alarmOff');
      return;
    }

    // Clear any prior geolocation watch before starting a new stop alarm.
    if (this.activeProximityAlarm || this.alarmWatchId !== null && this.alarmWatchId !== undefined) {
      this.clearProximityAlarm();
    }

    if (typeof Notification !== 'undefined' && Notification.permission !== 'granted' && Notification.permission !== 'denied') {
      Notification.requestPermission();
    }

    this.activeProximityAlarm = {
      stopId: sId,
      stopName: stop.name || window.TransitUtils.t('stop.fallbackName'),
      lat: stop.lat,
      lon: stop.lon
    };

    const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
    const alarmBtnText = document.getElementById('modal-alarm-btn-text');
    if (alarmBtn) alarmBtn.classList.add('active');
    if (alarmBtnText) alarmBtnText.textContent = window.TransitUtils.t('modal.alarmOn');

    if (navigator.geolocation) {
      this.alarmWatchId = navigator.geolocation.watchPosition(
        (pos) => {
          if (!this.activeProximityAlarm) return;
          const userLat = pos.coords.latitude;
          const userLon = pos.coords.longitude;
          if (stop.lat && stop.lon) {
            const dist = this.calculateDistMeters(userLat, userLon, stop.lat, stop.lon);
            if (dist < 350) {
              this.triggerProximityAlert(this.activeProximityAlarm);
            }
          }
        },
        () => {},
        { enableHighAccuracy: true, timeout: 10000, maximumAge: 5000 }
      );
    }
  },

  calculateDistMeters(lat1, lon1, lat2, lon2) {
    const R = 6371000;
    const dLat = (lat2 - lat1) * Math.PI / 180;
    const dLon = (lon2 - lon1) * Math.PI / 180;
    const a = Math.sin(dLat / 2) * Math.sin(dLat / 2) +
              Math.cos(lat1 * Math.PI / 180) * Math.cos(lat2 * Math.PI / 180) *
              Math.sin(dLon / 2) * Math.sin(dLon / 2);
    return R * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
  },

  triggerProximityAlert(stop) {
    if (navigator.vibrate) {
      try {
        navigator.vibrate([400, 200, 400, 200, 800, 200, 800]);
      } catch {}
    }

    this.playChime();

    const alertModal = document.getElementById('alarm-alert-backdrop');
    const stopNameEl = document.getElementById('alarm-alert-stop-name');
    const stopLabel = stop.stopName || stop.name || window.TransitUtils.t('alarm.yourStop');
    if (stopNameEl) stopNameEl.textContent = stopLabel;
    if (alertModal) {
      const dismissBtn = document.getElementById('btn-alarm-dismiss');
      this._openModalBackdrop(alertModal, dismissBtn, {
        onClose: () => this.dismissProximityAlert()
      });
    }

    if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
      try {
        new Notification(window.TransitUtils.t('alarm.notifTitle'), {
          body: window.TransitUtils.t('alarm.notifBody', { stop: stopLabel }),
          icon: '/favicon.ico'
        });
      } catch {}
    }

    this.clearProximityAlarm();
  },

  dismissProximityAlert() {
    const alertModal = document.getElementById('alarm-alert-backdrop');
    if (alertModal) this._closeModalBackdrop(alertModal);
  },

  clearProximityAlarm() {
    if (this.alarmWatchId !== null && navigator.geolocation) {
      navigator.geolocation.clearWatch(this.alarmWatchId);
      this.alarmWatchId = null;
    }
    this.activeProximityAlarm = null;
  }
  });
})();
