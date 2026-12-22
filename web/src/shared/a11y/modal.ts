/**
 * Stack of modal dialogs: focus moves in, Tab stays in, Escape closes the top one, the rest
 * of the page is inert, and the focus returns to the trigger. Solid code uses <Dialog>.
 */
import { MODAL_INERT_EXEMPT_ATTR } from './announce';
import { getFocusable, isUsableFocusTarget, isVisibleFocusable } from './focusable';
import { OverlayCoordinator } from './overlays';

export type FocusTarget = HTMLElement | string | (() => HTMLElement | null | undefined) | null | undefined;

export interface ModalOptions {
  initialFocus?: FocusTarget;
  onClose?: (() => void) | undefined;
  fallbackFocus?: FocusTarget;
  trigger?: HTMLElement | null | undefined;
  /** Class that shows the backdrop; default `active`. */
  activeClass?: string | undefined;
}

interface Entry {
  backdrop: HTMLElement;
  trigger: HTMLElement | null;
  initialFocus: FocusTarget;
  onClose: (() => void) | null;
  fallbackFocus: FocusTarget;
  activeClass: string;
  seq: number;
}

const NOT_CONTENT = new Set(['SCRIPT', 'STYLE', 'LINK', 'NOSCRIPT', 'TEMPLATE']);
const stack: Entry[] = [];
const savedInert = new Map<HTMLElement, boolean>();
let listening = false;
let openSeq = 0;

const top = () => stack[stack.length - 1];

function resolve(target: FocusTarget, container: Element | null): HTMLElement | null {
  if (!target) return null;
  if (typeof target === 'function') {
    try { return target() || null; } catch { return null; }
  }
  if (typeof target === 'string') {
    return container?.querySelector<HTMLElement>(target) || document.querySelector<HTMLElement>(target);
  }
  return target;
}

function syncInert(): void {
  const current = top();
  if (!current) {
    for (const [el, previous] of savedInert) el.inert = previous;
    savedInert.clear();
    return;
  }
  let keep: Element = current.backdrop;
  while (keep.parentElement && keep.parentElement !== document.body) keep = keep.parentElement;
  for (const child of [...document.body.children] as HTMLElement[]) {
    if (NOT_CONTENT.has(child.tagName)) continue;
    if (child.getAttribute(MODAL_INERT_EXEMPT_ATTR) === 'true') continue;
    if (!savedInert.has(child)) savedInert.set(child, Boolean(child.inert));
    child.inert = child !== keep;
  }
}

function focusBackdrop(backdrop: HTMLElement): void {
  if (!backdrop.hasAttribute('tabindex')) backdrop.setAttribute('tabindex', '-1');
  backdrop.focus();
}

/** `settled` false: the wanted element is not visible yet (an opening transition). */
function focusInside(entry: Entry): boolean {
  const { backdrop, initialFocus } = entry;
  const wanted = resolve(initialFocus, backdrop);
  if (wanted && backdrop.contains(wanted)) {
    if (isVisibleFocusable(wanted, backdrop)) {
      wanted.focus();
      return true;
    }
    if (!(wanted as HTMLButtonElement).disabled && !wanted.hidden) {
      const style = getComputedStyle(wanted);
      if (style.display !== 'none' && style.visibility === 'hidden') return false;
    }
  }
  const first = getFocusable(backdrop)[0];
  if (first) first.focus();
  else focusBackdrop(backdrop);
  return true;
}

function onKeyDown(e: KeyboardEvent): void {
  const current = top();
  if (!current) return;
  if (e.key === 'Escape') {
    if (e.defaultPrevented) return;
    const target = e.target as Element | null;
    if (target?.getAttribute?.('role') === 'combobox' && target.getAttribute('aria-expanded') === 'true') return;
    e.preventDefault();
    e.stopPropagation();
    if (current.onClose) current.onClose();
    else ModalFocusManager.close(current.backdrop);
    return;
  }
  if (e.key !== 'Tab') return;
  const focusables = getFocusable(current.backdrop);
  const first = focusables[0];
  const last = focusables[focusables.length - 1];
  if (!first || !last) {
    e.preventDefault();
    focusBackdrop(current.backdrop);
    return;
  }
  const active = document.activeElement;
  if (!current.backdrop.contains(active)) {
    e.preventDefault();
    (e.shiftKey ? last : first).focus();
  } else if (e.shiftKey && active === first) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && active === last) {
    e.preventDefault();
    first.focus();
  }
}

function syncKeydown(): void {
  if (stack.length > 0 && !listening) {
    document.addEventListener('keydown', onKeyDown, true);
    listening = true;
  } else if (stack.length === 0 && listening) {
    document.removeEventListener('keydown', onKeyDown, true);
    listening = false;
  }
}

