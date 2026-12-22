/**
 * "Wide" mode of the line map: the panels step aside. The map card's button toggles it; what it
 * does to the page (classes on body, inert panels, Escape) is the line panel's job.
 */
import { createSignal } from 'solid-js';

const [value, setValue] = createSignal(false);
/** Reactive. */
export const explore = value;
export const toggleExplore = (): void => { setValue((on) => !on); };
export const closeExplore = (): void => { setValue(false); };
