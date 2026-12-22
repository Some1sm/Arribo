/** What the landing page shows: the network or operator tab picked above the map. */
import { createSignal } from 'solid-js';

const [filter, setFilter] = createSignal('all');

/** 'all', a town line ("L3"), 'bus', 'rail' or an operator id. Reactive. */
export const landingFilter = filter;
export const setLandingFilter = (value: string): void => { setFilter(value || 'all'); };
