/**
 * A signal whose last written value can be read at once: `now` for the page's logic (a Solid
 * write is only readable after the flush), the call for the markup.
 */
import { createSignal } from 'solid-js';

export interface Box<T> {
  (): T;
  readonly now: T;
  set: (value: T) => void;
}

export function box<T>(initial: T): Box<T> {
  let value = initial;
  const [signal, setSignal] = createSignal<{ v: T }>({ v: initial }, { ownedWrite: true });
  const read = (() => signal().v) as Box<T>;
  Object.defineProperty(read, 'now', { get: () => value });
  Object.defineProperty(read, 'set', {
    value: (next: T) => {
      if (Object.is(next, value)) return;
      value = next;
      setSignal({ v: next });
    },
  });
  return read;
}
