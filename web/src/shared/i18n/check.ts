/** Type-only checks of the dictionaries: the {placeholder} names of a string, and es/en against ca. */

export type Placeholders<S> = S extends `${string}{${infer P}}${infer Rest}` ? P | Placeholders<Rest> : never;

type SameSet<A, B> = [A] extends [B] ? ([B] extends [A] ? true : false) : false;

/** The keys of `T` that do not fit the Catalan dictionary `Ca`; `never` when all is well. */
export type Mismatch<Ca, T> =
  | {
      [K in keyof Ca]: K extends keyof T ? (SameSet<Placeholders<Ca[K]>, Placeholders<T[K]>> extends true ? never : K) : K;
    }[keyof Ca]
  | Exclude<keyof T, keyof Ca>;

export type Assert<T extends never> = T;
