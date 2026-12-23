/** A phone held sideways: the cards beside the map, and the map framed in what they leave. */
import { afterEach, describe, expect, it } from 'vitest';
import { fitOptions } from '../src/map/lineFit';
import { besideCards } from '../src/map/networkView';
import { SIDEWAYS } from '../src/shared/sideways';
import { bundled, declares, media } from './cssRules';

const real = window.matchMedia;
function sideways(): void {
  window.matchMedia = ((query: string) => ({ matches: query === SIDEWAYS })) as never;
  document.body.innerHTML = '<div class="app-main"></div>';
  document.querySelector<HTMLElement>('.app-main')!.getBoundingClientRect = () => ({ right: 360 }) as DOMRect;
}
afterEach(() => {
  window.matchMedia = real;
  document.body.className = '';
  document.body.innerHTML = '';
});

describe('a phone held sideways', () => {
  it('frames the line and the network beside the column of cards', () => {
    sideways();
    document.body.className = 'is-active-line-view is-mobile-line-view';
    expect(fitOptions({ x: 844, y: 334 }).paddingTopLeft).toEqual([384, 48]);
    document.body.className = 'is-landing-view';
    expect(besideCards()?.paddingTopLeft).toEqual([376, 48]);
    document.body.className = 'is-landing-view is-map-explore';
    expect(besideCards()).toBeNull();
  });

  it('is laid out by the same query as the script asks', () => {
    const css = bundled('index');
    const line = media(css, SIDEWAYS);
    declares(line, 'body.is-active-line-view.is-mobile-line-view:not(.is-line-map-explore) .app-main', 'width: var(--side-column)');
    const home = media(css, '(orientation: landscape) and (max-height: 500px) and (max-width: 959px)');
    declares(home, 'body.is-landing-view:not(.is-map-explore) .app-main', 'width: var(--side-column)');
  });
});
