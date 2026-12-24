/**
 * Header, settings, notices, alarm, line-not-found, footer, statistics, nearby stops and the zone
 * picker. Ported from the old suites header_settings_nerd_mode, app_alerts_eta_alarms (notices and
 * alarm), stop_features_state (header badge, zone picker), i18n_utils_async (home parts) and
 * a11y_structure (header and headings).
 */
import { createSignal, flush } from 'solid-js';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { AlarmDialog } from '../src/pages/home/chrome/AlarmDialog';
import { groupNotices, isDisruptionActive, lineKey, plainText, prepareNotices } from '../src/pages/home/chrome/disruptions';
import { HomeFooter } from '../src/pages/home/chrome/HomeFooter';
import { HomeHeader } from '../src/pages/home/chrome/HomeHeader';
import { LineNotFoundDialog } from '../src/pages/home/chrome/LineNotFoundDialog';
import { loadNotices, NoticesDialog } from '../src/pages/home/chrome/NoticesDialog';
import { NearbyStops } from '../src/pages/home/landing/NearbyStops';
import { Stats } from '../src/pages/home/landing/Stats';
import { activeAlarm, ringingAlarm, toggleAlarm, clearAlarm, dismissAlarm } from '../src/pages/home/state/alarm';
import { closeLinePicker, closeNotices, closeZonePicker, linePickerOpen, openNotices, zonePickerOpen } from '../src/pages/home/state/dialogs';
import { favorites, toggleFavoriteLine, toggleFavoriteStop } from '../src/pages/home/state/favorites';
import { reordering, stopReordering } from '../src/pages/home/state/reorder';
import { followAddress, goHome, openLine, routeNow } from '../src/pages/home/state/route';
import { initSound, soundEnabled } from '../src/pages/home/state/sound';
import { createNearby } from '../src/shared/stops/nearby';
import { setLang, t } from '../src/shared/i18n/runtime';
import { ZonePickerDialog } from '../src/shared/stops/ZonePickerDialog';
import type { ZoneMap } from '../src/shared/stops/zoneMap';
import { hangingFetch, reply } from './helpers';
import { $, $$, click, fakeTimers, mount, pass, prepare, type, unmountAll, useCatalog } from './home_landing_helpers';

const chime = vi.fn();
class Audio {
  currentTime = 0;
  destination = {};
  createOscillator() {
    chime();
    return { frequency: { setValueAtTime() {}, exponentialRampToValueAtTime() {} }, connect() {}, start() {}, stop() {} };
  }
  createGain() {
    return { gain: { setValueAtTime() {}, exponentialRampToValueAtTime() {} }, connect() {} };
  }
}

beforeAll(async () => { await loadNotices(); });
beforeEach(async () => {
  await prepare();
  useCatalog();
  window.scrollTo = vi.fn() as typeof window.scrollTo;
  vi.stubGlobal('AudioContext', Audio);
  // jsdom lays nothing out: without this nothing counts as visible.
  vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
  chime.mockClear();
  fakeTimers();
});
afterEach(() => {
  closeNotices();
  closeLinePicker();
  closeZonePicker();
  clearAlarm();
  dismissAlarm();
  stopReordering();
  for (const s of [...favorites.stops()]) toggleFavoriteStop(s.id);
  for (const l of [...favorites.lines()]) toggleFavoriteLine(l.id);
  goHome();
  flush();
  unmountAll();
  vi.useRealTimers();
});

const press = (key: string, extra: KeyboardEventInit = {}, target: EventTarget = document) => {
  target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...extra }));
  flush();
};
const geolocation = (value: unknown) => Object.defineProperty(navigator, 'geolocation', { configurable: true, value });

