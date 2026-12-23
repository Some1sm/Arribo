/** `#line-picker-modal-backdrop`: every line that can be opened, searchable. */
import { createEffect, createMemo, createSignal, flush, For, onSettled, Show, untrack } from 'solid-js';
import { ModalFocusManager } from '../../../shared/a11y/modal';
import type { CatalogLine } from '../../../shared/api/lines';
import { lineKey } from '../../../shared/colors';
import { codeAndName } from '../../../shared/lineCode';
import { t } from '../../../shared/i18n/runtime';
import { Dialog } from '../../../shared/ui/Dialog';
import { catalog, lineRefOf, type CatalogOperator } from '../state/catalog';
import { closeLinePicker, linePickerOpen } from '../state/dialogs';
import { activeLine, openLine } from '../state/route';
import { watchClippedRow } from './clipRow';
import { lineMatcher, linesByOperator, modeText } from './lineSearch';

const PREVIEW = 8;
const BATCH = 40;

interface Group {
  op: CatalogOperator;
  lines: CatalogLine[];
}

export function LinePicker() {
  const [query, setQuery] = createSignal('');
  const [filter, setFilter] = createSignal('all');
  const [rowOpen, setRowOpen] = createSignal(false);
  const [expanded, setExpanded] = createSignal<ReadonlySet<string>>(new Set());
  const [limits, setLimits] = createSignal<ReadonlyMap<string, number>>(new Map());
  let input!: HTMLInputElement;
  let dock!: HTMLDivElement;
  let container!: HTMLDivElement;
  let wrap!: HTMLDivElement;
  let row!: HTMLDivElement;
  let clipping: ReturnType<typeof watchClippedRow> | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const withLines = createMemo(() => catalog().operators.filter((o) => catalog().picker.some((l) => (l.agencyId || 'mataro') === o.id)));
  const several = () => withLines().length > 1;
  const tabs = createMemo(() => [
    { value: 'all', label: t('picker.allLines') },
    ...(several()
      ? withLines().map((o) => ({ value: `op:${o.id}`, label: o.name }))
      : catalog().picker.map((l) => ({ value: String(l.id), label: l.code || String(l.id) }))),
  ]);
  const chosen = () => (tabs().some((i) => i.value === filter()) ? filter() : 'all');
  const matcher = createMemo(() => lineMatcher(query()));
  const groups = createMemo(() => {
    if (!linePickerOpen()) return [];
    const tab = chosen();
    const { matches } = matcher();
    const lower = tab.toLowerCase();
    const lines = catalog().picker.filter((l) => {
      if (tab.startsWith('op:')) {
        if ((l.agencyId || 'mataro') !== tab.slice(3)) return false;
      } else if (tab !== 'all' && String(l.id).toLowerCase() !== lower && String(l.code).toLowerCase() !== `l${lower}`) return false;
      return matches(l);
    });
    return linesByOperator(lines, catalog().operators);
  });
  const toggleLabel = () => t(rowOpen() ? 'filter.lessOperators' : 'filter.moreOperators');

  createEffect(
    linePickerOpen,
    (open) => {
      if (!open) return undefined;
      // Every opening starts from an empty search and collapsed groups.
      input.value = '';
      setQuery('');
      setExpanded(new Set<string>());
      setLimits(new Map<string, number>());
      return () => clearTimeout(timer);
    },
  );

  createEffect(() => [linePickerOpen(), tabs(), rowOpen()] as const, () => clipping?.observe());

  onSettled(() => {
    clipping = watchClippedRow(wrap, row);
    // The row scrolls sideways under a mouse wheel.
    const wheel = (e: WheelEvent) => {
      if (e.deltaY === 0) return;
      e.preventDefault();
      dock.scrollLeft += e.deltaY;
    };
    dock.addEventListener('wheel', wheel, { passive: false });
    return () => {
      clipping?.stop();
      dock.removeEventListener('wheel', wheel);
    };
  });

  const collapsed = (g: Group) => chosen() === 'all' && matcher().q.length < 2 && g.lines.length > PREVIEW && !expanded().has(g.op.id);
  const limit = (g: Group) => (collapsed(g) ? PREVIEW : limits().get(g.op.id) || BATCH);

  const more = (g: Group) => {
    const id = untrack(() => g.op.id);
    const before = untrack(() => limit(g));
    const wasCollapsed = untrack(() => collapsed(g));
    ModalFocusManager.preserveFocus(container, () => {
      if (wasCollapsed) setExpanded((set) => new Set(set).add(id));
      else setLimits((map) => new Map(map).set(id, before + BATCH));
      flush();
    }, () => {
      // The first newly shown line.
      const cards = container.querySelectorAll<HTMLElement>(`.line-category-group[data-group-id="${CSS.escape(`op:${id}`)}"] .line-grid-card`);
      return cards[before] ?? cards[0] ?? input;
    });
  };

  const pick = (line: CatalogLine) => {
    closeLinePicker();
    openLine(lineRefOf(line));
  };
  const isActive = (l: CatalogLine) => lineRefOf(l).toLowerCase() === String(activeLine()).toLowerCase();
  const detail = (l: CatalogLine) => {
    if (String(l.mode || '').toLowerCase() === 'rail') return modeText(l.mode);
    return l.directions ? t('common.directions', { n: l.directions.length }) : modeText(l.mode);
  };

  return (
    <Dialog open={linePickerOpen()} onClose={closeLinePicker} class="line-picker-modal-backdrop" id="line-picker-modal-backdrop"
      aria-labelledby="line-picker-title" initialFocus={() => input}>
      <div class="line-picker-modal">
        <button type="button" class="modal-close-btn" id="line-picker-close-btn" aria-label={t('common.closeWindow')} onClick={closeLinePicker}>×</button>

        <div class="line-picker-header">
          <div class="target-badge" id="line-picker-badge">{several() ? t('picker.allNetworks') : t('picker.badge')}</div>
          <h3 class="line-picker-title" id="line-picker-title">{several() ? t('picker.headerTitle') : t('picker.title')}</h3>
          <p class="line-picker-subtitle" id="line-picker-subtitle">
            {several()
              ? t('picker.headerSubtitle', { n: catalog().picker.length, m: withLines().length })
              : t('picker.subtitle')}
          </p>
        </div>

        <div class="line-picker-search-bar">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" aria-hidden="true"><circle cx="11" cy="11" r="8" /><line x1="21" y1="21" x2="16.65" y2="16.65" /></svg>
          <input ref={input} type="text" id="line-picker-search-input" class="line-picker-search-input" autocomplete="off"
            placeholder={several() ? t('picker.headerSearch') : t('picker.search')}
            onInput={(e) => {
              const value = e.currentTarget.value;
              clearTimeout(timer);
              if (!value.trim()) setQuery(value);
              else timer = setTimeout(() => setQuery(value), 120);
            }} />
        </div>

        <div class="line-picker-filter-tabs">
          <div ref={dock} class={['pill-group', { 'is-op-expanded': tabs().length > 6 && rowOpen() }]} id="line-picker-filter-tabs" role="group" aria-label={t('index.pickerFilterAria')}>
            <div ref={wrap} class={['landing-op-row-wrap', { 'is-expanded': rowOpen(), 'has-toggle': tabs().length > 6 }]}>
              <div ref={row} class="landing-op-row">
                <Show when={linePickerOpen()}>
                  <For each={tabs()} keyed={(i) => i.value}>
                    {(tab) => (
                      <button type="button" class={['pill', { 'is-active': chosen() === tab().value }]} aria-pressed={chosen() === tab().value ? 'true' : 'false'}
                        data-city={tab().value}
                        onClick={() => {
                          clearTimeout(timer);
                          setQuery(input.value);
                          setFilter(tab().value);
                          setRowOpen(false);
                        }}>{tab().label}</button>
                    )}
                  </For>
                </Show>
              </div>
              <Show when={tabs().length > 6}>
                <button type="button" class="pill landing-op-row-toggle" data-picker-op-toggle="1" aria-expanded={rowOpen() ? 'true' : 'false'}
                  aria-label={toggleLabel()} title={toggleLabel()} onClick={() => setRowOpen((v) => !v)}>
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
                </button>
              </Show>
            </div>
          </div>
        </div>

        <div ref={container} class="line-picker-scroll-container" id="line-picker-container">
          <Show when={linePickerOpen()}>
            <Show when={groups().length} fallback={(
              <div class="empty-state">
                <div class="empty-state-title">{t('picker.noLines')}</div>
                <div class="empty-state-text">{t('picker.noLinesHint')}</div>
              </div>
            )}>
              <For each={groups()} keyed={(g) => g.op.id}>
                {(group) => {
                  const shown = createMemo(() => group().lines.slice(0, limit(group())));
                  const remaining = () => group().lines.length - shown().length;
                  return (
                    <div class="line-category-group" data-group-id={`op:${group().op.id}`}>
                      <div class="line-category-title"><span>{group().op.name} ({group().lines.length})</span></div>
                      <div class="line-grid">
                        <For each={shown()}>
                          {(line) => (
                            <button type="button" class={['line-grid-card', { active: isActive(line) }]} data-line-id={lineRefOf(line)}
                              aria-current={isActive(line) ? 'true' : undefined} onClick={() => pick(line)}>
                              <span class="line-card-left">
                                <span class="line-card-badge" data-line={lineKey(line)}>{line.code}</span>
                                <span class="line-card-details">
                                  <span class="line-card-name">{codeAndName(line)}</span>
                                  <span class="line-card-sub">
                                    <span>{line.agency || group().op.name}</span>{' '}
                                    <span>•</span>{' '}
                                    <span>{detail(line)}</span>
                                  </span>
                                </span>
                              </span>
                              <span class="line-card-arrow" aria-hidden="true">➔</span>
                            </button>
                          )}
                        </For>
                      </div>
                      <Show when={remaining() > 0}>
                        <button type="button" class="btn btn-secondary btn-sm btn-expand-picker-group" data-group-id={`op:${group().op.id}`} onClick={() => more(group())}>
                          {collapsed(group()) && group().lines.length <= BATCH ? t('landing.showAllLines', { n: group().lines.length }) : t('landing.showMoreLines', { n: remaining() })}
                        </button>
                      </Show>
                    </div>
                  );
                }}
              </For>
            </Show>
          </Show>
        </div>
      </div>
    </Dialog>
  );
}
