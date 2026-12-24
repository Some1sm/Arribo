/** `#disruptions-modal-backdrop`: the service notices. Their code loads the first time they are opened. */
import { createMemo, Loading, Show } from 'solid-js';
import { lazyView } from '../../../shared/ui/lazyView';
import { noticesQuery } from '../state/dialogs';

export const loadNotices = () => import('./NoticesBody');
const Body = lazyView(loadNotices);

export function NoticesDialog() {
  const opened = createMemo((before: boolean | undefined) => Boolean(before) || noticesQuery() !== null);
  return (
    <Show when={opened()}>
      <Loading><Body /></Loading>
    </Show>
  );
}
