/** The direction buttons and the countdown to the next refresh. */
import { createMemo, For, Show } from 'solid-js';
import { t } from '../../../../shared/i18n/runtime';
import { loadingLine, refreshIn } from '../../state/line';
import { direction, setDirection } from '../../state/route';
import { useLine } from './LineBanner';

/** "Cap a X" of the API in the visitor's language. */
export function directionName(name: string | undefined): string {
  const towards = /^Cap a\s+(.+)$/i.exec(String(name ?? '').trim());
  return towards ? t('rail.toward', { name: towards[1]! }) : String(name ?? '');
}

export function DirectionBar() {
  const { data, known } = useLine();
  const directions = createMemo(() => {
    const own = known()?.directions;
    return own?.length ? own : data()?.directions ?? [];
  });
  const active = (id: string) => String(direction()) === id;
  const classes = (id: string) => ['btn-direction', { active: active(id), loading: active(id) && loadingLine() }];

  return (
    <section class="direction-bar" aria-label={t('line.dirAria')}>
      <div
        class="direction-toggle-group"
        id="direction-toggle-group"
        onClick={(e) => {
          const id = (e.target as Element).closest('.btn-direction')?.getAttribute('data-dir-id');
          if (id) setDirection(id);
        }}
      >
        <Show
          when={directions().length}
          fallback={(
            <button type="button" class="btn-direction active" data-dir-id="1">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="m9 18 6-6-6-6" /></svg>
              <span>{t('line.singleDir')}</span>
            </button>
          )}
        >
          <For each={directions()} keyed={false}>
            {(d, i) => (
              <button type="button" class={classes(String(d().dirId))} data-dir-id={String(d().dirId)} title={directionName(d().name)}>
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d={i === 0 ? 'm9 18 6-6-6-6' : 'm15 18-6-6 6-6'} /></svg>
                <span>{directionName(d().name)}</span>
              </button>
            )}
          </For>
          <button type="button" class={classes('both')} data-dir-id="both" title={t('line.bothTitle')}>
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="17 1 21 5 17 9" /><path d="M3 11V9a4 4 0 0 1 4-4h14" /><polyline points="7 23 3 19 7 15" /><path d="M21 13v2a4 4 0 0 1-4 4H3" /></svg>
            <span>{t('line.both')}</span>
          </button>
        </Show>
      </div>

      <div class="direction-bar-end">
        <div class="refresh-status">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10" /><polyline points="12 6 12 12 16 14" /></svg>
          <span class="countdown-label-text" id="countdown-label">{t('map.refreshIn', { n: refreshIn() })}</span>
        </div>
      </div>
    </section>
  );
}
