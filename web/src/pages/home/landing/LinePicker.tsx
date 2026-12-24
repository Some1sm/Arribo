/** `#line-picker-modal-backdrop`: the list of all lines. Its code loads the first time it is opened. */
import { createMemo, Loading, Show } from 'solid-js';
import { lazyView } from '../../../shared/ui/lazyView';
import { linePickerOpen } from '../state/dialogs';

export const loadPicker = () => import('./LinePickerBody');
const Body = lazyView(loadPicker);

export function LinePicker() {
  const opened = createMemo((before: boolean | undefined) => Boolean(before) || linePickerOpen());
  return (
    <Show when={opened()}>
      <Loading><Body /></Loading>
    </Show>
  );
}
