/** A search field for lines and stops with its suggestions: the header's and the hero's. */
import type { JSX } from '@solidjs/web';
import { createSignal, flush, For, onSettled, Show } from 'solid-js';
import { pagePath } from '../../../shared/address';
import { isAbortError, LatestRequest } from '../../../shared/api/client';
import { contrastInk, safeCssColor } from '../../../shared/colors';
import { attachCombobox, type Combobox } from '../../../shared/combobox';
import { formatCoordAttr } from '../../../shared/coords';
import { normalizeDisplayLineName } from '../../../shared/format';
import { lang, t } from '../../../shared/i18n/runtime';
import { activeLine, openLine } from '../state/route';
import { openStop } from './openStop';
import { clearLandingSearch, type SearchResult } from './searchState';
import { held } from '../../../shared/ui/held';

const SECTION = { line: 'app.searchSectionLines', stop: 'app.searchSectionStops', town: 'app.searchSectionTowns' } as const;

/** Picking a result empties every search field of the page. */
const boxes = new Set<() => void>();

export interface SearchBoxProps {
  id: string;
  class: string;
  listId: string;
  listClass: string;
  placeholder: string;
  ariaLabel: string;
  icon: JSX.Element;
  /** Between the field and the suggestions. */
  hint?: JSX.Element;
  /** The hero field has a button that empties it. */
  clearId?: string;
  /** The text as it is typed, trimmed; '' at once when the field is emptied. */
  onQuery?: (query: string) => void;
  onResults?: (results: readonly SearchResult[]) => void;
}

const lineHas = (zone: string, code: string) =>
  new RegExp(`(^|[^a-zA-Z0-9])${code.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}([^a-zA-Z0-9]|$)`, 'i').test(zone);

function LineItem(props: { result: SearchResult }) {
  const color = () => safeCssColor(props.result.lineColor);
  return (
    <div class="search-result-item line-item" data-type="line" data-line-id={props.result.lineId} style={{ 'border-left': `3px solid ${color()}` }}>
      <div class="search-result-left">
        <span class="search-result-badge" style={{ background: color(), color: contrastInk(color()) }}>{props.result.lineCode}</span>
        <div class="search-result-info">
          <div class="search-result-name">{normalizeDisplayLineName(props.result.lineName)}</div>
          <div class="search-result-zone">{props.result.zone || props.result.agency || t('app.searchLineFallback')}</div>
        </div>
      </div>
      <span class="search-result-action">{activeLine() ? t('app.searchSwitch') : t('app.searchView')}</span>
    </div>
  );
}

function StopItem(props: { result: SearchResult }) {
  const color = () => safeCssColor(props.result.lineColor);
  const zone = () => String(props.result.zone || '');
  const code = () => String(props.result.lineCode || '').trim();
  return (
    <div class="search-result-item stop-item" data-type="stop" data-line-id={props.result.lineId} data-stop-id={props.result.stopId}
      data-name={props.result.stopName || ''} data-lat={formatCoordAttr(props.result.lat)} data-lon={formatCoordAttr(props.result.lon)}>
      <div class="search-result-left">
        <span class="search-result-stop-icon" aria-hidden="true">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 22s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12Z" /><circle cx="12" cy="10" r="2.5" /></svg>
        </span>
        <div class="search-result-info">
          <div class="search-result-name">{props.result.stopName}</div>
          <div class="search-result-zone">
            <Show when={code() && !lineHas(zone(), code())}>
              <span class="search-result-mini-badge" style={{ background: color(), color: contrastInk(color()) }}>{code()}</span>{' '}
            </Show>
            {zone()}{props.result.code && !props.result.isTrain ? ` • ${t('app.searchCode', { code: props.result.code })}` : ''}
          </div>
        </div>
      </div>
      <span class="search-result-action">{t('app.searchView')}</span>
    </div>
  );
}

/** A town has a page of its own, which the server writes. */
interface TownResult {
  name: string;
  comarca: string;
  lines: number;
  page: string;
}

const plain = (s: string) => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().trim();

function TownItem(props: { town: TownResult }) {
  return (
    <div class="search-result-item town-item" data-type="town" data-page={props.town.page}>
      <div class="search-result-left">
        <span class="search-result-stop-icon" aria-hidden="true">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 21h18" /><path d="M5 21V10l5-4 5 4v11" /><path d="M15 12h4v9" /><path d="M10 21v-5" /></svg>
        </span>
        <div class="search-result-info">
          <div class="search-result-name">{props.town.name}</div>
          <div class="search-result-zone">{t(props.town.lines === 1 ? 'app.searchTownLine' : 'app.searchTownLines', { comarca: props.town.comarca, n: props.town.lines })}</div>
        </div>
      </div>
      <span class="search-result-action">{t('app.searchView')}</span>
    </div>
  );
}