describe('header', () => {
  it('has a labelled navigation, counts the lines and follows the language', async () => {
    mount(() => <HomeHeader />);
    expect($('nav.header-nav').getAttribute('aria-label')).toBeTruthy();
    expect($$('nav.header-nav a').map((a) => a.getAttribute('href'))).toEqual(['/plan', '/dades']);
    expect($('#header-lines-count').textContent).toBe(t('header.linesCount', { n: '41' }));
    const before = $('#incidents-count-text').textContent;
    await setLang('en');
    flush();
    expect($('#incidents-count-text').textContent).not.toBe(before);
  });

  it('shows the favourites button with a count once something is starred', () => {
    mount(() => <HomeHeader />);
    const button = () => $<HTMLButtonElement>('#btn-header-favorites');
    expect(button().hidden).toBe(true);
    toggleFavoriteLine('3');
    toggleFavoriteStop('101', 'Plaça');
    flush();
    expect(button().hidden).toBe(false);
    expect($('#header-favs-count-text').textContent).toBe(t('stopFeat.favCount', { n: 2 }));
  });

  it('opens the line list with Ctrl or Command K and goes home from the logo', () => {
    mount(() => <HomeHeader />);
    press('k');
    expect(linePickerOpen()).toBe(false);
    press('k', { ctrlKey: true });
    expect(linePickerOpen()).toBe(true);
    closeLinePicker();
    press('K', { metaKey: true });
    expect(linePickerOpen()).toBe(true);
    openLine('3');
    click($('#header-logo-group'));
    expect(routeNow().line).toBeNull();
  });

  it('opens and closes the settings and returns focus on Escape', () => {
    mount(() => <HomeHeader />);
    const button = $('#btn-header-settings');
    const menu = $('#header-settings-menu');
    expect([button.getAttribute('aria-haspopup'), button.getAttribute('aria-controls'), menu.hidden]).toEqual(['dialog', 'header-settings-menu', true]);
    click(button);
    expect([button.getAttribute('aria-expanded'), menu.hidden]).toEqual(['true', false]);
    click(document.body);
    expect(menu.hidden).toBe(true);
    click(button);
    press('Escape');
    expect(menu.hidden).toBe(true);
    expect(document.activeElement).toBe(button);
  });

  it('keeps nerd mode, sound and card order, also when storage refuses', () => {
    initSound();
    mount(() => <HomeHeader />);
    click($('#btn-nerd-toggle'));
    expect(localStorage.getItem('arribo_nerd_mode')).toBe('on');
    expect(document.documentElement.getAttribute('data-nerd-mode')).toBe('on');
    click($('#btn-nerd-toggle'));
    expect(document.documentElement.hasAttribute('data-nerd-mode')).toBe(false);

    expect($('#btn-sound').getAttribute('aria-pressed')).toBe('false');
    click($('#btn-sound'));
    expect([localStorage.getItem('c10_sound'), soundEnabled(), chime.mock.calls.length]).toEqual(['true', true, 1]);
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('full'); });
    click($('#btn-sound'));
    expect([soundEnabled(), $('#btn-sound').getAttribute('aria-pressed')]).toEqual([false, 'false']);

    click($('#btn-reorder-cards'));
    expect(reordering()).toBe(true);
    expect($('#btn-reorder-cards').getAttribute('aria-pressed')).toBe('true');
    click($('#btn-reorder-cards'));
    expect(reordering()).toBe(false);
  });
});

const NOW = new Date('2026-09-20T12:00:00').getTime();

