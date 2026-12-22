/** Phones: the handle of the bottom sheet, which sets how much map shows above it. */
import { isPhoneLine, MAP_WINDOW } from './metrics';

const STEP = 32;
const DRAG_PX = 4;

export function bindSheetDrag(handle: HTMLElement, card: HTMLElement, onResized: () => void): () => void {
  const body = () => document.body.style;
  const bounds = () => {
    const height = window.innerHeight || 800;
    const bar = document.querySelector('#view-active-line .direction-bar')?.getBoundingClientRect().bottom;
    const top = Math.max(56, Math.min(bar !== undefined && Number.isFinite(bar) ? bar + window.scrollY : 220, height * 0.55));
    return { min: 56, max: Math.max(136, Math.min(height - 110, Math.round(height - top - 110))) };
  };
  const current = () => {
    const set = parseFloat(body().getPropertyValue(MAP_WINDOW));
    if (Number.isFinite(set)) return set;
    const margin = parseFloat(getComputedStyle(card).marginTop);
    return Number.isFinite(margin) ? margin : 200;
  };
  const aria = (px = current()) => {
    const { min, max } = bounds();
    const value = Math.max(min, Math.min(max, Math.round(px)));
    handle.setAttribute('aria-valuemin', String(min));
    handle.setAttribute('aria-valuemax', String(max));
    handle.setAttribute('aria-valuenow', String(value));
    handle.setAttribute('aria-valuetext', `${value} px`);
    return value;
  };
  const put = (px: number) => body().setProperty(MAP_WINDOW, `${aria(px)}px`);
  const cycle = () => {
    const { min, max } = bounds();
    const now = current();
    put([min, Math.round((min + max) / 2), max].find((p) => p > now + 8) ?? min);
    onResized();
  };

  let down = false;
  let dragged = false;
  let swallowClick = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let startY = 0;
  let startHeight = 0;

  const onDown = (e: PointerEvent) => {
    if (!isPhoneLine() || (e.pointerType === 'mouse' && e.button !== 0)) return;
    down = true;
    dragged = false;
    startY = e.clientY;
    startHeight = current();
    handle.setPointerCapture?.(e.pointerId);
    if (e.pointerType === 'mouse') e.preventDefault();
  };
  const onMove = (e: PointerEvent) => {
    if (!down) return;
    const dy = e.clientY - startY;
    if (!dragged && Math.abs(dy) >= DRAG_PX) {
      dragged = true;
      card.classList.add('is-sheet-dragging');
    }
    if (dragged) put(startHeight + dy);
  };
  const onUp = (e: PointerEvent) => {
    if (!down) return;
    down = false;
    handle.releasePointerCapture?.(e.pointerId);
    card.classList.remove('is-sheet-dragging');
    if (!dragged) return;
    dragged = false;
    swallowClick = true;
    clearTimeout(timer);
    timer = setTimeout(() => { swallowClick = false; }, 0);
    onResized();
  };
  const onClick = () => {
    if (!isPhoneLine()) return;
    if (swallowClick) swallowClick = false;
    else cycle();
  };
  const onDouble = () => {
    if (!isPhoneLine()) return;
    body().removeProperty(MAP_WINDOW);
    aria();
    onResized();
  };
  const onKey = (e: KeyboardEvent) => {
    if (!isPhoneLine()) return;
    if (/^(Enter| |Spacebar)$/.test(e.key)) {
      e.preventDefault();
      cycle();
      return;
    }
    const { min, max } = bounds();
    const next = ({ ArrowDown: current() + STEP, ArrowUp: current() - STEP, Home: min, End: max } as Record<string, number>)[e.key];
    if (next === undefined) return;
    e.preventDefault();
    put(next);
    onResized();
  };
  const onResize = () => { if (isPhoneLine()) aria(); };

  handle.addEventListener('pointerdown', onDown);
  handle.addEventListener('pointermove', onMove);
  handle.addEventListener('pointerup', onUp);
  handle.addEventListener('pointercancel', onUp);
  handle.addEventListener('click', onClick);
  handle.addEventListener('dblclick', onDouble);
  handle.addEventListener('keydown', onKey);
  window.addEventListener('resize', onResize);
  aria();
  return () => {
    clearTimeout(timer);
    handle.removeEventListener('pointerdown', onDown);
    handle.removeEventListener('pointermove', onMove);
    handle.removeEventListener('pointerup', onUp);
    handle.removeEventListener('pointercancel', onUp);
    handle.removeEventListener('click', onClick);
    handle.removeEventListener('dblclick', onDouble);
    handle.removeEventListener('keydown', onKey);
    window.removeEventListener('resize', onResize);
  };
}
