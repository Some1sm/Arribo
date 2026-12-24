import { readFileSync } from 'node:fs';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { setLang } from '../../src/shared/i18n/runtime';
import { reply } from '../helpers';
import { $, $$, asked, click, closeDades, HEALTH, INCIDENTS, JOURNALISM, LINES, openDades, settle, waitFor } from './fixtures';

vi.mock('../../src/map/gapsMap', () => ({
  createGapsMap: () => ({ setTheme() {}, show() {}, select() {}, focus() {}, drawPaths() {}, highlight() {}, destroy() {} }),
}));

afterEach(async () => {
  closeDades();
  vi.useRealTimers();
  vi.restoreAllMocks();
  await setLang('ca');
});

const stopsTable = () => waitFor('#journalism-content-container table');
const accessibleTables = () => {
  const tables = $$('table');
  expect(tables.length).toBeGreaterThan(0);
  for (const table of tables) {
    expect(table.querySelector('caption')?.textContent).toBeTruthy();
    for (const th of table.querySelectorAll('th')) {
      expect(th.getAttribute('scope')).toMatch(/^(col|row)$/);
      expect((th.textContent || th.querySelector('[aria-label]')?.getAttribute('aria-label') || '').trim()).not.toBe('');
    }
  }
  expect($$('th[role=button], td[role=button], tr[role=button]')).toEqual([]);
};

