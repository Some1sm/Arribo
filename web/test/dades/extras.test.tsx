import { afterEach, describe, expect, it, vi } from 'vitest';
import { setLang } from '../../src/shared/i18n/runtime';
import { $, $$, click, closeDades, openDades, settle, waitFor } from './fixtures';

vi.mock('../../src/map/gapsMap', () => ({
  createGapsMap: () => ({ setTheme() {}, show() {}, select() {}, focus() {}, drawPaths() {}, highlight() {}, destroy() {} }),
}));

afterEach(async () => {
  closeDades();
  vi.restoreAllMocks();
  await setLang('ca');
});

const labelled = () => {
  for (const table of $$('table')) {
    expect(table.querySelector('caption')?.textContent).toBeTruthy();
    for (const th of table.querySelectorAll('th')) expect(th.getAttribute('scope')).toMatch(/^(col|row)$/);
  }
};
const key = (name: string, shiftKey = false) =>
  document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: name, shiftKey, bubbles: true, cancelable: true }));

describe('/dades heatmap', () => {
  it('opens a stop\'s hours in a modal from native buttons, keeps Tab inside and gives focus back', async () => {
    // jsdom lays nothing out, so nothing would count as visible.
    vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
    await openDades('?view=rankings');
    const button = await waitFor('.stop-heat-row-btn');
    expect($$('.stop-heatmap th').every((th) => th.getAttribute('scope'))).toBe(true);
    const expand = $('.stop-heat-col-expand');
    expect(expand.getAttribute('aria-expanded')).toBe('false');
    const name = expand.getAttribute('aria-label');
    await click(expand);
    expect(expand.getAttribute('aria-expanded')).toBe('true');
    expect(expand.getAttribute('aria-label')).not.toBe(name);
    button.focus();
    await click(button);
    const dialog = await waitFor('#stop-drilldown-modal-backdrop');
    expect(dialog.getAttribute('aria-labelledby')).toBe('stop-drilldown-modal-title');
    // Focus moves in on the next frame.
    await new Promise((r) => setTimeout(r, 60));
    expect(document.activeElement).toBe($('#stop-drilldown-close-btn'));
    expect(dialog.querySelector('table caption')).toBeTruthy();
    key('Tab', true);
    expect(dialog.contains(document.activeElement)).toBe(true);
    key('Escape');
    await settle();
    expect(document.activeElement).toBe(button);
    await click('.stop-heat-col-btn');
    expect($('#stop-drilldown-modal-title').textContent).toBeTruthy();
    await click('#stop-drilldown-close-btn');
    expect(document.activeElement).not.toBe(document.body);
  });

  it('gives focus to the chosen tab when the button that opened the modal is gone', async () => {
    vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
    await openDades('?view=rankings');
    const button = await waitFor('.stop-heat-row-btn');
    button.focus();
    await click(button);
    await waitFor('#stop-drilldown-modal-backdrop');
    await new Promise((r) => setTimeout(r, 60));
    button.remove();
    key('Escape');
    await new Promise((r) => setTimeout(r, 60));
    await settle();
    expect(document.activeElement).toBe($('#tab-dades-rankings'));
  });
});

describe('/dades scope list', () => {
  const many = {
    success: true,
    operators: ['a', 'b', 'c', 'd'].map((id, i) => ({ id, name: id.toUpperCase(), tier: 'measured', visits: 10 - i, observations: 10 - i })),
  };

  it('folds the smaller networks, out of the tab order until asked for', async () => {
    await openDades('', { '/api/analytics/operators': many });
    const toggle = await waitFor('[data-dades-scope-toggle]');
    const extra = $('#dades-scope-extra');
    expect(toggle.getAttribute('aria-controls')).toBe('dades-scope-extra');
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(extra.hasAttribute('inert')).toBe(true);
    const folded = () => [...extra.querySelectorAll('button')];
    expect(folded().length).toBeGreaterThanOrEqual(2);
    expect(folded().every((b) => b.getAttribute('tabindex') === '-1')).toBe(true);
    const label = toggle.getAttribute('aria-label')!;
    await click(toggle);
    expect(extra.hasAttribute('inert')).toBe(false);
    expect(folded().some((b) => b.getAttribute('tabindex') === '-1')).toBe(false);
    await setLang('en');
    await settle();
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(toggle.getAttribute('aria-label')).not.toBe(label);
    folded()[0]!.focus();
    await click(toggle);
    expect(document.activeElement).toBe(toggle);
  });

  it('arrives unfolded on a link to a folded network', async () => {
    await openDades('?xarxa=d', { '/api/analytics/operators': many });
    expect((await waitFor('[data-dades-scope-toggle]')).getAttribute('aria-expanded')).toBe('true');
  });
});

describe('/dades Moventis', () => {
  const moventis = (observations: number) => ({
    enabled: true,
    lines: [{ code: 'e11', name: 'Line e11', routes: [{ dest: 'Fi', stops: 3 }] }],
    vehicleCountsByLine: { e11: 2 },
    delays: {
      summary: { observations, buckets: { early: 10, onTime: 60, late15: 15, late30: 10, late60: 5, lateOver60: 0 } },
      daily: observations ? [{ date: '2026-10-14', onTimePct: 2, avgDelayMins: 9, observations: 50 }] : [],
      byLine: observations ? [{ lineCode: 'e11', observations, avgDelayMins: 2 }] : [],
    },
  });

  it('shows its lines alone while there are no delays yet', async () => {
    await openDades('?xarxa=moventis', { '/api/moventis': moventis(0) });
    await waitFor('#journalism-content-container table');
    expect($('#journalism-content-container').textContent).toContain('e11');
    labelled();
  });

  it('shows the share of each band and the days once there are', async () => {
    await openDades('?xarxa=moventis', { '/api/moventis': moventis(100) });
    await waitFor('#journalism-content-container svg.op-bar');
    const content = $('#journalism-content-container');
    expect(content.textContent).toMatch(/60 %/);
    expect(content.innerHTML).toContain('height: 6%');
    await setLang('en');
    await settle();
    expect(content.textContent).toContain('60%');
    labelled();
  });
});
