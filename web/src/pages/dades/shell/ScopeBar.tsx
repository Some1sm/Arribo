/** "Xarxa": everything, Mataró's bus, or one operator. The smaller networks fold away. */
import { createEffect, createSignal, For, flush, Show, untrack } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import type { Scope, ScopeItem } from '../scope';

const MAX_PRIMARY = 3;

export function ScopeBar(props: { scope: Scope; items: readonly ScopeItem[] }) {
  const [expanded, setExpanded] = createSignal(false);
  let toggle: HTMLButtonElement | undefined;
  let extra: HTMLSpanElement | undefined;
  const primary = () => props.items.slice(0, MAX_PRIMARY);
  const rest = () => props.items.slice(MAX_PRIMARY);

  // A chosen network among the folded ones opens them.
  createEffect(
    () => rest().some((i) => i.id === props.scope.id()),
    (folded) => {
      if (folded) setExpanded(true);
    },
  );

  const flip = () => {
    const open = !untrack(expanded);
    // Focus inside the list that is about to be hidden moves to its button.
    const inside = !open && Boolean(extra?.contains(document.activeElement));
    setExpanded(open);
    flush();
    if (inside) toggle?.focus({ preventScroll: true });
  };
  const label = () => t(expanded() ? 'ops.scopeLess' : 'ops.scopeMore');

  const Pill = (p: { item: () => ScopeItem; folded: boolean }) => (
    <button
      type="button"
      class={['pill', { 'is-active': props.scope.id() === p.item().id }]}
      aria-pressed={props.scope.id() === p.item().id ? 'true' : 'false'}
      data-dades-scope={p.item().id}
      tabindex={p.folded ? '-1' : undefined}
      onClick={() => props.scope.set(p.item().id)}
    >
      {p.item().label}
    </button>
  );

  return (
    <div class="dades-scope" id="dades-scope-wrap" hidden={!props.scope.shown()}>
      <span class="dades-scope-label" id="dades-scope-label">{t('dades.scopeLabel')}</span>
      <div class="pill-group" id="dades-scope" role="group" aria-labelledby="dades-scope-label">
        <For each={primary()} keyed={(i) => i.id}>{(item) => <Pill item={item} folded={false} />}</For>
        <Show when={rest().length}>
          <button
            type="button"
            class={['pill', 'dades-scope-toggle', { 'is-open': expanded() }]}
            data-dades-scope-toggle="1"
            aria-expanded={expanded() ? 'true' : 'false'}
            aria-controls="dades-scope-extra"
            aria-label={label()}
            title={label()}
            ref={(el) => (toggle = el)}
            onClick={flip}
          >
            <svg class="dades-scope-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <polyline points="9 6 15 12 9 18" />
            </svg>
          </button>
          <span
            id="dades-scope-extra"
            class={['dades-scope-extra', { 'is-open': expanded() }]}
            aria-hidden={expanded() ? 'false' : 'true'}
            inert={!expanded()}
            ref={(el) => (extra = el)}
          >
            <For each={rest()} keyed={(i) => i.id}>{(item) => <Pill item={item} folded={!expanded()} />}</For>
          </span>
        </Show>
      </div>
    </div>
  );
}
