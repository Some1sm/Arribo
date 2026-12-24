/**
 * What the server wrote into the page (app/pagehtml.go): the app is drawn over the HTML, so the
 * article is taken out first and put back where it belongs.
 */
export interface Served {
  article: HTMLElement;
  /** The card with the line's name, as the app draws it. */
  banner: HTMLElement | null;
  title: string;
}

let kept: Served | null = null;

export function keepServed(): void {
  const article = document.getElementById('facts');
  if (!article) return;
  const banner = document.querySelector<HTMLElement>('.facts-banner');
  article.remove();
  banner?.remove();
  kept = { article, banner, title: document.title };
}

export const served = (): Served | null => kept;