describe('service notices', () => {
  it('reads from the text whether a notice still applies', () => {
    const active = (title: string, extra = {}) => isDisruptionActive({ title, ...extra }, NOW);
    expect(active('Tall del 01/09/2026 al 05/09/2026')).toBe(false);
    expect(active('Tall del 01/09 al 30/09')).toBe(true);
    expect(active('Desviament 20/09/2026 fins a 11.00 h')).toBe(false);
    expect(active('Desviament 20/09/2026 fins a 23.00 h')).toBe(true);
    expect(active('Obres 01/01/2020 fins nou avís')).toBe(true);
    expect(active('Sense data')).toBe(true);
    expect(active('Sense data', { active: false })).toBe(false);
    expect(active('Sense data', { expiresAt: '2026-09-19T00:00:00Z' })).toBe(false);
    expect(plainText('<b>Tall</b>&nbsp;a&middot;b &amp; <img src=x onerror=alert(1)>c')).toBe('Tall a·b & c');
  });

  const list = () => $('#disruptions-list-container').textContent!;
  const cards = () => $$('.disruption-item-card');
  const search = () => $<HTMLInputElement>('#disruptions-search-input');
  const NOTICES = [
    { title: 'Tall antic', description: 'del 01/01/2020 al 02/01/2020' },
    { title: 'Tall Riera', description: 'La parada es <b>mou</b>', affectedLines: 'L3', affectedStops: 'Riera' },
    { title: 'Avería', description: 'Circulación ferroviaria interrumpida', affectedCities: 'Rodalies', mode: 'rail' },
  ];

  it('fetches on each opening, hides what has ended, shows text only and filters after a pause', async () => {
    const fetch = vi.fn(async (_url: string) => reply({ disruptions: NOTICES }));
    vi.stubGlobal('fetch', fetch);
    mount(() => <NoticesDialog />);
    expect(cards()).toHaveLength(0);
    openNotices();
    await pass();
    expect(fetch.mock.calls.map((c) => c[0])).toEqual(['/api/disruptions']);
    expect(cards()).toHaveLength(2);
    expect(list()).not.toContain('Tall antic');
    expect($('.disruption-tag').textContent).toBe('Mataró Bus');
    expect(cards()[0]!.querySelector('.disruption-body-text')!.textContent).toBe('La parada es mou');
    expect(cards()[1]!.querySelector('.disruption-title')!.getAttribute('lang')).toBe('es');

    type(search(), 'riera');
    await pass(100);
    expect(cards()).toHaveLength(2);
    await pass(20);
    expect(cards()).toHaveLength(1);
    await setLang('en');
    flush();
    expect(fetch).toHaveBeenCalledTimes(1);
    type(search(), '');
    expect(cards()).toHaveLength(2);
    type(search(), 'zzz');
    await pass(120);
    expect(list()).toBe(t('app.disruptionsEmpty'));
    click($('#disruptions-modal-close-btn'));
    openNotices('riera');
    await pass();
    expect(fetch).toHaveBeenCalledTimes(2);
    expect([search().value, cards().length]).toEqual(['riera', 1]);
  });

  it('puts the starred lines first, then today, and the rest closed by operator', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => reply({ disruptions: [
      { title: 'Tren amb retard', affectedCities: 'Renfe', agencyId: 'renfe_rodalies', lines: ['R1'], kind: 'train', today: true },
      { title: 'Desviament vell', affectedCities: 'AMB', agencyId: 'amb', lines: ['L80'], kind: 'detour', today: false },
      { title: 'Parada anul·lada', affectedCities: 'AMB', agencyId: 'amb', lines: ['L95'], kind: 'closed', today: false, lang: 'ca' },
      { title: 'Cap de setmana', affectedCities: 'AMB', agencyId: 'amb', lines: ['L10'], today: false },
      { title: 'Trasllat', affectedCities: 'Moventis', agencyId: 'moventis', lines: ['C-30'], kind: 'moved', today: false },
    ] })));
    toggleFavoriteLine('amb:L95', { code: 'L95', agencyId: 'amb' });
    await setLang('en');
    mount(() => <NoticesDialog />);
    openNotices();
    await pass();
    expect($$('.notice-group-title').map((e) => e.textContent)).toEqual(['Your lines', 'Today', 'Other notices']);
    expect($$('#disruptions-list-container > .disruption-item-card .disruption-title').map((e) => e.textContent)).toEqual(['⚠️ Parada anul·lada [CA]', '⚠️ Tren amb retard']);
    expect($('.disruption-tag--kind').textContent).toBe('Stop closed');
    const groups = $$('details.notice-group') as HTMLDetailsElement[];
    expect(groups.map((g) => [g.open, g.querySelector('summary')!.textContent])).toEqual([[false, 'AMB 2'], [false, 'Moventis 1']]);
    type(search(), 'l80');
    await pass(120);
    expect([$$('details').length, cards().length]).toEqual([0, 1]);
  });

  it('knows a line by its operator, however it is written', () => {
    expect(lineKey('moventis_maresme', 'C-30')).toBe(lineKey('moventis', 'C30'));
    expect(lineKey('mataro', 'L1')).toBe(lineKey(undefined, '1'));
    expect(lineKey('fgc', 'L1')).not.toBe(lineKey('tmb', 'L1'));
    const [town] = prepareNotices([{ title: 'Tall', linesAffected: ['1'] }]);
    expect(groupNotices([town!], new Set([lineKey('mataro', 'L1')])).mine).toHaveLength(1);
  });

  it('aborts the request of a closed dialog and reports a failure', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    mount(() => <NoticesDialog />);
    openNotices();
    await pass();
    expect(list()).toBe(t('app.disruptionsLoading'));
    closeNotices();
    await pass();
    expect(calls[0]!.signal.aborted).toBe(true);
    openNotices();
    await pass();
    calls[1]!.answer.resolve(reply({}, 500));
    await pass(10);
    expect($('.u-state-box').textContent).toContain('500');
  });
});

