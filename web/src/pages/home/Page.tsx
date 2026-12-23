/** `/`: the landing page and, once a line is open, the line view. */
import { createEffect, createSignal, Loading, onSettled, Show } from 'solid-js';
import { t } from '../../shared/i18n/runtime';
import { commonNs } from '../../shared/i18n/ns/common';
import { mainNs } from '../../shared/i18n/ns/main';
import { SkipLink } from '../../shared/ui/chrome';
import { lazyView } from '../../shared/ui/lazyView';
import { usePageTitle } from '../../shared/ui/mountPage';
import { AlarmDialog } from './chrome/AlarmDialog';
import { HomeFooter } from './chrome/HomeFooter';
import { HomeHeader } from './chrome/HomeHeader';
import { LineNotFoundDialog } from './chrome/LineNotFoundDialog';
import { NoticesDialog } from './chrome/NoticesDialog';
import { Landing } from './landing/Landing';
import { LinePicker } from './landing/LinePicker';
import { mapCode } from './landing/NetworkMapSection';
import { StopDialog } from './line/StopDialog';
import { catalog, catalogLine } from './state/catalog';
import { leaveLine, lineView, showLine } from './state/line';
import { activeLine, route } from './state/route';
import { startHome } from './state/start';
import { NO_CODE } from '../../shared/lineCode';

export const namespaces = [commonNs, mainNs];

const loadLineView = () => import('./line/LineView');
const LineView = lazyView(loadLineView);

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
    if (line) return t('title.activeLine', { line: lineTitle(lineView()?.data ?? catalogLine(line, catalog()), line) });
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
    const idle = setTimeout(() => { loadLineView().catch(() => {}); }, 4000);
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
          <Loading fallback={<div class="line-view-loading" />}><LineView active={Boolean(activeLine())} /></Loading>
        </Show>
      </main>
      <LinePicker />
      <StopDialog />
      <NoticesDialog />
      <AlarmDialog />
      <LineNotFoundDialog />
      <HomeFooter />
    </>
  );
}
