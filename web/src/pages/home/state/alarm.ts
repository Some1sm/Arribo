/** "Wake me up near my stop": follows the visitor's position until 350 m from it. */
import { createSignal } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { playChime } from './sound';

const NEAR_M = 350;

export interface AlarmStop {
  id: string;
  name: string;
  lat?: number | null;
  lon?: number | null;
}

let current: AlarmStop | null = null;
let watch: number | null = null;
const [set, setSet] = createSignal<AlarmStop | null>(null);
const [ringing, setRinging] = createSignal<string | null>(null);

/** The stop being waited for. Reactive. */
export const activeAlarm = set;
/** The name of the stop just reached: the alert is open. Reactive. */
export const ringingAlarm = ringing;
export const dismissAlarm = (): void => { setRinging(null); };

function distance(lat1: number, lon1: number, lat2: number, lon2: number): number {
  const rad = Math.PI / 180;
  const a = Math.sin(((lat2 - lat1) * rad) / 2) ** 2
    + Math.cos(lat1 * rad) * Math.cos(lat2 * rad) * Math.sin(((lon2 - lon1) * rad) / 2) ** 2;
  return 6371000 * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
}

export function clearAlarm(): void {
  if (watch !== null) navigator.geolocation?.clearWatch(watch);
  watch = null;
  current = null;
  setSet(null);
}

function ring(stop: AlarmStop): void {
  try { navigator.vibrate?.([400, 200, 400, 200, 800, 200, 800]); } catch { /* not allowed */ }
  playChime();
  const name = stop.name || t('alarm.yourStop');
  setRinging(name);
  if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
    try {
      new Notification(t('alarm.notifTitle'), { body: t('alarm.notifBody', { stop: name }), icon: '/icons/icon-192.png' });
    } catch { /* some phones only allow them from the service worker */ }
  }
  clearAlarm();
}

/** Sets the alarm on this stop, or removes it when it is already set there. */
export function toggleAlarm(stop: AlarmStop): void {
  if (!stop.id) return;
  const same = current?.id === String(stop.id);
  clearAlarm();
  if (same) return;
  if (typeof Notification !== 'undefined' && Notification.permission === 'default') void Notification.requestPermission();
  current = { ...stop, id: String(stop.id), name: stop.name || t('stop.fallbackName') };
  setSet(current);
  watch = navigator.geolocation?.watchPosition(({ coords }) => {
    const target = current;
    if (!target || !Number.isFinite(target.lat) || !Number.isFinite(target.lon)) return;
    if (distance(coords.latitude, coords.longitude, target.lat!, target.lon!) < NEAR_M) ring(target);
  }, () => {}, { enableHighAccuracy: true, timeout: 10000, maximumAge: 5000 }) ?? null;
}
