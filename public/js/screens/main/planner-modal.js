import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';
import { renderPlannerResults } from './planner-modal-render.js';
import { plannerAlarmMethods } from './planner-alarm.js';

export function cancelPlannerRequests() {
  this._plannerRouteSeq = (this._plannerRouteSeq || 0) + 1;
  this._plannerRouteReq?.cancel();
  if (Array.isArray(this._plannerCancelFns)) {
    for (const fn of this._plannerCancelFns) fn();
  }
}

export function closePlannerModal() {
  this.cancelPlannerRequests();
  this._closeModalBackdrop(document.getElementById('planner-modal-backdrop'));
}

export function setupPlannerEvents() {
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
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const showModalGeoError = (msg) => {
      if (resultsContainer) {
        resultsContainer.innerHTML = `<div class="planner-error-box" role="alert"><div class="planner-error-desc">${this.esc(msg)}</div></div>`;
      }
      TransitUtils?.announceStatus?.(msg, 'assertive');
      if (originInput && typeof originInput.focus === 'function') originInput.focus();
    };
    if (!navigator.geolocation) {
      showModalGeoError(t('plannerModal.geoUnsupported'));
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
        showModalGeoError(t('plannerModal.geoError'));
      },
      { timeout: 8000 }
    );
  });

  submitBtn?.addEventListener('click', async (e) => {
    e.preventDefault();
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const origin = originInput?.value?.trim();
    const dest = destInput?.value?.trim();
    if (!origin || !dest) {
      alert(t('plannerModal.missingInputs'));
      return;
    }

    if (Array.isArray(this._plannerCancelFns)) {
      for (const fn of this._plannerCancelFns) fn();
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
      if (err?.name === 'AbortError') return;
      if (this._plannerRouteSeq !== reqSeq || (modal && !modal.classList.contains('active'))) return;

      let errTitle = t('plannerModal.errConnectTitle');
      let errDetail = t('plannerModal.errConnectDetail');

      if (!navigator.onLine) {
        errTitle = t('plannerModal.errOfflineTitle');
        errDetail = t('plannerModal.errOfflineDetail');
      } else if (err.name === 'TypeError' && String(err.message).toLowerCase().includes('fetch')) {
        errTitle = t('plannerModal.errUnavailableTitle');
        errDetail = t('plannerModal.errUnavailableDetail');
      } else if (err.body && (err.body.error || err.body.message)) {
        errDetail = err.body.error || err.body.message;
      } else if (err.status) {
        errDetail = t('plannerModal.httpError', { status: err.status });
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
}

export function setupPlannerAutocomplete(inputEl, dropdownId, onSelect) {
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
      const streetCoords = TransitUtils.parseCoordPair(lat, lon);
      inputEl.value = name;
      inputEl.dataset.stopId = nearestId || '';
      inputEl.dataset.lat = streetCoords ? String(streetCoords.lat) : '';
      inputEl.dataset.lon = streetCoords ? String(streetCoords.lon) : '';
      delete inputEl.dataset.direction;
    } else {
      const stopCoords = TransitUtils.parseCoordPair(lat, lon);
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

  const combobox = TransitUtils?.attachCombobox
    ? TransitUtils.attachCombobox({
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

      const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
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
        const emptyMsg = t('plan.noStopsOrStreets');
        dropdown.innerHTML = `<div class="planner-dropdown-empty">${this.esc(emptyMsg)}</div>`;
        if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
        else dropdown.style.display = 'block';
        return;
      }

      dropdown.innerHTML = matches.map(m => {
        if (m.isStreet) {
          return `
            <div class="planner-dropdown-item" data-id="${this.esc(m.id)}" data-name="${this.esc(m.name)}" data-type="street" data-lat="${this.esc(TransitUtils.formatCoordAttr(m.lat))}" data-lon="${this.esc(TransitUtils.formatCoordAttr(m.lon))}" data-nearest-id="${this.esc(m.nearestId || '')}">
              <div class="planner-item-main">
                <span class="planner-item-title"><span class="planner-item-icon planner-item-icon--street" aria-hidden="true">🛣️</span> <strong>${this.esc(m.name)}</strong></span>
                <span class="planner-item-sub planner-item-sub--indent">${this.esc(m.subtitle || t('plannerModal.streetIn', { city: m.cityName || 'Mataró' }))}</span>
              </div>
              <span class="planner-item-badge planner-item-badge--street-modal">${this.esc(t('plannerModal.streetBadge'))}</span>
            </div>
          `;
        }
        return `
          <div class="planner-dropdown-item" data-id="${this.esc(m.id)}" data-name="${this.esc(m.name)}" data-direction="${this.esc(m.directionText || '')}" data-lat="${this.esc(TransitUtils.formatCoordAttr(m.lat))}" data-lon="${this.esc(TransitUtils.formatCoordAttr(m.lon))}">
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
}

export const plannerModalMethods = {
  cancelPlannerRequests,
  closePlannerModal,
  setupPlannerEvents,
  setupPlannerAutocomplete,
  renderPlannerResults,
  ...plannerAlarmMethods
};
