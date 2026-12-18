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
    const dismiss = document.createElement('button');
    dismiss.type = 'button';
    dismiss.className = 'update-banner-dismiss';
    dismiss.textContent = '×';
    dismiss.hidden = true;
    let dismissedWorker = null;
    const syncDismissPos = () => {
      if (dismiss.hidden || typeof update.getBoundingClientRect !== 'function') return;
      const r = update.getBoundingClientRect();
      if (!r || !r.width) return;
      dismiss.style.left = `${Math.round(r.right - 34)}px`;
      dismiss.style.top = `${Math.round(r.top + (r.height - 28) / 2)}px`;
      dismiss.style.bottom = 'auto';
      dismiss.style.right = 'auto';
      dismiss.style.transform = 'none';
    };
    const hideUpdate = () => {
      update.hidden = true;
      dismiss.hidden = true;
    };
    document.body.appendChild(dismiss);

    let verifiedOnline = false;
    const isOffline = () => !verifiedOnline && global.navigator.onLine === false;
    const applyLabels = () => {
      update.textContent = t('pwa.updateAvailable', 'Nova versió disponible · Actualitzar');
      dismiss.setAttribute('aria-label', t('pwa.dismissUpdate', "Amaga l'avís d'actualització"));
      banner.textContent = t('pwa.offlineBanner', 'Sense connexió · Les arribades no estan actualitzades. Els trajectes desats continuen disponibles.');
      if (!update.hidden) syncDismissPos();
    };
    applyLabels();
    document.addEventListener('arribo:lang', applyLabels);
    global.addEventListener?.('resize', syncDismissPos);
    const applyState = (offline, triggerRecovery = true) => {
      document.documentElement.classList.toggle('is-offline', offline);
      banner.hidden = !offline;
      applyLabels();
      const planner = global.planApp;
      planner?.updateConnectivityStatus?.(offline);
      if (offline) {
        planner?.stopPolling();
      } else if (triggerRecovery) {
        if (planner?.lastSearchUrl) { planner.refreshLiveDepartures(); planner.startPolling(); }
        if (global.transitApp?.activeLineId) {
          global.transitApp.refreshAllData?.(false);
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
    global.ArriboConnectivity = {
      isOffline,
      markOnline() {
        const wasOffline = document.documentElement.classList.contains('is-offline') || !banner.hidden;
        if (global.navigator.onLine === false) verifiedOnline = true;
        if (wasOffline) applyState(false, false);
        else global.planApp?.updateConnectivityStatus?.(false);
      },
      sync() {
        applyState(isOffline(), false);
      }
    };
    global.addEventListener('online', onOnline);
    global.addEventListener('offline', onOffline);
    applyState(isOffline(), true);
    if (!('serviceWorker' in global.navigator)) return;
    const register = async () => {
      try {
        const registration = await global.navigator.serviceWorker.register('/sw.js');
        dismiss.addEventListener('click', () => {
          dismissedWorker = registration.waiting || null;
          hideUpdate();
        });
        const warmLocale = () => {
          const lang = global.ArriboI18n?.lang;
          if (lang !== 'es' && lang !== 'en') return;
          const namespaces = Array.isArray(global.ArriboI18n?.namespaces) && global.ArriboI18n.namespaces.length
            ? global.ArriboI18n.namespaces
            : ['common', 'main'];
          const worker = registration.active || global.navigator.serviceWorker.controller;
          if (worker) {
            worker.postMessage({ type: 'WARM_LOCALE', lang, namespaces });
            return;
          }
          global.navigator.serviceWorker.ready?.then(reg => {
            const activeLang = global.ArriboI18n?.lang;
            if (activeLang === 'es' || activeLang === 'en') {
              const activeNs = Array.isArray(global.ArriboI18n?.namespaces) && global.ArriboI18n.namespaces.length
                ? global.ArriboI18n.namespaces
                : ['common', 'main'];
              reg?.active?.postMessage({ type: 'WARM_LOCALE', lang: activeLang, namespaces: activeNs });
            }
          }).catch(() => {});
        };
        warmLocale();
        document.addEventListener('arribo:lang', warmLocale);
        const inspect = () => {
          const show = Boolean(registration.waiting && registration.waiting !== dismissedWorker);
          update.hidden = !show;
          dismiss.hidden = !show;
          if (show) {
            if (typeof global.requestAnimationFrame === 'function') global.requestAnimationFrame(syncDismissPos);
            else syncDismissPos();
          }
        };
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
