/** Skip link and footer. */
import type { JSX } from '@solidjs/web';
import { createSignal } from 'solid-js';
import type { Operator } from '../api/lines';
import { pagePath } from '../address';
import { lang, t } from '../i18n/runtime';

export const SkipLink = () => <a href="#main-content" class="skip-link">{t('common.skipToContent')}</a>;

const [operatorCount, setOperatorCount] = createSignal(0);

/** Pages that have the catalogue call this so the footer can say how many sources there are. */
export function setFooterOperators(operators: readonly Operator[] | null | undefined): void {
  if (operators?.length) setOperatorCount(operators.length);
}

/** `#footer-sources`: "Data sources (n)". */
export function FooterSourcesLink() {
  return (
    <a href="/fonts" id="footer-sources">
      {operatorCount() > 0 ? t('footer.sourcesCount', { n: operatorCount() }) : t('footer.sources')}
    </a>
  );
}

/** The list of towns, each with its lines and stops. */
export const TownsLink = () => <a href={pagePath('towns', '', lang())}>{t('footer.towns')}</a>;

export function AppFooter(props: { children: JSX.Element }) {
  return (
    <footer class="app-footer">
      <div class="footer-content">
        <div>
          <span><strong>Arribo!</strong></span>
        </div>
        <div class="footer-links">{props.children}</div>
      </div>
    </footer>
  );
}

export const ReportLink = () => (
  <a href="mailto:suport@arribo.cat?subject=Incid%C3%A8ncia%20Arribo!">{t('footer.reportIssue')}</a>
);
