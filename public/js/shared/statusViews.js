/**
 * Shared loading and error status card HTML builders for Arribo!.
 */
import { ArriboI18n } from '../i18n/i18n.js';
import { esc } from './formatters.js';

const t = (key, vars, fallback) => {
  if (ArriboI18n && typeof ArriboI18n.t === 'function') {
    return ArriboI18n.t(key, vars);
  }
  return vars
    ? fallback.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m))
    : fallback;
};

export function renderLoadingState(message, opts = {}) {
  const text = message || t('common.loading', null, 'Carregant...');
  const extraClass = opts?.className ? ` ${esc(opts.className)}` : '';
  return `<div class="status-view status-view-loading${extraClass}" role="status" aria-live="polite" style="text-align:center; padding:2rem 1.5rem; color:var(--text-muted);"><span class="loading-spinner-inline" aria-hidden="true"></span> <span>${esc(text)}</span></div>`;
}

function buildRetryButton(retryAttrs) {
  if (!retryAttrs) return '';
  const defaultLabel = t('common.retry', null, 'Torna-ho a provar');
  if (typeof retryAttrs === 'string') {
    const trimmed = retryAttrs.trim();
    if (!trimmed) return '';
    const attrPart = /^[A-Za-z_][A-Za-z0-9_:-]*$/.test(trimmed)
      ? `id="${esc(trimmed)}"`
      : trimmed;
    return `<button type="button" class="btn-primary" ${attrPart}><span>${esc(defaultLabel)}</span></button>`;
  }
  if (typeof retryAttrs !== 'object') return '';

  const label = retryAttrs.label ?? retryAttrs.text ?? defaultLabel;
  const cls = retryAttrs.className ?? retryAttrs.class ?? 'btn-primary';
  const attrs = [`type="${esc(retryAttrs.type || 'button')}"`, `class="${esc(cls)}"`];
  if (retryAttrs.id) attrs.push(`id="${esc(retryAttrs.id)}"`);
  for (const [k, v] of Object.entries(retryAttrs)) {
    if (v === null || v === undefined || v === false) continue;
    if (k === 'label' || k === 'text' || k === 'className' || k === 'class' || k === 'type' || k === 'id') continue;
    if (!/^[A-Za-z_:][A-Za-z0-9_.:-]*$/.test(k)) continue;
    attrs.push(v === true ? k : `${k}="${esc(v)}"`);
  }
  return `<button ${attrs.join(' ')}><span>${esc(label)}</span></button>`;
}

export function renderErrorState(message, retryAttrs = null) {
  const isObj = message && typeof message === 'object';
  const title = isObj ? (message.title || '') : (message || t('common.error', null, 'No s’han pogut carregar les dades.'));
  const detail = isObj && message.detail ? `<p style="font-size:0.82rem; margin:0 0 1.25rem 0; line-height:1.45;">${esc(message.detail)}</p>` : '';
  const icon = isObj && message.icon ? `<div style="font-size:2rem; margin-bottom:0.6rem;" aria-hidden="true">${esc(message.icon)}</div>` : '';
  const retryBtn = buildRetryButton(retryAttrs);
  const titleStyle = detail || retryBtn
    ? 'font-weight:700; font-size:1.05rem; color:var(--text-primary); margin-bottom:0.4rem;'
    : 'font-weight:600; color:var(--text-primary);';
  const btnWrap = retryBtn ? `<div style="margin-top:0.85rem;">${retryBtn}</div>` : '';

  return `<div class="status-view status-view-error" role="alert" style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:12px; padding:2rem 1.5rem; text-align:center; color:var(--text-muted); max-width:540px; margin:1.5rem auto;">${icon}<div style="${titleStyle}">${esc(title)}</div>${detail}${btnWrap}</div>`;
}