describe('the published timetables', () => {
  const ending = { agencyId: 'x', name: 'X', status: 'expired', effectiveEndDate: '2026-05-11' };

  it('are in GPS & Health only', async () => {
    await openDades('', { '/api/data-health': { ...HEALTH, gtfsFeeds: [ending] } });
    expect($('#timetables-section')).toBeNull();
    await click('#tab-dades-signal');
    expect($('#timetables-section .tt-row').textContent).toContain('X');
  });

  it('are one row per operator and one line per warning, with the codes people know and their town', async () => {
    const line = (id: string, code: string, name: string) => ({ id, code, name, agencyId: 'towns', color: '#008000' });
    await openDades('?view=signal', {
      '/api/lines': { ...LINES, lines: [...LINES.lines, line('AAA-L1', 'L1', 'Alfa · Centre'), line('BBB-L1', 'L1', 'Beta · Port'), line('AAA-L4', 'L4', 'Alfa · Platja'), line('L1819', 'N83', 'Alfa - Beta')] },
      '/api/data-health': { ...HEALTH, gtfsFeeds: [
        { agencyId: 'towns', name: 'Towns', status: 'ok', linesEnding: [{ date: '2026-12-26', lines: ['L1819'] }, { date: '2026-12-31', lines: ['AAA-L1', 'AAA-L4', 'BBB-L1'] }] },
        ending,
      ] },
    });
    const rows = $$('.tt-row');
    expect(rows.map((r) => [r.querySelector('.data-health-title')!.textContent, r.querySelectorAll('.tt-note').length])).toEqual([['X', 1], ['Towns', 2]]);
    expect([...rows[1]!.querySelectorAll('.tt-lines')].map((l) => [...l.children].map((c) => c.textContent!.trim()))).toEqual([['N83'], ['Alfa', 'L1', 'L4'], ['Beta', 'L1']]);
  });

  it('and every other part of the page have their place in the order: one without it goes above the title', async () => {
    await openDades('?view=signal', { '/api/data-health': { ...HEALTH, gtfsFeeds: [ending] } });
    await waitFor('#gps-gaps-section');
    const css = readFileSync('src/styles/dades/rework.css', 'utf8');
    const placed = [...css.matchAll(/([^{}]*)\{\s*order: [1-9]/g)].map((m) => m[1]!.replace(/\/\*.*?\*\//gs, '').trim()).join(',');
    expect(placed).toContain('#dades-partial-note'); // shown only when part of the period is missing
    const lost = [...$('#main-content').children].filter((e) => !e.matches(placed) && !e.classList.contains('sr-only'));
    expect(lost.map((e) => e.id || e.className)).toEqual([]);
  });
});

describe('/dades overview and rankings', () => {
  it('draws labelled tables, scroll regions and the hourly figure', async () => {
    await openDades('?view=rankings');
    await stopsTable();
    accessibleTables();
    for (const region of $$('.table-scroll-container, .table-responsive, [data-scroll-region]')) {
      expect(region.getAttribute('role')).toBe('region');
      expect(region.getAttribute('tabindex')).toBe('0');
      expect(region.getAttribute('aria-label')).toBeTruthy();
    }
    expect($$('[role=region][aria-label]').length).toBeGreaterThan(0);
  });

  it('shows the service-day hours as a figure with a table of the same figures', async () => {
    await openDades();
    const figure = await waitFor('#journalism-content-container figure');
    expect($('#journalism-content-container [role=img]').getAttribute('aria-label')).toBeTruthy();
    expect(figure.querySelector('figcaption')).toBeTruthy();
    expect(figure.parentElement!.querySelector('details table') ?? $('#journalism-content-container details table')).toBeTruthy();
    expect(figure.textContent).toContain('06h');
    expect(figure.textContent).toContain('18h');
    expect(figure.textContent).not.toContain('04h');
    expect($('a[href="/api/health"]').className).toContain('observatori-inline-link');
  });

  it('sorts from a button inside the header, keeps focus and says the order', async () => {
    await openDades('?view=rankings');
    await stopsTable();
    const button = $('th[aria-sort] button');
    const th = button.closest('th')!;
    const before = th.getAttribute('aria-sort');
    button.focus();
    await click(button);
    expect(th.isConnected).toBe(true);
    expect(th.getAttribute('aria-sort')).not.toBe(before);
    expect(document.activeElement).toBe(button);
  });

  it('keeps the view, period and text in the address; a period leaves a bus-only tab', async () => {
    await openDades('?xarxa=mataro');
    await stopsTable();
    expect(window.location.search).toBe('?xarxa=mataro');
    await click('#tab-dades-rankings');
    await click('[data-hours="168"]');
    expect(window.location.search).toBe('?xarxa=mataro&view=rankings&h=168');
    expect($('#tab-dades-rankings').getAttribute('aria-selected')).toBe('true');
    const input = $<HTMLInputElement>('#journalism-search-input');
    for (const value of ['car', 'carr']) {
      input.value = value;
      input.dispatchEvent(new Event('input', { bubbles: true }));
    }
    await settle();
    expect(window.location.search).not.toContain('q=');
    await new Promise((r) => setTimeout(r, 260));
    await settle();
    expect(window.location.search).toContain('q=carr');
    await click('#btn-observatori-termometre');
    expect(window.location.search).toContain('tab=termometre');
    await click('[data-hours="24"]');
    expect(window.location.search).not.toContain('tab=');
  });

  it('moves between tabs with the arrow keys', async () => {
    await openDades();
    const first = $('#tab-dades-overview');
    first.focus();
    first.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
    await settle();
    expect(document.activeElement).toBe($('#tab-dades-rankings'));
    expect($('#tab-dades-rankings').getAttribute('aria-selected')).toBe('true');
  });

  it('asks each period once while it is fresh', async () => {
    const fetch = await openDades();
    await stopsTable();
    await click('[data-hours="48"]');
    await click('[data-hours="24"]');
    await click('[data-hours="48"]');
    expect(asked(fetch, '/api/analytics/journalism')).toHaveLength(2);
    await click('#tab-dades-rankings');
    await click('#tab-dades-overview');
    expect(asked(fetch, '/api/analytics/journalism')).toHaveLength(2);
  });

  it('writes the report again in another language without asking again', async () => {
    const fetch = await openDades('?view=rankings');
    await stopsTable();
    await setLang('en');
    await settle();
    expect($('#journalism-content-container').textContent).toContain('Carrer Beta');
    expect($('#tab-dades-rankings').textContent).toContain('Lines');
    // Not a count: on a slow machine a part of the first load can still be on its way.
    const urls = fetch.mock.calls.map(([url]) => String(url));
    expect(urls.filter((url, i) => urls.indexOf(url) !== i)).toEqual([]);
  });

  it('says a failed or refused report and keeps no cached copy of it', async () => {
    let broken = true;
    const fetch = await openDades('', { '/api/analytics/journalism': () => (broken ? reply({ success: false }) : reply(JOURNALISM)) });
    expect($$('#journalism-content-container table')).toEqual([]);
    broken = false;
    await click('[data-hours="48"]');
    await click('[data-hours="24"]');
    await stopsTable();
    expect(asked(fetch, '/api/analytics/journalism').filter((u) => u.includes('hours=24'))).toHaveLength(2);
  });
});

describe('/dades scopes', () => {
  const pills = () => $$('[data-dades-scope]').map((el) => el.dataset.dadesScope);

  it('offers everything and each network, keeps ?xarxa and drops an unknown one', async () => {
    await openDades('?xarxa=nope');
    await waitFor('[data-dades-scope="fgc"]');
    expect(pills()).toEqual(expect.arrayContaining(['all', 'mataro', 'fgc']));
    expect($('#dades-scope [data-dades-scope="all"]').getAttribute('aria-pressed')).toBe('true');
    expect(document.body.dataset.dadesScope).toBe('all');
    await click('#dades-scope [data-dades-scope="fgc"]');
    expect(window.location.search).toBe('?xarxa=fgc');
    expect(document.body.dataset.dadesScope).toBe('rail');
    await click('#dades-scope [data-dades-scope="all"]');
    expect(window.location.search).toBe('');
    window.history.replaceState({}, '', '/dades?xarxa=mataro');
    window.dispatchEvent(new PopStateEvent('popstate'));
    await settle();
    expect(document.body.dataset.dadesScope).toBe('bus');
  });

  it('shows the train operator alone, with its own figures and no bus line filter', async () => {
    await openDades('?xarxa=fgc&view=rankings');
    await stopsTable();
    expect($('#journalism-content-container').textContent).toContain('Station Delta');
    expect($('#journalism-content-container').textContent).not.toContain('Carrer Beta');
    expect($('#op-fgc')).toBeTruthy();
  });

  it('leaves a bus-only tab when another network is chosen', async () => {
    await openDades('?xarxa=mataro&tab=incidents');
    await waitFor('[data-dades-scope="fgc"]');
    await click('#dades-scope [data-dades-scope="fgc"]');
    expect($('#tab-dades-overview').getAttribute('aria-selected')).toBe('true');
  });
});

const card = (id: string) => $(`#op-${id}`).closest('article, .op-card')!;

describe('/dades operators', () => {
  it('groups by tier and says what cannot be measured', async () => {
    await openDades();
    await waitFor('#op-fgc');
    expect($('[data-tier-group="measured"]')).toBeTruthy();
    expect($('[data-tier-group="timetable"]')).toBeTruthy();
    expect(card('fgc').querySelector('[data-tier="measured"]')).toBeTruthy();
    expect(card('tmg').querySelector('[data-tier-empty="timetable"]')).toBeTruthy();
    expect(card('tmg').querySelector('[data-jump-scope]')).toBeNull();
    expect(card('fgc').querySelector('[data-jump-scope="fgc"]')).toBeTruthy();
    expect(card('fgc').textContent).toContain('Station Delta');
  });

  it('draws the days of the trend: a missing day is a gap, a partial one is marked', async () => {
    await openDades();
    const trend = await waitFor('#op-trend-fgc');
    expect(trend.innerHTML).toContain('op-fill-none');
    expect(trend.innerHTML).toContain('is-partial');
    expect(trend.textContent).toContain('—');
    await click('[data-op-trend-days="90"]');
    expect($('#op-trend-fgc')).toBe(trend);
  });

  it('opens a line in service-day order and closes it again', async () => {
    const fetch = await openDades();
    await waitFor('[data-op-line="S1"]');
    const button = $('[data-op-line="S1"]');
    await click(button);
    const detail = await waitFor('#op-line-detail-fgc [data-op-line-close]').then(() => $('#op-line-detail-fgc'));
    expect(button.getAttribute('aria-expanded')).toBe('true');
    expect(detail.textContent).toContain('Station Branch');
    expect(detail.querySelector('.op-off-profile')).toBeTruthy();
    const text = detail.innerHTML;
    expect(text.indexOf('>5h<')).toBeLessThan(text.indexOf('>23h<'));
    expect(asked(fetch, '/api/analytics/operators/line')).toHaveLength(1);
    await click('[data-op-line-close]');
    expect($('[data-op-line-close]')).toBeNull();
    expect(button.getAttribute('aria-expanded')).toBe('false');
  });

  it('says a line that could not be loaded', async () => {
    await openDades('', { '/api/analytics/operators/line': () => reply({ success: false }, 500) });
    await waitFor('[data-op-line="S1"]');
    await click('[data-op-line="S1"]');
    await settle();
    expect(card('fgc').textContent).toMatch(/No s|error/i);
  });

  it('polls every two minutes only while it can be seen', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    const fetch = await openDades();
    const count = () => asked(fetch, '/api/analytics/operators').length;
    expect(count()).toBe(1);
    vi.advanceTimersByTime(120000);
    await settle();
    expect(count()).toBe(2);
    await click('#tab-dades-rankings');
    vi.advanceTimersByTime(240000);
    await settle();
    expect(count()).toBe(2);
    await click('#tab-dades-overview');
    expect(count()).toBe(3);
  });
});

describe('/dades data status', () => {
  it('turns the checks into labelled states, never green without data', async () => {
    await openDades();
    const panel = (await waitFor('.dh-summary')).closest('details, section, div.data-health, body') as HTMLElement;
    expect($('.dh-summary').className).toContain('dh-bad');
    const text = panel.textContent!;
    expect(text).toContain('Drop in GPS');
    expect(text).toContain('2+1/6');
    expect(text).toContain('×2');
    expect(text).not.toContain('terminal_bus');
  });

  it('is neutral when the checks cannot be read', async () => {
    await openDades('', { '/api/data-health': () => reply({}, 500) });
    expect((await waitFor('.dh-summary')).className).toContain('dh-none');
    expect($$('.status-danger, .status-success')).toEqual([]);
  });
});

describe('/dades incidents', () => {
  const open = async (routes = {}) => {
    const fetch = await openDades('?xarxa=mataro&tab=incidents', routes);
    await waitFor('#incident-tab-panel');
    return fetch;
  };

  it('lists incidents apart from unusual cases and records, with labelled tables', async () => {
    const fetch = await open();
    expect(asked(fetch, '/api/analytics/incidents')).toEqual(['/api/analytics/incidents?line=all&hours=168&limit=30&minDelay=5']);
    expect($('#journalism-incidents-container').getAttribute('aria-busy')).toBe('false');
    accessibleTables();
    await click('[data-incident-tab="trips"]');
    expect($('[data-incident-tab="trips"]').getAttribute('aria-selected')).toBe('true');
    expect($('#incident-tab-panel').textContent).toContain('2601');
  });

  it('investigates a record, closes with Escape and gives focus back', async () => {
    const fetch = await open();
    const button = $('[data-investigate-vehicle="mataro_bus_2601"]');
    button.focus();
    await click(button);
    await waitFor('#drilldown-content .drilldown-context');
    expect(document.activeElement).toBe($('#incident-drilldown-title'));
    expect($$('#incident-drilldown-panel script')).toEqual([]);
    expect($('#incident-drilldown-panel').textContent).toContain('Plaça <script>');
    expect(asked(fetch, '/api/analytics/incidents/inspect')[0]).toContain('vehicle=mataro_bus_2601');
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    await settle();
    expect($('#incident-drilldown-panel')).toBeNull();
    expect(document.activeElement).toBe(button);
    await click(button);
    await waitFor('#btn-close-incident-drilldown');
    await click('#btn-close-incident-drilldown');
    expect($('#incident-drilldown-panel')).toBeNull();
  });

  it.each([
    ['not found', () => reply({ found: false, error: '<b>none</b>' })],
    ['failed', () => Promise.reject(new Error('<b>net</b>'))],
  ])('says an investigation that was %s, as text', async (_name, answer) => {
    await open({ '/api/analytics/incidents/inspect': answer });
    await click('[data-investigate-vehicle="2672"]');
    const error = await waitFor('#drilldown-content .u-text-danger');
    expect(error.textContent).toContain('<b>');
    expect(error.querySelector('b')).toBeNull();
  });

  it('copies the reports and the table, and asks to copy by hand when it cannot', async () => {
    const written: string[] = [];
    let refuse = false;
    vi.stubGlobal('navigator', Object.assign(Object.create(navigator), { clipboard: { writeText: async (s: string) => { if (refuse) throw new Error('no'); written.push(s); } } }));
    const prompt = vi.fn();
    vi.stubGlobal('prompt', prompt);
    await open();
    const buttons = () => $$<HTMLButtonElement>('#journalism-incidents-container button').filter((b) => /copi/i.test(b.textContent!));
    expect(buttons()).toHaveLength(3);
    for (const b of buttons()) await click(b);
    const all = written.join('\n---\n');
    expect(all).toContain('#2672');
    expect(all).toContain('Stop Gamma');
    expect(all).not.toContain('Bus #Bus');
    expect(all).toMatch(/Stop Alpha\tStop Beta\t24\t0\t/);
    refuse = true;
    await click(buttons()[0]!);
    expect(prompt).toHaveBeenCalled();
  });

  it('retries once after two seconds, then offers to try again', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    let calls = 0;
    const wait = async () => { for (let i = 0; i < 20; i++) await vi.advanceTimersByTimeAsync(1); };
    window.history.replaceState({}, '', '/dades?xarxa=mataro&tab=incidents');
    const opened = openDades('?xarxa=mataro&tab=incidents', { '/api/analytics/incidents': () => { calls++; return calls < 3 ? reply({}, 500) : reply(INCIDENTS); } });
    for (let i = 0; i < 40; i++) await vi.advanceTimersByTimeAsync(1);
    await opened;
    await wait();
    expect(calls).toBe(1);
    await vi.advanceTimersByTimeAsync(2000);
    await wait();
    expect(calls).toBe(2);
    $('#btn-retry-incidents-tab').click();
    await wait();
    expect(calls).toBe(3);
    expect($('#incident-tab-panel')).toBeTruthy();
  });
});

describe('/dades termòmetre and monthly report', () => {
  it('grades, shares and downloads the card', async () => {
    const written: string[] = [];
    vi.stubGlobal('navigator', Object.assign(Object.create(navigator), { clipboard: { writeText: async (s: string) => void written.push(s) } }));
    const blobs: Blob[] = [];
    URL.createObjectURL = (b: Blob) => (blobs.push(b), 'blob:x');
    URL.revokeObjectURL = vi.fn();
    const names: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { names.push(this.download); });
    await openDades('?xarxa=mataro&tab=termometre');
    await waitFor('.termometre-grade-letter');
    expect($('#journalism-termometre-container').textContent).toContain('Stop Central');
    await click('#btn-termometre-share');
    expect(written[0]).toContain('L1');
    await click('#btn-termometre-download');
    expect(names[0]).toMatch(/^termometre-bus-mataro-48h\.svg$/);
    expect(await blobs[0]!.text()).toContain('<svg');
    expect(URL.revokeObjectURL).toHaveBeenCalled();
  });

  it('gives no grade and nothing to share without trips', async () => {
    await openDades('?xarxa=mataro&tab=termometre', { '/api/analytics/termometre': { success: true, termometre: { noData: true, totalTripsAnalyzed: 0 } } });
    await settle();
    await waitFor('.termometre-grade-letter');
    expect($('.termometre-grade-letter').textContent).toBe('—');
    expect($$('#btn-termometre-share, #btn-termometre-download')).toEqual([]);
  });

  it('reads a chosen month, keeps it in the address and prints', async () => {
    const print = vi.fn();
    vi.stubGlobal('print', print);
    const fetch = await openDades('?xarxa=mataro&tab=monthly');
    await waitFor('#journalism-monthly-container table');
    expect(window.location.search).toBe('?xarxa=mataro&tab=monthly');
    expect($('#journalism-monthly-container').textContent).toContain('Un bus a una parada compta una sola vegada.');
    accessibleTables();
    const picker = $<HTMLInputElement>('#journalism-monthly-container input[type=month]');
    picker.value = '2026-08';
    picker.dispatchEvent(new Event('change', { bubbles: true }));
    await settle();
    expect(window.location.search).toContain('month=2026-08');
    expect(asked(fetch, '/api/analytics/report/monthly').at(-1)).toContain('month=2026-08');
    const button = $$('#journalism-monthly-container button').find((b) => b.querySelector('svg') && /imprim/i.test(b.textContent!))!;
    await click(button);
    expect(print).toHaveBeenCalled();
  });

  it('says why a month could not be loaded', async () => {
    await openDades('?xarxa=mataro&tab=monthly', { '/api/analytics/report/monthly': () => reply({ error: 'No archive' }, 404) });
    await settle();
    expect($('#journalism-monthly-container').textContent).toContain('No archive');
  });
});
