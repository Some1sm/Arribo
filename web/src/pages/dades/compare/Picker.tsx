/**
 * The two lists to add a line (operator, then line), and the chosen lines below:
 * whatever is chosen, the lists stay where they are.
 */
import { createSignal, For, Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { codeOf, type LineColors } from '../common/colors';
import { LineBadge } from '../common/LineBadge';
import { MAX_LINES, splitRef, type choices } from './model';

interface Props {
  refs: readonly string[];
  options: ReturnType<typeof choices>;
  colors: LineColors;
  onChange: (refs: string[]) => void;
}

export function Picker(props: Props) {
  const [agency, setAgency] = createSignal('');
  const operator = () => props.options.find((o) => o.id === agency()) ?? props.options[0];
  const full = () => props.refs.length >= MAX_LINES;
  const name = (id: string, ref: string) => {
    const operator = props.options.find((o) => o.id === id);
    return operator?.lines.find((l) => l.ref === ref)?.company ?? operator?.name ?? id;
  };
  const add = (ref: string) => {
    if (ref && !props.refs.includes(ref) && !full()) props.onChange([...props.refs, ref]);
  };
  return (
    <div class="cmp-picker">
      <Show when={operator()}>
        {(op) => (
          <div class="cmp-add">
            <label>
              <span>{t('cmp.operator')}</span>
              <select class="cmp-select" data-cmp-operator value={op().id} onChange={(e) => setAgency(e.currentTarget.value)}>
                <For each={props.options}>{(o) => <option value={o.id}>{o.name}</option>}</For>
              </select>
            </label>
            <label>
              <span>{t('cmp.addLine')}</span>
              <select
                class="cmp-select"
                data-cmp-line
                disabled={full()}
                onChange={(e) => {
                  const ref = e.currentTarget.value;
                  e.currentTarget.value = '';
                  add(ref);
                }}
              >
                <option value="">{t('cmp.choose')}</option>
                <For each={op().lines}>{(l) => <option value={l.ref} disabled={props.refs.includes(l.ref)}>{l.label}</option>}</For>
              </select>
            </label>
          </div>
        )}
      </Show>
      <ul class="cmp-chosen" aria-label={t('cmp.chosen')}>
        <For each={props.refs}>
          {(ref) => {
            const { agency: id, line } = splitRef(ref);
            return (
              <li class="cmp-line">
                <LineBadge code={line} agency={id} colors={props.colors} />
                <span class="cmp-line-operator">{name(id, ref)}</span>
                <Show when={props.refs.length > 1}>
                  <button
                    type="button"
                    class="cmp-remove"
                    aria-label={t('cmp.remove', { line: codeOf(line, id), operator: name(id, ref) })}
                    onClick={() => props.onChange(props.refs.filter((r) => r !== ref))}
                  >
                    ✕
                  </button>
                </Show>
              </li>
            );
          }}
        </For>
      </ul>
      <Show when={full()}>
        <p class="op-muted cmp-full" data-cmp-full>{t('cmp.full', { n: MAX_LINES })}</p>
      </Show>
    </div>
  );
}
