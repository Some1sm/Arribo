/** The nerd-mode card: how many lines of how many operators. */
import { list, t } from '../../../shared/i18n/runtime';
import { catalog } from '../state/catalog';
import { lineTotal } from './catalogText';

export function Stats() {
  const operators = () => {
    const names = catalog().operators.map((o) => o.shortName || o.name);
    return list(names.length > 6 ? [...names.slice(0, 5), t('feat.lines.more', { n: names.length - 5 })] : names);
  };
  return (
    <section class="landing-stats-grid nerd-only" aria-label={t('index.statsAria')}>
      <div class="landing-stat-card">
        <div class="stat-icon-badge">
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="var(--c10-primary)" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3" />
            <path d="M9.3 17.5h5.4" />
            <path d="M2 11.6h20" />
            <path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4" />
            <circle cx="7" cy="17.5" r="2.3" />
            <circle cx="17" cy="17.5" r="2.3" />
          </svg>
        </div>
        <div class="stat-card-text">
          <strong id="feat-lines-title">{t('feat.lines.title', { n: lineTotal(catalog()) })}</strong>
          <span id="feat-lines-desc">{t('feat.lines.desc', { n: catalog().operators.length, ops: operators() })}</span>
        </div>
      </div>
    </section>
  );
}
