/**
 * planner-form.js — endpoint inputs: autocomplete, map picking, GPS, validation.
 */
import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export class PlannerFormController {
  constructor({ app, store }) {
    this.app = app;
    this.store = store;
  }

  setupAutocomplete(inputElem, dropdownElem) {
    if (!inputElem || !dropdownElem) return null;
    const app = this.app;
    let debounceTimer = null;
    let abortController = null;

    const selectItem = (item) => {
      if (!item || !item.dataset.stopName) return;

      const isStreet = item.dataset.type === 'street';
      if (isStreet) {
        inputElem.value = item.dataset.stopName;
        inputElem.dataset.lat = item.dataset.lat || '';
        inputElem.dataset.lon = item.dataset.lon || '';
        inputElem.dataset.stopId = item.dataset.nearestId || '';
        delete inputElem.dataset.direction;
      } else {
        inputElem.value = item.dataset.direction
          ? `${item.dataset.stopName} (${item.dataset.direction})`
          : item.dataset.stopName;
        inputElem.dataset.stopId = item.dataset.stopId || '';
        if (item.dataset.lat && item.dataset.lon) {
          inputElem.dataset.lat = item.dataset.lat;
          inputElem.dataset.lon = item.dataset.lon;
        } else {
          delete inputElem.dataset.lat;
          delete inputElem.dataset.lon;
        }
        if (item.dataset.direction) {
          inputElem.dataset.direction = item.dataset.direction;
        }
      }
    };

    const combobox = TransitUtils?.attachCombobox({
      input: inputElem,
      listbox: dropdownElem,
      optionSelector: '.planner-dropdown-item[data-stop-name]',
      activeClass: 'is-active',
      useDisplayToggle: true,
      selectFirstOnEnter: false,
      onSelect: selectItem
    });

    const closeDropdown = (clearStatus = false) => {
      if (combobox) combobox.close({ clearStatus });
      else dropdownElem.style.display = 'none';
    };

    inputElem.addEventListener('input', () => {
      clearTimeout(debounceTimer);
      if (abortController) abortController.abort();
      abortController = null;
      delete inputElem.dataset.stopId;
      delete inputElem.dataset.direction;
      delete inputElem.dataset.lat;
      delete inputElem.dataset.lon;
      const query = inputElem.value.trim();
      if (query.length < 2) {
        dropdownElem.innerHTML = '';
        closeDropdown(true);
        return;
      }

      debounceTimer = setTimeout(async () => {
        abortController = new AbortController();
        try {
          const res = await fetch(`/api/search/stops?q=${encodeURIComponent(query)}`, { signal: abortController.signal });
          if (!res.ok) return;
          const data = await res.json();
          if (inputElem.value.trim() !== query) return;
          const stops = Array.isArray(data.stops) ? data.stops.slice(0, 6) : [];
          const streets = Array.isArray(data.streets) ? data.streets.slice(0, 4) : [];

          if (stops.length === 0 && streets.length === 0) {
            const emptyMsg = app.t('plan.noStopsOrStreets');
            dropdownElem.innerHTML = `<div class="planner-dropdown-empty">${app.esc(emptyMsg)}</div>`;
            if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
            else dropdownElem.style.display = 'block';
            return;
          }

          let html = '';

          if (stops.length > 0) {
            html += stops.map(s => `
              <div class="planner-dropdown-item" data-type="stop" data-stop-name="${app.esc(s.name)}" data-stop-id="${app.esc(s.id)}" data-direction="${app.esc(s.directionText || '')}" data-lat="${app.esc(s.lat ?? '')}" data-lon="${app.esc(s.lon ?? '')}">
                <div class="planner-item-main">
                  <div class="planner-item-title">
                    <span class="planner-item-dot planner-item-dot--stop" aria-hidden="true">•</span> <span>${app.esc(s.name)}</span>
                  </div>
                  ${s.directionText ? `
                    <div class="planner-dir-line">
                      <span aria-hidden="true">→</span> <span>${app.esc(s.directionText)}</span>
                    </div>
                  ` : ''}
                </div>
                <div class="planner-item-meta">
                  <span class="planner-item-code">#${app.esc(s.code || s.id)}</span>
                  <span class="planner-item-zone">${app.esc(s.zone || 'Mataró')}</span>
                </div>
              </div>
            `).join('');
          }

          if (streets.length > 0) {
            html += streets.map(st => `
              <div class="planner-dropdown-item" data-type="street" data-stop-name="${app.esc(st.name)}" data-lat="${Number(st.lat) || ''}" data-lon="${Number(st.lon) || ''}" data-nearest-id="${app.esc(st.nearestStop?.id || '')}">
                <div class="planner-item-main">
                  <div class="planner-item-title">
                    <span class="planner-item-dot planner-item-dot--street" aria-hidden="true">•</span> <span>${app.esc(st.name)}</span>
                  </div>
                  <div class="planner-item-sub">
                    ${app.esc(st.subtitle || app.t('plan.streetInCity', { city: st.cityName || 'Mataró' }))}
                  </div>
                </div>
                <div class="planner-item-meta">
                  <span class="planner-item-badge planner-item-badge--street">${app.esc(app.t('plan.streetBadge'))}</span>
                </div>
              </div>
            `).join('');
          }

          dropdownElem.innerHTML = html;
          if (combobox) combobox.open({ announce: true });
          else dropdownElem.style.display = 'block';
        } catch (err) {
          if (err.name !== 'AbortError') closeDropdown();
        }
      }, 180);
    });

    return combobox;
  }

  setMapPickMode(target) {
    const mode = target || null;
    this.store.set('mapPickMode', mode);
    const originBtn = document.getElementById('btn-page-planner-pick-origin');
    const destBtn = document.getElementById('btn-page-planner-pick-dest');
    const mapEl = document.getElementById('plan-map');
    const banner = document.getElementById('plan-map-pick-banner');
    const dot = document.getElementById('plan-map-pick-dot');
    const text = document.getElementById('plan-map-pick-text');

    if (originBtn) {
      originBtn.classList.toggle('is-picking', mode === 'origin');
      originBtn.setAttribute('aria-pressed', mode === 'origin' ? 'true' : 'false');
    }
    if (destBtn) {
      destBtn.classList.toggle('is-picking', mode === 'dest');
      destBtn.setAttribute('aria-pressed', mode === 'dest' ? 'true' : 'false');
    }
    if (mapEl) {
      mapEl.classList.toggle('is-map-picking', Boolean(mode));
    }
    if (banner) {
      banner.hidden = !mode;
    }
    if (dot) {
      dot.classList.toggle('is-dest', mode === 'dest');
    }
    if (text && mode) {
      text.textContent = this.app.t(mode === 'dest' ? 'plan.pickDestBanner' : 'plan.pickOriginBanner');
    }
    if (mode && window.innerWidth <= 768) {
      this.app.setSheetState('peek');
    }
  }

  placePickMarker(target, lat, lon) {
    const map = this.store.get('mapController')?.map;
    if (!map || typeof L === 'undefined') return;
    const markers = this.store.get('mapPickMarkers');
    if (markers[target]) {
      try { map.removeLayer(markers[target]); } catch {}
    }
    const label = target === 'dest' ? 'B' : 'A';
    const icon = L.divIcon({
      className: '',
      html: `<div class="plan-pick-pin plan-pick-pin-${target}">${label}</div>`,
      iconSize: [26, 26],
      iconAnchor: [13, 13]
    });
    markers[target] = L.marker([lat, lon], { icon, zIndexOffset: 600 }).addTo(map);
  }

  async handleMapPickClick(e) {
    const mode = this.store.get('mapPickMode');
    if (!mode || !e?.latlng) return;
    const target = mode;
    const lat = Number(e.latlng.lat.toFixed(6));
    const lon = Number(e.latlng.lng.toFixed(6));
    const input = document.getElementById(target === 'dest' ? 'page-planner-dest' : 'page-planner-origin');
    if (!input) {
      this.setMapPickMode(null);
      return;
    }

    this.placePickMarker(target, lat, lon);
    input.dataset.lat = String(lat);
    input.dataset.lon = String(lon);
    delete input.dataset.stopId;
    delete input.dataset.direction;
    input.value = `${lat.toFixed(4)}, ${lon.toFixed(4)}`;
    this.clearFieldError(
      target === 'dest' ? 'page-planner-dest' : 'page-planner-origin',
      target === 'dest' ? 'page-planner-dest-error' : 'page-planner-origin-error'
    );

    this.setMapPickMode(null);
    if (window.innerWidth <= 768) {
      this.app.setSheetState('split');
    }

    try {
      const res = await fetch(`/api/stops/nearby?lat=${lat}&lon=${lon}&radius=150&departures=false&limit=1`);
      if (res.ok && input.dataset.lat === String(lat) && input.dataset.lon === String(lon)) {
        const data = await res.json();
        const stops = data.data?.stops || data.stops || [];
        if (Array.isArray(stops) && stops.length > 0 && stops[0].name) {
          input.value = stops[0].name;
          if (stops[0].id && (Number(stops[0].distanceMeters) || 0) <= 60) {
            input.dataset.stopId = stops[0].id;
          }
        }
      }
    } catch {}

    const originInput = document.getElementById('page-planner-origin');
    const destInput = document.getElementById('page-planner-dest');
    if (originInput?.value.trim() && destInput?.value.trim()) {
      this.app.runSearch();
    }
  }

  clearPickMarkers() {
    const map = this.store.get('mapController')?.map;
    if (!map) return;
    const markers = this.store.get('mapPickMarkers');
    for (const key of ['origin', 'dest']) {
      if (markers[key]) {
        try { map.removeLayer(markers[key]); } catch {}
        markers[key] = null;
      }
    }
  }

  showGeoFieldError(message) {
    this.setFieldError('page-planner-origin', 'page-planner-origin-error', message);
    TransitUtils?.announceStatus?.(message, 'assertive');
    const originInput = document.getElementById('page-planner-origin');
    if (originInput && typeof originInput.focus === 'function') {
      originInput.focus();
    }
  }

  handleGpsLocation() {
    if (!navigator.geolocation) {
      this.showGeoFieldError(this.app.t('plan.geoUnavailable'));
      return;
    }

    const gpsBtn = document.getElementById('btn-page-planner-gps');
    if (gpsBtn?.disabled) return;
    const originalHtml = gpsBtn ? gpsBtn.innerHTML : '';
    const originalAriaLabel = gpsBtn ? gpsBtn.getAttribute('aria-label') : null;
    const loadingLabel = ArriboI18n?.t('plan.gpsLoading') || 'Localitzant...';
    if (gpsBtn) {
      gpsBtn.disabled = true;
      gpsBtn.setAttribute('aria-busy', 'true');
      gpsBtn.setAttribute('aria-label', loadingLabel);
      gpsBtn.innerHTML = `<span aria-hidden="true">⏳...</span>`;
    }
    const restoreBtn = () => {
      if (gpsBtn) {
        gpsBtn.disabled = false;
        gpsBtn.innerHTML = originalHtml;
        gpsBtn.removeAttribute('aria-busy');
        if (originalAriaLabel === null) gpsBtn.removeAttribute('aria-label');
        else gpsBtn.setAttribute('aria-label', originalAriaLabel);
      }
    };

    navigator.geolocation.getCurrentPosition(
      async (pos) => {
        try {
          const lat = pos.coords.latitude;
          const lon = pos.coords.longitude;
          const originInput = document.getElementById('page-planner-origin');
          if (originInput) {
            originInput.dataset.lat = String(lat);
            originInput.dataset.lon = String(lon);
          }
          const prevOriginVal = originInput ? originInput.value : '';
          this.store.get('_gpsAbortController')?.abort();
          const ctrl = new AbortController();
          this.store.set('_gpsAbortController', ctrl);
          const res = await fetch(`/api/stops/nearby?lat=${lat}&lon=${lon}&departures=false&limit=1`, { signal: ctrl.signal });
          if (res.ok) {
            const data = await res.json();
            const stops = data.data?.stops || data.stops || [];
            if (Array.isArray(stops) && stops.length > 0) {
              const nearest = stops[0];
              if (originInput && originInput.value === prevOriginVal) {
                originInput.value = nearest.name;
                originInput.dataset.stopId = nearest.id;
                this.clearFieldError('page-planner-origin', 'page-planner-origin-error');
              }
            }
          }
        } catch {}
        restoreBtn();
      },
      (err) => {
        const key = err?.code === 1
          ? 'plan.geoDenied'
          : err?.code === 3
            ? 'plan.geoTimeout'
            : 'plan.geoError';
        this.showGeoFieldError(this.app.t(key));
        restoreBtn();
      },
      { timeout: 8000, enableHighAccuracy: true }
    );
  }

  setFieldError(inputId, errorId, message) {
    const input = document.getElementById(inputId);
    const errorEl = document.getElementById(errorId);
    if (input) {
      input.setAttribute('aria-invalid', 'true');
      const existing = (input.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean);
      if (!existing.includes(errorId)) {
        existing.push(errorId);
        input.setAttribute('aria-describedby', existing.join(' '));
      }
    }
    if (errorEl) {
      errorEl.textContent = message;
      errorEl.hidden = false;
    }
  }

  clearFieldError(inputId, errorId) {
    const input = document.getElementById(inputId);
    const errorEl = document.getElementById(errorId);
    if (input) {
      input.removeAttribute('aria-invalid');
      const remaining = (input.getAttribute('aria-describedby') || '')
        .split(/\s+/)
        .filter((token) => token && token !== errorId);
      if (remaining.length > 0) {
        input.setAttribute('aria-describedby', remaining.join(' '));
      } else {
        input.removeAttribute('aria-describedby');
      }
    }
    if (errorEl) {
      errorEl.textContent = '';
      errorEl.hidden = true;
    }
  }

  validateEndpoints() {
    const originEl = document.getElementById('page-planner-origin');
    const destEl = document.getElementById('page-planner-dest');
    const originVal = originEl?.value.trim() || '';
    const destVal = destEl?.value.trim() || '';

    const missingOrigin = !originVal;
    const missingDest = !destVal;

    if (missingOrigin) {
      this.setFieldError('page-planner-origin', 'page-planner-origin-error', this.app.t('plan.originRequired'));
    } else {
      this.clearFieldError('page-planner-origin', 'page-planner-origin-error');
    }

    if (missingDest) {
      this.setFieldError('page-planner-dest', 'page-planner-dest-error', this.app.t('plan.destRequired'));
    } else {
      this.clearFieldError('page-planner-dest', 'page-planner-dest-error');
    }

    if (missingOrigin || missingDest) {
      const announcement = (missingOrigin && missingDest)
        ? this.app.t('plan.enterBothStops')
        : missingOrigin
          ? this.app.t('plan.originRequired')
          : this.app.t('plan.destRequired');
      TransitUtils?.announceStatus?.(announcement, 'assertive');
      return false;
    }
    return true;
  }
}
