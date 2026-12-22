/** Lines of any operators side by side: how late they run, and how fast they really go. */
import { Show } from 'solid-js';
import type { CompareResponse } from '../../../shared/api/compare';
import { t } from '../../../shared/i18n/runtime';
import type { LineColors } from '../common/colors';
import type { DadesState } from '../state';
import { Delays } from './Delays';
import { choices, DEFAULT_LINES } from './model';
import { Picker } from './Picker';
import { createAnswer } from './request';
import { Speeds } from './Speeds';

export interface CompareProps {
  state: DadesState;
  colors: LineColors;
  /** The operators whose delays are recorded. */
  recorded: ReadonlySet<string>;
}

export default function CompareSection(props: CompareProps) {
  const options = () => choices(props.colors.lines(), props.recorded);
  /** The reader's choice, else the usual two, as far as this server has them. */
  const refs = () => {
    const chosen = props.state.compare();
    if (chosen.length) return chosen;
    const known = new Set(options().flatMap((o) => o.lines.map((l) => l.ref)));
    return DEFAULT_LINES.filter((r) => known.has(r));
  };
  const answer = createAnswer<CompareResponse>(() =>
    refs().length ? `/api/analytics/compare?hours=${props.state.hours()}&lines=${refs().map(encodeURIComponent).join(',')}` : null,
  );
  return (
    <>
      <Picker refs={refs()} options={options()} colors={props.colors} onChange={props.state.setCompare} />
      <Show when={answer().data} fallback={<p class="op-empty">{t(answer().status === 'error' ? 'ops.loadError' : 'ops.loading')}</p>}>
        {(data) => <Delays data={data()} colors={props.colors} />}
      </Show>
      <Speeds refs={refs()} colors={props.colors} />
    </>
  );
}