function scheduleFocus(backdrop: HTMLElement, seq: number): void {
  let attempts = 0;
  const attempt = () => {
    const current = top();
    if (!current || current.backdrop !== backdrop || current.seq !== seq) return;
    if (focusInside(current) && backdrop.contains(document.activeElement)) return;
    if (attempts++ < 6) {
      requestAnimationFrame(attempt);
      return;
    }
    const first = getFocusable(backdrop)[0];
    if (first) first.focus();
    else focusBackdrop(backdrop);
  };
  requestAnimationFrame(attempt);
}

export const ModalFocusManager = {
  open(backdrop: HTMLElement | null | undefined, options: ModalOptions = {}): void {
    if (!backdrop) return;
    OverlayCoordinator.dismissAll();
    const activeClass = options.activeClass || 'active';
    const index = stack.findIndex((e) => e.backdrop === backdrop);
    const seq = ++openSeq;
    let entry: Entry;
    if (index !== -1) {
      entry = stack.splice(index, 1)[0]!;
      if (options.initialFocus !== undefined) entry.initialFocus = options.initialFocus;
      if (options.onClose !== undefined) entry.onClose = options.onClose;
      if (options.fallbackFocus !== undefined) entry.fallbackFocus = options.fallbackFocus;
      entry.activeClass = activeClass;
      entry.seq = seq;
    } else {
      const focused = document.activeElement as HTMLElement | null;
      const trigger = options.trigger
        || (focused && focused !== document.body && focused !== document.documentElement ? focused : null);
      entry = {
        backdrop,
        trigger,
        initialFocus: options.initialFocus ?? null,
        onClose: options.onClose ?? null,
        fallbackFocus: options.fallbackFocus ?? null,
        activeClass,
        seq,
      };
    }
    stack.push(entry);
    backdrop.classList.add(activeClass);
    syncInert();
    syncKeydown();
    const alreadyInside = index !== -1 && backdrop.contains(document.activeElement);
    if (!alreadyInside || options.initialFocus) scheduleFocus(backdrop, seq);
  },

  close(
    backdrop: HTMLElement | null | undefined,
    options: { activeClass?: string; restoreFocus?: boolean; fallbackFocus?: FocusTarget } = {},
  ): void {
    if (!backdrop) return;
    const index = stack.findIndex((e) => e.backdrop === backdrop);
    if (index === -1) {
      backdrop.classList.remove(options.activeClass || 'active');
      return;
    }
    const wasTop = index === stack.length - 1;
    const entry = stack.splice(index, 1)[0]!;
    backdrop.classList.remove(entry.activeClass);
    syncInert();
    syncKeydown();
    if (!wasTop || options.restoreFocus === false) return;
    const next = top();
    if (next) {
      if (entry.trigger?.isConnected && next.backdrop.contains(entry.trigger)) entry.trigger.focus();
      else focusInside(next);
      return;
    }
    if (entry.trigger?.isConnected) {
      entry.trigger.focus();
      return;
    }
    const fallback = resolve(options.fallbackFocus || entry.fallbackFocus, null);
    if (fallback?.isConnected) fallback.focus();
  },

  isOpen(backdrop?: HTMLElement): boolean {
    return backdrop ? stack.some((e) => e.backdrop === backdrop) : stack.length > 0;
  },

  getTop(): HTMLElement | null {
    return top()?.backdrop ?? null;
  },

  getFocusable,

  /** Runs a DOM change that may remove the focused element, then puts the focus somewhere sensible. */
  preserveFocus<R>(
    container: Element | Array<Element | null | undefined> | null | undefined,
    mutate: () => R,
    fallbackTarget?: FocusTarget,
  ): R {
    const containers = (Array.isArray(container) ? container : [container]).filter((c): c is Element => Boolean(c));
    const primary = containers[0] ?? null;
    const before = document.activeElement;
    const inContainers = (el: Element | null) => Boolean(el) && containers.some((c) => c.contains(el));
    const had = before !== document.body && before !== document.documentElement && inContainers(before);
    const result = mutate();
    if (!had) return result;
    const after = document.activeElement;
    const lost = !after
      || after === document.body
      || after === document.documentElement
      || !isUsableFocusTarget(after, null)
      || (after === before && !inContainers(after));
    if (!lost) return result;
    const modal = top()?.backdrop ?? null;
    const wanted = resolve(fallbackTarget, primary ?? modal);
    if (isUsableFocusTarget(wanted, modal)) {
      wanted.focus();
    } else if (modal) {
      const first = getFocusable(modal).find((el) => isUsableFocusTarget(el, modal));
      if (first) first.focus();
      else focusBackdrop(modal);
    } else if (primary) {
      getFocusable(primary).find((el) => isUsableFocusTarget(el, primary))?.focus();
    }
    return result;
  },
};
