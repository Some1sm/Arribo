/** How the Observatori calculates, and its limits. */
import { t } from '../../../shared/i18n/runtime';
import { InfoIcon } from './icons';

export function Methodology() {
  return (
    <details class="observatori-methodology-card dades-bus-only" id="observatori-methodology-details">
      <summary class="observatori-methodology-summary">
        <span class="observatori-methodology-summary-title">
          <InfoIcon />
          <strong>{t('dades.methTitle')}</strong>
        </span>
        <span class="methodology-arrow">
          <span class="methodology-when-closed">{t('dades.methExpand')}</span>
          <span class="methodology-when-open">{t('dades.methCollapse')}</span>
        </span>
      </summary>
      <div class="observatori-methodology-body">
        <div class="methodology-grid">
          <div>
            <h3>{t('dades.methSourceTitle')}</h3>
            <p>{t('dades.methSourceText')}</p>
          </div>
          <div>
            <h3>{t('dades.methUnitTitle')}</h3>
            <p><span>{t('dades.methUnitPre')}</span><em>{t('dades.methUnitEm')}</em><span>{t('dades.methUnitPost')}</span></p>
          </div>
          <div>
            <h3>{t('dades.methThreshTitle')}</h3>
            <ul>
              <li><strong>{t('dades.methOnTimeLbl')}</strong><span>{t('dades.methOnTimePre')}</span><strong>{t('dades.methOnTimeRange')}</strong>.</li>
              <li><strong>{t('dades.methEarlyLbl')}</strong><span>{t('dades.methEarlyPre')}</span><strong>{t('dades.methEarlyRange')}</strong><span>{t('dades.methEarlyPost')}</span></li>
              <li><strong>{t('dades.methLateLbl')}</strong><span>{t('dades.methLatePre')}</span><strong>{t('dades.methLateRange')}</strong>).</li>
              <li><strong>{t('dades.methSevereLbl')}</strong><span>{t('dades.methSeverePre')}</span><strong>{t('dades.methSevereRange')}</strong>).</li>
            </ul>
          </div>
          <div>
            <h3>{t('dades.methSchedTitle')}</h3>
            <p><span>{t('dades.methSchedPre')}</span><strong>maresme.net</strong><span>{t('dades.methSchedPost')}</span></p>
          </div>
          <div>
            <h3>{t('dades.methIndepTitle')}</h3>
            <p>{t('dades.methIndepText')}</p>
          </div>
        </div>
        <div class="observatori-methodology-footnote">
          <strong>{t('dades.methLimitsLbl')}</strong>
          <span>{t('dades.methLimitsPre')}</span>
          <a href="/api/health" target="_blank" rel="noopener noreferrer" class="observatori-inline-link">{t('dades.methLimitsLink')}</a>
          <span>{t('dades.methLimitsPost')}</span>
        </div>
      </div>
    </details>
  );
}
