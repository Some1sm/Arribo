import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as fonts from '../src/pages/fonts/Page';
import * as sobre from '../src/pages/sobre/Page';
import { clearSharedCache } from '../src/shared/api/client';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { initSettings } from '../src/shared/settings';
import { Dialog } from '../src/shared/ui/Dialog';
import { reply, until } from './helpers';

let dispose: (() => void) | undefined;
const $ = <T extends HTMLElement = HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
const announced = () => $('#arribo-live-polite')?.textContent ?? '';

async function open(page: typeof fonts | typeof sobre, answer: () => Promise<Response>) {
  const fetch = vi.fn((_url: string) => answer());
  vi.stubGlobal('fetch', fetch);
  initSettings();
  await initI18n(page.namespaces);
  dispose = render(() => <page.default />, document.body);
  await until(() => fetch.mock.calls.length > 0);
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
  flush();
  return fetch;
}
const switchTo = async (lang: 'ca' | 'en') => {
  await setLang(lang);
  flush();
};

beforeEach(async () => {
  localStorage.clear();
  document.body.innerHTML = '';
  clearSharedCache();
  await switchTo('ca');
});
afterEach(() => {
  dispose?.();
  dispose = undefined;
});

const CATALOGUE = {
  operators: [
    { id: 'mataro', name: 'Mataró Bus', attribution: 'Avanza <script>x</script>', dataUpdatedAt: '2026-10-01' },
    { id: 'fgc', name: 'FGC', realtime: 'gtfsrt', attribution: 'Dades https://dadesobertes.fgc.cat/gtfs' },
    { id: 'mov', name: 'Moventis', realtime: 'predicted', attribution: '  ' },
    { id: 'est', name: 'E', realtime: 'estimated' },
    { id: 'uno', name: 'U', realtime: 'unofficial' },
    { id: 'sta', name: 'S', realtime: 'none', dataUpdatedAt: '"<b>ok</b>"' },
    { id: 'gps', name: 'G', realtime: 'gps' },
  ],
  lines: [
    { id: 'L1' }, { id: 'R', agencyId: 'fgc' }, { id: 'a', agencyId: 'mov' }, { id: 'b', agencyId: 'mov' },
    { id: 'c', agencyId: 'mov' }, { id: 'h', agencyId: 'mov', openable: false }, { id: 'L2' }, null,
  ],
};

const ARRIVALS = {
  success: true,
  since: '2026-12-20T00:00:00.000Z',
  operators: [
    {
      agencyId: 'amb', name: 'AMB', measuredWith: 'gps',
      ahead: [
        { minutes: 5, shown: { samples: 90, typicalMins: 1, biasMins: 0.1, worstTenthMins: 3 }, operator: null, ours: null, timetable: null },
        { minutes: 10, shown: { samples: 90, typicalMins: 1.4, biasMins: 0.9, worstTenthMins: 4 }, operator: null, ours: null, timetable: { samples: 90, typicalMins: 3.1, biasMins: 2, worstTenthMins: 8 } },
        { minutes: 20, shown: null, operator: null, ours: null, timetable: null },
      ],
    },
    { agencyId: 'tram_tbx', name: 'TRAM', measuredWith: 'last_prediction', ahead: [{ minutes: 5, shown: { samples: 50, typicalMins: 0.5, biasMins: 0, worstTenthMins: 2 }, operator: null, ours: null, timetable: null }] },
    { agencyId: 'x', name: 'Res per dir', measuredWith: 'gps', ahead: [{ minutes: 10, shown: null, operator: null, ours: null, timetable: { samples: 50, typicalMins: 1, biasMins: 0, worstTenthMins: 2 } }] },
  ],
};

describe('how right the arrival times are', () => {
  it('gives the usual error by minutes ahead, the timetable\'s, and how it was measured', async () => {
    await open(fonts, async () => reply(ARRIVALS));
    const rows = [...document.querySelectorAll('#sources-arrivals tbody tr')].map((r) => [...r.children].map((c) => c.textContent));
    expect(rows).toEqual([
      ['AMBsol arribar més tard del que diem', '1,0', '1,4', '—', '3,1'],
      ['TRAMsense GPS: comparat amb l\'última previsió', '0,5', '—', '—', '—'],
    ]);
  });

  it('is left out while nothing has been compared', async () => {
    await open(fonts, async () => reply({ success: true, since: null, operators: [] }));
    expect(document.querySelector('#sources-arrivals')).toBeNull();
  });
});

