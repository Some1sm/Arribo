/**
 * Shared clipboard copy helper with textarea/execCommand fallback, prompt fallback,
 * and temporary button feedback for Arribo!. Attaches to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});
  const activeFeedback = new WeakMap();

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
      btnEl.textContent = opts.feedbackText ?? opts.label ?? shared.t('dades.copied', null, 'Copiat!');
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
          : (options.feedbackText ?? options.label ?? shared.t('dades.copied', null, 'Copiat!'));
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
      const promptMsg = options.promptLabel || options.promptMessage || shared.t('app.sharePrompt', null, 'Copia aquest enllaç:');
      promptFn(promptMsg, str);
    }
    return false;
  }

  function showToast(message, duration = 3500) {
    const doc = global.document || (typeof document !== 'undefined' ? document : null);
    if (!doc || !doc.body || typeof doc.createElement !== 'function') return;
    let toast = doc.getElementById?.('app-toast-container');
    if (!toast) {
      toast = doc.createElement('div');
      toast.id = 'app-toast-container';
      toast.className = 'app-toast-container';
      doc.body.appendChild(toast);
    }
    const item = doc.createElement('div');
    item.className = 'app-toast-item';
    const esc = shared.esc || ((v) => String(v ?? ''));
    const closeLabel = shared.t ? shared.t('map.loc.closeAria', null, 'Tancar') : 'Tancar';
    item.innerHTML = `<span class="app-toast-msg">${esc(message)}</span><button type="button" class="app-toast-close" aria-label="${esc(closeLabel)}">✕</button>`;
    item.querySelector?.('.app-toast-close')?.addEventListener?.('click', () => {
      item.classList.add('hide');
      setTimeout(() => item.remove?.(), 250);
    });
    toast.appendChild(item);
    shared.announceStatus?.(message, 'polite');
    const raf = global.requestAnimationFrame || ((fn) => setTimeout(fn, 0));
    raf(() => item.classList?.add?.('show'));
    setTimeout(() => {
      if (item.parentNode) {
        item.classList?.remove?.('show');
        item.classList?.add?.('hide');
        setTimeout(() => item.remove?.(), 300);
      }
    }, duration);
  }

  async function shareContent(opts = {}) {
    const o = opts || {};
    const nav = global.navigator || (typeof navigator !== 'undefined' ? navigator : null);
    const notify = typeof o.onToast === 'function' ? o.onToast : showToast;
    const shareUrl = String(o.url || '');
    const clipboardText = String(o.clipboardText || shareUrl);
    const copiedMsg = o.copiedMessage || (shared.t ? shared.t('share.stopCopied', null, 'Enllaç copiat!') : 'Enllaç copiat!');
    const sharedMsg = o.sharedMessage || (shared.t ? shared.t('share.stopShared', null, 'Enllaç compartit!') : 'Enllaç compartit!');

    const copyFallback = () => {
      if (typeof o.copyFn === 'function') {
        return o.copyFn(clipboardText, copiedMsg);
      }
      return copyTextWithFeedback(clipboardText, o.button || null, {
        promptLabel: o.promptLabel || (shared.t ? shared.t('app.sharePrompt', null, 'Copia aquest enllaç:') : 'Copia aquest enllaç:'),
        onSuccess: () => notify(copiedMsg)
      });
    };

    if (nav && typeof nav.share === 'function') {
      try {
        const payload = {};
        if (o.title) payload.title = String(o.title);
        if (o.text) payload.text = String(o.text);
        if (shareUrl) payload.url = shareUrl;
        await nav.share(payload);
        notify(sharedMsg);
        return 'shared';
      } catch (err) {
        if (err && err.name === 'AbortError') return 'aborted';
        await copyFallback();
        return 'copied';
      }
    }
    await copyFallback();
    return 'copied';
  }

  Object.assign(shared, {
    copyTextWithFeedback,
    shareContent,
    showToast
  });
})(typeof window !== 'undefined' ? window : globalThis);