describe('proximity alarm', () => {
  it('follows the position, rings within 350 m and is switched off by a second press', async () => {
    let report!: (p: { coords: { latitude: number; longitude: number } }) => void;
    const clearWatch = vi.fn();
    geolocation({ watchPosition: (ok: typeof report) => { report = ok; return 7; }, clearWatch });
    const notes: unknown[] = [];
    vi.stubGlobal('Notification', class {
      static permission = 'granted';
      constructor(title: string, options: unknown) { notes.push([title, options]); }
    });
    mount(() => <AlarmDialog />);
    const stop = { id: 'S1', name: '<i>Stop</i>', lat: 41.5, lon: 2.4 };
    toggleAlarm(stop);
    flush();
    expect(activeAlarm()?.id).toBe('S1');
    toggleAlarm(stop);
    flush();
    expect([activeAlarm(), clearWatch.mock.calls.length]).toEqual([null, 1]);

    toggleAlarm(stop);
    report({ coords: { latitude: 41.51, longitude: 2.4 } });
    flush();
    expect(ringingAlarm()).toBeNull();
    report({ coords: { latitude: 41.501, longitude: 2.4 } });
    flush();
    await pass();
    expect($('#alarm-alert-stop-name').textContent).toBe('<i>Stop</i>');
    expect($('#alarm-alert-backdrop').getAttribute('role')).toBe('alertdialog');
    expect(notes).toEqual([[t('alarm.notifTitle'), expect.objectContaining({ body: t('alarm.notifBody', { stop: '<i>Stop</i>' }) })]]);
    expect([activeAlarm(), chime.mock.calls.length]).toEqual([null, 1]);
    click($('#btn-alarm-dismiss'));
    expect(ringingAlarm()).toBeNull();
  });
});

describe('the rest of the page', () => {
  it('says that a line of the address does not exist and clears the address', async () => {
    window.history.replaceState(null, '', '/#l99');
    mount(() => <LineNotFoundDialog />);
    followAddress(true);
    flush();
    await pass();
    expect($('#line-not-found-desc').textContent).toBe(t('app.lineNotFoundBody', { lineId: '99' }));
    click($('#line-not-found-back'));
    expect($('#line-not-found-overlay')).toBeNull();
    expect(window.location.hash).toBe('');
  });

  it('counts lines and operators in the footer and the statistics card', () => {
    mount(() => <><Stats /><HomeFooter /></>);
    expect($('#feat-lines-title').textContent).toBe(t('feat.lines.title', { n: 41 }));
    expect($('#feat-lines-desc').textContent).toContain('Mataró Bus');
    expect($('#footer-sources').textContent).toContain('5');
  });

  it('asks for the position only when asked and lists the zone under a level-two heading', async () => {
    const fetch = vi.fn(async () => reply({ stops: [] }));
    vi.stubGlobal('fetch', fetch);
    const getCurrentPosition = vi.fn();
    geolocation({ getCurrentPosition });
    const nearby = createNearby();
    mount(() => <NearbyStops nearby={nearby} />);
    await pass();
    expect($('#landing-nearby-section').classList.contains('u-hidden')).toBe(true);
    expect($('#landing-nearby-section h2')).toBeTruthy();
    expect(getCurrentPosition).not.toHaveBeenCalled();
    expect(fetch).not.toHaveBeenCalled();
    expect(zonePickerOpen()).toBe(false);
  });
});

