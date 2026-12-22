/** The card of a pressed vehicle, over the page. */
import { Portal } from '@solidjs/web';
import { createEffect } from 'solid-js';
import { t } from '../../../../shared/i18n/runtime';
import { copyTextWithFeedback } from '../../../../shared/clipboard';
import { Dialog } from '../../../../shared/ui/Dialog';
import { showToast } from '../../../../shared/ui/toast';

/** Opens the toggled notice of a vehicle card (why there is no GPS, where the position is from). */
const TOGGLES = [
  ['[data-toggle-ghost-notice]', '.map-popup-ghost-notice', 'map.popup.noGpsToggleExpand', 'map.popup.noGpsToggleCollapse'],
  ['[data-toggle-source-notice]', '.map-popup-source-notice', 'map.popup.sourceInfoExpand', 'map.popup.sourceInfoCollapse'],
] as const;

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

  function click(event: MouseEvent): void {
    const target = event.target as Element;
    const share = target.closest<HTMLElement>('[data-share-vehicle]');
    if (share) {
      shareVehicle(share.dataset.shareVehicle ?? '', props.lineId, props.lineCode);
      return;
    }
    for (const [button, notice, expand, collapse] of TOGGLES) {
      const pressed = target.closest<HTMLElement>(button);
      const found = pressed?.closest('.map-popup-card')?.querySelector(notice);
      if (!pressed || !found) continue;
      const open = found.classList.toggle('is-open');
      const label = t(open ? collapse : expand);
      pressed.setAttribute('aria-expanded', String(open));
      pressed.setAttribute('aria-label', label);
      pressed.title = label;
    }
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
