/* global TransitApp */
(() => {
  'use strict';

  const PROXIMITY_RADIUS_PRESETS = [200, 350, 500, 1000];
  const ARRIVAL_LEAD_PRESETS = [2, 3, 5];
  const DEFAULT_PROXIMITY_RADIUS_M = 350;
  const DEFAULT_ARRIVAL_LEAD_MIN = 3;
  const STORAGE_KEY_RADIUS = 'arribo_alarm_radius_m';
  const STORAGE_KEY_LEAD = 'arribo_alarm_lead_min';

  function readStoredPreset(key, allowed, fallback) {
    try {
      const raw = Number(localStorage.getItem(key));
      if (allowed.includes(raw)) return raw;
    } catch {}
    return fallback;
  }

  function writeStoredPreset(key, value) {
    try {
      localStorage.setItem(key, String(value));
    } catch {}
  }

  Object.assign(TransitApp.prototype, {
  hasActiveAlarm() {
    return Boolean(this.activeProximityAlarm || this.soundEnabled);
  },

  getProximityRadiusMeters() {
    if (!PROXIMITY_RADIUS_PRESETS.includes(this._proximityRadiusMeters)) {
      this._proximityRadiusMeters = readStoredPreset(
        STORAGE_KEY_RADIUS,
        PROXIMITY_RADIUS_PRESETS,
        DEFAULT_PROXIMITY_RADIUS_M
      );
    }
    return this._proximityRadiusMeters;
  },

  setProximityRadiusMeters(meters) {
    const val = Number(meters);
    if (!PROXIMITY_RADIUS_PRESETS.includes(val)) return;
    this._proximityRadiusMeters = val;
    writeStoredPreset(STORAGE_KEY_RADIUS, val);
    if (this.activeProximityAlarm) {
      this.activeProximityAlarm.radiusMeters = val;
      if (
        Number.isFinite(this.activeProximityAlarm.lastDistanceMeters) &&
        this.activeProximityAlarm.lastDistanceMeters < val
      ) {
        this.triggerProximityAlert(this.activeProximityAlarm);
        return;
      }
    }
    this.syncAlarmUI();
  },

  getArrivalLeadTimeMinutes() {
    if (!ARRIVAL_LEAD_PRESETS.includes(this._arrivalLeadTimeMinutes)) {
      this._arrivalLeadTimeMinutes = readStoredPreset(
        STORAGE_KEY_LEAD,
        ARRIVAL_LEAD_PRESETS,
        DEFAULT_ARRIVAL_LEAD_MIN
      );
    }
    return this._arrivalLeadTimeMinutes;
  },

  setArrivalLeadTimeMinutes(minutes) {
    const val = Number(minutes);
    if (!ARRIVAL_LEAD_PRESETS.includes(val)) return;
    this._arrivalLeadTimeMinutes = val;
    writeStoredPreset(STORAGE_KEY_LEAD, val);
    this.syncAlarmUI();
  },

  formatAlarmDistance(meters) {
    const m = Math.round(Number(meters));
    if (!Number.isFinite(m) || m < 0) return '--';
    if (m >= 1000) {
      const km = m / 1000;
      return `${Number.isInteger(km) ? km : km.toFixed(1)} km`;
    }
    return `${m} m`;
  },

  setupProximityAlarmEvents() {
    const dismissBtn = document.getElementById('btn-alarm-dismiss');
    dismissBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      this.dismissProximityAlert();
    });

    const handlePresetClick = (e) => {
      const radiusBtn = e.target?.closest?.('[data-alarm-radius]');
      if (radiusBtn) {
        e.preventDefault();
        this.setProximityRadiusMeters(Number(radiusBtn.getAttribute('data-alarm-radius')));
        return;
      }
      const leadBtn = e.target?.closest?.('[data-alarm-lead]');
      if (leadBtn) {
        e.preventDefault();
        this.setArrivalLeadTimeMinutes(Number(leadBtn.getAttribute('data-alarm-lead')));
        return;
      }
      const actionBtn = e.target?.closest?.('[data-alarm-action]');
      if (!actionBtn) return;
      e.preventDefault();
      const action = actionBtn.getAttribute('data-alarm-action');
      if (action === 'cancel-proximity') {
        this.clearProximityAlarm();
        this.syncAlarmUI();
      } else if (action === 'cancel-arrival') {
        if (this.soundEnabled) this.toggleSound();
      } else if (action === 'retry-proximity') {
        const retryStop = this.proximityAlarmError?.stop;
        this.proximityAlarmError = null;
        if (retryStop) this.toggleProximityAlarm(retryStop);
        else this.syncAlarmUI();
      } else if (action === 'dismiss-error') {
        this.proximityAlarmError = null;
        this.syncAlarmUI();
      }
    };

    document.getElementById('active-alarm-banner')?.addEventListener('click', handlePresetClick);
    document.getElementById('modal-alarm-radius-presets')?.addEventListener('click', handlePresetClick);
    document.getElementById('settings-alarm-lead-presets')?.addEventListener('click', handlePresetClick);

    if (!this._alarmLangBound) {
      this._alarmLangBound = true;
      document.addEventListener('arribo:lang', () => this.syncAlarmUI());
    }

    this.syncAlarmUI();
  },

  _requestAlarmNotificationPermission() {
    if (typeof Notification === 'undefined') return;
    if (Notification.permission !== 'granted' && Notification.permission !== 'denied') {
      try {
        const res = Notification.requestPermission();
        if (res && typeof res.then === 'function') {
          res.then(() => this.renderAlarmBanner()).catch(() => {});
        }
      } catch {}
    }
  },

  _setProximityAlarmError(code, key, stop) {
    this.proximityAlarmError = {
      code,
      key,
      stop: stop ? { id: String(stop.id), name: stop.name, lat: stop.lat, lon: stop.lon } : null
    };
    this.syncAlarmUI();
  },

  _startProximityWatch(stop) {
    const sId = String(stop.id);
    const radiusMeters = this.getProximityRadiusMeters();
    const stopLat = Number(stop.lat);
    const stopLon = Number(stop.lon);

    this.proximityAlarmError = null;
    this.activeProximityAlarm = {
      stopId: sId,
      stopName: stop.name || window.TransitUtils.t('stop.fallbackName'),
      lat: stopLat,
      lon: stopLon,
      radiusMeters,
      lastDistanceMeters: null
    };

    this.alarmWatchId = navigator.geolocation.watchPosition(
      (pos) => {
        if (!this.activeProximityAlarm || this.activeProximityAlarm.stopId !== sId) return;
        const userLat = pos?.coords?.latitude;
        const userLon = pos?.coords?.longitude;
        if (Number.isFinite(userLat) && Number.isFinite(userLon) && Number.isFinite(stopLat) && Number.isFinite(stopLon)) {
          const dist = this.calculateDistMeters(userLat, userLon, stopLat, stopLon);
          this.activeProximityAlarm.lastDistanceMeters = dist;
          if (dist < this.getProximityRadiusMeters()) {
            this.triggerProximityAlert(this.activeProximityAlarm);
          } else {
            this.renderAlarmBanner();
          }
        }
      },
      (err) => {
        const errCode = Number(err?.code);
        let key = 'alarm.errGeneric';
        if (errCode === 1) key = 'alarm.errDenied';
        else if (errCode === 2) key = 'alarm.errUnavailable';
        else if (errCode === 3) key = 'alarm.errTimeout';
        const failedStop = this.activeProximityAlarm
          ? {
            id: this.activeProximityAlarm.stopId,
            name: this.activeProximityAlarm.stopName,
            lat: this.activeProximityAlarm.lat,
            lon: this.activeProximityAlarm.lon
          }
          : stop;
        this.clearProximityAlarm({ keepError: true });
        this._setProximityAlarmError(Number.isFinite(errCode) ? errCode : -1, key, failedStop);
      },
      { enableHighAccuracy: true, timeout: 10000, maximumAge: 5000 }
    );

    this.syncAlarmUI();
  },

  toggleProximityAlarm(stop) {
    if (!stop || !stop.id) return;
    const sId = String(stop.id);

    if (this.activeProximityAlarm && this.activeProximityAlarm.stopId === sId) {
      this._alarmArmSeq = (this._alarmArmSeq || 0) + 1;
      this.clearProximityAlarm();
      this.syncAlarmUI();
      return;
    }

    // Clear any prior geolocation watch before starting a new stop alarm.
    if (this.activeProximityAlarm || (this.alarmWatchId !== null && this.alarmWatchId !== undefined)) {
      this.clearProximityAlarm();
    }

    this.unlockAudio?.();
    this._requestAlarmNotificationPermission();

    if (!navigator.geolocation || typeof navigator.geolocation.watchPosition !== 'function') {
      this._setProximityAlarmError(0, 'alarm.errUnsupported', stop);
      return;
    }

    const seq = (this._alarmArmSeq = (this._alarmArmSeq || 0) + 1);
    if (navigator.permissions && typeof navigator.permissions.query === 'function') {
      try {
        const permPromise = navigator.permissions.query({ name: 'geolocation' });
        if (permPromise && typeof permPromise.then === 'function') {
          permPromise.then((status) => {
            if (seq !== this._alarmArmSeq) return;
            if (status?.state === 'denied') {
              this._setProximityAlarmError(1, 'alarm.errDenied', stop);
              return;
            }
            this._startProximityWatch(stop);
          }).catch(() => {
            if (seq !== this._alarmArmSeq) return;
            this._startProximityWatch(stop);
          });
          return;
        }
      } catch {}
    }

    this._startProximityWatch(stop);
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
    this.syncAlarmUI();
  },

  dismissProximityAlert() {
    const alertModal = document.getElementById('alarm-alert-backdrop');
    if (alertModal) this._closeModalBackdrop(alertModal);
  },

  clearProximityAlarm(opts = {}) {
    if (this.alarmWatchId !== null && this.alarmWatchId !== undefined && navigator.geolocation) {
      navigator.geolocation.clearWatch(this.alarmWatchId);
      this.alarmWatchId = null;
    }
    this.activeProximityAlarm = null;
    if (!opts.keepError) {
      this.proximityAlarmError = null;
    }
    if (!this.isTabVisible && !this.hasActiveAlarm()) {
      this.closeFleetStream?.();
    }
  },

  _syncPresetButtons(containerId, attrName, activeValue) {
    const container = document.getElementById(containerId);
    if (!container || typeof container.querySelectorAll !== 'function') return;
    const buttons = container.querySelectorAll(`[${attrName}]`);
    for (const btn of buttons) {
      const isActive = Number(btn.getAttribute(attrName)) === Number(activeValue);
      btn.classList?.toggle?.('active', isActive);
      btn.setAttribute?.('aria-pressed', isActive ? 'true' : 'false');
    }
  },

  syncAlarmUI() {
    const radius = this.getProximityRadiusMeters();
    const lead = this.getArrivalLeadTimeMinutes();

    const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
    const alarmBtnText = document.getElementById('modal-alarm-btn-text');
    const inspectedStopId = this._activeInspectStopId || this._activeInspectStopObj?.id || null;
    const isModalStopActive = Boolean(
      this.activeProximityAlarm &&
      (!inspectedStopId || String(this.activeProximityAlarm.stopId) === String(inspectedStopId))
    );
    if (alarmBtn) {
      alarmBtn.classList.toggle('active', isModalStopActive);
      alarmBtn.setAttribute?.('aria-pressed', isModalStopActive ? 'true' : 'false');
    }
    if (alarmBtnText) {
      alarmBtnText.textContent = window.TransitUtils.t(isModalStopActive ? 'modal.alarmOn' : 'modal.alarmOff');
    }

    this._syncPresetButtons('modal-alarm-radius-presets', 'data-alarm-radius', radius);
    this._syncPresetButtons('settings-alarm-lead-presets', 'data-alarm-lead', lead);
    this.updateSoundIcons?.();
    this.renderAlarmBanner();
  },

  _resolveArrivalStopName() {
    if (this._arrivalCountdownInfo?.stopName) return this._arrivalCountdownInfo.stopName;
    if (this.currentTargetStopData?.targetStop?.name) return this.currentTargetStopData.targetStop.name;
    const routeKey = this.activeLineId ? `${this.activeLineId}_${this.activeDirection}` : null;
    const savedId = routeKey ? this.targetStopsByLine?.[routeKey] : null;
    if (savedId && Array.isArray(this.allStops)) {
      const found = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(savedId));
      if (found?.name) return found.name;
    }
    return window.TransitUtils.t('alarm.activeStopFallback');
  },

  _getAlarmCapabilityWarning() {
    const hasAlarm = this.hasActiveAlarm();
    if (!hasAlarm) return '';
    const t = window.TransitUtils.t;
    const parts = [];
    if (typeof Notification === 'undefined' || Notification.permission === 'denied') {
      parts.push(t('alarm.warnNoNotif'));
    } else if (this.activeProximityAlarm) {
      parts.push(t('alarm.warnBackground'));
    }
    if (typeof window.AudioContext === 'undefined' && typeof window.webkitAudioContext === 'undefined') {
      parts.push(t('alarm.warnNoAudio'));
    }
    return parts.join(' ');
  },

  renderAlarmBanner() {
    const banner = document.getElementById('active-alarm-banner');
    if (!banner) return;

    const hasProx = Boolean(this.activeProximityAlarm);
    const hasArrival = Boolean(this.soundEnabled);
    const hasErr = Boolean(this.proximityAlarmError);

    if (!hasProx && !hasArrival && !hasErr) {
      banner.hidden = true;
      banner.innerHTML = '';
      banner.classList?.remove?.('is-error-only');
      return;
    }

    const t = window.TransitUtils.t;
    const esc = (s) => (typeof this.esc === 'function' ? this.esc(s) : String(s ?? ''));
    const sections = [];

    if (hasErr) {
      const err = this.proximityAlarmError;
      const errMsg = t(err.key || 'alarm.errGeneric');
      const showRetry = Boolean(err.stop && err.code !== 0);
      sections.push(`
        <div class="alarm-banner-error" role="alert">
          <span>${esc(errMsg)}</span>
          <div class="alarm-banner-error-actions">
            ${showRetry ? `<button type="button" class="alarm-banner-retry-btn" data-alarm-action="retry-proximity">${esc(t('alarm.retry'))}</button>` : ''}
            <button type="button" class="alarm-banner-cancel-btn" data-alarm-action="dismiss-error">${esc(t('alarm.dismissError'))}</button>
          </div>
        </div>
      `);
    }

    if (hasProx) {
      const prox = this.activeProximityAlarm;
      const radius = this.getProximityRadiusMeters();
      const thresholdText = t('alarm.thresholdLabel', { value: this.formatAlarmDistance(radius) });
      const liveDist = Number.isFinite(prox.lastDistanceMeters)
        ? t('alarm.distanceLive', { dist: this.formatAlarmDistance(prox.lastDistanceMeters) })
        : t('alarm.gpsLocating');
      const radiusBtns = PROXIMITY_RADIUS_PRESETS.map((m) => {
        const label = this.formatAlarmDistance(m);
        const active = m === radius;
        return `<button type="button" class="alarm-preset-btn${active ? ' active' : ''}" data-alarm-radius="${m}" aria-pressed="${active}" aria-label="${esc(t('alarm.radiusPresetAria', { label }))}">${esc(label)}</button>`;
      }).join('');
      sections.push(`
        <div class="alarm-banner-item" data-alarm-mode="proximity">
          <div class="alarm-banner-info">
            <span class="alarm-banner-mode">⏰ ${esc(t('alarm.modeProximity'))}</span>
            <span class="alarm-banner-stop">${esc(prox.stopName)}</span>
            <span class="alarm-banner-meta">${esc(thresholdText)} · ${esc(liveDist)}</span>
          </div>
          <div class="alarm-banner-controls">
            <div class="alarm-preset-group" role="group">${radiusBtns}</div>
            <button type="button" class="alarm-banner-cancel-btn" id="btn-alarm-banner-cancel-proximity" data-alarm-action="cancel-proximity" aria-label="${esc(t('alarm.cancelProximityAria'))}">${esc(t('alarm.cancel'))}</button>
          </div>
        </div>
      `);
    }

    if (hasArrival) {
      const lead = this.getArrivalLeadTimeMinutes();
      const stopName = this._resolveArrivalStopName();
      const thresholdText = t('alarm.thresholdLabel', { value: `${lead} min` });
      let countdownText = t('alarm.arrivalWaiting', { min: lead });
      if (this._arrivalCountdownInfo && Number.isFinite(this._arrivalCountdownInfo.seconds)) {
        const mins = Math.ceil(this._arrivalCountdownInfo.seconds / 60);
        countdownText = mins <= 0
          ? t('alarm.arrivalImminent')
          : t('alarm.arrivalCountdown', { min: mins });
      }
      const leadBtns = ARRIVAL_LEAD_PRESETS.map((m) => {
        const active = m === lead;
        return `<button type="button" class="alarm-preset-btn${active ? ' active' : ''}" data-alarm-lead="${m}" aria-pressed="${active}" aria-label="${esc(t('alarm.leadPresetAria', { min: m }))}">${m} min</button>`;
      }).join('');
      sections.push(`
        <div class="alarm-banner-item" data-alarm-mode="arrival">
          <div class="alarm-banner-info">
            <span class="alarm-banner-mode alarm-banner-mode--arrival">🔔 ${esc(t('alarm.modeArrival'))}</span>
            <span class="alarm-banner-stop">${esc(stopName)}</span>
            <span class="alarm-banner-meta">${esc(thresholdText)} · ${esc(countdownText)}</span>
          </div>
          <div class="alarm-banner-controls">
            <div class="alarm-preset-group" role="group">${leadBtns}</div>
            <button type="button" class="alarm-banner-cancel-btn" id="btn-alarm-banner-cancel-arrival" data-alarm-action="cancel-arrival" aria-label="${esc(t('alarm.cancelArrivalAria'))}">${esc(t('alarm.cancel'))}</button>
          </div>
        </div>
      `);
    }

    const warning = this._getAlarmCapabilityWarning();
    if (warning) {
      sections.push(`<div class="alarm-banner-warning">${esc(warning)}</div>`);
    }

    banner.hidden = false;
    banner.setAttribute?.('role', hasErr && !hasProx && !hasArrival ? 'alert' : 'status');
    banner.classList?.toggle?.('is-error-only', hasErr && !hasProx && !hasArrival);
    banner.innerHTML = sections.join('');
  }
  });
})();
