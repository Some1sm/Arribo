/** Interface strings: ES, namespace "dades". Keys and {placeholders} must match Catalan. */
import type { Assert, Mismatch } from '../../check';
import type ca from './ca';
import part1 from './es.part1';
import part2 from './es.part2';
import part3 from './es.part3';
import server from './es.server';

const dict = { ...part1, ...part2, ...part3, ...server } as const;

/** Compile error naming the keys that are missing, extra or with other placeholders than Catalan. */
export type Checked = Assert<Mismatch<typeof ca, typeof dict>>;
export default dict;
