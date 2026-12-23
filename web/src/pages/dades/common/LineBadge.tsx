/** A line's code on its own colour. */
import type { LineColors } from './colors';

export function LineBadge(props: { code: string; colors: LineColors; agency?: string | undefined; class?: string }) {
  return (
    <span class={props.class ?? 'line-badge'} style={props.colors.chip(props.code, props.agency)}>
      {props.colors.codeOf(props.code, props.agency)}
    </span>
  );
}
