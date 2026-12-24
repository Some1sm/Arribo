/** The stops of the line in a row that scrolls sideways, one row per direction. */
import { createEffect, createMemo, For, onSettled, Show } from 'solid-js';
import { stopId, type LineStop, type Vehicle } from '../../../../shared/api/line';
import { t } from '../../../../shared/i18n/runtime';
import { chooseTarget, lineView, targetStopId, type LineView } from '../../state/line';
import { setDirection } from '../../state/route';
import { bothDirections } from '../stops/stops';
import { stepState, vehiclesOfDirection } from './timeline';
import { held } from '../../../../shared/ui/held';

const STEP_PX = 260;
/** A drag shorter than this is still a click. */
const DRAG_PX = 4;

function syncArrows(track: HTMLElement): void {
  const wrapper = track.closest('.corridor-timeline-wrapper');
  if (!wrapper) return;
  const scrolls = track.scrollWidth > track.clientWidth + 2;
  wrapper.querySelector('.btn-timeline-scroll-left')?.classList.toggle('is-disabled', track.scrollLeft <= 5 || !scrolls);
  wrapper.querySelector('.btn-timeline-scroll-right')?.classList.toggle('is-disabled', Math.ceil(track.scrollLeft + track.clientWidth) >= track.scrollWidth - 5 || !scrolls);
}

/** Wheel, drag, arrows and clicks of every track in `box`. Returns the cleanup. */
function watchTracks(box: HTMLElement): () => void {
  let drag: { track: HTMLElement; x: number; from: number } | null = null;
  let dragged = false;
  let release: ReturnType<typeof setTimeout> | undefined;
  const trackOf = (event: Event) => (event.target as Element).closest<HTMLElement>('.corridor-timeline-track');

  const wheel = (e: WheelEvent) => {
    const track = trackOf(e);
    if (!track || e.deltaY === 0 || Math.abs(e.deltaY) < Math.abs(e.deltaX)) return;
    e.preventDefault();
    track.scrollLeft += e.deltaY * 1.2;
  };
  const move = (e: MouseEvent) => {
    if (!drag) return;
    const dx = e.pageX - drag.x;
    if (Math.abs(dx) > DRAG_PX) {
      dragged = true;
      e.preventDefault();
    }
    drag.track.scrollLeft = drag.from - dx;
  };
  const up = () => {
    drag?.track.classList.remove('is-dragging');
    drag = null;
    window.removeEventListener('mousemove', move);
    window.removeEventListener('mouseup', up);
    // The click that ends a drag comes first.
    release = setTimeout(() => { dragged = false; }, 60);
  };
  const down = (e: MouseEvent) => {
    const track = trackOf(e);
    if (!track || (e.target as Element).closest('button')) return;
    drag = { track, x: e.pageX, from: track.scrollLeft };
    dragged = false;
    clearTimeout(release);
    track.classList.add('is-dragging');
    window.addEventListener('mousemove', move);
    window.addEventListener('mouseup', up);
  };
  const scroll = (e: Event) => {
    const track = trackOf(e);
    if (track) syncArrows(track);
  };
  const click = (e: MouseEvent) => {
    const target = e.target as Element;
    const arrow = target.closest('.btn-timeline-scroll');
    if (arrow) {
      const track = arrow.closest('.corridor-timeline-wrapper')?.querySelector<HTMLElement>('.corridor-timeline-track');
      track?.scrollBy({ left: arrow.classList.contains('btn-timeline-scroll-left') ? -STEP_PX : STEP_PX, behavior: 'smooth' });
      return;
    }
    const only = target.closest<HTMLElement>('.btn-timeline-select-dir');
    if (only) return setDirection(only.dataset['dirId'] ?? '');
    const step = target.closest<HTMLElement>('.corridor-step');
    if (step?.dataset['targetId'] && !dragged) chooseTarget(step.dataset['targetId']);
  };

  box.addEventListener('wheel', wheel, { passive: false });
  box.addEventListener('mousedown', down);
  box.addEventListener('scroll', scroll, { capture: true, passive: true });
  box.addEventListener('click', click);
  return () => {
    box.removeEventListener('wheel', wheel);
    box.removeEventListener('mousedown', down);
    box.removeEventListener('scroll', scroll, { capture: true });
    box.removeEventListener('click', click);
    window.removeEventListener('mousemove', move);
    window.removeEventListener('mouseup', up);
    clearTimeout(release);
  };
}

