import { commonNs } from './ns/common';
import { isKey, t, type Namespace } from './runtime';

/** A text the server writes in Catalan only, in the page's language. `ns` holds the known phrases
 * under `prefix` and each one found is translated (some fields join several); the rest stays. */
export function serverText(ns: Namespace, prefix: string, text: string): string {
  const known = Object.keys(ns.ca).filter((k) => k.startsWith(prefix)).sort((a, b) => ns.ca[b]!.length - ns.ca[a]!.length);
  // The keys are picked at run time, so the compiler cannot know which of them take values.
  return known.reduce((out, k) => (isKey(k) ? out.split(ns.ca[k]!).join((t as (key: string) => string)(k)) : out), text);
}

/** Who the data is from, as the server credits it, in the page's language. */
export const creditText = (credit: string): string => serverText(commonNs, 'sources.server.', credit);
