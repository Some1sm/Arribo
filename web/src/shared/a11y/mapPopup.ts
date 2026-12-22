/** What the cards of the maps share: redrawing one that is open, and the buttons that open a line. */

export interface CardNotices {
  ghostNoticeOpen: boolean;
  sourceNoticeOpen: boolean;
}

/** Markup of a vehicle's card, every value in it escaped by src/map. */
export interface CardMarkup {
  html: (notices: CardNotices) => string;
}

const BUTTONS = ['data-toggle-ghost-notice', 'data-toggle-source-notice', 'data-open-line', 'data-open-rail-line', 'data-share-vehicle'];
const drawn = new WeakMap<HTMLElement, string>();

/** Draws a card in `root`, keeping its opened notices and the focus unless it is a `fresh` one. */
export function redrawCard(root: HTMLElement, card: CardMarkup, fresh = false): void {
  const isOpen = (kind: string) => !fresh && Boolean(root.querySelector(`.map-popup-${kind}-notice.is-open`));
  const html = card.html({ ghostNoticeOpen: isOpen('ghost'), sourceNoticeOpen: isOpen('source') });
  // The same again would only take the button from under a finger.
  if (!fresh && drawn.get(root) === html) return;
  drawn.set(root, html);
  const focused = root.contains(document.activeElement) ? document.activeElement : null;
  const button = focused && BUTTONS.find((name) => focused.hasAttribute(name));
  root.innerHTML = html;
  if (button) root.querySelector<HTMLElement>(`[${button}]`)?.focus({ preventScroll: true });
}

/** Opens the line of the pressed "open line" button; false when the click was on something else. */
export function openLineFrom(event: Event, open: { openLine: (id: string) => void; openRailLine: (ref: string) => void }): boolean {
  const target = event.target as Element | null;
  const rail = target?.closest<HTMLElement>('[data-open-rail-line]')?.dataset.openRailLine;
  const code = target?.closest<HTMLElement>('[data-open-line]')?.dataset.openLine?.trim().replace(/^L/i, '');
  if (rail) open.openRailLine(rail);
  else if (code) open.openLine(code);
  return Boolean(rail || code);
}
