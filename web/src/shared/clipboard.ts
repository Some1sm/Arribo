/** Copy with fallbacks (clipboard API, textarea, prompt) and feedback on the button. */
import { announceStatus } from './a11y/announce';
import { t } from './i18n/runtime';

export interface CopyOptions {
  durationMs?: number;
  feedbackText?: string;
  /** Feedback as markup (an icon); the button's markup is restored afterwards. */
  feedbackHtml?: string;
  /** true or a message for the live region. */
  announce?: boolean | string;
  useExecCommand?: boolean;
  onSuccess?: () => void;
  onFallback?: (text: string) => void;
  promptLabel?: string;
}

const active = new WeakMap<Element, { timer: ReturnType<typeof setTimeout>; original: string; html: boolean }>();

function feedback(button: Element, opts: CopyOptions): void {
  const durationMs = opts.durationMs && opts.durationMs > 0 ? opts.durationMs : 2500;
  const previous = active.get(button);
  if (previous) clearTimeout(previous.timer);
  const useHtml = typeof opts.feedbackHtml === 'string';
  const original = previous ? previous.original : useHtml ? button.innerHTML : button.textContent ?? '';
  const html = previous ? previous.html : useHtml;
  if (useHtml) button.innerHTML = opts.feedbackHtml!;
  else button.textContent = opts.feedbackText ?? t('dades.copied');
  const timer = setTimeout(() => {
    if (html) button.innerHTML = original;
    else button.textContent = original;
    active.delete(button);
  }, durationMs);
  active.set(button, { timer, original, html });
}

function execCopy(text: string): boolean {
  if (typeof document.execCommand !== 'function') return false;
  const area = document.createElement('textarea');
  area.value = text;
  area.setAttribute('readonly', '');
  area.style.position = 'fixed';
  area.style.opacity = '0';
  area.style.pointerEvents = 'none';
  document.body.appendChild(area);
  try {
    area.select();
    return document.execCommand('copy');
  } catch {
    return false;
  } finally {
    area.remove();
  }
}

export async function copyTextWithFeedback(value: unknown, button: Element | null = null, opts: CopyOptions = {}): Promise<boolean> {
  const text = String(value ?? '');
  let copied = false;
  if (navigator.clipboard?.writeText && window.isSecureContext !== false) {
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {
      copied = false;
    }
  }
  if (!copied && opts.useExecCommand !== false) copied = execCopy(text);
  if (copied) {
    if (button) feedback(button, opts);
    if (opts.announce) {
      announceStatus(typeof opts.announce === 'string' ? opts.announce : opts.feedbackText ?? t('dades.copied'), 'polite');
    }
    opts.onSuccess?.();
    return true;
  }
  if (opts.onFallback) opts.onFallback(text);
  else if (typeof window.prompt === 'function') window.prompt(opts.promptLabel || t('app.sharePrompt'), text);
  return false;
}
