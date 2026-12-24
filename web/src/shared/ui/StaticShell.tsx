/** The frame of the text pages: /fonts, /sobre, and those of stops and towns. */
import type { JSX } from '@solidjs/web';
import { onSettled } from 'solid-js';
import { fetchLines } from '../api/lines';
import { t } from '../i18n/runtime';
import { AppFooter, FooterSourcesLink, ReportLink, setFooterOperators, SkipLink, TownsLink } from './chrome';
import { AppHeader, NavLink } from './Header';

export function StaticShell(props: { current?: 'sources' | 'about'; pill: string; children: JSX.Element }) {
  // /sobre counts the operators for its footer only; without an answer the link just has no count.
  onSettled(() => {
    if (props.current === 'about') fetchLines().then((data) => { setFooterOperators(data?.operators); }, () => {});
  });
  return (
    <>
      <SkipLink />
      <AppHeader
        class="observatori-header"
        logoTitle={t('dades.brandTitle')}
        pill={props.pill}
        nav={<>
          <NavLink href="/" class="map-btn" icon="map" title={t('dades.navMapTitle')} label={t('dades.navMap')} />
          <NavLink href="/plan" class="planner-btn" icon="compass" title={t('dades.navPlannerTitle')} label={t('dades.navPlanner')} />
          <NavLink href="/dades" icon="chart" title={t('dades.footerObservatory')} label={t('dades.headerPill')} />
        </>}
        settings={{ idPrefix: 'btn-page', themeTitle: t('dades.themeTitle'), themeAria: t('dades.themeAria') }}
      />
      <main class="observatori-page-container" id="main-content" tabindex="-1">
        {props.children}
      </main>
      <AppFooter>
        <a href="/">{t('dades.footerMap')}</a>
        <a href="/plan">{t('dades.footerPlanner')}</a>
        <a href="/dades">{t('dades.footerObservatory')}</a>
        <TownsLink />
        <FooterSourcesLink />
        <a href="/sobre" aria-current={props.current === 'about' ? 'page' : undefined}>{t('footer.about')}</a>
        {props.current === 'sources' ? <ReportLink /> : null}
      </AppFooter>
    </>
  );
}
