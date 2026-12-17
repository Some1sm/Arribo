/**
 * Shared clipboard copy helper with textarea/execCommand fallback, prompt fallback,
 * and temporary button feedback for Arribo!. Attaches to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});
  const activeFeedback = new WeakMap();

  const t = (key, vars, fallback) => {
    if (global.ArriboI18n && typeof global.ArriboI18n.t === 'function') {
      return global.ArriboI18n.t(key, vars);
    }
    return vars
      ? fallback.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m))
      : fallback;
  };

  function resolveButton(btn) {
    if (!btn) return null;
    if (typeof btn === 'object') return btn;
    if (typeof btn !== 'string') return null;
    const doc = global.document || (typeof document !== 'undefined' ? document : null);
    if (!doc) return null;
    if (/^#[A-Za-z0-9_-]+$/.test(btn) && typeof doc.getElementById === 'function') {
      return doc.getElementById(btn.slice(1)) || doc.querySelector?.(btn) || null;
    }
    return typeof doc.querySelector === 'function' ? doc.querySelector(btn) : null;
  }

  function applyButtonFeedback(btnEl, opts) {
    if (!btnEl) return;
    const durationMs = Number.isFinite(opts.durationMs) && opts.durationMs > 0 ? opts.durationMs : 2500;
    const prev = activeFeedback.get(btnEl);
    if (prev) {
      clearTimeout(prev.timer);
    }
    const useHtml = typeof opts.feedbackHtml === 'string' || typeof opts.html === 'string';
    const orig = prev
      ? prev.orig
      : (useHtml ? btnEl.innerHTML : btnEl.textContent);
    const prevWasHtml = prev ? prev.useHtml : useHtml;

    if (useHtml) {
      btnEl.innerHTML = opts.feedbackHtml ?? opts.html;
    } else {
      btnEl.textContent = opts.feedbackText ?? opts.label ?? t('dades.copied', null, 'Copiat!');
    }

    const timer = setTimeout(() => {
      if (prevWasHtml) btnEl.innerHTML = orig;
      else btnEl.textContent = orig;
      activeFeedback.delete(btnEl);
    }, durationMs);
    activeFeedback.set(btnEl, { timer, orig, useHtml: prevWasHtml });
  }

  function fallbackExecCopy(doc, str) {
    if (!doc || !doc.body || typeof doc.createElement !== 'function' || typeof doc.execCommand !== 'function') {
      return false;
    }
    const ta = doc.createElement('textarea');
    ta.value = str;
    ta.setAttribute?.('readonly', '');
    if (ta.style) {
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      ta.style.pointerEvents = 'none';
    }
    doc.body.appendChild(ta);
    try {
      ta.select?.();
      return Boolean(doc.execCommand('copy'));
    } catch {
      return false;
    } finally {
      try { doc.body.removeChild(ta); } catch {}
    }
  }

  async function copyTextWithFeedback(text, btn = null, opts = {}) {
    const str = String(text ?? '');
    const options = opts || {};
    const btnEl = resolveButton(btn);
    const nav = global.navigator || (typeof navigator !== 'undefined' ? navigator : null);
    const doc = global.document || (typeof document !== 'undefined' ? document : null);

    let copied = false;
    if (nav?.clipboard && typeof nav.clipboard.writeText === 'function' && global.isSecureContext !== false) {
      try {
        await nav.clipboard.writeText(str);
        copied = true;
      } catch {
        copied = false;
      }
    }

    if (!copied && options.useExecCommand !== false) {
      copied = fallbackExecCopy(doc, str);
    }

    if (copied) {
      applyButtonFeedback(btnEl, options);
      if (options.announce) {
        const msg = typeof options.announce === 'string'
          ? options.announce
          : (options.feedbackText ?? options.label ?? t('dades.copied', null, 'Copiat!'));
        shared.announceStatus?.(msg, 'polite');
      }
      if (typeof options.onSuccess === 'function') options.onSuccess();
      return true;
    }

    const promptFn = typeof global.prompt === 'function'
      ? global.prompt
      : (typeof prompt === 'function' ? prompt : null);
    if (typeof options.onFallback === 'function') {
      options.onFallback(str);
    } else if (promptFn) {
      const promptMsg = options.promptLabel || options.promptMessage || t('app.sharePrompt', null, 'Copia aquest enllaç:');
      promptFn(promptMsg, str);
    }
    return false;
  }

  Object.assign(shared, {
    copyTextWithFeedback
  });
})(typeof window !== 'undefined' ? window : globalThis);
