/** `/`: the landing page and, once a line is open, the line view. */
import { createEffect, createSignal, Errored, lazy, Loading, onSettled, Show } from 'solid-js';
import { parsePagePath } from '../../shared/address';
import { lang, t } from '../../shared/i18n/runtime';
import { commonNs } from '../../shared/i18n/ns/common';
import { mainNs } from '../../shared/i18n/ns/main';
import { SkipLink } from '../../shared/ui/chrome';
import { lazyView, loadModule } from '../../shared/ui/lazyView';
import { usePageTitle } from '../../shared/ui/mountPage';
import { AlarmDialog } from './chrome/AlarmDialog';
import { HomeFooter } from './chrome/HomeFooter';
import { HomeHeader } from './chrome/HomeHeader';
import { LineNotFoundDialog } from './chrome/LineNotFoundDialog';
import { loadNotices, NoticesDialog } from './chrome/NoticesDialog';
import { Landing } from './landing/Landing';
import { LinePicker, loadPicker } from './landing/LinePicker';
import { loadFilters, mapCode } from './landing/NetworkMapSection';
import { StopDialog } from './line/StopDialog';
import { catalog, catalogLine } from './state/catalog';
import { leaveLine, lineView, showLine } from './state/line';
import { activeLine, route } from './state/route';
import { startHome } from './state/start';
import { served } from '../../shared/ui/served';
import { NO_CODE } from '../../shared/lineCode';

export const namespaces = [commonNs, mainNs];

/** Of a page the server wrote, its own title stays while it is the line on the screen. */
function servedTitle(page: string | undefined): string | null {
  const now = served();
  return now && page && now.article.dataset.slug === page && now.article.dataset.lang === lang() ? now.title : null;
}

const loadLineView = () => import('./line/LineView');
const LineView = lazyView(loadLineView);

const loadLineFacts = () => import('./line/LineFacts');
/** After the arrivals: without the server's text on the page, it is not on the screen for a while yet. */
const FACTS_AFTER_MS = 1500;
const LineFacts = lazy(async () => {
  if (!served()) await new Promise((done) => { setTimeout(done, FACTS_AFTER_MS); });
  return loadModule(loadLineFacts);
});
/** Until its code comes, or without it, what the server wrote stays where it was. */
function WrittenFacts() {
  const page = served();
  const here = page && parsePagePath(window.location.pathname)?.slug === page.article.dataset.slug;
  return <Show when={here}><div class="line-facts nerd-only">{page!.article}</div></Show>;
}

/** "L3 — Camí de la Serra", without repeating the code when the name starts with it. */
export function lineTitle(line: { code?: string | undefined; id?: string | undefined; name?: string | undefined } | null | undefined, fallback: string): string {
  const code = String(line?.code || line?.id || fallback).trim();
  const name = String(line?.name || '').trim();
  if (name && code === NO_CODE) return name;
  if (!name || name.toLowerCase() === code.toLowerCase()) return code;
  return !code || name.toLowerCase().startsWith(code.toLowerCase()) ? name : `${code} — ${name}`;
}

export default function HomePage() {
  usePageTitle(() => {
    const line = activeLine();
    if (line) return servedTitle(catalogLine(line, catalog())?.page) ?? t('title.activeLine', { line: lineTitle(lineView()?.data ?? catalogLine(line, catalog()), line) });
    return catalog().operators.some((o) => o.mode && o.mode !== 'bus') ? t('title.trains') : t('title.lines');
  });

  // The line view stays mounted after the first visit: its map is kept.
  const [visited, setVisited] = createSignal(false);
  createEffect(route, ({ line }) => {
    document.body.classList.toggle('is-landing-view', !line);
    document.body.classList.toggle('is-active-line-view', Boolean(line));
    if (line) {
      setVisited(true);
      showLine();
    } else {
      leaveLine();
    }
  });

  onSettled(() => {
    const stop = startHome(loadLineView, mapCode);
    // Fetched ahead, so that the first line opens without waiting for its code.
    const idle = setTimeout(() => {
      for (const load of [loadLineView, loadLineFacts, loadPicker, loadFilters, loadNotices]) load().catch(() => {});
    }, 4000);
    return () => {
      clearTimeout(idle);
      stop();
    };
  });

  return (
    <>
      <SkipLink />
      <HomeHeader />
      <main class="app-main" id="main-content" tabindex="-1">
        <Landing active={!activeLine()} />
        <Show when={visited()}>
          <Loading fallback={<>{served()?.banner}<div class="line-view-loading" /></>}><LineView active={Boolean(activeLine())} /></Loading>
        </Show>
      </main>
      <Show when={visited()}><Errored fallback={() => <WrittenFacts />}><Loading fallback={<WrittenFacts />}><LineFacts /></Loading></Errored></Show>
      <LinePicker />
      <StopDialog />
      <NoticesDialog />
      <AlarmDialog />
      <LineNotFoundDialog />
      <HomeFooter />
    </>
  );
}
