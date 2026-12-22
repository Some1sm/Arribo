/** A translated sentence with elements in its {placeholders}, without building HTML. */
import type { JSX } from '@solidjs/web';
import { t, type Key, type Params } from '../../shared/i18n/runtime';

export function rich<K extends Key>(key: K, values: Record<keyof Params<K>, JSX.Element>): JSX.Element {
  const slots: Record<string, JSX.Element> = values;
  const marks = Object.fromEntries(Object.keys(slots).map((name) => [name, `\u0000${name}\u0000`]));
  const text = (t as (key: Key, params: Record<string, string>) => string)(key, marks);
  return text.split('\u0000').map((part, i) => (i % 2 ? slots[part] : part)) as JSX.Element;
}
