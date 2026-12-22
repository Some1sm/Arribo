/** /sobre: who makes Arribo!, how it works and how to get in touch. */
import { onSettled } from 'solid-js';
import { fetchLines } from '../../shared/api/lines';
import { commonNs } from '../../shared/i18n/ns/common';
import { staticNs } from '../../shared/i18n/ns/static';
import { t } from '../../shared/i18n/runtime';
import { setFooterOperators } from '../../shared/ui/chrome';
import { usePageTitle } from '../../shared/ui/mountPage';
import { StaticShell } from '../../shared/ui/StaticShell';

export const namespaces = [commonNs, staticNs];

const MailIcon = () => (
  <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2" y="4" width="20" height="16" rx="2" /><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7" /></svg>
);

function Social(props: { href: string; label: string; paths: 'github' | 'x' | 'instagram' }) {
  return (
    <a class="btn btn-secondary about-mail-btn" href={props.href} target="_blank" rel="noopener noreferrer">
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        {props.paths === 'github' ? (
          <><path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.08-1.25-.27-2.48-1-3.5.28-1.15.28-2.35 0-3.5 0 0-1 0-3 1.5-2.64-.5-5.36-.5-8 0C6 2 5 2 5 2c-.3 1.15-.3 2.35 0 3.5A5.403 5.403 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.39.49-.68 1.05-.85 1.65-.17.6-.22 1.23-.15 1.85v4" /><path d="M9 18c-4.51 2-5-2-7-2" /></>
        ) : props.paths === 'x' ? (
          <><path d="M4 4l11.733 16h4.267l-11.733 -16z" /><path d="M4 20l6.768 -6.768m2.46 -2.46l6.772 -6.772" /></>
        ) : (
          <><rect x="2" y="2" width="20" height="20" rx="5" ry="5" /><path d="M16 11.37A4 4 0 1 1 12.63 8 4 4 0 0 1 16 11.37z" /><line x1="17.5" y1="6.5" x2="17.51" y2="6.5" /></>
        )}
      </svg>
      <span>{props.label}</span>
    </a>
  );
}

function Card(props: { title: string; text: string }) {
  return (
    <article class="source-card">
      <div class="source-card-header">
        <h3 class="source-card-title">{props.title}</h3>
      </div>
      <p class="source-card-attribution">{props.text}</p>
    </article>
  );
}

export default function AboutPage() {
  usePageTitle(() => t('about.pageTitle'));
  // Only the footer needs the catalogue here; without it the link just has no count.
  onSettled(() => {
    fetchLines().then((data) => {
      setFooterOperators(data?.operators);
    }, () => {});
  });

  return (
    <StaticShell current="about" pill={t('about.headerPill')}>
      <div class="observatori-page-hero">
        <h1>{t('about.heroTitle')}</h1>
        <p>{t('about.heroIntro')}</p>
      </div>

      <section class="sources-section" id="contact">
        <div class="sources-section-header">
          <h2>{t('about.contactHeading')}</h2>
        </div>
        <div class="about-contact-grid">
          <article class="source-card about-contact-card">
            <div class="source-card-header">
              <h3 class="source-card-title">{t('about.supportTitle')}</h3>
            </div>
            <p class="source-card-attribution">{t('about.supportDesc')}</p>
            <a class="btn btn-primary about-mail-btn" href={t('about.supportMailto')}>
              <MailIcon />
              <span>suport@arribo.cat</span>
            </a>
          </article>
          <article class="source-card about-contact-card">
            <div class="source-card-header">
              <h3 class="source-card-title">{t('about.generalTitle')}</h3>
            </div>
            <p class="source-card-attribution">{t('about.generalDesc')}</p>
            <a class="btn btn-secondary about-mail-btn" href={t('about.generalMailto')}>
              <MailIcon />
              <span>contacte@arribo.cat</span>
            </a>
          </article>
        </div>
      </section>

      <section class="sources-section">
        <div class="sources-section-header">
          <h2>{t('about.creatorHeading')}</h2>
        </div>
        <article class="source-card about-story-card">
          <p class="about-story-text">{t('about.creatorP1')}</p>
          <p class="about-story-text">{t('about.creatorP2')}</p>
          <p class="about-story-text">
            <span>{t('about.thanksPre')}</span>{' '}
            <a class="about-inline-link" href="https://x.com/mobilitatmataro" target="_blank" rel="noopener noreferrer">@mobilitatmataro</a>{' '}
            <span>{t('about.thanksPost')}</span>
          </p>
          <p class="about-story-text">
            <span>{t('about.licensePre')}</span>{' '}
            <a class="about-inline-link" href="https://github.com/Some1sm/Arribo" target="_blank" rel="noopener noreferrer">GitHub</a>{' '}
            <span>{t('about.licenseMid')}</span>{' '}
            <a class="about-inline-link" href="https://github.com/Some1sm/Arribo/blob/main/LICENSE" target="_blank" rel="noopener noreferrer">{t('about.licenseName')}</a>
            <span>{t('about.licensePost')}</span>
          </p>
          <div class="about-social-row">
            <Social href="https://github.com/Some1sm" label="GitHub" paths="github" />
            <Social href="https://x.com/Some1sm" label="@Some1sm" paths="x" />
            <Social href="https://www.instagram.com/some1sm/" label="Instagram" paths="instagram" />
          </div>
        </article>
      </section>

      <section class="sources-section">
        <div class="sources-section-header">
          <h2>{t('about.howHeading')}</h2>
        </div>
        <div class="sources-grid">
          <Card title={t('about.howRtTitle')} text={t('about.howRtDesc')} />
          <Card title={t('about.howPlanTitle')} text={t('about.howPlanDesc')} />
          <Card title={t('about.howObsTitle')} text={t('about.howObsDesc')} />
          <Card title={t('about.howPrivTitle')} text={t('about.howPrivDesc')} />
        </div>
      </section>
    </StaticShell>
  );
}
