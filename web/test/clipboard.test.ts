import { beforeEach, describe, expect, it, vi } from 'vitest';
import { copyTextWithFeedback } from '../src/shared/clipboard';
import { commonNs } from '../src/shared/i18n/ns/common';
import { dadesNs } from '../src/shared/i18n/ns/dades';
import { initI18n } from '../src/shared/i18n/runtime';

const writeText = vi.fn<(text: string) => Promise<void>>();
let button: HTMLButtonElement;

beforeEach(async () => {
  await initI18n([commonNs, dadesNs]);
  vi.useFakeTimers();
  writeText.mockReset().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', { clipboard: { writeText }, language: 'ca' });
  document.body.innerHTML = '<button><b>x</b> Copy</button>';
  button = document.querySelector('button')!;
  return () => vi.useRealTimers();
});

describe('copyTextWithFeedback', () => {
  it('copies, shows text feedback and restores it', async () => {
    const onSuccess = vi.fn();
    await expect(copyTextWithFeedback(12, button, { feedbackText: 'Done', onSuccess })).resolves.toBe(true);
    expect(writeText).toHaveBeenCalledWith('12');
    expect(button.textContent).toBe('Done');
    expect(onSuccess).toHaveBeenCalledOnce();
    vi.advanceTimersByTime(2500);
    expect(button.textContent).toBe('x Copy');
  });

  it('restores the original markup after repeated copies', async () => {
    const original = button.innerHTML;
    await copyTextWithFeedback('a', button, { feedbackHtml: '<i>ok</i>' });
    await copyTextWithFeedback('a', button, { feedbackHtml: '<i>ok2</i>' });
    expect(button.innerHTML).toBe('<i>ok2</i>');
    vi.advanceTimersByTime(2500);
    expect(button.innerHTML).toBe(original);
  });

  it('falls back to execCommand and removes its textarea', async () => {
    writeText.mockRejectedValue(new Error('denied'));
    const exec = vi.fn(() => true);
    document.execCommand = exec;
    await expect(copyTextWithFeedback('z', null)).resolves.toBe(true);
    expect(exec).toHaveBeenCalledWith('copy');
    expect(document.querySelector('textarea')).toBeNull();
  });

  it('offers the text in a prompt, or to onFallback, when nothing can copy', async () => {
    writeText.mockRejectedValue(new Error('denied'));
    document.execCommand = vi.fn(() => false);
    const prompt = vi.fn();
    vi.stubGlobal('prompt', prompt);
    await expect(copyTextWithFeedback('z', button)).resolves.toBe(false);
    expect(prompt).toHaveBeenCalledWith(expect.any(String), 'z');
    const onFallback = vi.fn();
    await copyTextWithFeedback('z', button, { onFallback });
    expect(onFallback).toHaveBeenCalledWith('z');
    expect(prompt).toHaveBeenCalledTimes(1);
    expect(button.textContent).toBe('x Copy');
  });
});
