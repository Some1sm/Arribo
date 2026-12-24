/**
 * Interface strings: Catalan (default, in the page's bundle), Spanish and English (on demand).
 *
 * `t` and `lang` read a signal, so anything that calls them inside JSX, a memo or an effect
 * compute updates when the language changes; nothing is reloaded or re-rendered as a whole.
 */
import { createSignal, flush } from 'solid-js';
import { initialLang, isLang, LANG_STORAGE_KEY, type Lang } from '../preferences';
import type { Placeholders } from './check';
import type commonCa from './dict/common/ca';
import type dadesCa from './dict/dades/ca';
import type mainCa from './dict/main/ca';
import type planCa from './dict/plan/ca';
import type staticCa from './dict/static/ca';

export { initialLang, isLang, LANG_STORAGE_KEY, type Lang };
export type NamespaceName = 'common' | 'main' | 'dades' | 'plan' | 'static';
export const LANGS: readonly Lang[] = ['ca', 'es', 'en'];
export const LANG_LABELS: Record<Lang, string> = { ca: 'CA', es: 'ES', en: 'EN' };
/** Fired on `document` after the language changed, for code outside Solid. */
export const LANG_EVENT = 'arribo:lang';

type AllStrings = typeof commonCa & typeof mainCa & typeof dadesCa & typeof planCa & typeof staticCa;
export type Key = keyof AllStrings;
export type Params<K extends Key> = Record<Placeholders<AllStrings[K]>, string | number>;
/** `[]` for a key without placeholders, else the one object that fills them all. */
export type Args<K extends Key> = [Placeholders<AllStrings[K]>] extends [never] ? [] : [params: Params<K>];

type Dict = Readonly<Record<string, string>>;
type OtherLang = Exclude<Lang, 'ca'>;

export interface Namespace {
  readonly name: NamespaceName;
  readonly ca: Dict;
  readonly load: Record<OtherLang, () => Promise<{ default: Dict }>>;
}

export function defineNamespace(name: NamespaceName, ca: Dict, load: Namespace['load']): Namespace {
  return { name, ca, load };
}

const strings: Record<Lang, Record<string, string>> = { ca: {}, es: {}, en: {} };
const loaded: Record<OtherLang, Set<NamespaceName>> = { es: new Set(), en: new Set() };
const pending: Partial<Record<OtherLang, Promise<boolean>>> = {};
const used = new Map<NamespaceName, Namespace>();

let current: Lang = typeof window === 'undefined' ? 'ca' : initialLang();
let switchSeq = 0;
// Bumped when the language or the loaded strings change; the value itself means nothing.
const [revision, setRevision] = createSignal(0);
const bump = () => setRevision((n) => n + 1);

/** The current language. Reactive. */
export function lang(): Lang {
  revision();
  return current;
}

/** BCP 47 locale of the current language, for dates and numbers. Reactive. */
export function locale(): 'ca-ES' | 'es-ES' | 'en-GB' {
  const l = lang();
  return l === 'en' ? 'en-GB' : l === 'es' ? 'es-ES' : 'ca-ES';
}

function lookup(key: string): string | undefined {
  revision();
  return strings[current][key] ?? strings.ca[key];
}

export function fill(template: string, params?: Readonly<Record<string, string | number | undefined>>): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, name: string) => {
    const value = params[name];
    return value === undefined ? match : String(value);
  });
}

/** The string for `key` in the current language, with its placeholders filled. Reactive. */
export function t<K extends Key>(key: K, ...args: Args<K>): string {
  return fill(lookup(key) ?? key, args[0] as Record<string, string | number> | undefined);
}

/** Whether a key built at run time (from an API code, say) exists in the page's namespaces. */
export function isKey(key: string): key is Key {
  return lookup(key) !== undefined;
}

/** "a", "a i b", "a, b i c" in the current language. */
export function list(items: ReadonlyArray<string | null | undefined | false>): string {
  const xs = items.filter((x): x is string => Boolean(x));
  if (xs.length <= 1) return xs[0] ?? '';
  return `${xs.slice(0, -1).join(', ')} ${t('list.and')} ${xs[xs.length - 1]}`;
}

function isReady(code: Lang): boolean {
  return code === 'ca' || [...used.keys()].every((name) => loaded[code].has(name));
}

function load(code: Lang): Promise<boolean> {
  if (code === 'ca' || isReady(code)) return Promise.resolve(true);
  const running = pending[code];
  if (running) return running;
  const missing = [...used.values()].filter((ns) => !loaded[code].has(ns.name));
  const task = Promise.all(missing.map(async (ns) => {
    try {
      const module = await ns.load[code]();
      Object.assign(strings[code], module.default);
      loaded[code].add(ns.name);
      return true;
    } catch {
      return false;
    }
  })).then((results) => {
    delete pending[code];
    return results.every(Boolean);
  });
  pending[code] = task;
  return task;
}

function applyDocumentLang(): void {
  if (typeof document !== 'undefined') document.documentElement.lang = current;
}

function announceChange(): void {
  applyDocumentLang();
  bump();
  flush(); // the new texts first: a listener that measures would lay the page out twice
  document.dispatchEvent(new CustomEvent(LANG_EVENT, { detail: { lang: current } }));
}

/**
 * Registers the page's namespaces and fetches their strings, before the page is drawn: with them
 * in time it is drawn once, in its language.
 */
export function prepareI18n(namespaces: readonly Namespace[]): Promise<boolean> {
  for (const ns of namespaces) {
    used.set(ns.name, ns);
    Object.assign(strings.ca, ns.ca);
  }
  return load(current);
}

/** Build only (pages/prerender.tsx): the texts of the next renderToString. */
export async function prerenderIn(next: Lang): Promise<void> {
  if (!await load(next)) throw new Error(`no strings in ${next}`);
  current = next;
  bump();
  flush();
}

/**
 * Registers the page's namespaces. Catalan is usable at once; if the language is es or en the
 * returned promise resolves when its strings are in and the page has been told.
 */
export async function initI18n(namespaces: readonly Namespace[]): Promise<void> {
  const strings = prepareI18n(namespaces);
  applyDocumentLang();
  const bootLang = current;
  const bootSeq = switchSeq;
  if (isReady(bootLang)) return;
  const ok = await strings;
  if (ok && bootSeq === switchSeq && current === bootLang) announceChange();
}

/**
 * Switches language without reloading. Resolves false when the strings could not be loaded
 * (the language then stays) or a later call won.
 */
export async function setLang(next: Lang): Promise<boolean> {
  if (!isLang(next)) return false;
  if (next === current && isReady(next)) return true;
  const seq = ++switchSeq;
  if (!isReady(next)) {
    const ok = await load(next);
    if (!ok || seq !== switchSeq) return false;
  }
  current = next;
  try { window.localStorage.setItem(LANG_STORAGE_KEY, next); } catch { /* this page only */ }
  announceChange();
  return true;
}
