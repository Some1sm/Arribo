/** The bar and the two buttons under the map that change its height. */
import { createSignal, onSettled } from 'solid-js';
import { t } from '../../../../shared/i18n/runtime';

const MIN = 260;
const MAX = 900;
const DEFAULT = 480;
const KEY_STEP = 40;
const PAGE_STEP = 120;
const BUTTON_STEP = 80;
const DRAG_THRESHOLD_PX = 4;
const PRESETS = [260, 480, 700, 900];
const KEYS: Record<string, (height: number) => number> = {
  ArrowDown: (h) => h + KEY_STEP,
  ArrowUp: (h) => h - KEY_STEP,
  PageDown: (h) => h + PAGE_STEP,
  PageUp: (h) => h - PAGE_STEP,
  Home: () => MIN,
  End: () => MAX,
};

const clamp = (height: number) => Math.max(MIN, Math.min(MAX, Math.round(height)));

export function MapResize(props: {
  /** The element whose height changes. */
  target: () => HTMLElement | undefined;
  onResize: () => void;
  ref?: (api: { reset: () => void }) => void;
}) {
  const [height, setHeight] = createSignal(DEFAULT);
  let bar: HTMLDivElement | undefined;
  let chosen = DEFAULT;
  let cleanupDrag: (() => void) | null = null;
  let dragged = false;

  const current = (): number => {
    const el = props.target();
    const inline = parseInt(el?.style.height ?? '', 10);
    if (inline > 0) return clamp(inline);
    const measured = Math.round(el?.getBoundingClientRect().height || 0);
    return measured > 0 ? clamp(measured) : chosen;
  };
  const sync = (next: number) => {
    chosen = clamp(next);
    setHeight(chosen);
  };

  function apply(next: number): void {
    const el = props.target();
    const to = clamp(next);
    if (el) {
      el.style.height = `${to}px`;
      el.style.minHeight = `${MIN}px`;
      el.style.maxHeight = 'none';
    }
    sync(to);
    props.onResize();
  }

  const api = {
    reset() {
      const el = props.target();
      if (!el) return;
      el.style.height = el.style.minHeight = el.style.maxHeight = '';
      // Once the page has settled: measuring now would lay it out twice.
      // eslint-disable-next-line solid/reactivity -- reads the element, nothing to follow
      queueMicrotask(() => sync(current()));
    },
  };

  function startDrag(event: MouseEvent | TouchEvent): void {
    if (event.type === 'mousedown') event.preventDefault();
    const y = (e: MouseEvent | TouchEvent) => ('touches' in e ? e.touches[0]?.clientY : e.clientY);
    const startY = y(event) ?? 0;
    const startHeight = current();
    const el = props.target();
    let moved = false;
    const move = (e: MouseEvent | TouchEvent) => {
      if (e.cancelable) e.preventDefault();
      const at = y(e);
      if (at === undefined) return;
      if (Math.abs(at - startY) >= DRAG_THRESHOLD_PX) moved = true;
      if (moved) apply(startHeight + at - startY);
    };
    const end = () => {
      // The click that ends a drag is not a press on the bar.
      if (moved) {
        dragged = true;
        setTimeout(() => { dragged = false; }, 0);
      }
      cleanupDrag?.();
      props.onResize();
    };
    bar?.classList.add('dragging');
    el?.classList.add('is-resizing');
    document.body.style.cursor = 'ns-resize';
    document.body.style.userSelect = 'none';
    window.addEventListener('mousemove', move);
    window.addEventListener('touchmove', move, { passive: false });
    window.addEventListener('mouseup', end);
    window.addEventListener('touchend', end);
    window.addEventListener('touchcancel', end);
    // Not a tracked function: it only takes the listeners of this drag off again.
    // eslint-disable-next-line solid/reactivity
    cleanupDrag = () => {
      cleanupDrag = null;
      bar?.classList.remove('dragging');
      el?.classList.remove('is-resizing');
      document.body.style.cursor = '';
      document.body.style.userSelect = '';
      window.removeEventListener('mousemove', move);
      window.removeEventListener('touchmove', move);
      window.removeEventListener('mouseup', end);
      window.removeEventListener('touchend', end);
      window.removeEventListener('touchcancel', end);
    };
  }

  onSettled(() => () => cleanupDrag?.());

  return (
    <div class="map-resize-controls" ref={() => { props.ref?.(api); }}>
      <button
        type="button"
        class="map-resize-step-btn"
        id="btn-map-height-decrease"
        aria-controls="map-container"
        aria-label={t('line.resizeDecreaseAria')}
        title={t('line.resizeDecreaseAria')}
        disabled={height() <= MIN}
        onClick={() => apply(current() - BUTTON_STEP)}
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><line x1="5" y1="12" x2="19" y2="12" /></svg>
      </button>
      <div
        class="map-resize-bar"
        id="map-resize-bar"
        role="separator"
        aria-orientation="horizontal"
        aria-controls="map-container"
        tabindex="0"
        aria-valuemin={MIN}
        aria-valuemax={MAX}
        aria-valuenow={height()}
        aria-valuetext={`${height()} px`}
        aria-label={t('line.resizeAria')}
        title={t('line.resizeTitle')}
        ref={(el) => { bar = el; }}
        onMouseDown={startDrag}
        onTouchStart={startDrag}
        onClick={() => {
          if (dragged) {
            dragged = false;
            return;
          }
          const now = current();
          apply(PRESETS.find((preset) => preset > now) ?? MIN);
        }}
        onKeyDown={(e) => {
          const next = KEYS[e.key];
          if (!next) return;
          e.preventDefault();
          apply(next(current()));
        }}
      >
        <span class="resize-handle-dots" aria-hidden="true" />
      </div>
      <button
        type="button"
        class="map-resize-step-btn"
        id="btn-map-height-increase"
        aria-controls="map-container"
        aria-label={t('line.resizeIncreaseAria')}
        title={t('line.resizeIncreaseAria')}
        disabled={height() >= MAX}
        onClick={() => apply(current() + BUTTON_STEP)}
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><line x1="12" y1="5" x2="12" y2="19" /><line x1="5" y1="12" x2="19" y2="12" /></svg>
      </button>
    </div>
  );
}
