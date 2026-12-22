/** `#stop-modal-backdrop`: the departures of one stop. Its code loads with the first stop. */
import { createMemo, lazy, Loading, Show } from 'solid-js';
import { inspectedStop } from '../state/dialogs';

const Body = lazy(() => import('./panel/StopDialogBody'));

export function StopDialog() {
  const opened = createMemo((before: boolean | undefined) => Boolean(before) || inspectedStop() !== null);
  return (
    <Show when={opened()}>
      <Loading><Body /></Loading>
    </Show>
  );
}
