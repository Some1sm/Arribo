// Arribo! — Inline journey planner modal (lazy-loaded)
(function () {
  'use strict';
  if (typeof TransitApp === 'undefined') return;

  Object.assign(TransitApp.prototype, {
  _plannerModuleLoaded: true,

  setupPlannerEvents() {
    const modal = document.getElementById('planner-modal-backdrop');
    const closeBtn = document.getElementById('planner-modal-close-btn');
    const swapBtn = document.getElementById('btn-planner-swap');
    const submitBtn = document.getElementById('btn-planner-submit');
    const originInput = document.getElementById('planner-origin-input');
    const destInput = document.getElementById('planner-dest-input');
    const originGeoBtn = document.getElementById('btn-planner-origin-geo');
    const resultsContainer = document.getElementById('planner-results-container');

    closeBtn?.addEventListener('click', () => {
      this._closeModalBackdrop(modal);
    });

    const closeItineraryBtn = document.getElementById('btn-itinerary-close');
    const floatingBar = document.getElementById('itinerary-floating-bar');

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
      if (e.target === modal) modal.classList.remove('active');
    });

    swapBtn?.addEventListener('click', (e) => {
      e.preventDefault();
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
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      if (!navigator.geolocation) {
        alert(t('plannerModal.geoUnsupported'));
        return;
      }
      originGeoBtn.textContent = '⌛ ...';
      navigator.geolocation.getCurrentPosition(
        (pos) => {
          this._plannerOriginCoords = { lat: pos.coords.latitude, lon: pos.coords.longitude };
          this._plannerOriginIsGps = true;
          if (originInput) originInput.value = t('plannerModal.myLocation');
          originGeoBtn.textContent = '📍 GPS';
        },
        () => {
          originGeoBtn.textContent = '📍 GPS';
          alert(t('plannerModal.geoError'));
        },
        { timeout: 8000 }
      );
    });

    submitBtn?.addEventListener('click', async (e) => {
      e.preventDefault();
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      const origin = originInput?.value?.trim();
      const dest = destInput?.value?.trim();
      if (!origin || !dest) {
        alert(t('plannerModal.missingInputs'));
        return;
      }

      if (resultsContainer) {
        resultsContainer.innerHTML = `<div style="text-align:center; padding:2rem;"><span class="loading-spinner-inline"></span> ${this.esc(t('plannerModal.calculating'))}</div>`;
      }

      const fromQuery = originInput?.dataset?.stopId || origin.replace(/\s*\([^)]*\)$/, '').trim();
      const toQuery = destInput?.dataset?.stopId || dest.replace(/\s*\([^)]*\)$/, '').trim();
      let url = `/api/mataro/plan?from=${encodeURIComponent(fromQuery)}&to=${encodeURIComponent(toQuery)}&fromName=${encodeURIComponent(origin)}&toName=${encodeURIComponent(dest)}`;
      if (originInput?.dataset?.lat && originInput?.dataset?.lon) {
        url += `&fromLat=${originInput.dataset.lat}&fromLon=${originInput.dataset.lon}`;
      } else if (this._plannerOriginCoords && (this._plannerOriginIsGps || origin === t('plannerModal.myLocation'))) {
        url += `&fromLat=${this._plannerOriginCoords.lat}&fromLon=${this._plannerOriginCoords.lon}`;
      }
      if (destInput?.dataset?.lat && destInput?.dataset?.lon) {
        url += `&toLat=${destInput.dataset.lat}&toLon=${destInput.dataset.lon}`;
      } else if (this._plannerDestCoords && (this._plannerDestIsGps || dest === t('plannerModal.myLocation'))) {
        url += `&toLat=${this._plannerDestCoords.lat}&toLon=${this._plannerDestCoords.lon}`;
      }

      try {
        const fetchRes = await fetch(url);
        if (!fetchRes.ok) {
          let serverMsg = t('plannerModal.httpError', { status: fetchRes.status });
          try {
            const errBody = await fetchRes.json();
            if (errBody.error) serverMsg = errBody.error;
          } catch {}
          throw new Error(serverMsg);
        }

        const res = await fetchRes.json();
        if (!res.success || !res.itineraries || res.itineraries.length === 0) {
          if (resultsContainer) {
            resultsContainer.innerHTML = `
              <div style="text-align:center; padding:2rem; color:var(--text-secondary);">
                <div style="font-size:1.8rem; margin-bottom:0.4rem;">🔍</div>
                <div style="font-weight:700; color:var(--text-primary); margin-bottom:0.25rem;">${this.esc(t('plannerModal.noRouteTitle'))}</div>
                <div style="font-size:0.85rem; max-width:340px; margin:0 auto;">${this.esc(res.message || res.error || t('plannerModal.noRouteDefault'))}</div>
                <div style="font-size:0.75rem; color:var(--text-muted); margin-top:0.4rem;">${this.esc(t('plannerModal.noRouteTip'))}</div>
              </div>
            `;
          }
          return;
        }

        this.renderPlannerResults(res.itineraries, res.originStop, res.destStop);
      } catch (err) {
        let errTitle = t('plannerModal.errConnectTitle');
        let errDetail = t('plannerModal.errConnectDetail');

        if (!navigator.onLine) {
          errTitle = t('plannerModal.errOfflineTitle');
          errDetail = t('plannerModal.errOfflineDetail');
        } else if (err.name === 'TypeError' && String(err.message).toLowerCase().includes('fetch')) {
          errTitle = t('plannerModal.errUnavailableTitle');
          errDetail = t('plannerModal.errUnavailableDetail');
        } else if (err.message) {
          errDetail = err.message;
        }

        if (resultsContainer) {
          resultsContainer.innerHTML = `
            <div style="padding:1.5rem; text-align:center; color:var(--text-secondary); background:rgba(239, 68, 68, 0.06); border:1px solid rgba(239, 68, 68, 0.2); border-radius:10px; margin:1rem 0;">
              <div style="font-size:1.8rem; margin-bottom:0.4rem;">⚠️</div>
              <div style="font-weight:700; color:#ef4444; margin-bottom:0.25rem;">${this.esc(errTitle)}</div>
              <div style="font-size:0.85rem; line-height:1.4; max-width:340px; margin:0 auto;">${this.esc(errDetail)}</div>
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

    const selectItem = (item) => {
      if (!item) return;
      const isStreet = item.getAttribute('data-type') === 'street';
      const id = item.getAttribute('data-id');
      const name = item.getAttribute('data-name');
      const direction = item.getAttribute('data-direction');
      const lat = item.getAttribute('data-lat');
      const lon = item.getAttribute('data-lon');
      const nearestId = item.getAttribute('data-nearest-id');

      if (isStreet) {
        inputEl.value = name;
        inputEl.dataset.stopId = nearestId || '';
        inputEl.dataset.lat = lat || '';
        inputEl.dataset.lon = lon || '';
        delete inputEl.dataset.direction;
      } else {
        inputEl.value = direction ? `${name} (${direction})` : name;
        inputEl.dataset.stopId = id;
        inputEl.dataset.direction = direction || '';
        if (lat && lon) {
          inputEl.dataset.lat = lat;
          inputEl.dataset.lon = lon;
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
      clearTimeout(debounceTimer);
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

      debounceTimer = setTimeout(async () => {
        const seen = new Set();
        const matches = [];

        const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
        const pois = [
          { name: 'Estació Rodalies Mataró (Renfe)', id: '1016', directionText: t('plannerModal.poiRail') },
          { name: 'Plaça de les Tereses (Centre)', id: '1060', directionText: t('plannerModal.poiCentre') },
          { name: 'Hospital de Mataró', id: '1001', directionText: t('plannerModal.poiHospital') },
          { name: 'Mataró Parc (Centre Comercial)', id: '1002', directionText: t('plannerModal.poiMall') },
          { name: 'TecnoCampus Mataró', id: '1080', directionText: t('plannerModal.poiCampus') },
          { name: 'Parc Central', id: '1015', directionText: 'Parc Central' }
        ];

        for (const poi of pois) {
          if (poi.name.toLowerCase().includes(q)) {
            matches.push({ name: poi.name, id: poi.id, isPoi: true, directionText: poi.directionText });
            seen.add(poi.id);
          }
        }

        try {
          const res = await fetch(`/api/search/stops?q=${encodeURIComponent(q)}`).then(r => r.json());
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
        } catch {}

        if (matches.length === 0) {
          const emptyMsg = t('plan.noStopsOrStreets');
          dropdown.innerHTML = `<div class="planner-dropdown-empty">${this.esc(emptyMsg)}</div>`;
          if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
          else dropdown.style.display = 'block';
          return;
        }

        dropdown.innerHTML = matches.map(m => {
          if (m.isStreet) {
            return `
              <div class="planner-dropdown-item" data-id="${this.esc(m.id)}" data-name="${this.esc(m.name)}" data-type="street" data-lat="${m.lat}" data-lon="${m.lon}" data-nearest-id="${this.esc(m.nearestId || '')}">
                <div class="planner-item-main">
                  <span class="planner-item-title"><span class="planner-item-icon planner-item-icon--street" aria-hidden="true">🛣️</span> <strong>${this.esc(m.name)}</strong></span>
                  <span class="planner-item-sub planner-item-sub--indent">${this.esc(m.subtitle || t('plannerModal.streetIn', { city: m.cityName || 'Mataró' }))}</span>
                </div>
                <span class="planner-item-badge planner-item-badge--street-modal">${this.esc(t('plannerModal.streetBadge'))}</span>
              </div>
            `;
          }
          return `
            <div class="planner-dropdown-item" data-id="${this.esc(m.id)}" data-name="${this.esc(m.name)}" data-direction="${this.esc(m.directionText || '')}" data-lat="${m.lat || ''}" data-lon="${m.lon || ''}">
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
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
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
                      <span class="planner-leg-badge" style="background:${window.TransitUtils.safeCssColor(leg.lineColor, '#009485')};">
                        ${this.esc(leg.lineCode)}
                      </span>
                      <span style="font-size:0.82rem; font-weight:700; color:var(--text-primary);">
                        ${destText ? this.esc(t('plan.towards', { dest: destText })) : ''}
                      </span>
                    </div>
                    ${leg.departureTime && leg.departureTime !== 'En breu' ? `
                      <span style="font-size:0.72rem; font-weight:700; color:${leg.isRealTime ? '#10b981' : '#f59e0b'}; background:${leg.isRealTime ? 'rgba(16,185,129,0.12)' : 'rgba(245,158,11,0.12)'}; padding:2px 5px; border-radius:4px;">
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
        const origName = this._lastPlannerOrigin ? this._lastPlannerOrigin.name : (document.getElementById('planner-origin-input')?.value || '');
        const destName = this._lastPlannerDest ? this._lastPlannerDest.name : (document.getElementById('planner-dest-input')?.value || '');
        // Navigate directly to the dedicated /plan page without confusion!
        window.location.href = `/plan?from=${encodeURIComponent(origName)}&to=${encodeURIComponent(destName)}&itin=${idx}`;
      });
    });
  }



  });
})();
