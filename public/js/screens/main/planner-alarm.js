import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export function setupTrafficEvents() {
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

    if (TransitUtils?.isRailLineId?.(this.activeLineId)) {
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
}

export function setupProximityAlarmEvents() {
  const dismissBtn = document.getElementById('btn-alarm-dismiss');
  dismissBtn?.addEventListener('click', (e) => {
    e.preventDefault();
    this.dismissProximityAlert();
  });
}

export function toggleProximityAlarm(stop) {
  if (!stop || !stop.id) return;
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const sId = String(stop.id);

  if (this.activeProximityAlarm && this.activeProximityAlarm.stopId === sId) {
    this.clearProximityAlarm();
    const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
    const alarmBtnText = document.getElementById('modal-alarm-btn-text');
    if (alarmBtn) alarmBtn.classList.remove('active');
    if (alarmBtnText) alarmBtnText.textContent = t('modal.alarmOff');
    return;
  }

  if (this.activeProximityAlarm || (this.alarmWatchId !== null && this.alarmWatchId !== undefined)) {
    this.clearProximityAlarm();
  }

  if (typeof Notification !== 'undefined' && Notification.permission !== 'granted' && Notification.permission !== 'denied') {
    Notification.requestPermission();
  }

  this.activeProximityAlarm = {
    stopId: sId,
    stopName: stop.name || t('stop.fallbackName'),
    lat: stop.lat,
    lon: stop.lon
  };

  const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
  const alarmBtnText = document.getElementById('modal-alarm-btn-text');
  if (alarmBtn) alarmBtn.classList.add('active');
  if (alarmBtnText) alarmBtnText.textContent = t('modal.alarmOn');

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
}

export function calculateDistMeters(lat1, lon1, lat2, lon2) {
  const R = 6371000;
  const dLat = (lat2 - lat1) * Math.PI / 180;
  const dLon = (lon2 - lon1) * Math.PI / 180;
  const a = Math.sin(dLat / 2) * Math.sin(dLat / 2) +
            Math.cos(lat1 * Math.PI / 180) * Math.cos(lat2 * Math.PI / 180) *
            Math.sin(dLon / 2) * Math.sin(dLon / 2);
  return R * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
}

export function triggerProximityAlert(stop) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  if (navigator.vibrate) {
    try {
      navigator.vibrate([400, 200, 400, 200, 800, 200, 800]);
    } catch {}
  }

  this.playChime();

  const alertModal = document.getElementById('alarm-alert-backdrop');
  const stopNameEl = document.getElementById('alarm-alert-stop-name');
  const stopLabel = stop.stopName || stop.name || t('alarm.yourStop');
  if (stopNameEl) stopNameEl.textContent = stopLabel;
  if (alertModal) {
    const dismissBtn = document.getElementById('btn-alarm-dismiss');
    this._openModalBackdrop(alertModal, dismissBtn, {
      onClose: () => this.dismissProximityAlert()
    });
  }

  if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
    try {
      new Notification(t('alarm.notifTitle'), {
        body: t('alarm.notifBody', { stop: stopLabel }),
        icon: '/favicon.ico'
      });
    } catch {}
  }

  this.clearProximityAlarm();
}

export function dismissProximityAlert() {
  const alertModal = document.getElementById('alarm-alert-backdrop');
  if (alertModal) this._closeModalBackdrop(alertModal);
}

export function clearProximityAlarm() {
  if (this.alarmWatchId !== null && navigator.geolocation) {
    navigator.geolocation.clearWatch(this.alarmWatchId);
    this.alarmWatchId = null;
  }
  this.activeProximityAlarm = null;
}

export const plannerAlarmMethods = {
  setupTrafficEvents,
  setupProximityAlarmEvents,
  toggleProximityAlarm,
  calculateDistMeters,
  triggerProximityAlert,
  dismissProximityAlert,
  clearProximityAlarm
};
