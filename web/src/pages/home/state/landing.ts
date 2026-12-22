/**
 * The chip chosen on the landing page: 'all', 'mode:rail', 'op:fgc' or one line (its lineRef or
 * id). It narrows the list of lines, and the network map draws the same choice.
 *
 * Signals update after the current task: handlers and code outside the graph read
 * `landingFilterNow()`.
 */
import { createSignal } from 'solid-js';

let current = 'all';
const [value, setValue] = createSignal(current);

/** Reactive. */
export const landingFilter = value;
export const landingFilterNow = () => current;

export function setLandingFilter(next: string): void {
  current = next || 'all';
  setValue(current);
}
