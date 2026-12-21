(function (global) {
  'use strict';
  const UPDATE_RESET_TIMEOUT_MS = 10000;
  const LANG_NOTICE_AUTO_HIDE_MS = 6000;
  let initialized = false;
  let accepted = false;
  let updating = false;
  let reloaded = false;
  let updateResetTimer = null;
  let updateBtn = null;
  let dismissBtn = null;
  let applyLabelsFn = null;
  let inspectFn = null;
  function t(key, fallback) {
    if (!global.ArriboI18n) return fallback;
    const value = global.ArriboI18n.t(key);
    return !value || value === key ? fallback : value;
  }
  function clearUpdateResetTimer() {
    if (updateResetTimer !== null) {
      clearTimeout(updateResetTimer);
      updateResetTimer = null;
    }
  }
  function resetUpdatingState() {
    clearUpdateResetTimer();
    updating = false;
    accepted = false;
    if (updateBtn) {
      updateBtn.disabled = false;
      updateBtn.removeAttribute?.('aria-busy');
    }
    applyLabelsFn?.();
    inspectFn?.();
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
    const langNotice = document.createElement('div');
    langNotice.className = 'lang-error-notice';
    langNotice.setAttribute('role', 'status');
    langNotice.setAttribute('aria-live', 'off');
    langNotice.hidden = true;
    const langNoticeText = document.createElement('span');
    langNoticeText.className = 'lang-error-notice-text';
    const langNoticeDismiss = document.createElement('button');
    langNoticeDismiss.type = 'button';
    langNoticeDismiss.className = 'lang-error-notice-dismiss';
    langNoticeDismiss.textContent = '×';
    langNotice.appendChild?.(langNoticeText);
    langNotice.appendChild?.(langNoticeDismiss);
    document.body.appendChild(langNotice);
    let langNoticeTimer = null;
    const hideLangNotice = () => {
      if (langNoticeTimer !== null) {
        clearTimeout(langNoticeTimer);
        langNoticeTimer = null;
      }
      langNotice.hidden = true;
    };
    const showLangNotice = (message) => {
      if (langNoticeTimer !== null) {
        clearTimeout(langNoticeTimer);
        langNoticeTimer = null;
      }
      langNoticeText.textContent = message || t('pwa.langOfflineError', "Cal connexió per canviar d'idioma.");
      langNotice.hidden = false;
      langNoticeTimer = setTimeout(() => {
        langNoticeTimer = null;
        langNotice.hidden = true;
      }, LANG_NOTICE_AUTO_HIDE_MS);
    };
    langNoticeDismiss.addEventListener('click', hideLangNotice);
    document.addEventListener('arribo:lang-error', (ev) => {
      showLangNotice(ev?.detail?.message);
    });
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
    updateBtn = update;
    dismissBtn = dismiss;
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
      update.textContent = updating
        ? t('pwa.updating', 'Actualitzant...')
        : t('pwa.updateAvailable', 'Nova versió disponible · Actualitzar');
      dismiss.setAttribute('aria-label', t('pwa.dismissUpdate', "Amaga l'avís d'actualització"));
      banner.textContent = t('pwa.offlineBanner', 'Sense connexió · Les arribades no estan actualitzades. Els trajectes desats continuen disponibles.');
      langNoticeDismiss.setAttribute('aria-label', t('pwa.dismissNotice', "Tanca l'avís"));
      if (!update.hidden && !dismiss.hidden) syncDismissPos();
    };
    applyLabelsFn = applyLabels;
    applyLabels();
    document.addEventListener('arribo:lang', () => {
      hideLangNotice();
      applyLabels();
    });
    global.addEventListener?.('resize', syncDismissPos);
    if (typeof global.ResizeObserver === 'function') {
      try {
        const updateResizeObserver = new global.ResizeObserver(syncDismissPos);
        updateResizeObserver.observe(update);
      } catch {}
    }
    const recoverMaps = () => {
      const transit = global.transitApp;
      const planner = global.planApp;
      const obs = global.observatoriApp;
      const needsTransitMap = Boolean(transit?.mapController && !transit.mapController.map);
      const needsNetworkMap = Boolean(transit?.networkMap && !transit.networkMap.map);
      const needsPlanMap = Boolean(planner?.mapController && !planner.mapController.map);
      const needsObsMap = Boolean(obs && !obs.gpsGapMap && typeof obs.ensureGpsGapMap === 'function' && document.getElementById?.('gps-gaps-map'));
      if (!needsTransitMap && !needsNetworkMap && !needsPlanMap && !needsObsMap) return;
      const ensureLeaflet = global.TransitUtils?.ensureLeafletLoaded || global.__ArriboShared?.ensureLeafletLoaded;
      const ready = typeof ensureLeaflet === 'function' ? ensureLeaflet() : Promise.resolve();
      Promise.resolve(ready).then(() => {
        if (typeof L === 'undefined' && typeof global.L === 'undefined') return;
        if (needsTransitMap && transit?.mapController && !transit.mapController.map) {
          transit.mapController.initMap?.();
          if (transit.activeLineId) transit.refreshAllData?.(false);
        }
        if (needsNetworkMap && transit?.networkMap && !transit.networkMap.map) {
          transit.networkMap.initMap?.();
          if (transit.networkMap.map) {
            if (transit.currentTheme) transit.networkMap.setTheme?.(transit.currentTheme);
            transit.refreshNetworkMap?.(true);
          }
        }
        if (needsPlanMap && planner?.mapController && !planner.mapController.map) {
          planner.mapController.initMap?.();
          if (planner.mapController.map) {
            planner.mapController.map.setView?.([41.72, 1.82], 8);
            if (typeof planner.handleMapPickClick === 'function') {
              planner.mapController.map.on?.('click', (e) => planner.handleMapPickClick(e));
            }
          }
        }
        if (needsObsMap && obs && !obs.gpsGapMap) {
          const mounted = obs.ensureGpsGapMap();
          if (mounted && obs._gpsGapData) {
            obs.renderGpsGaps?.(obs._gpsGapData);
          }
        }
      }).catch(() => {});
    };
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
        recoverMaps();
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
        const ALL_I18N_NAMESPACES = ['common', 'main', 'plan', 'dades', 'static'];
        const warmLocale = () => {
          const lang = global.ArriboI18n?.lang;
          if (lang !== 'es' && lang !== 'en') return;
          const worker = registration.active || global.navigator.serviceWorker.controller;
          if (worker) {
            worker.postMessage({ type: 'WARM_LOCALE', lang, namespaces: ALL_I18N_NAMESPACES.slice() });
            return;
          }
          global.navigator.serviceWorker.ready?.then(reg => {
            const activeLang = global.ArriboI18n?.lang;
            if (activeLang === 'es' || activeLang === 'en') {
              reg?.active?.postMessage({ type: 'WARM_LOCALE', lang: activeLang, namespaces: ALL_I18N_NAMESPACES.slice() });
            }
          }).catch(() => {});
        };
        warmLocale();
        document.addEventListener('arribo:lang', warmLocale);
        const inspect = () => {
          const show = Boolean(registration.waiting && registration.waiting !== dismissedWorker);
          update.hidden = !show;
          dismiss.hidden = !show || updating;
          if (show && !updating) {
            if (typeof global.requestAnimationFrame === 'function') global.requestAnimationFrame(syncDismissPos);
            else syncDismissPos();
          }
        };
        inspectFn = inspect;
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
          clearUpdateResetTimer();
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
    if (updating) return;
    updating = true;
    if (updateBtn) {
      updateBtn.disabled = true;
      updateBtn.setAttribute('aria-busy', 'true');
      updateBtn.textContent = t('pwa.updating', 'Actualitzant...');
    }
    if (dismissBtn) dismissBtn.hidden = true;
    const registration = await global.navigator.serviceWorker?.getRegistration();
    if (!registration?.waiting) {
      resetUpdatingState();
      return;
    }
    accepted = true;
    clearUpdateResetTimer();
    updateResetTimer = setTimeout(() => {
      if (!reloaded) resetUpdatingState();
    }, UPDATE_RESET_TIMEOUT_MS);
    registration.waiting.postMessage({ type: 'SKIP_WAITING' });
  }
  global.TransitPwa = Object.freeze({ init, applyUpdate });
})(typeof window !== 'undefined' ? window : globalThis);
