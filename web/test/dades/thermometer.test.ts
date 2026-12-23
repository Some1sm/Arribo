/** The thermometer's grade: a handful of trips has none, and that is not a bad grade. */
import { describe, expect, it } from 'vitest';
import { figures, gradeColors } from '../../src/pages/dades/termometre/figures';
import { TERMOMETRE } from './fixtures';

const some = (over: object) => figures({ ...TERMOMETRE.termometre, ...over } as unknown as Parameters<typeof figures>[0]);

describe('the thermometer', () => {
  it('shows a dash in a neutral colour while there are too few trips to grade', () => {
    for (const totalTripsAnalyzed of [1, 9]) {
      const few = some({ totalTripsAnalyzed, grade: 'F' });
      expect([few.grade, few.punctuality]).toEqual(['—', '—']);
      expect(gradeColors(few.grade).css).toBe('var(--text-secondary)');
    }
    expect(some({}).grade).toBe('A');
    expect(gradeColors('F').css).toBe('var(--accent-danger)');
  });
});
