import { createMemo } from 'solid-js';

/**
 * The last value `read` had. For the children of `<Show when={x()}>`: when x goes away in the
 * same turn as something else they read, they can run once more before Show removes them, and
 * `x()!` would then be null.
 */
export function held<T>(read: () => T | null | undefined | false): () => T {
  let last!: T;
  return createMemo(() => {
    const value = read();
    if (value) last = value;
    return last;
  });
}