export function SearchBox(props: SearchBoxProps) {
  const [results, setResults] = createSignal<readonly SearchResult[] | null>(null);
  const listed = held(results);
  const [towns, setTowns] = createSignal<readonly TownResult[]>([]);
  const [typed, setTyped] = createSignal(false);
  const request = new LatestRequest();
  let input!: HTMLInputElement;
  let listbox!: HTMLDivElement;
  let combo: Combobox | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let found: readonly SearchResult[] | null = null;
  let foundTowns: readonly TownResult[] = [];
  /** The text the list is of, and the one whose first result Enter asked for. */
  let foundFor = '';
  let entered: string | null = null;
  const [failed, setFailed] = createSignal(false);

  const cancel = () => {
    clearTimeout(timer);
    request.cancel();
  };
  const show = (next: readonly SearchResult[]) => {
    setResults(next);
    setTowns(foundTowns);
    flush();
    combo?.open({ announce: true, emptyMessage: next.length || foundTowns.length ? null : t('app.searchNoResults') });
  };
  const hide = () => {
    found = null;
    foundFor = '';
    entered = null;
    setResults(null);
    combo?.close({ clearStatus: true });
  };
  const reset = () => {
    cancel();
    input.value = '';
    setTyped(false);
    hide();
  };
  const search = async (q: string) => {
    try {
      const res = await request.json<{ success?: boolean; results?: SearchResult[]; towns?: TownResult[] }>(`/api/search/stops?q=${encodeURIComponent(q)}&streets=0`);
      if (input.value.trim() !== q || !res.success || !Array.isArray(res.results)) return;
      found = res.results;
      foundFor = q;
      setFailed(false);
      foundTowns = res.towns ?? [];
      props.onResults?.(found);
      show(found);
      if (entered === q) {
        entered = null;
        const first = combo?.getOptions()[0];
        if (first) pick(first);
      }
    } catch (err) {
      if (isAbortError(err)) return;
      console.error('Search error:', err);
      if (input.value.trim() !== q) return;
      // The results of the text before are not of this one.
      hide();
      setFailed(true);
      setResults([]);
      setTowns([]);
      flush();
      combo?.open({ announce: true, emptyMessage: t('app.searchFailed') });
    }
  };
  const onInput = () => {
    cancel();
    entered = null;
    const q = input.value.trim();
    setTyped(Boolean(input.value));
    props.onQuery?.(q);
    if (!q) hide();
    else timer = setTimeout(() => { void search(q); }, 180);
  };
  /** The list is still the one of the text before: Enter waits for its own. */
  const enter = (): boolean => {
    const q = input.value.trim();
    if (!q || (found && foundFor === q)) return false;
    cancel();
    entered = q;
    void search(q);
    return true;
  };
  const pick = (item: HTMLElement) => {
    for (const other of boxes) other();
    clearLandingSearch();
    const { type, lineId = '', stopId, name, lat, lon } = item.dataset;
    if (type === 'town') window.location.assign(pagePath('town', item.dataset.page ?? '', lang()));
    else if (type === 'line') openLine(lineId);
    else openStop({ lineId, stopId, stopName: name, lat, lon });
  };

  onSettled(() => {
    combo = attachCombobox({
      input,
      listbox,
      optionSelector: '.search-result-item',
      activeClass: 'is-highlighted',
      openClass: 'active',
      selectFirstOnEnter: true,
      onSelect: pick,
      onEnter: enter,
    });
    boxes.add(reset);
    return () => {
      boxes.delete(reset);
      cancel();
      combo?.destroy();
    };
  });

  const lines = () => results()?.filter((r) => r.isLine) ?? [];
  const stops = () => results()?.filter((r) => !r.isLine) ?? [];
  const count = { line: () => lines().length, stop: () => stops().length, town: () => towns().length };
  /**
   * The server leads with lines for a line's code and with stops for a name. A town goes after
   * them, or first when it is exactly what was written.
   */
  const sections = () => {
    const found = results()?.[0]?.isLine ? ['line', 'stop'] as const : ['stop', 'line'] as const;
    const wanted = towns()[0] && plain(towns()[0]!.name) === plain(input.value);
    return (wanted ? ['town', ...found] as const : [...found, 'town'] as const).filter((kind) => count[kind]());
  };

  return (
    <>
      {props.icon}
      <input ref={input} type="text" id={props.id} class={props.class} placeholder={props.placeholder} aria-label={props.ariaLabel}
        autocomplete="off" role="combobox" aria-autocomplete="list" aria-expanded="false" aria-controls={props.listId}
        onInput={onInput}
        onFocus={() => { if (input.value.trim() && found) show(found); }} />
      {props.hint}
      <Show when={props.clearId}>
        <button type="button" class="landing-search-clear-btn u-hidden" id={props.clearId} aria-label={t('landing.searchClear')}
          style={typed() ? { display: 'inline-flex' } : undefined}
          onClick={(e) => {
            e.preventDefault();
            reset();
            input.focus();
            props.onQuery?.('');
          }}>×</button>
      </Show>
      <div ref={listbox} class={props.listClass} id={props.listId} role="listbox" aria-label={t('util.combobox.suggestionsLabel')}>
        <Show when={results()}>
          <Show when={listed().length || towns().length} fallback={<div class="search-results-empty">{t(failed() ? 'app.searchFailed' : 'app.searchNoResults')}</div>}>
            <For each={sections()}>{(kind) => (
              <>
                <div class="search-results-section" role="presentation">
                  {t(SECTION[kind])} ({count[kind]()})
                </div>
                <Show when={kind === 'town'} fallback={<For each={kind === 'line' ? lines() : stops()}>{(r) => (kind === 'line' ? <LineItem result={r} /> : <StopItem result={r} />)}</For>}>
                  <For each={towns()}>{(town) => <TownItem town={town} />}</For>
                </Show>
              </>
            )}</For>
          </Show>
        </Show>
      </div>
    </>
  );
}
