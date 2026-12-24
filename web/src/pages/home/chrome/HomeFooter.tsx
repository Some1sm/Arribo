/** The footer links. */
import { t } from '../../../shared/i18n/runtime';
import { AppFooter, FooterSourcesLink, ReportLink, TownsLink } from '../../../shared/ui/chrome';
import { openNotices } from '../state/dialogs';
import { goHome } from '../state/route';

export function HomeFooter() {
  return (
    <AppFooter>
      <a href="#" id="footer-link-home" onClick={(e) => { e.preventDefault(); goHome(); }}>{t('picker.allLines')}</a>
      <a href="#" id="footer-link-incidents" onClick={(e) => { e.preventDefault(); openNotices(); }}>{t('index.footerIncidents')}</a>
      <a href="/dades" id="footer-link-journalism">{t('index.footerObservatori')}</a>
      <TownsLink />
      <FooterSourcesLink />
      <a href="/sobre">{t('footer.about')}</a>
      <ReportLink />
    </AppFooter>
  );
}
