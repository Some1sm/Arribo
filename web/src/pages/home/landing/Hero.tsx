/** The welcome card: what the page follows, the big search, two actions and the filter chips. */
import { createSignal, onSettled } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { catalog } from '../state/catalog';
import { openZonePicker } from '../state/dialogs';
import { BusIllustration } from './BusIllustration';
import { lineTotal } from './catalogText';
import { FilterChips } from './FilterChips';
import { SearchBox } from './SearchBox';
import { clearLandingSearch, setLandingQuery, setLandingStops } from './searchState';

export function Hero() {
  const [rowOpen, setRowOpen] = createSignal(false);
  const several = () => catalog().operators.length > 1;
  const short = () => catalog().operators.map((o) => o.shortName || o.name);
  const eyebrow = () => {
    if (!several()) return t('hero.eyebrow.single');
    const names = short();
    return t('hero.eyebrow.multi', { ops: names.slice(0, 4).join(' · ') + (names.length > 4 ? ` +${names.length - 4}` : '') });
  };
  const title = () => {
    if (!several()) return t('hero.title.single');
    return t(catalog().operators.some((o) => o.mode && o.mode !== 'bus') ? 'hero.title.trains' : 'hero.title.lines');
  };
  const subtitle = () => (several()
    ? t('hero.subtitle.multi', { n: catalog().picker.length || lineTotal(catalog()), ops: catalog().operators.length })
    : t('hero.subtitle.single'));
  // The list follows the typing a little behind, and at once when the field is emptied.
  let timer: ReturnType<typeof setTimeout> | undefined;
  const onQuery = (query: string) => {
    clearTimeout(timer);
    if (!query) clearLandingSearch();
    else timer = setTimeout(() => setLandingQuery(query), 120);
  };
  onSettled(() => () => clearTimeout(timer));

  return (
    <section class={['landing-hero-card', { 'is-op-expanded': rowOpen() }]} aria-label={t('index.heroAria')}>
      <BusIllustration />
      <div class="landing-hero-badge">
        <span class="beacon-pulse beacon-pulse-sm">
          <span class="beacon-pulse-ring" />
          <span class="beacon-pulse-dot" />
        </span>
        <span id="landing-hero-eyebrow">{eyebrow()}</span>
      </div>
      <h1 class="landing-hero-title" id="landing-hero-title">{title()}</h1>
      <p class="landing-hero-subtitle" id="landing-hero-subtitle">{subtitle()}</p>

      <div class="landing-hero-search-wrapper">
        <SearchBox id="landing-hero-search-input" class="landing-hero-search-input" listId="landing-search-results-dropdown"
          listClass="search-results-dropdown landing-search-results-dropdown" placeholder={t('hero.search')} ariaLabel={t('index.heroSearchAria')}
          clearId="btn-landing-search-clear" onQuery={onQuery} onResults={setLandingStops}
          icon={<svg class="landing-search-icon-svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4"><circle cx="11" cy="11" r="8" /><line x1="21" y1="21" x2="16.65" y2="16.65" /></svg>} />
      </div>

      <div class="landing-hero-actions-row">
        <a href="/plan" class="btn-hero-action btn-hero-planner u-link-plain" id="btn-hero-planner" title={t('hero.plannerTitle')}>
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10" /><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" /></svg>
          <span>{t('hero.planner')}</span>
        </a>
        <button type="button" class="btn-hero-action btn-hero-geo" id="btn-hero-geo" title={t('hero.nearbyTitle')} onClick={openZonePicker}>
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M20 10c0 6-8 12-8 12s-8-6-8-12a8 8 0 0 1 16 0Z" /><circle cx="12" cy="10" r="3" /></svg>
          <span>{t('hero.nearby')}</span>
        </button>
      </div>

      <FilterChips open={rowOpen()} onOpen={setRowOpen} />
    </section>
  );
}
