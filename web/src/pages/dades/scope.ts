/** Which network is shown (?xarxa=): everything, Mataró's bus, a train operator or Moventis. */
import { createMemo, createSignal, flush } from 'solid-js';
import type { Operator, Moventis } from '../../shared/api/analytics';
import type { Operator as CatalogOperator } from '../../shared/api/lines';
import { isActive } from './operators/controller';
import type { DadesScope } from './report/model';

export interface ScopeSource {
  ops: () => readonly Operator[];
  known: () => boolean;
  failed: () => boolean;
}

const read = () => new URLSearchParams(window.location.search).get('xarxa') || 'all';

export function createScope(search: string, source: ScopeSource) {
  const [requested, setRequested] = createSignal(new URLSearchParams(search).get('xarxa') || 'all');
  const [movEnabled, setMovEnabled] = createSignal(false);
  const [movLoaded, setMovLoaded] = createSignal(false);

  /**
   * The selector exists: there are trains with data, or Moventis is followed. Taken for granted
   * until we know, so that the page starts with the layout it nearly always keeps.
   */
  const shown = createMemo(() => (source.known() ? isActive(source.ops()) || movEnabled() : !source.failed()));

  /** The scope in force; an unknown id falls back to everything. */
  const id = createMemo(() => {
    const wanted = requested();
    if (!source.known() && shown()) return wanted;
    if (!shown()) return 'mataro';
    if (wanted === 'all' || wanted === 'mataro') return wanted;
    const ids = (isActive(source.ops()) ? source.ops().map((o) => o.id) : []).concat(movEnabled() ? ['moventis'] : []);
    // Moventis is not dropped before we know whether it is followed.
    return ids.includes(wanted) || (wanted === 'moventis' && !movLoaded()) ? wanted : 'all';
  });

  const dadesScope = createMemo<DadesScope>(() => {
    if (!shown()) return '';
    const s = id();
    return s === 'all' ? 'all' : s === 'mataro' ? 'bus' : s === 'moventis' ? 'est' : 'rail';
  });

  return {
    requested,
    id,
    dadesScope,
    shown,
    movEnabled,
    /** Mataró's line filter and bus-only blocks apply. */
    busActive: createMemo(() => dadesScope() === '' || dadesScope() === 'bus'),
    moventisAnswered(answer: Moventis | null) {
      setMovLoaded(true);
      setMovEnabled(Boolean(answer?.enabled));
    },
    set(next: string) {
      setRequested(next);
      const url = new URL(window.location.href);
      if (next === 'all') url.searchParams.delete('xarxa');
      else url.searchParams.set('xarxa', next);
      window.history.replaceState(null, '', url);
      flush();
    },
    popstate() {
      setRequested(read());
    },
  };
}

export type Scope = ReturnType<typeof createScope>;

export interface ScopeItem {
  id: string;
  label: string;
}

const weight = (o: Operator) => Number(o.observations || 0) || Number(o.trains || o.vehicles || 0) * 100 || (o.lines?.length ?? 0);

/** Everything, then the networks by volume, Mataró first. */
export function scopeItems(ops: readonly Operator[], movEnabled: boolean, allLabel: string): ScopeItem[] {
  const list = isActive(ops) ? ops : [];
  const ranked = [
    { id: 'mataro', label: 'Mataró Bus', weight: 1e9 },
    ...list.map((o) => ({ id: o.id, label: o.shortName || o.name, weight: weight(o) })),
    ...(movEnabled ? [{ id: 'moventis', label: 'Moventis', weight: 1 }] : []),
  ].sort((a, b) => b.weight - a.weight);
  return [{ id: 'all', label: allLabel }, ...ranked.map(({ id, label }) => ({ id, label }))];
}

/** The networks the header names once there is data beyond Mataró's; null keeps its own wording. */
export function headerNetworks(ops: readonly Operator[], catalog: readonly CatalogOperator[], movEnabled: boolean): { names: string[]; trains: boolean } | null {
  const withData = new Set(ops.filter((o) => (o.visits ?? 0) > 0 || o.feed || o.tier === 'timetable').map((o) => o.id));
  if (movEnabled) withData.add('moventis');
  if (!withData.size) return null;
  const named = catalog.filter((o) => o.trackable !== false || withData.has(o.id));
  if (!named.length) return null;
  const names = named.map((o) => o.shortName || o.name || o.id);
  if (movEnabled && !named.some((o) => o.id === 'moventis')) names.push('Moventis');
  return { names, trains: named.some((o) => o.trackable === false) };
}
