/** Mobile: the handle of the bottom sheet (drag or tap) and the three view buttons. */
import { untrack } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { t } from '../../shared/i18n/runtime';
import { ListIcon, MapSmallIcon, SplitIcon } from './icons';
import type { Planner } from './planner';
import type { SheetState } from './sheet';

const SNAPS: readonly SheetState[] = ['peek', 'split', 'expanded'];
/** The heights the stylesheet gives each view (.sheet-peek, .sheet-split, .sheet-expanded). */
const heightOf = (state: SheetState, room: number) => (state === 'peek' ? 125 : room * (state === 'split' ? 0.55 : 0.88));
const roomOf = (sidebar?: HTMLElement) => sidebar?.parentElement?.getBoundingClientRect().height || window.innerHeight || 700;
/** Where a released sheet comes to rest: the nearest view on the side it was dragged to. */
function restAt(current: SheetState, delta: number, height: number, room: number): SheetState {
  if (Math.abs(delta) < 30) return current;
  const at = SNAPS.indexOf(current);
  const ahead = delta < 0 ? SNAPS.slice(at + 1) : SNAPS.slice(0, at);
  const gap = (state: SheetState) => Math.abs(heightOf(state, room) - height);
  return ahead.reduce<SheetState | null>((best, state) => (best === null || gap(state) < gap(best) ? state : best), null) ?? current;
}

export function SheetBar(props: { planner: Planner }) {
  const planner = untrack(() => props.planner);
  const sheet = planner.sheet;
  let drag: { y: number; height: number; moved: boolean; delta: number } | null = null;
  let ignoreClick = false;

  const finish = (bar: HTMLElement) => {
    if (!drag) return;
    const { moved, delta, height } = drag;
    drag = null;
    bar.classList.remove('is-dragging');
    const sidebar = sheet.refs.sidebar;
    if (sidebar) {
      sidebar.style.transition = '';
      sidebar.style.height = '';
    }
    if (!moved) return;
    ignoreClick = true;
    setTimeout(() => { ignoreClick = false; }, 120);
    sheet.set(restAt(sheet.state.now, delta, height - delta, roomOf(sidebar)));
  };

  const onPointerDown = (e: PointerEvent) => {
    if (e.button !== undefined && e.button !== 0) return;
    drag = { y: e.clientY, height: sheet.refs.sidebar?.getBoundingClientRect().height ?? 0, moved: false, delta: 0 };
    // On what was pressed, so that a tap on a button still presses it.
    (e.target as Element).setPointerCapture?.(e.pointerId);
  };

  /** The whole bar can be dragged, its buttons too: it only counts as a drag after 8 px. */
  const onPointerMove = (e: PointerEvent & { currentTarget: HTMLElement }) => {
    if (!drag) return;
    drag.delta = e.clientY - drag.y;
    const sidebar = sheet.refs.sidebar;
    if (!drag.moved && Math.abs(drag.delta) >= 8) {
      drag.moved = true;
      e.currentTarget.classList.add('is-dragging');
      if (sidebar && drag.height > 0) sidebar.style.transition = 'none';
    }
    if (!drag.moved || !sidebar || drag.height <= 0) return;
    const height = Math.round(Math.max(54, Math.min(roomOf(sidebar) * 0.92, drag.height - drag.delta)));
    // The view heights are !important in the stylesheet: without it the sheet does not move.
    sidebar.style.setProperty('height', `${height}px`, 'important');
  };

  const button = (state: SheetState, id: string, title: string, icon: () => JSX.Element, label: JSX.Element) => (
    <button type="button" class={['sheet-toggle-btn', { active: sheet.state() === state }]} id={id} title={title} onClick={() => { if (!ignoreClick) sheet.set(state); }}>
      {icon()}
      {label}
    </button>
  );

  return (
    <div class="plan-sheet-bar" id="plan-sheet-bar" title={t('plan.sheetBarTitle')}
      onPointerDown={onPointerDown} onPointerMove={onPointerMove}
      onPointerUp={(e) => finish(e.currentTarget)} onPointerCancel={(e) => finish(e.currentTarget)}
      onClick={(e) => {
        if (ignoreClick || (e.target as Element).closest('.sheet-toggle-btn')) return;
        sheet.set(sheet.state.now === 'split' ? 'expanded' : 'split');
      }}>
      <div class="sheet-drag-pill" id="sheet-drag-pill" />
      <div class="sheet-view-toggles">
        {button('peek', 'btn-sheet-map', t('plan.sheetMapTitle'), MapSmallIcon, <span>{t('plan.sheetMap')}</span>)}
        {button('split', 'btn-sheet-split', t('plan.sheetSplitTitle'), SplitIcon, <span>{t('plan.sheetSplit')}</span>)}
        {button('expanded', 'btn-sheet-routes', t('plan.sheetRoutesTitle'), ListIcon,
          <span id="label-sheet-routes">{planner.routeCount() ? t('plan.routesCount', { n: planner.routeCount() }) : t('plan.sheetRoutes')}</span>)}
      </div>
    </div>
  );
}
