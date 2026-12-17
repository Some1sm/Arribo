/**
 * Pure formatting and cache helpers for the Observatori screen.
 */
import { TransitUtils } from '../../shared/utils.js';

export function sanitizeColor(c, fallback = 'var(--brand-primary)') {
  if (typeof c !== 'string') return fallback;
  const trimmed = c.trim();
  if (/^#[0-9a-f]{3,8}$/i.test(trimmed) || /^var\(--[a-z0-9-]+\)$/i.test(trimmed)) {
    return trimmed;
  }
  return fallback;
}

export function formatSignedDelay(val, unit = ' min', opts = {}, decFn = String) {
  if (val === null || val === undefined || val === '') return opts.empty ?? '—';
  const raw = Number(val);
  if (!Number.isFinite(raw)) return opts.empty ?? '—';
  const fixed = typeof opts.fixed === 'number' ? opts.fixed : null;
  const rounded = fixed !== null ? Number(raw.toFixed(fixed)) : raw;
  const n = Object.is(rounded, -0) || rounded === 0 ? 0 : rounded;
  const numText = fixed !== null ? n.toFixed(fixed) : String(n);
  const formatted = opts.dec ? decFn(numText) : numText;
  const sign = n > 0 ? '+' : '';
  return `${sign}${formatted}${unit}`;
}

export function delayColor(val, onTimeMaxMins = 3) {
  if (val === null || val === undefined || val === '') return 'var(--text-muted)';
  const n = Number(val);
  if (!Number.isFinite(n)) return 'var(--text-muted)';
  const maxOnTime = Number.isFinite(Number(onTimeMaxMins)) ? Number(onTimeMaxMins) : 3;
  if (n < -1) return 'var(--punct-early)';
  if (n <= maxOnTime) return 'var(--accent-live)';
  return 'var(--accent-danger)';
}

export function parseEpochMs(v) {
  if (v === null || v === undefined || v === '') return null;
  if (typeof v === 'number') return Number.isFinite(v) && v > 0 ? v : null;
  const n = Number(v);
  if (Number.isFinite(n) && n > 0) return n;
  const ms = Date.parse(String(v));
  return Number.isFinite(ms) && ms > 0 ? ms : null;
}

export function afterStop(name, lang = 'ca') {
  const escaped = TransitUtils.esc(name);
  if (lang === 'en') return escaped;
  if (lang === 'es') return `de ${escaped}`;
  return /^[aeiouàèéíïòóúüh]/i.test(String(name || '')) ? `d'${escaped}` : `de ${escaped}`;
}

export function setBoundedCache(cache, key, entry, maxEntries = 30) {
  if (!cache) return;
  if (cache.has(key)) cache.delete(key);
  cache.set(key, entry);
  if (cache.size > maxEntries) {
    cache.delete(cache.keys().next().value);
  }
}

export function isSameRenderState(a, b) {
  return !!(a && b && a.key === b.key && a.scope === b.scope && a.lang === b.lang);
}
