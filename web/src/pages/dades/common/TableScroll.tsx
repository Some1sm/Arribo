/** A wide table that scrolls inside its own region, with edge shadows and, on phones, a swipe hint. */
import type { JSX } from '@solidjs/web';
import { createSignal, onSettled, Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';

export function TableScroll(props: { label: string; class?: string; hint?: boolean; ref?: (el: HTMLDivElement) => void; children: JSX.Element }) {
  let el!: HTMLDivElement;
  const [hinting, setHinting] = createSignal(false);

  onSettled(() => {
    const update = () => {
      const max = el.scrollWidth - el.clientWidth;
      const can = max > 4;
      el.classList.toggle('has-scroll-left', can && el.scrollLeft > 5);
      el.classList.toggle('has-scroll-right', can && el.scrollLeft < max - 5);
      el.classList.toggle('is-scrolled', can && el.scrollLeft > 5);
      el.classList.toggle('is-scrolled-vertical', el.scrollHeight - el.clientHeight > 4 && el.scrollTop > 5);
      setHinting(can && window.innerWidth <= 768);
    };
    el.addEventListener('scroll', update, { passive: true });
    // Fires once on observe, then whenever the region or its table changes size.
    const observer = typeof ResizeObserver === 'function' ? new ResizeObserver(update) : null;
    observer?.observe(el);
    if (el.firstElementChild) observer?.observe(el.firstElementChild);
    return () => {
      el.removeEventListener('scroll', update);
      observer?.disconnect();
    };
  });

  return (
    <>
      <Show when={props.hint}>
        <div class="observatori-table-scroll-hint" aria-hidden="true" style={{ display: hinting() ? 'inline-flex' : 'none' }}>
          <span class="scroll-hint-icon">↔</span>
          <span>{t('dades.scrollHint')}</span>
          <span class="scroll-hint-chevron">›</span>
        </div>
      </Show>
      <div
        class={props.class ?? 'observatori-table-wrapper'}
        tabindex="0"
        role="region"
        aria-label={props.label}
        ref={(node) => {
          el = node;
          props.ref?.(node);
        }}
      >
        {props.children}
      </div>
    </>
  );
}