const hasStops = (view: LineView): boolean =>
  Boolean(view.data.stops?.length || bothDirections(view.data, view.direction)?.some((group) => group.stops.length));

export function Timeline() {
  let box!: HTMLDivElement;
  // A refresh that lost its stops keeps what was drawn of this line and direction.
  const source = createMemo((previous?: LineView | null): LineView | null => {
    const next = lineView();
    if (!next || hasStops(next)) return next;
    return previous && previous.line === next.line && previous.direction === next.direction ? previous : next;
  });
  const groups = createMemo(() => {
    const view = source();
    return view ? bothDirections(view.data, view.direction) : null;
  });
  const both = held(groups);
  const vehicles = createMemo(() => source()?.data.activeBuses ?? []);
  const view = held(source);
  let resizes: ResizeObserver | null = null;

  // Also when a row first gets a width: the line view can be hidden while it draws.
  const arrowsOf = (track: HTMLElement) => {
    if (typeof ResizeObserver !== 'undefined') {
      resizes ??= new ResizeObserver((entries) => { for (const e of entries) syncArrows(e.target as HTMLElement); });
      resizes.observe(track);
    }
  };
  // After everything this answer draws: measuring in between would lay the page out twice.
  createEffect(lineView, () => queueMicrotask(() => box.querySelectorAll<HTMLElement>('.corridor-timeline-track').forEach(syncArrows)));
  onSettled(() => {
    const unwatch = watchTracks(box);
    return () => {
      unwatch();
      resizes?.disconnect();
    };
  });

  return (
    <div ref={box} class={['corridor-timeline', { 'multi-dir-grid': Boolean(groups()) }]} id="corridor-timeline-container">
      <Show when={source()}>
        <Show
          when={groups()}
          fallback={
            <Show when={view().data.stops?.length}>
              <Track stops={view().data.stops!} vehicles={vehicles()} attach={arrowsOf} />
            </Show>
          }
        >
          <For each={both()} keyed={false}>
            {(group, i) => (
              <div class="timeline-dir-section">
                <div class="timeline-dir-header">
                  <div class="timeline-dir-header-title">
                    <span class="timeline-dir-icon">{i === 0 ? '➔' : '⬅'}</span>
                    <strong>{group().name}</strong>
                    <span class="timeline-dir-badge">{t(group().stops.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: group().stops.length })}</span>
                  </div>
                  <button type="button" class="btn-timeline-select-dir" data-dir-id={group().dirId} title={t('timeline.onlyDirTitle', { name: group().name })}>
                    <span>{t('timeline.onlyDir')}</span>
                    <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6" /></svg>
                  </button>
                </div>
                <Track stops={group().stops} vehicles={vehiclesOfDirection(vehicles(), group())} attach={arrowsOf} />
              </div>
            )}
          </For>
        </Show>
      </Show>
    </div>
  );
}

function Track(props: { stops: readonly LineStop[]; vehicles: readonly Vehicle[]; attach: (track: HTMLElement) => void }) {
  return (
    <div class="corridor-timeline-wrapper">
      <button type="button" class="btn-timeline-scroll btn-timeline-scroll-left" title={t('timeline.scrollLeft')} aria-label={t('timeline.scrollLeft')}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="15 18 9 12 15 6" /></svg>
      </button>
      <div class="corridor-timeline-track" ref={(el) => props.attach(el)}>
        <For each={props.stops} keyed={false}>
          {(stop, i) => {
            const state = createMemo(() => stepState(stop(), i, targetStopId(), props.vehicles));
            return (
              <div class={['corridor-step', { passed: state().passed }]} data-target-id={stopId(stop())} title={t('timeline.pinStop', { name: stop().name })}>
                <div class={['step-node', state().node]}><span>{state().icon}</span></div>
                <div class="step-info">
                  <span class="step-name">{stop().name}</span>
                  <span class="step-zone">{`#${stop().seq || i + 1} • ${stop().zone || t('stop.fallbackName')}`}</span>
                </div>
              </div>
            );
          }}
        </For>
      </div>
      <button type="button" class="btn-timeline-scroll btn-timeline-scroll-right" title={t('timeline.scrollRight')} aria-label={t('timeline.scrollRight')}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6" /></svg>
      </button>
    </div>
  );
}
