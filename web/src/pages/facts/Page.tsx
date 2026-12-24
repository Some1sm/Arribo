/**
 * The pages of stops and towns: what the server wrote, inside the frame of the site, and at a stop
 * the live departures and the button that saves it. Everything else already works without this.
 */
import { createSignal, onSettled, Show } from 'solid-js';
import { pagePath, parsePagePath } from '../../shared/address';
import { ApiError, LatestRequest } from '../../shared/api/client';
import { fetchPage, type PageFacts } from '../../shared/api/pages';
import { commonNs } from '../../shared/i18n/ns/common';
import { mainNs } from '../../shared/i18n/ns/main';
import { staticNs } from '../../shared/i18n/ns/static';
import { LANG_EVENT, lang, t } from '../../shared/i18n/runtime';
import { catalanDay, coversDay } from '../../shared/factsDay';
import { connectivity } from '../../shared/pwa';
import { savedPage, savePage } from '../../shared/savedPages';
import { SavedNote } from '../../shared/ui/SavedNote';
import { served } from '../../shared/ui/served';
import { StaticShell } from '../../shared/ui/StaticShell';
import { startStop } from './stop';

export const namespaces = [commonNs, mainNs, staticNs];

const RETRY_MS = 10_000;

type Shown = { article: HTMLElement; savedAt: number };

export default function FactsPage() {
  const now = served();
  const [shown, setShown] = createSignal<Shown | null>(now ? { article: now.article, savedAt: 0 } : null);
  const [missing, setMissing] = createSignal<'' | 'missing' | 'gone'>('');
  const today = () => shown()?.article.dataset.kind !== 'stop' || coversDay(shown()!.article, catalanDay());

  onSettled(() => {
    const place = parsePagePath(window.location.pathname);
    if (!place) {
      // The empty frame, asked for by its own name.
      window.location.replace('/');
      return undefined;
    }
    let stop = () => {};
    let alive = true;
    if (now) {
      if (place.kind === 'stop') {
        void savePage(window.location.pathname, now);
        stop = startStop(now.article);
      }
    }
    const put = (page: PageFacts, savedAt: number) => {
      stop();
      stop = () => {};
      document.title = page.title;
      setMissing('');
      setShown({ article: page.article, savedAt });
      if (place.kind === 'stop') stop = startStop(page.article);
    };
    // No signal: the worker sent the empty frame. What was saved goes in it until the page itself comes.
    const request = new LatestRequest();
    let complete = Boolean(now);
    const refresh = () => {
      if (complete || document.hidden) return;
      fetchPage(window.location.pathname, request).then((page) => {
        if (!alive || !page) return;
        complete = true;
        clearInterval(timer);
        put(page, 0);
        if (place.kind === 'stop') void savePage(window.location.pathname, page);
      }).catch((err: unknown) => {
        if (!alive || !(err instanceof ApiError) || err.status !== 404) return;
        complete = true;
        clearInterval(timer);
        if (!shown()) setMissing('gone');
      });
    };
    let timer = complete ? undefined : setInterval(refresh, RETRY_MS);
    if (!complete) {
      void savedPage(window.location.pathname).then((kept) => {
        if (!alive || complete) return;
        if (kept) put(kept, kept.savedAt);
        else setMissing('missing');
      });
      refresh();
    }
    const again = connectivity.subscribe(({ recovered }) => { if (recovered) refresh(); });
    // The texts of the page's own language also arrive with this event.
    const inLanguage = () => { if (lang() !== place.lang) window.location.replace(pagePath(place.kind, place.slug, lang())); };
    document.addEventListener(LANG_EVENT, inLanguage);
    // Left open since yesterday: its timetable is of another day.
    const wake = () => {
      if (document.hidden || place.kind !== 'stop' || !complete || !shown() || coversDay(shown()!.article, catalanDay())) return;
      complete = false;
      clearInterval(timer);
      timer = setInterval(refresh, RETRY_MS);
      refresh();
    };
    document.addEventListener('visibilitychange', wake);
    return () => {
      alive = false;
      clearInterval(timer);
      request.dispose();
      stop();
      again();
      document.removeEventListener(LANG_EVENT, inLanguage);
      document.removeEventListener('visibilitychange', wake);
    };
  });

  return (
    <StaticShell pill={t('facts.pill')}>
      <Show when={shown()?.savedAt}>{(at) => <SavedNote at={at()} today={today()} />}</Show>
      {shown()?.article}
      <Show when={missing()}>
        <div class="facts-missing" role="status">
          <h1>{t(missing() === 'gone' ? 'facts.goneTitle' : 'facts.missingTitle')}</h1>
          <p>{t(missing() === 'gone' ? 'facts.goneText' : 'facts.missingText')}</p>
          <p>
            <Show when={missing() !== 'gone'}><button type="button" class="btn btn-primary" onClick={() => window.location.reload()}>{t('facts.retry')}</button>{' '}</Show>
            <a class="btn btn-secondary" href="/">{t('dades.navMap')}</a>
          </p>
        </div>
      </Show>
    </StaticShell>
  );
}