function fakeMap() {
  return {
    setCenter: vi.fn(), zoom: () => 13, setRadius: vi.fn(), fitCircle: vi.fn(), showStops: vi.fn(),
    invalidateSize: vi.fn(), onPick: vi.fn(), destroy: vi.fn(),
  } satisfies ZoneMap;
}

describe('zone picker', () => {
  const stops = [{ id: '1', name: 'A', lines: [{ id: '1' }, { id: '2' }] }, { id: '2', name: 'B', lines: [{ id: '1' }] }];
  const fetcher = () => vi.fn(async (url: string) => reply(url.includes('geocode')
    ? { results: [{ name: 'Carrer <b>Nou</b>', lat: 41.6, lon: 2.5 }] }
    : { stops }));

  async function open() {
    // Frames on the faked clock.
    vi.stubGlobal('requestAnimationFrame', (frame: (at: number) => void) => setTimeout(() => frame(0), 16));
    const map = fakeMap();
    const applied = vi.fn();
    const [shown, setShown] = createSignal(false);
    mount(() => <ZonePickerDialog open={shown()} zone={null} createMap={() => Promise.resolve(map)} onApply={applied} onClose={() => setShown(false)} />);
    setShown(true);
    flush();
    await pass(50);
    await pass(300);
    return { map, applied, shown };
  }
  const pill = () => $('#zone-preview-pill').textContent;
  const address = () => $<HTMLInputElement>('#zone-address-input');

  it('counts the stops of the circle, searches addresses after a pause and applies the choice', async () => {
    const fetch = fetcher();
    vi.stubGlobal('fetch', fetch);
    const { map, applied, shown } = await open();
    expect(pill()).toBe(t('zones.previewFound', { stops: 2, lines: 2, r: '800 m' }));
    expect(map.showStops).toHaveBeenCalledWith(stops);
    const geocoded = () => fetch.mock.calls.filter((c) => c[0].includes('geocode')).length;
    type(address(), 'carrer');
    await pass(300);
    expect(geocoded()).toBe(0);
    await pass(20);
    expect(geocoded()).toBe(1);
    expect($('.zone-address-item-main').textContent).toBe('Carrer <b>Nou</b>');
    click($('.zone-address-item'));
    await pass(200);
    expect(address().value).toBe('Carrer <b>Nou</b>');
    click($('.zone-radius-pill[data-radius="1500"]'));
    await pass(200);
    click($('#btn-zone-picker-apply'));
    expect(applied).toHaveBeenCalledWith(41.6, 2.5, 'Carrer <b>Nou</b>', 1500, null);
    expect(shown()).toBe(false);
  });

  it('follows the language without asking again, and a refused position shows no alert', async () => {
    const fetch = fetcher();
    vi.stubGlobal('fetch', fetch);
    const alert = vi.fn();
    vi.stubGlobal('alert', alert);
    geolocation({ getCurrentPosition: (_ok: unknown, refused: (err: { code: number }) => void) => refused({ code: 1 }) });
    await open();
    await setLang('en');
    flush();
    expect(pill()).toBe(t('zones.previewFound', { stops: 2, lines: 2, r: '800 m' }));
    click($('#btn-zone-picker-gps'));
    geolocation(undefined);
    click($('#btn-zone-picker-gps'));
    await pass(300);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(alert).not.toHaveBeenCalled();
  });

  it('cancels its requests on close and ignores GPS outside a secure context', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const getCurrentPosition = vi.fn();
    geolocation({ getCurrentPosition });
    await open();
    expect(pill()).toBe(t('zones.previewLoading'));
    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: false });
    click($('#btn-zone-picker-gps'));
    expect(getCurrentPosition).not.toHaveBeenCalled();
    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: true });
    click($('#btn-zone-picker-gps'));
    expect(getCurrentPosition).toHaveBeenCalledTimes(1);
    click($('#zone-picker-close-btn'));
    await pass();
    expect(calls.map((c) => c.signal.aborted)).toEqual([true]);
  });
});

