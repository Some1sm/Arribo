/** The card of a vehicle pressed on a map, over the page: no card or sheet of the page covers it. */
import { Portal } from '@solidjs/web';
import { createEffect, Show } from 'solid-js';
import type { VehicleCard } from '../../map/types';
import { redrawCard } from '../../shared/a11y/mapPopup';
import { t } from '../../shared/i18n/runtime';
import { Dialog } from '../../shared/ui/Dialog';

export function VehicleDialog(props: {
  /** The id of its parts starts with this: both maps can be on the page. */
  id: string;
  /** Null when closed. A new one while open redraws it. */
  card: VehicleCard | null;
  onShare: (vehicleId: string, line: string) => void;
  /** Any other click in the card. */
  onCardClick?: (event: MouseEvent) => void;
  onClose: () => void;
}) {
  let body: HTMLDivElement | undefined;
  createEffect(
    () => props.card,
    // It stays while the dialog closes.
    (card, before) => { if (body && card) redrawCard(body, card, !before); },
  );

  // The notices of a card are opened by the listener the popup markup registers itself.
  function click(event: MouseEvent): void {
    const share = (event.target as Element).closest<HTMLElement>('[data-share-vehicle]');
    if (share) props.onShare(share.dataset.shareVehicle ?? '', share.dataset.shareLine ?? '');
    else props.onCardClick?.(event);
  }

  return (
    <Portal mount={document.body}>
      <Dialog class="stop-modal-backdrop" id={`${props.id}-backdrop`} aria-label={t('map.popup.dialogLabel')} open={props.card !== null} onClose={() => props.onClose()} initialFocus={`#${props.id}-close-btn`}>
        <div class="stop-modal vehicle-modal">
          <button type="button" class="modal-close-btn vehicle-modal-close" id={`${props.id}-close-btn`} aria-label={t('common.closeWindow')} onClick={() => props.onClose()}>&times;</button>
          <Show when={props.card?.gone}>
            <p class="vehicle-modal-gone" role="status">{t('map.popup.gone')}</p>
          </Show>
          <div class="vehicle-modal-body" id={`${props.id}-body`} ref={(el) => { body = el; }} onClick={click} />
        </div>
      </Dialog>
    </Portal>
  );
}
