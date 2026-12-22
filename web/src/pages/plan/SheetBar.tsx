/** Mobile: the handle of the bottom sheet (drag or tap) and the three view buttons. */
import { untrack } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { t } from '../../shared/i18n/runtime';
import { ListIcon, MapSmallIcon, SplitIcon } from './icons';
import type { Planner } from './planner';
import type { SheetState } from './sheet';

export function SheetBar(props: { planner: Planner }) {
  const planner = untrack(() => props.planner);
  const sheet = planner.sheet;
  let drag: { y: number; height: number; moved: boolean; delta: number } | null = null;
  let ignoreClick = false;

  const finish = (bar: HTMLElement) => {
    if (!drag) return;
    const { moved, delta } = drag;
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
    const current = sheet.state.now;
    if (delta <= -140) sheet.set('expanded');
    else if (delta >= 140) sheet.set('peek');
    else if (delta <= -30) sheet.set(current === 'peek' ? 'split' : 'expanded');
    else if (delta >= 30) sheet.set(current === 'expanded' ? 'split' : 'peek');
    else sheet.set(current);
  };

  const onPointerDown = (e: PointerEvent & { currentTarget: HTMLElement }) => {
    if ((e.target as Element).closest('.sheet-toggle-btn') || (e.button !== undefined && e.button !== 0)) return;
    const height = sheet.refs.sidebar?.getBoundingClientRect().height ?? 0;
    drag = { y: e.clientY, height, moved: false, delta: 0 };
    e.currentTarget.classList.add('is-dragging');
    e.currentTarget.setPointerCapture?.(e.pointerId);
    if (sheet.refs.sidebar && height > 0) sheet.refs.sidebar.style.transition = 'none';
  };

  const onPointerMove = (e: PointerEvent) => {
    if (!drag) return;
    drag.delta = e.clientY - drag.y;
    if (Math.abs(drag.delta) >= 8) drag.moved = true;
    const sidebar = sheet.refs.sidebar;
    if (!drag.moved || !sidebar || drag.height <= 0) return;
    const room = sidebar.parentElement?.getBoundingClientRect().height || window.innerHeight || 700;
    sidebar.style.height = `${Math.round(Math.max(54, Math.min(room * 0.92, drag.height - drag.delta)))}px`;
  };

  const button = (state: SheetState, id: string, title: string, icon: () => JSX.Element, label: JSX.Element) => (
    <button type="button" class={['sheet-toggle-btn', { active: sheet.state() === state }]} id={id} title={title} onClick={() => sheet.set(state)}>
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
