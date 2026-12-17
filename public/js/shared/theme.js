/**
 * Shared theme, reduced-motion, nerd-mode, header settings menu,
 * and footer sources coordinator for Arribo!.
 */
import { ArriboI18n } from '../i18n/i18n.js';
import { OverlayCoordinator } from './a11y.js';
import { fetchLines } from './fetchCache.js';

export const THEME_STORAGE_KEY = 'arribo_theme';
const LEGACY_THEME_KEYS = ['bad_amb_theme', 'transit-theme'];
export const MOTION_STORAGE_KEY = 'arribo_motion';
export const NERD_STORAGE_KEY = 'arribo_nerd_mode';
const boundThemeButtons = new WeakSet();

const t = (key, vars, fallback) => {
  if (ArriboI18n && typeof ArriboI18n.t === 'function') {
    return ArriboI18n.t(key, vars);
  }
  return vars
    ? fallback.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m))
    : fallback;
};

let footerOps = null;
export function renderFooterSources(ops) {
  if (Array.isArray(ops) && ops.length) footerOps = ops;
  const doc = typeof document !== 'undefined' ? document : null;
  const host = doc?.getElementById?.('footer-sources');
  if (!host || !footerOps) return;
  const n = footerOps.length;
  if (n > 0) {
    host.textContent = t('footer.sourcesCount', { n }, `${t('footer.sources', null, 'Fonts de dades')} (${n})`);
  }
}

export function getStoredTheme() {
  try {
    const stored = typeof localStorage !== 'undefined' ? localStorage?.getItem?.(THEME_STORAGE_KEY) : null;
    if (stored === 'light' || stored === 'dark') return stored;
    for (const legacyKey of LEGACY_THEME_KEYS) {
      const legacy = typeof localStorage !== 'undefined' ? localStorage?.getItem?.(legacyKey) : null;
      if (legacy === 'light' || legacy === 'dark') {
        try { localStorage?.setItem?.(THEME_STORAGE_KEY, legacy); } catch {}
        return legacy;
      }
    }
  } catch {}
  if (typeof matchMedia === 'function' && matchMedia('(prefers-color-scheme: light)').matches) {
    return 'light';
  }
  return 'dark';
}

export function setStoredTheme(theme) {
  if (theme !== 'light' && theme !== 'dark') return;
  try {
    localStorage?.setItem?.(THEME_STORAGE_KEY, theme);
    for (const legacyKey of LEGACY_THEME_KEYS) {
      localStorage?.setItem?.(legacyKey, theme);
    }
  } catch {}
  if (typeof document !== 'undefined') {
    document?.documentElement?.setAttribute?.('data-theme', theme);
  }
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

export function initThemeToggle(buttonSelector = '#btn-page-theme-toggle', onChange = null) {
  const doc = typeof document !== 'undefined' ? document : null;
  const saved = getStoredTheme();
  doc?.documentElement?.setAttribute?.('data-theme', saved);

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
    return !!(typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches);
  } catch {
    return false;
  }
}

export function getStoredMotion() {
  try {
    const stored = typeof localStorage !== 'undefined' ? localStorage?.getItem?.(MOTION_STORAGE_KEY) : null;
    if (stored === 'reduced' || stored === 'default') return stored;
  } catch {}
  return null;
}

function applyMotionPreference(mode) {
  const root = typeof document !== 'undefined' ? document?.documentElement : null;
  if (!root) return;
  if (mode === 'reduced') root.setAttribute?.('data-motion', 'reduced');
  else root.removeAttribute?.('data-motion');
}

export function prefersReducedMotion() {
  const root = typeof document !== 'undefined' ? document?.documentElement : null;
  if (root?.getAttribute?.('data-motion') === 'reduced') return true;
  return osPrefersReducedMotion();
}

