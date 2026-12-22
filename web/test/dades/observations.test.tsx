// What the figures of /dades stand on: feeds without positions, one period, few observations.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { setLang } from '../../src/shared/i18n/runtime';
import { $, closeDades, openDades, OPERATORS, waitFor } from './fixtures';

afterEach(async () => {
  closeDades();
  vi.useRealTimers();
  vi.restoreAllMocks();
  await setLang('ca');
});

const amb = (feed: object) => ({
  '/api/analytics/operators': {
    ...OPERATORS,
    operators: [{ ...OPERATORS.operators[0], id: 'amb', name: 'AMB', shortName: 'AMB', mode: 'bus', feed }],
  },
});

describe('an operator whose feed gives predictions only', () => {
  it('says so instead of "0 buses now"', async () => {
    await openDades('', amb({ positions: false, tripsNow: 512, fetchAgeSec: 20 }));
    await setLang('ca');
    const chip = await waitFor('[aria-labelledby="op-amb"] .op-feed');
    expect(chip.textContent).toContain('previsions de 512 viatges (sense posicions)');
    expect(chip.textContent).not.toContain('busos ara');
    await setLang('en');
    await waitFor('[aria-labelledby="op-amb"] .op-feed');
    expect($('[aria-labelledby="op-amb"] .op-feed').textContent).toContain('predictions for 512 trips (no positions)');
  });
});
