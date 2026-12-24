/** /plan: the journey planner. Sidebar (form and results) beside the map. */
import { onSettled } from 'solid-js';
import { ModalFocusManager } from '../../shared/a11y/modal';
import { t } from '../../shared/i18n/runtime';
import { commonNs } from '../../shared/i18n/ns/common';
import { planNs } from '../../shared/i18n/ns/plan';
import { connectivity } from '../../shared/pwa';
import { SkipLink } from '../../shared/ui/chrome';
import { AppHeader, NavLink } from '../../shared/ui/Header';
import { usePageTitle } from '../../shared/ui/mountPage';
import { Guide } from './Guide';
import { listeners } from './listen';
import { MapView } from './MapView';
import { createPlanner } from './planner';
import { Results } from './Results';
import { SheetBar } from './SheetBar';
import { TripForm } from './TripForm';

export const namespaces = [commonNs, planNs];

export default function PlanPage() {
  usePageTitle(() => t('plan.pageTitle'));
  const planner = createPlanner();
  const { sheet, endpoints } = planner;

  onSettled(() => {
    const events = listeners();
    let gone = false;
    events.on(document, 'visibilitychange', () => planner.visibilityChanged());
    events.on(window, 'resize', () => sheet.resized());
    // Another link, pasted in this same tab, does not load the page again.
    events.on(window, 'hashchange', () => planner.openLink());
    events.on<KeyboardEvent>(document, 'keydown', (e) => {
      if (e.key === 'Escape' && endpoints.pickMode.now && !ModalFocusManager.isOpen()) endpoints.setPickMode(null);
    });
    const unsubscribe = connectivity.subscribe((event) => planner.connectivityChanged(event));
    planner.offline.set(connectivity.isOffline());
    // After this settles: a search from the URL writes state and measures the page.
    queueMicrotask(() => {
      if (!gone) planner.start();
    });
    return () => {
      gone = true;
      events.off();
      unsubscribe();
      planner.dispose();
    };
  });

  const formStyle = () => (sheet.form() === 'initial' ? undefined : sheet.form() === 'form' ? 'display:block' : 'display:none');
  const summaryStyle = () => (sheet.form() === 'initial' ? undefined : sheet.form() === 'summary' ? 'display:flex' : 'display:none');
  const collapsed = () => sheet.narrow() && sheet.state() === 'peek';

  return (
    <>
      <SkipLink />
      <AppHeader
        class="plan-header"
        logoTitle={t('plan.brandTitle')}
        nav={<>
          <NavLink href="/" id="btn-header-map" class="map-btn" icon="map" title={t('plan.navMapTitle')} label={t('plan.navMap')} />
          <NavLink href="/dades" id="btn-open-journalism" class="journalism-btn" icon="bars" title={t('plan.navDadesTitle')} label={t('plan.navDades')} />
        </>}
        settings={{ idPrefix: 'btn-page', themeTitle: t('plan.themeTitle'), themeAria: t('plan.themeAria') }}
      />

      <main class="plan-main-container" id="main-content" tabindex="-1">
        <h1 class="sr-only">{t('plan.headerPill')}</h1>
        <aside class={['plan-sidebar', `sheet-${sheet.state()}`]} id="plan-sidebar" ref={(el) => { sheet.refs.sidebar = el; }}>
          <SheetBar planner={planner} />

          <div class={['plan-search-box', { 'has-results': planner.hasResults() }]} id="plan-search-box" ref={(el) => { sheet.refs.search = el; }}>
            <div class="plan-trip-summary u-hidden" id="plan-trip-summary" style={summaryStyle()} ref={(el) => { sheet.refs.summary = el; }}>
              <button type="button" class="trip-summary-content" id="btn-expand-search" title={t('plan.summaryExpandTitle')} onClick={() => sheet.expandSearch()}>
                <span class="trip-summary-line">
                  <span class="trip-summary-dot dot-origin" />
                  <span class="trip-summary-text" id="trip-summary-from">{planner.summary()?.from ?? t('plan.summaryFromDefault')}</span>
                </span>
                <span class="trip-summary-arrow">➔</span>
                <span class="trip-summary-line">
                  <span class="trip-summary-dot dot-dest" />
                  <span class="trip-summary-text" id="trip-summary-to">{planner.summary()?.to ?? t('plan.summaryToDefault')}</span>
                </span>
              </button>
              <button type="button" class="btn-trip-edit" id="btn-trip-edit" title={t('plan.summaryEditTitle')} onClick={() => sheet.expandSearch()}>
                <span>{t('plan.summaryEdit')}</span>
              </button>
            </div>

            <div class="plan-search-form" id="plan-search-form" style={formStyle()} ref={(el) => { sheet.refs.fields = el; }}>
              <TripForm planner={planner} />
            </div>
          </div>

          <div class="plan-results-wrapper" hidden={collapsed()} inert={collapsed()} aria-hidden={collapsed() ? 'true' : undefined}
            ref={(el) => { sheet.refs.wrapper = el; }}>
            <div class="plan-results-area" id="page-planner-results" tabindex="0" role="region" aria-label={t('plan.resultsAria')}
              ref={(el) => { planner.refs.results = el; }}
              onScroll={(e) => {
                if (e.currentTarget.scrollTop > 30 && !planner.hint.now.dismissed) planner.hint.set({ ...planner.hint.now, dismissed: true });
              }}>
              <Results planner={planner} />
            </div>
            <div class={['plan-scroll-hint', { 'is-visible': planner.hint().visible, 'is-dismissed': planner.hint().dismissed }]} id="plan-scroll-hint">
              <span>{t('plan.scrollHint')}</span>
            </div>
          </div>
        </aside>

        <MapView planner={planner} />
      </main>

      <Guide planner={planner} />
    </>
  );
}
