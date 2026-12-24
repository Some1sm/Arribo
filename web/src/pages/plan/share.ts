/** Gives a link to somebody else: by the phone's own menu, or copied. */
import { copyTextWithFeedback } from '../../shared/clipboard';
import { t } from '../../shared/i18n/runtime';
import { showToast } from '../../shared/ui/toast';
import type { SearchForm } from './query';

export function shareLink({ from, to }: Pick<SearchForm, 'from' | 'to'>, url: string): void {
  const copy = () => void copyTextWithFeedback(url, null, { promptLabel: t('plan.sharePrompt'), onSuccess: () => showToast(t('plan.shareCopied')) });
  if (typeof navigator.share !== 'function' || !/mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
    copy();
    return;
  }
  navigator.share({ title: `Arribo! · ${from.value} → ${to.value}`, url })
    .catch((error: unknown) => { if ((error as Error)?.name !== 'AbortError') copy(); });
}
