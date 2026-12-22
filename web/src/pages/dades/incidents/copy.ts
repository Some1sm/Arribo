/** Copies a report and says so on the button that asked. */
import { copyTextWithFeedback } from '../../../shared/clipboard';
import { t } from '../../../shared/i18n/runtime';
import { esc } from '../../../shared/text';
import { tk } from '../common/text';

export function copyReport(button: HTMLElement, text: string, promptKey: 'dades.copyAnomPrompt' | 'dades.copyInvPrompt'): void {
  void copyTextWithFeedback(text, button, {
    feedbackHtml: `<span>${esc(t('dades.copiedClip'))}</span>`,
    durationMs: 3000,
    promptLabel: tk(promptKey),
  });
}

export function copyTable(button: HTMLElement, text: string): void {
  void copyTextWithFeedback(text, button, {
    feedbackText: t('dades.copied'),
    durationMs: 2500,
    promptLabel: t('dades.copyTablePrompt'),
  });
}
