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

  function classifyDepartureProvenance(dep, opts = {}) {
    const d = dep && typeof dep === 'object' ? dep : {};
    const tr = typeof opts.translate === 'function' ? opts.translate : t;
    const compact = opts.mode === 'compact';
    const isFirst = Boolean(opts.isFirstService);
    const isTmrw = Boolean(opts.isTomorrow);

    const ds = typeof d.delayStatus === 'string' ? d.delayStatus : '';
    const rawText = String(d.delayBadgeText || '').replace(/^[🟢⏱️⚠️]\s*/, '').trim();
    const rawVal = (d.delayMins !== undefined && d.delayMins !== null && d.delayMins !== '')
      ? d.delayMins
      : ((d.delayMinutes !== undefined && d.delayMinutes !== null && d.delayMinutes !== '') ? d.delayMinutes : null);
    const num = (rawVal === null || typeof rawVal === 'boolean') ? NaN : Number(rawVal);
    const hasNumericDelay = Number.isFinite(num);
    const delayMins = hasNumericDelay ? (Object.is(num, -0) ? 0 : num) : null;
    const rawDelay = hasNumericDelay ? delayMins : 0;

    const isRegulating = Boolean(
      ds === 'regulating' || d.isRegulating || d.isTerminalLayover || d.arrivalTime
      || rawText.toLowerCase().includes('regulaci')
      || (typeof d.delayBadgeText === 'string' && d.delayBadgeText.includes('⏱️'))
    );
    const isRT = Boolean(d.isRealTime);
    const isDelayedBand = ds ? ds === 'delayed' : (hasNumericDelay && delayMins >= 2);
    const isEarlyBand = ds ? ds === 'early' : (hasNumericDelay && delayMins < 0);
    const isCompactDelayed = ds === 'delayed' || rawText.toLowerCase().includes('retard') || (hasNumericDelay && delayMins > 3);

    const delayText = isDelayedBand
      ? tr('dep.late', { n: rawDelay })
      : (isEarlyBand
        ? tr('dep.early', { n: Math.abs(rawDelay) })
        : (rawDelay > 0 ? `+${rawDelay} min` : (rawDelay < 0 ? `${rawDelay} min` : tr('dep.onTime'))));

    const out = (kind, tone, fullLabel, compactLabel, pillClass) => ({
      kind,
      tone,
      label: compact ? compactLabel : fullLabel,
      fullLabel,
      compactLabel,
      pillClass,
      delayText,
      isRegulating,
      isDelayedBand,
      isEarlyBand,
      hasNumericDelay,
      delayMins
    });

    if (d.isCancelled) {
      const lbl = tr('dep.cancelled');
      return out('cancelled', 'cancelled', lbl, lbl, 'cancelled');
    }
    if (d.delayDiscarded) {
      const lbl = tr('trainPopup.delayDiscarded');
      return out('delay_discarded', 'warning', lbl, lbl, 'scheduled');
    }
    if (isRegulating) {
      const full = isDelayedBand
        ? delayText
        : (isEarlyBand ? tr('dep.early', { n: Math.abs(rawDelay) }) : `⏱️ ${tr('dep.regulation')}`);
      return out('regulating', 'regulating', full, tr('fav.regulation'), isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : 'regulating'));
    }
    if (d.isEstimated) {
      const cLbl = tr(d.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute');
      const fLbl = (isDelayedBand || isEarlyBand) ? delayText : `⚡ ${cLbl}`;
      return out('estimated', 'estimated', fLbl, cLbl, !isRT ? 'scheduled' : (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : (ds || 'on-time'))));
    }
    if (isRT && ds !== 'scheduled' && !isFirst && !isTmrw) {
      if (compact ? isCompactDelayed : isDelayedBand) {
        return out('delayed', 'delayed', delayText, `+${delayMins || 4}m`, 'delayed');
      }
      if (isEarlyBand) {
        const lbl = tr('dep.early', { n: Math.abs(rawDelay) });
        return out('early', 'early', lbl, lbl, 'early');
      }
      if (hasNumericDelay) {
        return out('on_time', 'on_time', delayText, delayMins > 0 ? `+${delayMins}m` : tr('dep.onTime'), isDelayedBand ? 'delayed' : (ds || 'on-time'));
      }
      return out('live_no_delay', 'live', tr('trainPopup.noDelay'), tr('dep.realtime'), ds || 'on-time');
    }
    return out('scheduled', 'scheduled', isFirst ? tr('stop.firstService') : tr('dep.scheduled'), tr('fav.scheduled'), 'scheduled');
  }

  function reageDepartureMinutes(dep, opts = {}) {
    const d = dep && typeof dep === 'object' ? dep : {};
    const nowMs = Number.isFinite(opts.nowMs) ? opts.nowMs : Date.now();
    const fetchedAt = Number.isFinite(opts.fetchedAt) ? opts.fetchedAt : null;

    const iso = typeof d.expectedIso === 'string' ? d.expectedIso.trim() : '';
    if (iso && !iso.startsWith('0001-') && !iso.startsWith('1970-')) {
      const ms = Date.parse(iso);
      if (Number.isFinite(ms)) {
        const r = Math.round((ms - nowMs) / 60000);
        const minutesAway = Object.is(r, -0) ? 0 : r;
        return { minutesAway, departed: minutesAway < 0, source: 'expectedIso' };
      }
    }
    if (d.minutesAway !== undefined && d.minutesAway !== null && d.minutesAway !== '' && typeof d.minutesAway !== 'boolean') {
      const base = Number(d.minutesAway);
      if (Number.isFinite(base)) {
        const elapsed = (fetchedAt !== null && fetchedAt > 0 && nowMs > fetchedAt)
          ? Math.floor((nowMs - fetchedAt) / 60000)
          : 0;
        const minutesAway = base - elapsed;
        return { minutesAway, departed: minutesAway < 0, source: elapsed > 0 ? 'fetchedAt' : 'raw' };
      }
    }
    return { minutesAway: null, departed: false, source: 'none' };
  }

  function reageCachedDepartures(departures, opts = {}) {
    if (!Array.isArray(departures) || !departures.length) return [];
    const drop = opts.dropDeparted !== false;
    const res = [];
    for (let i = 0; i < departures.length; i++) {
      const dep = departures[i];
      if (!dep || typeof dep !== 'object') continue;
      const aged = reageDepartureMinutes(dep, opts);
      if (drop && aged.departed && !dep.isCancelled) continue;
      res.push({ ...dep, minutesAway: aged.minutesAway });
    }
    return res;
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
    formatPct,
    resolveDirection,
    isEstimatedVehicle,
    formatFriendlyBusLabel,
    allEstimatedVehicles,
    normalizeDisplayLineName,
    classifyDepartureProvenance,
    reageDepartureMinutes,
    reageCachedDepartures
  });
})(typeof window !== 'undefined' ? window : globalThis);
