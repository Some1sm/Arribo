/**
 * The suggestion list of one input: debounced search, the combobox behaviour and, on a phone,
 * a floating position above everything else.
 */
import { flush } from 'solid-js';
import { LatestRequest } from '../../shared/api/client';
import type { SearchStop, SearchStopsResponse, SearchStreet } from '../../shared/api/plan';
import { attachCombobox } from '../../shared/combobox';
import { t } from '../../shared/i18n/runtime';
import { box, type Box } from './box';
import { forgetEndpoint } from './endpoints';
import { listeners } from './listen';
import type { Planner } from './planner';
import { isNarrow } from './sheet';

export interface Suggestions {
  stops: SearchStop[];
  streets: SearchStreet[];
}

export function createSuggestions(): Box<Suggestions | null> {
  return box<Suggestions | null>(null);
}

/** Puts the chosen row into the input and its `data-*`. */
function choose(input: HTMLInputElement, row: DOMStringMap): void {
  const name = row.stopName;
  if (!name) return;
  if (row.type === 'street') {
    input.value = name;
    input.dataset.lat = row.lat || '';
    input.dataset.lon = row.lon || '';
    input.dataset.stopId = row.nearestId || '';
    delete input.dataset.direction;
    return;
  }
  input.value = row.direction ? `${name} (${row.direction})` : name;
  input.dataset.stopId = row.stopId || '';
  if (row.lat && row.lon) {
    input.dataset.lat = row.lat;
    input.dataset.lon = row.lon;
  } else {
    delete input.dataset.lat;
    delete input.dataset.lon;
  }
  if (row.direction) input.dataset.direction = row.direction;
}

function resetPosition(list: HTMLElement): void {
  list.classList.remove('is-mobile-overlay', 'is-flipped-above');
  for (const name of ['top', 'left', 'width', 'max-height']) list.style.removeProperty(`--dropdown-${name}`);
}

export function positionList(input: HTMLElement, list: HTMLElement): void {
  if (!isNarrow()) {
    resetPosition(list);
    return;
  }
  const rect = (input.closest('.planner-input-wrapper') ?? input).getBoundingClientRect();
  if (rect.width <= 0 && rect.height <= 0) return;
  const view = window.visualViewport;
  const width = view && view.width > 0 ? view.width : window.innerWidth || 360;
  const height = view && view.height > 0 ? view.height : window.innerHeight || 800;
  const top = view && Number.isFinite(view.offsetTop) ? view.offsetTop : 0;
  const margin = 8;
  const gap = 4;
  const header = document.querySelector('.app-header');
  const topBound = Math.max(top + margin, (header ? Math.max(0, header.getBoundingClientRect().bottom) : 0) + 4);
  const bottomBound = top + height - margin;
  const below = Math.max(0, bottomBound - (rect.bottom + gap));
  const above = Math.max(0, rect.top - gap - topBound);
  const natural = Math.min(260, Math.max(120, list.scrollHeight || 220));
  const flip = below < Math.min(natural, 150) && above > below;
  const maxHeight = Math.max(88, Math.min(260, Math.floor(flip ? above : below)));
  const listWidth = Math.min(Math.round(rect.width), Math.max(180, Math.round(width - margin * 2)));
  const left = Math.max(margin, Math.min(Math.round(rect.left), Math.round(width - listWidth - margin)));

  list.classList.add('is-mobile-overlay');
  list.classList.toggle('is-flipped-above', flip);
  list.style.setProperty('--dropdown-left', `${left}px`);
  list.style.setProperty('--dropdown-width', `${listWidth}px`);
  list.style.setProperty('--dropdown-max-height', `${maxHeight}px`);
  const rendered = Math.min(list.scrollHeight || maxHeight, maxHeight);
  const y = flip
    ? Math.max(Math.round(topBound), Math.round(rect.top - gap - rendered))
    : Math.max(Math.round(topBound), Math.min(Math.round(rect.bottom + gap), Math.round(bottomBound - Math.min(rendered, maxHeight))));
  list.style.setProperty('--dropdown-top', `${y}px`);
}

/** Wires one input to its list. Returns the cleanup. */
export function attachSuggestions(planner: Planner, input: HTMLInputElement, list: HTMLElement, items: Box<Suggestions | null>): () => void {
  const request = new LatestRequest();
  const events = listeners();
  let timer: ReturnType<typeof setTimeout> | undefined;

  const combobox = attachCombobox({
    input,
    listbox: list,
    optionSelector: '.planner-dropdown-item[data-stop-name]',
    useDisplayToggle: true,
    onSelect: (row) => choose(input, row.dataset),
    onOpen: () => positionList(input, list),
    onClose: () => resetPosition(list),
  });
  const close = (clearStatus = false) => {
    combobox.close({ clearStatus });
    resetPosition(list);
  };
  const controls = {
    close: () => close(),
    reposition: () => {
      if (combobox.isOpen()) positionList(input, list);
    },
  };
  planner.lists.push(controls);

  const expandFromPeek = () => {
    if (isNarrow() && planner.sheet.state.now === 'peek') planner.sheet.set('split');
  };
  events.on(input, 'focus', () => {
    expandFromPeek();
    controls.reposition();
  });

  const viewportMoved = () => {
    if (!combobox.isOpen()) return;
    if (!isNarrow()) {
      resetPosition(list);
      return;
    }
    const searchBox = planner.sheet.refs.search;
    if (searchBox) {
      const bounds = searchBox.getBoundingClientRect();
      const anchor = (input.closest('.planner-input-wrapper') ?? input).getBoundingClientRect();
      // Scrolled out of the form: a floating list would be left behind.
      if (anchor.bottom <= bounds.top || anchor.top >= bounds.bottom) {
        close();
        return;
      }
    }
    positionList(input, list);
  };
  events.on(planner.sheet.refs.search, 'scroll', viewportMoved, true);
  events.on(window, 'resize', viewportMoved, true);
  events.on(window.visualViewport, 'resize', viewportMoved, true);
  events.on(window.visualViewport, 'scroll', viewportMoved, true);

  const show = (next: Suggestions, emptyMessage?: string) => {
    items.set(next);
    flush();
    combobox.open({ announce: true, emptyMessage: emptyMessage ?? null });
    positionList(input, list);
  };

  events.on(input, 'input', () => {
    expandFromPeek();
    clearTimeout(timer);
    request.cancel();
    forgetEndpoint(input);
    const query = input.value.trim();
    if (query.length < 2) {
      items.set(null);
      close(true);
      return;
    }
    timer = setTimeout(async () => {
      try {
        const data = await request.json<SearchStopsResponse>(`/api/search/stops?q=${encodeURIComponent(query)}`);
        if (input.value.trim() !== query) return;
        const stops = Array.isArray(data.stops) ? data.stops.slice(0, 6) : [];
        const streets = Array.isArray(data.streets) ? data.streets.slice(0, 4) : [];
        show({ stops, streets }, stops.length || streets.length ? undefined : t('plan.noStopsOrStreets'));
      } catch (err) {
        if ((err as Error).name !== 'AbortError') close();
      }
    }, 180);
  });

  return () => {
    clearTimeout(timer);
    request.dispose();
    events.off();
    combobox.destroy();
    planner.lists.splice(planner.lists.indexOf(controls), 1);
  };
}
