/** A phone held sideways, where the cards stand beside the map: see styles/screens/sideways.css. */
export const SIDEWAYS = '(orientation: landscape) and (max-height: 500px) and (max-width: 1080px)';
export const isSideways = (): boolean => Boolean(globalThis.matchMedia?.(SIDEWAYS).matches);
/** The right edge of the column of cards, in the page's pixels. */
export const sideColumnRight = (): number => Math.round(document.querySelector('.app-main')?.getBoundingClientRect().right ?? 0);
