/**
 * Shared classic-script & stylesheet lazy loader for Arribo!.
 * Exposes window.TransitAssets.
 *
 * Reuses the ?v= version query detection from i18n.js and the dynamic Leaflet
 * injection pattern from observatori.js, with in-flight promise deduplication
 * and strict sequential dependency ordering.
 */
(function (global) {
  'use strict';

  const LEAFLET_CSS = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.css';
  const LEAFLET_CSS_SRI = 'sha256-p4NxAoJBhIIN+hmNHrzRCf9tD/miZyoHS5obTRR9BMY=';
  const LEAFLET_JS = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.js';
  const LEAFLET_JS_SRI = 'sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo=';

  const pendingScripts = new Map();
  const loadedScripts = new Set();
  const pendingStyles = new Map();
  const loadedStyles = new Set();

  function detectVersionQuery() {
    const doc = global.document;
    if (!doc) return '';
    const src = doc.currentScript?.getAttribute?.('src')
      || doc.currentScript?.src
      || doc.querySelector?.('script[src*="/js/assetLoader.js"]')?.getAttribute?.('src')
      || doc.querySelector?.('script[src*="/js/i18n.js"]')?.getAttribute?.('src')
      || doc.querySelector?.('link[href*="/css/base.css"]')?.getAttribute?.('href')
      || '';
    const q = src.indexOf('?');
    return q >= 0 ? src.slice(q) : '';
  }

  const versionQuery = detectVersionQuery();

  function versionedUrl(assetPath) {
    if (!assetPath || typeof assetPath !== 'string') return '';
    if (!assetPath.startsWith('/') || assetPath.includes('?')) return assetPath;
    return `${assetPath}${versionQuery}`;
  }

  function loadStyle(href, opts = {}) {
    const resolved = versionedUrl(href);
    if (!resolved) return Promise.resolve(false);
    if (loadedStyles.has(resolved)) return Promise.resolve(true);
    if (pendingStyles.has(resolved)) return pendingStyles.get(resolved);

    const doc = global.document;
    const container = doc?.head || doc?.documentElement;
    if (!doc?.createElement || !container?.appendChild) {
      return Promise.resolve(false);
    }

    const existing = doc.querySelector?.(`link[rel="stylesheet"][href="${resolved}"], link[rel="stylesheet"][href="${href}"]`);
    if (existing) {
      if (existing.sheet) {
        loadedStyles.add(resolved);
        return Promise.resolve(true);
      }
      const p = new Promise(resolve => {
        existing.addEventListener?.('load', () => {
          loadedStyles.add(resolved);
          pendingStyles.delete(resolved);
          resolve(true);
        }, { once: true });
        existing.addEventListener?.('error', () => {
          pendingStyles.delete(resolved);
          resolve(false);
        }, { once: true });
      });
      pendingStyles.set(resolved, p);
      return p;
    }

    const promise = new Promise(resolve => {
      const link = doc.createElement('link');
      link.rel = 'stylesheet';
      link.href = resolved;
      if (opts.integrity) link.integrity = opts.integrity;
      if (opts.crossOrigin !== undefined) link.crossOrigin = opts.crossOrigin;
      link.onload = () => {
        loadedStyles.add(resolved);
        pendingStyles.delete(resolved);
        resolve(true);
      };
      link.onerror = () => {
        pendingStyles.delete(resolved);
        resolve(false);
      };
      container.appendChild(link);
    });
    pendingStyles.set(resolved, promise);
    return promise;
  }

  function loadScript(src, opts = {}) {
    const resolved = versionedUrl(src);
    if (!resolved) return Promise.resolve(false);
    if (typeof opts.isLoaded === 'function' && opts.isLoaded()) {
      loadedScripts.add(resolved);
      return Promise.resolve(true);
    }
    if (loadedScripts.has(resolved)) return Promise.resolve(true);
    if (pendingScripts.has(resolved)) return pendingScripts.get(resolved);

    const doc = global.document;
    const container = doc?.head || doc?.documentElement;
    if (!doc?.createElement || !container?.appendChild) {
      return Promise.resolve(false);
    }

    const existing = doc.querySelector?.(`script[src="${resolved}"], script[src="${src}"]`);
    if (existing) {
      const p = new Promise(resolve => {
        existing.addEventListener?.('load', () => {
          loadedScripts.add(resolved);
          pendingScripts.delete(resolved);
          resolve(true);
        }, { once: true });
        existing.addEventListener?.('error', () => {
          pendingScripts.delete(resolved);
          resolve(false);
        }, { once: true });
      });
      pendingScripts.set(resolved, p);
      return p;
    }

    const promise = new Promise(resolve => {
      const script = doc.createElement('script');
      script.src = resolved;
      script.async = false;
      if (opts.integrity) script.integrity = opts.integrity;
      if (opts.crossOrigin !== undefined) script.crossOrigin = opts.crossOrigin;
      script.onload = () => {
        loadedScripts.add(resolved);
        pendingScripts.delete(resolved);
        resolve(true);
      };
      script.onerror = () => {
        pendingScripts.delete(resolved);
        resolve(false);
      };
      container.appendChild(script);
    });
    pendingScripts.set(resolved, promise);
    return promise;
  }

  async function loadScriptsInOrder(items) {
    let ok = true;
    for (const item of items) {
      const src = typeof item === 'string' ? item : item.src;
      const opts = typeof item === 'string' ? {} : item;
      const loaded = await loadScript(src, opts);
      if (!loaded) ok = false;
    }
    return ok;
  }

  let leafletPromise = null;
  function ensureLeaflet() {
    const cssPromise = loadStyle(LEAFLET_CSS, { integrity: LEAFLET_CSS_SRI, crossOrigin: '' });
    if (typeof global.L !== 'undefined') {
      return cssPromise.then(() => true);
    }
    if (leafletPromise) return leafletPromise;
    leafletPromise = Promise.all([
      cssPromise,
      loadScript(LEAFLET_JS, {
        integrity: LEAFLET_JS_SRI,
        crossOrigin: '',
        isLoaded: () => typeof global.L !== 'undefined'
      })
    ]).then(([, jsOk]) => {
      if (!jsOk && typeof global.L === 'undefined') leafletPromise = null;
      return Boolean(jsOk || typeof global.L !== 'undefined');
    });
    return leafletPromise;
  }

  function ensureLineMap() {
    const styleP = loadStyle('/css/map.css');
    const scriptsP = ensureLeaflet().then(() =>
      loadScript('/js/map.js', { isLoaded: () => typeof global.TransitMap === 'function' })
    );
    return Promise.all([styleP, scriptsP]).then(([, ok]) => ok);
  }

  function ensureNetworkMap() {
    const styleP = loadStyle('/css/map.css');
    const scriptsP = ensureLeaflet().then(() =>
      loadScriptsInOrder([
        { src: '/js/map.js', isLoaded: () => typeof global.TransitMap === 'function' },
        { src: '/js/networkMap.js', isLoaded: () => typeof global.NetworkMap === 'function' },
        { src: '/js/appNetworkMap.js', isLoaded: () => Boolean(global.TransitApp?.prototype?._networkMapControllerLoaded) }
      ])
    );
    return Promise.all([styleP, scriptsP]).then(([, ok]) => ok);
  }

  function ensureLineView() {
    return Promise.all([
      loadStyle('/css/line-view.css'),
      loadStyle('/css/modals.css'),
      ensureLineMap(),
      loadScript('/js/appLineView.js', { isLoaded: () => Boolean(global.TransitApp?.prototype?._lineViewModuleLoaded) })
    ]).then(([, , mapOk, viewOk]) => Boolean(mapOk && viewOk));
  }

  function ensureStopModal() {
    return Promise.all([
      loadStyle('/css/modals.css'),
      loadScript('/js/appStopModal.js', { isLoaded: () => Boolean(global.TransitApp?.prototype?._stopModalModuleLoaded) })
    ]).then(([, ok]) => Boolean(ok));
  }

  function ensureLinePicker() {
    return Promise.all([
      loadStyle('/css/modals.css'),
      loadScript('/js/appLinePicker.js', { isLoaded: () => Boolean(global.TransitApp?.prototype?._linePickerModuleLoaded) })
    ]).then(([, ok]) => Boolean(ok));
  }

  function ensureDisruptionsModal() {
    return Promise.all([
      loadStyle('/css/modals.css'),
      loadScript('/js/appDisruptions.js', { isLoaded: () => Boolean(global.TransitApp?.prototype?._disruptionsModuleLoaded) })
    ]).then(([, ok]) => Boolean(ok));
  }

  function ensureInlinePlanner() {
    return Promise.all([
      loadStyle('/css/modals.css'),
      loadStyle('/css/planner-inline.css'),
      loadScript('/js/appPlanner.js', { isLoaded: () => Boolean(global.TransitApp?.prototype?._plannerModuleLoaded) })
    ]).then(([, , ok]) => Boolean(ok));
  }

  global.TransitAssets = {
    versionQuery,
    versionedUrl,
    loadStyle,
    loadScript,
    loadScriptsInOrder,
    ensureLeaflet,
    ensureLineMap,
    ensureNetworkMap,
    ensureLineView,
    ensureStopModal,
    ensureLinePicker,
    ensureDisruptionsModal,
    ensureInlinePlanner
  };
})(typeof window !== 'undefined' ? window : globalThis);
