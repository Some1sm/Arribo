/** A tooltip that opens on hover, focus or tap, stays while pointed at and closes with Escape. */
import { OverlayCoordinator } from './overlays';

/** Returns the cleanup. */
export function bindAccessibleTooltip(trigger: HTMLElement, tooltip: HTMLElement, overlayId?: string): () => void {
  trigger.removeAttribute('data-tooltip');
  let onTrigger = false;
  let onTooltip = false;
  let quietUntilLeave = false;
  const controller = new AbortController();
  const signal = controller.signal;
  const inside = (node: EventTarget | null) => node instanceof Node && (trigger.contains(node) || tooltip.contains(node));
  const close = () => {
    onTooltip = false;
    tooltip.hidden = true;
  };
  const open = () => {
    OverlayCoordinator.dismissAll(overlayId ?? null);
    tooltip.hidden = false;
  };
  const unregister = overlayId ? OverlayCoordinator.register(overlayId, { isOpen: () => !tooltip.hidden, close }) : null;

  trigger.addEventListener('mouseenter', () => {
    onTrigger = true;
    if (!quietUntilLeave) open();
  }, { signal });
  trigger.addEventListener('mouseleave', (e) => {
    onTrigger = false;
    if (inside(e.relatedTarget) || onTooltip) return;
    quietUntilLeave = false;
    if (document.activeElement !== trigger) close();
  }, { signal });
  trigger.addEventListener('focus', () => {
    quietUntilLeave = false;
    open();
  }, { signal });
  trigger.addEventListener('blur', (e) => {
    if (!inside(e.relatedTarget)) close();
  }, { signal });
  trigger.addEventListener('click', (e) => {
    e.stopPropagation();
    quietUntilLeave = false;
    open();
  }, { signal });
  tooltip.addEventListener('mouseenter', () => { onTooltip = true; }, { signal });
  tooltip.addEventListener('mouseleave', (e) => {
    onTooltip = false;
    if (inside(e.relatedTarget) || onTrigger) return;
    quietUntilLeave = false;
    if (document.activeElement !== trigger) close();
  }, { signal });
  tooltip.addEventListener('click', (e) => e.stopPropagation(), { signal });
  document.addEventListener('click', (e) => {
    if (!tooltip.hidden && !inside(e.target)) close();
  }, { signal });
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape' || tooltip.hidden || e.defaultPrevented) return;
    e.preventDefault();
    if (onTrigger) quietUntilLeave = true;
    close();
  }, { signal });

  return () => {
    controller.abort();
    unregister?.();
  };
}
