import { beforeEach, describe, expect, it, vi } from 'vitest';
import { until } from './helpers';

const posted: unknown[] = [];
let waiting: { postMessage: ReturnType<typeof vi.fn> } | null = null;
const registration = Object.assign(new EventTarget(), {
  active: { postMessage: (m: unknown) => posted.push(m) },
  installing: null,
  update: vi.fn(() => Promise.reject(new Error('offline'))),
});
Object.defineProperty(registration, 'waiting', { get: () => waiting });
const container = Object.assign(new EventTarget(), {
  controller: null,
  ready: Promise.resolve(registration),
  register: vi.fn(async (_url: string) => registration),
  getRegistration: async () => registration,
});
const reload = vi.fn();

async function start(lang = 'ca') {
  vi.resetModules();
  document.body.innerHTML = '';
  localStorage.setItem('arribo_lang', lang);
  const i18n = await import('../src/shared/i18n/runtime');
  const { commonNs } = await import('../src/shared/i18n/ns/common');
  await i18n.initI18n([commonNs]);
  const pwa = await import('../src/shared/pwa');
  pwa.initPwa({ register: true });
  pwa.initPwa({ register: true });
  await until(() => container.register.mock.calls.length > 0);
  await new Promise((r) => setTimeout(r, 0));
  return {
    i18n,
    pwa,
    banner: document.querySelector<HTMLElement>('.connection-banner')!,
    update: document.querySelector<HTMLButtonElement>('.update-banner')!,
  };
}

beforeEach(() => {
  posted.length = 0;
  waiting = null;
  container.register.mockClear();
  registration.update.mockClear();
  reload.mockClear();
  Object.defineProperty(navigator, 'serviceWorker', { configurable: true, value: container });
  vi.spyOn(document, 'readyState', 'get').mockReturnValue('complete');
});

describe('pwa', () => {
  it('registers once, with translated banners that follow the language', async () => {
    const { i18n, banner, update } = await start();
    expect(container.register).toHaveBeenCalledTimes(1);
    expect(container.register).toHaveBeenCalledWith('/sw.js');
    expect(document.querySelectorAll('.update-banner')).toHaveLength(1);
    expect(update.hidden).toBe(true);
    const catalan = banner.textContent;
    expect(catalan).not.toMatch(/^pwa\./);
    await i18n.setLang('en');
    expect(banner.textContent).not.toBe(catalan);
    expect(posted).toContainEqual({ type: 'WARM_LOCALE', lang: 'en', namespaces: ['common', 'main', 'plan', 'dades', 'static'] });
  });

  it('warms no locale for Catalan', async () => {
    await start('ca');
    expect(posted).toEqual([]);
  });

  it('shows the offline banner and reports recovery', async () => {
    const { pwa, banner } = await start();
    const events: unknown[] = [];
    pwa.connectivity.subscribe((e) => events.push(e));
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
    window.dispatchEvent(new Event('offline'));
    expect([banner.hidden, pwa.connectivity.isOffline(), document.documentElement.classList.contains('is-offline')]).toEqual([false, true, true]);
    pwa.connectivity.markOnline();
    expect(banner.hidden).toBe(true);
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(true);
    window.dispatchEvent(new Event('online'));
    expect(events.at(-1)).toEqual({ offline: false, recovered: true });
  });

  it('offers a waiting update, applies it on click and reloads once', async () => {
    waiting = { postMessage: vi.fn() };
    vi.stubGlobal('location', { reload, protocol: 'https:' });
    const { update } = await start();
    expect(update.hidden).toBe(false);
    container.dispatchEvent(new Event('controllerchange'));
    expect(reload).not.toHaveBeenCalled();
    update.click();
    await until(() => waiting!.postMessage.mock.calls.length > 0);
    expect(waiting.postMessage).toHaveBeenCalledWith({ type: 'SKIP_WAITING' });
    container.dispatchEvent(new Event('controllerchange'));
    container.dispatchEvent(new Event('controllerchange'));
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('stays dismissed, and checks for updates when visible again', async () => {
    waiting = { postMessage: vi.fn() };
    const { update } = await start();
    document.querySelector<HTMLButtonElement>('.update-banner-dismiss')!.click();
    document.dispatchEvent(new Event('visibilitychange'));
    expect(update.hidden).toBe(true);
    expect(registration.update).toHaveBeenCalled();
  });

  it('warms the locale through the ready worker when none is active yet', async () => {
    const active = registration.active;
    Object.assign(registration, { active: null });
    let ready!: (value: unknown) => void;
    const before = container.ready;
    Object.assign(container, { ready: new Promise((done) => { ready = done; }) });
    await start('en');
    expect(posted).toEqual([]);
    Object.assign(registration, { active });
    ready(registration);
    await new Promise((r) => setTimeout(r, 0));
    Object.assign(container, { ready: before });
    expect(posted).toContainEqual(expect.objectContaining({ type: 'WARM_LOCALE', lang: 'en' }));
  });

  it('hides the button in a tab whose update another tab applied, without reloading it', async () => {
    waiting = { postMessage: vi.fn() };
    vi.stubGlobal('location', { reload, protocol: 'https:' });
    const { update } = await start();
    expect(update.hidden).toBe(false);
    waiting = null;
    container.dispatchEvent(new Event('controllerchange'));
    expect(update.hidden).toBe(true);
    expect(reload).not.toHaveBeenCalled();
  });
});
