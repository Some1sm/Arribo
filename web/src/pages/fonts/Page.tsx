/** /fonts: the operators, feeds, maps and fares behind Arribo!. */
import type { JSX } from '@solidjs/web';
import { createSignal, For, Match, onSettled, Show, Switch, untrack } from 'solid-js';
import { announceStatus } from '../../shared/a11y/announce';
import { fetchLines } from '../../shared/api/lines';
import { locale, t } from '../../shared/i18n/runtime';
import { commonNs } from '../../shared/i18n/ns/common';
import { staticNs } from '../../shared/i18n/ns/static';
import { serverText } from '../../shared/i18n/serverText';
import { setFooterOperators } from '../../shared/ui/chrome';
import { usePageTitle } from '../../shared/ui/mountPage';
import { StaticShell } from '../../shared/ui/StaticShell';
import Arrivals from './Arrivals';
import { tierClass, tierLabel, toCatalogue, updatedDate, type Catalogue } from './operators';

export const namespaces = [commonNs, staticNs];

/** URLs inside an attribution text become links. */
function linkify(text: string): JSX.Element[] {
  return text.split(/(https?:\/\/[^\s)]+)/).map((part, i) =>
    i % 2 ? <a href={part} target="_blank" rel="noopener noreferrer">{part}</a> : part);
}

type State = { status: 'loading' } | { status: 'error' } | ({ status: 'ready' } & Catalogue);

const card = (text: string) => (
  <div class="source-card"><p class="source-card-attribution">{text}</p></div>
);

export default function SourcesPage() {
  const [state, setState] = createSignal<State>({ status: 'loading' });
  usePageTitle(() => t('sources.pageTitle'));
  const ready = () => {
    const s = state();
    return s.status === 'ready' ? s : null;
  };

  const summary = () => {
    const c = ready();
    // As wide as the answer: on a phone the heading wraps to make room for it.
    return t('sources.summary', c ? { ops: c.operators.length, lines: c.lineCount.toLocaleString(locale()) } : { ops: '…', lines: '…' });
  };

  onSettled(() => {
    let alive = true;
    const fail = () => {
      if (!alive) return;
      setState({ status: 'error' });
      untrack(() => announceStatus(t('sources.loadError'), 'polite'));
    };
    fetchLines().then((data) => {
      if (!alive) return;
      if (!data) return fail();
      const catalogue = toCatalogue(data);
      setState({ status: 'ready', ...catalogue });
      setFooterOperators(catalogue.operators);
      untrack(() => announceStatus(catalogue.operators.length
        ? t('sources.announceLoaded', { ops: catalogue.operators.length, lines: catalogue.lineCount })
        : t('sources.empty'), 'polite'));
    }, fail);
    return () => { alive = false; };
  });

  return (
    <StaticShell current="sources" pill={t('sources.headerPill')}>
      <div class="observatori-page-hero">
        <h1>{t('sources.heroTitle')}</h1>
        <p id="sources-intro">{t('sources.heroIntro')}</p>
      </div>

      <section class="sources-section">
        <div class="sources-section-header">
          <h2 id="sources-operators-title">{t('sources.operatorsHeading')}</h2>
          <span class="sources-count-pill" id="sources-summary-pill">
            {summary()}
          </span>
        </div>
        <div class={['sources-grid', { 'u-fill-screen': state().status === 'loading' }]} id="sources-operators-grid">
          <Switch fallback={card(t('sources.loading'))}>
            <Match when={state().status === 'error'}>{card(t('sources.loadError'))}</Match>
            <Match when={ready()?.operators.length === 0}>{card(t('sources.empty'))}</Match>
            <Match when={ready()}>
              {(c) => (
                <For each={c().operators}>
                  {(op) => {
                    const lines = () => c().perOperator.get(op.id) || 0;
                    const attribution = (typeof op.attribution === 'string' && op.attribution.trim()) || op.name || '';
                    const some = op.someLinesLive ? ` · ${op.someLinesLive}` : '';
                    return (
                      <article class="source-card">
                        <h3 class="source-card-title">{op.name || op.id}</h3>
                        <p class="source-card-attribution">{linkify(serverText(staticNs, 'sources.server.', attribution + some))}</p>
                        <div class="source-card-meta" data-tier={tierClass(op)}>
                          <span class="source-card-tier">{tierLabel(op)}</span>
                          <Show when={lines() > 0}>
                            <span class="source-card-lines">
                              {lines() === 1 ? t('landing.linesOne', { n: lines() }) : t('landing.linesMany', { n: lines() })}
                            </span>
                          </Show>
                          <Show when={op.dataUpdatedAt}>
                            <span class="source-card-updated">{t('sources.updated', { date: updatedDate(op.dataUpdatedAt) })}</span>
                          </Show>
                        </div>
                      </article>
                    );
                  }}
                </For>
              )}
            </Match>
          </Switch>
        </div>
      </section>

      <Arrivals />

      <section class="sources-section">
        <div class="sources-section-header">
          <h2>{t('sources.infraHeading')}</h2>
        </div>
        <div class="sources-grid">
          <article class="source-card">
            <div class="source-card-header">
              <h3 class="source-card-title">{t('sources.mapsTitle')}</h3>
            </div>
            <p class="source-card-attribution">OpenStreetMap contributors · CARTO Basemaps · Leaflet</p>
          </article>
          <article class="source-card">
            <div class="source-card-header">
              <h3 class="source-card-title">{t('sources.walkTitle')}</h3>
            </div>
            <p class="source-card-attribution">OpenRouteService (© openrouteservice.org by HeiGIT · Map data © OpenStreetMap contributors)</p>
          </article>
          <article class="source-card">
            <div class="source-card-header">
              <h3 class="source-card-title">{t('sources.faresTitle')}</h3>
            </div>
            <p class="source-card-attribution">Autoritat del Transport Metropolità (ATM Barcelona) · GTFS-Fares v2 via Punto de Acceso Nacional (NAP 2059)</p>
          </article>
        </div>
      </section>
    </StaticShell>
  );
}
