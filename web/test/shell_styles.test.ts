/** Style rules every page relies on: nerd mode, the settings menu, motion, focus rings, map markers. */
import { describe, expect, it } from 'vitest';
import { bundled, declarations, declares, media } from './cssRules';

const css = bundled('base', 'index');
const plan = bundled('base', 'plan');
const reducedRoot = ':root[data-motion="reduced"]';

it('keeps every hidden element off the screen, whatever its class', () => {
  for (const page of ['index', 'plan', 'dades']) declares(bundled('base', page), '[hidden]', 'display: none !important');
});

describe('settings', () => {
  it('hides the extra detail unless nerd mode is on', () => {
    declares(css, ':root:not([data-nerd-mode="on"]) .nerd-only', 'display: none !important');
  });

  it('scrolls the settings menu inside a short screen', () => {
    declares(css, '.header-settings-menu', 'max-height: calc(100vh - var(--header-height, 56px) - 1rem)',
      'max-height: calc(100dvh - var(--header-height, 56px) - 1rem)', 'overflow-x: hidden', 'overflow-y: auto', 'overscroll-behavior: contain');
    expect(declarations(css, '.header-settings-menu')).not.toMatch(/(?<![\w-])overflow:\s*hidden/);
    for (const part of ['.header-settings-head', '.header-settings-row', '.header-settings-links']) declares(css, part, 'flex-shrink: 0');
    const short = media(css, '(max-height: 500px)');
    for (const part of ['.header-settings-head', '.header-settings-row', '.header-settings-links']) expect(short).toContain(part);
  });
});

describe('reduced motion', () => {
  const query = media(css, '(prefers-reduced-motion: reduce)');
  const still = /animation:\s*none\s*!important[^}]*transition:\s*none\s*!important/;

  it('stops all motion, by the system setting and by the page setting', () => {
    expect(css.split('@media (prefers-reduced-motion: reduce)')).toHaveLength(2);
    declares(query, 'html', 'scroll-behavior: auto !important');
    expect(declarations(query, '*, *::before, *::after')).toMatch(still);
    expect(query).toMatch(/::view-transition-group\(\*\)[\s\S]*animation:\s*none\s*!important/);
    declares(css, reducedRoot, 'scroll-behavior: auto !important');
    expect(declarations(css, `${reducedRoot} *, ${reducedRoot} *::before, ${reducedRoot} *::after`)).toMatch(still);
  });

  it('gives spinners and alarms a still cue and keeps the live marks', () => {
    for (const selector of ['.btn-direction.loading::after', '.loading-spinner-inline', '.eta-loading-box',
      '.btn-proximity-alarm.active', '.alarm-alert-card']) {
      expect(query, selector).toContain(selector);
      expect(css, selector).toContain(`${reducedRoot} ${selector}`);
    }
    for (const mark of ['beacon-pulse-dot', 'chip-live']) expect(query).not.toMatch(new RegExp(`\\.${mark}\\s*\\{[^}]*display:\\s*none`));
  });

  it.each([
    ['.beacon-pulse-ring', 'ping'], ['.live-dot', 'pulse-dot'], ['.stat-pulse-dot', 'statDotPulse'],
    ['.telemetry-live-radar', 'radar-blip'], ['.status-pulse-dot', 'pulse-dot'],
    ['.live-bus-marker-wrap.selected .live-bus-pin', 'selected-bus-pulse'], ['.bus-selection-ring', 'rotate-selection-ring'],
    ['.live-bus-marker-wrap.ghost-bus .bus-status-dot.ghost', 'ghost-dot-pulse'], ['.user-location-pulse', 'user-location-pulse-anim'],
    ['.itinerary-node-badge', 'pulse-node'], ['.schematic-bus-pulse-dot', 'busPulse'], ['.schematic-bus-chip.spotlight-active', 'busSpotlightPulse'],
  ])('ends the pulse of %s within five seconds', (selector, keyframes) => {
    const sheet = declarations(css, selector).includes('animation:') ? css : plan;
    const animation = /animation:\s*([^;]+);/.exec(declarations(sheet, selector))?.[1] ?? '';
    expect(animation).toContain(keyframes);
    expect(animation).not.toMatch(/\binfinite\b/);
    const time = /([\d.]+)(m?s)\b/.exec(animation)!;
    const count = /(?<![\w.-])(\d+)(?![\w.%-])/.exec(animation.replace(/cubic-bezier\([^)]*\)/g, '').replace(/[\d.]+m?s\b/g, ''))?.[1] ?? '1';
    expect(Number(time[1]) / (time[2] === 'ms' ? 1000 : 1) * Number(count)).toBeLessThanOrEqual(5);
  });
});

describe('focus rings', () => {
  it('has one for every card and row that is a button', () => {
    for (const selector of ['button.line-selector-current', 'button.line-grid-card', 'button.landing-stop-card',
      '.landing-line-card-main', '.landing-fav-card-main', '.landing-nearby-card-main', '.schematic-station-btn',
      '.schematic-bus-chip-main', '.stop-row-main', '.departures-list', '.user-location-badge-retry',
      '.user-location-badge-close', '.modal-hub-toggle', '.modal-hub-pill']) {
      expect(css, selector).toContain(`${selector}:focus-visible`);
    }
    for (const selector of ['.map-resize-bar', '.map-resize-step-btn']) {
      declares(css, `${selector}:focus-visible`, 'outline: 2px solid var(--focus-ring)');
    }
  });

  it('has one for the trip markers on the plan map', () => {
    expect(plan).toMatch(/itinerary[\w-]*marker[^{]*:focus-visible[^{]*\{[^}]*var\(--focus-ring\)/);
  });
});

describe('map and stop list pieces', () => {
  it('keeps the dot sizes of the stop markers', () => {
    for (const [kind, size] of [['', '14px'], ['.target', '22px'], ['.cancelled', '20px'], ['.secondary', '12px']]) {
      declares(css, `.stop-marker-dot${kind}`, `width: ${size}`);
    }
  });

  it('cuts a long stop name in a trip marker and never the live time', () => {
    declares(plan, '.itinerary-node-badge .node-name-text', 'min-width: 0', 'overflow: hidden', 'text-overflow: ellipsis', 'white-space: nowrap');
    declares(plan, '.itinerary-node-rt', 'flex-shrink: 0', 'white-space: nowrap');
    const width = (selector: string) => Number(/max-width:\s*(\d+)px/.exec(declarations(plan, selector))?.[1]);
    expect(width('.itinerary-node-badge .node-name--row')).toBeGreaterThan(140);
    expect(width('.itinerary-node-badge.is-compact .node-name--row')).toBeGreaterThan(115);
  });

  it('keeps the stop view switch usable under the sticky header and on touch', () => {
    expect(css).toContain('scroll-margin-top:');
    declares(css, '.btn-stops-view-mode > span', 'pointer-events: none');
    expect(css).toContain('.btn-stops-view-mode:active');
    expect(css).toContain('.connection-banner[hidden]');
    expect(css).toContain('.leaflet-container .leaflet-control-container');
    expect(css).toContain('display: flow-root');
  });
});
