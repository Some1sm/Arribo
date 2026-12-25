/**
 * The line's page as the server writes it, under the live view: timetable, stops and towns with
 * their links. Without an answer from the server it is all there is, and it says so.
 */
import { createEffect, createMemo, createSignal, Show, untrack } from 'solid-js';
import { parsePagePath } from '../../../shared/address';
import { ApiError, LatestRequest } from '../../../shared/api/client';
import { fetchPage, type PageFacts } from '../../../shared/api/pages';
import { catalanDay, markNext, showDay, writtenDay } from '../../../shared/factsDay';
import { lang } from '../../../shared/i18n/runtime';
import { savedPage, savePage } from '../../../shared/savedPages';
import { SavedNote } from '../../../shared/ui/SavedNote';
import { served } from '../../../shared/ui/served';
import { catalog, catalogLine } from '../state/catalog';
import { lineFailed, lineView } from '../state/line';
import { activeLine, addressOf } from '../state/route';
import '../../../styles/line-facts.css';

/** The live view goes first: a page of our own server can wait for it. */
const WAIT_MS = 2500;
const AGAIN_MS = 30_000;
/** With nothing of the line after this long, its timetable is worth more than an empty map. */
const LATE_MS = 4000;

/** What the server just sent, when it is of this address and not of a tab left open since yesterday. */
function servedFor(path: string): PageFacts | null {
  const now = served();
  const page = parsePagePath(path);
  return now && page && now.article.dataset.slug === page.slug && now.article.dataset.lang === page.lang
    && writtenDay(now.article) === catalanDay() ? now : null;
}

export default function LineFacts() {
  const [article, setArticle] = createSignal<HTMLElement | null>(null);
  const [savedAt, setSavedAt] = createSignal(0);
  const [today, setToday] = createSignal(true);
  /** Nothing of the line has arrived: there are no stops nor times on the screen. */
  const [late, setLate] = createSignal('');
  const alone = () => (lineFailed() || late() === activeLine()) && lineView()?.line !== activeLine();
  createEffect(activeLine, (line) => {
    const timer = line ? setTimeout(() => setLate(line), LATE_MS) : undefined;
    return () => { clearTimeout(timer); setLate(''); };
  });

  const path = createMemo(() => {
    const line = activeLine();
    lang();
    return line && catalogLine(line, catalog())?.page ? addressOf(line) : null;
  });

  const show = (page: PageFacts, at: number) => {
    setSavedAt(at);
    setToday(showDay(page.article, catalanDay()));
    if (at) markNext(page.article);
    setArticle(page.article);
  };

  createEffect(() => [path(), alone()] as const, ([at, onlySaved]) => {
    if (!at) {
      setArticle(null);
      return undefined;
    }
    const ready = servedFor(at);
    if (ready) {
      show(ready, 0);
      void savePage(at, ready);
      return undefined;
    }
    if (untrack(article)?.dataset.slug !== parsePagePath(at)?.slug) setArticle(null);
    const request = new LatestRequest();
    let wanted = true;
    let fresh = false;
    const showSaved = () => {
      void savedPage(at).then((page) => { if (page && wanted && !fresh) show(page, page.savedAt); });
    };
    if (onlySaved) showSaved();
    let timer: ReturnType<typeof setTimeout>;
    const ask = () => {
      fetchPage(at, request).then((page) => {
        if (!page || !wanted) return;
        fresh = true;
        void savePage(at, page);
        show(page, 0);
      }).catch((err: unknown) => {
        if (!wanted) return;
        if (!untrack(article)) showSaved();
        if (!(err instanceof ApiError)) timer = setTimeout(ask, AGAIN_MS);
      });
    };
    timer = setTimeout(ask, onlySaved ? 0 : WAIT_MS);
    return () => {
      clearTimeout(timer);
      wanted = false;
      request.cancel();
    };
  });

  return (
    <Show when={article()}>
      <div class={['line-facts', { 'is-alone': alone(), 'nerd-only': !alone() }]}>
        <Show when={savedAt() || !today()}><SavedNote at={savedAt()} today={today()} /></Show>
        {article()}
      </div>
    </Show>
  );
}
