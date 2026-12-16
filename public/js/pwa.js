(function (global) {
  'use strict';
  let initialized = false;
  let accepted = false;
  let reloaded = false;
  function t(key, fallback) {
    return global.ArriboI18n ? global.ArriboI18n.t(key) : fallback;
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
    const updateRegion = document.createElement('div');
    updateRegion.className = 'update-banner-region';
    updateRegion.setAttribute('role', 'status');
    updateRegion.setAttribute('aria-live', 'polite');
    const update = document.createElement('button');
    update.type = 'button';
    update.className = 'update-banner';
    update.hidden = true;
    update.addEventListener('click', applyUpdate);
    updateRegion.appendChild(update);
    document.body.appendChild(updateRegion);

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
        const inspect = () => { update.hidden = !registration.waiting; };
        inspect();
        registration.addEventListener('updatefound', () => {
          inspect();
          const sw = registration.installing || registration.waiting;
          sw?.addEventListener('statechange', inspect);
        });
        document.addEventListener('visibilitychange', () => {
          if (!document.hidden) inspect();
        });
        global.navigator.serviceWorker.addEventListener('controllerchange', () => {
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
})(window);
