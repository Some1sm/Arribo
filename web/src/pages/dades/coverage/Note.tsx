/** Under the toolbar: since when there is data, if the period on screen starts earlier. */
import { Show } from 'solid-js';
import type { Operator } from '../../../shared/api/analytics';
import type { Scope } from '../scope';
import type { DadesState } from '../state';
import { hoursAgo, monthStart, partialText } from './since';

const TERMOMETRE_HOURS = 24;

export function CoverageNote(props: { state: DadesState; scope: Scope; operators: readonly Operator[] }) {
  const agencies = () => {
    const all = [
      { id: 'mataro', name: 'Mataró Bus' },
      ...props.operators.map((o) => ({ id: o.id, name: o.shortName || o.name || o.id })),
      ...(props.scope.movEnabled() ? [{ id: 'moventis', name: 'Moventis' }] : []),
    ];
    const id = props.scope.id();
    return id === 'all' ? all : all.filter((a) => a.id === id);
  };
  const text = () => {
    const view = props.state.view();
    if (view === 'monthly') return partialText(agencies(), monthStart(props.state.month()));
    const hours = view === 'termometre' ? TERMOMETRE_HOURS : props.state.shownHours();
    return partialText(agencies(), hoursAgo(hours), view === 'signal' ? 'gaps' : 'delays');
  };
  return (
    <Show when={text()}>
      <p class="dades-rail-scope-note" id="dades-partial-note">{text()}</p>
    </Show>
  );
}
