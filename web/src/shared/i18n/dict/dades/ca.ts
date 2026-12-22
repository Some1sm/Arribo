/** Interface strings: CA, namespace "dades". Keys and {placeholders} must match Catalan. */
import part1 from './ca.part1';
import part2 from './ca.part2';

const dict = { ...part1, ...part2 } as const;

export default dict;
