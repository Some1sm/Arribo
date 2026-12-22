/** A wide table or chart that scrolls sideways: focusable and named, so keyboards reach it. */
import type { JSX } from '@solidjs/web';

export function ScrollRegion(props: { label: string; class?: string; children: JSX.Element }) {
  return (
    <div class={props.class} tabindex="0" role="region" aria-label={props.label}>
      {props.children}
    </div>
  );
}
