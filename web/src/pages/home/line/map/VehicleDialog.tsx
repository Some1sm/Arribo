/** The card of a pressed vehicle, over the page. */
import { Portal } from '@solidjs/web';
import { createEffect } from 'solid-js';
import { t } from '../../../../shared/i18n/runtime';
import { copyTextWithFeedback } from '../../../../shared/clipboard';
import { Dialog } from '../../../../shared/ui/Dialog';
import { showToast } from '../../../../shared/ui/toast';

export function shareVehicle(vehicleId: string, lineId: string, lineCode: string): void {
  const { origin, pathname } = window.location;
  const url = lineId ? `${origin}${pathname}#l${lineId}?bus=${encodeURIComponent(vehicleId)}` : `${origin}${pathname}`;
  const copy = (message: string) => void copyTextWithFeedback(url, null, { onSuccess: () => showToast(message) });
  if (typeof navigator.share === 'function' && /mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
    navigator.share({
      title: lineCode ? `Arribo! — Bus #${vehicleId} (${lineCode})` : `Arribo! — Bus #${vehicleId}`,
      text: t('app.shareText', { id: vehicleId, line: lineCode }),
      url,
    }).then(
      () => showToast(t('app.shareDone')),
      (err: Error) => { if (err.name !== 'AbortError') copy(t('app.shareCopiedBus', { id: vehicleId })); },
    );
  } else {
    copy(t('app.shareCopied'));
  }
}

export function VehicleDialog(props: {
  /** Popup markup from src/map (every value in it is escaped there), or null when closed. */
  card: string | null;
  lineId: string;
  lineCode: string;
  onClose: () => void;
}) {
  let body: HTMLDivElement | undefined;
  createEffect(
    () => props.card,
    // Popup markup from src/map, where every value is escaped. It stays while the dialog closes.
    (html) => { if (body && html !== null) body.innerHTML = html; },
  );

  // The notices of a card are opened by the listener the popup markup registers itself.
  function click(event: MouseEvent): void {
    const share = (event.target as Element).closest<HTMLElement>('[data-share-vehicle]');
    if (share) shareVehicle(share.dataset.shareVehicle ?? '', props.lineId, props.lineCode);
  }

  return (
    <Portal mount={document.body}>
      <Dialog class="stop-modal-backdrop" id="vehicle-modal-backdrop" aria-label="Bus" open={props.card !== null} onClose={() => props.onClose()} initialFocus="#vehicle-modal-close-btn">
        <div class="stop-modal vehicle-modal">
          <button type="button" class="modal-close-btn vehicle-modal-close" id="vehicle-modal-close-btn" aria-label={t('common.closeWindow')} onClick={() => props.onClose()}>&times;</button>
          <div class="vehicle-modal-body" id="vehicle-modal-body" ref={(el) => { body = el; }} onClick={click} />
        </div>
      </Dialog>
    </Portal>
  );
}
