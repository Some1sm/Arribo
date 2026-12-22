/** The text filter of the rankings, applied 200 ms after typing stops. */
import { onSettled } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import type { DadesState } from '../state';
import { SearchIcon } from './icons';

export function SearchBar(props: { state: DadesState }) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  onSettled(() => () => clearTimeout(timer));
  return (
    <div class="line-picker-search-bar" id="journalism-search-bar-wrap">
      <SearchIcon />
      <input
        type="text"
        id="journalism-search-input"
        class="line-picker-search-input"
        placeholder={t('dades.searchPlaceholder')}
        aria-label={t('dades.searchAriaLabel')}
        autocomplete="off"
        value={props.state.initial.text}
        onInput={(e) => {
          const value = e.currentTarget.value;
          clearTimeout(timer);
          timer = setTimeout(() => props.state.setText(value), 200);
        }}
      />
    </div>
  );
}
