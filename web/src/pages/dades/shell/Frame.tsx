/** Header and footer of /dades. */
import { t } from '../../../shared/i18n/runtime';
import { AppFooter, FooterSourcesLink, ReportLink } from '../../../shared/ui/chrome';
import { AppHeader, NavLink } from '../../../shared/ui/Header';

export function DadesHeader() {
  return (
    <AppHeader
      class="observatori-header"
      logoTitle={t('dades.brandTitle')}
      pill={t('dades.headerPill')}
      pillId="header-city-pill"
      nav={
        <>
          <NavLink href="/" id="btn-header-map" class="map-btn" icon="map" title={t('dades.navMapTitle')} label={t('dades.navMap')} />
          <NavLink href="/plan" id="btn-header-planner" class="planner-btn" icon="compass" title={t('dades.navPlannerTitle')} label={t('dades.navPlanner')} />
        </>
      }
      settings={{ idPrefix: 'btn-page', themeTitle: t('dades.themeTitle'), themeAria: t('dades.themeAria') }}
    />
  );
}

export function DadesFooter() {
  return (
    <AppFooter>
      <a href="/">{t('dades.footerMap')}</a>
      <a href="/plan">{t('dades.footerPlanner')}</a>
      <a href="/dades">{t('dades.footerObservatory')}</a>
      <FooterSourcesLink />
      <a href="/sobre">{t('footer.about')}</a>
      <ReportLink />
    </AppFooter>
  );
}
