import { codeOf } from '../common/colors';

/** A line chip: Mataró's own colours, or the operator's by `data-line`. */
export function LineChip(props: { code: string; agency: string }) {
  const mataro = () => (props.agency === 'mataro' ? /^L([1-8])$/.exec(String(props.code || '').toUpperCase()) : null);
  return (
    <span
      class={['line-chip', mataro() ? `line-chip-${mataro()![1]}` : '']}
      data-line={props.agency === 'mataro' ? undefined : `${props.agency}:${props.code}`}
    >
      {codeOf(props.code, props.agency)}
    </span>
  );
}
