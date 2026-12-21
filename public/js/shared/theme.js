/**
 * Shared theme, reduced-motion, nerd-mode, header settings menu,
 * and footer sources coordinator for Arribo!.
 * Attaches helpers to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});

  const THEME_STORAGE_KEY = 'arribo_theme';
  const LEGACY_THEME_KEYS = ['bad_amb_theme', 'transit-theme'];
  const MOTION_STORAGE_KEY = 'arribo_motion';
  const NERD_STORAGE_KEY = 'arribo_nerd_mode';
  const boundThemeButtons = new WeakSet();

  let footerOps = null;
  function renderFooterSources(ops) {
    if (Array.isArray(ops) && ops.length) footerOps = ops;
    const host = global.document?.getElementById?.('footer-sources');
    if (!host || !footerOps) return;
    const n = footerOps.length;
    if (n > 0) {
      host.textContent = shared.t('footer.sourcesCount', { n }, `${shared.t('footer.sources', null, 'Fonts de dades')} (${n})`);
    }
  }

  function getStoredTheme() {
    try {
      const stored = global.localStorage?.getItem?.(THEME_STORAGE_KEY);
      if (stored === 'light' || stored === 'dark') return stored;
      for (const legacyKey of LEGACY_THEME_KEYS) {
        const legacy = global.localStorage?.getItem?.(legacyKey);
        if (legacy === 'light' || legacy === 'dark') {
          try { global.localStorage?.setItem?.(THEME_STORAGE_KEY, legacy); } catch {}
          return legacy;
        }
      }
    } catch {}
    if (typeof global.matchMedia === 'function' && global.matchMedia('(prefers-color-scheme: light)').matches) {
      return 'light';
    }
    return 'dark';
  }

  function syncThemeColor(theme) {
    const doc = global.document;
    if (!doc) return;
    const color = theme === 'light' ? '#f3f4f6' : '#111315';
    const metas = typeof doc.querySelectorAll === 'function'
      ? doc.querySelectorAll('meta[name="theme-color"]')
      : [];
    if (metas && metas.length) {
      for (let i = 0; i < metas.length; i++) {
        metas[i].setAttribute?.('content', color);
        if (i === 0) metas[i].removeAttribute?.('media');
        else metas[i].remove?.();
      }
      return;
    }
    const meta = typeof doc.querySelector === 'function'
      ? doc.querySelector('meta[name="theme-color"]')
      : null;
    if (meta) {
      meta.setAttribute?.('content', color);
      meta.removeAttribute?.('media');
    }
  }

  function setStoredTheme(theme) {
    if (theme !== 'light' && theme !== 'dark') return;
    try {
      global.localStorage?.setItem?.(THEME_STORAGE_KEY, theme);
      for (const legacyKey of LEGACY_THEME_KEYS) {
        global.localStorage?.setItem?.(legacyKey, theme);
      }
    } catch {}
    global.document?.documentElement?.setAttribute?.('data-theme', theme);
    syncThemeColor(theme);
  }

  function resolveButton(doc, target) {
    if (!doc || !target) return null;
    if (typeof target === 'object') return target;
    if (typeof target !== 'string') return null;
    if (/^#[A-Za-z0-9_-]+$/.test(target) && typeof doc.getElementById === 'function') {
      return doc.getElementById(target.slice(1)) || doc.querySelector?.(target) || null;
    }
    return typeof doc.querySelector === 'function' ? doc.querySelector(target) : null;
  }

  function initThemeToggle(buttonSelector = '#btn-page-theme-toggle', onChange = null) {
    const doc = global.document;
    const saved = getStoredTheme();
    doc?.documentElement?.setAttribute?.('data-theme', saved);
    syncThemeColor(saved);

    const btn = resolveButton(doc, buttonSelector);
    if (btn && !boundThemeButtons.has(btn) && typeof btn.addEventListener === 'function') {
      boundThemeButtons.add(btn);
      btn.addEventListener('click', () => {
        const cur = doc?.documentElement?.getAttribute?.('data-theme') === 'light' ? 'light' : 'dark';
        const next = cur === 'light' ? 'dark' : 'light';
        setStoredTheme(next);
        if (typeof onChange === 'function') onChange(next);
      });
    }
    return saved;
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
    if (mode === 'reduced') root.setAttribute?.('data-motion', 'reduced');
    else root.removeAttribute?.('data-motion');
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
      ? shared.t('motion.restoreTitle', null, 'Activar animacions')
      : shared.t('motion.reduceTitle', null, 'Reduir animacions');
    const ariaLabel = reduced
      ? shared.t('motion.restoreAria', null, 'Activar animacions i moviment')
      : shared.t('motion.reduceAria', null, 'Reduir animacions i moviment');
    for (const btn of doc.querySelectorAll('[data-motion-toggle]')) {
      btn.setAttribute?.('aria-pressed', reduced ? 'true' : 'false');
      btn.setAttribute?.('title', title);
      btn.setAttribute?.('aria-label', ariaLabel);
    }
  }

  function setStoredMotion(mode) {
    const normalized = (mode === 'reduced' || mode === true) ? 'reduced' : 'default';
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

  if (getStoredMotion() === 'reduced') {
    applyMotionPreference('reduced');
  }

  function getStoredNerdMode() {
    try {
      return global.localStorage && global.localStorage.getItem(NERD_STORAGE_KEY) === 'on' ? 'on' : 'off';
    } catch {
      return 'off';
    }
  }

  function syncNerdToggleButtons() {
    const doc = global.document;
    if (!doc || typeof doc.querySelectorAll !== 'function') return;
    const active = Boolean(doc.documentElement?.getAttribute?.('data-nerd-mode') === 'on');
    const stateText = active ? shared.t('settings.on', null, 'Actiu') : shared.t('settings.off', null, 'Inactiu');
    for (const btn of doc.querySelectorAll('[data-nerd-toggle]')) {
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
      btn.classList?.toggle?.('active', active);
      btn.textContent = stateText;
    }
  }

  function applyNerdMode(mode) {
    const on = mode === 'on' || mode === true;
    const root = global.document?.documentElement;
    if (root) {
      if (on) root.setAttribute('data-nerd-mode', 'on');
      else root.removeAttribute('data-nerd-mode');
    }
    try {
      if (global.localStorage) {
        if (on) global.localStorage.setItem(NERD_STORAGE_KEY, 'on');
        else global.localStorage.removeItem(NERD_STORAGE_KEY);
      }
    } catch {}
    syncNerdToggleButtons();
    return on;
  }

  function toggleNerdMode() {
    const isOn = global.document?.documentElement?.getAttribute?.('data-nerd-mode') === 'on';
    return applyNerdMode(isOn ? 'off' : 'on');
  }

  if (getStoredNerdMode() === 'on') {
    applyNerdMode('on');
  }

  function initHeaderSettingsMenu() {
    const doc = global.document;
    if (!doc || typeof doc.getElementById !== 'function') return;
    const plat = String((global.navigator && (global.navigator.userAgentData?.platform || global.navigator.platform || global.navigator.userAgent)) || '');
    if (plat && !/mac|iphone|ipad|ipod/i.test(plat)) {
      const kbd = doc.querySelector?.('.search-shortcut-hint kbd');
      if (kbd) kbd.textContent = 'Ctrl';
    }
    const wrap = doc.getElementById('header-settings-wrap');
    const btn = doc.getElementById('btn-header-settings');
    const menu = doc.getElementById('header-settings-menu');
    if (!wrap || !btn || !menu || btn.dataset?.settingsBound) return;
    if (btn.dataset) btn.dataset.settingsBound = '1';

    const coordinator = shared.OverlayCoordinator || global.TransitUtils?.OverlayCoordinator;
    const close = () => {
      menu.hidden = true;
      btn.setAttribute('aria-expanded', 'false');
    };
    const open = () => {
      coordinator?.dismissAll?.('header-settings');
      menu.hidden = false;
      btn.setAttribute('aria-expanded', 'true');
    };

    coordinator?.register?.('header-settings', { isOpen: () => !menu.hidden, close });

    let pointerInside = false;
    const markPointerInside = () => {
      pointerInside = true;
      const clear = () => { pointerInside = false; };
      if (typeof global.requestAnimationFrame === 'function') global.requestAnimationFrame(clear);
      else setTimeout(clear, 0);
    };

    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      if (menu.hidden) open();
      else close();
    });
    menu.addEventListener('pointerdown', markPointerInside);
    menu.addEventListener('mousedown', markPointerInside);
    menu.addEventListener('click', (e) => e.stopPropagation());
    wrap.addEventListener?.('focusout', (e) => {
      if (menu.hidden) return;
      const next = e?.relatedTarget;
      if (next && typeof wrap.contains === 'function') {
        if (!wrap.contains(next)) close();
        return;
      }
      Promise.resolve().then(() => {
        if (menu.hidden || pointerInside) return;
        const active = doc.activeElement;
        if (!active || (typeof wrap.contains === 'function' && !wrap.contains(active))) close();
      });
    });
    doc.addEventListener('click', (e) => {
      if (!menu.hidden && typeof wrap.contains === 'function' && !wrap.contains(e.target)) close();
    });
    doc.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && !menu.hidden) {
        if (e.defaultPrevented) return;
        e.preventDefault?.();
        if (typeof e.stopPropagation === 'function') e.stopPropagation();
        close();
        btn.focus?.();
      }
    });
  }

  if (global.document && typeof global.document.addEventListener === 'function') {
    global.document.addEventListener('DOMContentLoaded', () => {
      if (getStoredMotion() === 'reduced') applyMotionPreference('reduced');
      syncMotionToggleButtons();
      syncNerdToggleButtons();
      if (typeof global.document.querySelectorAll === 'function') {
        for (const btn of global.document.querySelectorAll('[data-motion-toggle]')) {
          btn.addEventListener?.('click', () => { toggleReducedMotion(); });
        }
        for (const btn of global.document.querySelectorAll('[data-nerd-toggle]')) {
          btn.addEventListener?.('click', () => { toggleNerdMode(); });
        }
      }
      initHeaderSettingsMenu();

      const host = global.document.getElementById?.('footer-sources');
      if (host && host.hasAttribute?.('data-autoload') && typeof global.fetch === 'function' && typeof shared.fetchLines === 'function') {
        const ctrl = typeof AbortController === 'function' ? new AbortController() : null;
        const timer = ctrl ? setTimeout(() => ctrl.abort(), 10000) : null;
        shared.fetchLines(ctrl ? { signal: ctrl.signal } : undefined)
          .then((d) => { if (d && Array.isArray(d.operators)) renderFooterSources(d.operators); })
          .catch(() => {})
          .finally(() => { if (timer) clearTimeout(timer); });
      }
    });

    global.document.addEventListener('arribo:lang', () => {
      syncMotionToggleButtons();
      syncNerdToggleButtons();
      renderFooterSources();
    });
  }

  try {
    const mq = global.matchMedia && global.matchMedia('(prefers-reduced-motion: reduce)');
    if (mq && typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', () => syncMotionToggleButtons());
    }
  } catch {}

  function initStaticPageShell(opts = {}) {
    const {
      themeButton = '#btn-page-theme-toggle',
      onLines = null,
      onLinesError = null,
      loadLines = true
    } = opts || {};

    const run = () => {
      initThemeToggle(themeButton);
      global.TransitPwa?.init?.();
      if (!loadLines) return;
      const req = typeof shared.fetchLines === 'function'
        ? shared.fetchLines()
        : (typeof global.fetch === 'function'
            ? global.fetch('/api/lines').then((r) => {
                if (!r || !r.ok) throw new Error(`HTTP ${r ? r.status : 'error'}`);
                return r.json();
              })
            : Promise.resolve(null));
      Promise.resolve(req)
        .then((data) => {
          if (!data) {
            if (typeof onLinesError === 'function') onLinesError(new Error('Empty catalog'));
            return;
          }
          if (typeof onLines === 'function') onLines(data);
          if (data.operators) {
            const renderFooter = global.TransitUtils?.renderFooterSources || renderFooterSources;
            renderFooter(data.operators);
          }
        })
        .catch((err) => {
          if (typeof onLinesError === 'function') onLinesError(err);
        });
    };

    const doc = global.document;
    if (doc && typeof doc.addEventListener === 'function') {
      doc.addEventListener('DOMContentLoaded', run);
    }
    return run;
  }

  Object.assign(shared, {
    THEME_STORAGE_KEY,
    MOTION_STORAGE_KEY,
    NERD_STORAGE_KEY,
    renderFooterSources,
    getStoredTheme,
    setStoredTheme,
    syncThemeColor,
    initThemeToggle,
    initStaticPageShell,
    getStoredMotion,
    setStoredMotion,
    getReducedMotion: getStoredMotion,
    setReducedMotion: setStoredMotion,
    prefersReducedMotion,
    toggleReducedMotion,
    syncMotionToggleButtons,
    getStoredNerdMode,
    getNerdMode: getStoredNerdMode,
    applyNerdMode,
    setNerdMode: applyNerdMode,
    toggleNerdMode,
    syncNerdToggleButtons,
    initHeaderSettingsMenu
  });
})(typeof window !== 'undefined' ? window : globalThis);
