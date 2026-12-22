/** Short messages at the bottom of the page, also read out by screen readers. */
import { announceStatus } from '../a11y/announce';
import { t } from '../i18n/runtime';

export function showToast(message: string, duration = 3500): void {
  let container = document.getElementById('app-toast-container');
  if (!container) {
    container = document.createElement('div');
    container.id = 'app-toast-container';
    container.className = 'app-toast-container';
    document.body.appendChild(container);
  }
  const item = document.createElement('div');
  item.className = 'app-toast-item';
  const text = document.createElement('span');
  text.className = 'app-toast-msg';
  text.textContent = message;
  const close = document.createElement('button');
  close.type = 'button';
  close.className = 'app-toast-close';
  close.setAttribute('aria-label', t('common.close'));
  close.textContent = '✕';
  const hide = (after: number) => {
    item.classList.remove('show');
    item.classList.add('hide');
    setTimeout(() => item.remove(), after);
  };
  close.addEventListener('click', () => hide(250));
  item.append(text, close);
  container.appendChild(item);
  announceStatus(message, 'polite');
  requestAnimationFrame(() => item.classList.add('show'));
  setTimeout(() => {
    if (item.parentNode) hide(300);
  }, duration);
}
