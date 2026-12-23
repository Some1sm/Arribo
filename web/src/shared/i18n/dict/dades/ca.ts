/** Interface strings: CA, namespace "dades". Keys and {placeholders} must match Catalan. */
import part1 from './ca.part1';
import part2 from './ca.part2';
import part3 from './ca.part3';
import server from './ca.server';

const dict = { ...part1, ...part2, ...part3, ...server } as const;

export default dict;
