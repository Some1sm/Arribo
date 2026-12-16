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
    let stack = document.querySelector('.bottom-notice-stack');
    if (!stack) {
      stack = document.createElement('div');
      stack.className = 'bottom-notice-stack';
      stack.id = 'bottom-notice-stack';
      document.body.appendChild(stack);
    }

    const updateStackOffset = () => {
      const rect = stack.getBoundingClientRect();
      const offset = rect.height > 0 ? `${Math.ceil(rect.height)}px` : '0px';
      document.documentElement.style.setProperty('--bottom-stack-offset', offset);
    };

    const adoptCookieBanners = () => {
      for (const el of document.querySelectorAll('.cookie-banner')) {
        if (el.parentElement !== stack) {
          stack.appendChild(el);
        }
      }
      updateStackOffset();
    };

    const update = document.createElement('button');
    update.type = 'button';
    update.className = 'update-banner';
    update.setAttribute('role', 'status');
    update.setAttribute('aria-live', 'polite');
    update.hidden = true;
    update.addEventListener('click', applyUpdate);
    stack.appendChild(update);

    const banner = document.createElement('div');
    banner.className = 'connection-banner';
    banner.setAttribute('role', 'status');
    banner.hidden = true;
    stack.appendChild(banner);

    adoptCookieBanners();

    if (typeof global.ResizeObserver === 'function') {
      const ro = new global.ResizeObserver(updateStackOffset);
      ro.observe(stack);
    }
    if (typeof global.MutationObserver === 'function') {
      const bodyObserver = new global.MutationObserver((mutations) => {
        let adopted = false;
        for (const m of mutations) {
          for (const node of m.addedNodes) {
            if (node.nodeType === 1 && node.classList?.contains('cookie-banner') && node.parentElement !== stack) {
              stack.appendChild(node);
              adopted = true;
            }
          }
        }
        if (adopted) updateStackOffset();
      });
      bodyObserver.observe(document.body, { childList: true });
    }

    const applyLabels = () => {
      update.textContent = t('pwa.updateAvailable', 'Nova versió disponible · Actualitzar');
      banner.textContent = t('pwa.offlineBanner', 'Sense connexió · Les arribades no estan actualitzades. Els trajectes desats continuen disponibles.');
      updateStackOffset();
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
        const inspect = () => {
          update.hidden = !registration.waiting;
          updateStackOffset();
        };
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