describe('/fonts', () => {
  const cards = () => [...document.querySelectorAll('#sources-operators-grid article')];
  const text = (i: number, selector: string) => cards()[i]!.querySelector(selector)?.textContent;

  it('shows every operator with its tier, lines and date, escaped, and follows the language', async () => {
    const fetch = await open(fonts, async () => reply(CATALOGUE));
    expect(fetch.mock.calls).toEqual([['/api/lines'], ['/api/analytics/arrivals']]);
    expect(document.title).toBeTruthy();
    expect($('#sources-summary-pill').textContent).toBe('7 operadors · 6 línies');
    expect($('#footer-sources').textContent).toBe('Fonts de dades (7 operadors)');
    expect(cards()).toHaveLength(7);
    expect(cards().map((c) => c.querySelector('.source-card-meta')!.getAttribute('data-tier')))
      .toEqual(['is-gps', 'is-gps', 'is-live', 'is-estimated', 'is-live', 'is-static', 'is-gps']);
    expect(document.querySelector('#sources-operators-grid script')).toBeNull();
    expect(text(0, '.source-card-attribution')).toBe('Avanza <script>x</script>');
    expect(text(0, '.source-card-updated')).toContain('01/10/2026');
    const link = cards()[1]!.querySelector('a')!;
    expect([link.getAttribute('href'), link.target, link.rel]).toEqual(['https://dadesobertes.fgc.cat/gtfs', '_blank', 'noopener noreferrer']);
    expect(text(1, '.source-card-lines')).toBe('1 línia');
    expect(cards()[1]!.querySelector('.source-card-updated')).toBeNull();
    expect(text(2, '.source-card-attribution')).toBe('Moventis');
    expect(text(2, '.source-card-lines')).toBe('3 línies');
    expect(cards()[3]!.querySelector('.source-card-lines')).toBeNull();
    await until(() => announced() !== '');
    const first = announced();
    expect(first).toContain('7');

    await switchTo('en');
    expect(fetch).toHaveBeenCalledTimes(2);
    expect($('#sources-summary-pill').textContent).toBe('7 operators · 6 lines');
    expect(cards().map((c) => c.querySelector('.source-card-tier')!.textContent)).toEqual([
      'Live GPS', 'Position published by the operator', 'Arrival predictions', 'Arrival predictions; estimated position', 'Live (unofficial)', 'Timetable only', 'Live GPS',
    ]);
    expect(text(5, '.source-card-updated')).toBe('Updated "<b>ok</b>"');
    expect($('#footer-sources').textContent).toBe('Data sources (7 operators)');
    expect(announced()).toBe(first);
  });

  it('says when there is no operator', async () => {
    await open(fonts, async () => reply({ operators: [], lines: [] }));
    expect($('#sources-operators-grid').textContent).toBe('Cap operador actiu.');
    await switchTo('en');
    expect($('#sources-operators-grid').textContent).toBe('No active operators.');
  });

  it.each([
    ['an HTTP error', async () => reply({}, 500)],
    ['a network error', async () => { throw new TypeError('x'); }],
  ])('says when loading fails with %s', async (_, answer) => {
    await open(fonts, answer);
    expect($('#sources-operators-grid').textContent).toBe('No s’han pogut carregar les fonts de dades.');
    await until(() => announced() !== '');
    expect(announced()).toBe('No s’han pogut carregar les fonts de dades.');
  });
});

describe('/sobre', () => {
  it('renders its sections and counts the sources in the footer', async () => {
    const fetch = await open(sobre, async () => reply(CATALOGUE));
    expect(fetch.mock.calls).toEqual([['/api/lines']]);
    expect($('#contact')).not.toBeNull();
    expect($('#footer-sources').textContent).toBe('Fonts de dades (7 operadors)');
    expect($('a[aria-current="page"]').getAttribute('href')).toBe('/sobre');
    expect(document.querySelector('a[href^="mailto:suport@arribo.cat"]')).not.toBeNull();
    const catalan = $('h1').textContent;
    await switchTo('en');
    expect($('h1').textContent).not.toBe(catalan);
  });

  it('renders without the catalogue', async () => {
    await open(sobre, async () => { throw new TypeError('x'); });
    expect($('h1').textContent).toBeTruthy();
  });

  it('settings menu: theme, motion, nerd mode, language, Escape', async () => {
    await open(sobre, async () => reply(null));
    const gear = $('#btn-header-settings');
    const menu = $('#header-settings-menu');
    expect(menu.hidden).toBe(true);
    gear.click();
    flush();
    expect([menu.hidden, gear.getAttribute('aria-expanded')]).toEqual([false, 'true']);
    const before = document.documentElement.getAttribute('data-theme');
    $('#btn-page-theme-toggle').click();
    expect(document.documentElement.getAttribute('data-theme')).not.toBe(before);
    for (const id of ['#btn-page-motion-toggle', '#btn-page-nerd-toggle']) {
      $(id).click();
      flush();
      expect([id, $(id).getAttribute('aria-pressed')]).toEqual([id, 'true']);
      $(id).click();
      flush();
    }
    const select = $<HTMLSelectElement>('select[data-lang-picker]');
    select.value = 'en';
    select.dispatchEvent(new Event('change', { bubbles: true }));
    await until(() => document.documentElement.lang === 'en');
    flush();
    expect(localStorage.getItem('arribo_lang')).toBe('en');
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    flush();
    expect(menu.hidden).toBe(true);
    expect(document.activeElement).toBe(gear);
  });
});

describe('<Dialog>', () => {
  it('toggles the class, keeps its markup and asks to close on Escape or backdrop', async () => {
    const { createSignal } = await import('solid-js');
    const [isOpen, setOpen] = createSignal(false);
    const onClose = vi.fn(() => setOpen(false));
    dispose = render(() => <Dialog id="d" open={isOpen()} onClose={onClose}><button>ok</button></Dialog>, document.body);
    flush();
    const dialog = $('#d');
    expect([dialog.className, dialog.getAttribute('aria-modal'), dialog.getAttribute('role')]).toEqual(['modal-backdrop', 'true', 'dialog']);
    setOpen(true);
    flush();
    expect(dialog.classList.contains('active')).toBe(true);
    dialog.querySelector('button')!.click();
    expect(onClose).not.toHaveBeenCalled();
    dialog.click();
    flush();
    expect(dialog.classList.contains('active')).toBe(false);
    setOpen(true);
    flush();
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    flush();
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});
