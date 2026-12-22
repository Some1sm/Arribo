/** The two live regions of the page: announce a status or an alert to screen readers. */

export type Priority = 'polite' | 'assertive';

/** An element with this attribute stays reachable while a modal makes the rest inert. */
export const MODAL_INERT_EXEMPT_ATTR = 'data-modal-inert-exempt';

const IDS: Record<Priority, string> = { polite: 'arribo-live-polite', assertive: 'arribo-live-assertive' };
const pending: Partial<Record<Priority, number>> = {};

function region(mode: Priority): HTMLElement {
  let el = document.getElementById(IDS[mode]);
  if (!el) {
    el = document.createElement('div');
    el.id = IDS[mode];
    el.className = 'sr-only';
    el.setAttribute('role', mode === 'assertive' ? 'alert' : 'status');
    el.setAttribute('aria-live', mode);
    el.setAttribute('aria-atomic', 'true');
    el.setAttribute(MODAL_INERT_EXEMPT_ATTR, 'true');
    document.body.appendChild(el);
  }
  return el;
}

/** Call once at page start: a region must exist before its first message. */
export function mountLiveRegions(): void {
  region('polite');
  region('assertive');
}

export function announceStatus(message: unknown, priority: Priority = 'polite'): void {
  const text = String(message ?? '').trim();
  if (!text) return;
  const mode: Priority = priority === 'assertive' ? 'assertive' : 'polite';
  const el = region(mode);
  const frame = pending[mode];
  if (frame !== undefined) cancelAnimationFrame(frame);
  // Clear now and write on the next frame, so the same message is read again.
  el.textContent = '';
  pending[mode] = requestAnimationFrame(() => {
    delete pending[mode];
    el.textContent = text;
  });
}
