/** The view of one line. Loaded on demand. */
import { createEffect, onSettled, untrack } from 'solid-js';
import { LANG_EVENT, t } from '../../../shared/i18n/runtime';
import { reducedMotion } from '../../../shared/settings';
import { setExplore } from '../state/explore';
import { withLineMap } from '../state/lineMap';
import { reordering, reorderingNow, stopReordering } from '../state/reorder';
import { activeLine, direction, routeNow } from '../state/route';
import { cancelTrail } from '../state/vehicleActions';
import { createCardOrder, type CardOrder } from './layout/cardOrder';
import { useExplore } from './layout/explore';
import { markPhone, syncBannerOffset, syncPhoneMetrics, watchMetrics } from './layout/metrics';
import { bindSheetDrag } from './layout/sheetDrag';
import { SheetTabs } from './layout/SheetTabs';
import { MapCard } from './MapCard';
import { NoticeBanner, OutageBanner } from './panel/Banners';
import { DeparturesCard } from './panel/DeparturesCard';
import { DirectionBar } from './panel/DirectionBar';
import { LineBanner } from './panel/LineBanner';
import { createStation } from './panel/station';
import { TargetCard } from './panel/TargetCard';
import { ScheduleCard } from './schedule/ScheduleCard';
import { StopsCard } from './stops/StopsCard';
import { TrackSection } from './track/TrackSection';

export default function LineView(props: { active: boolean }) {
  const station = createStation();
  let grid!: HTMLElement;
  let order: CardOrder | null = null;
  let first = true;

  useExplore();

  createEffect(() => props.active, (active) => {
    if (!active) {
      setExplore(false);
      stopReordering();
    }
    // The classes of <body> change in this same turn: measure after it.
    queueMicrotask(() => {
      // The first time watchMetrics() measures, when the page is laid out anyway.
      if (first) markPhone();
      else {
        syncBannerOffset();
        syncPhoneMetrics();
      }
      first = false;
      if (active) withLineMap((map) => map.refreshSize());
    });
  });

  // Another line starts at the top; a trail belongs to the line and direction it was asked on.
  let line = routeNow().line;
  createEffect(() => [activeLine(), direction()] as const, ([next]) => {
    cancelTrail();
    withLineMap((map) => map.clearTrail());
    // After the page has its new classes: scrolling needs the layout, which is slow to do twice.
    if (next && next !== line) queueMicrotask(() => window.scrollTo?.({ top: 0, behavior: reducedMotion() ? 'auto' : 'smooth' }));
    line = next;
  });

  // The buttons' labels are read once: a language change relabels them (below).
  createEffect(reordering, (on) => { untrack(() => order?.setReordering(on)); });

  onSettled(() => {
    order = createCardOrder(grid, () => withLineMap((map) => map.refreshSize()));
    order.setReordering(reorderingNow());
    grid.addEventListener('arribo:reorder-done', stopReordering);
    const relabel = () => queueMicrotask(() => order?.relabel());
    document.addEventListener(LANG_EVENT, relabel);
    const unwatch = watchMetrics(() => withLineMap((map) => map.refreshSize()));
    const handle = grid.querySelector<HTMLElement>('.mobile-sheet-drag-handle');
    const card = grid.querySelector<HTMLElement>('.target-card');
    // It reads its place at once: in the next frame that costs nothing, here the page would be laid out for it.
    let unbind = () => {};
    const frame = requestAnimationFrame(() => {
      if (handle && card) unbind = bindSheetDrag(handle, card, () => withLineMap((map) => map.refreshSize()));
    });
    return () => {
      cancelAnimationFrame(frame);
      unbind();
      unwatch();
      document.removeEventListener(LANG_EVENT, relabel);
      grid.removeEventListener('arribo:reorder-done', stopReordering);
      order?.destroy();
      order = null;
    };
  });

  return (
    <div class={['page-view', { active: props.active }]} id="view-active-line">
      <LineBanner />
      <OutageBanner />
      <NoticeBanner />
      <DirectionBar />

      <div class="reorder-mode-banner" id="reorder-mode-banner" role="region" aria-label={t('settings.sectionOrder')} hidden={!reordering()}>
        <span class="reorder-mode-banner-label">{t('settings.sectionOrder')}</span>
        <div class="reorder-mode-banner-actions">
          <button type="button" class="reorder-mode-reset-btn" id="btn-reorder-reset" title={t('line.reorderReset')} onClick={() => order?.reset()}>{t('line.reorderReset')}</button>
          <button type="button" class="reorder-mode-done-btn" id="btn-reorder-done" onClick={stopReordering}>{t('line.reorderDone')}</button>
        </div>
      </div>

      <section class="explorer-grid line-workspace-grid" id="view-explorer-grid" aria-label={t('index.explorerAria')} ref={(el: HTMLElement) => { grid = el; }}>
        <div class="line-workspace-panel">
          <TargetCard station={station} />
          <DeparturesCard station={station} />
          <StopsCard />
          <section class="hero-eta-grid" aria-label={t('line.etaAria')}>
            <SheetTabs />
          </section>
        </div>
        <div class="line-workspace-map">
          <MapCard active={props.active} />
          <ScheduleCard />
          <TrackSection />
        </div>
      </section>
    </div>
  );
}
