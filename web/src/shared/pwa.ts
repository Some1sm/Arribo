/**
 * Service worker registration, the "new version" button and the offline banner.
 * An update waits until the user accepts it.
 */
import { LANG_EVENT, lang, t } from './i18n/runtime';

export interface ConnectivityEvent {
  offline: boolean;
  /** True when the browser just came back online: refresh what is on screen. */
  recovered: boolean;
}

const ALL_NAMESPACES = ['common', 'main', 'plan', 'dades', 'static'];
const listeners = new Set<(event: ConnectivityEvent) => void>();
let initialized = false;
let accepted = false;
let reloaded = false;
// navigator.onLine can be stuck on false; a request that worked overrules it.
let verifiedOnline = false;
let apply: ((offline: boolean, recovered: boolean) => void) | null = null;

export const connectivity = {
  isOffline: (): boolean => !verifiedOnline && navigator.onLine === false,
  /** Call after a request succeeded. */
  markOnline(): void {
    const wasOffline = document.documentElement.classList.contains('is-offline');
    if (navigator.onLine === false) verifiedOnline = true;
    if (wasOffline) apply?.(false, false);
    else for (const listener of listeners) listener({ offline: false, recovered: false });
  },
  sync(): void {
    apply?.(connectivity.isOffline(), false);
  },
  /** Returns the unsubscribe. */
  subscribe(listener: (event: ConnectivityEvent) => void): () => void {
    listeners.add(listener);
    return () => listeners.delete(listener);
  },
};

export async function applyUpdate(): Promise<void> {
  const registration = await navigator.serviceWorker?.getRegistration();
  if (!registration?.waiting) return;
  accepted = true;
  registration.waiting.postMessage({ type: 'SKIP_WAITING' });
}

export function initPwa({ register = !import.meta.env.DEV }: { register?: boolean } = {}): void {
  if (initialized) return;
  initialized = true;

  const banner = document.createElement('div');
  banner.className = 'connection-banner';
  banner.setAttribute('role', 'status');
  banner.hidden = true;
  const update = document.createElement('button');
  update.type = 'button';
  update.className = 'update-banner';
  update.setAttribute('role', 'status');
  update.setAttribute('aria-live', 'polite');
  update.hidden = true;
  update.addEventListener('click', applyUpdate);
  const dismiss = document.createElement('button');
  dismiss.type = 'button';
  dismiss.className = 'update-banner-dismiss';
  dismiss.textContent = '×';
  dismiss.hidden = true;
  document.body.append(banner, update, dismiss);

  const placeDismiss = () => {
    if (dismiss.hidden) return;
    const r = update.getBoundingClientRect();
    if (!r.width) return;
    Object.assign(dismiss.style, {
      left: `${Math.round(r.right - 34)}px`,
      top: `${Math.round(r.top + (r.height - 28) / 2)}px`,
      bottom: 'auto',
      right: 'auto',
      transform: 'none',
    });
  };
  const labels = () => {
    update.textContent = t('pwa.updateAvailable');
    dismiss.setAttribute('aria-label', t('pwa.dismissUpdate'));
    banner.textContent = t('pwa.offlineBanner');
    if (!update.hidden) placeDismiss();
  };
  labels();
  document.addEventListener(LANG_EVENT, labels);
  window.addEventListener('resize', placeDismiss);

  apply = (offline, recovered) => {
    document.documentElement.classList.toggle('is-offline', offline);
    banner.hidden = !offline;
    labels();
    for (const listener of listeners) listener({ offline, recovered });
  };
  window.addEventListener('online', () => {
    verifiedOnline = false;
    apply?.(false, true);
  });
  window.addEventListener('offline', () => {
    verifiedOnline = false;
    apply?.(true, false);
  });
  apply(connectivity.isOffline(), !connectivity.isOffline());

  if (!register || !('serviceWorker' in navigator)) return;
  const start = async () => {
    try {
      const container = navigator.serviceWorker;
      const registration = await container.register('/sw.js');
      let dismissed: ServiceWorker | null = null;
      dismiss.addEventListener('click', () => {
        dismissed = registration.waiting;
        update.hidden = true;
        dismiss.hidden = true;
      });
      const warm = () => {
        const current = lang();
        if (current === 'ca') return;
        const message = () => ({ type: 'WARM_LOCALE', lang: lang(), namespaces: [...ALL_NAMESPACES] });
        const worker = registration.active || container.controller;
        if (worker) worker.postMessage(message());
        else container.ready?.then((ready) => {
          if (lang() !== 'ca') ready.active?.postMessage(message());
        }).catch(() => {});
      };
      warm();
      document.addEventListener(LANG_EVENT, warm);
      const inspect = () => {
        const show = Boolean(registration.waiting && registration.waiting !== dismissed);
        update.hidden = !show;
        dismiss.hidden = !show;
        if (show) requestAnimationFrame(placeDismiss);
      };
      inspect();
      registration.addEventListener('updatefound', () => {
        inspect();
        (registration.installing || registration.waiting)?.addEventListener('statechange', inspect);
      });
      document.addEventListener('visibilitychange', () => {
        if (document.hidden) return;
        inspect();
        registration.update?.()?.catch?.(() => {});
      });
      container.addEventListener('controllerchange', () => {
        inspect();
        if (!accepted || reloaded) return;
        reloaded = true;
        location.reload();
      });
    } catch { /* the online app works without a worker */ }
  };
  if (document.readyState === 'complete') void start();
  else window.addEventListener('load', () => void start(), { once: true });
}
