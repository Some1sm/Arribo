/** Shares the link that opens a line with one bus picked. */
import { copyTextWithFeedback } from '../../../../shared/clipboard';
import { t } from '../../../../shared/i18n/runtime';
import { showToast } from '../../../../shared/ui/toast';
import { busNumber } from '../../../../shared/vehicles';
import { addressOf } from '../../state/route';

function copy(url: string, message: string): void {
  void copyTextWithFeedback(url, null, { promptLabel: t('app.sharePrompt'), onSuccess: () => showToast(message) });
}

export function shareBus(vehicleId: string, lineHint: string): void {
  if (!vehicleId) return;
  const hint = String(lineHint || '').trim();
  const line = /^l\d+$/i.test(hint) ? hint.slice(1) : hint;
  const code = /^\d+$/.test(line) ? `L${line}` : line;
  const home = `${window.location.origin}/`;
  const id = busNumber({ vehicleId });
  const url = line ? `${window.location.origin}${addressOf(line)}?bus=${encodeURIComponent(vehicleId)}` : home;
  if (typeof navigator.share === 'function' && /mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
    navigator
      .share({ title: `Arribo! — Bus${id ? ` #${id}` : ''}${code ? ` (${code})` : ''}`, text: id ? t('app.shareText', { id, line: code }) : t('app.shareTextNoId', { line: code }), url })
      .then(() => showToast(t('app.shareDone')))
      .catch((error: unknown) => {
        if ((error as Error)?.name !== 'AbortError') copy(url, id ? t('app.shareCopiedBus', { id }) : t('app.shareCopied'));
      });
  } else {
    copy(url, t('app.shareCopied'));
  }
}
