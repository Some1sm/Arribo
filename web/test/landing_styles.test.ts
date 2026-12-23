/** Layout rules of the home and plan pages that broke before without anyone noticing. */
import { describe, expect, it } from 'vitest';
import { bundled, declarations, declares, media } from './cssRules';

const css = bundled('base', 'index');
const plan = bundled('base', 'plan');
const zIndex = (scope: string, selector: string) => Number(/z-index:\s*(\d+)/.exec(declarations(scope, selector))?.[1]);

describe('phone widths', () => {
  const phone = media(css, '(max-width: 768px)');

  it('shows the header links as icon circles with their labels hidden', () => {
    declares(phone, '.btn-header-nav', 'width: var(--target-size-min)');
    declares(phone, '.btn-header-nav span:not(.nav-icon)', 'display: none');
    declares(css, '.btn-header-nav', 'text-decoration: none');
  });

  it('keeps the hero glow and badge inside the card', () => {
    declares(css, '.landing-hero-card::before', 'background: radial-gradient(closest-side,');
    declares(media(css, '(max-width: 640px)'), '.landing-hero-badge', 'white-space: normal');
  });

  it('reflows at 320px', () => {
    for (const root of ['html', 'body']) {
      declares(css, root, 'overflow-x: clip');
      expect(declarations(css, root)).not.toMatch(/overflow-x:\s*hidden/);
    }
    for (const [selector, track] of [['.landing-lines-grid', '280px'],
      ['.landing-favorites-grid, .landing-nearby-grid', '280px'], ['.sources-grid', '340px']] as const) {
      expect(declarations(css, selector), selector).toContain(`minmax(min(100%, ${track}), 1fr)`);
    }
    declares(css, '.map-bus-counter-tag', 'min-height: 32px', 'height: auto', 'max-width: 100%', 'white-space: normal');
    expect(declarations(css, '.map-bus-counter-tag')).not.toContain('max-height: 32px');
  });

  it('keeps the stop dialog inside the screen: its buttons fit their names, the counter in the middle', () => {
    declares(css, '.stop-modal', 'overflow-y: auto', 'overflow-x: hidden');
    declares(css, '.stop-modal-nav-bar', 'flex-shrink: 0', 'grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr)');
    declares(css, '.modal-hub-connections, .modal-actions-footer-bar', 'flex-shrink: 0');
    declares(css, '.stop-modal-nav-right', 'min-width: 0', 'justify-content: flex-end');
    declares(css, '.btn-stop-nav', 'justify-self: start', 'min-width: 0', 'max-width: 100%');
    declares(css, '.btn-stop-nav svg', 'flex-shrink: 0');
    declares(css, '.stop-modal-arrivals-wrap', 'display: flex', 'flex-direction: column', 'flex: 1 1 auto', 'min-height: 0');
    declares(css, '.stop-modal-departures-list', 'flex: 1 1 auto', 'min-height: 120px', 'max-height: 280px', 'overflow-y: auto');
    const narrow = media(css, '(max-width: 640px)');
    declares(narrow, '.btn-stop-nav', 'min-height: 32px', 'box-sizing: border-box');
    declares(narrow, '.stop-nav-label', 'min-width: 0', 'text-overflow: ellipsis');
  });

  it('stacks the timetable day buttons on very narrow screens', () => {
    declares(media(css, '(max-width: 480px)'), '.sched-seg-btn',
      'flex-direction: column', 'white-space: normal', 'text-align: center', 'min-height: 36px');
    expect(css).not.toMatch(/\.cookie-banner\b/);
  });

  it('keeps the plan map overlays clear of each other', () => {
    const small = media(plan, '(max-width: 768px)');
    declares(small, '.plan-map-view .plan-map-pick-banner', 'right: 10px', 'max-width: calc(100% - 64px)', 'z-index: 1050');
    declares(plan, '.plan-map-pick-cancel', 'min-height: var(--target-size-min)', 'min-width: var(--target-size-min)');
    declares(small, '#plan-map.is-map-picking .user-location-badge', 'display: none !important');
    declares(small, '.btn-floating-routes', 'bottom: 44px', 'background: var(--action)', 'color: var(--on-action)');
    declares(small, '.planner-dropdown.is-mobile-overlay', 'position: fixed');
    declares(plan, '.custom-itinerary-marker', 'width: 0 !important', 'height: 0 !important');
  });

  it('keeps a planner suggestion inside its row: the lines under the name, never over it', () => {
    declares(plan, '.planner-dropdown-item', 'gap: 0.75rem');
    declares(plan, '.planner-item-main', 'flex: 1 1 auto', 'min-width: 0', 'overflow-wrap: anywhere');
    declares(plan, '.planner-item-zone', '-webkit-line-clamp: 2', 'overflow: hidden');
  });

  it('lays the map out under the header with the lines in one column', () => {
    const narrow = media(css, '(max-width: 959px)');
    declares(narrow, 'body.is-landing-view #network-map-container', 'position: fixed');
    const zoomTop = /top:\s*(\d+)px/.exec(declarations(narrow, 'body.is-landing-view #network-map-container .leaflet-top.leaflet-left'));
    expect(Number(zoomTop?.[1])).toBeGreaterThanOrEqual(280);
    expect(narrow).toMatch(/\.landing-map-window\s*\{[^}]*height:\s*clamp\([^;]*calc\(100dvh - (4[5-9]\d|[5-9]\d\d)px\)/);
    expect(narrow).toMatch(/\.landing-lines-grid\s*\{[^}]*grid-template-columns:\s*(1fr|minmax\(0, 1fr\))/);
    declares(css, '.landing-line-operator', 'display: block', 'overflow: hidden', 'text-overflow: ellipsis');
    declares(narrow, 'body.is-landing-view .app-footer', 'margin: 0 0.5rem 1rem');
  });

  it('lays the zoom buttons side by side on a phone held sideways', () => {
    const sideways = media(css, '(max-height: 500px) and (max-width: 959px)');
    const map = 'body.is-landing-view:not(.is-map-explore) #network-map-container';
    const top = /top:\s*(\d+)px/.exec(declarations(sideways, `${map} .leaflet-top.leaflet-left`));
    expect(Number(top?.[1])).toBeGreaterThanOrEqual(252);
    declares(sideways, `${map} .leaflet-control-zoom`, 'display: flex', 'margin-top: 0');
    declares(sideways, `${map} .leaflet-control-zoom-in`, 'border-bottom: none', 'border-right: 1px solid var(--map-ctrl-border)');
    expect(sideways).not.toContain('.leaflet-bottom.leaflet-right');
  });

  it('credits CARTO and OpenStreetMap in the gap over the map, or on the map when it is beside the cards', () => {
    const narrow = media(css, '(max-width: 959px)');
    declares(narrow, 'body.is-landing-view:not(.is-map-explore, .is-map-collapsed) .landing-map-credit', 'display: block', 'z-index: 2', 'pointer-events: auto');
    declares(narrow, 'body.is-landing-view .landing-map-credit a', 'line-height: 24px');
    declares(media(css, '(max-width: 959px) and (orientation: portrait), (max-width: 959px) and (min-height: 501px)'),
      'body.is-landing-view:not(.is-map-explore) #network-map-container .leaflet-bottom.leaflet-right', 'display: none');
    expect(narrow).not.toContain('text-overflow: ellipsis; white-space: nowrap');
  });

  it('lifts the open search suggestions above the map controls, under the header', () => {
    const z = zIndex(css, 'body.is-landing-view .landing-hero-card:has(.landing-search-results-dropdown.active)');
    expect(z).toBeGreaterThan(520);
    expect(z).toBeLessThan(1000);
  });
});

describe('desktop home page', () => {
  const desktop = media(css, '(min-width: 960px)');
  const landing = 'body.is-landing-view';
  const explore = 'body.is-landing-view.is-map-explore';

  it('draws the map behind the cards, without stacking contexts around it', () => {
    declares(desktop, `${landing} .app-main`, 'pointer-events: none');
    declares(desktop, `${landing} #landing-network-map-section`, 'position: static', 'pointer-events: none');
    declares(desktop, `${landing} .landing-network-map-section .network-map-frame`, 'position: static', 'pointer-events: none');
    for (const selector of [`${landing} .app-main`, `${landing} #landing-network-map-section`, `${landing} .landing-network-map-section .network-map-frame`]) {
      expect(declarations(desktop, selector), selector).not.toContain('z-index');
    }
    declares(desktop, `${landing} #network-map-container`, 'position: fixed', 'top: var(--header-height', 'z-index: 1', 'pointer-events: auto');
  });

  it('stacks the map controls under the cards, and above them while exploring', () => {
    for (const selector of [`${landing} .landing-network-map-section .landing-group-header`, `${landing} .network-map-fullscreen-btn`]) {
      expect(zIndex(desktop, selector), selector).toBeGreaterThan(1);
      expect(zIndex(desktop, selector), selector).toBeLessThan(15);
    }
    declares(desktop, `${landing} .network-map-fullscreen-btn`, 'pointer-events: auto');
    expect(zIndex(desktop, `${explore} .landing-network-map-section :is(.landing-group-header, .network-map-fullscreen-btn)`)).toBe(520);
    const margin = /margin:\s*([\d.]+)rem auto 0/.exec(declarations(desktop, `${landing} .landing-hero-card`));
    expect(Number(margin?.[1])).toBeGreaterThanOrEqual(2.5);
  });

  it('shows the legend only while exploring', () => {
    declares(desktop, `${landing} .network-map-legend`, 'opacity: 0', 'visibility: hidden', 'pointer-events: none', 'transform: translateY(10px)');
    declares(desktop, `${explore} .network-map-legend`, 'opacity: 1', 'visibility: visible', 'pointer-events: auto', 'transform: translateY(0');
    expect(declarations(desktop, `${landing} .network-map-legend`)).toMatch(/visibility 0s linear 200ms/);
    expect(declarations(desktop, `${explore} .network-map-legend`)).toMatch(/visibility 0s linear 0s/);
    expect(desktop.indexOf(`${explore} .network-map-legend`)).toBeGreaterThan(desktop.indexOf(`${landing} .network-map-legend`));
  });

  it('takes the cards out of sight while exploring, after they have faded', () => {
    for (const card of ['.landing-hero-card', '.landing-discovery-sheet', '.app-footer']) {
      expect(declarations(css, `${landing} ${card}`), card).toMatch(/visibility 0s linear 0s/);
    }
    for (const selector of [`${explore} .landing-hero-card`, `${explore} .landing-discovery-sheet, ${explore} .app-footer`]) {
      declares(desktop, selector, 'opacity: 0', 'visibility: hidden', 'pointer-events: none');
      expect(declarations(desktop, selector), selector).toMatch(/visibility 0s linear 200ms/);
    }
  });

  it('offers the map again only while it is folded away', () => {
    expect(css).toMatch(/\.landing-sheet-expand-map-btn[^{}]*\{[^}]*display:\s*none/);
    declares(css, 'body.is-landing-view.is-map-collapsed .landing-sheet-expand-map-btn', 'min-height: max(32px, var(--target-size-min))');
    declares(css, 'body.is-landing-view.is-map-collapsed .landing-sheet-expand-map-btn:focus-visible', 'outline: 2px solid var(--focus-ring)');
  });
});

describe('shared pieces', () => {
  it('swaps the fleet badge for the pill on phones only', () => {
    declares(css, '.network-map-fleet-pill', 'display: none');
    const narrow = media(css, '(max-width: 959px)');
    expect(narrow).toMatch(/#network-map-fleet-badge[^{}]*\{[^}]*display:\s*none/);
    const pill = 'body.is-landing-view .network-map-fleet-pill';
    declares(narrow, pill, 'display: inline-flex');
    declares(narrow, `${pill} .network-map-fleet-full`, 'display: none');
    declares(narrow, `${pill}.is-expanded .network-map-fleet-full`, 'display: inline');
    declares(narrow, `${pill}.is-expanded .network-map-fleet-compact`, 'display: none');
  });

  it('hides an operator pill that does not fit and keeps chips on one line', () => {
    declares(css, '.landing-op-row .pill.is-clipped', 'visibility: hidden');
    declares(css, '.chip', 'white-space: nowrap');
  });

  it('keeps focus targets clear of the sticky header', () => {
    declares(css, ':root', '--header-height: 56px', '--sticky-offset-top: 72px');
    declares(css, 'html', 'scroll-padding-top: var(--sticky-offset-top)');
    expect(media(css, '(max-width: 768px)')).toMatch(/--header-height:\s*136px;[\s\S]*?--sticky-offset-top:\s*152px/);
    expect(declarations(plan, '.plan-results-area')).toContain('scroll-padding-top');
  });
});
