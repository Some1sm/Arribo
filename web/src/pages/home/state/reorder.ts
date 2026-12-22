/** "Order" mode of the line view: each card shows its move buttons. */
import { createSignal } from 'solid-js';

let current = false;
const [value, setValue] = createSignal(false);

/** Reactive. */
export const reordering = value;
export const reorderingNow = () => current;

function set(on: boolean): void {
  current = on;
  setValue(on);
}

export const toggleReorder = (): void => { set(!current); };
export const stopReordering = (): void => { set(false); };
