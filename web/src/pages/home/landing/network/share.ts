/** Shares the link that opens a line with one bus picked. */
import { copyTextWithFeedback } from '../../../../shared/clipboard';
import { t } from '../../../../shared/i18n/runtime';
import { showToast } from '../../../../shared/ui/toast';

function copy(url: string, message: string): void {
  void copyTextWithFeedback(url, null, { promptLabel: t('app.sharePrompt'), onSuccess: () => showToast(message) });
}

export function shareBus(vehicleId: string, lineHint: string): void {
  if (!vehicleId) return;
  const hint = String(lineHint || '').trim();
  const line = /^l\d+$/i.test(hint) ? hint.slice(1) : hint;
  const code = /^\d+$/.test(line) ? `L${line}` : line;
  const home = `${window.location.origin}${window.location.pathname}`;
  const url = line ? `${home}#l${line}?bus=${encodeURIComponent(vehicleId)}` : home;
  if (typeof navigator.share === 'function' && /mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
    navigator
      .share({ title: `Arribo! — Bus #${vehicleId}${code ? ` (${code})` : ''}`, text: t('app.shareText', { id: vehicleId, line: code }), url })
      .then(() => showToast(t('app.shareDone')))
      .catch((error: unknown) => {
        if ((error as Error)?.name !== 'AbortError') copy(url, t('app.shareCopiedBus', { id: vehicleId }));
      });
  } else {
    copy(url, t('app.shareCopied'));
  }
}
