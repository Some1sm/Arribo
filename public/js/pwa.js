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
    const update = document.createElement('button');
    update.type = 'button';
    update.className = 'update-banner';
    update.setAttribute('role', 'status');
    update.setAttribute('aria-live', 'polite');
    update.hidden = true;
    update.addEventListener('click', applyUpdate);
    document.body.appendChild(update);

    let cookieBanner = null;
    let cookieText = null;
    let cookieBtn = null;
    const COOKIE_NOTICE_KEY = 'arribo_cookie_notice';
    const isCookieNoticeAccepted = () => global.TransitCookies?.get?.(COOKIE_NOTICE_KEY) === '1';
    if (!isCookieNoticeAccepted()) {
      cookieBanner = document.createElement('div');
      cookieBanner.className = 'cookie-banner';
      cookieBanner.setAttribute('role', 'region');
      cookieText = document.createElement('p');
      cookieText.className = 'cookie-banner-text';
      cookieBtn = document.createElement('button');
      cookieBtn.type = 'button';
      cookieBtn.className = 'btn btn-primary btn-sm cookie-banner-btn';
      cookieBtn.addEventListener('click', () => {
        global.TransitCookies?.set?.(COOKIE_NOTICE_KEY, '1');
        cookieBanner?.remove();
        cookieBanner = null;
      });
      cookieBanner.appendChild(cookieText);
      cookieBanner.appendChild(cookieBtn);
      document.body.appendChild(cookieBanner);
    }

    const applyLabels = () => {
      update.textContent = t('pwa.updateAvailable', 'Nova versió disponible · Actualitzar');
      banner.textContent = t('pwa.offlineBanner', 'Sense connexió · Les arribades no estan actualitzades. Els trajectes desats continuen disponibles.');
      if (cookieBanner && cookieText && cookieBtn) {
        cookieBanner.setAttribute('aria-label', t('cookie.bannerAria', 'Avís de cookies'));
        cookieText.textContent = t('cookie.bannerText', 'Utilitzem cookies tècniques desades al teu dispositiu per recordar els filtres del mapa, l’idioma i les preferències locals. Sense seguiment ni publicitat.');
        cookieBtn.textContent = t('cookie.accept', 'Entesos');
      }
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
