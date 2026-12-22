/** `#line-not-found-overlay`: the address names a line nobody knows. */
import { Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { Dialog } from '../../../shared/ui/Dialog';
import { dismissLineNotFound, lineNotFound } from '../state/route';

export function LineNotFoundDialog() {
  let back!: HTMLButtonElement;
  return (
    <Show when={lineNotFound() !== null}>
      <Dialog open={lineNotFound() !== null} onClose={dismissLineNotFound} class="modal-backdrop line-not-found-backdrop" id="line-not-found-overlay"
        role="dialog" aria-labelledby="line-not-found-title" aria-describedby="line-not-found-desc" initialFocus={() => back}
        fallbackFocus={() => document.getElementById('landing-hero-search-input')}>
        <div class="line-not-found-card">
          <div class="line-not-found-icon" aria-hidden="true">🚏</div>
          <h2 id="line-not-found-title" class="line-not-found-title">{t('app.lineNotFoundTitle')}</h2>
          <p id="line-not-found-desc" class="line-not-found-desc">{t('app.lineNotFoundBody', { lineId: lineNotFound() ?? '' })}</p>
          <button ref={back} type="button" id="line-not-found-back" class="line-not-found-action" onClick={dismissLineNotFound}>{t('app.lineNotFoundAction')}</button>
        </div>
      </Dialog>
    </Show>
  );
}
