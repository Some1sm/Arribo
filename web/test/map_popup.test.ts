import { expect, it, vi } from 'vitest';
import { openLineFrom } from '../src/shared/a11y/mapPopup';

it('opens the line of the pressed button, whichever kind it is', () => {
  document.body.innerHTML = '<div><button data-open-line="L3"><span>a</span></button><button data-open-rail-line="fgc:R5"><i>b</i></button><p>x</p></div>';
  const open = { openLine: vi.fn(), openRailLine: vi.fn() };
  const opened: boolean[] = [];
  document.querySelector('div')!.addEventListener('click', (event) => opened.push(openLineFrom(event, open)));
  for (const pressed of ['span', 'i', 'p']) document.querySelector<HTMLElement>(pressed)!.click();
  expect(opened).toEqual([true, true, false]);
  expect(open.openLine).toHaveBeenCalledExactlyOnceWith('3');
  expect(open.openRailLine).toHaveBeenCalledExactlyOnceWith('fgc:R5');
});
