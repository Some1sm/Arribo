(function (global) {
  'use strict';
  let initialized = false;
  let accepted = false;
  let reloaded = false;
  function t(key, fallback) {
    if (!global.ArriboI18n) return fallback;
    const value = global.ArriboI18n.t(key);
    return !value || value === key ? fallback : value;
  }
  function init() {
    if (initialized) return;
    if (!document.body) {
      document.addEventListener('DOMContentLoaded', init, { once: true });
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

    const applyLabels = () => {
      update.textContent = t('pwa.updateAvailable', 'Nova versió disponible · Actualitzar');
      banner.textContent = t('pwa.offlineBanner', 'Sense connexió · Les arribades no estan actualitzades. Els trajectes desats continuen disponibles.');
    };
    applyLabels();
    document.addEventListener('arribo:lang', applyLabels);
    const state = () => {
      const offline = global.navigator.onLine === false;
      document.documentElement.classList.toggle('is-offline', offline);
      banner.hidden = !offline;
      applyLabels();
      const planner = global.planApp;
      if (offline) planner?.stopPolling();
      else if (planner?.lastSearchUrl) { planner.refreshLiveDepartures(); planner.startPolling(); }
      if (!offline && global.transitApp?.activeLineId) {
        global.transitApp.refreshAllData?.(false);
      }
    };
    global.addEventListener('online', state);
    global.addEventListener('offline', state);
    state();
    if (!('serviceWorker' in global.navigator)) return;
    const register = async () => {
      try {
        const registration = await global.navigator.serviceWorker.register('/sw.js');
        const warmLocale = () => {
          const lang = global.ArriboI18n?.lang;
          if (lang !== 'es' && lang !== 'en') return;
          const worker = registration.active || global.navigator.serviceWorker.controller;
          if (worker) {
            worker.postMessage({ type: 'WARM_LOCALE', lang });
            return;
          }
          global.navigator.serviceWorker.ready?.then(reg => {
            const activeLang = global.ArriboI18n?.lang;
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
        global.navigator.serviceWorker.addEventListener('controllerchange', () => {
          inspect();
          if (!accepted || reloaded) return;
          reloaded = true;
          global.location.reload();
        });
      } catch { /* The regular online app remains usable without a worker. */ }
    };
    if (document.readyState === 'complete') register();
    else global.addEventListener('load', register, { once: true });
  }
  async function applyUpdate() {
    const registration = await global.navigator.serviceWorker?.getRegistration();
    if (!registration?.waiting) return;
    accepted = true;
    registration.waiting.postMessage({ type: 'SKIP_WAITING' });
  }
  global.TransitPwa = Object.freeze({ init, applyUpdate });
})(typeof window !== 'undefined' ? window : globalThis);
