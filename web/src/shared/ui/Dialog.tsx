/**
 * A modal dialog over ModalFocusManager: backdrop, focus trap, Escape, inert page, focus return.
 * The markup stays in the DOM while closed, as the CSS expects; `open` toggles the class.
 */
import type { JSX } from '@solidjs/web';
import { createEffect, createMemo, merge, omit } from 'solid-js';
import { ModalFocusManager, type FocusTarget } from '../a11y/modal';

export interface DialogProps extends Omit<JSX.HTMLAttributes<HTMLDivElement>, 'ref' | 'role'> {
  open: boolean;
  /** Escape, or a click on the backdrop: set `open` to false. */
  onClose: () => void;
  /** Backdrop class; default `modal-backdrop`. */
  class?: string;
  activeClass?: string;
  role?: 'dialog' | 'alertdialog';
  initialFocus?: FocusTarget;
  fallbackFocus?: FocusTarget;
  ref?: (backdrop: HTMLDivElement) => void;
  children?: JSX.Element;
}

export function Dialog(props: DialogProps) {
  const merged = merge({ class: 'modal-backdrop', role: 'dialog' as const }, props);
  const rest = omit(merged, 'open', 'onClose', 'activeClass', 'initialFocus', 'fallbackFocus', 'ref', 'children', 'onClick');
  let backdrop!: HTMLDivElement;

  // A memo: an effect re-runs when its source changes even if the value stays the same, and
  // closing to reopen would move the focus on every such change.
  const isOpen = createMemo(() => merged.open);

  createEffect(
    isOpen,
    (open) => {
      if (!open) return undefined;
      ModalFocusManager.open(backdrop, {
        activeClass: merged.activeClass,
        initialFocus: merged.initialFocus,
        fallbackFocus: merged.fallbackFocus,
        onClose: () => merged.onClose(),
      });
      return () => ModalFocusManager.close(backdrop, { activeClass: merged.activeClass });
    },
  );

  return (
    <div
      {...rest}
      aria-modal="true"
      ref={(el) => {
        backdrop = el;
        merged.ref?.(el);
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) merged.onClose();
      }}
    >
      {merged.children}
    </div>
  );
}
