/** The browser's text at 200%: the rules that keep the home and line pages whole. */
import { describe, it } from 'vitest';
import { bundled, declares, media } from './cssRules';

const css = bundled('base', 'index');
const big = media(css, '(max-width: 20em), (min-width: 960px) and (max-width: 60em)');
const phone = 'body.is-active-line-view.is-mobile-line-view';

describe('large text', () => {
  it('reads names whole where the text is large for the screen', () => {
    declares(big, '.landing-line-operator', 'white-space: normal');
    declares(big, '.landing-discovery-sheet .btn', 'white-space: normal');
    declares(big, '.dep-time-sub', 'white-space: normal');
    declares(big, '.target-select-wrapper', 'flex-wrap: wrap');
  });

  it('lets the line page wrap instead of cutting off', () => {
    declares(css, `${phone} .line-selector-title`, 'white-space: normal');
    declares(css, `${phone} .line-selector-card`, 'flex-flow: row wrap');
    declares(css, `${phone} .line-selector-current`, 'flex: 1 1 10rem', 'width: auto');
    declares(css, `${phone} .direction-toggle-group`, 'repeat(auto-fit, minmax(min(100%, 5.25rem), 1fr))');
    declares(css, `${phone} .mobile-sheet-tabs-inner`, 'repeat(auto-fit, minmax(min(100%, 5.5rem), 1fr))');
    declares(css, '.line-stat-details', 'flex-wrap: wrap');
    declares(css, '.departure-item', 'flex-wrap: wrap');
    declares(css, '.disruption-banner-content > #upstream-outage-banner-desc', 'display: block');
  });

  it('moves the home map controls with the card above them', () => {
    const narrow = media(css, '(max-width: 959px)');
    declares(narrow, 'body.is-landing-view .landing-hero-actions-row', 'repeat(auto-fit, minmax(min(100%, 8rem), 1fr))');
    declares(narrow, 'body.is-landing-view #network-map-container .leaflet-top.leaflet-left', 'margin-top: calc((1rem - 16px) * 13)');
  });
});
