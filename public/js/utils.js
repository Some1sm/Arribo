/**
 * Shared Client Utilities for Arribo! Transit Platform
 * Exposes window.TransitUtils for zero-dependency browser consumption.
 */
(function(global) {
  'use strict';

  const THEME_STORAGE_KEY = 'arribo_theme';
  const LEGACY_THEME_KEYS = ['bad_amb_theme', 'transit-theme'];
  const MOTION_STORAGE_KEY = 'arribo_motion';

  const t = (key, vars, fallback) => {
    if (global.ArriboI18n && typeof global.ArriboI18n.t === 'function') {
      return global.ArriboI18n.t(key, vars);
    }
    return vars ? fallback.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m)) : fallback;
  };

  const seasonPillState = new Map();
  let comboboxUid = 0;

  function localizeSeasonSource(rawSource) {
    const rawSrc = String(rawSource || '').trim();
    if (!rawSrc) return t('util.season.srcUnknown', null, 'desconeguda');
    const lower = rawSrc.toLowerCase();
    if (lower === 'calendar') return t('util.season.srcCalendar', null, 'calendari');
    if (lower === 'default') return t('util.season.srcDefault', null, 'per defecte');
    const defMatch = rawSrc.match(/^default\s*\((.+)\)$/i);
    if (defMatch) {
      const reason = defMatch[1].trim();
      if (/no summer window covers this date/i.test(reason)) {
        return t('util.season.srcDefaultNoSummer', null, "per defecte (cap període d'estiu cobreix avui)");
      }
      return t('util.season.srcDefaultReason', { reason }, 'per defecte ({reason})');
    }
    const noticeMatch = rawSrc.match(/^notice\b(?:\s*[:(-]?\s*(.+?)\)?)?$/i);
    if (noticeMatch) {
      const detail = (noticeMatch[1] || '').trim();
      return detail
        ? t('util.season.srcNoticeDetail', { detail }, "avís de l'operador ({detail})")
        : t('util.season.srcNotice', null, "avís de l'operador");
    }
    const winMatch = rawSrc.match(/^(?:summer[_\s-]?window|calendar[_\s-]?window|window|static)\b(?:\s*[:(-]?\s*(.+?)\)?)?$/i);
    if (winMatch) {
      const detail = (winMatch[1] || '').trim();
      return detail
        ? t('util.season.srcWindowDetail', { detail }, 'calendari de temporada ({detail})')
        : t('util.season.srcWindow', null, 'calendari de temporada');
    }
    return rawSrc;
  }

  function renderSeasonPill(id, schedule) {
    const doc = global.document;
    const pill = doc?.getElementById(id);
    if (!pill || !schedule?.season) return null;

    const known = schedule.seasonKnown !== false;
    const label = schedule.season === 'summer'
      ? t('util.season.summer', null, 'Estiu')
      : t('util.season.winter', null, 'Hivern');
    pill.textContent = known ? label : `${label}?`;
    pill.hidden = false;

    const localizedSrc = localizeSeasonSource(schedule.seasonSource);

    // The tooltip carries the provenance: which grid, chosen how, and
    // whether the server considers the date covered.
    pill.title = [
      t('util.season.active', { label }, 'Horari en vigor: {label}'),
      t('util.season.source', { src: localizedSrc }, 'Font: {src}'),
      known ? null : t('util.season.unverified', null, 'Fora del període cobert per les dades: horari no verificat')
    ].filter(Boolean).join(' · ');
    pill.classList.toggle('is-unverified', !known);
    return { season: schedule.season, known };
  }

  // Footer data sources (the #footer-sources link): shows a concise operator
  // count linking to /fonts where every operator's full legal attribution lives.
  let footerOps = null;
  function renderFooterSources(ops) {
    if (Array.isArray(ops) && ops.length) footerOps = ops;
    const host = global.document?.getElementById('footer-sources');
    if (!host || !footerOps) return;
    const n = footerOps.length;
    if (n > 0) {
      host.textContent = t('footer.sourcesCount', { n }, `${t('footer.sources', null, 'Fonts de dades')} (${n})`);
    }
  }
  if (global.document && typeof global.document.addEventListener === 'function') {
    global.document.addEventListener('DOMContentLoaded', () => {
      const host = global.document.getElementById('footer-sources');
      if (!host || !host.hasAttribute('data-autoload') || typeof global.fetch !== 'function') return;
      const ctrl = typeof AbortController === 'function' ? new AbortController() : null;
      const timer = ctrl ? setTimeout(() => ctrl.abort(), 10000) : null;
      global.fetch('/api/lines', ctrl ? { signal: ctrl.signal } : undefined)
        .then(r => (r.ok ? r.json() : null))
        .then((d) => {
          if (d && Array.isArray(d.operators)) renderFooterSources(d.operators);
        })
        .catch(() => { /* the static text stays */ })
        .finally(() => { if (timer) clearTimeout(timer); });
    });
    global.document.addEventListener('arribo:lang', () => renderFooterSources());
  }

  if (global.document && typeof global.document.addEventListener === 'function') {
    global.document.addEventListener('arribo:lang', () => {
      for (const [id, schedule] of seasonPillState.entries()) {
        renderSeasonPill(id, schedule);
      }
    });
  }

  function osPrefersReducedMotion() {
    try {
      return !!(global.matchMedia && global.matchMedia('(prefers-reduced-motion: reduce)').matches);
    } catch {
      return false;
    }
  }

  function getStoredMotion() {
    try {
      const stored = global.localStorage?.getItem?.(MOTION_STORAGE_KEY);
      if (stored === 'reduced' || stored === 'default') return stored;
    } catch {}
    return null;
  }

  function applyMotionPreference(mode) {
    const root = global.document?.documentElement;
    if (!root) return;
    if (mode === 'reduced') {
      root.setAttribute?.('data-motion', 'reduced');
    } else {
      root.removeAttribute?.('data-motion');
    }
  }

  function prefersReducedMotion() {
    const root = global.document?.documentElement;
    if (root?.getAttribute?.('data-motion') === 'reduced') return true;
    return osPrefersReducedMotion();
  }

  function syncMotionToggleButtons() {
    const doc = global.document;
    if (!doc || typeof doc.querySelectorAll !== 'function') return;
    const reduced = prefersReducedMotion();
    const title = reduced
      ? t('motion.restoreTitle', null, 'Activar animacions')
      : t('motion.reduceTitle', null, 'Reduir animacions');
    const ariaLabel = reduced
      ? t('motion.restoreAria', null, 'Activar animacions i moviment')
      : t('motion.reduceAria', null, 'Reduir animacions i moviment');
    for (const btn of doc.querySelectorAll('[data-motion-toggle]')) {
      btn.setAttribute?.('aria-pressed', reduced ? 'true' : 'false');
      btn.setAttribute?.('title', title);
      btn.setAttribute?.('aria-label', ariaLabel);
    }
  }

  function setStoredMotion(mode) {
    const normalized = mode === 'reduced' ? 'reduced' : 'default';
    try {
      if (normalized === 'reduced') {
        global.localStorage?.setItem?.(MOTION_STORAGE_KEY, 'reduced');
      } else {
        global.localStorage?.removeItem?.(MOTION_STORAGE_KEY);
      }
    } catch {}
    applyMotionPreference(normalized);
    syncMotionToggleButtons();
  }

  function toggleReducedMotion() {
    const root = global.document?.documentElement;
    const currentlyExplicitReduced = root?.getAttribute?.('data-motion') === 'reduced';
    setStoredMotion(currentlyExplicitReduced ? 'default' : 'reduced');
    return prefersReducedMotion();
  }

  // Apply persisted reduced-motion preference immediately on script load.
  if (getStoredMotion() === 'reduced') {
    applyMotionPreference('reduced');
  }

  if (global.document && typeof global.document.addEventListener === 'function') {
    global.document.addEventListener('DOMContentLoaded', () => {
      const stored = getStoredMotion();
      if (stored === 'reduced') applyMotionPreference('reduced');
      syncMotionToggleButtons();
      if (typeof global.document.querySelectorAll === 'function') {
        for (const btn of global.document.querySelectorAll('[data-motion-toggle]')) {
          btn.addEventListener?.('click', () => {
            toggleReducedMotion();
          });
        }
      }
    });
    global.document.addEventListener('arribo:lang', () => {
      syncMotionToggleButtons();
    });
  }

  try {
    const mq = global.matchMedia && global.matchMedia('(prefers-reduced-motion: reduce)');
    if (mq && typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', () => syncMotionToggleButtons());
    }
  } catch {}

  const LIVE_REGION_IDS = {
    polite: 'arribo-live-polite',
    assertive: 'arribo-live-assertive'
  };
  const liveRegionTimers = { polite: null, assertive: null };

  function ensureLiveRegion(priority) {
    const doc = global.document;
    if (!doc || !doc.body || typeof doc.createElement !== 'function') return null;
    const mode = priority === 'assertive' ? 'assertive' : 'polite';
    const id = LIVE_REGION_IDS[mode];
    let el = typeof doc.getElementById === 'function' ? doc.getElementById(id) : null;
    if (!el) {
      el = doc.createElement('div');
      el.id = id;
      el.className = 'sr-only';
      el.setAttribute('role', mode === 'assertive' ? 'alert' : 'status');
      el.setAttribute('aria-live', mode);
      el.setAttribute('aria-atomic', 'true');
      doc.body.appendChild(el);
    }
    return el;
  }

  function mountLiveRegions() {
    ensureLiveRegion('polite');
    ensureLiveRegion('assertive');
  }

  if (global.document && typeof global.document.addEventListener === 'function') {
    if (global.document.readyState === 'loading') {
      global.document.addEventListener('DOMContentLoaded', mountLiveRegions, { once: true });
    } else {
      mountLiveRegions();
    }
  }

  function announceStatus(message, priority = 'polite') {
    const text = String(message ?? '').trim();
    if (!text) return;
    const mode = priority === 'assertive' ? 'assertive' : 'polite';
    const region = ensureLiveRegion(mode);
    if (!region) return;

    const pending = liveRegionTimers[mode];
    if (pending) {
      if (pending.type === 'raf' && typeof global.cancelAnimationFrame === 'function') {
        global.cancelAnimationFrame(pending.id);
      } else if (pending.type === 'timeout') {
        clearTimeout(pending.id);
      }
      liveRegionTimers[mode] = null;
    }

    // Clear first and re-insert on the next animation frame so identical
    // repeated messages are still announced by NVDA, JAWS, and VoiceOver.
    region.textContent = '';
    const commit = () => {
      liveRegionTimers[mode] = null;
      region.textContent = text;
    };
    if (typeof global.requestAnimationFrame === 'function') {
      liveRegionTimers[mode] = { type: 'raf', id: global.requestAnimationFrame(commit) };
    } else {
      liveRegionTimers[mode] = { type: 'timeout', id: setTimeout(commit, 0) };
    }
  }

  const MODAL_FOCUSABLE_SELECTOR = [
    'a[href]',
    'area[href]',
    'button:not([disabled])',
    'input:not([disabled]):not([type="hidden"])',
    'select:not([disabled])',
    'textarea:not([disabled])',
    'iframe',
    'object',
    'embed',
    '[contenteditable]:not([contenteditable="false"])',
    '[tabindex]:not([tabindex="-1"])'
  ].join(',');

  const NON_LANDMARK_TAGS = new Set(['SCRIPT', 'STYLE', 'LINK', 'NOSCRIPT', 'TEMPLATE']);

  function createModalFocusManager() {
    const stack = [];
    const savedInert = new Map();
    let keydownAttached = false;
    let openSeq = 0;

    const getDoc = () => global.document || null;

    const isVisibleFocusable = (el, root) => {
      if (!el || el.disabled || el.hidden) return false;
      if (typeof el.getAttribute === 'function') {
        if (el.getAttribute('aria-hidden') === 'true') return false;
        if (el.getAttribute('tabindex') === '-1') return false;
      }
      if (typeof el.closest === 'function') {
        const hiddenAncestor = el.closest('[hidden], [inert]');
        if (hiddenAncestor && (!root || root.contains(hiddenAncestor))) return false;
      }
      if (typeof global.getComputedStyle === 'function') {
        try {
          const cs = global.getComputedStyle(el);
          if (cs && (cs.display === 'none' || cs.visibility === 'hidden')) return false;
        } catch {}
      }
      if (typeof el.getClientRects === 'function') {
        try {
          if (el.getClientRects().length === 0) return false;
        } catch {}
      }
      return true;
    };

    const getFocusable = (container) => {
      if (!container || typeof container.querySelectorAll !== 'function') return [];
      const nodes = Array.from(container.querySelectorAll(MODAL_FOCUSABLE_SELECTOR));
      return nodes.filter(el => isVisibleFocusable(el, container));
    };

    const resolveTarget = (target, container) => {
      if (!target) return null;
      if (typeof target === 'function') {
        try { return target() || null; } catch { return null; }
      }
      if (typeof target === 'string') {
        const doc = getDoc();
        return (container && typeof container.querySelector === 'function' ? container.querySelector(target) : null)
          || (doc && typeof doc.querySelector === 'function' ? doc.querySelector(target) : null);
      }
      return target;
    };

    const topLevelAncestor = (el, body) => {
      let cur = el;
      while (cur && cur.parentElement && cur.parentElement !== body) {
        cur = cur.parentElement;
      }
      return cur && cur.parentElement === body ? cur : el;
    };

    const syncInert = () => {
      const doc = getDoc();
      const body = doc?.body;
      if (!body || !body.children) return;

      if (stack.length === 0) {
        for (const [el, prev] of savedInert.entries()) {
          try { el.inert = prev; } catch {}
        }
        savedInert.clear();
        return;
      }

      const activeBackdrop = stack[stack.length - 1].backdrop;
      const activeTop = topLevelAncestor(activeBackdrop, body);
      const children = Array.from(body.children);

      for (const child of children) {
        const tag = String(child.tagName || '').toUpperCase();
        if (NON_LANDMARK_TAGS.has(tag)) continue;
        if (!savedInert.has(child)) {
          savedInert.set(child, Boolean(child.inert));
        }
        try {
          child.inert = (child !== activeTop);
        } catch {}
      }
    };

    const focusBackdropFallback = (backdrop) => {
      if (!backdrop || typeof backdrop.focus !== 'function') return;
      if (typeof backdrop.hasAttribute === 'function' && !backdrop.hasAttribute('tabindex')) {
        backdrop.setAttribute('tabindex', '-1');
      }
      try { backdrop.focus(); } catch {}
    };

    const focusInside = (entry) => {
      const { backdrop, initialFocus } = entry;
      const explicit = resolveTarget(initialFocus, backdrop);
      if (explicit && typeof explicit.focus === 'function' && (!backdrop.contains || backdrop.contains(explicit))) {
        if (isVisibleFocusable(explicit, backdrop)) {
          try { explicit.focus(); } catch {}
          return { target: explicit, settled: true };
        }
        // If explicit is temporarily visibility:hidden during a CSS transition
        // (e.g. transition: all on an input/button inside a fading backdrop),
        // signal caller to retry on the next animation frame.
        if (!explicit.disabled && !explicit.hidden && typeof global.getComputedStyle === 'function') {
          try {
            const cs = global.getComputedStyle(explicit);
            if (cs && cs.display !== 'none' && cs.visibility === 'hidden') {
              return { target: explicit, settled: false };
            }
          } catch {}
        }
      }
      const focusables = getFocusable(backdrop);
      if (focusables.length > 0 && typeof focusables[0].focus === 'function') {
        try { focusables[0].focus(); } catch {}
        return { target: focusables[0], settled: true };
      }
      focusBackdropFallback(backdrop);
      return { target: backdrop, settled: true };
    };

    const onKeyDown = (e) => {
      if (stack.length === 0) return;
      const top = stack[stack.length - 1];
      if (!top || !top.backdrop) return;

      if (e.key === 'Escape') {
        if (e.defaultPrevented) return;
        e.preventDefault();
        if (typeof e.stopPropagation === 'function') e.stopPropagation();
        if (typeof top.onClose === 'function') {
          top.onClose();
        } else {
          api.close(top.backdrop);
        }
        return;
      }

      if (e.key === 'Tab') {
        const focusables = getFocusable(top.backdrop);
        if (focusables.length === 0) {
          e.preventDefault();
          focusBackdropFallback(top.backdrop);
          return;
        }
        const first = focusables[0];
        const last = focusables[focusables.length - 1];
        const doc = getDoc();
        const active = doc?.activeElement;
        const inside = top.backdrop.contains ? top.backdrop.contains(active) : focusables.includes(active);

        if (!inside) {
          e.preventDefault();
          (e.shiftKey ? last : first).focus();
        } else if (e.shiftKey && active === first) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && active === last) {
          e.preventDefault();
          first.focus();
        }
      }
    };

    const ensureKeydown = () => {
      const doc = getDoc();
      if (!doc || typeof doc.addEventListener !== 'function') return;
      if (stack.length > 0 && !keydownAttached) {
        doc.addEventListener('keydown', onKeyDown);
        keydownAttached = true;
      } else if (stack.length === 0 && keydownAttached) {
        doc.removeEventListener('keydown', onKeyDown);
        keydownAttached = false;
      }
    };

    const scheduleFrame = (fn) => {
      if (typeof global.requestAnimationFrame === 'function') {
        global.requestAnimationFrame(fn);
      } else {
        setTimeout(fn, 0);
      }
    };

    const api = {
      open(backdrop, options = {}) {
        if (!backdrop) return;
        const doc = getDoc();
        const activeClass = options.activeClass || 'active';
        const existingIdx = stack.findIndex(item => item.backdrop === backdrop);
        const seq = ++openSeq;

        let entry;
        if (existingIdx !== -1) {
          entry = stack.splice(existingIdx, 1)[0];
          if (options.initialFocus !== undefined) entry.initialFocus = options.initialFocus;
          if (options.onClose !== undefined) entry.onClose = options.onClose;
          if (options.fallbackFocus !== undefined) entry.fallbackFocus = options.fallbackFocus;
          entry.activeClass = activeClass;
          entry.seq = seq;
        } else {
          const activeEl = doc?.activeElement || null;
          entry = {
            backdrop,
            trigger: (activeEl && activeEl !== doc?.body && activeEl !== doc?.documentElement) ? activeEl : null,
            initialFocus: options.initialFocus || null,
            onClose: typeof options.onClose === 'function' ? options.onClose : null,
            fallbackFocus: options.fallbackFocus || null,
            activeClass,
            seq
          };
        }

        stack.push(entry);
        backdrop.classList?.add(activeClass);
        syncInert();
        ensureKeydown();

        const alreadyInside = existingIdx !== -1 && backdrop.contains && backdrop.contains(doc?.activeElement);
        if (!alreadyInside || options.initialFocus) {
          let attempts = 0;
          const tryFocus = () => {
            const top = stack[stack.length - 1];
            if (!top || top.backdrop !== backdrop || top.seq !== seq) return;
            const res = focusInside(top);
            const landed = res.settled && (!backdrop.contains || backdrop.contains(doc?.activeElement));
            if (!landed && attempts < 6) {
              attempts++;
              scheduleFrame(tryFocus);
            } else if (!landed) {
              const focusables = getFocusable(backdrop);
              if (focusables.length > 0 && typeof focusables[0].focus === 'function') {
                try { focusables[0].focus(); } catch {}
              } else {
                focusBackdropFallback(backdrop);
              }
            }
          };
          scheduleFrame(tryFocus);
        }
      },

      close(backdrop, options = {}) {
        if (!backdrop) return;
        const idx = stack.findIndex(item => item.backdrop === backdrop);
        if (idx === -1) {
          backdrop.classList?.remove(options.activeClass || 'active');
          return;
        }

        const wasTop = idx === stack.length - 1;
        const [entry] = stack.splice(idx, 1);
        backdrop.classList?.remove(entry.activeClass || 'active');

        syncInert();
        ensureKeydown();

        if (!wasTop || options.restoreFocus === false) return;

        const nextTop = stack[stack.length - 1] || null;
        if (nextTop) {
          if (entry.trigger && entry.trigger.isConnected !== false && (!nextTop.backdrop.contains || nextTop.backdrop.contains(entry.trigger)) && typeof entry.trigger.focus === 'function') {
            try { entry.trigger.focus(); } catch {}
          } else {
            focusInside(nextTop);
          }
          return;
        }

        const trigger = entry.trigger;
        if (trigger && trigger.isConnected !== false && typeof trigger.focus === 'function') {
          try { trigger.focus(); } catch {}
          return;
        }

        const fallback = resolveTarget(options.fallbackFocus || entry.fallbackFocus, null);
        if (fallback && fallback.isConnected !== false && typeof fallback.focus === 'function') {
          try { fallback.focus(); } catch {}
        }
      },

      isOpen(backdrop) {
        if (!backdrop) return stack.length > 0;
        return stack.some(item => item.backdrop === backdrop);
      },

      getTop() {
        return stack.length > 0 ? stack[stack.length - 1].backdrop : null;
      },

      getFocusable
    };

    return Object.freeze(api);
  }

  const ModalFocusManager = createModalFocusManager();

  const MADRID_TIME_ZONE = 'Europe/Madrid';
  const madridPartsFormatter = new Intl.DateTimeFormat('en-GB', {
    timeZone: MADRID_TIME_ZONE,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23'
  });
  const madridHHMMFormatter = new Intl.DateTimeFormat('en-GB', {
    timeZone: MADRID_TIME_ZONE,
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23'
  });

  function getMadridDateTimeParts(now) {
    const d = (now === undefined || now === null)
      ? new Date()
      : (now instanceof Date ? now : new Date(now));
    if (Number.isNaN(d.getTime())) return null;
    const parts = madridPartsFormatter.formatToParts(d);
    let year = 0;
    let month = 0;
    let day = 0;
    let hour = 0;
    let minute = 0;
    let second = 0;
    for (const p of parts) {
      if (p.type === 'year') year = Number(p.value);
      else if (p.type === 'month') month = Number(p.value);
      else if (p.type === 'day') day = Number(p.value);
      else if (p.type === 'hour') hour = Number(p.value);
      else if (p.type === 'minute') minute = Number(p.value);
      else if (p.type === 'second') second = Number(p.value);
    }
    if (hour === 24) hour = 0;
    const yyyy = String(year).padStart(4, '0');
    const mm = String(month).padStart(2, '0');
    const dd = String(day).padStart(2, '0');
    const hh = String(hour).padStart(2, '0');
    const min = String(minute).padStart(2, '0');
    return {
      year,
      month,
      day,
      hour,
      minute,
      second,
      dateStr: `${yyyy}-${mm}-${dd}`,
      timeStr: `${hh}:${min}`,
      minutesOfDay: hour * 60 + minute
    };
  }

  function formatMadridHHMM(isoOrMs) {
    if (isoOrMs === null || isoOrMs === undefined || isoOrMs === '') return null;
    const d = isoOrMs instanceof Date ? isoOrMs : new Date(isoOrMs);
    if (Number.isNaN(d.getTime())) return null;
    const parts = madridHHMMFormatter.formatToParts(d);
    let hour = '';
    let minute = '';
    for (const p of parts) {
      if (p.type === 'hour') hour = p.value;
      else if (p.type === 'minute') minute = p.value;
    }
    if (!hour || !minute) return null;
    if (hour === '24') hour = '00';
    return `${hour.padStart(2, '0')}:${minute.padStart(2, '0')}`;
  }

  function compareMadridWallClock(target, now) {
    if (!target || typeof target !== 'object') return NaN;
    const nowParts = getMadridDateTimeParts(now);
    if (!nowParts) return NaN;
    const y = Number(target.year);
    const mo = Number(target.month);
    const da = Number(target.day);
    const h = target.hour === undefined ? 0 : Number(target.hour);
    const mi = target.minute === undefined ? 0 : Number(target.minute);
    const s = target.second === undefined ? 0 : Number(target.second);
    if (![y, mo, da, h, mi, s].every(Number.isFinite)) return NaN;
    const targetUtc = Date.UTC(y, mo - 1, da, h, mi, s);
    const nowUtc = Date.UTC(nowParts.year, nowParts.month - 1, nowParts.day, nowParts.hour, nowParts.minute, nowParts.second);
    if (targetUtc < nowUtc) return -1;
    if (targetUtc > nowUtc) return 1;
    return 0;
  }

  function findNextScheduleIndex(times, now) {
    if (!Array.isArray(times) || times.length === 0) return -1;
    const nowParts = getMadridDateTimeParts(now);
    if (!nowParts) return -1;
    const nowMins = nowParts.minutesOfDay;

    let seenDaytime = false;
    let hasPostMidnightTail = false;
    const serviceMins = times.map(hhmm => {
      if (typeof hhmm !== 'string') return NaN;
      const parts = hhmm.trim().split(':');
      if (parts.length < 2) return NaN;
      const h = Number(parts[0]);
      const m = Number(parts[1]);
      if (!Number.isFinite(h) || !Number.isFinite(m) || h < 0 || m < 0 || m >= 60) return NaN;
      const raw = h * 60 + m;
      if (raw >= 1440) {
        hasPostMidnightTail = true;
        return raw;
      }
      if (raw >= 240) {
        seenDaytime = true;
        return raw;
      }
      if (seenDaytime) {
        hasPostMidnightTail = true;
        return raw + 1440;
      }
      return raw;
    });

    if (hasPostMidnightTail && nowMins < 240) {
      const wrappedNow = nowMins + 1440;
      const nightIdx = serviceMins.findIndex(mins => Number.isFinite(mins) && mins >= wrappedNow);
      if (nightIdx !== -1) return nightIdx;
    }

    return serviceMins.findIndex(mins => Number.isFinite(mins) && mins >= nowMins);
  }

  const TransitUtils = {
    THEME_STORAGE_KEY,
    MOTION_STORAGE_KEY,
    MADRID_TIME_ZONE,
    renderFooterSources,
    getStoredMotion,
    setStoredMotion,
    prefersReducedMotion,
    toggleReducedMotion,
    syncMotionToggleButtons,
    announceStatus,
    ModalFocusManager,
    getMadridDateTimeParts,
    formatMadridHHMM,
    compareMadridWallClock,
    findNextScheduleIndex,

    freshness(item, now = Date.now(), offline = global.navigator?.onLine === false) {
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
    },

    /**
     * HTML-escapes an upstream/user-derived string so it can never break out of
     * its element context when interpolated into innerHTML templates.
     * @param {*} value
     * @returns {string}
     */
    esc(value) {
      if (value === null || value === undefined) return '';
      return String(value)
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;')
        .replace(/'/g, '&#39;');
    },

    /**
     * The catalog key of a line: "<operator>:<line id>" ("mataro:3",
     * "renfe_rodalies:R2S"). Badges carry it as data-line="…" so their colours
     * come from applyLineColors().
     */
    isRailLineId(id) {
      // Rail lines are addressed "<agency>:<code>" (fgc:L6), Mataró's by number.
      return /^[a-z_]+:[^:]+$/i.test(String(id ?? ''));
    },

    lineKey(line) {
      return `${line?.agencyId || 'mataro'}:${line?.id ?? ''}`;
    },

    /**
     * Line colours from data (Arribo! Design System, LineBadge): one <style>
     * block with a rule per catalog line setting --line-color / --line-ink on
     * every element whose data-line is that line. Colours are the operator's
     * (GTFS route_color / route_text_color; Mataró's from its catalog); only
     * literal hex values are accepted, and a line with a colour but no text
     * colour gets black, the GTFS default for route_text_color. Nothing is
     * derived from the colour. No inline styles, so it scales to any number
     * of lines.
     */
    /**
     * Validates a hex CSS color (#rgb or #rrggbb) before interpolating into
     * inline styles or SVG attributes.
     */
    safeCssColor(value, fallback = '#009485') {
      if (typeof value === 'string') {
        const trimmed = value.trim();
        if (/^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(trimmed)) return trimmed;
      }
      return fallback;
    },

    /**
     * Validates a URL before placing it in href/src.
     * Only http(s) URLs and same-origin relative paths are allowed.
     */
    safeUrl(value) {
      const str = String(value || '').trim();
      if (/^https?:\/\//i.test(str)) return this.esc(str);
      if (/^\//.test(str) && !str.startsWith('//')) return this.esc(str);
      return '#';
    },

    /**
     * Shared CARTO tile layer URL builder for all Leaflet maps.
     */
    getTileLayerUrl(theme) {
      const isDark = theme ? theme === 'dark' : (global.document?.documentElement?.getAttribute('data-theme') !== 'light');
      const cartoKey = 'cb1_2e4m_1_e5f70f18572ed17fe4483c7e';
      return isDark
        ? `https://{s}.basemaps.cartocdn.com/rastertiles/dark_all/{z}/{x}/{y}{r}.png?key=${cartoKey}`
        : `https://{s}.basemaps.cartocdn.com/rastertiles/voyager/{z}/{x}/{y}{r}.png?key=${cartoKey}`;
    },

    contrastInk(bgHex, preferredHex = null) {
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
        const la = lum(a); const lb = lum(b);
        return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
      };
      const bg = parse(bgHex);
      if (!bg) return '#ffffff';
      const pref = parse(preferredHex);
      if (pref && ratio(bg, pref) >= 4.5) return preferredHex.trim();
      const dark = [17 / 255, 19 / 255, 21 / 255];
      const white = [1, 1, 1];
      return ratio(bg, dark) >= ratio(bg, white) ? '#111315' : '#ffffff';
    },

    applyLineColors(lines) {
      const doc = global.document;
      if (!doc || !Array.isArray(lines)) return;
      const hex = v => (typeof v === 'string' && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(v.trim()) ? v.trim() : null);
      const quote = s => String(s).replace(/[\r\n]/g, ' ').replace(/["\\]/g, '\\$&');
      const rules = [];
      for (const l of lines) {
        const color = hex(l?.color);
        if (!color) continue;
        const ink = this.contrastInk(color, hex(l.textColor));
        rules.push(`[data-line="${quote(this.lineKey(l))}"]{--line-color:${color};--line-ink:${ink}}`);
      }
      let el = doc.getElementById('arribo-line-colors');
      if (!el) {
        el = doc.createElement('style');
        el.id = 'arribo-line-colors';
        doc.head.appendChild(el);
      }
      el.textContent = rules.join('\n');
    },

    /**
     * The area the app serves, from the operators of the line catalog
     * (/api/lines "operators", cached by the main page): where maps start and
     * whether a GPS position is "here". One operator: its own starting view.
     * Several: the centre of their combined bounds, zoomed out to the region.
     * null until a catalog has been seen; callers keep their own default.
     */
    serviceArea() {
      let ops = null;
      try { ops = JSON.parse(global.localStorage?.getItem('arribo_operators_cache') || 'null'); } catch { ops = null; }
      if (!Array.isArray(ops)) return null;
      // Only operators whose lines the app can follow live decide where maps start.
      ops = ops.filter(o => o && o.trackable !== false);
      if (ops.length === 0) return null;
      const boxes = ops.map(o => o?.bounds).filter(b => b && [b.minLat, b.maxLat, b.minLon, b.maxLon].every(Number.isFinite));
      if (boxes.length === 0) return null;
      const box = {
        minLat: Math.min(...boxes.map(b => b.minLat)), maxLat: Math.max(...boxes.map(b => b.maxLat)),
        minLon: Math.min(...boxes.map(b => b.minLon)), maxLon: Math.max(...boxes.map(b => b.maxLon))
      };
      const single = ops.length === 1 && Array.isArray(ops[0].center) && ops[0].center.every(Number.isFinite);
      return {
        center: single ? ops[0].center : [(box.minLat + box.maxLat) / 2, (box.minLon + box.maxLon) / 2],
        zoom: single && Number.isFinite(ops[0].zoom) ? ops[0].zoom : 9,
        bounds: [[box.minLat, box.minLon], [box.maxLat, box.maxLon]],
        contains: (lat, lon) => boxes.some(b => lat >= b.minLat && lat <= b.maxLat && lon >= b.minLon && lon <= b.maxLon)
      };
    },

    /**
     * Picks black or white text for a saturated line-colour chip.
     *
     * Line chips are white-on-brand by convention, but several Mataró line
     * colours are far too light for that: L7 cyan measured 1.19:1, L5 green
     * 1.64:1 and L6 amber 1.66:1 against #fff. The previous inline guard only
     * special-cased two exact yellows, so every other pale line stayed
     * illegible. This compares real WCAG relative luminance for both inks and
     * returns whichever actually wins, so the chip stays brand-coloured while
     * the label stays readable in either theme.
     *
     * Returns null for anything that is not a literal hex (getLineColor can
     * return `var(--brand-primary)`), so callers can keep their own fallback
     * rather than silently getting black on an unknown colour.
     */
    chipTextColor(bg) {
      if (typeof bg !== 'string') return null;
      const hex = bg.trim().match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/i);
      if (!hex) return null;
      let h = hex[1];
      if (h.length === 3) h = h[0] + h[0] + h[1] + h[1] + h[2] + h[2];
      const channel = i => {
        const v = parseInt(h.slice(i, i + 2), 16) / 255;
        return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
      };
      const lum = 0.2126 * channel(0) + 0.7152 * channel(2) + 0.0722 * channel(4);
      // Contrast against white vs against black, same +0.05 floor as WCAG.
      const onWhite = 1.05 / (lum + 0.05);
      const onBlack = (lum + 0.05) / 0.05;
      return onBlack >= onWhite ? '#000' : '#fff';
    },

    /**
     * Shows which published timetable grid is loaded, in the page header.
     *
     * The operator runs a genuinely different grid in summer. The file that
     * used to ship here held a MIXTURE of the two — L1/L2/L4/L6/L8 were winter
     * outbound and summer inbound — so a rider saw correct times one way and
     * wrong times back, and nothing on screen said why. Putting the season in
     * the header makes that class of mistake visible in the product rather than
     * only in a server log.
     *
     * When the server cannot vouch for the date (`seasonKnown: false`) the pill
     * is marked unverified rather than shown as authoritative: outside the
     * period the data covers we are guessing, and saying so is the point.
     *
     * Best-effort by design. A failed fetch leaves the pill hidden; this is
     * provenance, not something the page can fail to render without.
     *
     * @param {string} [id='header-season-pill'] element id of the pill
     * @returns {Promise<{season:string, known:boolean}|null>}
     */
    async showSeasonPill(id = 'header-season-pill') {
      const pill = document.getElementById(id);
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
    },


    /**
     * Parses 'HH:MM' string to seconds since midnight.
     * @param {string} timeStr
     * @returns {number}
     */
    timeStringToSeconds(timeStr) {
      if (!timeStr || typeof timeStr !== 'string' || !timeStr.includes(':')) return 0;
      const [h, m] = timeStr.split(':').map(Number);
      return (isNaN(h) || isNaN(m)) ? 0 : (h * 3600 + m * 60);
    },

    /**
     * Strips seconds from a time string (e.g. '11:53:00' -> '11:53').
     * @param {string} timeStr
     * @returns {string}
     */
    formatTimeHHMM(timeStr) {
      if (!timeStr || typeof timeStr !== 'string') return timeStr || '--:--';
      return timeStr.replace(/^(\d{1,2}:\d{2}):\d{2}$/, '$1');
    },



    /**
     * Reads the current theme preference from unified localStorage,
     * migrating legacy keys if necessary, or falling back to system preference.
     * @returns {'light'|'dark'}
     */
    getStoredTheme() {
      try {
        const stored = localStorage.getItem(THEME_STORAGE_KEY);
        if (stored === 'light' || stored === 'dark') return stored;
        for (const legacyKey of LEGACY_THEME_KEYS) {
          const legacy = localStorage.getItem(legacyKey);
          if (legacy === 'light' || legacy === 'dark') {
            try { localStorage.setItem(THEME_STORAGE_KEY, legacy); } catch {}
            return legacy;
          }
        }
      } catch {}
      if (typeof window !== 'undefined' && window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches) {
        return 'light';
      }
      return 'dark';
    },

    /**
     * Sets and persists the theme preference uniformly across all pages.
     * @param {'light'|'dark'} theme
     */
    setStoredTheme(theme) {
      if (theme !== 'light' && theme !== 'dark') return;
      try {
        localStorage.setItem(THEME_STORAGE_KEY, theme);
        for (const legacyKey of LEGACY_THEME_KEYS) {
          localStorage.setItem(legacyKey, theme);
        }
      } catch {}
      if (typeof document !== 'undefined' && document.documentElement) {
        document.documentElement.setAttribute('data-theme', theme);
      }
    },

    /**
     * Attaches a WAI-ARIA 1.2 editable combobox with list autocomplete controller
     * to a text input and its popup listbox container.
     *
     * Keeps DOM focus on the text input while managing aria-expanded,
     * aria-controls, aria-activedescendant, option role/id/aria-selected,
     * keyboard navigation (ArrowDown, ArrowUp, Home, End, Enter, Escape),
     * pointer mousedown preservation (preventing blur/click races), and a
     * visually hidden polite role="status" live region for result announcements.
     */
    attachCombobox(config = {}) {
      const {
        input,
        listbox,
        optionSelector = '[role="option"]',
        activeClass = 'is-active',
        openClass = null,
        useDisplayToggle = false,
        selectFirstOnEnter = false,
        listboxLabel = null,
        liveRegion = null,
        onSelect = null,
        onOpen = null,
        onClose = null
      } = config;

      if (!input || !listbox) return null;

      const doc = input.ownerDocument || global.document;
      if (!listbox.id) {
        listbox.id = `arribo-combobox-listbox-${++comboboxUid}`;
      }
      const listboxId = listbox.id;

      // Configure input ARIA combobox attributes
      input.setAttribute('role', 'combobox');
      input.setAttribute('aria-autocomplete', 'list');
      input.setAttribute('aria-expanded', 'false');
      input.setAttribute('aria-controls', listboxId);
      input.removeAttribute('aria-activedescendant');

      // Configure listbox ARIA attributes
      listbox.setAttribute('role', 'listbox');
      if (!listbox.getAttribute('aria-label') && !listbox.getAttribute('aria-labelledby')) {
        listbox.setAttribute('aria-label', listboxLabel || t('util.combobox.suggestionsLabel', null, 'Suggeriments'));
      }

      // Configure or create polite status live region
      let statusEl = liveRegion || (doc && typeof doc.getElementById === 'function' ? doc.getElementById(`${listboxId}-status`) : null);
      if (!statusEl && doc && typeof doc.createElement === 'function') {
        statusEl = doc.createElement('div');
        statusEl.id = `${listboxId}-status`;
        statusEl.className = 'sr-only';
        if (listbox.parentNode && typeof listbox.parentNode.insertBefore === 'function') {
          listbox.parentNode.insertBefore(statusEl, listbox.nextSibling || null);
        }
      }
      if (statusEl) {
        statusEl.setAttribute('role', 'status');
        statusEl.setAttribute('aria-live', 'polite');
        statusEl.setAttribute('aria-atomic', 'true');
      }

      let openState = false;
      let activeIndex = -1;
      let optionEls = [];

      const queryOptions = () => Array.from(listbox.querySelectorAll(optionSelector));

      const announce = (message) => {
        if (!statusEl) return;
        statusEl.textContent = message ? String(message) : '';
      };

      const setActiveIndex = (idx) => {
        optionEls = queryOptions();
        if (optionEls.length === 0 || idx < 0 || idx >= optionEls.length) {
          activeIndex = -1;
          for (const el of optionEls) {
            el.setAttribute('aria-selected', 'false');
            el.classList.remove(activeClass);
          }
          input.removeAttribute('aria-activedescendant');
          return null;
        }

        activeIndex = idx;
        for (let i = 0; i < optionEls.length; i++) {
          const el = optionEls[i];
          if (!el.id) el.id = `${listboxId}-opt-${i}`;
          el.setAttribute('role', 'option');
          const isActive = i === activeIndex;
          el.setAttribute('aria-selected', isActive ? 'true' : 'false');
          el.classList.toggle(activeClass, isActive);
        }
        const activeEl = optionEls[activeIndex];
        input.setAttribute('aria-activedescendant', activeEl.id);
        if (typeof activeEl.scrollIntoView === 'function') {
          activeEl.scrollIntoView({ block: 'nearest' });
        }
        return activeEl;
      };

      const sync = ({ announce: shouldAnnounce = false, emptyMessage = null } = {}) => {
        optionEls = queryOptions();
        for (let i = 0; i < optionEls.length; i++) {
          const el = optionEls[i];
          el.id = `${listboxId}-opt-${i}`;
          el.setAttribute('role', 'option');
          el.setAttribute('aria-selected', 'false');
          el.classList.remove(activeClass);
        }
        activeIndex = -1;
        input.removeAttribute('aria-activedescendant');

        if (shouldAnnounce) {
          if (optionEls.length === 0) {
            announce(emptyMessage || t('util.combobox.noResults', null, 'Cap resultat trobat'));
          } else if (optionEls.length === 1) {
            announce(t('util.combobox.oneResult', null, '1 resultat disponible'));
          } else {
            announce(t('util.combobox.manyResults', { count: optionEls.length }, '{count} resultats disponibles'));
          }
        }
        return optionEls.length;
      };

      const open = ({ announce: shouldAnnounce = true, emptyMessage = null } = {}) => {
        sync({ announce: shouldAnnounce, emptyMessage });
        if (openClass) {
          listbox.classList.add(openClass);
        }
        if (useDisplayToggle || !openClass) {
          listbox.style.display = 'block';
        }
        openState = true;
        input.setAttribute('aria-expanded', 'true');
        if (typeof onOpen === 'function') onOpen();
      };

      const close = ({ clearStatus = false } = {}) => {
        const wasOpen = openState;
        openState = false;
        activeIndex = -1;
        for (const el of optionEls) {
          el.setAttribute('aria-selected', 'false');
          el.classList.remove(activeClass);
        }
        input.setAttribute('aria-expanded', 'false');
        input.removeAttribute('aria-activedescendant');
        if (openClass) {
          listbox.classList.remove(openClass);
        }
        if (useDisplayToggle || !openClass) {
          listbox.style.display = 'none';
        }
        if (clearStatus) announce('');
        if (wasOpen && typeof onClose === 'function') onClose();
      };

      const commitOption = (optionEl, event) => {
        if (!optionEl) return false;
        close();
        if (typeof onSelect === 'function') {
          onSelect(optionEl, event);
        }
        return true;
      };

      const onKeydown = (e) => {
        if (e.key === 'ArrowDown') {
          const opts = queryOptions();
          if (opts.length === 0) return;
          e.preventDefault();
          if (!openState) {
            open({ announce: false });
            setActiveIndex(0);
          } else {
            setActiveIndex(activeIndex < opts.length - 1 ? activeIndex + 1 : 0);
          }
          return;
        }

        if (e.key === 'ArrowUp') {
          const opts = queryOptions();
          if (opts.length === 0) return;
          e.preventDefault();
          if (!openState) {
            open({ announce: false });
            setActiveIndex(opts.length - 1);
          } else {
            setActiveIndex(activeIndex > 0 ? activeIndex - 1 : opts.length - 1);
          }
          return;
        }

        if (e.key === 'Home') {
          if (!openState) return;
          const opts = queryOptions();
          if (opts.length === 0) return;
          e.preventDefault();
          setActiveIndex(0);
          return;
        }

        if (e.key === 'End') {
          if (!openState) return;
          const opts = queryOptions();
          if (opts.length === 0) return;
          e.preventDefault();
          setActiveIndex(opts.length - 1);
          return;
        }

        if (e.key === 'Enter') {
          if (!openState) return;
          const opts = queryOptions();
          const target = (activeIndex >= 0 && opts[activeIndex])
            ? opts[activeIndex]
            : (selectFirstOnEnter && opts.length > 0 ? opts[0] : null);
          if (target) {
            e.preventDefault();
            commitOption(target, e);
          }
          return;
        }

        if (e.key === 'Escape') {
          if (!openState) return;
          e.preventDefault();
          if (typeof e.stopPropagation === 'function') e.stopPropagation();
          close();
        }
      };

      const onListboxMousedown = (e) => {
        // Keep focus on the combobox input so blur does not race with click selection.
        e.preventDefault();
      };

      const onListboxClick = (e) => {
        const target = e.target;
        const option = target && typeof target.closest === 'function' ? target.closest(optionSelector) : null;
        if (!option) return;
        if (typeof listbox.contains === 'function' && !listbox.contains(option)) return;
        e.preventDefault();
        commitOption(option, e);
      };

      const onInputBlur = () => {
        if (openState) close();
      };

      const onDocumentClick = (e) => {
        if (!openState) return;
        const insideInput = typeof input.contains === 'function' && input.contains(e.target);
        const insideListbox = typeof listbox.contains === 'function' && listbox.contains(e.target);
        if (!insideInput && !insideListbox) {
          close();
        }
      };

      const onWindowBlur = () => {
        if (openState) close();
      };

      const onVisibilityChange = () => {
        if (doc && doc.hidden && openState) close();
      };

      input.addEventListener('keydown', onKeydown);
      input.addEventListener('blur', onInputBlur);
      listbox.addEventListener('mousedown', onListboxMousedown);
      listbox.addEventListener('click', onListboxClick);
      if (doc && typeof doc.addEventListener === 'function') {
        doc.addEventListener('click', onDocumentClick);
        doc.addEventListener('visibilitychange', onVisibilityChange);
      }
      if (typeof global.addEventListener === 'function') {
        global.addEventListener('blur', onWindowBlur);
      }

      return {
        input,
        listbox,
        liveRegion: statusEl,
        sync,
        open,
        close,
        announce,
        setActiveIndex,
        isOpen: () => openState,
        getActiveIndex: () => activeIndex,
        getActiveOption: () => (activeIndex >= 0 ? optionEls[activeIndex] || null : null),
        hasActiveOption: () => openState && activeIndex >= 0 && Boolean(optionEls[activeIndex]),
        getOptions: () => queryOptions(),
        destroy() {
          input.removeEventListener('keydown', onKeydown);
          input.removeEventListener('blur', onInputBlur);
          listbox.removeEventListener('mousedown', onListboxMousedown);
          listbox.removeEventListener('click', onListboxClick);
          if (doc && typeof doc.removeEventListener === 'function') {
            doc.removeEventListener('click', onDocumentClick);
            doc.removeEventListener('visibilitychange', onVisibilityChange);
          }
          if (typeof global.removeEventListener === 'function') {
            global.removeEventListener('blur', onWindowBlur);
          }
        }
      };
    }
  };

  // Prevent external tampering
  global.TransitUtils = Object.freeze(TransitUtils);
})(typeof window !== 'undefined' ? window : globalThis);
