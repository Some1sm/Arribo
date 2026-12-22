/** "Wide" map of the line view: the panels step aside. The layout code does the rest. */
import { createSignal } from 'solid-js';

let current = false;
const [value, setValue] = createSignal(false);

/** Reactive. */
export const explore = value;
export const exploreNow = () => current;

export function setExplore(on: boolean): void {
  current = on;
  setValue(on);
}

export const toggleExplore = (): void => { setExplore(!current); };
