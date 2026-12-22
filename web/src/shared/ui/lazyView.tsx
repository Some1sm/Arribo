/**
 * Parts of a page whose code loads on demand. A file that does not arrive (connection lost, or a
 * new version published meanwhile) must not stop the page: an error nobody takes halts every
 * update in Solid. Here the load is tried again once, and then a message takes the part's place.
 */
import { Errored, lazy, type Component } from 'solid-js';
import { t } from '../i18n/runtime';

const RETRY_MS = 1500;

/** Loads a module; one failure is retried after a moment, or as soon as the connection is back. */
export async function loadModule<T>(load: () => Promise<T>): Promise<T> {
  try {
    return await load();
  } catch {
    await new Promise<void>((resolve) => {
      const done = () => {
        clearTimeout(timer);
        window.removeEventListener('online', done);
        resolve();
      };
      const timer = setTimeout(done, RETRY_MS);
      window.addEventListener('online', done);
    });
    return load();
  }
}

/** A failed file may be remembered by the browser, so the way out is loading the page again. */
export function LoadFailed() {
  return (
    <div class="load-failed" role="alert">
      <p>{t('util.loadFailed')}</p>
      <button type="button" class="btn-secondary" onClick={() => location.reload()}>{t('util.reload')}</button>
    </div>
  );
}

/** Any error below stays below: the message replaces this part and the rest keeps working. */
export function failed(error: unknown) {
  console.error(error);
  return <LoadFailed />;
}

export function lazyView<P extends object>(load: () => Promise<{ default: Component<P> }>): Component<P> {
  const View = lazy(() => loadModule(load)) as Component<P>;
  return (props: P) => <Errored fallback={failed}><View {...props} /></Errored>;
}
