/** Every line, grouped by operator, narrowed by the chip and the hero search. */
import { createEffect, createMemo, createSignal, For, onSettled, Show } from 'solid-js';
import type { CatalogLine } from '../../../shared/api/lines';
import { lineKey } from '../../../shared/colors';
import { formatCoordAttr } from '../../../shared/coords';
import { normalizeDisplayLineName } from '../../../shared/format';
import { pagePath } from '../../../shared/address';
import { lang, t } from '../../../shared/i18n/runtime';
import { catalog, catalogLine, lineRefOf, type CatalogOperator } from '../state/catalog';
import { isFavoriteLine, toggleFavoriteLine } from '../state/favorites';
import { landingFilter } from '../state/landing';
import { openLine } from '../state/route';
import { CardArrow } from './LineCardArrow';
import { directionsText, lineMatcher, linesByOperator, modeOf, modeText } from './lineSearch';
import { openStop } from './openStop';
import { landingQuery, landingStops, type SearchResult } from './searchState';
import { lineLabel } from '../../../shared/lineCode';

/** A group shows this many lines until asked for more, then batches. */
const PREVIEW = 8;
const BATCH = 40;

export function matchesFilter(line: CatalogLine, filter: string): boolean {
  if (filter === 'all') return true;
  if (filter.startsWith('mode:')) return modeOf(line) === filter.slice(5);
  if (filter.startsWith('op:')) return (line.agencyId || 'mataro') === filter.slice(3);
  return String(line.lineRef || line.id) === filter;
}

/** Renfe's route names keep their file's padding ("Molins de Rei -Maçanet"). */
const lineName = (l: CatalogLine) => normalizeDisplayLineName(l.lineRef ? String(l.name || '').replace(/\s+-\s*|\s*-\s+/g, ' – ') : l.name);

function LineCard(props: { line: CatalogLine; operator: string }) {
  const openId = () => lineRefOf(props.line);
  const starred = createMemo(() => isFavoriteLine(openId()));
  const favTitle = () => t(starred() ? 'line.favRemoveTitle' : 'line.favAddTitle');
  const detail = () => {
    const l = props.line;
    if (l.lineRef) return modeText(l.mode) || t('common.train');
    return l.directions ? directionsText(l.directions.length) : '';
  };
  return (
    <div class="landing-line-card" data-line-id={openId()} onClick={() => openLine(openId())}>
      <button type="button" class="landing-line-card-main" data-line-id={openId()} title={t('landing.followLine', { code: lineLabel(props.line) })}>
        <span class="landing-line-badge" data-line={lineKey(props.line)}>{props.line.code}</span>
        <span class="landing-line-info">
          <span class="landing-line-title">{lineName(props.line)}</span>
          <span class="landing-line-operator">
            <span>{props.line.agency || props.operator}</span>{' '}
            <span>•</span>{' '}
            <span>{detail()}</span>
            <Show when={props.line.timetableEnded}>{' '}<span class="line-ended">{t('service.endedShort')}</span></Show>
          </span>
        </span>
      </button>
      <button type="button" class={['btn-line-card-fav', { 'is-favorite': starred() }]} data-fav-line-id={openId()}
        aria-pressed={starred() ? 'true' : 'false'} title={favTitle()} aria-label={favTitle()}
        onClick={(e) => {
          e.preventDefault();
          e.stopPropagation();
          toggleFavoriteLine(openId());
        }}>{starred() ? '★' : '☆'}</button>
      <CardArrow />
    </div>
  );
}

function StopCard(props: { stop: SearchResult }) {
  const name = () => props.stop.stopName || props.stop.name || '';
  const line = () => catalogLine(props.stop.lineId || props.stop.lineCode, catalog());
  const stopId = () => props.stop.stopId || props.stop.code;
  return (
    <button type="button" class="landing-line-card landing-stop-card" data-stop-id={stopId()} data-stop-name={name()} data-line-id={props.stop.lineId || '1'}
      data-lat={formatCoordAttr(props.stop.lat)} data-lon={formatCoordAttr(props.stop.lon)} title={t('landing.seeArrivals', { stop: name() })}
      onClick={() => openStop({ lineId: props.stop.lineId || '1', stopId: stopId(), stopName: name(), lat: props.stop.lat, lon: props.stop.lon })}>
      <span class="landing-line-badge" data-line={line() ? lineKey(line()) : undefined}>{props.stop.lineCode || 'Bus'}</span>
      <span class="landing-line-info">
        <span class="landing-line-title">{name()}</span>
        <span class="landing-line-operator">
          <span>{props.stop.zone || t('landing.defaultZone')}{props.stop.code && !props.stop.isTrain ? ` • ${t('landing.codeLabel', { code: props.stop.code })}` : ''}</span>{' '}
          <Show when={props.stop.directionText}><span>• {props.stop.directionText}</span></Show>
        </span>
      </span>
      <CardArrow />
    </button>
  );
}

