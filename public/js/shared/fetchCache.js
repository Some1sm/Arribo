/**
 * Shared fetch deduplication/cache, service area, season provenance, tile URL,
 * and lazy Leaflet loader for Arribo!. Attaches helpers to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});

  const seasonPillState = new Map();
  const sharedFetchEntries = new Map();
  let leafletPromise = null;

  function localizeSeasonSource(rawSource) {
    const rawSrc = String(rawSource || '').trim();
    if (!rawSrc) return shared.t('util.season.srcUnknown', null, 'desconeguda');
    const lower = rawSrc.toLowerCase();
    if (lower === 'calendar') return shared.t('util.season.srcCalendar', null, 'calendari');
    if (lower === 'default') return shared.t('util.season.srcDefault', null, 'per defecte');
    const defMatch = rawSrc.match(/^default\s*\((.+)\)$/i);
    if (defMatch) {
      const reason = defMatch[1].trim();
      if (/no summer window covers this date/i.test(reason)) {
        return shared.t('util.season.srcDefaultNoSummer', null, "per defecte (cap període d'estiu cobreix avui)");
      }
      return shared.t('util.season.srcDefaultReason', { reason }, 'per defecte ({reason})');
    }
    const noticeMatch = rawSrc.match(/^notice\b(?:\s*[:(-]?\s*(.+?)\)?)?$/i);
    if (noticeMatch) {
      const detail = (noticeMatch[1] || '').trim();
      return detail
        ? shared.t('util.season.srcNoticeDetail', { detail }, "avís de l'operador ({detail})")
        : shared.t('util.season.srcNotice', null, "avís de l'operador");
    }
    const winMatch = rawSrc.match(/^(?:summer[_\s-]?window|calendar[_\s-]?window|window|static)\b(?:\s*[:(-]?\s*(.+?)\)?)?$/i);
    if (winMatch) {
      const detail = (winMatch[1] || '').trim();
      return detail
        ? shared.t('util.season.srcWindowDetail', { detail }, 'calendari de temporada ({detail})')
        : shared.t('util.season.srcWindow', null, 'calendari de temporada');
    }
    return rawSrc;
  }

  function seasonProvenance(schedule) {
    if (!schedule?.season) return null;
    const known = schedule.seasonKnown !== false;
    const label = schedule.season === 'summer'
      ? shared.t('util.season.summer', null, 'Estiu')
      : shared.t('util.season.winter', null, 'Hivern');
    const text = known ? label : `${label}?`;
    const source = localizeSeasonSource(schedule.seasonSource);
    const title = [
      shared.t('util.season.active', { label }, 'Horari en vigor: {label}'),
      shared.t('util.season.source', { src: source }, 'Font: {src}'),
      known ? null : shared.t('util.season.unverified', null, 'Fora del període cobert per les dades: horari no verificat')
    ].filter(Boolean).join(' · ');
    return { season: schedule.season, known, label, text, source, title };
  }

  function renderSeasonPill(id, schedule) {
    const doc = global.document;
    const pill = doc?.getElementById(id);
    const prov = seasonProvenance(schedule);
    if (!pill || !prov) return null;
    pill.textContent = prov.text;
    pill.hidden = false;
    pill.title = prov.title;
    pill.classList.toggle('is-unverified', !prov.known);
    return { season: prov.season, known: prov.known };
  }

  async function showSeasonPill(id = 'header-season-pill') {
    const pill = global.document?.getElementById?.(id);
    if (!pill) return null;
    try {
      const res = await fetch('/api/health', { headers: { Accept: 'application/json' } });
      if (!res.ok) return null;
      const data = await res.json();
      const schedule = data?.schedule;
      if (!schedule?.season) return null;
      seasonPillState.set(id, schedule);
      return renderSeasonPill(id, schedule);
    } catch {
      return null;
    }
  }

  function makeAbortError() {
    const err = new Error('The operation was aborted.');
    err.name = 'AbortError';
    return err;
  }

  function awaitWithSignal(promise, signal) {
    if (!signal) return promise;
    if (signal.aborted) return Promise.reject(makeAbortError());
    return new Promise((resolve, reject) => {
      const onAbort = () => reject(makeAbortError());
      signal.addEventListener('abort', onAbort, { once: true });
      promise.then(
        (val) => {
          signal.removeEventListener('abort', onAbort);
          resolve(val);
        },
        (err) => {
          signal.removeEventListener('abort', onAbort);
          reject(err);
        }
      );
    });
  }

  function fetchSharedJson(key, url, { ttlMs = 15000, force = false, signal = null } = {}) {
    if (signal?.aborted) return Promise.reject(makeAbortError());
    if (typeof global.fetch !== 'function') return Promise.resolve(null);
    const now = Date.now();
    const existing = sharedFetchEntries.get(key);
    if (!force && existing) {
      if (existing.promise) return awaitWithSignal(existing.promise, signal);
      if (existing.value !== undefined && now - existing.at < ttlMs) {
        return Promise.resolve(existing.value);
      }
    }
    let req;
    try {
      req = Promise.resolve(global.fetch(url));
    } catch (err) {
      return Promise.reject(err);
    }
    const entry = { promise: null, value: undefined, at: 0 };
    const p = req
      .then(r => (r && r.ok ? r.json() : null))
      .then((data) => {
        if (data !== null && data !== undefined) {
          entry.value = data;
          entry.at = Date.now();
          entry.promise = null;
        } else if (sharedFetchEntries.get(key) === entry) {
          sharedFetchEntries.delete(key);
        }
        return data;
      })
      .catch((err) => {
        if (sharedFetchEntries.get(key) === entry) {
          sharedFetchEntries.delete(key);
        }
        throw err;
      });
    entry.promise = p;
    sharedFetchEntries.set(key, entry);
    return awaitWithSignal(p, signal);
  }

  function fetchLines(opts = {}) {
    return fetchSharedJson('lines', '/api/lines', { ttlMs: 60000, ...opts });
  }

  function fetchMoventisSummary(hours = 24, opts = {}) {
    const h = Number(hours) || 24;
    const url = `/api/moventis?hours=${encodeURIComponent(h)}&includeVehicles=false`;
    return fetchSharedJson(`moventis:${h}`, url, { ttlMs: 15000, ...opts });
  }

  function serviceArea() {
    let ops = null;
    try { ops = JSON.parse(global.localStorage?.getItem('arribo_operators_cache') || 'null'); } catch { ops = null; }
    if (!Array.isArray(ops)) return null;
    ops = ops.filter(o => o && o.trackable !== false);
    if (ops.length === 0) return null;
    const boxes = ops.map(o => o?.bounds).filter(b => b && [b.minLat, b.maxLat, b.minLon, b.maxLon].every(Number.isFinite));
    if (boxes.length === 0) return null;
    const box = {
      minLat: Math.min(...boxes.map(b => b.minLat)),
      maxLat: Math.max(...boxes.map(b => b.maxLat)),
      minLon: Math.min(...boxes.map(b => b.minLon)),
      maxLon: Math.max(...boxes.map(b => b.maxLon))
    };
    const single = ops.length === 1 && Array.isArray(ops[0].center) && ops[0].center.every(Number.isFinite);
    return {
      center: single ? ops[0].center : [(box.minLat + box.maxLat) / 2, (box.minLon + box.maxLon) / 2],
      zoom: single && Number.isFinite(ops[0].zoom) ? ops[0].zoom : 9,
      bounds: [[box.minLat, box.minLon], [box.maxLat, box.maxLon]],
      contains: (lat, lon) => boxes.some(b => lat >= b.minLat && lat <= b.maxLat && lon >= b.minLon && lon <= b.maxLon)
    };
  }

  function getTileLayerUrl(theme) {
    const isDark = theme ? theme === 'dark' : (global.document?.documentElement?.getAttribute('data-theme') !== 'light');
    const cartoKey = 'cb1_2e4m_1_e5f70f18572ed17fe4483c7e';
    return isDark
      ? `https://{s}.basemaps.cartocdn.com/rastertiles/dark_all/{z}/{x}/{y}{r}.png?key=${cartoKey}`
      : `https://{s}.basemaps.cartocdn.com/rastertiles/voyager/{z}/{x}/{y}{r}.png?key=${cartoKey}`;
  }

  function isLeafletReady() {
    return typeof L !== 'undefined' || typeof global.L !== 'undefined';
  }

  function removeNode(node) {
    if (!node) return;
    if (typeof node.remove === 'function') {
      node.remove();
    } else if (node.parentNode && typeof node.parentNode.removeChild === 'function') {
      node.parentNode.removeChild(node);
    }
  }

  function ensureLeafletLoaded() {
    if (isLeafletReady()) return Promise.resolve(true);
    if (leafletPromise) return leafletPromise;
    const doc = global.document;
    if (!doc || !doc.head) return Promise.resolve(false);
    const cssHref = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.css';
    if (!doc.querySelector?.(`link[href="${cssHref}"]`)) {
      const link = doc.createElement('link');
      link.rel = 'stylesheet';
      link.href = cssHref;
      link.integrity = 'sha256-p4NxAoJBhIIN+hmNHrzRCf9tD/miZyoHS5obTRR9BMY=';
      link.crossOrigin = '';
      doc.head.appendChild(link);
    }
    leafletPromise = new Promise((resolve) => {
      const jsSrc = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.js';
      const existing = doc.querySelector?.(`script[src="${jsSrc}"]`);
      if (existing) {
        removeNode(existing);
      }
      const script = doc.createElement('script');
      script.src = jsSrc;
      script.integrity = 'sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo=';
      script.crossOrigin = '';
      const onFailure = () => {
        leafletPromise = null;
        removeNode(script);
        resolve(false);
      };
      script.onload = () => {
        if (isLeafletReady()) {
          resolve(true);
        } else {
          onFailure();
        }
      };
      script.onerror = onFailure;
      doc.head.appendChild(script);
    });
    return leafletPromise;
  }

  if (global.document && typeof global.document.addEventListener === 'function') {
    global.document.addEventListener('arribo:lang', () => {
      for (const [id, schedule] of seasonPillState.entries()) {
        renderSeasonPill(id, schedule);
      }
    });
  }

  function bindMapPopupHandlers(popupOrRoot, extraHandler = null) {
    const root = typeof popupOrRoot?.getElement === 'function' ? popupOrRoot.getElement() : popupOrRoot;
    if (!root || root._arriboPopupBound) return false;
    root._arriboPopupBound = true;
    root.addEventListener('click', (ev) => {
      const shareBtn = ev.target?.closest?.('[data-share-vehicle]');
      if (shareBtn && global.transitApp?.shareLiveBus) {
        global.transitApp.shareLiveBus(shareBtn.dataset.shareVehicle, shareBtn.dataset.shareLine);
        return;
      }
      if (typeof extraHandler === 'function') {
        extraHandler(ev);
      }
    });
    return true;
  }

  Object.assign(shared, {
    fetchSharedJson,
    fetchLines,
    fetchMoventisSummary,
    serviceArea,
    seasonProvenance,
    showSeasonPill,
    getTileLayerUrl,
    ensureLeafletLoaded,
    bindMapPopupHandlers
  });
})(typeof window !== 'undefined' ? window : globalThis);
