/**
 * Shared formatting, escaping, coordinate, and line-color utilities for Arribo!.
 * Attaches helpers to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});

  function t(key, vars, fallback) {
    if (global.ArriboI18n && typeof global.ArriboI18n.t === 'function') {
      return global.ArriboI18n.t(key, vars);
    }
    const base = fallback !== undefined && fallback !== null ? fallback : key;
    if (typeof base !== 'string') return base;
    return vars
      ? base.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m))
      : base;
  }

  function resolveDirection(lineData, activeDirection, opts = {}) {
    if (!lineData || typeof lineData !== 'object') return null;
    const isBoth = activeDirection === 'both' || lineData.direction === 'both';
    if (!isBoth) return null;
    if (lineData.allDirections && lineData.allDirections.length > 1) {
      return lineData.allDirections;
    }
    if (lineData.secondaryStops && lineData.secondaryStops.length > 0) {
      const primaryDirId = opts.primaryDirId ?? '1';
      const secondaryDirId = opts.secondaryDirId ?? '0';
      return [
        { dirId: primaryDirId, name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
        { dirId: secondaryDirId, name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
      ];
    }
    return null;
  }

  function esc(value) {
    if (value === null || value === undefined) return '';
    return String(value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function safeUrl(value) {
    const str = String(value || '').trim();
    if (/^https?:\/\//i.test(str)) return esc(str);
    if (/^\//.test(str) && !str.startsWith('//')) return esc(str);
    return '#';
  }

  function safeCssColor(value, fallback = '#009485') {
    if (typeof value === 'string') {
      const trimmed = value.trim();
      if (/^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(trimmed)) return trimmed;
    }
    return fallback;
  }

  function chipTextColor(bg) {
    if (typeof bg !== 'string') return null;
    const hex = bg.trim().match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/i);
    if (!hex) return null;
    let h = hex[1];
    if (h.length === 3) h = h[0] + h[0] + h[1] + h[1] + h[2] + h[2];
    const channel = (i) => {
      const v = parseInt(h.slice(i, i + 2), 16) / 255;
      return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
    };
    const lum = 0.2126 * channel(0) + 0.7152 * channel(2) + 0.0722 * channel(4);
    const onWhite = 1.05 / (lum + 0.05);
    const onBlack = (lum + 0.05) / 0.05;
    return onBlack >= onWhite ? '#000' : '#fff';
  }

  function contrastInk(bgHex, preferredHex = null) {
    const parse = (h) => {
      if (typeof h !== 'string') return null;
      const m = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(h.trim());
      if (!m) return null;
      const s = m[1].length === 3 ? m[1].split('').map(c => c + c).join('') : m[1];
      return [0, 2, 4].map(i => parseInt(s.slice(i, i + 2), 16) / 255);
    };
    const lum = (rgb) => {
      const [r, g, b] = rgb.map(v => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const ratio = (a, b) => {
      const la = lum(a);
      const lb = lum(b);
      return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
    };
    const bg = parse(bgHex);
    if (!bg) return '#ffffff';
    const pref = parse(preferredHex);
    if (pref && ratio(bg, pref) >= 4.5) return preferredHex.trim();
    const dark = [17 / 255, 19 / 255, 21 / 255];
    const white = [1, 1, 1];
    return ratio(bg, dark) >= ratio(bg, white) ? '#111315' : '#ffffff';
  }

  function isRailLineId(id) {
    return /^[a-z_]+:[^:]+$/i.test(String(id ?? ''));
  }

  function lineKey(line) {
    return `${line?.agencyId || 'mataro'}:${line?.id ?? ''}`;
  }

  function applyLineColors(lines) {
    const doc = global.document;
    if (!doc || !Array.isArray(lines)) return;
    const hex = v => (typeof v === 'string' && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(v.trim()) ? v.trim() : null);
    const quote = s => String(s).replace(/[\r\n]/g, ' ').replace(/["\\]/g, '\\$&');
    const rules = [];
    for (const l of lines) {
      const color = hex(l?.color);
      if (!color) continue;
      const ink = contrastInk(color, hex(l.textColor));
      rules.push(`[data-line="${quote(lineKey(l))}"]{--line-color:${color};--line-ink:${ink}}`);
    }
    let el = doc.getElementById('arribo-line-colors');
    if (!el) {
      el = doc.createElement('style');
      el.id = 'arribo-line-colors';
      doc.head.appendChild(el);
    }
    el.textContent = rules.join('\n');
  }

  function parseCoord(value) {
    if (value === null || value === undefined || typeof value === 'boolean') return null;
    if (typeof value === 'number') {
      if (!Number.isFinite(value)) return null;
      return Object.is(value, -0) ? 0 : value;
    }
    if (typeof value === 'string') {
      const trimmed = value.trim();
      if (!trimmed) return null;
      const num = Number(trimmed);
      if (!Number.isFinite(num)) return null;
      return Object.is(num, -0) ? 0 : num;
    }
    return null;
  }

  function pickCoord(obj, ...keys) {
    if (!obj || typeof obj !== 'object') return null;
    for (let i = 0; i < keys.length; i++) {
      const parsed = parseCoord(obj[keys[i]]);
      if (parsed !== null) return parsed;
    }
    return null;
  }

  function parseCoordPair(lat, lon) {
    const parsedLat = parseCoord(lat);
    const parsedLon = parseCoord(lon);
    if (parsedLat === null || parsedLon === null) return null;
    return { lat: parsedLat, lon: parsedLon };
  }

  function formatCoordAttr(value) {
    const parsed = parseCoord(value);
    return parsed === null ? '' : String(parsed);
  }

  function freshness(item, now = Date.now(), offline = global.navigator?.onLine === false) {
    const f = item?.freshness;
    const source = f?.source || (item?.isRealTime ? 'live' : item?.isEstimated ? 'position' : 'timetable');
    const fetched = f?.fetchedAt;
    const observed = f?.observedAt;
    const valid = ts => Number.isFinite(ts) && ts > 0 && ts <= now + 60000;
    const timestamp = valid(fetched) ? (valid(observed) ? Math.min(fetched, observed) : fetched) : null;
    const age = timestamp === null ? null : Math.max(0, now - timestamp);
    const stale = source !== 'timetable' && (offline || age === null || age > 60000 || f?.fallback === true);
    const ageText = age === null
      ? t('util.fresh.unknown', null, 'actualització desconeguda')
      : age < 60000
        ? t('util.fresh.agoSec', { n: Math.floor(age / 1000) }, 'fa {n} s')
        : t('util.fresh.agoMin', { n: Math.floor(age / 60000) }, 'fa {n} min');
    const label = source === 'timetable'
      ? t('util.fresh.timetable', null, 'Horari programat')
      : stale
        ? t('util.fresh.lastKnown', null, 'Última previsió coneguda')
        : source === 'position'
          ? t('util.fresh.position', null, 'Estimació de posició')
          : t('util.fresh.live', null, 'En directe');
    const prefix = offline ? t('util.fresh.offlinePrefix', null, 'Sense connexió · ') : '';
    return { source, stale, age, label: `${prefix}${label}${source === 'timetable' ? '' : ` · ${ageText}`}` };
  }

  function timeStringToSeconds(timeStr) {
    if (!timeStr || typeof timeStr !== 'string' || !timeStr.includes(':')) return 0;
    const [h, m] = timeStr.split(':').map(Number);
    return (isNaN(h) || isNaN(m)) ? 0 : (h * 3600 + m * 60);
  }

  function formatTimeHHMM(timeStr) {
    if (!timeStr || typeof timeStr !== 'string') return timeStr || '--:--';
    return timeStr.replace(/^(\d{1,2}:\d{2}):\d{2}$/, '$1');
  }

  function formatLocalizedNumber(val, opts = {}) {
    if (val === null || val === undefined || val === '') return null;
    const raw = Number(val);
    if (!Number.isFinite(raw)) return null;
    const fixed = typeof opts.fixed === 'number' ? opts.fixed : null;
    const rounded = fixed !== null ? Number(raw.toFixed(fixed)) : raw;
    const n = Object.is(rounded, -0) || rounded === 0 ? 0 : rounded;
    const numText = fixed !== null ? n.toFixed(fixed) : String(n);
    const lang = opts.lang || global.ArriboI18n?.lang || 'ca';
    const text = opts.dec && lang !== 'en' ? numText.replace('.', ',') : numText;
    return { n, text };
  }

  function formatSignedDelay(val, unit = ' min', opts = {}) {
    const o = opts || {};
    const res = formatLocalizedNumber(val, o);
    if (!res) return o.empty ?? '—';
    const sign = res.n > 0 ? '+' : '';
    return `${sign}${res.text}${unit}`;
  }

  const DELAY_FALLBACKS = {
    'rail.noDelay': 'Sense dada de retard',
    'trainPopup.noDelay': 'Sense dada de retard',
    'dep.cancelled': 'Cancel·lat',
    'trainPopup.delayDiscarded': 'Previsió no fiable',
    'dep.regulating': 'En regulació',
    'dep.scheduled': 'Programat',
    'map.popup.statusEstimated': 'Estimació',
    'map.popup.statusLive': 'En directe',
    'trainPopup.onTime': "A l'hora",
    'timeline.onTime': "A l'hora",
    'dep.onTime': 'Puntual',
    'dep.late': '+{n} min retard',
    'dep.early': '{n} min avançat'
  };

  function formatDelayBadge(item, opts = {}) {
    const o = opts && typeof opts === 'object' ? opts : {};
    const mode = o.mode === 'rail' ? 'rail' : 'bus';
    const style = (o.style === 'compact' || o.style === 'descriptive') ? o.style : (mode === 'rail' ? 'compact' : 'descriptive');
    const lk = (key, vars) => {
      const fb = DELAY_FALLBACKS[key];
      if (typeof o.t === 'function') return o.t(key, vars, fb);
      const val = t(key, vars, fb);
      if (val !== key || fb === undefined) return val;
      return vars ? fb.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m)) : fb;
    };
    if (!item || typeof item !== 'object') return lk(mode === 'rail' ? 'rail.noDelay' : 'trainPopup.noDelay');
    if (item.isCancelled || item.delayStatus === 'cancelled') return lk('dep.cancelled');
    if (item.delayDiscarded) return lk('trainPopup.delayDiscarded');
    if (item.delayStatus === 'regulating' || item.isRegulating || item.isTerminalLayover) return lk('dep.regulating');
    const raw = item.delayMins ?? item.delayMinutes;
    const num = (raw === null || raw === undefined || raw === '') ? null : Number(raw);
    const hasDelay = num !== null && Number.isFinite(num);
    const mins = hasDelay ? (Object.is(num, -0) ? 0 : num) : null;
    if (item.delayStatus === 'scheduled' || (item.isRealTime === false && !item.isEstimated && !(mode === 'bus' && style === 'compact' && !hasDelay))) {
      return lk('dep.scheduled');
    }
    if ((item.isEstimated || item.delayStatus === 'estimated') && (!hasDelay || (item.delayStatus === 'estimated' && mins === 0))) {
      return lk('map.popup.statusEstimated');
    }
    if (!hasDelay) {
      if (mode === 'rail') return lk('rail.noDelay');
      if (style === 'compact') {
        if (item.isRealTime) return lk('map.popup.statusLive');
        if (item.isRealTime === false) return lk('map.popup.statusEstimated');
      }
      return lk('trainPopup.noDelay');
    }
    if (mode === 'rail') {
      if (mins === 0) return lk('trainPopup.onTime');
      if (style === 'descriptive') return mins > 0 ? lk('dep.late', { n: mins }) : lk('dep.early', { n: Math.abs(mins) });
      return formatSignedDelay(mins, ' min');
    }
    if (style === 'compact') return mins === 0 ? lk('timeline.onTime') : formatSignedDelay(mins, ' min');
    if (item.delayStatus === 'delayed' || (!item.delayStatus && mins >= 2)) return lk('dep.late', { n: Math.abs(mins) });
    if (item.delayStatus === 'early' || (!item.delayStatus && mins <= -1)) return lk('dep.early', { n: Math.abs(mins) });
    return mins !== 0 ? formatSignedDelay(mins, ' min') : lk('dep.onTime');
  }

  function formatPct(val, opts = {}) {
    const o = opts || {};
    const res = formatLocalizedNumber(val, o);
    if (!res) return o.empty ?? '—';
    const suffix = o.suffix ?? '%';
    return `${res.text}${suffix}`;
  }
  function isEstimatedVehicle(b) {
    if (!b) return false;
    const id = String(b.vehicleRef || b.vehicleId || '');
    return Boolean(b.isGhostVehicle || b.isTheoretical || (!b.isRealTime && b.isEstimated) || id.startsWith('EST_'));
  }
  function formatFriendlyBusLabel(b, translate = t) {
    const dep = b?.tripStartTime || b?.departureTime;
    if (dep && /^\d{1,2}:\d{2}/.test(String(dep).trim())) {
      return translate('timeline.plannedDep', { time: String(dep).trim().slice(0, 5) });
    }
    const m = String(b?.vehicleId || '').match(/^EST_[^_]+_[^_]+_(\d{2})(\d{2})$/);
    return m ? translate('timeline.plannedDep', { time: `${m[1]}:${m[2]}` }) : translate('timeline.plannedBus');
  }
  function allEstimatedVehicles(list) {
    return Array.isArray(list) && list.length > 0 && list.every(isEstimatedVehicle);
  }
  function normalizeDisplayLineName(s) {
    return String(s || '').replace(/\bSant Vicenc\b/g, 'Sant Vicenç').replace(/\bCircuït\b/g, 'Circuit').replace(/\s+-(?=\S)/g, ' – ');
  }
  Object.assign(shared, {
    t,
    esc,
    safeUrl,
    safeCssColor,
    chipTextColor,
    contrastInk,
    isRailLineId,
    lineKey,
    applyLineColors,
    parseCoord,
    pickCoord,
    parseCoordPair,
    formatCoordAttr,
    freshness,
    timeStringToSeconds,
    formatTimeHHMM,
    formatSignedDelay,
    formatDelayBadge,
    formatPct,
    resolveDirection,
    isEstimatedVehicle,
    formatFriendlyBusLabel,
    allEstimatedVehicles,
    normalizeDisplayLineName
  });
})(typeof window !== 'undefined' ? window : globalThis);
