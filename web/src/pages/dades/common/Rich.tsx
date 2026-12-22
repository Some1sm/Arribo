/** A translated string that carries `<strong>` or `<code>`, drawn as elements; everything else is text. */
import { createMemo, For } from 'solid-js';

export function Rich(props: { text: string }) {
  // split() with the two groups yields: text, tag, inner, text, tag, inner, …, text.
  const chunks = createMemo(() => {
    const parts = props.text.split(/<(strong|code)>([\s\S]*?)<\/\1>/);
    const out: Array<{ tag?: string; text: string }> = [];
    for (let i = 0; i < parts.length; i += 3) {
      if (parts[i]) out.push({ text: parts[i]! });
      if (i + 1 < parts.length) out.push({ tag: parts[i + 1]!, text: parts[i + 2]! });
    }
    return out;
  });
  return (
    <For each={chunks()}>
      {(chunk) => (chunk.tag === 'strong' ? <strong>{chunk.text}</strong> : chunk.tag === 'code' ? <code>{chunk.text}</code> : chunk.text)}
    </For>
  );
}