export function syncMotionToggleButtons() {
  const doc = typeof document !== 'undefined' ? document : null;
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

export function setStoredMotion(mode) {
  const normalized = (mode === 'reduced' || mode === true) ? 'reduced' : 'default';
  try {
    if (normalized === 'reduced') {
      localStorage?.setItem?.(MOTION_STORAGE_KEY, 'reduced');
    } else {
      localStorage?.removeItem?.(MOTION_STORAGE_KEY);
    }
  } catch {}
  applyMotionPreference(normalized);
  syncMotionToggleButtons();
}

export function toggleReducedMotion() {
  const root = typeof document !== 'undefined' ? document?.documentElement : null;
  const currentlyExplicitReduced = root?.getAttribute?.('data-motion') === 'reduced';
  setStoredMotion(currentlyExplicitReduced ? 'default' : 'reduced');
  return prefersReducedMotion();
}

if (getStoredMotion() === 'reduced') {
  applyMotionPreference('reduced');
}

export function getStoredNerdMode() {
  try {
    return typeof localStorage !== 'undefined' && localStorage && localStorage.getItem(NERD_STORAGE_KEY) === 'on' ? 'on' : 'off';
  } catch {
    return 'off';
  }
}

export function syncNerdToggleButtons() {
  const doc = typeof document !== 'undefined' ? document : null;
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  const active = Boolean(doc.documentElement?.getAttribute?.('data-nerd-mode') === 'on');
  const stateText = active ? t('settings.on', null, 'Actiu') : t('settings.off', null, 'Inactiu');
  for (const btn of doc.querySelectorAll('[data-nerd-toggle]')) {
    btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    btn.classList?.toggle?.('active', active);
    btn.textContent = stateText;
  }
}

export function applyNerdMode(mode) {
  const on = mode === 'on' || mode === true;
  const root = typeof document !== 'undefined' ? document?.documentElement : null;
  if (root) {
    if (on) root.setAttribute('data-nerd-mode', 'on');
    else root.removeAttribute('data-nerd-mode');
  }
  try {
    if (typeof localStorage !== 'undefined' && localStorage) {
      if (on) localStorage.setItem(NERD_STORAGE_KEY, 'on');
      else localStorage.removeItem(NERD_STORAGE_KEY);
    }
  } catch {}
  syncNerdToggleButtons();
  return on;
}

export function toggleNerdMode() {
  const isOn = typeof document !== 'undefined' && document?.documentElement?.getAttribute?.('data-nerd-mode') === 'on';
  return applyNerdMode(isOn ? 'off' : 'on');
}

if (getStoredNerdMode() === 'on') {
  applyNerdMode('on');
}

export function initHeaderSettingsMenu() {
  const doc = typeof document !== 'undefined' ? document : null;
  if (!doc || typeof doc.getElementById !== 'function') return;
  const wrap = doc.getElementById('header-settings-wrap');
  const btn = doc.getElementById('btn-header-settings');
  const menu = doc.getElementById('header-settings-menu');
  if (!wrap || !btn || !menu || btn.dataset?.settingsBound) return;
  if (btn.dataset) btn.dataset.settingsBound = '1';

  const close = () => {
    menu.hidden = true;
    btn.setAttribute('aria-expanded', 'false');
  };
  const open = () => {
    OverlayCoordinator?.dismissAll?.('header-settings');
    menu.hidden = false;
    btn.setAttribute('aria-expanded', 'true');
  };

  OverlayCoordinator?.register?.('header-settings', { isOpen: () => !menu.hidden, close });

  let pointerInside = false;
  const markPointerInside = () => {
    pointerInside = true;
    const clear = () => { pointerInside = false; };
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(clear);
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

if (typeof document !== 'undefined' && document && typeof document.addEventListener === 'function') {
  document.addEventListener('DOMContentLoaded', () => {
    if (getStoredMotion() === 'reduced') applyMotionPreference('reduced');
    syncMotionToggleButtons();
    syncNerdToggleButtons();
    if (typeof document.querySelectorAll === 'function') {
      for (const btn of document.querySelectorAll('[data-motion-toggle]')) {
        btn.addEventListener?.('click', () => { toggleReducedMotion(); });
      }
      for (const btn of document.querySelectorAll('[data-nerd-toggle]')) {
        btn.addEventListener?.('click', () => { toggleNerdMode(); });
      }
    }
    initHeaderSettingsMenu();

    const host = document.getElementById?.('footer-sources');
    if (host && host.hasAttribute?.('data-autoload') && typeof fetch === 'function') {
      const ctrl = typeof AbortController === 'function' ? new AbortController() : null;
      const timer = ctrl ? setTimeout(() => ctrl.abort(), 10000) : null;
      fetchLines(ctrl ? { signal: ctrl.signal } : undefined)
        .then((d) => { if (d && Array.isArray(d.operators)) renderFooterSources(d.operators); })
        .catch(() => {})
        .finally(() => { if (timer) clearTimeout(timer); });
    }
  });

  document.addEventListener('arribo:lang', () => {
    syncMotionToggleButtons();
    syncNerdToggleButtons();
    renderFooterSources();
  });
}

try {
  const mq = typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)');
  if (mq && typeof mq.addEventListener === 'function') {
    mq.addEventListener('change', () => syncMotionToggleButtons());
  }
} catch {}

export const getReducedMotion = getStoredMotion;
export const setReducedMotion = setStoredMotion;
export const getNerdMode = getStoredNerdMode;
export const setNerdMode = applyNerdMode;