interface Group {
  op: CatalogOperator;
  lines: CatalogLine[];
}

export function LineList() {
  // The prerendered page says "loading": the catalogue is only known in the browser.
  const [ready, setReady] = createSignal(false);
  const [expanded, setExpanded] = createSignal<ReadonlySet<string>>(new Set());
  const [limits, setLimits] = createSignal<ReadonlyMap<string, number>>(new Map());
  const matcher = createMemo(() => lineMatcher(landingQuery()));
  const lines = createMemo(() => {
    const filter = landingFilter();
    const { matches } = matcher();
    return catalog().picker.filter((l) => matchesFilter(l, filter) && matches(l));
  });
  const groups = createMemo(() => linesByOperator(lines(), catalog().operators));
  const stops = createMemo(() => (matcher().q ? landingStops() : []));
  // Another search starts from the first batch again.
  createEffect(() => matcher().q, () => { setLimits(new Map()); }, { defer: true });
  onSettled(() => { setReady(true); });

  const collapsed = (g: Group) => matcher().q.length < 2 && !expanded().has(g.op.id) && g.lines.length > PREVIEW;
  const limit = (g: Group) => (collapsed(g) ? PREVIEW : limits().get(g.op.id) || BATCH);
  const more = (g: Group) => {
    const id = g.op.id;
    const current = limits().get(id) || 0;
    if (matcher().q.length < 2 && !expanded().has(id)) {
      setExpanded((set) => new Set(set).add(id));
      setLimits((map) => new Map(map).set(id, Math.max(current, BATCH)));
    } else {
      setLimits((map) => new Map(map).set(id, (current || BATCH) + BATCH));
    }
  };

  return (
    <section class="landing-lines-section" aria-label={t('index.linesSectionAria')}>
      <a class="landing-by-town" href={pagePath('towns', '', lang())}>
        <span>{t('landing.byTown')}</span>
        <CardArrow />
      </a>
      <div id="landing-lines-container" class="landing-lines-container">
        <Show when={ready()} fallback={(
          <div class="landing-lines-loading">
            <svg class="u-icon-mb-sm" width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="var(--c10-primary)" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3" /><path d="M9.3 17.5h5.4" /><path d="M2 11.6h20" /><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4" /><circle cx="7" cy="17.5" r="2.3" /><circle cx="17" cy="17.5" r="2.3" /></svg>
            <div>{t('index.loadingLines')}</div>
          </div>
        )}>
          <Show when={groups().length || stops().length} fallback={(
            <div class="empty-state">
              <div class="empty-state-title">{t('landing.noResults')}</div>
              <div class="empty-state-text">{t('landing.noResultsHint', { q: landingQuery() })}</div>
            </div>
          )}>
            <For each={groups()} keyed={(g) => g.op.id}>
              {(group) => {
                const shown = createMemo(() => group().lines.slice(0, limit(group())));
                const remaining = () => group().lines.length - shown().length;
                return (
                  <div class="landing-group-section">
                    <div class="landing-group-header">
                      <h2>{group().op.name}</h2>
                      <span class="landing-group-badge">{t(group().lines.length === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: group().lines.length })}</span>
                    </div>
                    <div class="landing-lines-grid">
                      <For each={shown()}>{(line) => <LineCard line={line} operator={group().op.name} />}</For>
                    </div>
                    <Show when={remaining() > 0}>
                      <button type="button" class="btn btn-secondary btn-sm btn-expand-landing-group" data-group-id={`op:${group().op.id}`} onClick={() => more(group())}>
                        {collapsed(group()) && group().lines.length <= BATCH ? t('landing.showAllLines', { n: group().lines.length }) : t('landing.showMoreLines', { n: remaining() })}
                      </button>
                    </Show>
                  </div>
                );
              }}
            </For>
            <Show when={stops().length}>
              <div class="landing-group-section">
                <div class="landing-group-header">
                  <h2>{t('landing.stopsFound')}</h2>
                  <span class="landing-group-badge">{t(stops().length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: stops().length })}</span>
                </div>
                <div class="landing-lines-grid">
                  <For each={stops()}>{(stop) => <StopCard stop={stop} />}</For>
                </div>
              </div>
            </Show>
          </Show>
        </Show>
      </div>
    </section>
  );
}
