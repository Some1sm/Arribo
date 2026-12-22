/** Which elements can take the focus right now. */

const SELECTOR = [
  'a[href]', 'area[href]', 'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])', 'select:not([disabled])',
  'textarea:not([disabled])', 'iframe', 'object', 'embed',
  '[contenteditable]:not([contenteditable="false"])', '[tabindex]:not([tabindex="-1"])',
].join(',');

export function isVisibleFocusable(el: HTMLElement, root: Element | null): boolean {
  if (!el || (el as HTMLButtonElement).disabled || el.hidden) return false;
  if (el.getAttribute('aria-hidden') === 'true' || el.getAttribute('tabindex') === '-1') return false;
  const hidden = el.closest('[hidden], [inert]');
  if (hidden && (!root || root.contains(hidden))) return false;
  const style = getComputedStyle(el);
  if (style.display === 'none' || style.visibility === 'hidden') return false;
  return el.getClientRects().length !== 0;
}

export function getFocusable(container: Element | null | undefined): HTMLElement[] {
  if (!container) return [];
  return [...container.querySelectorAll<HTMLElement>(SELECTOR)].filter((el) => isVisibleFocusable(el, container));
}

/** Visible and in no hidden or inert subtree anywhere up to the document. */
export function isUsableFocusTarget(el: Element | null | undefined, root: Element | null): el is HTMLElement {
  if (!el || !el.isConnected || typeof (el as HTMLElement).focus !== 'function') return false;
  if (!isVisibleFocusable(el as HTMLElement, root)) return false;
  for (let cur: Element | null = el; cur; cur = cur.parentElement) {
    if ((cur as HTMLElement).hidden || (cur as HTMLElement).inert || cur.getAttribute('aria-hidden') === 'true') return false;
    const style = getComputedStyle(cur);
    if (style.display === 'none' || style.visibility === 'hidden') return false;
  }
  return true;
}
