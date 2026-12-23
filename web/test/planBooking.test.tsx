/** /plan: the note on trains that need a seat reservation. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { reply } from './helpers';
import { $$, close, found, itinerary, openPlan, reset, searchFor } from './planHarness';

vi.mock('../src/map/itineraryMap', async () => (await import('./planHarness')).mapModule);

beforeEach(reset);
afterEach(() => {
  close();
  vi.useRealTimers();
});

const by = (agencyId: string, lineCode: string) =>
  itinerary({ id: `${agencyId}-${lineCode}`, legs: [{ ...itinerary().legs![0]!, agencyId, lineCode }] });

describe('long-distance trains', () => {
  it('only a train that needs a reservation says so', async () => {
    await openPlan({ answer: () => reply(found(by('renfe_ld', 'AVL'), by('renfe_ld', 'MDZ'), by('renfe_rodalies', 'R11'))) });
    await searchFor();
    const said = $$('.planner-itinerary-card').map((card) => card.textContent!.includes('seat reservation'));
    expect(said).toEqual([true, false, false]);
  });
});
