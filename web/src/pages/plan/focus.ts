/** Moves the focus out of a part that is about to be hidden. */
import { getFocusable } from '../../shared/a11y/focusable';

export function containsFocus(container: Element | null | undefined): boolean {
  const active = document.activeElement;
  return Boolean(active && container?.contains(active));
}

function eligible(el: HTMLElement | null, container: Element): el is HTMLElement {
  if (!el || (el as HTMLButtonElement).disabled || el.hidden || !el.isConnected || !container.contains(el)) return false;
  if (el.getAttribute('aria-hidden') === 'true' || el.getAttribute('tabindex') === '-1') return false;
  const hidden = el.closest('[hidden], [inert]');
  if (hidden && container.contains(hidden)) return false;
  const style = getComputedStyle(el);
  return style.display !== 'none' && style.visibility !== 'hidden';
}

/** The first of `ids` inside `container` that can take the focus, else anything that can. */
export function focusWithin(container: Element | null | undefined, ids: readonly string[]): boolean {
  if (!container) return false;
  const target = ids.map((id) => document.getElementById(id)).find((el) => eligible(el, container)) ?? getFocusable(container)[0];
  target?.focus();
  return Boolean(target);
}
