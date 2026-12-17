/**
 * Service-worker lifecycle, offline/online banner, and update prompt controller.
 */
import { ArriboI18n } from '../i18n/i18n.js';

let initialized = false;
let accepted = false;
let reloaded = false;
let registeredPlanner = null;
let registeredMainApp = null;

let connectivityImpl = {
  isOffline: () => (typeof navigator !== 'undefined' && navigator.onLine === false),
  markOnline() {},
  sync() {}
};

function t(key, fallback) {
  if (!ArriboI18n) return fallback;
  const value = ArriboI18n.t(key);
  return !value || value === key ? fallback : value;
}

export function registerPlannerApp(app) {
  registeredPlanner = app || null;
}

export function registerMainApp(app) {
  registeredMainApp = app || null;
}

export const ArriboConnectivity = {
  isOffline() {
    return connectivityImpl.isOffline();
  },
  markOnline() {
    return connectivityImpl.markOnline();
  },
  sync() {
    return connectivityImpl.sync();
  },
  registerPlanner: registerPlannerApp,
  registerMainApp
};

export function init() {
  if (initialized) return;
  if (typeof document === 'undefined' || !document || typeof document.createElement !== 'function') return;
  if (!document.body) {
    document.addEventListener?.('DOMContentLoaded', init, { once: true });
    return;
  }
  initialized = true;
  const banner = document.createElement('div');
  banner.className = 'connection-banner';
  banner.setAttribute('role', 'status');
  banner.hidden = true;
  document.body.appendChild(banner);
  const update = document.createElement('button');
  update.type = 'button';
  update.className = 'update-banner';
  update.setAttribute('role', 'status');
  update.setAttribute('aria-live', 'polite');
  update.hidden = true;
  update.addEventListener('click', applyUpdate);
  document.body.appendChild(update);

  let verifiedOnline = false;
  const isOffline = () => !verifiedOnline && typeof navigator !== 'undefined' && navigator.onLine === false;
  const applyLabels = () => {
    update.textContent = t('pwa.updateAvailable', 'Nova versió disponible · Actualitzar');
    banner.textContent = t('pwa.offlineBanner', 'Sense connexió · Les arribades no estan actualitzades. Els trajectes desats continuen disponibles.');
  };
  applyLabels();
  document.addEventListener('arribo:lang', applyLabels);
  const getPlanner = () => registeredPlanner || (typeof globalThis !== 'undefined' ? globalThis.planApp : null);
  const getMain = () => registeredMainApp || (typeof globalThis !== 'undefined' ? globalThis.transitApp : null);
  const applyState = (offline, triggerRecovery = true) => {
    document.documentElement.classList.toggle('is-offline', offline);
    banner.hidden = !offline;
    applyLabels();
    const planner = getPlanner();
    planner?.updateConnectivityStatus?.(offline);
    if (offline) {
      planner?.stopPolling();
    } else if (triggerRecovery) {
      if (planner?.lastSearchUrl) { planner.refreshLiveDepartures(); planner.startPolling(); }
      const mainApp = getMain();
      if (mainApp?.activeLineId) {
        mainApp.refreshAllData?.(false);
      }
    }
  };
  const onOnline = () => {
    verifiedOnline = false;
    applyState(false, true);
  };
  const onOffline = () => {
    verifiedOnline = false;
    applyState(true, false);
  };
  connectivityImpl = {
    isOffline,
    markOnline() {
      const wasOffline = document.documentElement.classList.contains('is-offline') || !banner.hidden;
      if (navigator.onLine === false) verifiedOnline = true;
      if (wasOffline) applyState(false, false);
      else getPlanner()?.updateConnectivityStatus?.(false);
    },
    sync() {
      applyState(isOffline(), false);
    }
  };
  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('online', onOnline);
    window.addEventListener('offline', onOffline);
  }
  applyState(isOffline(), true);
  if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return;
  const register = async () => {
    try {
      const registration = await navigator.serviceWorker.register('/sw.js');
      const warmLocale = () => {
        const lang = ArriboI18n?.lang;
        if (lang !== 'es' && lang !== 'en') return;
        const worker = registration.active || navigator.serviceWorker.controller;
        if (worker) {
          worker.postMessage({ type: 'WARM_LOCALE', lang });
          return;
        }
        navigator.serviceWorker.ready?.then(reg => {
          const activeLang = ArriboI18n?.lang;
          if (activeLang === 'es' || activeLang === 'en') {
            reg?.active?.postMessage({ type: 'WARM_LOCALE', lang: activeLang });
          }
        }).catch(() => {});
      };
      warmLocale();
      document.addEventListener('arribo:lang', warmLocale);
      const inspect = () => { update.hidden = !registration.waiting; };
      inspect();
      registration.addEventListener('updatefound', () => {
        inspect();
        const sw = registration.installing || registration.waiting;
        sw?.addEventListener('statechange', inspect);
      });
      document.addEventListener('visibilitychange', () => {
        if (!document.hidden) {
          inspect();
          registration.update?.()?.catch?.(() => {});
        }
      });
      navigator.serviceWorker.addEventListener('controllerchange', () => {
        inspect();
        if (!accepted || reloaded) return;
        reloaded = true;
        location.reload();
      });
    } catch { /* The regular online app remains usable without a worker. */ }
  };
  if (document.readyState === 'complete') register();
  else window.addEventListener('load', register, { once: true });
}

export async function applyUpdate() {
  const registration = await navigator.serviceWorker?.getRegistration();
  if (!registration?.waiting) return;
  accepted = true;
  registration.waiting.postMessage({ type: 'SKIP_WAITING' });
}

export const TransitPwa = Object.freeze({ init, applyUpdate });
