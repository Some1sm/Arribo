/** The addresses of the lines' pages, as /api/lines says them. */
import type { CatalogLine, LinesResponse } from './lines';

const slugOf = (text: string): string =>
  text.replace(/l·l/gi, 'll').normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');

/**
 * A line's address: "code" and "name" say that it is its operator's page and its code, or both and
 * its name. In full they would be a sixth of the whole answer. See shortPage in app/pageindex.go.
 */
export function pageOf(line: CatalogLine, operators: ReadonlyMap<string, string | undefined>): string | undefined {
  if (line.page !== 'code' && line.page !== 'name') return line.page;
  const start = operators.get(line.agencyId ?? '');
  return start && `${start}/${slugOf(line.page === 'code' ? line.code : `${line.code} ${line.name}`)}`;
}

/** Writes the addresses out in full. The answer may have been given before: then they are already. */
export function writePages(answer: LinesResponse): void {
  const starts = new Map(answer.operators?.map((o) => [o.id, o.page]));
  for (const line of answer.lines) {
    const page = pageOf(line, starts);
    if (page) line.page = page;
    else delete line.page;
  }
}
