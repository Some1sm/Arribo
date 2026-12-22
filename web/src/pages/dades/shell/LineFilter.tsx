/** "Totes" and one pill per trackable Mataró line. */
import { createMemo, For } from 'solid-js';
import type { CatalogLine } from '../../../shared/api/lines';
import { t } from '../../../shared/i18n/runtime';
import type { DadesState } from '../state';

export function filterCodes(lines: readonly CatalogLine[]): string[] {
  return lines.filter((l) => l && l.trackable !== false && l.code).map((l) => String(l.code));
}

export function LineFilter(props: { state: DadesState; codes: readonly string[]; hidden: boolean }) {
  const items = createMemo(() => ['', ...props.codes]);
  return (
    <div
      class="pill-group journalism-line-filter dades-bus-only dades-bus-scope-only"
      id="journalism-line-filter"
      role="group"
      aria-label={t('dades.contrastColLine')}
      hidden={props.hidden || props.codes.length < 2}
    >
      <For each={items()}>
        {(code) => {
          const value = code.toUpperCase();
          return (
            <button
              type="button"
              class={['pill', { 'is-active': props.state.line() === value }]}
              aria-pressed={props.state.line() === value ? 'true' : 'false'}
              data-line-code={value}
              onClick={() => props.state.setLine(value)}
            >
              {code || t('dades.gpsAllLines')}
            </button>
          );
        }}
      </For>
    </div>
  );
}
