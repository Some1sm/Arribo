/**
 * The "reorder the cards" mode of the line view on small screens. The settings menu turns it
 * on (chrome/HomeHeader); the line view draws the controls and turns it off.
 */
import { createSignal } from 'solid-js';

let current = false;
const [value, setValue] = createSignal(false);

/** Reactive. */
export const reordering = value;
export const reorderingNow = () => current;

export function toggleReorder(): void {
  current = !current;
  setValue(current);
}

export function stopReordering(): void {
  if (!current) return;
  current = false;
  setValue(false);
}
