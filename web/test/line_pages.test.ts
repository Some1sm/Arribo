import { describe, expect, it } from 'vitest';
import { writePages } from '../src/shared/api/linePages';
import type { CatalogLine } from '../src/shared/api/lines';

describe('the addresses of the lines', () => {
  const line = (code: string, name: string, page?: string, agencyId = 'moventis') => ({ id: code, code, name, agencyId, page }) as CatalogLine;

  // The server's half is TestShortPageOfTheCatalog in app/pages_test.go.
  it('are written out from their short form, once', () => {
    const answer = {
      operators: [{ id: 'moventis', page: 'moventis' }, { id: 'renfe_rodalies', page: 'rodalies' }],
      lines: [
        line('C-10', 'Mataró - Barcelona', 'code'),
        line('L1', 'Bus Urbà de Mol·let del Vallès', 'name'),
        line('L.2', "l'Estació (Çà)", 'name'),
        line('Ł 1', '', 'moventis/l-1'),
        line('R1', 'Maresme', 'code', 'renfe_rodalies'),
        line('X', 'No page'),
        line('Y', 'An operator nobody names', 'code', 'other'),
      ],
    };
    writePages(answer);
    writePages(answer);
    expect(answer.lines.map((l) => l.page)).toEqual([
      'moventis/c-10', 'moventis/l1-bus-urba-de-mollet-del-valles', 'moventis/l-2-l-estacio-ca', 'moventis/l-1', 'rodalies/r1', undefined, undefined,
    ]);
  });
});
